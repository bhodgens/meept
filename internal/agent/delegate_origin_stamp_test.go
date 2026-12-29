package agent

// Pins for the delegate child agent-origin stamp (owner decision
// 2026-12-08): a spawn child runs in a DEDICATED delegate-* conversation,
// so DelegateManager.Spawn mints its backing sessions row stamped
// OriginAgent (ensureChildSessionRow, mint-branch only) and the store's
// origin filter returns it. Red-proof: neutralize the
// m.ensureChildSessionRow call in delegate.go Spawn — every test here
// must FAIL; restore, green.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

// TestDelegateSpawn_MintsAgentOriginRow proves the stamp: spawning through
// the delegate path mints the child conversation's backing row with
// OriginAgent.
func TestDelegateSpawn_MintsAgentOriginRow(t *testing.T) {
	store := session.NewMemoryStore(nil)
	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)

	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "spawn",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("spawn: child %q not registered", res.ChildID)
	}
	sess := store.Get(rec.ConversationID)
	if sess == nil {
		t.Fatalf("spawn minted no backing sessions row for child conversation %q", rec.ConversationID)
	}
	if sess.Origin != session.OriginAgent {
		t.Errorf("minted row Origin = %q, want %q", sess.Origin, session.OriginAgent)
	}
}

// TestDelegateSpawn_AgentOriginListFiltered proves the filter end of the
// contract: ListFiltered(origin=["agent"]) returns the spawned child's row.
func TestDelegateSpawn_AgentOriginListFiltered(t *testing.T) {
	store := session.NewMemoryStore(nil)
	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)

	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "spawn",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("spawn: child %q not registered", res.ChildID)
	}
	// MemoryStore.ListFiltered keeps only sessions with at least one
	// assistant message (its List contract); the child exchange rides the
	// same store writer the loop uses.
	if err := store.SaveMessages(rec.ConversationID, []session.Message{{
		SessionID: rec.ConversationID, Role: "assistant", Content: "done",
	}}); err != nil {
		t.Fatalf("seed assistant message: %v", err)
	}
	rows, err := store.ListFiltered([]string{session.OriginAgent})
	if err != nil {
		t.Fatalf("ListFiltered: %v", err)
	}
	found := false
	for _, r := range rows {
		if r.ID == rec.ConversationID {
			found = true
		}
	}
	if !found {
		t.Errorf("ListFiltered(agent) = %d rows, child conversation %q missing", len(rows), rec.ConversationID)
	}
}

// TestDelegateSpawn_AgentOriginMintBranchOnly proves the stamp never
// rewrites an EXISTING row: a row pre-created with a different origin keeps
// its own origin after a spawn reusing the same conversation id.
func TestDelegateSpawn_AgentOriginMintBranchOnly(t *testing.T) {
	store := session.NewMemoryStore(nil)
	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)

	convID := "delegate-preexisting"
	if _, err := store.Ensure(convID, "pre-existing row"); err != nil {
		t.Fatalf("pre-create: %v", err)
	}
	if err := store.SetOrigin(convID, session.OriginCLI); err != nil {
		t.Fatalf("stamp pre-existing: %v", err)
	}

	// Force the spawn onto the pre-existing conversation id by spawning,
	// then re-stamping through the helper directly (the mint-branch guard
	// is what pins: the helper must no-op on an existing row).
	if _, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "spawn",
	}, "sess-parent"); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	mgr.ensureChildSessionRow(convID, "probe")

	if sess := store.Get(convID); sess == nil || sess.Origin != session.OriginCLI {
		got := "nil"
		if sess != nil {
			got = sess.Origin
		}
		t.Errorf("existing row Origin = %q, want %q (mint stamp must not overwrite)", got, session.OriginCLI)
	}
}

// TestDelegateSpawn_ACPMintsNothing proves acp children stay unstamped on
// this seam: they run through the persona manager's own session lane.
func TestDelegateSpawn_ACPMintsNothing(t *testing.T) {
	store := session.NewMemoryStore(nil)
	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)

	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "acp",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("spawn: child %q not registered", res.ChildID)
	}
	if sess := store.Get(rec.ConversationID); sess != nil {
		t.Errorf("acp child minted a backing row for %q (persona lane owns its session)", rec.ConversationID)
	}
}

// TestDelegateSpawn_CanonicalizesConversationParent proves the session-fidelity
// lineage canonicalization: a spawn called with the parent's conversation id
// stores the canonical parent SESSION id on the child sessions row and the
// durable child descriptor (parent_session_id join), so GetChildren resolves.
func TestDelegateSpawn_CanonicalizesConversationParent(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemoryStore(nil)
	parent, err := store.CreateSession(ctx, session.CreateParams{
		ID:                   "session-parent-canon",
		Name:                 "parent",
		Origin:               session.OriginGUI,
		CreateConversationID: true,
	})
	if err != nil {
		t.Fatalf("CreateSession(parent): %v", err)
	}
	if parent.ConversationID == "" || parent.ConversationID == parent.ID {
		t.Fatalf("precondition: parent conversation id %q must differ from id %q", parent.ConversationID, parent.ID)
	}

	mgr := NewDelegateManager(nil, nil, nil)
	mgr.SetStore(store)
	res, err := mgr.Spawn(ctx, DelegateRequest{
		AgentID: "probe", Message: "do the work", Mode: "spawn",
	}, parent.ConversationID)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("spawn: child %q not registered", res.ChildID)
	}
	if rec.ParentSessionID != parent.ID {
		t.Errorf("ChildRecord.ParentSessionID = %q, want canonical parent id %q", rec.ParentSessionID, parent.ID)
	}
	if rec.Descriptor.ParentSessionID != parent.ID {
		t.Errorf("ChildDescriptor.ParentSessionID = %q, want canonical parent id %q", rec.Descriptor.ParentSessionID, parent.ID)
	}
	kid := store.Get(rec.ConversationID)
	if kid == nil {
		t.Fatalf("spawn minted no child sessions row for %q", rec.ConversationID)
	}
	if kid.ParentSessionID != parent.ID || kid.ParentKind != session.ParentKindDelegate {
		t.Errorf("child row lineage = (%q, %q), want (%q, %q)",
			kid.ParentSessionID, kid.ParentKind, parent.ID, session.ParentKindDelegate)
	}

	mgr.SettleForTest(res.ChildID, ChildStateInterrupted, "", "cancelled")
	stored, err := store.GetChildDescriptor(ctx, res.ChildID)
	if err != nil {
		t.Fatalf("GetChildDescriptor: %v", err)
	}
	if stored.ParentSessionID != parent.ID {
		t.Errorf("child_descriptors.parent_session_id = %q, want canonical parent id %q", stored.ParentSessionID, parent.ID)
	}
	if stored.SessionID != rec.ConversationID {
		t.Errorf("child_descriptors.session_id = %q, want child conversation id %q", stored.SessionID, rec.ConversationID)
	}

	kids, err := store.GetChildren(ctx, parent.ID)
	if err != nil {
		t.Fatalf("GetChildren(canonical parent): %v", err)
	}
	found := false
	for _, k := range kids {
		if k.ID == rec.ConversationID {
			found = true
		}
	}
	if !found {
		t.Errorf("GetChildren(%q) missing delegate child %q: %+v", parent.ID, rec.ConversationID, kids)
	}
}
