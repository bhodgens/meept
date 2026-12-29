package session

// Pin: the atomic create path (C-A2) enforces the SAME duplicate-id contract
// on both stores. SQLiteStore.insertSessionLocked writes sessions.id as a
// PRIMARY KEY, so a caller-supplied id that already exists errors; MemoryStore
// used to overwrite the existing session (and its messages) in the map, so the
// same call succeeded on one store and failed on the other.
//
// Delta-audit finding M-5 (2026-12-28 scope A), verified at f0ffb751a.
// The pin drives BOTH stores through the public CreateSession surface and
// requires: first create wins, second create errors, the original row is
// untouched, and its messages survive.

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func dupParityLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestMemoryStoreCreateSession_DuplicateIDErrors(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(dupParityLogger())

	const id = "session-dup-parity-1"
	first, err := store.CreateSession(ctx, CreateParams{ID: id, Name: "first"})
	if err != nil {
		t.Fatalf("first CreateSession(%s): %v", id, err)
	}
	if err := store.SaveMessages(id, []Message{{Role: "user", Content: "keep me"}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	_, err = store.CreateSession(ctx, CreateParams{ID: id, Name: "second-should-not-win"})
	if err == nil {
		t.Fatalf("second CreateSession(%s) = nil error, want duplicate-id error", id)
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate-id error = %v, want an 'already exists' message", err)
	}

	// The original row is untouched: no silent overwrite.
	got := store.Get(id)
	if got == nil {
		t.Fatalf("Get(%s) = nil after refused duplicate create", id)
	}
	if got.Name != first.Name {
		t.Errorf("session name after refused create = %q, want %q (silent overwrite!)", got.Name, first.Name)
	}
	msgs, err := store.GetMessages(id, 0, 10)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Content != "keep me" {
		t.Errorf("messages after refused create = %+v, want the original one", msgs)
	}
}

// TestCreateSessionDuplicateIDContractParity pins that both stores answer the
// duplicate-id create identically (error), so a caller cannot depend on a
// store-specific outcome.
func TestCreateSessionDuplicateIDContractParity(t *testing.T) {
	ctx := context.Background()

	sqliteStore := newTestStore(t)
	defer sqliteStore.Close()
	memStore := NewMemoryStore(dupParityLogger())

	stores := map[string]Store{
		"sqlite": sqliteStore,
		"memory": memStore,
	}
	const id = "session-dup-parity-2"
	for name, st := range stores {
		if _, err := CreateSession(ctx, st, CreateParams{ID: id, Name: "one"}); err != nil {
			t.Fatalf("%s: first CreateSession: %v", name, err)
		}
		if _, err := CreateSession(ctx, st, CreateParams{ID: id, Name: "two"}); err == nil {
			t.Errorf("%s: second CreateSession with duplicate id = nil error, want error (store-parity contract)", name)
		}
		if got := st.Get(id); got == nil || got.Name != "one" {
			t.Errorf("%s: Get(%s) = %+v after refused create, want name %q", name, id, got, "one")
		}
	}
}
