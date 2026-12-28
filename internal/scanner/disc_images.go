package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/Silo-Server/silo-server/internal/discimage"
	"github.com/Silo-Server/silo-server/internal/fspath"
)

// IsDiscImage reports whether path names a disc image, which movie libraries
// catalog as its main title and its extras (internal/discimage). Other
// libraries skip images: nothing on a disc says which title is which episode.
func IsDiscImage(path string) bool { return discimage.IsImage(path) && !SkippedFileName(path) }

// discImageTitles returns the paths of the titles in a disc image. An image
// Silo cannot use has none, and the reason is logged.
func discImageTitles(ctx context.Context, path string) []string {
	disc, _, err := discimage.Open(fspath.Decode(path))
	if err != nil {
		level := slog.LevelWarn
		if errors.Is(err, discimage.ErrNotDisc) {
			level = slog.LevelDebug // an installer or a data disc
		}
		slog.Log(ctx, level, "scanner: skipped disc image", "component", "scanner", "path", path, "error", err)
		return nil
	}
	titles := make([]string, len(disc.Titles))
	for i, t := range disc.Titles {
		titles[i] = filepath.Join(path, fspath.Encode(filepath.FromSlash(t.Name)))
	}
	return titles
}

// applyDiscTitle replaces what ffprobe guesses about a disc title with what
// the disc says. The streams of a disc carry no chapters, and their clock can
// restart within a title, which makes a duration read from it wrong.
func applyDiscTitle(filePath string, probe *ProbeData) {
	if probe == nil || !fspath.IsDiscTitle(filePath) {
		return
	}
	_, title, _, err := discimage.Lookup(fspath.Decode(filePath))
	if err != nil {
		return
	}
	probe.Duration = int(title.Duration.Seconds())
	if ms := title.Duration.Milliseconds(); ms > 0 {
		// ffprobe divides the size by the duration it guessed.
		probe.Bitrate = int(title.Size() * 8 / ms)
	}
	applyDiscAudio(title.Audio, probe.AudioTracks)
	applyDiscSubtitles(title.Subtitles, probe)
	probe.Chapters = make([]ChapterInfo, 0, len(title.Chapters))
	for i, start := range title.Chapters {
		end := title.Duration
		if i+1 < len(title.Chapters) {
			end = title.Chapters[i+1]
		}
		if end <= start {
			continue
		}
		probe.Chapters = append(probe.Chapters, ChapterInfo{
			Index:        len(probe.Chapters),
			Title:        fmt.Sprintf("Chapter %02d", len(probe.Chapters)+1),
			StartSeconds: start.Seconds(),
			EndSeconds:   end.Seconds(),
			Source:       chapterSourceEmbedded,
		})
	}
}

// applyDiscAudio names the audio tracks of a disc title. The video itself says
// neither their languages nor which one is a commentary, and on some discs
// that is the first.
func applyDiscAudio(disc []discimage.AudioTrack, tracks []AudioTrackInfo) {
	if len(disc) != len(tracks) {
		return
	}
	hasDefault := false
	for i, d := range disc {
		t := &tracks[i]
		if d.Language != "" {
			t.Language = d.Language
		}
		switch d.Purpose {
		case discimage.AudioCommentary:
			t.Title, t.EmbeddedTitle = "Commentary", "Commentary"
		case discimage.AudioDescription:
			t.Title, t.EmbeddedTitle = "Audio Description", "Audio Description"
		}
		t.Default = d.Purpose == discimage.AudioMain && !hasDefault
		hasDefault = hasDefault || t.Default
	}
}

// discSubtitleCodec is the codec disc subtitles are served in
// (discimage.WriteSubtitles).
const discSubtitleCodec = "hdmv_pgs_subtitle"

// applyDiscSubtitles lists the subtitle tracks of a DVD title. ffprobe only
// finds those that appear early in the video, and knows nothing about them.
func applyDiscSubtitles(disc []discimage.SubtitleTrack, probe *ProbeData) {
	if len(disc) == 0 {
		return
	}
	probe.SubtitleTracks = make([]SubtitleTrackInfo, len(disc))
	for i, d := range disc {
		t := SubtitleTrackInfo{
			Index:    discimage.FirstSubtitleIndex + i,
			Language: d.Language, Codec: discSubtitleCodec, IndexOnly: true,
			Forced: d.Forced, HearingImpaired: d.HearingImpaired,
		}
		if d.Commentary {
			t.Title, t.EmbeddedTitle = "Commentary", "Commentary"
		}
		probe.SubtitleTracks[i] = t
	}
}
