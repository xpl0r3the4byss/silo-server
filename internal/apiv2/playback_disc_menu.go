package apiv2

import (
	"bytes"
	"context"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/Silo-Server/silo-server/internal/api/handlers"
	"github.com/Silo-Server/silo-server/internal/discimage"
)

type discMenuService interface {
	DiscMenu(context.Context, handlers.DiscMenuCommand) (handlers.DiscMenuView, error)
	DiscMenuVideo(ctx context.Context, fileID int, clip string) ([]byte, error)
}

// DiscMenuBody is one step through a disc's menus.
type DiscMenuBody struct {
	FileID   ID      `json:"file_id" doc:"Any file of the disc: a version with disc_menu"`
	Action   string  `json:"action" enum:"start,finished,press,menu,back" doc:"start inserts the disc. finished says the clip or title has played to its end, and a clip's hold is over. press activates a button. menu is the remote's menu key. back returns to the menu of back_to and keeps the audio and subtitles chosen since."`
	State    string  `json:"state,omitempty" maxLength:"8192" doc:"The state of the last answer; required for every action but start"`
	Button   int     `json:"button,omitempty" minimum:"1" maximum:"36" doc:"With press: the button, from 1. With finished: the highlighted button, which some discs remember."`
	BackTo   string  `json:"back_to,omitempty" maxLength:"8192" doc:"With back: the state that came with the menu to return to"`
	Position float64 `json:"position,omitempty" minimum:"0" doc:"With menu: where the title was, in seconds, for the disc's own resume button"`
}

// DiscMenuInput is the stepPlaybackDiscMenu request.
type DiscMenuInput struct {
	Body DiscMenuBody
}

