package models

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/types"
)

// mockSessionsRPC implements SessionsRPCClient for sessions model tests.
// lastOriginAny records the origin filter of the most recent
// ListSessionsFiltered call (C4 fetch-on-filter-change assertions).
type mockSessionsRPC struct {
	connected     bool
	sessions      []types.Session
	listErr       error
	callResult    json.RawMessage
	callErr       error
	lastOriginAny []string
	listCalls     int
}

func (m *mockSessionsRPC) Call(method string, params any) (json.RawMessage, error) {
	return m.callResult, m.callErr
}

func (m *mockSessionsRPC) ListSessionsFiltered(originAny []string) (*types.SessionListResponse, error) {
	m.lastOriginAny = originAny
	m.listCalls++
	if m.listErr != nil {
		return nil, m.listErr
	}
	return &types.SessionListResponse{Sessions: m.sessions}, nil
}

func (m *mockSessionsRPC) IsConnected() bool { return m.connected }

func newSessionsModelWithSessions(rpc SessionsRPCClient, sessions []types.Session) *SessionsModel {
	m := NewSessionsModel(rpc)
	// Seed the model with sessions directly (bypassing the RPC fetch)
	// and populate the table so the cursor has a valid target.
	m.sessions = sessions
	m.sortSessions()
	m.SetSize(120, 40)
	m.updateSessionsTable()
	return m
}

func TestSessionsModel_ArchiveKey_EmitsArchiveMsg(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "session one", LastActivity: "2026-06-29T10:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Press 'd' to archive the selected (first) session.
	cmd := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	if cmd == nil {
		t.Fatal("expected non-nil cmd from pressing 'd'")
	}

	msg := cmd()
	archiveMsg, ok := msg.(ArchiveSessionRequestedMsg)
	if !ok {
		t.Fatalf("expected ArchiveSessionRequestedMsg, got %T", msg)
	}
	if archiveMsg.SessionID != "s1" {
		t.Errorf("expected SessionID 's1', got %q", archiveMsg.SessionID)
	}
	if !archiveMsg.Archived {
		t.Error("expected Archived=true for a non-archived session")
	}
}

func TestSessionsModel_ArchiveKey_OnArchivedSession_TogglesOff(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "archived one", LastActivity: "2026-06-29T10:00:00Z", Archived: true},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	cmd := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	if cmd == nil {
		t.Fatal("expected non-nil cmd from pressing 'd'")
	}

	msg := cmd()
	archiveMsg, ok := msg.(ArchiveSessionRequestedMsg)
	if !ok {
		t.Fatalf("expected ArchiveSessionRequestedMsg, got %T", msg)
	}
	if archiveMsg.Archived {
		t.Error("expected Archived=false when toggling an already-archived session")
	}
}

func TestSessionsModel_DeleteKey_EmitsDeleteMsg(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "session one", LastActivity: "2026-06-29T10:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Press 'D' (shift+d) to permanently delete.
	cmd := m.Update(tea.KeyPressMsg{Code: 'D', Text: "D"})
	if cmd == nil {
		t.Fatal("expected non-nil cmd from pressing 'D'")
	}

	msg := cmd()
	delMsg, ok := msg.(DeleteSessionRequestedMsg)
	if !ok {
		t.Fatalf("expected DeleteSessionRequestedMsg, got %T", msg)
	}
	if delMsg.SessionID != "s1" {
		t.Errorf("expected SessionID 's1', got %q", delMsg.SessionID)
	}
}

func TestSessionsModel_ArchiveKey_EmptySessions_ReturnsNil(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, nil)

	cmd := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	if cmd != nil {
		t.Errorf("expected nil cmd when no sessions, got non-nil")
	}
}

func TestSessionsModel_DeleteKey_EmptySessions_ReturnsNil(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, nil)

	cmd := m.Update(tea.KeyPressMsg{Code: 'D', Text: "D"})
	if cmd != nil {
		t.Errorf("expected nil cmd when no sessions, got non-nil")
	}
}

func TestSessionsModel_SortSessions_ArchivedSinksToBottom(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "active", Name: "active", LastActivity: "2026-06-29T10:00:00Z", Archived: false},
		{ID: "archived", Name: "archived", LastActivity: "2026-06-29T11:00:00Z", Archived: true},
		{ID: "active2", Name: "active2", LastActivity: "2026-06-29T09:00:00Z", Archived: false},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	if m.sessions[2].ID != "archived" {
		t.Errorf("expected archived session at bottom, got order: %s, %s, %s",
			m.sessions[0].ID, m.sessions[1].ID, m.sessions[2].ID)
	}
}

