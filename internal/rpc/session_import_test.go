package rpc

// Focused tests for the session.import RPC surface (session-fidelity
// C-G6, leaf 07/06).

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

func TestSessionImportRPCMethodRegistered(t *testing.T) {
	px := NewProxyHandler(nil)
	srv := New(&Config{SocketPath: ""}, nil, nil)
	px.RegisterProxyMethods(srv)
	if !srv.HasMethod("session.import") {
		t.Fatalf("session.import not registered by RegisterProxyMethods")
	}
}

func impRPCFixture(t *testing.T) (*Server, *session.SQLiteStore) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close store: %v", cerr)
		}
	})

	mb := bus.New(nil, quiet)
	t.Cleanup(mb.Close)

	h := session.NewHandler(store, mb, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	h.Start(ctx)
	t.Cleanup(func() {
		cancel()
		if serr := h.Stop(context.Background()); serr != nil {
			t.Errorf("stop handler: %v", serr)
		}
	})

	srv := New(&Config{SocketPath: ""}, nil, nil)
	px := NewProxyHandler(mb)
	px.RegisterProxyMethods(srv)
	return srv, store
}

func TestSessionImportRPCShape(t *testing.T) {
	ctx := context.Background()
	srv, store := impRPCFixture(t)

	sess, err := store.Create("rpc-import-src")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SaveMessages(sess.ID, []session.Message{{
		Role: "user", Content: "hello import", EntryType: "message", BranchID: "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	raw, err := store.ExportSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	params, err := json.Marshal(map[string]any{"json": string(raw), "id_policy": "new"})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	res, callErr := srv.CallMethod(ctx, "session.import", params)
	if callErr != nil {
		t.Fatalf("session.import: %v", callErr)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("session.import result = %T, want object", res)
	}
	newID, _ := m["session_id"].(string)
	if newID == "" || newID == sess.ID {
		t.Errorf("session_id = %q, want minted id distinct from source %q", newID, sess.ID)
	}
	if imported, _ := m["imported"].(bool); !imported {
		t.Errorf("imported = %v, want true", m["imported"])
	}
	if skipped, _ := m["skipped"].(bool); skipped {
		t.Errorf("skipped = %v, want false", m["skipped"])
	}

	// Re-import of the same source is a reported skip over RPC.
	res2, callErr := srv.CallMethod(ctx, "session.import", params)
	if callErr != nil {
		t.Fatalf("second session.import: %v", callErr)
	}
	m2, ok := res2.(map[string]any)
	if !ok {
		t.Fatalf("second result = %T, want object", res2)
	}
	if skipped, _ := m2["skipped"].(bool); !skipped {
		t.Errorf("second skipped = %v, want true", m2["skipped"])
	}
	if imported, _ := m2["imported"].(bool); imported {
		t.Errorf("second imported = %v, want false", m2["imported"])
	}
	if reason, _ := m2["reason"].(string); reason == "" {
		t.Errorf("second reason empty, want skip report")
	}

	// Preserve over the existing source session id errors (the bus handler
	// encodes errors as an {error: "..."} result payload).
	preserve, err := json.Marshal(map[string]any{"json": string(raw), "id_policy": "preserve"})
	if err != nil {
		t.Fatalf("marshal preserve params: %v", err)
	}
	if res, err := srv.CallMethod(ctx, "session.import", preserve); err == nil {
		if m, ok := res.(map[string]any); !ok || m["error"] == nil || m["error"] == "" {
			t.Errorf("preserve over existing id = %v, want conflict error", res)
		}
	}

	// A malformed document errors without creating a session.
	bad, err := json.Marshal(map[string]any{"json": `{"format":"wrong"}`, "id_policy": "new"})
	if err != nil {
		t.Fatalf("marshal bad params: %v", err)
	}
	if res, err := srv.CallMethod(ctx, "session.import", bad); err == nil {
		if m, ok := res.(map[string]any); !ok || m["error"] == nil || m["error"] == "" {
			t.Errorf("bad document = %v, want validation error", res)
		}
	}

	// Empty json errors.
	empty, err := json.Marshal(map[string]any{"json": ""})
	if err != nil {
		t.Fatalf("marshal empty params: %v", err)
	}
	if res, err := srv.CallMethod(ctx, "session.import", empty); err == nil {
		if m, ok := res.(map[string]any); !ok || m["error"] == nil || m["error"] == "" {
			t.Errorf("empty json = %v, want error", res)
		}
	}
}
