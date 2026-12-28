package apiv2

import (
	"context"
	"testing"

	"github.com/Silo-Server/silo-server/internal/access"
	"github.com/Silo-Server/silo-server/internal/api/handlers"
	"github.com/Silo-Server/silo-server/internal/config"
)

type fakeUserLibraries struct {
	userID        int
	scope         access.Scope
	calls         int
	includeHidden bool
}

func (f *fakeUserLibraries) ListUserLibraries(ctx context.Context, userID int, includeHidden bool) ([]handlers.UserLibraryView, error) {
	f.calls++
	f.userID = userID
	f.includeHidden = includeHidden
	f.scope, _ = access.GetScope(ctx)
	return []handlers.UserLibraryView{{ID: 12, Name: "Movies", Type: "movies", SortOrder: 2, PosterURL: "https://images.example/poster"}}, nil
}
func userLibraryFixtureCases() []fixtureCase {
	return []fixtureCase{{name: "user_libraries", operationID: "listUserLibraries", method: "GET", path: Prefix + "/user/libraries", headers: bearer(memberToken), status: 200, assertHeaders: []string{"Content-Type", "Cache-Control"}, schema: "#/components/schemas/CollectionUserLibrary", scenario: "Account library discovery returns string IDs and the viewer projection without administrator paths or scan metadata."}}
}

type libraryTabSettings string

func (s libraryTabSettings) Get(_ context.Context, key string) (string, error) {
	if key == config.LibraryTabsSettingKey {
		return string(s), nil
	}
	return "", nil
}

func TestLibraryTabsPlaceEachLibrary(t *testing.T) {
	reg := &Registry{deps: Dependencies{CatalogSettings: libraryTabSettings(`[{"title":"DVDs","library_ids":[1]},{"title":"Movies","library_ids":[3,2]}]`)}}
	tabs := reg.libraryTabs(context.Background())
	if got := *tabs[1]; got != (UserLibraryTab{Title: "DVDs"}) {
		t.Fatalf("library 1: %+v", got)
	}
	if got := *tabs[2]; got != (UserLibraryTab{Title: "Movies", Position: 1, Order: 1}) {
		t.Fatalf("library 2: %+v", got)
	}
	if tabs[4] != nil {
		t.Fatalf("library 4 is in no tab, got %+v", *tabs[4])
	}
	if broken := (&Registry{deps: Dependencies{CatalogSettings: libraryTabSettings("{")}}).libraryTabs(context.Background()); broken != nil {
		t.Fatalf("an unreadable setting placed libraries: %v", broken)
	}
}
