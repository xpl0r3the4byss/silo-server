package discimage

import (
	"bytes"
	"testing"
)

func audioPack(id byte, substream byte) []byte {
	p := make([]byte, sectorSize)
	copy(p, []byte{0, 0, 1, 0xBA})
	copy(p[14:], []byte{0, 0, 1, id, 0, 0, 0x80, 0, 2, 0, 0, substream})
	return p
}

// The disc's numbers and the order of the video are different things.
func TestAudioFollowsTheVideo(t *testing.T) {
	video := bytes.Join([][]byte{audioPack(0xE0, 0), audioPack(0xBD, 0x20), audioPack(0xBD, 0x89), audioPack(0xBD, 0x80), audioPack(0xC1, 0), audioPack(0xBD, 0x89)}, nil)
	title := Title{Ranges: []Range{{0, int64(len(video))}}, Audio: []AudioTrack{
		{number: 0, stream: 0x80, Purpose: AudioCommentary}, {number: 1, stream: 0xC1}, {number: 2, stream: 0x89}, {number: 4, stream: 0x83},
	}}
	if err := sortAudio(bytes.NewReader(video), &title); err != nil {
		t.Fatal(err)
	}
	for number, want := range map[int]int{2: 0, 0: 1, 1: 2, 4: -1, 7: -1, -1: -1} {
		if got := title.audioIndex(number); got != want {
			t.Errorf("track %d is at %d, want %d", number, got, want)
		}
	}
	if len(title.Audio) != 3 || title.Audio[1].Purpose != AudioCommentary {
		t.Errorf("tracks %+v", title.Audio)
	}
}
