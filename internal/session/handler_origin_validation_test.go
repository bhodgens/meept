package session

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/bhodgens/meept/pkg/models"
)

// Pins for bughunt 2026-12-08 D F1 (RPC surface): session.list with an
// unknown origin_any value returns an RPC ERROR (matching the handler's
// existing error shape), never a silent zero-row listing. Absent/empty
// origin_any keeps the legacy ALL-rows identity.

func TestHandlerListRejectsUnknownOrigin(t *testing.T) {
	store := NewMemoryStore(slog.New(slog.DiscardHandler))
	handler := NewHandler(store, nil, slog.New(slog.DiscardHandler))

	seed, err := store.Create("rpc-origin-seed")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetOrigin(seed.ID, OriginTUI); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}
	// ListFiltered only surfaces sessions with at least one assistant
	// message — give the seed one so the origin filter is observable.
	if err := store.SaveMessages(seed.ID, []Message{{Role: "assistant", Content: "hi"}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	call := func(t *testing.T, payload string) (any, error) {
		t.Helper()
		return handler.handleList(&models.BusMessage{Payload: []byte(payload)})
	}

	// Unknown origin: ERROR naming the value and the valid set.
	_, err = call(t, `{"origin_any":["nonsense"]}`)
	if err == nil {
		t.Fatal("unknown origin_any must ERROR, got nil")
	}
	if !strings.Contains(err.Error(), "nonsense") || !strings.Contains(err.Error(), "valid origins") {
		t.Fatalf("error must name the bad value and the valid set, got: %v", err)
	}

	// Valid origin: passes, returns only the matching bucket.
	resp, err := call(t, `{"origin_any":["tui"]}`)
	if err != nil {
		t.Fatalf("valid origin_any rejected: %v", err)
	}
	sessions := resp.(map[string]any)["sessions"].([]*Session)
	if len(sessions) != 1 || sessions[0].ID != seed.ID {
		t.Fatalf("valid origin_any: want only %s, got %v", seed.ID, sessions)
	}

	// Absent origin_any: legacy ALL-rows identity still works.
	payload, _ := json.Marshal(map[string]any{})
	resp, err = call(t, string(payload))
	if err != nil {
		t.Fatalf("absent origin_any must stay valid: %v", err)
	}
	sessions = resp.(map[string]any)["sessions"].([]*Session)
	if len(sessions) != 1 {
		t.Fatalf("absent origin_any: want all rows (1), got %v", sessions)
	}
}

// TestHandleForkMsg_ViewerRefusal pins contract C2 (fork audit gap G3) on the
// RPC/bus surface: a session.fork bus request carrying a viewer identity that
// cannot read the source session (owned by another user) is refused with a
// not-found error and creates no session. The bus carries no identity — the
// explicit viewer field mirrors session.collection.*'s explicit owner_id —
// so a nil/absent viewer (single-user legacy) stays allowed, as does the
// owner's own viewer.
func TestHandleForkMsg_ViewerRefusal(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()
	ctx := context.Background()
	h := NewHandler(store, nil, slog.New(slog.DiscardHandler))

	src, err := store.CreateForOwner(ctx, CreateForOwnerRequest{Name: "rpc-fork-viewer-src", OwnerID: "user-a"})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if err := store.SaveMessages(src.ID, []Message{{
		Role:      "user",
		Content:   "fork me",
		EntryType: "message",
		BranchID:  "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(src.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages = (%d, %v), want 1, nil", len(msgs), err)
	}

	call := func(t *testing.T, payload map[string]any) error {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		_, callErr := h.handleForkMsg(&models.BusMessage{Payload: raw})
		return callErr
	}
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"session_id": src.ID, "from_message_id": msgs[0].ID, "name": "rpc viewer fork"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	before, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	// A caller identity that cannot read the session is refused.
	err = call(t, base(map[string]any{"viewer_user_id": "user-b"}))
	if err == nil {
		t.Fatal("foreign viewer forked user A's session via session.fork, want refusal")
	}
	if !strings.Contains(err.Error(), "session not found") {
		t.Errorf("refusal error = %v, want a not-found error (no existence oracle)", err)
	}
	after, err := store.List()
	if err != nil {
		t.Fatalf("List(after refusal): %v", err)
	}
	if len(after) != len(before) {
		t.Errorf("refused RPC fork created a session: before=%d after=%d", len(before), len(after))
	}

	// The owner's own viewer identity forks normally.
	if err := call(t, base(map[string]any{"viewer_user_id": "user-a"})); err != nil {
		t.Fatalf("owner viewer fork: %v", err)
	}
	// No viewer identity (legacy single-user caller) still forks.
	if err := call(t, base(nil)); err != nil {
		t.Fatalf("absent-viewer fork: %v", err)
	}
}
