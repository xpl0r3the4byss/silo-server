package handlers

import (
	"encoding/json"
	"testing"

	"github.com/Silo-Server/silo-server/internal/catalog"
	"github.com/Silo-Server/silo-server/internal/sections"
)

func TestSectionBadgeLibrary(t *testing.T) {
	oneLibrary := sections.SectionWithItems{}
	oneLibrary.Config = json.RawMessage(`{"filter_library_id": 1}`)
	page := 2
	on := catalog.AccessFilter{ScopeFilesToLibrary: true}
	for _, tc := range []struct {
		name    string
		section sections.SectionWithItems
		page    *int
		access  catalog.AccessFilter
		want    int
	}{
		{"setting off", oneLibrary, &page, catalog.AccessFilter{}, 0},
		{"library page", sections.SectionWithItems{}, &page, on, 2},
		{"home row over one library", oneLibrary, nil, on, 1},
		{"home row over every library", sections.SectionWithItems{}, nil, on, 0},
	} {
		if got := sectionBadgeLibrary(tc.section, tc.page, tc.access); got != tc.want {
			t.Errorf("%s: library %d, want %d", tc.name, got, tc.want)
		}
	}
}
