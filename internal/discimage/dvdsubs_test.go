package discimage

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
)

// FFmpeg reads what WriteSubtitles writes: the pictures are where, when and
// in the color the disc says.
func TestDVDSubtitles(t *testing.T) {
	path := disctest.DVD(t, "Film (1999).iso")
	disc, _, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	subs := disc.Titles[0].Subtitles
	if len(subs) != 2 || !subs[0].Commentary || subs[1].Commentary || subs[0].Language != "en" || subs[1].Language != "en" {
		t.Fatalf("tracks %+v", subs)
	}
	dir := t.TempDir()
	var out bytes.Buffer
	if err := WriteSubtitles(t.Context(), &out, filepath.Join(path, "Film (1999).mpg"), 1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "en.sup"), out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Packets []struct {
			Time string `json:"pts_time"`
		}
	}
	if err := json.Unmarshal(disctest.Run(t, dir, "ffprobe", "-v", "error", "-show_packets", "-of", "json", "en.sup"), &probe); err != nil {
		t.Fatal(err)
	}
	var times []float64
	for _, p := range probe.Packets {
		at, err := strconv.ParseFloat(p.Time, 64)
		if err != nil {
			t.Fatal(err)
		}
		if len(times) == 0 || at != times[len(times)-1] {
			times = append(times, at)
		}
	}
	want := []int{disctest.Subtitles[0].Start, disctest.Subtitles[0].End, disctest.Subtitles[1].Start, disctest.Subtitles[1].End}
	if len(times) != len(want) {
		t.Fatalf("times %v, want %v", times, want)
	}
	for i, at := range times {
		if d := at - float64(want[i]); d < -0.1 || d > 0.1 {
			t.Errorf("times %v, want %v", times, want)
			break
		}
	}
	for i, s := range disctest.Subtitles {
		name := strconv.Itoa(i) + ".png"
		disctest.Run(t, dir, "ffmpeg", "-v", "error", "-copyts", "-f", "lavfi", "-i", "color=black:size=720x480:rate=2:duration=40", "-i", "en.sup",
			"-filter_complex", "[0:v][1:s]overlay,format=rgb24", "-ss", strconv.Itoa(s.Start+1), "-frames:v", "1", name)
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		m, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		c := disctest.SubtitleColor
		near := func(got uint32, want uint8) bool { d := int(got>>8) - int(want); return d > -16 && d < 16 }
		for _, at := range []image.Point{s.Box.Min.Add(image.Pt(4, 4)), s.Box.Max.Sub(image.Pt(5, 5))} {
			if r, g, b, _ := m.At(at.X, at.Y).RGBA(); !near(r, c.R) || !near(g, c.G) || !near(b, c.B) {
				t.Errorf("picture %d at %v: %d %d %d", i, at, r>>8, g>>8, b>>8)
			}
		}
		for _, at := range []image.Point{s.Box.Min.Sub(image.Pt(6, 6)), s.Box.Max.Add(image.Pt(6, 6))} {
			if r, g, b, _ := m.At(at.X, at.Y).RGBA(); r>>8 > 16 || g>>8 > 16 || b>>8 > 16 {
				t.Errorf("picture %d reaches %v", i, at)
			}
		}
	}
	if err := WriteSubtitles(t.Context(), &out, filepath.Join(path, "Film (1999).mpg"), 2); err == nil {
		t.Error("a track that does not exist was written")
	}
}

func TestTitleClockSurvivesARestart(t *testing.T) {
	var c titleClock
	c.unit(90000, 180000)
	c.unit(180000, 270000)
	if at := c.at(225000); at.Seconds() != 1.5 {
		t.Errorf("before the restart: %v", at)
	}
	c.unit(9000, 99000)
	if at := c.at(54000); at.Seconds() != 2.5 {
		t.Errorf("after the restart: %v", at)
	}
}

func TestPGSRowRuns(t *testing.T) {
	row := append(bytes.Repeat([]byte{0}, 700), 1, 1, 2, 2, 2)
	if got, want := appendPGSRow(nil, row), []byte{0, 0xC2, 0xBC, 1, 2, 2, 0, 0x83, 3, 0, 0}; !bytes.Equal(got, want) {
		t.Errorf("% x, want % x", got, want)
	}
}

func TestNTSCDiscTimeRunsSlow(t *testing.T) {
	if d := dvdTime([]byte{0x02, 0x41, 0x20, 0xC0}); d.Seconds() < 9689.6 || d.Seconds() > 9689.7 {
		t.Errorf("2:41:20 of 30 frames a second lasts %v", d)
	}
	if d := dvdTime([]byte{0x02, 0x41, 0x20, 0x40}); d.Seconds() != 9680 {
		t.Errorf("2:41:20 of 25 frames a second lasts %v", d)
	}
}
