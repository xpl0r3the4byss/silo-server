package catalog

import (
	"reflect"
	"testing"
)

func TestBuildDiscs(t *testing.T) {
	const one, two = "/d/Film (2000)/Film (2000) Disc 1 - Long Cut.iso", "/d/Film (2000)/Film (2000) Disc 2.iso"
	versions := []FileVersion{
		{FileID: 9, FilePath: "/m/Film (2000).mkv"},
		{FileID: 2, FilePath: two + "/Film (2000) Disc 2.mpg", Duration: 7394, DiscMenu: true},
		{FileID: 1, FilePath: one + "/Film (2000) Disc 1 - Long Cut.mpg", Duration: 9690, EditionRaw: "Long Cut", DiscMenu: true},
		{FileID: 3, FilePath: "/copy/Film (2000) Disc 2.iso/Film (2000) Disc 2.mpg"},
	}
	extras := []ItemExtraInfo{
		{Title: "Trailer", FilePath: "/m/trailer.mkv"},
		{Title: "Title 02", FilePath: two + "/Extras/Title 02.mpg"},
		{Title: "Title 02", FilePath: one + "/Extras/Title 02.mpg"},
		{Title: "Title 03", FilePath: two + "/Extras/Title 03.mpg"},
	}
	want := []Disc{
		{Number: 1, Label: "Long Cut", FileID: 1, Duration: 9690, Extras: 1, Menu: true},
		{Number: 2, FileID: 2, Duration: 7394, Extras: 2, Menu: true},
	}
	if got := buildDiscs(versions, extras); !reflect.DeepEqual(got, want) {
		t.Fatalf("discs = %+v, want %+v", got, want)
	}
	var titles []string
	for _, e := range extras {
		titles = append(titles, e.Title)
	}
	if want := []string{"Trailer", "Disc 1: Title 02", "Disc 2: Title 02", "Disc 2: Title 03"}; !reflect.DeepEqual(titles, want) {
		t.Errorf("extras = %v, want %v", titles, want)
	}
	if got := buildDiscs(versions[:2], nil); got != nil {
		t.Errorf("one disc leaves a choice: %+v", got)
	}
}

// Two discs of one cut are two choices, never one film in two parts.
func TestDiscsAreSeparateVariants(t *testing.T) {
	variants := buildPlaybackVariants([]FileVersion{
		{FileID: 1, PresentationKind: "disc", PresentationGroupKey: "disc 1"},
		{FileID: 2, PresentationKind: "disc", PresentationGroupKey: "disc 2"},
	}, 0)
	if len(variants) != 2 || variants[0].PartCount != 1 || variants[1].PartCount != 1 {
		t.Errorf("variants = %+v", variants)
	}
}
