package discimage

import (
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"time"
)

// dvdTitles reads the titles of a DVD-Video disc from its navigation files.
// A title is the cells its program chains play, not whole VOB files: the
// episodes and extras of a disc often share one title set.
func dvdTitles(r io.ReaderAt, v volume) ([]Title, error) {
	_, files, err := find(v, "VIDEO_TS")
	if err != nil {
		return nil, err
	}
	load := func(name string) ([]byte, error) {
		for _, f := range files {
			if equalName(f.name, name) {
				return f.read(r)
			}
		}
		return nil, fmt.Errorf("%w: %s is missing", ErrNotDisc, name)
	}
	vmg, err := load("VIDEO_TS.IFO")
	if err != nil {
		return nil, err
	}
	if len(vmg) < 0xC8 || string(vmg[:12]) != "DVDVIDEO-VMG" {
		return nil, fmt.Errorf("%w: bad VIDEO_TS.IFO", errCorrupt)
	}
	table, err := from(vmg, int64(binary.BigEndian.Uint32(vmg[0xC4:]))*sectorSize, 8)
	if err != nil {
		return nil, err
	}
	sets := map[int]*titleSet{}
	var out []Title
	for i := range int(binary.BigEndian.Uint16(table)) {
		rec, err := from(table, int64(8+12*i), 12)
		if err != nil {
			break
		}
		number, inSet := int(rec[6]), int(rec[7])
		set, ok := sets[number]
		if !ok {
			// One unreadable title set must not hide the others.
			if ifo, err := load(fmt.Sprintf("VTS_%02d_0.IFO", number)); err == nil && len(ifo) >= 0xD0 && string(ifo[:12]) == "DVDVIDEO-VTS" {
				set = &titleSet{ifo: ifo}
				for part := 1; part <= 9; part++ {
					for _, f := range files {
						if equalName(f.name, fmt.Sprintf("VTS_%02d_%d.VOB", number, part)) {
							for _, rg := range f.ranges {
								set.vobs = appendRange(set.vobs, rg)
							}
						}
					}
				}
			}
			sets[number] = set
		}
		if set == nil {
			continue
		}
		t, err := set.title(inSet)
		if err != nil {
			continue
		}
		t.Number = i + 1
		out = append(out, t)
	}
	return out, nil
}

type titleSet struct {
	ifo  []byte
	vobs []Range
}

func (s *titleSet) title(number int) (Title, error) {
	parts, err := from(s.ifo, int64(binary.BigEndian.Uint32(s.ifo[0xC8:]))*sectorSize, 8)
	if err != nil {
		return Title{}, err
	}
	count := int(binary.BigEndian.Uint16(parts))
	if number < 1 || number > count {
		return Title{}, fmt.Errorf("%w: title %d of %d", errCorrupt, number, count)
	}
	at, err := from(parts, int64(8+4*(number-1)), 4)
	if err != nil {
		return Title{}, err
	}
	begin, end := int64(binary.BigEndian.Uint32(at)), int64(binary.BigEndian.Uint32(parts[4:]))+1
	if number < count {
		next, err := from(parts, int64(8+4*number), 4)
		if err != nil {
			return Title{}, err
		}
		end = int64(binary.BigEndian.Uint32(next))
	}

	var t Title
	starts := map[int][]time.Duration{} // program chain -> start of each program
	for ; begin+4 <= end; begin += 4 {
		part, err := from(parts, begin, 4)
		if err != nil {
			return Title{}, err
		}
		chain, program := int(binary.BigEndian.Uint16(part)), int(binary.BigEndian.Uint16(part[2:]))
		if _, seen := starts[chain]; !seen {
			programs, err := s.addChain(&t, chain)
			if err != nil {
				return Title{}, err
			}
			starts[chain] = programs
		}
		if program >= 1 && program <= len(starts[chain]) {
			t.Chapters = append(t.Chapters, starts[chain][program-1])
		}
	}
	if len(t.Ranges) == 0 {
		return Title{}, fmt.Errorf("%w: title %d is empty", errCorrupt, number)
	}
	return t, nil
}

// addChain appends the cells of a program chain to t and returns when each
// of its programs starts.
func (s *titleSet) addChain(t *Title, number int) ([]time.Duration, error) {
	table, err := from(s.ifo, int64(binary.BigEndian.Uint32(s.ifo[0xCC:]))*sectorSize, 8)
	if err != nil {
		return nil, err
	}
	pgc, err := parseChain(table, number)
	if err != nil {
		return nil, err
	}
	if len(t.Ranges) == 0 {
		t.Audio, t.Subtitles, t.inks = s.audio(pgc), s.subtitles(pgc), pgc.inks
		if t.height = 480; len(s.ifo) > 0x200 && s.ifo[0x200]>>4&3 == 1 {
			t.height = 576
		}
	}
	starts := make([]time.Duration, len(pgc.programs))
	for i, c := range pgc.cells {
		for p, cell := range pgc.programs {
			if cell == i+1 {
				starts[p] = t.Duration
			}
		}
		if c.skip {
			continue
		}
		ranges, err := slice(s.vobs, c.first*sectorSize, (c.last-c.first+1)*sectorSize)
		if err != nil {
			return nil, err
		}
		for _, r := range ranges {
			t.Ranges = appendRange(t.Ranges, r)
		}
		t.Duration += c.duration
	}
	return starts, nil
}