func TestSessionsModel_SortSessions_StableWithinArchiveGroup(t *testing.T) {
	// Verify that non-archived sessions preserve activity-descending order
	// and archived sessions sink below all active ones.
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "a1", Name: "a1", LastActivity: "2026-06-29T10:00:00Z", Archived: false},
		{ID: "arch1", Name: "arch1", LastActivity: "2026-06-29T12:00:00Z", Archived: true},
		{ID: "a2", Name: "a2", LastActivity: "2026-06-29T09:00:00Z", Archived: false},
		{ID: "arch2", Name: "arch2", LastActivity: "2026-06-29T08:00:00Z", Archived: true},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Active first, by activity descending: a1, a2
	// Then archived, by activity descending: arch1, arch2
	want := []string{"a1", "a2", "arch1", "arch2"}
	for i, w := range want {
		if m.sessions[i].ID != w {
			t.Errorf("position %d: want %q, got %q", i, w, m.sessions[i].ID)
		}
	}
}

// --- Issue #173: same-second sub-ordering in the picker ---

// TestSessionsModel_SortSessions_SubSecondSameSecondOrder is the TUI half
// of the issue's acceptance line: two sessions touched within ONE
// wall-clock second must order by their sub-second stamps, newest first.
// The stamps use the wire shapes the daemon actually emits — time.Time
// JSON marshaling trims trailing fraction zeros, so a session touched at
// :05.000 arrives as "2026-06-29T10:00:05Z" and one touched at :05.5 as
// "2026-06-29T10:00:05.5Z". A raw string compare INVERTS that pair
// ('Z' 0x5A sorts above '.'); the parsed-time sort must not.
func TestSessionsModel_SortSessions_SubSecondSameSecondOrder(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		// deliberately newest-last in input so stable sort cannot luck out
		{ID: "whole-sec", Name: "whole-sec", LastActivity: "2026-06-29T10:00:05Z"},
		{ID: "half-sec", Name: "half-sec", LastActivity: "2026-06-29T10:00:05.5Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	if m.sessions[0].ID != "half-sec" {
		t.Fatalf("same-second order: row 0 = %q, want \"half-sec\" (:05.5 is newer than :05.0) — #173",
			m.sessions[0].ID)
	}
	// Fetch-order luck guard: reversing the input must not change the
	// result (this is exactly where SliceStable used to keep creation
	// order as the winner).
	m2 := newSessionsModelWithSessions(rpc, []types.Session{sessions[1], sessions[0]})
	if m2.sessions[0].ID != "half-sec" {
		t.Fatalf("reversed fetch order: row 0 = %q, want \"half-sec\" regardless of fetch order", m2.sessions[0].ID)
	}
}

// TestSessionsModel_SortSessions_FixedWidthNanos pins plain sub-second
// ordering between two distinct fractional stamps inside one second.
func TestSessionsModel_SortSessions_FixedWidthNanos(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "early", Name: "early", LastActivity: "2026-06-29T10:00:05.123456789Z"},
		{ID: "late", Name: "late", LastActivity: "2026-06-29T10:00:05.987654321Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	if m.sessions[0].ID != "late" {
		t.Errorf("row 0 = %q, want \"late\" (sub-second newest first)", m.sessions[0].ID)
	}
}

// TestSessionsModel_SortSessions_ExactTieBreak pins the deterministic
// tie-break the old string compare left to fetch order: identical
// activity stamps resolve on created_at (newer first), then id ascending.
func TestSessionsModel_SortSessions_ExactTieBreak(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "older-created", Name: "a", LastActivity: "2026-06-29T10:00:05Z", CreatedAt: "2026-06-29T09:00:00Z"},
		{ID: "newer-created", Name: "b", LastActivity: "2026-06-29T10:00:05Z", CreatedAt: "2026-06-29T09:30:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	if m.sessions[0].ID != "newer-created" {
		t.Fatalf("activity tie: row 0 = %q, want \"newer-created\" (created_at tie-break)", m.sessions[0].ID)
	}

	// Full tie (same activity AND same created_at): id ascending decides,
	// never fetch order.
	m2 := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "z-sess", Name: "z", LastActivity: "2026-06-29T10:00:05Z", CreatedAt: "2026-06-29T09:00:00Z"},
		{ID: "a-sess", Name: "a", LastActivity: "2026-06-29T10:00:05Z", CreatedAt: "2026-06-29T09:00:00Z"},
	})
	if m2.sessions[0].ID != "a-sess" {
		t.Fatalf("full tie: row 0 = %q, want \"a-sess\" (id-ascending tie-break)", m2.sessions[0].ID)
	}
}

