package security

// Two rule engines seed the same tool actions: internal/security (SQLite-backed,
// used by the control plane) and pkg/security (in-memory BuiltinRules, used by
// internal/agent/executor.go for the live agent loop). Storage and DB wiring
// legitimately differ; a shared action's SEED (risk level + confirm flag) must
// not. #256 was exactly that drift: the DB engine bumped send_message to
// Medium+confirm while pkg/security kept confirm=false.
//
// The DB engine keys rules per (tool_name, action) and may refine one action
// per tool (network_request: LOW for web fetches, MEDIUM for media generation).
// The in-memory table is flat per action, so the pin is a floor: the flat class
// must be present for every shared action, and no internal row may rate the
// action lower or drop its confirmation flag.

import (
	"sort"
	"testing"

	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

// sharedSeedActions is the pinned intersection of pkg/security.BuiltinRules
// keys and internal seed ToolRules actions. Pin it: an action silently
// dropping out of the intersection would shrink this test's coverage without
// failing it.
var sharedSeedActions = []string{
	"file_delete",
	"file_read",
	"file_write",
	"install_package",
	"network_request",
	"send_message",
	"shell_execute",
	"system_modify",
}

// internalSeedsByAction groups the seed tool rules by action (alias tool names
// and per-tool refinements share an action).
func internalSeedsByAction() map[string][]SeedToolRule {
	byAction := make(map[string][]SeedToolRule)
	for _, rule := range SeedRules().ToolRules {
		byAction[rule.Action] = append(byAction[rule.Action], rule)
	}
	return byAction
}

// TestSeedRuleParityWithPkgSecurity asserts the two engines agree on every
// shared action: the flat pkg class must appear in the internal seed, and no
// internal row may be more permissive than it.
func TestSeedRuleParityWithPkgSecurity(t *testing.T) {
	internal := internalSeedsByAction()

	var shared []string
	for action := range pkgsecurity.BuiltinRules {
		if len(internal[action]) > 0 {
			shared = append(shared, action)
		}
	}
	sort.Strings(shared)

	if len(shared) != len(sharedSeedActions) {
		t.Fatalf("shared action set changed: got %v, pinned %v (update the pin only with a deliberate seed review)", shared, sharedSeedActions)
	}
	for i, action := range sharedSeedActions {
		if shared[i] != action {
			t.Fatalf("shared action set changed: got %v, pinned %v", shared, sharedSeedActions)
		}
	}

	for _, action := range shared {
		pkgRule := pkgsecurity.BuiltinRules[action]
		exactClassSeen := false
		for _, seed := range internal[action] {
			if seed.RequiresConfirmation != pkgRule.RequiresConfirmation {
				t.Errorf("action %q requires_confirmation differs: pkg/security=%v internal/security tool %q=%v",
					action, pkgRule.RequiresConfirmation, seed.ToolName, seed.RequiresConfirmation)
			}
			// RiskLevel is an independent iota enum in each package with the
			// same SAFE..CRITICAL order, so compare the ordinals.
			switch {
			case int(seed.RiskLevel) < int(pkgRule.RiskLevel):
				t.Errorf("action %q is rated lower in internal/security (permissive drift): pkg/security=%s internal/security tool %q=%s",
					action, pkgRule.RiskLevel, seed.ToolName, seed.RiskLevel)
			case int(seed.RiskLevel) == int(pkgRule.RiskLevel):
				exactClassSeen = true
			}
		}
		if !exactClassSeen {
			t.Errorf("action %q: no internal/security seed row carries the pkg/security class %s",
				action, pkgRule.RiskLevel)
		}
	}
}

// TestSeedRuleParitySendMessage is the #256 regression: both engines must seed
// send_message as Medium + requires_confirmation, with no per-tool refinement.
// The DB engine's seed is the reference; the in-memory row is the one the agent
// loop's checker reads.
func TestSeedRuleParitySendMessage(t *testing.T) {
	pkgRule, ok := pkgsecurity.BuiltinRules["send_message"]
	if !ok {
		t.Fatal("pkg/security has no send_message row")
	}
	seeds := internalSeedsByAction()["send_message"]
	if len(seeds) == 0 {
		t.Fatal("internal/security seed has no send_message action")
	}
	for _, seed := range seeds {
		if seed.RiskLevel != RiskMedium {
			t.Errorf("internal/security send_message (tool %q) risk = %s, want MEDIUM", seed.ToolName, seed.RiskLevel)
		}
		if !seed.RequiresConfirmation {
			t.Errorf("internal/security send_message (tool %q) RequiresConfirmation = false, want true", seed.ToolName)
		}
	}
	if pkgRule.RiskLevel != pkgsecurity.RiskMedium {
		t.Errorf("pkg/security send_message risk = %s, want MEDIUM", pkgRule.RiskLevel)
	}
	if !pkgRule.RequiresConfirmation {
		t.Error("pkg/security send_message RequiresConfirmation = false, want true")
	}
}
