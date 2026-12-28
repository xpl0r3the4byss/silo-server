// Package disctest authors small disc images for tests.
package disctest

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// Need skips the test when a tool is not installed.
func Need(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

// Run runs a tool in dir and returns its output.
func Run(t *testing.T, dir, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "VIDEO_FORMAT=NTSC")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, stderr.String())
	}
	return out
}

// Clip encodes a test pattern with a tone.
func Clip(t *testing.T, dir, name string, seconds int, tone string, format ...string) {
	t.Helper()
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=720x480:rate=30000/1001",
		"-f", "lavfi", "-i", "sine=frequency=" + tone + ":sample_rate=48000", "-t", strconv.Itoa(seconds)}
	Run(t, dir, "ffmpeg", append(append(args, format...), name)...)
}

// Buttons are where the buttons of the DVD's menus are, from top to bottom.
var Buttons = [3]image.Rectangle{
	image.Rect(100, 100, 400, 160), image.Rect(100, 200, 400, 260), image.Rect(100, 300, 400, 360),
}

// menu adds three buttons to a clip. They light up yellow, and red when
// pressed.
func menu(t *testing.T, dir, clip string) {
	t.Helper()
	xml := `<subpictures><stream><spu start="00:00:00.00" force="yes" highlight="yellow.png" select="red.png">`
	for i, b := range Buttons {
		xml += fmt.Sprintf(`<button name="b%d" x0="%d" y0="%d" x1="%d" y1="%d" up="b%d" down="b%d"/>`,
			i+1, b.Min.X, b.Min.Y, b.Max.X, b.Max.Y, max(i, 1), min(i+2, len(Buttons)))
	}
	for name, c := range map[string]color.NRGBA{"yellow.png": {255, 255, 0, 255}, "red.png": {255, 0, 0, 255}} {
		m := image.NewPaletted(image.Rect(0, 0, 720, 480), color.Palette{color.NRGBA{}, c})
		for _, b := range Buttons {
			in := b.Inset(10)
			for y := in.Min.Y; y < in.Max.Y; y++ {
				for x := in.Min.X; x < in.Max.X; x++ {
					m.SetColorIndex(x, y, 1)
				}
			}
		}
		var out bytes.Buffer
		if err := png.Encode(&out, m); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "menu.xml"), []byte(xml+`</spu></stream></subpictures>`), 0o600); err != nil {
		t.Fatal(err)
	}
	Run(t, dir, "sh", "-c", `spumux -m dvd menu.xml < "$1" > with-buttons.mpg && mv with-buttons.mpg "$1"`, "sh", clip)
}

// Subtitle is a subtitle picture: a solid orange box.
type Subtitle struct {
	Start, End int // seconds
	Box        image.Rectangle
}

// Subtitles are the pictures of the feature's English track.
var Subtitles = []Subtitle{{5, 8, image.Rect(200, 400, 520, 440)}, {30, 33, image.Rect(100, 380, 620, 420)}}

// SubtitleColor is the color of the subtitles.
var SubtitleColor = color.NRGBA{255, 128, 0, 255}

