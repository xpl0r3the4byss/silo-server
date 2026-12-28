package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Silo-Server/silo-server/internal/discimage"
	"github.com/Silo-Server/silo-server/internal/fspath"
	"github.com/Silo-Server/silo-server/internal/playback"
)

// Converted menu clips are kept, and the rest of a disc's clips are converted
// while its first one plays: a menu that has to wait for a conversion does not
// feel like one.

const (
	// discClipVersion changes when convertDiscClip's output does.
	discClipVersion   = "1"
	maxDiscClipCache  = 1 << 30
	maxPreparedClips  = 100
	discPrepareBudget = 10 * time.Minute
)

// discClipKey names a clip of an image as it is now.
func discClipKey(info fs.FileInfo, path, clip string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d\x00%d\x00%s", discClipVersion, path, info.Size(), info.ModTime().UnixNano(), clip))
	return hex.EncodeToString(sum[:16]) + ".mp4"
}

func (h *PlaybackHandler) discClipDir() string {
	if dir := h.playbackConfig().TranscodeDir; dir != "" {
		return filepath.Join(dir, playback.DiscMenuCacheDirName)
	}
	return ""
}

// discClip returns a clip from the cache, or converts and keeps it. Requests
// for the same clip share one conversion, which goes on when a viewer leaves.
func (h *PlaybackHandler) discClip(ctx context.Context, disc *discimage.Disc, f *os.File, path, clip string) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	key := discClipKey(info, path, clip)
	file := ""
	if dir := h.discClipDir(); dir != "" {
		file = filepath.Join(dir, key)
		if b, err := os.ReadFile(file); err == nil {
			now := time.Now()
			_ = os.Chtimes(file, now, now)
			return b, nil
		}
	}
	// The conversion outlives the request, and so needs the image open itself.
	done := discClipFlights.DoChan(key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discPrepareBudget)
		defer cancel()
		image, err := fspath.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = image.Close() }()
		video, err := discimage.OpenClip(image, disc, clip)
		if err != nil {
			return nil, err
		}
		select {
		case discClipJobs <- struct{}{}:
			defer func() { <-discClipJobs }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		b, err := convertDiscClip(ctx, h.playbackConfig().FFmpegPath, video)
		if err == nil && file != "" {
			if err := keepDiscClip(file, b); err != nil {
				slog.WarnContext(ctx, "disc menu clip not kept", "component", "playback", "error", err)
			}
		}
		return b, err
	})
	select {
	case r := <-done:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.([]byte), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// keepDiscClip adds a clip to the cache and drops the least recently used.
func keepDiscClip(file string, b []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	part, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return err
	}
	_, err = part.Write(b)
	if closeErr := part.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(part.Name(), file)
	}
	if err != nil {
		_ = os.Remove(part.Name())
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var kept []fs.FileInfo
	var size int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		if filepath.Ext(e.Name()) == ".part" {
			if time.Since(info.ModTime()) > time.Hour { // left by a crash
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
			continue
		}
		kept, size = append(kept, info), size+info.Size()
	}
	slices.SortFunc(kept, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, info := range kept {
		if size <= maxDiscClipCache {
			break
		}
		if info.Name() != filepath.Base(file) && os.Remove(filepath.Join(dir, info.Name())) == nil {
			size -= info.Size()
		}
	}
	return nil
}

// prepareDiscClips converts the clips a viewer can reach from the disc's
// start, nearest first and one at a time.
func (h *PlaybackHandler) prepareDiscClips(ctx context.Context, disc *discimage.Disc, path string) {
	if h.discClipDir() == "" {
		return
	}
	if _, busy := discsPreparing.LoadOrStore(path, true); busy {
		return
	}
	go func() {
		defer discsPreparing.Delete(path)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discPrepareBudget)
		defer cancel()
		f, err := fspath.Open(path)
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		for clip := range discimage.Clips(f, disc, maxPreparedClips) {
			if ctx.Err() != nil {
				return
			}
			if _, err := h.discClip(ctx, disc, f, path, clip); err != nil {
				slog.InfoContext(ctx, "disc menu clip not prepared", "component", "playback", "clip", clip, "error", err)
			}
		}
	}()
}

var discsPreparing sync.Map // image path -> true
