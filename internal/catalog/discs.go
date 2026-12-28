package catalog

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/Silo-Server/silo-server/internal/discimage"
	"github.com/Silo-Server/silo-server/internal/naming"
)

// Disc is one numbered disc image of a movie, or of a season.
type Disc struct {
	Number   int
	Season   int
	Label    string
	FileID   int
	Duration int // of the main title, in seconds
	Extras   int
	Menu     bool
}

// buildDiscs lists the numbered disc images among versions, which hold the main
// title of each, and names the extras after their disc: every disc has a
// "Title 02". It returns nil for fewer than two discs, which leave no choice.
func buildDiscs(versions []FileVersion, extras []ItemExtraInfo) []Disc {
	type key struct{ season, number int }
	var discs []Disc
	images := map[string]int{} // image path to disc number
	seen := map[key]bool{}
	for _, v := range versions {
		name, ok := naming.ParseDiscName(v.FilePath)
		if !ok {
			continue
		}
		image, _, ok := discimage.Split(v.FilePath)
		if !ok || seen[key{name.Season, name.Number}] {
			continue // a copy of the disc
		}
		seen[key{name.Season, name.Number}] = true
		images[image] = name.Number
		label := v.EditionRaw
		if label == "" {
			label = name.Label
		}
		count := 0
		for _, extra := range extras {
			if of, _, ok := discimage.Split(extra.FilePath); ok && of == image {
				count++
			}
		}
		discs = append(discs, Disc{
			Number: name.Number, Season: name.Season, Label: label, FileID: v.FileID,
			Duration: v.Duration, Extras: count, Menu: v.DiscMenu,
		})
	}
	if len(discs) < 2 {
		return nil
	}
	slices.SortFunc(discs, func(a, b Disc) int {
		return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number))
	})
	discOf := func(e ItemExtraInfo) int {
		image, _, _ := discimage.Split(e.FilePath)
		return images[image]
	}
	slices.SortStableFunc(extras, func(a, b ItemExtraInfo) int { return cmp.Compare(discOf(a), discOf(b)) })
	for i := range extras {
		if number := discOf(extras[i]); number > 0 {
			extras[i].Title = fmt.Sprintf("Disc %d: %s", number, extras[i].Title)
		}
	}
	return discs
}
