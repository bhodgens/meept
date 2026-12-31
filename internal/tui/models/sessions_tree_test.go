package models

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/types"
)

// setGroupModeForTest drives the C4 group axis from tests inside the
// package (same effect as the `g` key without the refetch-free re-render
// indirection).
func setGroupModeForTest(m *SessionsModel, mode int) {
	m.groupMode = mode
	m.showMore = nil
	m.updateSessionsTable()
}

// C2 tree tests: sessions are grouped into project buckets using
//   bucketFor(s) = ProjectID || ProjectPath || "unbound"
// and left/right arrows collapse/expand a group's children.
//
// These tests reuse the existing mockSessionsRPC + newSessionsModelWithSessions
// helpers from sessions_test.go and assert only on model-level output (View()
// and the rendered table rows), so they compile against today's symbols and
// fail RED as assertion failures rather than compile errors.

func rightArrow() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyRight, Text: "right"} }
func leftArrow() tea.KeyPressMsg  { return tea.KeyPressMsg{Code: tea.KeyLeft, Text: "left"} }

// T1: with sessions across two projects plus an unbound one, View() must
// render a header row for every C2 bucket. The chosen session names contain
// no project text, so the only way these bucket names appear is via the
// tree's group headers.
//
// RED today: updateSessionsTable emits a flat title/created/activity table
// with no group headers, so "proj-alpha"/"proj-beta"/"unbound" are absent.
func TestSessionTree_GroupHeadersVisible(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "chat one", ProjectID: "proj-alpha"},
		{ID: "s2", Name: "chat two", ProjectID: "proj-beta"},
		{ID: "s3", Name: "chat three"}, // no project -> unbound
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	out := treeRowText(m)

	for _, header := range []string{"proj-alpha", "proj-beta", "unbound"} {
		if !strings.Contains(out, header) {
			t.Errorf("sessions View() is missing the project group header %q\n%s", header, out)
		}
	}
}

// T1 variant: a session carrying only ProjectPath (no ProjectID) must be
// bucketed under that path, per the C2 precedence (ID, then path, else
// unbound).
func TestSessionTree_ProjectPathFallbackBucket(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "path session", ProjectPath: "/work/pathproj"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	out := treeRowText(m)

	if !strings.Contains(out, "pathproj") {
		t.Errorf("sessions View() is missing the ProjectPath fallback bucket\n%s", out)
	}
}

