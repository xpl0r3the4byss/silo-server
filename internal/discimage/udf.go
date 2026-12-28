package discimage

import (
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
)

// udf reads the UDF file system of a disc: 1.02 on DVDs, 2.50 and 2.60 with
// a metadata partition on Blu-rays. ECMA-167 describes the structures.
type udf struct {
	r          io.ReaderAt
	partitions map[uint16]int64 // partition number -> first byte
	maps       []udfMap
	top        longAD
}

// udfMap is a partition map: where a partition reference points.
type udfMap struct {
	start int64
	// meta holds the metadata file's ranges when the partition is a
	// metadata partition, whose blocks are blocks of that file.
	meta []Range
}

type longAD struct {
	length uint32
	block  uint32
	part   uint16
}

const (
	tagAVDP          = 2
	tagPartition     = 5
	tagLogicalVolume = 6
	tagTerminator    = 8
	tagFileSet       = 256
	tagFileID        = 257
	tagFileEntry     = 261
	tagExtFileEntry  = 266
)

func tagID(b []byte) uint16 { return binary.LittleEndian.Uint16(b) }

func parseLongAD(b []byte) longAD {
	return longAD{binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint16(b[8:])}
}

func openUDF(r io.ReaderAt) (*udf, error) {
	buf := make([]byte, sectorSize)
	if err := readFull(r, buf, 256*sectorSize); err != nil {
		return nil, err
	}
	if tagID(buf) != tagAVDP {
		return nil, fmt.Errorf("%w: no UDF volume", ErrNotDisc)
	}
	v := &udf{r: r, partitions: map[uint16]int64{}}
	size := int64(binary.LittleEndian.Uint32(buf[16:]))
	first := int64(binary.LittleEndian.Uint32(buf[20:]))
	var logical []byte
	for i := int64(0); i < min(size/sectorSize, 256); i++ {
		d := make([]byte, sectorSize)
		if err := readFull(r, d, (first+i)*sectorSize); err != nil {
			return nil, err
		}
		switch tagID(d) {
		case tagPartition:
			v.partitions[binary.LittleEndian.Uint16(d[22:])] = int64(binary.LittleEndian.Uint32(d[188:])) * sectorSize
		case tagLogicalVolume:
			logical = d
		}
		if tagID(d) == tagTerminator {
			break
		}
	}
	if logical == nil {
		return nil, fmt.Errorf("%w: no UDF logical volume", errCorrupt)
	}
	if bs := binary.LittleEndian.Uint32(logical[212:]); bs != sectorSize {
		return nil, fmt.Errorf("%w: UDF block size %d", errCorrupt, bs)
	}
	if err := v.readMaps(logical); err != nil {
		return nil, err
	}
	fsd, err := v.block(parseLongAD(logical[248:]))
	if err != nil {
		return nil, err
	}
	if tagID(fsd) != tagFileSet {
		return nil, fmt.Errorf("%w: no UDF file set", errCorrupt)
	}
	v.top = parseLongAD(fsd[400:])
	return v, nil
}

func (v *udf) readMaps(logical []byte) error {
	table := logical[440:]
	if n := int(binary.LittleEndian.Uint32(logical[264:])); n < len(table) {
		table = table[:n]
	}
	type pending struct {
		index int
		block uint32
	}
	var metas []pending
	for len(table) >= 2 {
		kind, n := table[0], int(table[1])
		if n < 6 || n > len(table) {
			return fmt.Errorf("%w: bad UDF partition map", errCorrupt)
		}
		number := binary.LittleEndian.Uint16(table[4:])
		if kind == 2 {
			if n < 64 {
				return fmt.Errorf("%w: bad UDF partition map", errCorrupt)
			}
			number = binary.LittleEndian.Uint16(table[38:])
			if string(table[5:28]) != "*UDF Metadata Partition" {
				return fmt.Errorf("%w: unsupported UDF partition type", errCorrupt)
			}
			metas = append(metas, pending{len(v.maps), binary.LittleEndian.Uint32(table[40:])})
		}
		start, ok := v.partitions[number]
		if !ok {
			return fmt.Errorf("%w: UDF partition %d is missing", errCorrupt, number)
		}
		v.maps = append(v.maps, udfMap{start: start})
		table = table[n:]
	}
	for _, m := range metas {
		// The metadata file lies in the physical partition the map names.
		b := make([]byte, sectorSize)
		if err := readFull(v.r, b, v.maps[m.index].start+int64(m.block)*sectorSize); err != nil {
			return err
		}
		e, err := v.parseEntry(b, uint16(m.index))
		if err != nil {
			return err
		}
		if len(e.ranges) == 0 {
			return fmt.Errorf("%w: empty UDF metadata file", errCorrupt)
		}
		v.maps[m.index].meta = e.ranges
	}
	return nil
}

// locate maps length bytes from a block of a partition to the image.
func (v *udf) locate(part uint16, block uint32, length int64) ([]Range, error) {
	if int(part) >= len(v.maps) {
		return nil, fmt.Errorf("%w: UDF partition reference %d", errCorrupt, part)
	}
	m := v.maps[part]
	off := int64(block) * sectorSize
	if m.meta != nil {
		return slice(m.meta, off, length)
	}
	return []Range{{m.start + off, length}}, nil
}

