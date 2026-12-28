package discimage

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
)

// probe reads a title with ffprobe straight from the image.
func probe(t *testing.T, image string, title Title) (seconds float64, streams int) {
	t.Helper()
	url, protocols, err := FFmpegInput(image, title)
	if err != nil {
		t.Fatal(err)
	}
	out := disctest.Run(t, "", "ffprobe", "-v", "error", "-protocol_whitelist", protocols, "-of", "json", "-show_format", "-show_streams", url)
	var got struct {
		Format  struct{ Duration string }
		Streams []struct{ Index int }
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	seconds, _ = strconv.ParseFloat(got.Format.Duration, 64)
	return seconds, len(got.Streams)
}

func near(got, want, slack time.Duration) bool { return got > want-slack && got < want+slack }

func TestDVD(t *testing.T) {
	// The name holds every character the FFmpeg URLs treat specially.
	image := disctest.DVD(t, `It's a | Movie, Too (1999).iso`)
	disc, _, err := Open(image)
	if err != nil {
		t.Fatal(err)
	}
	if disc.Kind != DVD || len(disc.Titles) != 2 {
		t.Fatalf("got %s with titles %+v; want a DVD with the feature and the extra", disc.Kind, disc.Titles)
	}
	main, extra := disc.Titles[0], disc.Titles[1]
	if main.Name != `It's a | Movie, Too (1999).mpg` || extra.Name != "Extras/Title 03.mpg" {
		t.Errorf("names %q, %q", main.Name, extra.Name)
	}
	if !near(main.Duration, time.Minute, time.Second) || !near(extra.Duration, 35*time.Second, time.Second) {
		t.Errorf("durations %v, %v", main.Duration, extra.Duration)
	}
	if len(main.Chapters) != 3 || !near(main.Chapters[1], 20*time.Second, time.Second) || !near(main.Chapters[2], 40*time.Second, time.Second) {
		t.Errorf("chapters %v", main.Chapters)
	}
	for _, title := range disc.Titles {
		if seconds, streams := probe(t, image, title); streams < 2 || !near(time.Duration(seconds*1e9), title.Duration, 2*time.Second) {
			t.Errorf("%s: ffprobe read %d streams of %.1fs, want %v", title.Name, streams, seconds, title.Duration)
		}
		checkReader(t, image, title)
	}
	// The concat form, for a title in several pieces. It cannot name a |.
	half := main.Ranges[0].Length / 2 / sectorSize * sectorSize
	split := main
	split.Ranges = []Range{{main.Ranges[0].Start, half}, {main.Ranges[0].Start + half, main.Ranges[0].Length - half}}
	if _, _, err := FFmpegInput(image, split); err == nil {
		t.Error("a title in pieces was accepted from an image with | in its path")
	}
	plain := filepath.Join(filepath.Dir(image), "It's a Movie, Too (1999).iso")
	if err := os.Rename(image, plain); err != nil {
		t.Fatal(err)
	}
	if seconds, _ := probe(t, plain, split); !near(time.Duration(seconds*1e9), time.Minute, 2*time.Second) {
		t.Errorf("a title in two pieces read as %.1fs", seconds)
	}
}

// checkReader checks that Go reads the same bytes FFmpeg is pointed at.
func checkReader(t *testing.T, image string, title Title) {
	t.Helper()
	f, err := OpenTitle(filepath.Join(image, filepath.FromSlash(title.Name)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	info, _ := f.Stat()
	if info.Size() != title.Size() || info.IsDir() || info.Name() != filepath.Base(title.Name) {
		t.Errorf("%s: described as %s, %d bytes", title.Name, info.Name(), info.Size())
	}
	raw, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, r := range title.Ranges {
		want = append(want, raw[r.Start:r.End()]...)
	}
	got, err := io.ReadAll(io.NewSectionReader(f, 0, info.Size()))
	if err != nil || sha256.Sum256(got) != sha256.Sum256(want) {
		t.Errorf("%s: read %d bytes that differ from the image (%v)", title.Name, len(got), err)
	}
}

func TestScrambledDVDIsRefused(t *testing.T) {
	image := disctest.DVD(t, "locked.iso")
	disc, _, err := Open(image)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range disc.Titles[0].Ranges {
		for at := r.Start; at < r.End(); at += sectorSize {
			raw[at+20] |= 0x30
		}
	}
	if _, err := Read(bytes.NewReader(raw), "locked.iso"); !errors.Is(err, ErrEncrypted) {
		t.Errorf("got %v, want ErrEncrypted", err)
	}
}

func mpls(chapters []uint32, clips map[string]uint32, order ...string) []byte {
	be16 := binary.BigEndian.AppendUint16
	be32 := binary.BigEndian.AppendUint32
	list := be16(be16(make([]byte, 2), uint16(len(order))), 0)
	for _, name := range order {
		item := append([]byte(name), "M2TS"...)
		item = append(item, 0, 1, 0)
		item = be32(be32(item, 45000), 45000+clips[name]*45000)
		list = append(be16(list, uint16(len(item))), item...)
	}
	marks := be16(nil, uint16(len(chapters)))
	for _, s := range chapters {
		marks = append(be32(append(marks, 0, 1, 0, 0), 45000+s*45000), make([]byte, 6)...)
	}
	b := append([]byte("MPLS0200"), be32(be32(nil, 20), uint32(20+4+len(list)))...)
	b = append(b, make([]byte, 4)...)
	b = append(be32(b, uint32(len(list))), list...)
	return append(be32(b, uint32(len(marks))), marks...)
}

func TestBluray(t *testing.T) {
	disctest.Need(t, "hdiutil", "ffmpeg", "ffprobe")
	dir := t.TempDir()
	for _, d := range []string{"PLAYLIST", "STREAM"} {
		if err := os.MkdirAll(filepath.Join(dir, "disc", "BDMV", d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	m2ts := []string{"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "ac3", "-f", "mpegts", "-mpegts_m2ts_mode", "1"}
	clips := map[string]uint32{"00001": 40, "00002": 32, "00003": 1}
	for name, seconds := range clips {
		disctest.Clip(t, dir, filepath.Join("disc/BDMV/STREAM", name+".m2ts"), int(seconds), "440", m2ts...)
	}
	loop := make([]string, 100)
	for i := range loop {
		loop[i] = "00003"
	}
	for name, data := range map[string][]byte{
		"00000.mpls": mpls(nil, clips, loop...), // a menu loop, longer than the feature
		"00800.mpls": mpls([]uint32{0, 10, 30}, clips, "00001"),
		"00801.mpls": mpls(nil, clips, "00002"),
		"00802.mpls": mpls([]uint32{0}, clips, "00001"), // the feature again
	} {
		if err := os.WriteFile(filepath.Join(dir, "disc/BDMV/PLAYLIST", name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	image := filepath.Join(dir, "Film (2008).iso")
	disctest.Run(t, dir, "hdiutil", "makehybrid", "-quiet", "-udf", "-o", image, "disc")
	disc, _, err := Open(image)
	if err != nil {
		t.Fatal(err)
	}
	if disc.Kind != Bluray || len(disc.Titles) != 2 {
		t.Fatalf("got %s with titles %+v", disc.Kind, disc.Titles)
	}
	main := disc.Titles[0]
	if main.Name != "Film (2008).m2ts" || main.Duration != 40*time.Second || len(main.Chapters) != 3 || main.Chapters[2] != 30*time.Second {
		t.Errorf("main title %+v", main)
	}
	for _, title := range disc.Titles {
		if seconds, streams := probe(t, image, title); streams < 2 || !near(time.Duration(seconds*1e9), title.Duration, 2*time.Second) {
			t.Errorf("%s: ffprobe read %d streams of %.1fs", title.Name, streams, seconds)
		}
		checkReader(t, image, title)
	}
}

func TestSplit(t *testing.T) {
	for path, want := range map[string][2]string{
		"/m/A (1999).iso/A (1999).mpg": {"/m/A (1999).iso", "A (1999).mpg"},
		"/m/A.ISO/Extras/Title 02.mpg": {"/m/A.ISO", "Extras/Title 02.mpg"},
		"/m/A.iso":                     {},
		"/m/A.iso/":                    {},
		"/m/.isolated/A.mkv":           {},
		"/m/A.iso.mkv":                 {},
	} {
		image, name, ok := Split(path)
		if image != want[0] || name != want[1] || ok != (want[0] != "") {
			t.Errorf("Split(%q) = %q, %q, %v", path, image, name, ok)
		}
	}
}

func TestRangeReader(t *testing.T) {
	r := newRangeReader(bytes.NewReader([]byte("..abc..de.fghi")), []Range{{2, 3}, {7, 2}, {10, 4}})
	if err := iotest.TestReader(io.NewSectionReader(r, 0, 9), []byte("abcdefghi")); err != nil {
		t.Error(err)
	}
}

// FuzzRead feeds damaged images to the parsers: they must fail, not panic.
func FuzzRead(f *testing.F) {
	f.Add(make([]byte, 300*sectorSize), 5)
	f.Fuzz(func(_ *testing.T, data []byte, _ int) {
		_, _ = Read(bytes.NewReader(data), "x.iso")
		_, _ = playlistTitle(data, map[string][]Range{"00001": {{0, 1}}})
		if len(data) >= 0xD0 {
			set := &titleSet{ifo: data, vobs: []Range{{0, 1 << 30}}}
			_, _ = set.title(1)
		}
	})
}
