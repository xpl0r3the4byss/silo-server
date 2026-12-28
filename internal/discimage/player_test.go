package discimage

import (
	"image/color"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
)

func TestDVDMenus(t *testing.T) {
	path := disctest.DVD(t, "Film (1999).iso")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	disc, err := Read(f, "Film (1999)")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlayer(f, disc)
	if err != nil {
		t.Fatal(err)
	}
	// Every step goes through a saved state, as it does on a server.
	must := func(s Screen, err error) Screen {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if p, err = RestorePlayer(f, disc, p.State()); err != nil {
			t.Fatal(err)
		}
		if p.Current() != s {
			t.Fatalf("restored %+v, want %+v", p.Current(), s)
		}
		return s
	}
	layout := func() *Layout {
		t.Helper()
		_, l, err := p.Clip()
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	want := func(s Screen, kind ScreenKind, title string, start float64) {
		t.Helper()
		if s.Kind != kind || s.Title != title || s.Start < start-1 || s.Start > start+1 {
			t.Fatalf("screen %+v, want %s %q at %v", s, kind, title, start)
		}
	}
	const feature, extra = "Film (1999).mpg", "Extras/Title 03.mpg"

	logo := must(p.Start())
	want(logo, ScreenClip, "", 0)
	if n := len(layout().Buttons); n != 0 {
		t.Errorf("the logo has %d buttons", n)
	}
	main := must(p.Finished())
	want(main, ScreenClip, "", 0)
	if main.Clip == logo.Clip || main.Selected != 1 {
		t.Fatalf("main menu %+v", main)
	}
	l := layout()
	if len(l.Buttons) != 3 || l.Width != 720 || l.Height != 480 {
		t.Fatalf("layout %+v", l)
	}
	for i, b := range l.Buttons {
		r := disctest.Buttons[i]
		if b.X != r.Min.X || b.Y != r.Min.Y || b.Down != min(i+2, 3) || b.Up != max(i, 1) {
			t.Errorf("button %d: %+v", i+1, b)
		}
	}
	// Only the highlighted button lights up, in the color the disc gives it.
	for _, look := range []struct {
		pressed bool
		want    color.NRGBA
	}{{false, color.NRGBA{255, 255, 0, 255}}, {true, color.NRGBA{255, 0, 0, 255}}} {
		m := l.Overlay(2, look.pressed)
		at := disctest.Buttons[1].Min
		got := m.NRGBAAt(at.X+50, at.Y+30)
		near := func(a, b uint8) bool { return max(a, b)-min(a, b) < 12 }
		if !near(got.R, look.want.R) || !near(got.G, look.want.G) || !near(got.B, look.want.B) || got.A != 255 {
			t.Errorf("pressed %v: color %v, want %v", look.pressed, got, look.want)
		}
		if other := m.NRGBAAt(disctest.Buttons[0].Min.X+50, disctest.Buttons[0].Min.Y+30); other.A != 0 {
			t.Errorf("another button is lit: %v", other)
		}
	}

	p.Highlight(3)
	if again := must(p.Finished()); again.Clip != main.Clip || again.Selected != 3 {
		t.Errorf("the main menu does not loop: %+v", again)
	}
	scenes := must(p.Press(2, l))
	want(scenes, ScreenClip, "", 0)
	if scenes.Clip == main.Clip || scenes.Hold != -1 {
		t.Fatalf("scenes menu %+v", scenes)
	}
	if back := must(p.Press(3, layout())); back.Clip != main.Clip || back.Selected != 2 {
		t.Fatalf("back from the scenes: %+v", back)
	}
	// The remote's Back returns to an earlier menu and keeps what was chosen since.
	earlier := p.State()
	must(p.Press(2, layout()))
	p.regs.system[regAudio] = 1
	to, err := RestorePlayer(f, disc, earlier)
	if err != nil {
		t.Fatal(err)
	}
	if back := must(p.Back(to)); back.Clip != main.Clip || p.regs.system[regAudio] != 1 {
		t.Fatalf("back to the main menu: %+v, audio %d", back, p.regs.system[regAudio])
	}
	p.regs.system[regAudio] = to.regs.system[regAudio]
	must(p.Press(2, layout()))
	film := must(p.Press(2, layout()))
	want(film, ScreenTitle, feature, 40)
	if !film.Chapter {
		t.Error("a scene does not count as a chapter")
	}
	if to, err = RestorePlayer(f, disc, p.State()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Back(to); err == nil {
		t.Error("back to a film was accepted")
	}

	// The menu key leaves the film, and the disc's own button starts it anew.
	want(must(p.Menu(47*time.Second)), ScreenClip, "", 0)
	film = must(p.Press(1, layout()))
	want(film, ScreenTitle, feature, 0)
	// It did not stop at the warning the disc puts in between.
	if film.Chapter {
		t.Error("Play counts as a chapter")
	}
	if film.Subtitle != 1 {
		t.Errorf("the film starts with subtitle track %d", film.Subtitle)
	}
	if s := must(p.Finished()); s.Clip != main.Clip {
		t.Errorf("after the film: %+v", s)
	}
	want(must(p.Press(3, layout())), ScreenTitle, extra, 0)

	for _, state := range []string{"", "e30", p.State()[:40]} {
		if _, err := RestorePlayer(f, disc, state); err == nil {
			t.Errorf("state %q was accepted", state)
		}
	}
}

func TestClipsReachesEveryMenu(t *testing.T) {
	path := disctest.DVD(t, "Film (1999).iso")
	disc, _, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	clips := slices.Collect(Clips(f, disc, 100))
	// The logo, the main menu, the scenes; the warning is skipped.
	if len(clips) != 3 {
		t.Fatalf("clips %v", clips)
	}
	p, err := NewPlayer(f, disc)
	if err != nil {
		t.Fatal(err)
	}
	if logo, err := p.Start(); err != nil || logo.Clip != clips[0] {
		t.Errorf("first clip %s, want the logo %s (%v)", clips[0], logo.Clip, err)
	}
	for _, clip := range clips {
		if _, err := OpenClip(f, disc, clip); err != nil {
			t.Errorf("%s: %v", clip, err)
		}
	}
	if two := slices.Collect(Clips(f, disc, 2)); len(two) != 2 {
		t.Errorf("limit 2 gave %v", two)
	}
}