func (v *udf) block(ad longAD) ([]byte, error) {
	ranges, err := v.locate(ad.part, ad.block, sectorSize)
	if err != nil {
		return nil, err
	}
	return readRanges(v.r, ranges, sectorSize)
}

// parseEntry reads the file entry b, stored in partition part.
func (v *udf) parseEntry(b []byte, part uint16) (entry, error) {
	var eaAt, base int
	switch tagID(b) {
	case tagFileEntry:
		eaAt, base = 168, 176
	case tagExtFileEntry:
		eaAt, base = 208, 216
	default:
		return entry{}, fmt.Errorf("%w: no UDF file entry", errCorrupt)
	}
	e := entry{dir: b[27] == 4, size: int64(binary.LittleEndian.Uint64(b[56:]))}
	ea := int64(binary.LittleEndian.Uint32(b[eaAt:]))
	n := int64(binary.LittleEndian.Uint32(b[eaAt+4:]))
	if e.size < 0 || int64(base)+ea+n > int64(len(b)) {
		return entry{}, fmt.Errorf("%w: bad UDF file entry", errCorrupt)
	}
	ads := b[int64(base)+ea : int64(base)+ea+n]
	kind := b[34] & 7
	if kind == 3 {
		if e.size > int64(len(ads)) {
			return entry{}, fmt.Errorf("%w: bad inline UDF file", errCorrupt)
		}
		e.inline = append([]byte{}, ads[:e.size]...)
		return e, nil
	}
	width := map[byte]int{0: 8, 1: 16}[kind]
	if width == 0 {
		return entry{}, fmt.Errorf("%w: UDF allocation type %d", errCorrupt, kind)
	}
	left := e.size
	for count := 0; left > 0; count++ {
		if len(ads) < width || count > maxExtents {
			return entry{}, fmt.Errorf("%w: UDF file is shorter than its size", errCorrupt)
		}
		ad := longAD{binary.LittleEndian.Uint32(ads), binary.LittleEndian.Uint32(ads[4:]), part}
		if width == 16 {
			ad = parseLongAD(ads)
		}
		ads = ads[width:]
		length := int64(ad.length & 0x3fffffff)
		switch ad.length >> 30 {
		case 0:
		case 3: // the descriptors continue in another block
			next, err := v.block(ad)
			if err != nil {
				return entry{}, err
			}
			size := int(binary.LittleEndian.Uint32(next[20:]))
			if size < width || 24+size > len(next) {
				return entry{}, fmt.Errorf("%w: bad UDF allocation extent", errCorrupt)
			}
			ads = next[24 : 24+size]
			continue
		default:
			return entry{}, fmt.Errorf("%w: sparse UDF file", errCorrupt)
		}
		if length == 0 {
			return entry{}, fmt.Errorf("%w: UDF file is shorter than its size", errCorrupt)
		}
		length = min(length, left)
		ranges, err := v.locate(ad.part, ad.block, length)
		if err != nil {
			return entry{}, err
		}
		for _, r := range ranges {
			e.ranges = appendRange(e.ranges, r)
		}
		left -= length
	}
	return e, nil
}

func (v *udf) root() entry { return entry{dir: true, icb: v.top} }

// load reads the file entry a directory record points to.
func (v *udf) load(ad longAD) (entry, error) {
	b, err := v.block(ad)
	if err != nil {
		return entry{}, err
	}
	return v.parseEntry(b, ad.part)
}

func (v *udf) list(dir entry) ([]entry, error) {
	d, err := v.load(dir.icb)
	if err != nil {
		return nil, err
	}
	if d.size > maxDirBytes {
		return nil, fmt.Errorf("%w: UDF directory of %d bytes", errCorrupt, d.size)
	}
	data, err := d.read(v.r)
	if err != nil {
		return nil, err
	}
	var out []entry
	for len(data) >= 38 {
		if tagID(data) != tagFileID {
			return nil, fmt.Errorf("%w: bad UDF directory", errCorrupt)
		}
		flags, nameLen := data[18], int(data[19])
		implLen := int(binary.LittleEndian.Uint16(data[36:]))
		end := 38 + implLen + nameLen
		if end > len(data) {
			return nil, fmt.Errorf("%w: bad UDF directory", errCorrupt)
		}
		if flags&(4|8) == 0 { // not deleted, not the parent
			icb := parseLongAD(data[20:])
			child, err := v.load(icb)
			if err != nil {
				return nil, err
			}
			child.name, child.icb = udfName(data[38+implLen:end]), icb
			out = append(out, child)
		}
		data = data[min((end+3)&^3, len(data)):]
	}
	return out, nil
}

// udfName decodes an OSTA compressed Unicode name.
func udfName(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	kind, b := b[0], b[1:]
	if kind == 16 {
		units := make([]uint16, len(b)/2)
		for i := range units {
			units[i] = binary.BigEndian.Uint16(b[2*i:])
		}
		return string(utf16.Decode(units))
	}
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}
