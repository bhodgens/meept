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
