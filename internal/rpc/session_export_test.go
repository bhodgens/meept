package rpc

// Focused tests for the session.export RPC surface (session-fidelity C-G5,
// leaf 07/05).

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

func TestSessionExportRPCMethodRegistered(t *testing.T) {
	px := NewProxyHandler(nil)
	srv := New(&Config{SocketPath: ""}, nil, nil)
	px.RegisterProxyMethods(srv)
	if !srv.HasMethod("session.export") {
		t.Fatalf("session.export not registered by RegisterProxyMethods")
	}
}

func expRPCFixture(t *testing.T) (*Server, *session.SQLiteStore) {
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

func TestSessionExportRPCShape(t *testing.T) {
	ctx := context.Background()
	srv, store := expRPCFixture(t)

	sess, err := store.Create("rpc-export")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SaveMessages(sess.ID, []session.Message{{
		Role: "user", Content: "hello export", EntryType: "message", BranchID: "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	params, err := json.Marshal(map[string]string{"session_id": sess.ID})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	res, callErr := srv.CallMethod(ctx, "session.export", params)
	if callErr != nil {
		t.Fatalf("session.export: %v", callErr)
	}
	m, ok := res.(map[string]any)
	if !ok {
		raw, merr := json.Marshal(res)
		if merr != nil {
			t.Fatalf("re-marshal result %T: %v", res, merr)
		}
		if uerr := json.Unmarshal(raw, &m); uerr != nil {
			t.Fatalf("decode result %s: %v", raw, uerr)
		}
	}
	docStr, ok := m["json"].(string)
	if !ok || docStr == "" {
		t.Fatalf("session.export result missing json string: %v", m)
	}
	var doc session.ExportDocument
	if err := json.Unmarshal([]byte(docStr), &doc); err != nil {
		t.Fatalf("decode export document: %v\njson=%s", err, docStr)
	}
	if doc.Format != session.ExportFormat || doc.SchemaVersion != session.ExportSchemaVersion {
		t.Errorf("doc header = (%q, %d)", doc.Format, doc.SchemaVersion)
	}
	if doc.Session == nil || doc.Session.ID != sess.ID {
		t.Errorf("doc session = %+v, want id %s", doc.Session, sess.ID)
	}
	if len(doc.Messages) != 1 || doc.Messages[0].Content != "hello export" {
		t.Errorf("doc messages = %+v", doc.Messages)
	}

	// Unknown session errors (the bus handler encodes errors as an
	// {error: "..."} result payload, matching session.lineage).
	badParams, err := json.Marshal(map[string]string{"session_id": "session-nope"})
	if err != nil {
		t.Fatalf("marshal bad params: %v", err)
	}
	if res, err := srv.CallMethod(ctx, "session.export", badParams); err == nil {
		if m, ok := res.(map[string]any); !ok || m["error"] == nil || m["error"] == "" {
			t.Errorf("session.export(unknown) = %v with no error, want not-found error", res)
		}
	}

	// Empty session_id errors.
	emptyParams, err := json.Marshal(map[string]string{"session_id": ""})
	if err != nil {
		t.Fatalf("marshal empty params: %v", err)
	}
	if res, err := srv.CallMethod(ctx, "session.export", emptyParams); err == nil {
		if m, ok := res.(map[string]any); !ok || m["error"] == nil || m["error"] == "" {
			t.Errorf("session.export(empty) = %v with no error, want error", res)
		}
	}
}
