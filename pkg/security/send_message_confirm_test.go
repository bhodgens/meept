package security

// #256 / #260: pkg/security and internal/security both seed tool risk rules
// independently, and internal/agent/executor.go gates the live agent loop
// through THIS package. The send_message row drifted: the DB engine bumped it
// to Medium + requires_confirmation (internal/security/seed_rules.go, fcc9a2ef4)
// while this table kept confirm=false, so nothing on the loop's tell-the-user
// surface (reply_to_user, ask, request_handoff, send_agent_message,
// team_message, exit_plan_mode) resolved to a confirm-class action.
//
// internal/security/parity_seed_test.go pins the two seeds against each other.
// These tests pin the local row so a regression fails here first.

import "testing"

// TestSendMessageSeedIsConfirmClass pins the seed to the values the internal
// engine uses. Copy them from internal/security/seed_rules.go; never invent a
// third value.
func TestSendMessageSeedIsConfirmClass(t *testing.T) {
	rule, ok := BuiltinRules["send_message"]
	if !ok {
		t.Fatal("BuiltinRules has no send_message row: the action denies every call by default")
	}
	if rule.Action != "send_message" {
		t.Errorf("rule.Action = %q, want send_message", rule.Action)
	}
	if rule.RiskLevel != RiskMedium {
		t.Errorf("send_message risk = %v, want %v (parity with internal/security seed)", rule.RiskLevel, RiskMedium)
	}
	if !rule.RequiresConfirmation {
		t.Error("send_message RequiresConfirmation = false, want true (parity with internal/security seed)")
	}
}

// TestSendMessageCheckPermissionResolvesClass proves the row is reachable on
// the path the executor uses: a checker built from the default config must
// resolve send_message to the Medium class instead of denying it as an
// unknown action (an unmapped action would kill every ask/reply tool call).
func TestSendMessageCheckPermissionResolvesClass(t *testing.T) {
	pc := NewPermissionChecker(Config{RequireConfirmationHigh: true})
	res := pc.CheckPermission("send_message", map[string]string{"to": "user", "body": "hello"})
	if res.RuleSource == "unknown_action" {
		t.Fatalf("CheckPermission(send_message) fell through to unknown_action: %s", res.Reason)
	}
	if res.EffectiveRisk != RiskMedium {
		t.Errorf("CheckPermission(send_message).EffectiveRisk = %v, want %v", res.EffectiveRisk, RiskMedium)
	}
}
