package config

import (
	"strings"
	"testing"
)

func TestLibraryTabsKeepTheirOrderAndDropEmptyTabs(t *testing.T) {
	got, err := NormalizeAdminSetting(LibraryTabsSettingKey,
		`[{"title":" DVDs ","library_ids":[1]},{"title":"Nothing","library_ids":[]},{"title":"Movies","library_ids":[3,2]}]`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"title":"DVDs","library_ids":[1]},{"title":"Movies","library_ids":[3,2]}]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestLibraryTabsWithoutLibrariesStoreAsEmpty(t *testing.T) {
	for _, value := range []string{"", "[]", `[{"title":"Movies","library_ids":[]}]`} {
		if got, err := NormalizeAdminSetting(LibraryTabsSettingKey, value); err != nil || got != "" {
			t.Fatalf("%q: got %q, %v", value, got, err)
		}
	}
}

func TestLibraryTabTitlesAreCountedInCharacters(t *testing.T) {
	title := strings.Repeat("é", maxLibraryTabTitleLen)
	if _, err := ParseLibraryTabs(`[{"title":"` + title + `","library_ids":[1]}]`); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseLibraryTabs(`[{"title":"` + title + `é","library_ids":[1]}]`); err == nil {
		t.Fatal("accepted a title that is too long")
	}
}