func TestSessionsModel_SelectedSession_ReturnsCursorTarget(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "s2", Name: "two", LastActivity: "2026-06-29T11:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Cursor starts at 0 after updateSessionsTable.
	s := m.selectedSession()
	if s == nil {
		t.Fatal("expected non-nil selected session")
	}
	if s.ID != "s2" {
		// sortSessions puts most recent first, so s2 (11:00) should be at index 0.
		t.Errorf("expected s2 at cursor 0, got %q", s.ID)
	}
}

func TestSessionsModel_SelectedSession_EmptyList_ReturnsNil(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, nil)

	if s := m.selectedSession(); s != nil {
		t.Errorf("expected nil when sessions list is empty, got %v", s)
	}
}

func TestSessionsModel_UpdateSessionsTable_DimsArchivedRows(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "active", Name: "active", Description: "active row", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "archived", Name: "archived", Description: "archived row", LastActivity: "2026-06-29T11:00:00Z", Archived: true},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	view := m.View()

	// Archived rows should contain ANSI escape codes from archivedRowStyle
	// and the "(archived)" prefix marker.
	if !contains(view, "(archived)") {
		t.Error("expected '(archived)' marker in rendered view")
	}
}

// contains is a minimal substring helper to avoid importing strings just for one call.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (func() bool {
		for i := 0; i <= len(s)-len(substr); i++ {
			if s[i:i+len(substr)] == substr {
				return true
			}
		}
		return false
	})()
}

// Compile-time check that errors is imported for potential future use in
// mock error scenarios. This prevents "imported and not used" if no test
// references errors yet.
var _ = errors.New

// L14 pin: a refresh (SessionsUpdateMsg) must preserve the user's selected
// session — the pre-fix GotoTop + reselect-first yanked the cursor back to
// the first session on every poll.
func TestSessionsModel_RefreshPreservesSelection(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "s2", Name: "two", LastActivity: "2026-06-29T11:00:00Z"},
		{ID: "s3", Name: "three", LastActivity: "2026-06-29T09:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Move the cursor down to the second session row (row 0 is the
	// unbound bucket header; sorted rows are s2, s1, s3).
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Text: "down"})
	sel := m.selectedSession()
	if sel == nil {
		t.Fatal("cursor did not land on a session row")
	}
	wantID := sel.ID
	if wantID == "s2" {
		t.Fatal("test setup: cursor still on the first session; move it again")
	}

	// Refresh with the same sessions (a poll): selection must survive.
	m.Update(SessionsUpdateMsg{Sessions: sessions})
	if m.selected == nil || m.selected.ID != wantID {
		t.Errorf("refresh reset selection to %v, want preserved %q", m.selected, wantID)
	}
	if got := m.selectedSession(); got == nil || got.ID != wantID {
		t.Errorf("cursor row after refresh = %v, want the row carrying %q", got, wantID)
	}
}

// L14 pin: a resize rebuilds the table too — the selection must survive it.
func TestSessionsModel_ResizePreservesSelection(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "s2", Name: "two", LastActivity: "2026-06-29T11:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Text: "down"})
	sel := m.selectedSession()
	if sel == nil {
		t.Fatal("cursor did not land on a session row")
	}
	wantID := sel.ID

	m.SetSize(100, 30)
	if m.selected == nil || m.selected.ID != wantID {
		t.Errorf("resize reset selection to %v, want preserved %q", m.selected, wantID)
	}
}

// L14 pin: when the selected session disappears from the refreshed list,
// the cursor falls back to the first session row (never a header).
func TestSessionsModel_RefreshFallsBackWhenSelectionDeleted(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "s2", Name: "two", LastActivity: "2026-06-29T11:00:00Z"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Text: "down"})
	if s := m.selectedSession(); s == nil || s.ID != "s1" {
		t.Fatalf("setup: cursor = %v, want s1", s)
	}

	// s1 was deleted elsewhere; the refresh no longer carries it.
	m.Update(SessionsUpdateMsg{Sessions: []types.Session{
		{ID: "s2", Name: "two", LastActivity: "2026-06-29T11:00:00Z"},
	}})
	if m.selected == nil || m.selected.ID != "s2" {
		t.Errorf("fallback selection = %v, want the first remaining session s2", m.selected)
	}
	if s := m.selectedSession(); s == nil || s.ID != "s2" {
		t.Errorf("fallback cursor row = %v, want s2", s)
	}
}

