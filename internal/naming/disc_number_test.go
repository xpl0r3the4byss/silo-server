package naming

import "testing"

func TestDiscImageNames(t *testing.T) {
	image := func(folder, stem string) string { return "/discs/" + folder + "/" + stem + ".iso/" + stem + ".mpg" }
	for _, test := range []struct {
		path, group, edition string
		disc                 DiscName
	}{
		{image("Almost Famous (2000)", "Almost Famous (2000) Disc 1 - Untitled (The Bootleg Cut)"), "disc 1", "untitled_(the_bootleg_cut)", DiscName{Number: 1, Label: "Untitled (The Bootleg Cut)"}},
		{image("Almost Famous (2000)", "Almost Famous (2000) Disc 2 - Theatrical Cut"), "disc 2", "theatrical", DiscName{Number: 2, Label: "Theatrical Cut"}},
		{image("Almost Famous (2000)", "Almost Famous (2000) {edition-Bootleg} Disc 2"), "disc 2", "bootleg", DiscName{Number: 2}},
		{image("Almost Famous (2000)", "Almost Famous (2000) - DVD2"), "disc 2", "", DiscName{Number: 2}},
		{image("Almost Famous (2000)/Disc 2", "VIDEO"), "disc 2", "", DiscName{Number: 2}},
		{image("Lost (2004)", "Lost (2004) S01 Disc 3 - Episodes 9-12"), "season 1 disc 3", "episodes_9_12", DiscName{Season: 1, Number: 3, Label: "Episodes 9-12"}},
		{image("Lost (2004)", "Lost S02D04"), "season 2 disc 4", "", DiscName{Season: 2, Number: 4}},
		{image("Lost (2004)/Season 2", "Disc 4"), "season 2 disc 4", "", DiscName{Season: 2, Number: 4}},
		{image("Lost (2004)/Season 2/Disc 4", "VIDEO"), "season 2 disc 4", "", DiscName{Season: 2, Number: 4}},
	} {
		got, ok := ParseDiscName(test.path)
		if !ok || got != test.disc {
			t.Errorf("%s: disc = %+v, %v; want %+v", test.path, got, ok, test.disc)
		}
		hints := ParseVariantHints(test.path, "movies", "/discs")
		if hints.PresentationKind != PresentationDisc || hints.PresentationGroupKey != test.group || hints.PresentationPartIndex != 0 {
			t.Errorf("%s: presentation = %q %q part %d", test.path, hints.PresentationKind, hints.PresentationGroupKey, hints.PresentationPartIndex)
		}
		if hints.EditionKey != test.edition {
			t.Errorf("%s: edition = %q, want %q", test.path, hints.EditionKey, test.edition)
		}
	}
	for _, name := range []string{
		"/movies/Film (1999)/Film (1999) Disc 2.mkv", // the second half of a film
		image("Film (1999)", "Film (1999)"),
		"/discs/Film (1999)/Film (1999) Disc 2.iso/Extras/Title 02.mpg",
	} {
		if disc, ok := ParseDiscName(name); ok {
			t.Errorf("%s: read as disc %+v", name, disc)
		}
	}
	if hints := ParseVariantHints("/movies/Film (1999)/Film (1999) Disc 2.mkv", "movies", "/movies"); hints.PresentationKind != "multipart_movie" {
		t.Errorf("an ordinary file is %q, want a part of a film", hints.PresentationKind)
	}
}

// The discs of a set are one movie, whatever each is called.
func TestDiscImagesShareAMovie(t *testing.T) {
	for _, stem := range []string{"Almost Famous (2000)", "Almost Famous (2000) Disc 1 - Untitled (The Bootleg Cut)", "Almost Famous (2000) Disc 2 - Theatrical Cut"} {
		info := ParseFilename("/discs/Almost Famous (2000)/"+stem+".iso/"+stem+".mpg", "movies", "/discs")
		if info.Title != "Almost Famous" || info.Year != 2000 {
			t.Errorf("%s: %q (%d)", stem, info.Title, info.Year)
		}
	}
}
