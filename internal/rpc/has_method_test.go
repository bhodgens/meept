package rpc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
)

// TestHasMethod pins bughunt A1-11: the duplicate-registration probe needs
// a lookup-only check. HasMethod must report registry state WITHOUT
// dispatching the handler (the old CallMethod-based probe executed the
// real handler with nil params on every boot).
func TestHasMethod(t *testing.T) {
	s := New(&Config{SocketPath: ""}, nil, nil)

	if s.HasMethod("activity.query") {
		t.Fatal("HasMethod on empty registry = true, want false")
	}

	called := 0
	s.RegisterHandler("activity.query", func(ctx context.Context, params json.RawMessage) (any, error) {
		called++
		return nil, nil
	})

	if !s.HasMethod("activity.query") {
		t.Fatal("HasMethod after RegisterHandler = false, want true")
	}
	if s.HasMethod("activity.overview") {
		t.Fatal("HasMethod for unregistered method = true, want false")
	}
	// The lookup itself must never execute the handler.
	if called != 0 {
		t.Fatalf("HasMethod dispatched the handler (%d calls), want 0", called)
	}
}

// TestToolsetRPCGet pins session-fidelity C-C3 RPC read surface:
// metrics.toolset.get {hash} -> {hash, json, tool_count}; unknown hashes
// answer an error; nil store registration is a no-op.
func TestToolsetRPCGet(t *testing.T) {
	RegisterToolsetHandlers(New(&Config{SocketPath: ""}, nil, nil), nil) // nil store: no-op, no panic

	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	raw := []byte(`[{"type":"function","function":{"name":"shell"}}]`)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if err := store.UpsertToolSchemaBlob(hash, raw, 1); err != nil {
		t.Fatalf("UpsertToolSchemaBlob: %v", err)
	}

	s := New(&Config{SocketPath: ""}, nil, nil)
	RegisterToolsetHandlers(s, store)
	if !s.HasMethod("metrics.toolset.get") {
		t.Fatal("metrics.toolset.get not registered")
	}
	res, err := s.CallMethod(context.Background(), "metrics.toolset.get", json.RawMessage(`{"hash":"`+hash+`"}`))
	if err != nil {
		t.Fatalf("CallMethod: %v", err)
	}
	got, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result type = %T, want map[string]any", res)
	}
	if got["hash"] != hash {
		t.Errorf("hash = %v, want %q", got["hash"], hash)
	}
	if tc, _ := got["tool_count"].(int); tc != 1 {
		t.Errorf("tool_count = %v, want 1", got["tool_count"])
	}
	if _, ok := got["json"]; !ok {
		t.Errorf("result missing json key: %v", got)
	}
	if _, err := s.CallMethod(context.Background(), "metrics.toolset.get", json.RawMessage(`{"hash":"`+strings.Repeat("f", 64)+`"}`)); err == nil {
		t.Error("unknown hash error = nil, want not-found error")
	}
	if _, err := s.CallMethod(context.Background(), "metrics.toolset.get", json.RawMessage(`{}`)); err == nil {
		t.Error("missing hash error = nil, want validation error")
	}
}
