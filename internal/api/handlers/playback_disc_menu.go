package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Silo-Server/silo-server/internal/discimage"
	"github.com/Silo-Server/silo-server/internal/fspath"
	"github.com/Silo-Server/silo-server/internal/models"
)

// The menus of a disc image. The disc's own programs run here, one step per
// request, and the client shows what they ask for: a clip with buttons drawn
// over it, or one of the disc's titles, which plays like any other file. The
// state between steps travels with the client, so any node can answer.

// DiscMenuAction is what happened on the client.
type DiscMenuAction string

const (
	// DiscMenuStart inserts the disc.
	DiscMenuStart DiscMenuAction = "start"
	// DiscMenuFinished is the end of the clip or title, and of its hold.
	DiscMenuFinished DiscMenuAction = "finished"
	// DiscMenuPress activates a button.
	DiscMenuPress DiscMenuAction = "press"
	// DiscMenuMenu is the menu key.
	DiscMenuMenu DiscMenuAction = "menu"
	// DiscMenuBack returns to a menu shown before.
	DiscMenuBack DiscMenuAction = "back"
)

// DiscMenuCommand is one step of a disc's menus.
type DiscMenuCommand struct {
	FileID   int
	State    string
	Action   DiscMenuAction
	Button   int
	Position float64
	// BackTo is the state of the menu to return to.
	BackTo string
}

// DiscMenuView is what to show next.
type DiscMenuView struct {
	State  string
	Screen discimage.Screen
	// Clip is what lies over a clip, and nil for any other screen.
	Clip *DiscMenuClip
	// Title is the catalog's file for a title.
	Title *DiscMenuTitle
}

// DiscMenuClip is a clip's buttons with their pictures.
type DiscMenuClip struct {
	Layout  *discimage.Layout
	Buttons []DiscMenuButtonLook
}

// DiscMenuButtonLook holds a button's PNG pictures while it is highlighted
// and while it is pressed.
type DiscMenuButtonLook struct{ Selected, Pressed []byte }

// DiscMenuTitle is a title of the disc in the catalog. ContentID is the movie
// or the extra it belongs to.
type DiscMenuTitle struct {
	FileID    int
	ContentID string
}

type discFileByPath interface {
	GetByPath(ctx context.Context, path string) (*models.MediaFile, error)
}

const (
	// maxDiscClip is the longest clip to convert: a menu or a logo.
	maxDiscClip = 10 * time.Minute
	// maxDiscClipBytes is the largest converted clip.
	maxDiscClipBytes = 256 << 20
	maxDiscClipJobs  = 2
)

func discMenuError(err error) error {
	switch {
	case errors.Is(err, discimage.ErrBadState):
		return playbackOperationError(http.StatusBadRequest, "bad_request", "The menu state does not fit this disc")
	case errors.Is(err, discimage.ErrNoMenu):
		return playbackOperationError(http.StatusNotFound, "not_found", "This disc has no menus Silo can show")
	case errors.Is(err, os.ErrNotExist):
		return playbackOperationError(http.StatusNotFound, "not_found", "The disc image is not available")
	}
	return playbackOperationError(http.StatusUnprocessableEntity, "unprocessable", "The menus of this disc cannot be read")
}

// openDisc opens the image that holds a file the viewer may play.
func (h *PlaybackHandler) openDisc(ctx context.Context, fileID int) (*discimage.Disc, *os.File, string, error) {
	request := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	file, err := h.loadAuthorizedFile(request, fileID)
	if err != nil {
		return nil, nil, "", playbackFileOperationError(err)
	}
	if !fspath.IsDiscTitle(file.FilePath) {
		return nil, nil, "", discMenuError(discimage.ErrNoMenu)
	}
	path, _, _ := discimage.Split(file.FilePath)
	disc, _, err := discimage.Open(fspath.Decode(path))
	if err != nil {
		return nil, nil, "", discMenuError(err)
	}
	f, err := fspath.Open(path)
	if err != nil {
		return nil, nil, "", discMenuError(err)
	}
	return disc, f, path, nil
}

// DiscMenu runs one step of a disc's menus.
func (h *PlaybackHandler) DiscMenu(ctx context.Context, cmd DiscMenuCommand) (DiscMenuView, error) {
	disc, f, path, err := h.openDisc(ctx, cmd.FileID)
	if err != nil {
		return DiscMenuView{}, err
	}
	defer func() { _ = f.Close() }()

	var player *discimage.Player
	var screen discimage.Screen
	if cmd.Action == DiscMenuStart {
		if player, err = discimage.NewPlayer(f, disc); err == nil {
			screen, err = player.Start()
		}
		if err == nil {
			h.prepareDiscClips(ctx, disc, path)
		}
	} else if player, err = discimage.RestorePlayer(f, disc, cmd.State); err == nil {
		switch cmd.Action {
		case DiscMenuFinished:
			player.Highlight(cmd.Button)
			screen, err = player.Finished()
		case DiscMenuMenu:
			screen, err = player.Menu(time.Duration(min(max(cmd.Position, 0), math.MaxInt32) * float64(time.Second)))
		case DiscMenuPress:
			var layout *discimage.Layout
			if _, layout, err = player.Clip(); err == nil {
				screen, err = player.Press(cmd.Button, layout)
			}
		case DiscMenuBack:
			var to *discimage.Player
			if to, err = discimage.RestorePlayer(f, disc, cmd.BackTo); err == nil {
				screen, err = player.Back(to)
			}
		default:
			err = discimage.ErrBadState
		}
	}
	if err != nil {
		slog.InfoContext(ctx, "disc menu step failed", "component", "playback", "file_id", cmd.FileID, "action", cmd.Action, "error", err)
		return DiscMenuView{}, discMenuError(err)
	}
	view := DiscMenuView{State: player.State(), Screen: screen}
	switch screen.Kind {
	case discimage.ScreenClip:
		_, layout, err := player.Clip()
		if err != nil {
			return DiscMenuView{}, discMenuError(err)
		}
		if view.Clip, err = discMenuClip(layout); err != nil {
			return DiscMenuView{}, discMenuError(err)
		}
	case discimage.ScreenTitle:
		if view.Title, err = h.discMenuTitle(ctx, path, screen.Title); err != nil {
			return DiscMenuView{}, err
		}
	}
	return view, nil
}

