package session

import (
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