// L14 pin: a refresh that keeps the same selection must not refetch its
// plans on every poll; the first load still fetches.
func TestSessionsModel_RefreshSameSelectionSkipsPlansRefetch(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
	}
	m := NewSessionsModel(rpc)
	m.SetSize(120, 40)

	// First load fetches plans for the auto-selected session (batched with
	// the auto lineage fetch, so the cmd resolves to a tea.BatchMsg).
	cmd := m.Update(SessionsUpdateMsg{Sessions: sessions})
	if cmd == nil {
		t.Fatal("first load did not fetch plans")
	}
	if _, ok := extractMsg[SessionPlansUpdateMsg](drainBatchMsgs(cmd)); !ok {
		t.Fatal("first load command was not a plans fetch")
	}

	// Same-selection refresh: no plans refetch.
	if cmd := m.Update(SessionsUpdateMsg{Sessions: sessions}); cmd != nil {
		t.Errorf("same-selection refresh refetched plans (%T)", cmd())
	}
}

// L15 pin: the sessions help text advertises the sessions-scoped search,
// not the stale "global search" label.
func TestSessionsModel_HelpSearchLabel(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "s1", Name: "one", LastActivity: "2026-06-29T10:00:00Z"},
	})
	m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	out := m.View()
	if contains(out, "global search") {
		t.Errorf("help still says 'global search'\n%s", out)
	}
	if !contains(out, "search sessions") {
		t.Errorf("help missing the sessions-scoped search label\n%s", out)
	}
}

// TestSessionsModel_DesignationBadgeLowercase pins the lowercase-UI rule for
// the designation priority badge (bughunt 2026-11-19, L15-adjacent): an
// urgent/high priority renders "[urgent]"/"[high]", never the strings.ToUpper
// form "[URGENT]"/"[HIGH]". The badge text is contiguous even though lipgloss
// wraps it in ANSI color codes.
func TestSessionsModel_DesignationBadgeLowercase(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := NewSessionsModel(rpc)

	for _, priority := range []string{"urgent", "high"} {
		sess := &types.Session{
			ID:   "s-" + priority,
			Name: "designated session",
			Designation: &types.SessionDesignation{
				Status:   "requires_approval",
				Priority: priority,
			},
		}
		badge := m.getDesignationBadge(sess)
		want := "[" + priority + "]"
		if !contains(badge, want) {
			t.Errorf("priority %q: badge missing lowercase %q; got %q", priority, want, badge)
		}
		upper := "[" + strings.ToUpper(priority) + "]"
		if contains(badge, upper) {
			t.Errorf("priority %q: badge still renders uppercase %q (lowercase-UI rule violated); got %q", priority, upper, badge)
		}
	}

	// Non-urgent priorities carry no priority badge at all. (Check the
	// bracketed priority tokens, not a bare "[": ANSI escapes contain one.)
	normal := &types.Session{
		ID:   "s-normal",
		Name: "normal session",
		Designation: &types.SessionDesignation{
			Status:   "waiting_human",
			Priority: "normal",
		},
	}
	if badge := m.getDesignationBadge(normal); contains(badge, "[normal]") || contains(badge, "[NORMAL]") {
		t.Errorf("normal priority should render no priority badge; got %q", badge)
	}
}

// --- session-origin-views leaf 04: origin filter + group modes ---

func pressKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

