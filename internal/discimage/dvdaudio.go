package discimage

import (
	"cmp"
	"encoding/binary"
	"io"
	"slices"
)

// AudioTrack is an audio track of a title, as the disc describes it.
type AudioTrack struct {
	// Language is an ISO 639-1 code, or empty.
	Language string
	Purpose  AudioPurpose
	// number is what the disc's programs call the track.
	number int
	// stream is the track's id in the video: a private stream 1 substream or,
	// for MPEG audio, a stream id.
	stream byte
}

// AudioPurpose is what an audio track is for.
type AudioPurpose byte

const (
	AudioMain AudioPurpose = iota
	// AudioDescription describes the picture for blind viewers.
	AudioDescription
	AudioCommentary
)

const (
	dvdAudioTracks = 8
	// audioSearch is how far into a title its audio tracks are looked for.
	audioSearch = 4 << 20
)

// audio reads the audio tracks of a title set whose title starts with pgc.
func (s *titleSet) audio(pgc *chain) []AudioTrack {
	const count, table, size = 0x202, 0x204, 8
	if len(s.ifo) < table+size*dvdAudioTracks {
		return nil
	}
	var tracks []AudioTrack
	for i := range min(int(binary.BigEndian.Uint16(s.ifo[count:])), dvdAudioTracks) {
		control := pgc.audio[i]
		if control&0x80 == 0 {
			continue // not in this title
		}
		a := s.ifo[table+size*i:]
		t := AudioTrack{number: i, stream: control & 7}
		switch a[0] >> 5 {
		case 0: // AC-3
			t.stream += 0x80
		case 2, 3: // MPEG
			t.stream += 0xC0
		case 4: // LPCM
			t.stream += 0xA0
		case 6: // DTS
			t.stream += 0x88
		default:
			continue
		}
		if letter := func(c byte) bool { return c >= 'a' && c <= 'z' }; a[0]>>2&3 == 1 && letter(a[2]) && letter(a[3]) {
			t.Language = string(a[2:4])
		}
		switch a[5] {
		case 2:
			t.Purpose = AudioDescription
		case 3, 4:
			t.Purpose = AudioCommentary
		}
		tracks = append(tracks, t)
	}
	return tracks
}

// sortAudio puts the audio tracks of t in the order they first appear in its
// video. FFmpeg numbers them so, and the disc's own order can differ. Tracks
// that do not appear are dropped.
func sortAudio(r io.ReaderAt, t *Title) error {
	place := map[byte]int{}
	video := io.NewSectionReader(newRangeReader(r, t.Ranges), 0, min(t.Size(), audioSearch))
	pack := make([]byte, sectorSize)
	for len(place) < len(t.Audio) {
		if _, err := io.ReadFull(video, pack); err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		} else if err != nil {
			return err
		}
		id, ok := audioStream(pack)
		if _, seen := place[id]; !ok || seen {
			continue
		}
		if slices.ContainsFunc(t.Audio, func(a AudioTrack) bool { return a.stream == id }) {
			place[id] = len(place)
		}
	}
	t.Audio = slices.DeleteFunc(t.Audio, func(a AudioTrack) bool { _, ok := place[a.stream]; return !ok })
	slices.SortStableFunc(t.Audio, func(a, b AudioTrack) int { return cmp.Compare(place[a.stream], place[b.stream]) })
	return nil
}

// audioStream is the id of the stream a pack of DVD video holds a piece of.
func audioStream(pack []byte) (byte, bool) {
	if binary.BigEndian.Uint32(pack) != 0x1BA {
		return 0, false
	}
	at := 14 + int(pack[13]&7)
	if pack[at] != 0 || pack[at+1] != 0 || pack[at+2] != 1 {
		return 0, false
	}
	switch id := pack[at+3]; {
	case id == 0xBD:
		return pack[at+9+int(pack[at+8])], true
	case id&0xE0 == 0xC0:
		return id, true
	}
	return 0, false
}

// audioIndex is the place in the title's video of the audio track the disc's
// programs call number, or -1.
func (t *Title) audioIndex(number int) int {
	return slices.IndexFunc(t.Audio, func(a AudioTrack) bool { return a.number == number })
}
