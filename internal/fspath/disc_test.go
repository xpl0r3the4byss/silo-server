package fspath

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
	"github.com/Silo-Server/silo-server/internal/mediacontainer"
)

func TestDiscTitle(t *testing.T) {
	image := disctest.DVD(t, "Film (1999).iso")
	main := filepath.Join(image, "Film (1999).mpg")
	extra := filepath.Join(image, "Extras", "Title 03.mpg")

	info, err := Stat(main)
	if err != nil || !info.Mode().IsRegular() || info.Name() != "Film (1999).mpg" {
		t.Fatalf("Stat = %v, %v", info, err)
	}
	if _, err := Stat(filepath.Join(image, "Extras", "Title 99.mpg")); !os.IsNotExist(err) {
		t.Errorf("a title the disc lacks: %v, want not exist", err)
	}
	if _, err := Open(main); !errors.Is(err, ErrDiscTitle) {
		t.Errorf("Open = %v, want ErrDiscTitle", err)
	}
	if got, err := EvalSymlinks(main); err != nil || !strings.HasSuffix(got, "Film (1999).iso/Film (1999).mpg") {
		t.Errorf("EvalSymlinks = %q, %v", got, err)
	}
	f, err := OpenReader(t.Context(), main)
	if err != nil {
		t.Fatal(err)
	}
	pack := make([]byte, 4)
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, 4), pack); err != nil || string(pack) != "\x00\x00\x01\xba" {
		t.Errorf("the title starts with % x, %v", pack, err)
	}
	_ = f.Close()

	duration := func(args ...string) float64 {
		t.Helper()
		out, err := CommandContext(t.Context(), "ffprobe", append([]string{"-v", "error", "-of", "csv=p=0", "-show_entries", "format=duration"}, args...)...).Output()
		if err != nil {
			t.Fatalf("ffprobe %v: %v", args, err)
		}
		n, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		return n
	}
	// As a caller launches it bare, and as the scanner does with its own
	// restrictions.
	if n := duration(main); n < 58 || n > 62 {
		t.Errorf("the feature lasts %.1fs", n)
	}
	if n := duration("-protocol_whitelist", "file", "-format_whitelist", mediacontainer.FormatWhitelist(), extra); n < 33 || n > 37 {
		t.Errorf("the extra lasts %.1fs", n)
	}
	// Seeking and decoding, with a second, ordinary input.
	plain := filepath.Join(filepath.Dir(image), "logo.mpg")
	if out, err := CommandContext(t.Context(), "ffmpeg", "-v", "error", "-xerror", "-ss", "40", "-i", main, "-i", plain,
		"-map", "0:v", "-map", "1:a", "-t", "2", "-f", "null", "-").CombinedOutput(); err != nil {
		t.Errorf("ffmpeg: %v\n%s", err, out)
	}
}

func TestFolderNamedLikeAnImage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Folder.iso", "Film.mkv")
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := Stat(file); err != nil || info.Size() != 1 {
		t.Errorf("Stat = %v, %v", info, err)
	}
	if f, err := Open(file); err != nil {
		t.Error(err)
	} else {
		_ = f.Close()
	}
}
