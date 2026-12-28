package discimage

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

// SubtitleTrack is a subtitle track of a DVD title, as the disc describes it.
// Its pictures get their colors from the disc's navigation data, which the
// video does not carry, so FFmpeg cannot read the track: see WriteSubtitles.
type SubtitleTrack struct {
	// Language is an ISO 639-1 code, or empty.
	Language        string
	HearingImpaired bool
	Forced          bool
	Commentary      bool

	number int  // what the disc's programs call the track
	stream byte // substream of private stream 1, from 0x20
}

// FirstSubtitleIndex is the stream index the library lists the first of
// Title.Subtitles under. It is past any stream FFmpeg finds in the video.
const FirstSubtitleIndex = 1000

const (
	dvdSubtitleTracks = 32
	dvdClock          = 90000 // ticks per second
)

// subtitles reads the subtitle tracks of a title set whose title starts with
// pgc.
func (s *titleSet) subtitles(pgc *chain) []SubtitleTrack {
	const video, count, table, size = 0x200, 0x254, 0x256, 6
	if len(s.ifo) < table+size*dvdSubtitleTracks {
		return nil
	}
	var tracks []SubtitleTrack
	for i := range min(int(binary.BigEndian.Uint16(s.ifo[count:])), dvdSubtitleTracks) {
		control := pgc.subtitles[i]
		if control&0x80000000 == 0 {
			continue // not in this title
		}
		// The stream depends on the screen's shape.
		t := SubtitleTrack{number: i, stream: 0x20 | byte(control>>24&0x1f)}
		if s.ifo[video]>>2&3 == 3 {
			t.stream = 0x20 | byte(control>>16&0x1f)
		}
		a := s.ifo[table+size*i:]
		if letter := func(c byte) bool { return c >= 'a' && c <= 'z' }; a[0]&3 == 1 && letter(a[2]) && letter(a[3]) {
			t.Language = string(a[2:4])
		}
		switch a[5] {
		case 5, 6, 7:
			t.HearingImpaired = true
		case 9:
			t.Forced = true
		case 13, 14, 15:
			t.Commentary = true
		}
		tracks = append(tracks, t)
	}
	return tracks
}

// subtitleIndex is the place in t.Subtitles of the track the disc's programs
// call number, or -1.
func (t *Title) subtitleIndex(number int) int {
	return slices.IndexFunc(t.Subtitles, func(s SubtitleTrack) bool { return s.number == number })
}

// WriteSubtitles writes a subtitle track of the title at path, by its place
// in Title.Subtitles, in the format of Blu-ray subtitles (.sup), which
// clients draw. It reads the whole title.
func WriteSubtitles(ctx context.Context, w io.Writer, path string, track int) error {
	image, t, _, err := Lookup(path)
	if err != nil {
		return err
	}
	if track < 0 || track >= len(t.Subtitles) {
		return fmt.Errorf("%s: no subtitle track %d", path, track)
	}
	f, err := os.Open(image)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return t.writeSubtitles(ctx, w, io.NewSectionReader(newRangeReader(f, t.Ranges), 0, t.Size()), t.Subtitles[track].stream)
}

func (t *Title) writeSubtitles(ctx context.Context, w io.Writer, video io.Reader, stream byte) error {
	out := pgsWriter{w: w, width: 720, height: t.height}
	var (
		clock titleClock
		unit  []byte
		at    time.Duration // of unit
		pack  = make([]byte, sectorSize)
		in    = bufio.NewReaderSize(video, 1<<20)
	)
	for n := 0; ; n++ {
		if n%512 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := io.ReadFull(in, pack); err == io.EOF || err == io.ErrUnexpectedEOF {
			return out.finish()
		} else if err != nil {
			return err
		}
		if binary.BigEndian.Uint32(pack) != 0x1BA {
			continue
		}
		if binary.BigEndian.Uint32(pack[14:]) == 0x1BB && binary.BigEndian.Uint32(pack[38:]) == 0x1BF {
			pci := pack[45:]
			clock.unit(binary.BigEndian.Uint32(pci[0x0C:]), binary.BigEndian.Uint32(pci[0x10:]))
			continue
		}
		body, pts, stamped := substream(pack, stream)
		if body == nil {
			continue
		}
		if stamped {
			unit, at = nil, clock.at(pts)
		} else if unit == nil {
			continue // the rest of a unit whose start is missing
		}
		unit = append(unit, body...)
		if len(unit) < 4 || len(unit) < int(binary.BigEndian.Uint16(unit)) {
			continue
		}
		// A damaged picture is left out.
		if s, err := decodeSubpicture(unit); err == nil {
			show, hide, forced := displayTimes(unit)
			if err := out.show(s, t.inks, at+show, hide-show, forced); err != nil {
				return err
			}
		}
		unit = nil
	}
}

// titleClock turns the video's time stamps, which can start over within a
// title, into times from its start.
type titleClock struct {
	start, end uint32 // of the current video unit
	elapsed    time.Duration
	running    bool
}

func ticks(n int64) time.Duration { return time.Duration(n) * time.Second / dvdClock }

func (c *titleClock) unit(start, end uint32) {
	if c.running && c.end > c.start {
		c.elapsed += ticks(int64(c.end - c.start))
	}
	c.start, c.end, c.running = start, end, true
}

func (c *titleClock) at(pts uint32) time.Duration {
	return max(c.elapsed+ticks(int64(pts)-int64(c.start)), 0)
}

// substream returns what a pack holds of a substream of private stream 1,
// with its time stamp when it has one.
func substream(pack []byte, stream byte) (body []byte, pts uint32, stamped bool) {
	for at := 14 + int(pack[13]&7); at+9 < len(pack); {
		id, n := binary.BigEndian.Uint32(pack[at:]), int(binary.BigEndian.Uint16(pack[at+4:]))
		end := min(at+6+n, len(pack))
		if id>>8 != 1 || n == 0 {
			break
		}
		if start := at + 9 + int(pack[at+8]); id == 0x1BD && start < end && pack[start] == stream {
			if stamped = pack[at+7]&0x80 != 0 && at+14 <= end; stamped {
				p := pack[at+9:]
				pts = uint32(p[0]>>1&7)<<30 | uint32(p[1])<<22 | uint32(p[2]>>1)<<15 | uint32(p[3])<<7 | uint32(p[4]>>1)
			}
			return pack[start+1 : end], pts, stamped
		}
		at = end
	}
	return nil, 0, false
}

// displayTimes reads when a subpicture unit appears and disappears, from its
// time stamp. hide is not after show when the unit does not say.
func displayTimes(b []byte) (show, hide time.Duration, forced bool) {
	at := int(binary.BigEndian.Uint16(b[2:]))
	for range 16 {
		if at+4 > len(b) {
			break
		}
		when := ticks(int64(binary.BigEndian.Uint16(b[at:])) << 10)
		next := int(binary.BigEndian.Uint16(b[at+2:]))
		for c := b[at+4:]; len(c) > 0 && c[0] < 7; {
			switch c[0] {
			case 0:
				show, forced = when, true
			case 1:
				show = when
			case 2:
				hide = when
			}
			size := max(map[byte]int{3: 3, 4: 3, 5: 7, 6: 5}[c[0]], 1)
			c = c[min(size, len(c)):]
		}
		if next == at {
			break
		}
		at = next
	}
	return show, hide, forced
}