func discMenuClip(layout *discimage.Layout) (*DiscMenuClip, error) {
	clip := &DiscMenuClip{Layout: layout, Buttons: make([]DiscMenuButtonLook, len(layout.Buttons))}
	for i, b := range layout.Buttons {
		area := image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height)
		for _, look := range []struct {
			pressed bool
			out     *[]byte
		}{{false, &clip.Buttons[i].Selected}, {true, &clip.Buttons[i].Pressed}} {
			var out bytes.Buffer
			if err := png.Encode(&out, layout.Overlay(i+1, look.pressed).SubImage(area)); err != nil {
				return nil, err
			}
			*look.out = out.Bytes()
		}
	}
	return clip, nil
}

func (h *PlaybackHandler) discMenuTitle(ctx context.Context, image, title string) (*DiscMenuTitle, error) {
	files, ok := h.fileResolver.(discFileByPath)
	if !ok {
		return nil, playbackOperationError(http.StatusInternalServerError, "internal_error", "Media files cannot be looked up")
	}
	missing := playbackOperationError(http.StatusNotFound, "not_found", "This title of the disc is not in the library yet. Scan the library and try again.")
	found, err := files.GetByPath(ctx, filepath.Join(image, fspath.Encode(filepath.FromSlash(title))))
	if err != nil || found == nil {
		return nil, missing
	}
	request := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	file, err := h.loadAuthorizedFile(request, found.ID)
	if err != nil {
		return nil, missing
	}
	out := &DiscMenuTitle{FileID: file.ID, ContentID: file.ContentID}
	if out.ContentID == "" {
		out.ContentID = file.ExtraID
	}
	return out, nil
}

// DiscMenuVideo returns a clip as an MP4 file that browsers play.
func (h *PlaybackHandler) DiscMenuVideo(ctx context.Context, fileID int, clip string) ([]byte, error) {
	disc, f, path, err := h.openDisc(ctx, fileID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out, err := h.discClip(ctx, disc, f, path, clip)
	switch {
	case err == nil:
		return out, nil
	case ctx.Err() != nil:
		return nil, playbackOperationError(http.StatusServiceUnavailable, "unavailable", "The request ended")
	case errors.Is(err, discimage.ErrBadState), errors.Is(err, discimage.ErrNoMenu):
		return nil, discMenuError(err)
	}
	slog.WarnContext(ctx, "disc menu clip failed", "component", "playback", "file_id", fileID, "clip", clip, "error", err)
	return nil, playbackOperationError(http.StatusInternalServerError, "internal_error", "The menu's video cannot be converted")
}

var (
	discClipFlights singleflight.Group
	discClipJobs    = make(chan struct{}, maxDiscClipJobs)
)

func convertDiscClip(ctx context.Context, ffmpeg string, video io.Reader) ([]byte, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	dir, err := os.MkdirTemp("", "silo-disc-menu-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "clip.mp4")
	// The sound often starts a little before the picture. The fps filter
	// repeats the first picture to fill that, or the menu blinks at each loop.
	// A still menu is one picture, whose sound may go on for minutes: the
	// demuxer needs to look far to find both.
	cmd := fspath.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin",
		"-protocol_whitelist", "pipe", "-format_whitelist", "mpeg",
		"-probesize", "20M", "-analyzeduration", "20M", "-fflags", "+genpts",
		"-f", "mpeg", "-i", "pipe:0",
		"-map", "0:v:0", "-map", "0:a:0?", "-t", strconv.Itoa(int(maxDiscClip/time.Second)), "-fs", strconv.Itoa(maxDiscClipBytes),
		"-vf", "yadif=deint=interlaced,fps=fps=source_fps:start_time=0", "-c:v", "libx264", "-preset", "veryfast", "-crf", "19", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-ac", "2", "-b:a", "192k", "-movflags", "+faststart", path)
	cmd.Stdin = video
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			return nil, errors.New(string(bytes.TrimSpace(stderr.Bytes())))
		}
		return nil, err
	}
	return os.ReadFile(path)
}

// PNGDataURL is a picture as a URL that holds it.
func PNGDataURL(b []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}