// DiscMenuButton is a button on a clip, in the clip's picture coordinates.
type DiscMenuButton struct {
	X             int    `json:"x"`
	Y             int    `json:"y"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	Up            int    `json:"up" doc:"The button the up arrow leads to, from 1; 0 for none"`
	Down          int    `json:"down"`
	Left          int    `json:"left"`
	Right         int    `json:"right"`
	Auto          bool   `json:"auto" doc:"The button is pressed as soon as it is highlighted"`
	SelectedImage string `json:"selected_image" doc:"PNG data URL to draw on the button while it is highlighted"`
	PressedImage  string `json:"pressed_image" doc:"PNG data URL to draw on the button while it is pressed"`
}

// DiscMenuClip is a piece of the disc's video to show: a menu or a logo.
type DiscMenuClip struct {
	ID          string           `json:"id" doc:"Names the clip on this disc for getPlaybackDiscMenuClip. A menu that loops answers with the same id, so its video need not be loaded again."`
	Width       int              `json:"width" doc:"Size of the picture the buttons are placed on"`
	Height      int              `json:"height"`
	AspectRatio float64          `json:"aspect_ratio" doc:"Shape to show the picture in; its pixels are not square"`
	HoldSeconds int              `json:"hold_seconds" doc:"How long the last picture stays when the clip ends, before finished is sent; -1 until a button is pressed"`
	ButtonsFrom float64          `json:"buttons_from" doc:"When the buttons appear, in seconds from the clip's start"`
	Selected    int              `json:"selected" doc:"The button highlighted first, from 1"`
	Buttons     []DiscMenuButton `json:"buttons"`
}

// DiscMenuTitle is a title of the disc to play.
type DiscMenuTitle struct {
	FileID             ID      `json:"file_id"`
	ContentID          string  `json:"content_id" doc:"The movie or extra the file belongs to"`
	StartSeconds       float64 `json:"start_seconds"`
	Resume             bool    `json:"resume" doc:"The disc starts the title as a whole, not at a chapter picked in a scene menu: play from where the viewer left it, if they did"`
	AudioTrackIndex    *int    `json:"audio_track_index,omitempty" doc:"The audio track chosen in the disc's settings menu"`
	SubtitleTrackIndex *int    `json:"subtitle_track_index,omitempty" doc:"The index, in the file's subtitle_tracks, of the track chosen in the disc's settings menu; -1 for off"`
}

// DiscMenu is what the disc shows next: a clip, a title or, when it stopped,
// neither.
type DiscMenu struct {
	State string         `json:"state" doc:"Opaque; send it with the next step"`
	Clip  *DiscMenuClip  `json:"clip,omitempty"`
	Title *DiscMenuTitle `json:"title,omitempty"`
}

// DiscMenuOutput is the stepPlaybackDiscMenu response.
type DiscMenuOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         DiscMenu
}

func discMenuOf(view handlers.DiscMenuView) DiscMenu {
	out := DiscMenu{State: view.State}
	if c := view.Clip; c != nil {
		l := c.Layout
		clip := &DiscMenuClip{ID: view.Screen.Clip, Width: l.Width, Height: l.Height, AspectRatio: 4.0 / 3, HoldSeconds: view.Screen.Hold, ButtonsFrom: l.From, Buttons: []DiscMenuButton{}}
		if l.Wide {
			clip.AspectRatio = 16.0 / 9
		}
		for i, b := range l.Buttons {
			clip.Buttons = append(clip.Buttons, DiscMenuButton{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height, Up: b.Up, Down: b.Down, Left: b.Left, Right: b.Right, Auto: b.Auto,
				SelectedImage: handlers.PNGDataURL(c.Buttons[i].Selected), PressedImage: handlers.PNGDataURL(c.Buttons[i].Pressed)})
		}
		if n := len(l.Buttons); n > 0 {
			clip.Selected = l.Selected
			if clip.Selected == 0 {
				clip.Selected = view.Screen.Selected
			}
			clip.Selected = min(max(clip.Selected, 1), n)
		}
		out.Clip = clip
	}
	if t := view.Title; t != nil {
		title := &DiscMenuTitle{FileID: IDFromInt(int64(t.FileID)), ContentID: t.ContentID, StartSeconds: view.Screen.Start,
			Resume: view.Screen.Start == 0 && !view.Screen.Chapter}
		if n := view.Screen.Audio; n >= 0 {
			title.AudioTrackIndex = &n
		}
		if n := view.Screen.Subtitle; n >= 0 {
			title.SubtitleTrackIndex = new(discimage.FirstSubtitleIndex + n)
		} else if n == -2 {
			title.SubtitleTrackIndex = new(-1)
		}
		out.Title = title
	}
	return out
}

func registerPlaybackDiscMenu(reg *Registry) {
	step := humaOp(http.MethodPost, Prefix+"/playback/disc-menu", "stepPlaybackDiscMenu", playbackTag,
		"Run the menus of a DVD image one step. The disc's own programs decide what each button does and what is shown next. The server keeps nothing between steps.")
	step.Errors = []int{http.StatusNotFound}
	Register(reg, Operation{Operation: step, Class: ClassProfileScoped, ServiceBacked: true, RetrySafety: RetrySafetyNaturalIdempotent, Origins: grantedPlayback}, func(ctx context.Context, in *DiscMenuInput) (*DiscMenuOutput, error) {
		service, ok := reg.deps.Playback.(discMenuService)
		if !ok {
			return nil, NewProblem(TypeCapabilityNotConfigured, "Playback is not configured.")
		}
		file, p := in.Body.FileID.positive("body.file_id")
		if p != nil {
			return nil, p
		}
		view, err := service.DiscMenu(ctx, handlers.DiscMenuCommand{FileID: file, State: in.Body.State, Action: handlers.DiscMenuAction(in.Body.Action), Button: in.Body.Button, Position: in.Body.Position, BackTo: in.Body.BackTo})
		if err != nil {
			return nil, playbackProblem(err)
		}
		return &DiscMenuOutput{CacheControl: playbackCacheControl, Body: discMenuOf(view)}, nil
	})

	clip := humaOp(http.MethodGet, Prefix+"/playback/disc-menu/{file_id}/clips/{clip_id}", "getPlaybackDiscMenuClip", playbackTag,
		"The video of a disc menu's clip as an MP4 file with H.264 and AAC.")
	clip.Parameters = []*huma.Param{
		{Name: "file_id", In: playbackParamPath, Required: true, Schema: &huma.Schema{Type: huma.TypeString, MinLength: new(1)}},
		{Name: "clip_id", In: playbackParamPath, Required: true, Schema: &huma.Schema{Type: huma.TypeString, Pattern: "^[0-9]+(-[0-9]+){3}$"}},
	}
	problem := map[string]*huma.MediaType{problemContentType: {Schema: reg.api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "")}}
	clip.Responses = map[string]*huma.Response{
		"200": {Description: "The clip", Content: map[string]*huma.MediaType{"video/mp4": {Schema: &huma.Schema{Type: huma.TypeString, Format: playbackBinaryFormat}}}},
		"404": {Description: http.StatusText(http.StatusNotFound), Content: problem},
		"422": {Description: http.StatusText(http.StatusUnprocessableEntity), Content: problem},
	}
	raw := RawOperation{Operation: Operation{Operation: clip, Class: ClassProfileScoped, ServiceBacked: true, Untimed: true}, Protocol: playbackMediaBytesProtocol,
		Reason: "Video bytes have no JSON representation."}
	RegisterRaw(reg, withRawOrigins(raw, grantedPlayback), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service, ok := reg.deps.Playback.(discMenuService)
		if !ok {
			writeProblem(w, r, NewProblem(TypeCapabilityNotConfigured, "Playback is not configured."))
			return
		}
		file, p := ID(chi.URLParam(r, "file_id")).positive("path.file_id")
		if p != nil {
			writeProblem(w, r, p)
			return
		}
		video, err := service.DiscMenuVideo(r.Context(), file, chi.URLParam(r, "clip_id"))
		if err != nil {
			writeProblem(w, r, playbackProblem(err))
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(video))
	}))
}