func subtitles(t *testing.T, dir, clip string) {
	t.Helper()
	for stream, list := range [][]Subtitle{{{10, 12, image.Rect(300, 40, 400, 60)}}, Subtitles} {
		xml := `<subpictures><stream>`
		for i, s := range list {
			m := image.NewPaletted(image.Rect(0, 0, s.Box.Dx(), s.Box.Dy()), color.Palette{SubtitleColor})
			var out bytes.Buffer
			if err := png.Encode(&out, m); err != nil {
				t.Fatal(err)
			}
			name := fmt.Sprintf("sub%d-%d.png", stream, i)
			if err := os.WriteFile(filepath.Join(dir, name), out.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			xml += fmt.Sprintf(`<spu start="00:00:%02d.00" end="00:00:%02d.00" image="%s" xoffset="%d" yoffset="%d"/>`, s.Start, s.End, name, s.Box.Min.X, s.Box.Min.Y)
		}
		if err := os.WriteFile(filepath.Join(dir, "subs.xml"), []byte(xml+`</stream></subpictures>`), 0o600); err != nil {
			t.Fatal(err)
		}
		Run(t, dir, "sh", "-c", `spumux -s "$2" -m dvd subs.xml < "$1" > subbed.mpg && mv subbed.mpg "$1"`, "sh", clip, strconv.Itoa(stream))
	}
}

// DVD builds a DVD image called name with a 60 second feature with chapters
// at 0, 20 and 40 seconds, and a 35 second extra and a 5 second logo that
// share a title set with the feature.
//
// The feature has an English commentary and then a French audio track, which
// Play chooses.
//
// Its subtitles are a commentary track and an English one, which Play chooses
// and whose pictures are Subtitles.
//
// Play goes through a 4 second warning, a title of its own, to the feature.
//
// The disc starts with the logo and goes to its main menu, which has the
// buttons Play, Scenes and Extra. Scenes opens a second menu with a button
// for each of the last two chapters and one to go back. The main menu loops,
// the second one holds its last picture. Titles return to the main menu.
func DVD(t *testing.T, name string) string {
	t.Helper()
	Need(t, "dvdauthor", "spumux", "xorriso", "ffmpeg", "ffprobe")
	dir := t.TempDir()
	for clip, spec := range map[string]struct {
		seconds int
		tone    string
	}{"feature.mpg": {60, "440"}, "extra.mpg": {35, "880"}, "logo.mpg": {5, "220"}, "warning.mpg": {4, "330"}, "menu.mpg": {5, "660"}, "scenes.mpg": {3, "550"}} {
		Clip(t, dir, clip, spec.seconds, spec.tone, "-target", "ntsc-dvd")
	}
	// The feature's first audio track is a commentary.
	Run(t, dir, "ffmpeg", "-v", "error", "-y", "-i", "feature.mpg", "-map", "0:v", "-map", "0:a", "-map", "0:a", "-c", "copy", "-f", "dvd", "two.mpg")
	subtitles(t, dir, "two.mpg")
	menu(t, dir, "menu.mpg")
	menu(t, dir, "scenes.mpg")
	xml := `<dvdauthor dest="disc"><vmgm><fpc>jump title 1;</fpc></vmgm><titleset>
<menus>
<pgc entry="root"><pre>button = g0;</pre><vob file="menu.mpg"/>
<button name="b1">{ audio = 1; subtitle = 65; jump title 4; }</button><button name="b2">jump menu 2;</button><button name="b3">jump title 3;</button>
<post>g0 = s8; jump menu 1;</post></pgc>
<pgc><pre>button = 1024;</pre><vob file="scenes.mpg" pause="inf"/>
<button name="b1">jump title 2 chapter 2;</button><button name="b2">jump title 2 chapter 3;</button><button name="b3">{ g0 = 2048; jump menu 1; }</button></pgc>
</menus>
<titles>
<audio lang="en" content="comments1"/><audio lang="fr"/>
<subpicture lang="en" content="director"/><subpicture lang="en"/>
<pgc><vob file="logo.mpg"/><post>g0 = 1024; call menu;</post></pgc>
<pgc><vob file="two.mpg" chapters="0,0:20,0:40"/><post>call menu;</post></pgc>
<pgc><vob file="extra.mpg"/><post>call menu;</post></pgc>
<pgc><vob file="warning.mpg"/><post>jump title 2;</post></pgc>
</titles></titleset></dvdauthor>`
	if err := os.WriteFile(filepath.Join(dir, "disc.xml"), []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	Run(t, dir, "dvdauthor", "-x", "disc.xml")
	path := filepath.Join(dir, name)
	Run(t, dir, "xorriso", "-as", "mkisofs", "-quiet", "-o", path, "disc")
	return path
}
