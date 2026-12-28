package playback

import (
	"testing"

	"github.com/Silo-Server/silo-server/internal/models"
)

// A disc's subtitles cannot be burned in, so a low bandwidth estimate must not
// turn a file the client can play into a refusal. A cap still can.
func TestPlanPlaybackV3EstimateKeepsOriginalForIndexOnlySubtitles(t *testing.T) {
	file := cellularCapFixtureFileV3(25_000, 1920, 1080, "hevc", "1080p")
	file.SubtitleTracks = []models.SubtitleTrack{{Index: 1001, Codec: subtitleCodecPGSFFmpeg, Language: "en", IndexOnly: true}}
	plan := func(edit func(*StartRequestV3)) PlannerResultV3 {
		req := cellularCapDirectPlayRequestV3()
		original := req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3]
		original.Subtitles.EmbeddedBitmap = true
		req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3] = original
		edit(&req)
		return PlanPlaybackV3(PlannerInputV3{
			Request: req, RequestedFile: file, EffectiveFile: file,
			Settings: PlannerSettingsV3{TranscodeEnabled: true, Allow4KTranscode: true},
			Registry: testTransformationRegistryV3(),
		})
	}
	selectTrack := func(req *StartRequestV3) {
		req.SubtitleTrackID = TrackIDV3(file.ID, trackKindSubtitleV3, 0)
		req.SubtitleTrackIndex = new(0)
	}

	res := plan(func(req *StartRequestV3) { selectTrack(req); req.BandwidthEstimateKbps = new(10_000) })
	if res.Plan == nil || res.Plan.Delivery != DeliveryOriginalHTTPV3 || res.SubtitleTrackIndex != 0 {
		t.Errorf("estimate with the subtitles on = %s, want the original with them", ExplainPlannerResultV3(res))
	}
	res = plan(func(req *StartRequestV3) { req.BandwidthEstimateKbps = new(10_000) })
	if res.Plan == nil || res.Plan.Delivery == DeliveryOriginalHTTPV3 {
		t.Errorf("estimate with subtitles off = %s, want a smaller encode", ExplainPlannerResultV3(res))
	}
	res = plan(func(req *StartRequestV3) { selectTrack(req); req.BandwidthCapKbps = new(10_000) })
	if res.Terminal == nil {
		t.Errorf("cap with the subtitles on = %s, want a refusal", ExplainPlannerResultV3(res))
	}
}