// C4 default: the sessions tab's initial origin filter is HUMAN and the
// first fetch sends origin_any ["tui","cli","gui"].
func TestSessionsModel_OriginFilter_DefaultIsHumanOnFirstFetch(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := NewSessionsModel(rpc)
	m.SetSize(120, 40)

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init did not return a fetch command")
	}
	// Contract delta 2026-12-25 (tui-gui parity review, fix 2): Init now
	// sets the loading flag so the FIRST entry renders 'loading
	// sessions...' instead of a silently blank table mid-RPC.
	if !m.loading {
		t.Error("Init did not set loading; the first entry renders a blank table while the RPC is in flight")
	}
	msg := cmd()
	if _, ok := msg.(SessionsUpdateMsg); !ok {
		t.Fatalf("Init cmd msg = %T, want SessionsUpdateMsg", msg)
	}
	if len(rpc.lastOriginAny) != 3 || rpc.lastOriginAny[0] != "tui" ||
		rpc.lastOriginAny[1] != "cli" || rpc.lastOriginAny[2] != "gui" {
		t.Errorf("first fetch origin_any = %v, want [tui cli gui] (C4 default human)", rpc.lastOriginAny)
	}
	if m.originFilterMode != filterHuman {
		t.Errorf("default filter mode = %d, want filterHuman (%d)", m.originFilterMode, filterHuman)
	}
}

// C4 pinned cycle order: human -> voice -> employee -> agent -> other -> all
// -> human (the cycle starts at human by default), and the RPC carries the
// matching origin_any (nil for all/other).
func TestSessionsModel_OriginFilter_CycleOrderAndParams(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := NewSessionsModel(rpc)
	m.SetSize(120, 40)

	type step struct {
		wantMode  int
		wantLabel string
		wantAny   []string
	}
	steps := []step{
		{filterVoice, "voice", []string{"voice"}},
		{filterEmployee, "employee", []string{"employee"}},
		{filterAgent, "agent", []string{"agent"}},
		{filterOther, "other", nil}, // complement applied client-side; fetch unfiltered
		{filterAll, "all", nil},     // absent origin_any = ALL
		{filterHuman, "human", []string{"tui", "cli", "gui"}},
	}
	if m.originFilterMode != filterHuman {
		t.Fatalf("setup: default filter = %d, want filterHuman", m.originFilterMode)
	}
	for i, s := range steps {
		cmd := m.Update(pressKey('o'))
		if cmd == nil {
			t.Fatalf("step %d: 'o' did not trigger a refetch", i)
		}
		if msg, ok := cmd().(SessionsUpdateMsg); !ok || msg.Err != nil {
			t.Fatalf("step %d: 'o' cmd did not land a clean SessionsUpdateMsg (%T)", i, cmd())
		}
		if m.originFilterMode != s.wantMode {
			t.Fatalf("step %d: filter mode = %d, want %d", i, m.originFilterMode, s.wantMode)
		}
		if len(rpc.lastOriginAny) != len(s.wantAny) {
			t.Errorf("step %d: origin_any = %v, want %v", i, rpc.lastOriginAny, s.wantAny)
		} else {
			for j := range s.wantAny {
				if rpc.lastOriginAny[j] != s.wantAny[j] {
					t.Errorf("step %d: origin_any = %v, want %v", i, rpc.lastOriginAny, s.wantAny)
					break
				}
			}
		}
		if !strings.Contains(m.View(), "filter: "+s.wantLabel) {
			t.Errorf("step %d: status line missing %q", i, "filter: "+s.wantLabel)
		}
	}
}

// C4 "other" complement: client-side, on an unfiltered fetch. Rows whose
// origin is in {tui,cli,gui,voice,employee,agent} are dropped; legacy ""
// and the mcp/telegram/daemon origins survive.
func TestSessionsModel_OriginFilter_OtherComplementClientSide(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true, sessions: []types.Session{
		{ID: "h", Name: "h", Origin: "tui", LastActivity: "2026-06-29T13:00:00Z"},
		{ID: "v", Name: "v", Origin: "voice", LastActivity: "2026-06-29T12:00:00Z"},
		{ID: "e", Name: "e", Origin: "employee", LastActivity: "2026-06-29T11:00:00Z"},
		{ID: "a", Name: "a", Origin: "agent", LastActivity: "2026-06-29T10:00:00Z"},
		{ID: "m", Name: "m", Origin: "mcp", LastActivity: "2026-06-29T09:00:00Z"},
		{ID: "t", Name: "t", Origin: "telegram", LastActivity: "2026-06-29T08:00:00Z"},
		{ID: "d", Name: "d", Origin: "daemon", LastActivity: "2026-06-29T07:00:00Z"},
		{ID: "l", Name: "l", Origin: "", LastActivity: "2026-06-29T06:00:00Z"},
	}}
	m := NewSessionsModel(rpc)
	m.SetSize(120, 40)

	// cycle human -> voice -> employee -> agent -> other (4 presses)
	for range 4 {
		if cmd := m.Update(pressKey('o')); cmd != nil {
			m.Update(cmd())
		}
	}
	if m.originFilterMode != filterOther {
		t.Fatalf("filter = %d, want filterOther", m.originFilterMode)
	}
	// the fetch itself was unfiltered (server complement NOT used)
	if rpc.lastOriginAny != nil {
		t.Errorf("other-mode fetch sent origin_any %v, want nil (client-side complement)", rpc.lastOriginAny)
	}
	want := map[string]bool{"m": true, "t": true, "d": true, "l": true}
	if len(m.sessions) != len(want) {
		t.Fatalf("other-mode rows = %d, want %d (%v)", len(m.sessions), len(want), want)
	}
	for _, s := range m.sessions {
		if !want[s.ID] {
			t.Errorf("other-mode kept %q (origin %q), want only mcp/telegram/daemon/''", s.ID, s.Origin)
		}
	}
}

