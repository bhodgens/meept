package builtin

// B-01 red-proof pin: the shell tool's per-call timeout is capped when the turn
// holds a durable lease and left uncapped when it does not (non-chat lanes keep
// today's behavior byte-identically).

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/tools"
)

func TestShellEffectiveTimeoutLeaseCap(t *testing.T) {
	tool := &ShellExecuteTool{defaultTimeout: 30 * time.Second}

	// No lease in ctx: a large explicit timeout is honored uncapped (legacy).
	if got := tool.effectiveTimeout(context.Background(), map[string]any{"timeout": float64(600)}); got != 600*time.Second {
		t.Fatalf("no-lease timeout = %v, want 600s (must NOT cap lease-less turns)", got)
	}
	// Default (no arg) with no lease: unchanged.
	if got := tool.effectiveTimeout(context.Background(), nil); got != 30*time.Second {
		t.Fatalf("no-lease default = %v, want 30s", got)
	}

	// Lease present: capped at the derived bound.
	capDur := 4 * time.Minute
	ctx := tools.ContextWithLeaseTimeoutCap(context.Background(), capDur)
	if got := tool.effectiveTimeout(ctx, map[string]any{"timeout": float64(600)}); got != capDur {
		t.Fatalf("lease timeout = %v, want cap %v (single call must not outlive the lease)", got, capDur)
	}
	// A small explicit timeout under the cap is untouched.
	if got := tool.effectiveTimeout(ctx, map[string]any{"timeout": float64(5)}); got != 5*time.Second {
		t.Fatalf("under-cap timeout = %v, want 5s", got)
	}
}

func TestLeaseShellTimeoutCapDerivation(t *testing.T) {
	if got := tools.LeaseShellTimeoutCap(5 * time.Minute); got != 4*time.Minute {
		t.Fatalf("LeaseShellTimeoutCap(5m) = %v, want 4m", got)
	}
	if got := tools.LeaseShellTimeoutCap(30 * time.Second); got != 0 {
		t.Fatalf("LeaseShellTimeoutCap(30s) = %v, want 0 (no cap below margin)", got)
	}
}
