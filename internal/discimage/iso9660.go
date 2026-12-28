package discimage

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// iso9660 reads the ISO 9660 file system every DVD-Video disc carries.
type iso9660 struct {
	r   io.ReaderAt
	top entry
}

func openISO9660(r io.ReaderAt) (*iso9660, error) {
	buf := make([]byte, sectorSize)
	for sector := int64(16); sector < 32; sector++ {
		if err := readFull(r, buf, sector*sectorSize); err != nil {
			return nil, err
		}
		if string(buf[1:6]) != "CD001" || buf[0] == 255 {
			break
		}
		if buf[0] != 1 {
			continue
		}
		top, _, err := isoRecord(buf[156:190])
		if err != nil {
			return nil, err
		}
		return &iso9660{r: r, top: top}, nil
	}
	return nil, fmt.Errorf("%w: no ISO 9660 volume", ErrNotDisc)
}

func (v *iso9660) root() entry { return v.top }

func (v *iso9660) list(dir entry) ([]entry, error) {
	data, err := readRanges(v.r, dir.ranges, maxDirBytes)
	if err != nil {
		return nil, err
	}
	var out []entry
	for at := 0; at < len(data); {
		if data[at] == 0 { // records do not cross sectors
			at = (at/sectorSize + 1) * sectorSize
			continue
		}
		e, n, err := isoRecord(data[at:])
		if err != nil {
			return nil, err
		}
		more := data[at+25]&0x80 != 0
		at += n
		if e.name == "\x00" || e.name == "\x01" {
			continue
		}
		// A file over 4 GiB is split over records of the same name.
		if k := len(out); k > 0 && out[k-1].icb.length == 1 && out[k-1].name == e.name {
			out[k-1].size += e.size
			out[k-1].ranges = appendRange(out[k-1].ranges, e.ranges[0])
		} else {
			out = append(out, e)
		}
		out[len(out)-1].icb.length = 0
		if more {
			out[len(out)-1].icb.length = 1
		}
	}
	return out, nil
}

// isoRecord reads one directory record and returns its length.
func isoRecord(b []byte) (entry, int, error) {
	if len(b) < 34 || int(b[0]) < 34 || int(b[0]) > len(b) || 33+int(b[32]) > int(b[0]) {
		return entry{}, 0, fmt.Errorf("%w: bad ISO 9660 record", errCorrupt)
	}
	name := string(b[33 : 33+int(b[32])])
	if len(name) > 1 {
		name, _, _ = strings.Cut(name, ";")
		name = strings.TrimSuffix(name, ".")
	}
	size := int64(binary.LittleEndian.Uint32(b[10:]))
	return entry{
		name: name,
		dir:  b[25]&2 != 0,
		size: size,
		// An empty file keeps its range, so list can rely on one.
		ranges: []Range{{int64(binary.LittleEndian.Uint32(b[2:])) * sectorSize, size}},
	}, int(b[0]), nil
}
