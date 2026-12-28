package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
	"github.com/Silo-Server/silo-server/internal/fspath"
	"github.com/Silo-Server/silo-server/internal/naming"
)

func TestDiscImageInMovieLibrary(t *testing.T) {
	image := disctest.DVD(t, "Film Name (1999).iso")
	root := t.TempDir()
	at := filepath.Join(root, filepath.Base(image))
	if err := os.Rename(image, at); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "installer.iso"), make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	walk := func(mode walkMode) []string {
		t.Helper()
		var files []string
		if err := walkLogicalTree(t.Context(), root, root, mode, map[string]struct{}{}, nil, &files, nil, nil, fspath.ReadDirBatched); err != nil {
			t.Fatal(err)
		}
		return files
	}
	main, extra := filepath.Join(at, "Film Name (1999).mpg"), filepath.Join(at, "Extras", "Title 03.mpg")
	files := walk(walkModeMovie)
	if !slices.Equal(files, []string{extra, main}) {
		t.Fatalf("the walk found %q", files)
	}
	if other := walk(walkModeVideo); len(other) != 0 {
		t.Errorf("another library cataloged %q", other)
	}

	scoped, failures, _, err := collectLogicalFilePathsAndSidecars(t.Context(), []string{at}, "movies", []string{root})
	if err != nil || len(failures) != 0 || !slices.Contains(scoped, main) || !slices.Contains(scoped, extra) {
		t.Errorf("a scan of the image alone found %q (failed %q): %v", scoped, failures, err)
	}

	extras := newExtrasClassifier("movies", []string{root}, []string{root}, files)
	if _, ok := extras.classify(main); ok {
		t.Error("the main title was taken for an extra")
	}
	if _, ok := extras.classify(extra); !ok {
		t.Error("the extra was taken for a movie")
	}

	// Lookups beside the title see an empty folder and not an error.
	if entries, err := fspath.ReadDir(at); err != nil || len(entries) != 0 {
		t.Errorf("listing the image: %v, %v", entries, err)
	}
	if entries, err := fspath.ReadDir(at + "/Extras"); err != nil || len(entries) != 0 {
		t.Errorf("listing the extras: %v, %v", entries, err)
	}
	if hash, err := ComputeOSHash(main); err != nil || hash == "" {
		t.Errorf("hash %q, %v", hash, err)
	}

	probe, err := ProbeFile(t.Context(), "ffprobe", main)
	if err != nil {
		t.Fatal(err)
	}
	if probe.CodecVideo != "mpeg2video" || probe.CodecAudio != "ac3" || probe.Duration < 59 || probe.Duration > 60 || len(probe.Chapters) != 3 {
		t.Errorf("probe %+v", probe)
	}
	// The bitrate comes from the disc too, not from ffprobe's duration.
	wrong := &ProbeData{Bitrate: 54_041_074}
	applyDiscTitle(main, wrong)
	if size := discTitleSize(t, main); wrong.Bitrate < int(size*8/60_100) || wrong.Bitrate > int(size*8/59_000) {
		t.Errorf("bitrate %d for %d bytes", wrong.Bitrate, size)
	}
	// The first track is a commentary; the second is what plays.
	if a := probe.AudioTracks; len(a) != 2 || a[0].Title != "Commentary" || a[0].Language != "en" || a[0].Default || a[1].Language != "fr" || !a[1].Default {
		t.Errorf("audio %+v", a)
	}
	if a := probe.SubtitleTracks; len(a) != 2 || a[0].Title != "Commentary" || a[1].Title != "" || a[1].Language != "en" || !a[1].IndexOnly || a[1].Codec != discSubtitleCodec {
		t.Errorf("subtitles %+v", a)
	}
}

func TestDiscImageMovieIdentity(t *testing.T) {
	for _, path := range []string{
		"/m/Film Name (1999)/Film Name (1999).iso/Film Name (1999).mpg",
		"/m/Film Name (1999).iso/Film Name (1999).mpg",
		"/m/Film Name (1999)/disc.iso/disc.mpg",
	} {
		hints := naming.ParseFilename(path, "movies", "/m")
		if hints == nil || hints.Title != "Film Name" || hints.Year != 1999 {
			t.Errorf("%s: %+v", path, hints)
		}
		if v := naming.ParseVariantHints(path, "movies", "/m"); v != nil && v.EditionKey != "" {
			t.Errorf("%s: edition %q", path, v.EditionKey)
		}
	}
}

func discTitleSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := fspath.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
