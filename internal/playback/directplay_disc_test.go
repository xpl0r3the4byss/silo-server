package playback

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
	"github.com/Silo-Server/silo-server/internal/fspath"
)

func TestServeDirectPlayDiscTitle(t *testing.T) {
	title := filepath.Join(disctest.DVD(t, "Film (1999).iso"), "Film (1999).mpg")
	info, err := fspath.Stat(title)
	if err != nil {
		t.Fatal(err)
	}
	get := func(rng string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		if err := ServeDirectPlay(w, r, title); err != nil {
			t.Fatal(err)
		}
		return w
	}
	whole := get("")
	if whole.Code != http.StatusOK || int64(whole.Body.Len()) != info.Size() || whole.Header().Get("ETag") == "" {
		t.Fatalf("status %d, %d of %d bytes, ETag %q", whole.Code, whole.Body.Len(), info.Size(), whole.Header().Get("ETag"))
	}
	part := get("bytes=2048-4095")
	if part.Code != http.StatusPartialContent || part.Body.String() != whole.Body.String()[2048:4096] {
		t.Errorf("a range answered %d with %d bytes", part.Code, part.Body.Len())
	}
}

func TestServeDiscSubtitles(t *testing.T) {
	title := filepath.Join(disctest.DVD(t, "Film (1999).iso"), "Film (1999).mpg")
	dir := t.TempDir()
	cache := NewSubtitleCache(func() string { return dir })
	get := func(windowed bool) []byte {
		w := httptest.NewRecorder()
		opts := StreamExtractOpts{InputPath: title, TrackIndex: 1, SourceCodec: subtitleCodecPGSFFmpeg,
			Embedded: &EmbeddedSubtitleRef{MediaFileID: 1, StreamIndex: 1001, Codec: subtitleCodecPGSFFmpeg, IndexOnly: true}}
		if windowed {
			opts.AllowWindow, opts.SeekSeconds, opts.DurationSeconds = true, 25, 10
		}
		if err := cache.ServeExtract(w, httptest.NewRequest(http.MethodGet, "/", nil), opts, StreamExtractSubtitle); err != nil {
			t.Fatal(err)
		}
		return w.Body.Bytes()
	}
	// The window comes first, before anything is cached.
	window, whole := get(true), get(false)
	if !bytes.HasPrefix(whole, []byte("PG")) || !bytes.Equal(whole, get(false)) {
		t.Errorf("whole track: %d bytes", len(whole))
	}
	if !bytes.HasPrefix(window, []byte("PG")) || len(window) > len(whole) {
		t.Errorf("window of %d of %d bytes", len(window), len(whole))
	}
}
