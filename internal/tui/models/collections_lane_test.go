package models

// collections_lane_test.go - pins the bughunt wave 1 (2026-12-31) collections
// lane fixes: E-04 (loading + refresh-failure marker), E-05 (? help),
// E-06 (hot-until fallback), E-07 (member label split), E-08 (config lane key
// in both hints), E-09 (dialog footer + lowercase error) and F-07/E-03 (the
// aging policy row and its nonexistent `meept gui settings` hint are gone).

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func newCollectionsLaneModel(t *testing.T) *SessionsModel {
	t.Helper()
	m := NewSessionsModel(&mockSessionsRPC{connected: true})
	m.SetSize(120, 40)
	m.lane = laneCollections
	return m
}

// F-07 + E-03: the collections lane renders no policy row and never points
// at the nonexistent `meept gui settings` command.
func TestCollectionsLaneHasNoPolicyRow(t *testing.T) {
	m := newCollectionsLaneModel(t)
	m.collectionsLoaded = true
	m.collections = []Collection{{ID: "c1", Name: "work", MemberIDs: []string{"s1"}}}
	m.updateCollectionsTable()
	view := strings.ToLower(m.View())
	for _, banned := range []string{"policy:", "keep hot", "meept gui settings", "rolls together"} {
		if strings.Contains(view, banned) {
			t.Errorf("collections lane still renders %q (F-07 owner ruling removed the row):\n%s", banned, view)
		}
	}
}

// E-04: before the first fetch lands the lane shows a loading line, not the
// empty state; a failed refresh over cached rows keeps the rows and shows
// the failure above them.
func TestCollectionsLaneLoadingAndRefreshError(t *testing.T) {
	m := newCollectionsLaneModel(t)
	m.collectionsLoading = true
	m.collectionsLoaded = false
	view := strings.ToLower(m.View())
	if !strings.Contains(view, "loading collections...") {
		t.Errorf("loading collections lane lacks the loading line:\n%s", view)
	}
	if strings.Contains(view, "no collections") {
		t.Errorf("loading collections lane paints the empty state before the fetch lands:\n%s", view)
	}

	// Warm cache + failed refresh: rows stay, error is surfaced.
	m.collectionsLoading = false
	m.collectionsLoaded = true
	m.collections = []Collection{{ID: "c1", Name: "work", MemberIDs: []string{"s1"}}}
	m.updateCollectionsTable()
	m.collectionsErr = errors.New("daemon busy")
	view = strings.ToLower(m.View())
	if !strings.Contains(view, "refresh failed:") || !strings.Contains(view, "daemon busy") {
		t.Errorf("warm-cache refresh failure is invisible:\n%s", view)
	}
	if !strings.Contains(view, "work") {
		t.Errorf("warm-cache refresh failure dropped the cached rows:\n%s", view)
	}
}

// E-05: `?` in the collections lane opens the sessions help overlay.
func TestCollectionsLaneQuestionMarkOpensHelp(t *testing.T) {
	m := newCollectionsLaneModel(t)
	cmd := m.updateCollectionsLane(tea.KeyPressMsg{Code: '?', Text: "?"})
	if cmd != nil {
		t.Errorf("`?` returned a command, want nil: %v", cmd)
	}
	if !m.showingHelp {
		t.Fatal("`?` in the collections lane did not set showingHelp")
	}
	if !strings.Contains(strings.ToLower(m.View()), "sessions view help") {
		t.Errorf("help overlay did not render after `?`:\\n%s", m.View())
	}
}