func treeRowText(m *SessionsModel) string {
	var b strings.Builder
	for _, row := range m.table.Rows() {
		for _, cell := range row {
			b.WriteString(cell)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// T2: right arrow expands a group so its child sessions show; left arrow
// collapses it so they are hidden again. The child's marker appears nowhere
// else (the auto-selected session is the "keeper" sibling), so its presence
// in the rendered rows is an unambiguous signal of expansion.
//
// RED today: left/right arrows fall through to bubbles/table and do nothing,
// so the child row stays visible after a left press.
func TestSessionTree_LeftRightToggleChildren(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s0", Name: "group-keeper", ProjectID: "proj-alpha"},
		{ID: "s1", Name: "hidden-child-marker", ProjectID: "proj-alpha"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// Expand the first (selected) group.
	m.Update(rightArrow())
	if got := treeRowText(m); !strings.Contains(got, "hidden-child-marker") {
		t.Fatalf("right arrow did not expand the group; rows:\n%s", got)
	}

	// Collapse it: the child must disappear from the rendered rows.
	m.Update(leftArrow())
	if got := treeRowText(m); strings.Contains(got, "hidden-child-marker") {
		t.Errorf("left arrow did not collapse the group; child row still visible:\n%s", got)
	}
}

// L15 pin (UI lowercase rule, GUI parity): bucket headers render the
// bucket label lowercased while the grouping key keeps its raw case.
func TestSessionTree_BucketHeaderLowercased(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "chat one", ProjectID: "Proj-Alpha"},
		{ID: "s2", Name: "chat two", ProjectPath: "/Work/MixedCase"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	out := treeRowText(m)

	for _, want := range []string{"proj-alpha", "/work/mixedcase"} {
		if !strings.Contains(out, want) {
			t.Errorf("bucket header not lowercased: missing %q\n%s", want, out)
		}
	}
	for _, banned := range []string{"Proj-Alpha", "/Work/MixedCase"} {
		if strings.Contains(out, banned) {
			t.Errorf("bucket header renders raw-case label %q\n%s", banned, out)
		}
	}

	// The raw bucket key (namespace-prefixed) still drives collapse state:
	// left arrow on the header collapses the group even though its label
	// is lowercased. C4 pins the namespaced collapse keys: project-mode
	// keys carry the "proj:" prefix so a project named like an agent id
	// can never share collapsed state across group modes.
	projKey := bucketNSProject + "Proj-Alpha"
	m.table.SetCursor(m.headerRows[projKey])
	m.Update(leftArrow())
	if !m.collapsed[projKey] {
		t.Error("collapse state lost the raw-case namespaced bucket key")
	}
	if m.collapsed["Proj-Alpha"] {
		t.Error("collapse key is not namespace-prefixed in project mode")
	}
}

// --- session-origin-views leaf 04: group modes, cap, namespaces ---

// C4 employee group mode: buckets on EmployeeID, empty -> "unassigned".
func TestSessionTree_EmployeeGroupMode(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "emp one", EmployeeID: "companion"},
		{ID: "s2", Name: "emp two", EmployeeID: "companion"},
		{ID: "s3", Name: "no emp"},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	setGroupModeForTest(m, groupEmployee)

	out := treeRowText(m)
	if !strings.Contains(out, "companion (2)") {
		t.Errorf("employee mode missing 'companion (2)' bucket header:\n%s", out)
	}
	if !strings.Contains(out, "unassigned (1)") {
		t.Errorf("employee mode missing 'unassigned (1)' bucket header:\n%s", out)
	}
	// project buckets must NOT appear in employee mode
	if strings.Contains(out, unboundBucket) {
		t.Errorf("employee mode still renders project buckets:\n%s", out)
	}
}

// C4 agent group mode: a session fans out under EVERY agent id; empty ->
// "unassigned".
func TestSessionTree_AgentGroupModeFanOut(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "multi-agent", Agents: []string{"coder", "chat"}},
		{ID: "s2", Name: "no-agents", Agents: []string{}},
	}
	m := newSessionsModelWithSessions(rpc, sessions)
	setGroupModeForTest(m, groupAgent)

	out := treeRowText(m)
	for _, want := range []string{"coder (1)", "chat (1)", "unassigned (1)", "multi-agent"} {
		if !strings.Contains(out, want) {
			t.Errorf("agent mode missing %q (fan-out):\n%s", want, out)
		}
	}
	// the fan-out row repeats once per agent bucket: two rows carry
	// multi-agent's title cell
	seen := 0
	for _, row := range m.table.Rows() {
		if strings.Contains(row[0], "multi-agent") {
			seen++
		}
	}
	if seen != 2 {
		t.Errorf("multi-agent row copies = %d, want 2 (one per agent bucket)", seen)
	}
	// distinct namespace keys per bucket
	for _, k := range []string{"ag:coder", "ag:chat", "ag:unassigned"} {
		if _, ok := m.headerRows[k]; !ok {
			t.Errorf("missing namespaced header key %q: %v", k, m.headerRows)
		}
	}
}

// C4 collapse keys are namespace-safe across modes: a project literally
// named like an agent id keeps its own collapse state; collapsing in one
// mode must not collapse the same-named bucket in another mode.
func TestSessionTree_CollapseKeysNamespacedAcrossModes(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := []types.Session{
		{ID: "s1", Name: "proj child", ProjectID: "coder", Agents: []string{"coder"}},
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	if _, ok := m.headerRows["proj:coder"]; !ok {
		t.Fatalf("project-mode header key = %v, want proj:-prefixed", m.headerRows)
	}
	m.table.SetCursor(m.headerRows["proj:coder"])
	m.Update(leftArrow())
	if !m.collapsed["proj:coder"] {
		t.Fatal("project-mode collapse did not set proj: key")
	}

	// Switch to agent mode: the "coder" bucket there is a DIFFERENT key
	// (ag:coder) and must start expanded.
	setGroupModeForTest(m, groupAgent)
	if _, ok := m.headerRows["ag:coder"]; !ok {
		t.Fatalf("agent-mode header key = %v, want ag:-prefixed", m.headerRows)
	}
	if m.collapsed["ag:coder"] {
		t.Error("collapse state leaked across group modes (shared bucket name)")
	}
	rows := treeRowText(m)
	if !strings.Contains(rows, "proj child") {
		t.Errorf("agent-mode bucket wrongly inherited collapsed state:\n%s", rows)
	}
	// and the project-mode key is untouched
	if !m.collapsed["proj:coder"] {
		t.Error("group-mode switch lost the project-mode collapsed key")
	}
}

// C4 cap: 25 sessions in one bucket render 20 + a "show more (5)" row;
// Right/Enter extends by another 20 (no refetch), and the row vanishes at
// the end. show-more counts reset on refresh.
func TestSessionTree_BucketCapAndShowMore(t *testing.T) {
	rpc := &mockSessionsRPC{connected: true}
	sessions := make([]types.Session, 0, 25)
	for i := range 25 {
		sessions = append(sessions, types.Session{
			ID:           "s" + strconv.Itoa(i),
			Name:         "sess " + strconv.Itoa(i),
			ProjectID:    "oneproj",
			LastActivity: "2026-06-29T10:00:00Z",
		})
	}
	m := newSessionsModelWithSessions(rpc, sessions)

	// count visible child rows
	childRows := func() int {
		n := 0
		for _, s := range m.rowSessions {
			if s != nil {
				n++
			}
		}
		return n
	}
	if got := childRows(); got != bucketCapBase {
		t.Fatalf("initial visible child rows = %d, want cap %d", got, bucketCapBase)
	}
	// header says 25 total; show-more row says 5 hidden
	txt := treeRowText(m)
	if !strings.Contains(txt, "oneproj (25)") {
		t.Errorf("header count missing:\n%s", txt)
	}
	if !strings.Contains(txt, "show more (5)") {
		t.Fatalf("missing 'show more (5)' row:\n%s", txt)
	}
	callsBefore := rpc.listCalls

	// move cursor to the show-more row and press Right: +20 (covers all 5)
	smIdx := -1
	for i, k := range m.rowKinds {
		if k == rowKindShowMore {
			smIdx = i
		}
	}
	if smIdx < 0 {
		t.Fatal("no show-more row kind recorded")
	}
	m.table.SetCursor(smIdx)
	m.Update(rightArrow())
	if got := childRows(); got != 25 {
		t.Errorf("after expand: visible rows = %d, want 25", got)
	}
	if strings.Contains(treeRowText(m), "show more") {
		t.Error("show-more row still present after full expansion")
	}
	if rpc.listCalls != callsBefore {
		t.Errorf("show-more refetched (%d -> %d calls); cap must slice the cache", callsBefore, rpc.listCalls)
	}

	// Enter on a partial bucket extends rather than opening details
	m2 := newSessionsModelWithSessions(rpc, sessions)
	if cmd := m2.Update(SessionsUpdateMsg{Sessions: sessions}); cmd != nil {
		// plans fetch for the selection; drain it
		_ = cmd()
	}
	if got := childRowsLen(m2); got != bucketCapBase {
		t.Fatalf("refresh reset visible rows = %d, want cap %d", got, bucketCapBase)
	}
	smIdx = -1
	for i, k := range m2.rowKinds {
		if k == rowKindShowMore {
			smIdx = i
		}
	}
	m2.table.SetCursor(smIdx)
	cmd := m2.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
	if cmd != nil {
		if _, isSwitch := cmd().(SessionSwitchToChatMsg); isSwitch {
			t.Error("enter on show-more row emitted a session switch")
		}
	}
	if got := childRowsLen(m2); got == bucketCapBase {
		t.Errorf("enter on show-more did not extend the bucket (rows %d)", got)
	}
}

func childRowsLen(m *SessionsModel) int {
	n := 0
	for _, s := range m.rowSessions {
		if s != nil {
			n++
		}
	}
	return n
}
