package tui

// Left session column lanes (audit 2026-12-31-tui-ux-A A-06): the column has
// sessions|collections lane tabs, Left/Right and the configured lane key
// cycle them, the collections lane renders name / member split / derived
// state / active marker from the sessions model's cached collections, Enter
// on a collection filters the sessions lane to its member ids, and entering
// the collections lane arms the lazy fetch exactly once.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/models"
)

func collectionsFixture() []SessionColumnCollection {
	return []SessionColumnCollection{
		{ID: "col-1", Name: "Release Train", Members: "2 sessions · 1 automation", State: "hot · never archived", MemberIDs: []string{"sess-alpha", "sess-beta"}},
		{ID: "col-2", Name: "gpu jobs", Members: "1 session", State: "hot until 2026-03-01", MemberIDs: []string{"sess-beta"}},
	}
}

// TestSessionColumnLaneHeader pins the two lane tabs plus the right-aligned
// lane count and the active tab styling.
func TestSessionColumnLaneHeader(t *testing.T) {
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	_ = col.Update(SessionListMsg{Sessions: sessionColumnFixture()})

	header := ansi.Strip(strings.Split(col.View(35, 20), "\n")[0])
	if !strings.Contains(header, "sessions") || !strings.Contains(header, "collections") {
		t.Fatalf("header row = %q, want both lane tabs sessions and collections", header)
	}
	if !strings.Contains(strings.TrimSpace(header), "2") {
		t.Errorf("header row = %q, want the session count 2", header)
	}
	if w := ansi.StringWidth(header); w != 35 {
		t.Errorf("header width = %d, want 35", w)
	}

	// Collections lane: count is the collection count.
	col.collectionsLoaded = true
	col.Update(SessionColumnCollectionsMsg{Collections: collectionsFixture(), Loaded: true})
	col.PickCollection("")
	_ = col.CycleLane(1)
	if col.Lane() != "collections" {
		t.Fatalf("lane = %q, want collections", col.Lane())
	}
	header = ansi.Strip(strings.Split(col.View(35, 20), "\n")[0])
	if !strings.Contains(header, "collections") {
		t.Fatalf("collections lane header = %q, want collections tab", header)
	}
	if !strings.HasSuffix(header, "2") {
		t.Errorf("collections lane header = %q, want right-aligned count 2", header)
	}
}

// TestSessionColumnCollectionsLaneRendering pins the collection rows: name,
// member split, derived hot/aging state, and the active marker.
func TestSessionColumnCollectionsLaneRendering(t *testing.T) {
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	col.Update(SessionColumnCollectionsMsg{
		Collections: collectionsFixture(),
		ActiveID:    "col-2",
		Loaded:      true,
	})
	_ = col.CycleLane(1)
	out := ansi.Strip(col.View(40, 20))

	for _, want := range []string{
		"release train", // names render lowercase
		"2 sessions · 1 automation",
		"hot · never archived",
		"gpu jobs",
		"1 session",
		"hot until 2026-03-01",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("collections lane missing %q:\n%s", want, out)
		}
	}

	// The active collection's name line carries the ● active marker.
	activeLine := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "gpu jobs") {
			activeLine = line
			break
		}
	}
	if !strings.Contains(activeLine, "●") {
		t.Errorf("active collection row %q has no active marker ●", activeLine)
	}
	if strings.Contains(strings.Split(out, "\n")[2], "● gpu") {
		t.Errorf("inactive collection row unexpectedly carries the active marker")
	}
}

// TestSessionColumnCollectionsEmptyStates pins E-04: the collections lane
// says loading/error before the fetch lands and never paints "no collections"
// early.
func TestSessionColumnCollectionsEmptyStates(t *testing.T) {
	t.Run("loading before first fetch", func(t *testing.T) {
		col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
		_ = col.CycleLane(1)
		out := ansi.Strip(col.View(35, 10))
		if !strings.Contains(out, "loading collections") {
			t.Errorf("pending fetch did not render a loading line:\n%s", out)
		}
		if strings.Contains(out, "no collections") {
			t.Errorf("painted 'no collections' before the fetch landed (E-04):\n%s", out)
		}
	})

	t.Run("loaded empty", func(t *testing.T) {
		col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
		col.Update(SessionColumnCollectionsMsg{Loaded: true})
		_ = col.CycleLane(1)
		out := ansi.Strip(col.View(35, 10))
		if !strings.Contains(out, "no collections") {
			t.Errorf("loaded empty lane missing 'no collections':\n%s", out)
		}
	})

	t.Run("error", func(t *testing.T) {
		col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
		col.Update(SessionColumnCollectionsMsg{Loaded: true, Err: errTestCollections})
		_ = col.CycleLane(1)
		out := ansi.Strip(col.View(35, 10))
		if !strings.Contains(out, "collections:") || strings.Contains(out, "no collections") {
			t.Errorf("error lane did not surface the error state:\n%s", out)
		}
	})
}

type collectionsErr string

func (e collectionsErr) Error() string { return string(e) }

const errTestCollections = collectionsErr("boom")

