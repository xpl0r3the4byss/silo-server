package apiv2

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Silo-Server/silo-server/internal/api/handlers"
	"github.com/Silo-Server/silo-server/internal/config"
)

type UserLibraryService interface {
	ListUserLibraries(ctx context.Context, userID int, includeHidden bool) ([]handlers.UserLibraryView, error)
}

// UserLibraryListInput is the listUserLibraries request.
type UserLibraryListInput struct {
	IncludeHidden bool `query:"include_hidden" doc:"Also list libraries the profile hid itself (ui.disabled_library_ids), for a screen that shows them again. Without an account, profile, or policy library limit they are listed either way. Navigation should omit it and filter by the setting" example:"false"`
}

type UserLibrary struct {
	ID        ID     `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	SortOrder int    `json:"sort_order"`
	PosterURL string `json:"poster_url,omitempty" format:"uri-reference"`
	// BoxSetsEnabled tells a client the library's movies can have a box set
	// (for search, only with box_sets_in_search).
	BoxSetsEnabled bool `json:"box_sets_enabled" doc:"The library gathers movies of one TMDB collection into a box set, which movie pages and, when box_sets_in_search is true, search show; browsing lists each movie" example:"false"`
	// Tab is the navigation tab the administrator put the library in.
	Tab *UserLibraryTab `json:"tab,omitempty" doc:"The navigation tab the administrator put the library in, for clients that draw library tabs. Absent when the library is in none; when no library has one, a client uses its own tabs"`
}

// UserLibraryTab places a library in the administrator's navigation tabs.
type UserLibraryTab struct {
	Title    string `json:"title" doc:"The tab's name. Libraries with the same title share the tab" example:"Family Videos"`
	Position int    `json:"position" doc:"The tab's place among the tabs, from 0" example:"0"`
	Order    int    `json:"order" doc:"The library's place within its tab, from 0" example:"0"`
}

type UserLibraryListOutput struct{ Body Collection[UserLibrary] }
type UserLibraryCapabilitiesOutput struct {
	Status       int
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         UserLibraryCapabilitiesOutputBody
}
type UserLibraryCapabilitiesOutputBody struct {
	Capability
	Available             bool `json:"available"`
	SupportsIncludeHidden bool `json:"supports_include_hidden" doc:"Whether listUserLibraries accepts include_hidden" example:"true"`
}

func registerUserLibraries(reg *Registry) {
	operation := func(path, id string) Operation {
		return Operation{Operation: humaOp(http.MethodGet, Prefix+path, id, "libraries", "Discover enabled libraries visible to the account or selected household profile."), Class: ClassProfileScoped, ProfileOptional: true, ServiceBacked: true}
	}
	Register(reg, withOrigins(operation("/user/libraries/capabilities", "getUserLibraryCapabilities"), grantedCapability), func(_ context.Context, _ *CapabilityInput) (*UserLibraryCapabilitiesOutput, error) {
		out := new(UserLibraryCapabilitiesOutput)
		out.Body.Available = reg.deps.UserLibraries != nil
		out.Body.SupportsIncludeHidden = out.Body.Available
		return out, nil
	})
	Register(reg, withOrigins(operation("/user/libraries", "listUserLibraries"), grantedLibraryRead), func(ctx context.Context, in *UserLibraryListInput) (*UserLibraryListOutput, error) {
		if reg.deps.UserLibraries == nil {
			return nil, unavailable("user libraries")
		}
		views, err := reg.deps.UserLibraries.ListUserLibraries(ctx, claimsFrom(ctx).UserID, in.IncludeHidden)
		if err != nil {
			return nil, serviceProblem(err)
		}
		tabs := reg.libraryTabs(ctx)
		items := make([]UserLibrary, 0, len(views))
		for _, view := range views {
			item := userLibraryOf(view)
			item.Tab = tabs[view.ID]
			items = append(items, item)
		}
		return &UserLibraryListOutput{Body: NewCollection(items)}, nil
	})
}

// libraryTabs maps each library the administrator put in a navigation tab
// (ui.library_tabs) to its place. An unreadable setting leaves the tabs to the
// client rather than failing the list.
func (reg *Registry) libraryTabs(ctx context.Context) map[int]*UserLibraryTab {
	if reg.deps.CatalogSettings == nil {
		return nil
	}
	value, err := reg.deps.CatalogSettings.Get(ctx, config.LibraryTabsSettingKey)
	if err != nil {
		return nil
	}
	tabs, err := config.ParseLibraryTabs(value)
	if err != nil {
		return nil
	}
	placed := make(map[int]*UserLibraryTab)
	for position, tab := range tabs {
		for order, id := range tab.LibraryIDs {
			placed[id] = &UserLibraryTab{Title: tab.Title, Position: position, Order: order}
		}
	}
	return placed
}

func userLibraryOf(view handlers.UserLibraryView) UserLibrary {
	return UserLibrary{ID: ID(strconv.Itoa(view.ID)), Name: view.Name, Type: view.Type, SortOrder: view.SortOrder, PosterURL: view.PosterURL, BoxSetsEnabled: view.BoxSetsEnabled}
}

func (c UserLibraryCapabilitiesOutputBody) capabilityState() string {
	return configuredCapabilityState(c.Available)
}
