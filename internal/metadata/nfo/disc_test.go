package nfo

import (
	"path/filepath"
	"testing"

	"github.com/Silo-Server/silo-server/internal/discimage/disctest"
	"github.com/Silo-Server/silo-server/internal/metadata"
)

// A title of a disc image has no files beside it. That is an answer, and not
// a share that cannot be read.
func TestDiscTitleHasNoSidecars(t *testing.T) {
	image := disctest.DVD(t, "Film (1999).iso")
	for _, title := range []string{"Film (1999).mpg", "Extras/Title 03.mpg"} {
		found, err := NewProvider().findNFOForQuery(t.Context(), metadata.SearchQuery{Title: "Film", Year: 1999, ContentType: "movie", FilePath: filepath.Join(image, title)})
		if err != nil || found != nil {
			t.Errorf("%s: %v, %v", title, found, err)
		}
		if names, err := listDirectory(filepath.Dir(filepath.Join(image, title))); err != nil || len(names) != 0 {
			t.Errorf("%s: %v, %v", title, names, err)
		}
	}
}