// chain is a program chain: cells to play in order, and the programs that
// run around them.
type chain struct {
	programs         []int // the first cell of each program, from 1
	cells            []cell
	pre, post, inner []command
	next, prev, up   int
	palette          palette
	audio            [dvdAudioTracks]byte // where each audio track is, and whether
	overlay          uint32               // the subpicture streams of overlay 0
	subtitles        [dvdSubtitleTracks]uint32
	inks             inks
	entry            byte // the kind of menu it is the entry of, or 0
}

type cell struct {
	first, last int64 // sectors of the title set's or menu's video
	duration    time.Duration
	still       byte // seconds to hold the last picture; 255 for ever
	command     int  // in inner, from 1; 0 for none
	skip        bool // another angle than the first
}

// parseChain reads program chain number, from 1, of a chain table.
func parseChain(table []byte, number int) (*chain, error) {
	if len(table) < 8 || number < 1 || number > int(binary.BigEndian.Uint16(table)) {
		return nil, fmt.Errorf("%w: program chain %d", errCorrupt, number)
	}
	ref, err := from(table, int64(8*number), 8)
	if err != nil {
		return nil, err
	}
	b, err := from(table, int64(binary.BigEndian.Uint32(ref[4:])), 0xEC)
	if err != nil {
		return nil, err
	}
	c, err := parseChainAt(b)
	if err == nil && ref[0]&0x80 != 0 {
		c.entry = ref[0] & 15
	}
	return c, err
}

func parseChainAt(b []byte) (*chain, error) {
	word := func(at int) int { return int(binary.BigEndian.Uint16(b[at:])) }
	c := &chain{
		next: word(0x9C), prev: word(0x9E), up: word(0xA0),
		palette: parsePalette(b[0xA4:0xE4]), overlay: binary.BigEndian.Uint32(b[0x1C:]),
	}
	for i := range c.subtitles {
		c.subtitles[i] = binary.BigEndian.Uint32(b[0x1C+4*i:])
	}
	for i := range c.inks {
		c.inks[i] = [3]byte(b[0xA5+4*i:])
	}
	for i := range c.audio {
		c.audio[i] = b[0x0C+2*i]
	}
	if at := word(0xE4); at != 0 {
		table, err := from(b, int64(at), 8)
		if err != nil {
			return nil, err
		}
		pos := int64(8)
		for i, list := range []*[]command{&c.pre, &c.post, &c.inner} {
			n := int64(binary.BigEndian.Uint16(table[2*i:]))
			raw, err := from(table, pos, 8*n)
			if err != nil {
				return nil, err
			}
			for j := range n {
				*list = append(*list, command(raw[8*j:8*j+8]))
			}
			pos += 8 * n
		}
	}
	programs, cells := int(b[2]), int(b[3])
	if cells == 0 {
		return c, nil
	}
	first, err := from(b, int64(word(0xE6)), int64(programs))
	if err != nil {
		return nil, err
	}
	for _, n := range first[:programs] {
		c.programs = append(c.programs, int(n))
	}
	play, err := from(b, int64(word(0xE8)), int64(24*cells))
	if err != nil {
		return nil, err
	}
	for i := range cells {
		p := play[24*i:]
		// Of the cells of an angle block only the first angle plays.
		mode, kind := p[0]>>6, p[0]>>4&3
		c.cells = append(c.cells, cell{
			first: int64(binary.BigEndian.Uint32(p[8:])), last: int64(binary.BigEndian.Uint32(p[20:])),
			duration: dvdTime(p[4:8]), still: p[2], command: int(p[3]), skip: kind == 1 && mode > 1,
		})
	}
	return c, nil
}

// dvdTime decodes a playback time: hours, minutes, seconds and frames in
// BCD, with the frame rate in the top two bits of the last byte.
func dvdTime(b []byte) time.Duration {
	bcd := func(c byte) time.Duration { return time.Duration(c>>4)*10 + time.Duration(c&15) }
	d := bcd(b[0])*time.Hour + bcd(b[1])*time.Minute + bcd(b[2])*time.Second
	frames := bcd(b[3] & 0x3f)
	if b[3]>>6 == 1 {
		return d + frames*time.Second/25
	}
	// The disc counts 30 frames to a second and plays 29.97: over a film that
	// is several seconds.
	return (d + frames*time.Second/30) * 1001 / 1000
}

// dvdEncrypted reports whether sampled packs of a title are scrambled.
func dvdEncrypted(r io.ReaderAt, t Title) (bool, error) {
	const samples = 64
	pack := make([]byte, sectorSize)
	sectors := t.Size() / sectorSize
	for i := range min(samples, sectors) {
		at, err := slice(t.Ranges, sectors*i/min(samples, sectors)*sectorSize, sectorSize)
		if err != nil {
			return false, err
		}
		if _, err := io.ReadFull(io.NewSectionReader(newRangeReader(r, at), 0, sectorSize), pack); err != nil {
			return false, err
		}
		if !slices.Equal(pack[:4], []byte{0, 0, 1, 0xBA}) {
			continue
		}
		// Audio, video and private stream 1 packets can be scrambled.
		if id := pack[17]; (id == 0xBD || id >= 0xC0 && id <= 0xEF) && pack[20]&0x30 != 0 {
			return true, nil
		}
	}
	return false, nil
}

// from returns b from off on, when at least n bytes follow.
func from(b []byte, off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > int64(len(b))-n {
		return nil, fmt.Errorf("%w: a table lies outside its file", errCorrupt)
	}
	return b[off:], nil
}
