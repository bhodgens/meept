package models

// Branch 05 test gate (00T-lineage-tests.md): TUI lineage summary surface
// (contract C-E4, F6d).
//
// RED intent: types.Session lacks ParentSessionID/ParentKind and the sessions
// model has no lineage fetch (fetchSessionLineage + SessionLineageUpdateMsg).
// Fails RED on compile until leaves 01+04 land.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tui/types"
)

// sfLineageTUIRPC answers session.lineage with a fixed ancestors/children
// payload while recording called methods.
type sfLineageTUIRPC struct {
	mockSessionsRPC
	calls []string
}

func (r *sfLineageTUIRPC) Call(method string, params any) (json.RawMessage, error) {
	r.calls = append(r.calls, method)
	if method == "session.lineage" {
		raw, _ := json.Marshal(map[string]any{
			"ancestors": []map[string]any{{
				"id": "s-root01", "name": "root", "description": "root desc",
				"origin": "cli", "parent_kind": "",
				"created_at": "2026-12-20T00:00:00Z", "last_activity": "2026-12-20T00:00:00Z",
			}},
			"children": []map[string]any{{
				"id": "s-kid01", "name": "kid one", "description": "kid one",
				"origin": "agent", "parent_kind": "delegate",
				"created_at": "2026-12-20T00:00:01Z", "last_activity": "2026-12-20T00:00:02Z",
			}},
		})
		return raw, nil
	}
	return r.mockSessionsRPC.Call(method, params)
}

// TestGateLineageTUParentSummary pins the session detail header/pane summary
// line for the parent link: parent id + kind render for a child session.
func TestGateLineageTUParentSummary(t *testing.T) {
	rpc := &sfLineageTUIRPC{mockSessionsRPC: mockSessionsRPC{connected: true}}
	m := newSessionsModelWithSessions(rpc, []types.Session{{
		ID:              "s-child01",
		Name:            "child",
		ParentSessionID: "s-parent01",
		ParentKind:      "fork",
		LastActivity:    "2026-12-20T10:00:00Z",
	}})

	view := m.View()
	for _, want := range []string{"parent", "s-parent01", "fork"} {
		if !strings.Contains(view, want) {
			t.Errorf("RED: sessions detail missing lineage summary %q:\n%s", want, view)
		}
	}
}

// TestGateLineageTUChildrenSummary pins the children fetch + render: calling
// fetchSessionLineage yields a SessionLineageUpdateMsg whose application puts
// the children summary line (child name/id) in the detail pane.
func TestGateLineageTUChildrenSummary(t *testing.T) {
	rpc := &sfLineageTUIRPC{mockSessionsRPC: mockSessionsRPC{connected: true}}
	m := newSessionsModelWithSessions(rpc, []types.Session{{
		ID:              "s-parent01",
		Name:            "parent",
		ParentSessionID: "s-root01",
		ParentKind:      "fork",
		LastActivity:    "2026-12-20T10:00:00Z",
	}})

	cmd := m.fetchSessionLineage("s-parent01")
	if cmd == nil {
		t.Fatal("RED: fetchSessionLineage returned nil cmd")
	}
	msg := cmd()
	if _, ok := msg.(SessionLineageUpdateMsg); !ok {
		t.Fatalf("expected SessionLineageUpdateMsg, got %T", msg)
	}
	m.Update(msg)

	view := m.View()
	for _, want := range []string{"children", "kid one"} {
		if !strings.Contains(view, want) {
			t.Errorf("RED: sessions detail missing children summary %q:\n%s", want, view)
		}
	}
	found := false
	for _, c := range rpc.calls {
		if c == "session.lineage" {
			found = true
		}
	}
	if !found {
		t.Errorf("fetchSessionLineage did not call session.lineage (calls: %v)", rpc.calls)
	}
}

// TestGateLineageTUIAutoFetchOnSelection pins the auto-fetch contract: when
// the selected session changes (initial list landing or cursor move), the
// model fetches session.lineage alongside plans without waiting for the `t`
// key.
func TestGateLineageTUIAutoFetchOnSelection(t *testing.T) {
	rpc := &sfLineageTUIRPC{mockSessionsRPC: mockSessionsRPC{connected: true}}
	m := newSessionsModelWithSessions(rpc, []types.Session{
		{ID: "s-old01", Name: "old", LastActivity: "2026-12-20T10:00:00Z"},
	})

	// Refresh lands a different session as the selection: the old row
	// vanished, so the model opens the new session's detail automatically.
	cmd := m.Update(SessionsUpdateMsg{Sessions: []types.Session{
		{ID: "s-new01", Name: "new", LastActivity: "2026-12-20T11:00:00Z"},
	}})
	if cmd == nil {
		t.Fatal("selection change returned nil cmd; expected plans+lineage fetches")
	}
	msgs := drainBatchMsgs(cmd)
	if _, ok := extractMsg[SessionLineageUpdateMsg](msgs); !ok {
		t.Errorf("selection change did not fetch session.lineage (msgs: %#v)", msgs)
	}
	found := false
	for _, c := range rpc.calls {
		if c == "session.lineage" {
			found = true
		}
	}
	if !found {
		t.Errorf("auto-fetch did not call session.lineage (calls: %v)", rpc.calls)
	}
}
