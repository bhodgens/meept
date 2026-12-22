package config

import (
	"strings"
	"testing"
	"time"
)

// TestToolsIdempotencyDefaults pins the opt-in rule (issue #298 first
// slice, docs/agents/opt-in-defaults.md): the layer ships DISABLED and
// the lease resolves to the documented 300s default.
func TestToolsIdempotencyDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Tools.Idempotency.Enabled {
		t.Fatal("tools.idempotency.enabled must default to false (opt-in-defaults rule)")
	}
	if got := cfg.Tools.IdempotencyLease(); got != 300*time.Second {
		t.Fatalf("default lease = %s, want 300s", got)
	}
}

// TestToolsIdempotencyValidation pins the Validate contract: a negative
// lease is a config error; zero (unset) resolves to the default and is
// valid; an explicit positive value passes through.
func TestToolsIdempotencyValidation(t *testing.T) {
	neg := ToolsConfig{Idempotency: ToolIdempotencyConfig{Enabled: true, LeaseSeconds: -5}}
	if err := neg.Validate(); err == nil || !strings.Contains(err.Error(), "lease_seconds") {
		t.Fatalf("negative lease must be rejected naming lease_seconds, got %v", err)
	}

	zero := ToolsConfig{}
	if err := zero.Validate(); err != nil {
		t.Fatalf("unset block must validate (defaults), got %v", err)
	}
	if got := zero.IdempotencyLease(); got != 300*time.Second {
		t.Fatalf("unset lease resolves to %s, want 300s", got)
	}

	pos := ToolsConfig{Idempotency: ToolIdempotencyConfig{Enabled: true, LeaseSeconds: 60}}
	if err := pos.Validate(); err != nil {
		t.Fatalf("positive lease must validate, got %v", err)
	}
	if got := pos.IdempotencyLease(); got != 60*time.Second {
		t.Fatalf("explicit lease = %s, want 60s", got)
	}
}