// E-06: with never_archive_hot off and no member activity known, the state
// falls back to the collection's updated_at then created_at (never "n/a"),
// matching the GUI's collectionDerivedState.
func TestCollectionStateHotUntilFallsBackToCollectionDates(t *testing.T) {
	m := newCollectionsLaneModel(t)
	m.collectionsAging = collectionAging{keepHotDays: 30, neverArchiveHot: false}

	col := Collection{
		ID:        "c1",
		Name:      "auto only",
		UpdatedAt: "2026-01-10T00:00:00Z",
		CreatedAt: "2025-12-01T00:00:00Z",
	}
	got := m.collectionState(col)
	want := "hot until " + time.Date(2026, 2, 9, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	if got != want {
		t.Errorf("collectionState(updated_at set) = %q, want %q (updated_at + 30d)", got, want)
	}
	if strings.Contains(got, "n/a") {
		t.Errorf("collectionState = %q, must not render n/a", got)
	}

	col.UpdatedAt = ""
	got = m.collectionState(col)
	want = "hot until " + time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	if got != want {
		t.Errorf("collectionState(created_at fallback) = %q, want %q", got, want)
	}
}

// E-07: member labels carry the GUI split (N sessions / N sessions ·
// M automations, singular forms) instead of an unlabeled "N items".
func TestCollectionsTableMemberLabelMatchesGUI(t *testing.T) {
	m := newCollectionsLaneModel(t)
	m.collectionsAging = collectionAging{keepHotDays: 90, neverArchiveHot: true}
	m.collections = []Collection{
		{ID: "a", Name: "zero", MemberIDs: nil, AutomationIDs: nil},
		{ID: "b", Name: "one", MemberIDs: []string{"s1"}},
		{ID: "c", Name: "many", MemberIDs: []string{"s1", "s2"}},
		{ID: "d", Name: "auto-only", AutomationIDs: []string{"j1"}},
		{ID: "e", Name: "mixed", MemberIDs: []string{"s1", "s2"}, AutomationIDs: []string{"j1", "j2"}},
	}
	m.updateCollectionsTable()
	rows := m.collTable.Rows()
	want := []string{
		"0 sessions",
		"1 session",
		"2 sessions",
		"0 sessions · 1 automation",
		"2 sessions · 2 automations",
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %d, want %d", len(rows), len(want))
	}
	for i, w := range want {
		if rows[i][1] != w {
			t.Errorf("row %d members label = %q, want %q", i, rows[i][1], w)
		}
		if strings.Contains(rows[i][1], "item") {
			t.Errorf("row %d still uses the unlabeled %q label", i, rows[i][1])
		}
	}
}

// E-08: both lane hints read the lane toggle key from the model
// (keybindings.sessions.lane), not a hardcoded "c".
func TestLaneHintsUseConfiguredLaneKey(t *testing.T) {
	m := NewSessionsModel(&mockSessionsRPC{connected: true})
	m.SetSize(140, 40)
	m.SetLaneKey("x")

	m.lane = laneCollections
	m.collectionsLoaded = true
	m.collections = []Collection{{ID: "c1", Name: "work"}}
	m.updateCollectionsTable()
	collView := m.View()
	if !strings.Contains(collView, "x: lane") {
		t.Errorf("collections hint does not use the configured lane key:\n%s", collView)
	}
	if strings.Contains(collView, "c: lane") {
		t.Errorf("collections hint still hardcodes c: lane:\n%s", collView)
	}

	m.lane = laneSessions
	m.sessions = nil
	sessView := m.View()
	if !strings.Contains(sessView, "x: lane") {
		t.Errorf("sessions hint does not mention the lane key:\n%s", sessView)
	}
}

// E-09: a create error renders lowercase, and the dialog footer no longer
// claims Enter creates from every field.
func TestNewCollectionDialogFooterAndLowercaseError(t *testing.T) {
	m := newCollectionsLaneModel(t)
	m.newCollection.active = true
	m.newCollection.focus = collDialogFocusName
	view := strings.ToLower(m.View())
	if strings.Contains(view, "enter: create |") {
		t.Errorf("dialog footer still claims enter: create:\n%s", view)
	}
	if !strings.Contains(view, "enter: next field") {
		t.Errorf("dialog footer does not explain enter's field advance:\n%s", view)
	}

	m.handleCollectionCreated(CollectionCreatedMsg{Err: errors.New("Collection Name Already Exists")})
	if got := m.newCollection.errMsg; got != "collection name already exists" {
		t.Errorf("create error = %q, want lowercase", got)
	}
}
