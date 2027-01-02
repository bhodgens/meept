package rpc

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// TestStrictSeam_RetainClaimUnknownKey pins the C1/C2 contract for the
// rpc.epistemic seam: with MEEPT_STRICT_DECODE=strict, memory.retainClaim
// must reject params carrying an unknown key with an error mentioning
// "unknown fields". With the env unset the seam default is Warn, so the
// unknown key is ignored and the call succeeds.
//
// This test compiles at HEAD and is RED on behavior: handleRetainClaim uses
// plain json.Unmarshal today, so it ignores extra_key even in strict mode.
// It passes once 01/02 routes params through strictjson.Policy("rpc.epistemic").
func TestStrictSeam_RetainClaimUnknownKey(t *testing.T) {
	h := newPurgeTestHandler(t)
	srv := New(&Config{SocketPath: filepath.Join(t.TempDir(), "test.sock")}, nil, slog.Default())
	h.RegisterEpistemicHandlers(srv)
	ctx := context.Background()
	params := json.RawMessage(`{"text":"t","extra_key":1}`)

	t.Run("strict", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "strict")
		_, err := srv.CallMethod(ctx, "memory.retainClaim", params)
		if err == nil {
			t.Fatal("expected error for unknown key under MEEPT_STRICT_DECODE=strict, got nil")
		}
		if !strings.Contains(err.Error(), "unknown fields") {
			t.Fatalf("error must mention unknown fields, got %v", err)
		}
	})

	t.Run("unset", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "")
		if _, err := srv.CallMethod(ctx, "memory.retainClaim", params); err != nil {
			t.Fatalf("expected no error with env unset (Warn default ignores unknown keys), got %v", err)
		}
	})
}
