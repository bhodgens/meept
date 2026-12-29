package session

// Branch 01 test gate (00T-timestamp-name-tests.md): title model contract
// C-A2 / master GC2, rows F4 of the branch Test Gate matrix.
//
// RED intent: both auto-namers (session.generate_description and
// session.refresh_title) still write Name unconditionally today, so the
// "Name untouched" assertions fail RED on the pre-implementation tree. The
// rename-durability test already passes today and pins the contract.
//
// NOTE: the client-side display fallback chain
// Description -> Name -> "Untitled" has no Go store symbol today (it lives
// in the TUI/GUI title derivation per leaf 03 T3); this gate pins the store
// preconditions (Description is the displayed title source, Name remains a
// stable label) plus the auto-namer/rename guards.

import (
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

// TestGateTitleAutoNamerNoNameWrite pins: with description_user_set=0, the
// auto-namers write Description only and NEVER write Name.
func TestGateTitleAutoNamerNoNameWrite(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	// generate_description path (no summarizer -> deterministic fallback).
	sess, err := store.Create("stable-label")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	h := NewHandler(store, nil, slog.Default())
	payload, err := json.Marshal(map[string]string{
		"session_id":    sess.ID,
		"first_message": "build the widget pipeline now",
	})
	if err != nil {
		t.Fatalf("marshal generate payload: %v", err)
	}
	if _, err := h.handleGenerateDescription(&models.BusMessage{Payload: payload}); err != nil {
		t.Fatalf("handleGenerateDescription: %v", err)
	}
	got := store.Get(sess.ID)
	if got == nil {
		t.Fatal("session disappeared after generate_description")
	}
	if got.Name != "stable-label" {
		t.Fatalf("auto-namer wrote Name: got %q, want unchanged %q (auto-namer must write Description only)", got.Name, "stable-label")
	}
	if got.Description == "" {
		t.Fatal("auto-namer did not write Description when description_user_set=0")
	}

	// refresh_title path.
	msgBus := bus.New(bus.DefaultConfig(), slog.Default())
	defer msgBus.Close()
	h2 := NewHandler(store, msgBus, slog.Default())
	h2.refresher = NewSessionRefresher(nil, slog.Default())
	refreshPayload, err := json.Marshal(RefreshRequest{SessionID: sess.ID, TurnCount: 5, Topic: "debugging"})
	if err != nil {
		t.Fatalf("marshal refresh payload: %v", err)
	}
	if _, err := h2.handleRefreshTitle(&models.BusMessage{Payload: refreshPayload}); err != nil {
		t.Fatalf("handleRefreshTitle: %v", err)
	}
	got = store.Get(sess.ID)
	if got == nil {
		t.Fatal("session disappeared after refresh_title")
	}
	if got.Name != "stable-label" {
		t.Fatalf("refresh_title wrote Name: got %q, want unchanged %q (auto-namer must never write Name)", got.Name, "stable-label")
	}
	if got.Description == "" {
		t.Fatal("refresh_title did not write Description when description_user_set=0")
	}
}

// TestGateTitleAutoNamerRespectsUserSet pins: once a user rename has set
// description_user_set=1, auto-namers leave BOTH Description and Name
// unchanged.
func TestGateTitleAutoNamerRespectsUserSet(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	sess, err := store.Create("stable-label")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.UpdateDescription(sess.ID, "user chosen title"); err != nil {
		t.Fatalf("UpdateDescription: %v", err)
	}

	h := NewHandler(store, nil, slog.Default())
	payload, err := json.Marshal(map[string]string{
		"session_id":    sess.ID,
		"first_message": "summarize this into an auto title",
	})
	if err != nil {
		t.Fatalf("marshal generate payload: %v", err)
	}
	if _, err := h.handleGenerateDescription(&models.BusMessage{Payload: payload}); err != nil {
		t.Fatalf("handleGenerateDescription: %v", err)
	}

	msgBus := bus.New(bus.DefaultConfig(), slog.Default())
	defer msgBus.Close()
	h2 := NewHandler(store, msgBus, slog.Default())
	h2.refresher = NewSessionRefresher(nil, slog.Default())
	refreshPayload, err := json.Marshal(RefreshRequest{SessionID: sess.ID, TurnCount: 5, Topic: "debugging"})
	if err != nil {
		t.Fatalf("marshal refresh payload: %v", err)
	}
	if _, err := h2.handleRefreshTitle(&models.BusMessage{Payload: refreshPayload}); err != nil {
		t.Fatalf("handleRefreshTitle: %v", err)
	}

	got := store.Get(sess.ID)
	if got == nil {
		t.Fatal("session disappeared")
	}
	if got.Description != "user chosen title" || !got.DescriptionUserSet {
		t.Fatalf("auto-namer clobbered user description: %q (user_set=%v), want %q (user_set=true)",
			got.Description, got.DescriptionUserSet, "user chosen title")
	}
	if got.Name != "stable-label" {
		t.Fatalf("auto-namer wrote Name despite user_set=1: got %q, want unchanged %q", got.Name, "stable-label")
	}
}

// TestGateTitleRenameWritesDescription pins: the user rename lane writes
// Description and sets description_user_set=1, leaves Name untouched, and
// the auto lane is a no-op afterwards.
func TestGateTitleRenameWritesDescription(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	sess, err := store.Create("stable-label")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.UpdateDescription(sess.ID, "renamed by user"); err != nil {
		t.Fatalf("UpdateDescription: %v", err)
	}
	got := store.Get(sess.ID)
	if got == nil {
		t.Fatal("session missing")
	}
	if got.Description != "renamed by user" {
		t.Errorf("Description = %q, want %q", got.Description, "renamed by user")
	}
	if !got.DescriptionUserSet {
		t.Error("DescriptionUserSet = false, want true after user rename")
	}
	if got.Name != "stable-label" {
		t.Errorf("Name = %q, want unchanged %q (user rename writes Description only)", got.Name, "stable-label")
	}

	written, err := store.UpdateDescriptionAuto(sess.ID, "auto text")
	if err != nil {
		t.Fatalf("UpdateDescriptionAuto: %v", err)
	}
	if written {
		t.Error("UpdateDescriptionAuto wrote after user_set=1, want no-op")
	}
	if again := store.Get(sess.ID); again == nil || again.Description != "renamed by user" || !again.DescriptionUserSet {
		t.Fatalf("auto lane mutated user description: %+v", again)
	}
}
