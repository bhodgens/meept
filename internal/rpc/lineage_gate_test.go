package rpc

// Branch 05 test gate (00T-lineage-tests.md): session.lineage RPC surface
// (contract C-E2, F6b).
//
// RED intent: session.lineage is not registered in RegisterProxyMethods and
// the session.Handler has no session.lineage topic handler; store lineage
// methods (SetParent/GetChildren/GetAncestors) do not exist yet. Fails RED on
// compile until leaves 01+02 land.

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

// TestGateLineageRPCRegistration pins the proxy registration: session.lineage
// is a registered RPC method after RegisterProxyMethods.
func TestGateLineageRPCRegistration(t *testing.T) {
	px := NewProxyHandler(nil)
	srv := New(&Config{SocketPath: ""}, nil, nil)
	px.RegisterProxyMethods(srv)
	if !srv.HasMethod("session.lineage") {
		t.Fatalf("RED: session.lineage not registered by RegisterProxyMethods (C-E2)")
	}
}

func sfLineageRPCFixture(t *testing.T) (*Server, *session.SQLiteStore) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("sfLineage: session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("sfLineage: close session store: %v", cerr)
		}
	})

	mb := bus.New(nil, quiet)
	t.Cleanup(mb.Close)

	h := session.NewHandler(store, mb, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	h.Start(ctx)
	t.Cleanup(func() {
		cancel()
		_ = h.Stop(context.Background())
	})

	srv := New(&Config{SocketPath: ""}, nil, nil)
	px := NewProxyHandler(mb)
	px.RegisterProxyMethods(srv)
	return srv, store
}

func sfLineageCall(t *testing.T, srv *Server, sessionID string) (map[string]any, error) {
	t.Helper()
	params, err := json.Marshal(map[string]string{"session_id": sessionID})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	res, callErr := srv.CallMethod(context.Background(), "session.lineage", params)
	if callErr != nil {
		return nil, callErr
	}
	if m, ok := res.(map[string]any); ok {
		return m, nil
	}
	raw, merr := json.Marshal(res)
	if merr != nil {
		t.Fatalf("re-marshal result %T: %v", res, merr)
	}
	var m map[string]any
	if uerr := json.Unmarshal(raw, &m); uerr != nil {
		t.Fatalf("decode result %s: %v", raw, uerr)
	}
	return m, nil
}

func sfLineageRefCheck(t *testing.T, entry map[string]any) {
	t.Helper()
	for _, key := range []string{
		"id", "name", "description", "origin", "parent_kind", "created_at", "last_activity",
	} {
		if _, ok := entry[key]; !ok {
			t.Errorf("SessionRef missing key %q: %v", key, entry)
		}
	}
}

// TestGateLineageRPCShape pins the C-E2 RPC response shape end-to-end:
// session.lineage {session_id} -> {ancestors:[SessionRef], children:[SessionRef]}
// with the exact SessionRef keys; unknown ids answer an error.
func TestGateLineageRPCShape(t *testing.T) {
	ctx := context.Background()
	srv, store := sfLineageRPCFixture(t)

	root, err := store.Create("rpc-root")
	if err != nil {
		t.Fatalf("Create root: %v", err)
	}
	child, err := store.Create("rpc-child")
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	grand, err := store.Create("rpc-grand")
	if err != nil {
		t.Fatalf("Create grand: %v", err)
	}
	if err := store.SetParent(ctx, child.ID, root.ID, "fork", 0); err != nil {
		t.Fatalf("SetParent(child): %v", err)
	}
	if err := store.SetParent(ctx, grand.ID, child.ID, "delegate", 0); err != nil {
		t.Fatalf("SetParent(grand): %v", err)
	}

	// Root: no ancestors, one fork child.
	res, err := sfLineageCall(t, srv, root.ID)
	if err != nil {
		t.Fatalf("session.lineage(root): %v", err)
	}
	if e, hasErr := res["error"]; hasErr && e != "" {
		t.Fatalf("session.lineage(root) answered error: %v", e)
	}
	ancs, ok := res["ancestors"].([]any)
	if !ok {
		t.Fatalf("ancestors is %T, want array (result %v)", res["ancestors"], res)
	}
	if len(ancs) != 0 {
		t.Errorf("root ancestors = %d, want 0", len(ancs))
	}
	kids, ok := res["children"].([]any)
	if !ok {
		t.Fatalf("children is %T, want array (result %v)", res["children"], res)
	}
	if len(kids) != 1 {
		t.Fatalf("root children = %d, want 1", len(kids))
	}
	childRef, ok := kids[0].(map[string]any)
	if !ok {
		t.Fatalf("child ref is %T, want object", kids[0])
	}
	sfLineageRefCheck(t, childRef)
	if childRef["id"] != child.ID {
		t.Errorf("child ref id = %v, want %s", childRef["id"], child.ID)
	}
	if childRef["parent_kind"] != "fork" {
		t.Errorf("child ref parent_kind = %v, want fork", childRef["parent_kind"])
	}

	// Grandchild: ancestors = {child, root}, no children.
	grandRes, err := sfLineageCall(t, srv, grand.ID)
	if err != nil {
		t.Fatalf("session.lineage(grand): %v", err)
	}
	gAnc, ok := grandRes["ancestors"].([]any)
	if !ok {
		t.Fatalf("grand ancestors is %T, want array", grandRes["ancestors"])
	}
	if len(gAnc) != 2 {
		t.Fatalf("grand ancestors = %d, want 2", len(gAnc))
	}
	ids := map[string]bool{}
	for _, a := range gAnc {
		ref, ok := a.(map[string]any)
		if !ok {
			t.Fatalf("ancestor ref is %T, want object", a)
		}
		sfLineageRefCheck(t, ref)
		id, _ := ref["id"].(string)
		ids[id] = true
	}
	if !ids[root.ID] || !ids[child.ID] {
		t.Errorf("grand ancestor ids = %v, want %s and %s", ids, root.ID, child.ID)
	}
	gKids, ok := grandRes["children"].([]any)
	if !ok {
		t.Fatalf("grand children is %T, want array", grandRes["children"])
	}
	if len(gKids) != 0 {
		t.Errorf("grand children = %d, want 0", len(gKids))
	}

	// Unknown id: error (Go error or {"error": ...} payload).
	unkRes, unkErr := sfLineageCall(t, srv, "session-does-not-exist")
	if unkErr == nil {
		if e, has := unkRes["error"]; !has || e == "" {
			t.Errorf("session.lineage(unknown) = %v with no error, want not-found error", unkRes)
		}
	}
}
