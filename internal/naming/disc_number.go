package naming

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Silo-Server/silo-server/internal/fspath"
)

// PresentationDisc marks the main title of a numbered disc image. A numbered
// disc is a choice of its own, not the next part of a film: its
// PresentationGroupKey names the disc and it has no part number.
const PresentationDisc = "disc"

var (
	discNumberRe   = regexp.MustCompile(`(?i)(?:^|[\s._\-(\[])(?:disc|disk|dvd|cd)[\s._-]*(\d{1,2})(?:$|[\s._\-)\]])`)
	discShortRe    = regexp.MustCompile(`(?i)(?:^|[\s._\-(\[])s\d{1,3}[\s._-]*d(?:isc)?[\s._-]*(\d{1,2})(?:$|[\s._\-)\]])`)
	discSeasonRe   = regexp.MustCompile(`(?i)(?:^|[\s._\-(\[])s(\d{1,3})(?:$|[\s._\-)\]]|d)`)
	discFolderRe   = regexp.MustCompile(`(?i)^(?:disc|disk|dvd|cd)[\s._-]*(\d{1,2})$`)
	seasonFolderRe = regexp.MustCompile(`(?i)^(?:season[\s._-]*|s)(\d{1,3})$`)
)

// DiscName is what the name of a disc image says about its place in a set. The
// set belongs to a movie, or to one season of a show.
type DiscName struct {
	Number int
	// Season is 0 when the name gives none.
	Season int
	// Label is the text after the number: "Disc 2 - Theatrical Cut".
	Label string
}

// ParseDiscName reads the disc number of the main title of a disc image, from
// the image's name or the folder that holds it. It reports false for any other
// file and for an image without a number.
func ParseDiscName(titlePath string) (DiscName, bool) {
	titlePath = filepath.ToSlash(fspath.Display(titlePath))
	file := outsideDiscImage(titlePath)
	if file == titlePath {
		return DiscName{}, false
	}
	stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
	folders := strings.Split(path.Dir(file), "/")
	folder := folders[len(folders)-1]

	var disc DiscName
	before := stem
	loc := discNumberRe.FindStringSubmatchIndex(stem)
	if loc == nil {
		loc = discShortRe.FindStringSubmatchIndex(stem)
	}
	if loc != nil {
		disc.Number, _ = strconv.Atoi(stem[loc[2]:loc[3]])
		before = stem[:loc[3]]
		after := editionTagRe.ReplaceAllString(stem[loc[3]:], " ")
		if label := strings.TrimLeft(after, " ._-)]"); label != "" {
			disc.Label = strings.TrimSpace(label)
		}
	} else if match := discFolderRe.FindStringSubmatch(folder); match != nil {
		disc.Number, _ = strconv.Atoi(match[1])
		folders = folders[:len(folders)-1]
	}
	if disc.Number == 0 {
		return DiscName{}, false
	}

	if match := discSeasonRe.FindStringSubmatch(before); match != nil {
		disc.Season, _ = strconv.Atoi(match[1])
	} else if len(folders) > 0 {
		if match := seasonFolderRe.FindStringSubmatch(folders[len(folders)-1]); match != nil {
			disc.Season, _ = strconv.Atoi(match[1])
		}
	}
	return disc, true
}

// groupKey tells the discs of one owner apart. Copies of a disc share it.
func (d DiscName) groupKey() string {
	if d.Season > 0 {
		return fmt.Sprintf("season %d disc %d", d.Season, d.Number)
	}
	return fmt.Sprintf("disc %d", d.Number)
}
