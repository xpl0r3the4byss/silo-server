package discimage

import (
	"encoding/binary"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

// blurayTitles reads a Blu-ray's playlists. Each is a title: the clips it
// plays, in order.
//
// A clip is taken whole. A playlist that plays part of a clip, as on TV
// discs that keep several episodes in one, shows all of it.
func blurayTitles(r io.ReaderAt, v volume) ([]Title, error) {
	_, playlists, err := find(v, "BDMV", "PLAYLIST")
	if err != nil {
		return nil, err
	}
	_, streams, err := find(v, "BDMV", "STREAM")
	if err != nil {
		return nil, err
	}
	clips := make(map[string][]Range, len(streams))
	for _, s := range streams {
		if name, ok := strings.CutSuffix(strings.ToLower(s.name), ".m2ts"); ok {
			clips[name] = s.ranges
		}
	}
	var out []Title
	for _, p := range playlists {
		if !strings.EqualFold(path.Ext(p.name), ".mpls") {
			continue
		}
		data, err := p.read(r)
		if err != nil {
			return nil, err
		}
		// One unreadable playlist must not hide the others.
		if t, err := playlistTitle(data, clips); err == nil {
			t.Number = len(out) + 1
			out = append(out, t)
		}
	}
	return out, nil
}

func playlistTitle(b []byte, clips map[string][]Range) (Title, error) {
	if len(b) < 20 || string(b[:4]) != "MPLS" {
		return Title{}, fmt.Errorf("%w: bad playlist", errCorrupt)
	}
	list, err := from(b, int64(binary.BigEndian.Uint32(b[8:])), 10)
	if err != nil {
		return Title{}, err
	}
	marks, err := from(b, int64(binary.BigEndian.Uint32(b[12:])), 6)
	if err != nil {
		return Title{}, err
	}
	const clock = 45000
	ticks := func(n uint32) time.Duration { return time.Duration(n) * time.Second / clock }
	type item struct {
		start time.Duration
		in    uint32
	}
	var t Title
	var items []item
	seen := map[string]int{}
	at := int64(10)
	for range binary.BigEndian.Uint16(list[6:]) {
		rec, err := from(list, at, 22)
		if err != nil {
			return Title{}, err
		}
		at += 2 + int64(binary.BigEndian.Uint16(rec))
		name := strings.ToLower(string(rec[2:7]))
		in, out := binary.BigEndian.Uint32(rec[14:]), binary.BigEndian.Uint32(rec[18:])
		ranges, ok := clips[name]
		if !ok || len(ranges) == 0 || out < in {
			return Title{}, fmt.Errorf("%w: clip %s", errCorrupt, name)
		}
		// Menu backgrounds loop a clip hundreds of times.
		if seen[name]++; seen[name] > 2 {
			return Title{}, fmt.Errorf("%w: looping playlist", errCorrupt)
		}
		items = append(items, item{t.Duration, in})
		for _, rg := range ranges {
			t.Ranges = appendRange(t.Ranges, rg)
		}
		t.Duration += ticks(out - in)
	}
	if len(t.Ranges) == 0 {
		return Title{}, fmt.Errorf("%w: empty playlist", errCorrupt)
	}
	for i := range int(binary.BigEndian.Uint16(marks[4:])) {
		m, err := from(marks, int64(6+14*i), 14)
		if err != nil {
			break
		}
		index, when := int(binary.BigEndian.Uint16(m[2:])), binary.BigEndian.Uint32(m[4:])
		if m[1] == 1 && index < len(items) && when >= items[index].in {
			t.Chapters = append(t.Chapters, items[index].start+ticks(when-items[index].in))
		}
	}
	return t, nil
}

// blurayEncrypted reports whether a title's transport stream is scrambled.
// AACS leaves only the first 16 bytes of each 6144-byte unit readable, so
// the sync bytes of the packets after the first are lost.
func blurayEncrypted(r io.ReaderAt, t Title) (bool, error) {
	const unit, packet = 6144, 192
	if t.Size() < unit {
		return false, nil
	}
	buf := make([]byte, unit)
	if _, err := io.ReadFull(io.NewSectionReader(newRangeReader(r, t.Ranges), 0, unit), buf); err != nil {
		return false, err
	}
	for at := packet + 4; at < unit; at += packet {
		if buf[at] != 0x47 {
			return true, nil
		}
	}
	return false, nil
}
