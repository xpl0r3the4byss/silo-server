package handlers

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Silo-Server/silo-server/internal/config"
	"github.com/Silo-Server/silo-server/internal/discimage"
	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
	"github.com/Silo-Server/silo-server/internal/playback"
)

func TestDiscClipsAreConvertedOnce(t *testing.T) {
	path := disctest.DVD(t, "Film (1999).iso")
	dir := t.TempDir()
	// Stands in for ffmpeg: notes each run and writes the output file.
	runs, ffmpeg := filepath.Join(dir, "runs"), filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\necho run >> '" + runs + "'\ncat > /dev/null\nsleep 0.2\nfor out; do :; done\necho video > \"$out\"\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &PlaybackHandler{PlaybackConfig: func() config.PlaybackConfig {
		return config.PlaybackConfig{TranscodeDir: dir, FFmpegPath: ffmpeg}
	}}
	count := func() int {
		b, _ := os.ReadFile(runs)
		return strings.Count(string(b), "run")
	}
	disc, _, err := discimage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var clips []string
	for clip := range discimage.Clips(f, disc, maxPreparedClips) {
		clips = append(clips, clip)
	}

	// Viewers who ask together, and one who asks later, share a conversion.
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if b, err := h.discClip(t.Context(), disc, f, path, clips[0]); err != nil || !bytes.Equal(b, []byte("video\n")) {
				t.Errorf("clip %q, %v", b, err)
			}
		})
	}
	wg.Wait()
	if _, err := h.discClip(t.Context(), disc, f, path, clips[0]); err != nil || count() != 1 {
		t.Fatalf("%d conversions of one clip, %v", count(), err)
	}

	h.prepareDiscClips(t.Context(), disc, path)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, busy := discsPreparing.Load(path); !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the clips are not ready")
		}
	}
	kept, err := filepath.Glob(filepath.Join(dir, playback.DiscMenuCacheDirName, "*.mp4"))
	if err != nil || len(kept) != len(clips) || count() != len(clips) {
		t.Fatalf("%d kept after %d conversions, want %d of each (%v)", len(kept), count(), len(clips), err)
	}

	// A new rip at the same path is another disc.
	now := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.discClip(t.Context(), disc, f, path, clips[0]); err != nil || count() != len(clips)+1 {
		t.Fatalf("%d conversions after the image changed, %v", count(), err)
	}
}
