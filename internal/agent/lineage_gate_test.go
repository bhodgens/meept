package agent

// Branch 05 test gate (00T-lineage-tests.md): delegate child lineage stamping
// + child_descriptors.session_id join (contract C-E1, F6a).
//
// RED intent: DelegateManager.Spawn does not stamp the child session row's
// parent_session_id/parent_kind ("delegate"), and ChildDescriptorRecord has no
// SessionID populated at persist time. Fails RED on compile until leaves 01
// (session schema) and the delegate writer land.

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

func sfLineageDelegateStore(t *testing.T) *session.SQLiteStore {
	t.Helper()
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("sfLineage: open session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("sfLineage: close session store: %v", cerr)
		}
	})
	return store
}

// TestGateLineageDelegateStampsParent pins: a delegate Spawn stamps the child
// session row with (parentSessionID, "delegate", 0) and GetChildren(parent)
// returns the child row.
func TestGateLineageDelegateStampsParent(t *testing.T) {
	ctx := context.Background()
	store := sfLineageDelegateStore(t)

	parent, err := session.CreateSession(ctx, store, session.CreateParams{
		ID:                   "sess-lineage-parent",
		Name:                 "parent",
		Origin:               session.OriginTUI,
		CreateConversationID: true,
	})
	if err != nil {
		t.Fatalf("create parent session: %v", err)
	}

	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)
	res, err := mgr.Spawn(ctx, DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "spawn",
	}, parent.ID)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("Lookup(%s) = false", res.ChildID)
	}

	child := store.Get(rec.ConversationID)
	if child == nil {
		t.Fatalf("spawn minted no child session row for %q", rec.ConversationID)
	}
	if child.ParentSessionID != parent.ID {
		t.Errorf("RED: delegate child ParentSessionID = %q, want %q", child.ParentSessionID, parent.ID)
	}
	if child.ParentKind != "delegate" {
		t.Errorf("RED: delegate child ParentKind = %q, want delegate", child.ParentKind)
	}

	kids, err := store.GetChildren(ctx, parent.ID)
	if err != nil {
		t.Fatalf("GetChildren(parent): %v", err)
	}
	found := false
	for _, k := range kids {
		if k.ID == child.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("GetChildren(parent) missing delegate child %q: %+v", child.ID, kids)
	}
}

// TestGateLineageDelegateDescriptorSessionJoin pins the durable
// child_descriptors.session_id join: after the child settles and its descriptor
// persists, the record's SessionID names the child session row (joinable to
// its parent lineage).
func TestGateLineageDelegateDescriptorSessionJoin(t *testing.T) {
	ctx := context.Background()
	store := sfLineageDelegateStore(t)

	parent, err := session.CreateSession(ctx, store, session.CreateParams{
		ID:                   "sess-lineage-parent2",
		Name:                 "parent",
		Origin:               session.OriginTUI,
		CreateConversationID: true,
	})
	if err != nil {
		t.Fatalf("create parent session: %v", err)
	}

	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)
	res, err := mgr.Spawn(ctx, DelegateRequest{
		AgentID: "probe", Message: "seed message", Mode: "spawn",
	}, parent.ID)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	mgr.SettleForTest(res.ChildID, ChildStateInterrupted, "", "cancelled")

	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("Lookup(%s) = false", res.ChildID)
	}
	stored, err := store.GetChildDescriptor(ctx, res.ChildID)
	if err != nil {
		t.Fatalf("GetChildDescriptor: %v", err)
	}
	if stored.SessionID == "" {
		t.Fatalf("RED: child_descriptors.session_id empty for %s (not populated at persist)", res.ChildID)
	}
	if stored.SessionID != rec.ConversationID {
		t.Errorf("descriptor SessionID = %q, want child session %q", stored.SessionID, rec.ConversationID)
	}
	joined := store.Get(stored.SessionID)
	if joined == nil {
		t.Fatalf("store.Get(descriptor.SessionID=%q) = nil (join broken)", stored.SessionID)
	}
	if joined.ParentSessionID != parent.ID || joined.ParentKind != "delegate" {
		t.Errorf("joined child parent = (%q, %q), want (%q, delegate)",
			joined.ParentSessionID, joined.ParentKind, parent.ID)
	}
}
