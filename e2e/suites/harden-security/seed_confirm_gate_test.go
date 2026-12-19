//go:build e2e && harden_security_pending

// TestSeedSendConfirmation is the G-SEC F5 pin (finding E, leaf 07): the
// seeded send_message tool rule must require user confirmation, and the
// Engine decision for a send_message action must surface that through the
// confirmation gate. Behavior-assertion RED today: seed_rules.go seeds
// send_message with RequiresConfirmation:false and the Engine happily
// returns Allowed=true.
package harden_security

import (
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/security"
)

func TestSeedSendConfirmation(t *testing.T) {
	// (a) The seed table itself: leaf 07 flips this row to true (plus the
	// existing-seed migration update). Pin the row through the exported
	// SeedRules surface so the gate reads the shipped seed, not a copy.
	var found *security.SeedToolRule
	seed := security.SeedRules()
	for i := range seed.ToolRules {
		if seed.ToolRules[i].ToolName == "send_message" {
			found = &seed.ToolRules[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("seed table has no send_message tool rule (seed shape changed?)")
	}
	if !found.RequiresConfirmation {
		t.Errorf("seed send_message RequiresConfirmation = false, want true (finding E / leaf 07)")
	}

	// (b) The engine decision over a freshly-seeded DB: with the row
	// flagged, CheckForAgent stage 5 (baseConfirm) must gate the action
	// instead of permitting it.
	secCfg := &config.SecurityConfig{
		RequireConfirmationHigh:     true,
		RequireConfirmationCritical: true,
		BlockFinancial:              true,
	}
	eng, err := security.NewEngine(t.TempDir()+"/security.db", secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine: %v", err)
	}
	defer eng.Close()

	dec := eng.Check("send_message", "send_message",
		map[string]string{"message": "gate probe"}, "conv-gate-sec")
	if !dec.RequiresConfirmation || dec.Allowed {
		t.Errorf("engine Check(send_message): Allowed=%v RequiresConfirmation=%v; want Allowed=false RequiresConfirmation=true (seeded confirmation flag must drive the gate)",
			dec.Allowed, dec.RequiresConfirmation)
	}
}