// TestColumnLaneSwitchKeys pins Left/Right cycling the lanes with wrap and
// the `c` lane key toggling them, through the app key path with the column
// focused.
func TestColumnLaneSwitchKeys(t *testing.T) {
	app := shellFocusApp(t)
	app.enterColumnFocus()
	col := app.columnModel()

	// Right enters the collections lane and arms the fetch.
	_, cmd := app.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if col.lane != columnLaneCollections {
		t.Fatalf("after right: lane = %v, want collections", col.lane)
	}
	if msg := cmd(); msg == nil {
		t.Fatal("entering the collections lane returned no fetch command")
	} else if _, ok := msg.(SessionColumnFetchCollectionsMsg); !ok {
		t.Fatalf("entering collections lane cmd produced %T, want SessionColumnFetchCollectionsMsg", msg)
	}

	// Left wraps back to sessions.
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if col.lane != columnLaneSessions {
		t.Fatalf("after left: lane = %v, want sessions", col.lane)
	}

	// `c` toggles to collections and back.
	_, _ = app.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if col.lane != columnLaneCollections {
		t.Fatalf("after c: lane = %v, want collections", col.lane)
	}
	_, _ = app.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if col.lane != columnLaneSessions {
		t.Fatalf("after second c: lane = %v, want sessions", col.lane)
	}

	// l/h aliases also cycle the lanes.
	_, _ = app.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if col.lane != columnLaneCollections {
		t.Fatalf("after l: lane = %v, want collections", col.lane)
	}
	_, _ = app.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	if col.lane != columnLaneSessions {
		t.Fatalf("after h: lane = %v, want sessions", col.lane)
	}
}

// TestColumnCollectionsLazyFetchOnce pins the fetch-once contract: entering
// the collections lane arms a fetch, the landed result pushes through the
// sessions model into the column, and switching away/back arms nothing.
func TestColumnCollectionsLazyFetchOnce(t *testing.T) {
	app := shellFocusApp(t)
	app.enterColumnFocus()
	col := app.columnModel()

	_, cmd := app.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if cmd == nil {
		t.Fatal("first entry into collections did not arm a fetch")
	}
	// App receives the column's fetch request and kicks the sessions model.
	_, fetchCmd := app.Update(cmd())
	if fetchCmd == nil {
		t.Fatal("app did not translate the column fetch request into a sessions fetch")
	}
	// Feed the fetch result (offline RPC -> error result, still "landed").
	app.Update(fetchCmd())
	if !col.collectionsLoaded {
		t.Fatal("collections fetch result did not land in the column")
	}

	// Switch away and back: loaded, so no second fetch.
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	_, cmd = app.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if cmd != nil {
		t.Fatal("re-entering a loaded collections lane armed another fetch")
	}

	// A successful collections update pushes rows into the column.
	app.Update(models.CollectionsUpdateMsg{Collections: []models.Collection{
		{ID: "col-1", Name: "Release Train", MemberIDs: []string{"sess-alpha"}},
	}})
	out := ansi.Strip(col.View(40, 20))
	if !strings.Contains(out, "release train") || !strings.Contains(out, "1 session") {
		t.Fatalf("collections rows not pushed into the column:\n%s", out)
	}
}

// TestColumnEnterFiltersSessionsToMembers pins Enter on a collection: it
// becomes active, the column returns to the sessions lane filtered to its
// member ids, the header shows the collection name and way back, and Enter on
// the active collection again clears the filter.
func TestColumnEnterFiltersSessionsToMembers(t *testing.T) {
	app := shellFocusApp(t)
	app.Update(models.CollectionsUpdateMsg{Collections: []models.Collection{
		{ID: "col-1", Name: "Release Train", MemberIDs: []string{"sess-beta"}},
	}})
	app.enterColumnFocus()
	col := app.columnModel()

	// Move into the collections lane (list already loaded -> no fetch cmd).
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if col.lane != columnLaneCollections {
		t.Fatalf("lane = %v, want collections", col.lane)
	}

	// Enter picks the selected collection.
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if col.lane != columnLaneSessions {
		t.Fatalf("after enter: lane = %v, want sessions", col.lane)
	}
	if got := col.ActiveCollectionID(); got != "col-1" {
		t.Fatalf("column active collection = %q, want col-1", got)
	}
	if got := app.sessions.ActiveCollectionID(); got != "col-1" {
		t.Fatalf("sessions model active collection = %q, want col-1", got)
	}

	out := ansi.Strip(col.View(35, 20))
	if !strings.Contains(out, "beta") || strings.Contains(out, "alpha") {
		t.Fatalf("sessions lane not filtered to member ids:\n%s", out)
	}
	if !strings.Contains(out, "col: release train") || !strings.Contains(out, "←/→ lanes") {
		t.Fatalf("filtered header missing collection name / way back:\n%s", out)
	}

	// Back to collections, Enter on the active collection clears the filter.
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	_, _ = app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := col.ActiveCollectionID(); got != "" {
		t.Fatalf("after toggling off: column active = %q, want empty", got)
	}
	if got := app.sessions.ActiveCollectionID(); got != "" {
		t.Fatalf("after toggling off: model active = %q, want empty", got)
	}
	out = ansi.Strip(col.View(35, 20))
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "beta") {
		t.Fatalf("filter clear did not restore every session:\n%s", out)
	}
	if strings.Contains(out, "col:") {
		t.Fatalf("filter row still rendered after clear:\n%s", out)
	}
}