// C4: the status/header line reports both filter and group mode, lowercase.
func TestSessionsModel_GroupMode_HeaderReadout(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "s1", Name: "one", Origin: "tui", EmployeeID: "companion", Agents: []string{"coder"}},
	})
	if !containsAll(m.View(), "filter: human", "group: project") {
		t.Errorf("default header readout missing filter/group: %q", m.View())
	}
	m.Update(pressKey('g')) // -> employee
	if !containsAll(m.View(), "group: employee") {
		t.Errorf("header missing 'group: employee' after g")
	}
	m.Update(pressKey('g')) // -> agent
	if !containsAll(m.View(), "group: agent") {
		t.Errorf("header missing 'group: agent' after second g")
	}
	m.Update(pressKey('g')) // wraps -> project
	if !containsAll(m.View(), "group: project") {
		t.Errorf("header missing 'group: project' after wrap")
	}
	// lowercase UI rule: no uppercase in the mode readouts
	for _, banned := range []string{"Filter:", "Group:", "HUMAN", "PROJECT"} {
		if strings.Contains(m.View(), banned) {
			t.Errorf("header renders %q (must be lowercase)", banned)
		}
	}
}

// C4: cycling group mode does NOT refetch (rows are cached with
// employee_id/agents); cycling the origin filter DOES.
func TestSessionsModel_GroupMode_CycleNoRefetch(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	m := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "s1", Name: "one", Origin: "tui"},
	})
	before := rpc.listCalls
	if cmd := m.Update(pressKey('g')); cmd != nil {
		t.Errorf("'g' returned a cmd (%T), want pure re-render from cache", cmd)
	}
	if rpc.listCalls != before {
		t.Errorf("'g' refetched: listCalls %d -> %d", before, rpc.listCalls)
	}
	if cmd := m.Update(pressKey('o')); cmd == nil {
		t.Error("'o' returned nil cmd, want a refetch")
	} else {
		cmd()
		if rpc.listCalls != before+1 {
			t.Errorf("'o' refetch count = %d, want %d", rpc.listCalls, before+1)
		}
	}
}

// Issue #493 item 4: the session detail modal (showingDetail) had no key
// that ever set it true. `i` opens it, auto-fetches plans + lineage, renders
// the modal, and Esc closes it.
func TestSessionsModel_DetailKey_OpensModalAndFetches(t *testing.T) {
	rpc := &mockSessionsRPC{
		connected:  true,
		callResult: json.RawMessage(`{"plans":[],"ancestors":[],"children":[]}`),
	}
	m := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "s1", Name: "session one", LastActivity: "2026-06-29T10:00:00Z"},
	})

	cmd := m.Update(pressKey('i'))
	if !m.showingDetail {
		t.Fatal("'i' did not set showingDetail (detail modal unreachable)")
	}
	if cmd == nil {
		t.Fatal("'i' returned nil cmd, want plans + lineage fetches")
	}
	msgs := drainBatchMsgs(cmd)
	if _, ok := extractMsg[SessionPlansUpdateMsg](msgs); !ok {
		t.Errorf("'i' did not fetch plans (msgs: %#v)", msgs)
	}
	if _, ok := extractMsg[SessionLineageUpdateMsg](msgs); !ok {
		t.Errorf("'i' did not fetch lineage (msgs: %#v)", msgs)
	}
	if view := m.View(); !strings.Contains(view, "session:") {
		t.Errorf("detail modal not rendered after 'i':\n%s", view)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.showingDetail {
		t.Error("Escape did not close the session detail modal")
	}
}
