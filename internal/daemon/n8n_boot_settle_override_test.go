package daemon

// Delta-C C-08 pin: the n8n boot-recovery settle wait is per-Components
// state, not mutable package state.
//
// It used to be `var n8nBootRecoverySettle = 5*time.Second`, mutated by the
// halfOpen gating tests and restored in Cleanup — fine only while those tests
// are serial: a t.Parallel() or a -count rerun that left it shortened made
// the boot settle window test-order dependent. The wait is now a const
// (n8nBootRecoverySettleDefault) that no code can mutate, plus a Components
// override (N8nBootRecoverySettle) each test sets on its OWN instance, the
// same shape as SessionAgingInterval.

import (
	"testing"
	"time"
)

// TestN8nBootSettleDelay_DefaultAndOverride pins both halves of the seam: the
// production default is untouchable, and the override lives on the instance.
func TestN8nBootSettleDelay_DefaultAndOverride(t *testing.T) {
	if n8nBootRecoverySettleDefault != 5*time.Second {
		t.Fatalf("production settle = %v, want the 5s boot window", n8nBootRecoverySettleDefault)
	}

	c := &Components{}
	if got := c.n8nBootSettleDelay(); got != n8nBootRecoverySettleDefault {
		t.Errorf("zero-value override resolved to %v, want the default %v", got, n8nBootRecoverySettleDefault)
	}

	c.N8nBootRecoverySettle = 5 * time.Millisecond
	if got := c.n8nBootSettleDelay(); got != 5*time.Millisecond {
		t.Errorf("override resolved to %v, want 5ms", got)
	}

	// A second instance is unaffected — the override is not shared state.
	other := &Components{}
	if got := other.n8nBootSettleDelay(); got != n8nBootRecoverySettleDefault {
		t.Errorf("sibling Components saw the shortened wait (%v): the override leaked across instances", got)
	}

	// Negative/zero overrides fall back to the production default.
	c.N8nBootRecoverySettle = -time.Second
	if got := c.n8nBootSettleDelay(); got != n8nBootRecoverySettleDefault {
		t.Errorf("negative override resolved to %v, want the default %v", got, n8nBootRecoverySettleDefault)
	}

	// Nil receiver is safe (the recovery loop can be reached on a partially
	// built Components in tests).
	var nilC *Components
	if got := nilC.n8nBootSettleDelay(); got != n8nBootRecoverySettleDefault {
		t.Errorf("nil receiver resolved to %v, want the default %v", got, n8nBootRecoverySettleDefault)
	}
}
