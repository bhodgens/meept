package security

// issue_304_rule_confirm_test.go — #304: the base gate must honor
// ActionRule.RequiresConfirmation (the engine-level rule is honored
// rather than advisory). These pins extend the send_message_confirm_test
// pins to the rule-flag semantics landed in 93820d639: with the gate
// armed, the RULE's confirm flag fires NeedsConfirm on its own — a
// Medium action needs neither RequireConfirmationHigh nor a critical
// risk — while an unarmed checker stays byte-identical.

import "testing"

// TestRuleRequiresConfirmationFiresNeedsConfirmOnMediumAction pins (a):
// rule.RequiresConfirmation=true produces NeedsConfirm=true for a Medium
// action when the gate is armed, with RequireConfirmationHigh explicitly
// FALSE — the rule flag must not depend on the risk gate.
func TestRuleRequiresConfirmationFiresNeedsConfirmOnMediumAction(t *testing.T) {
	pc := NewPermissionChecker(Config{
		RequireConfirmationHigh:   false,
		RequireConfirmSendActions: true,
	})
	res := pc.CheckPermissionForAgent("send_message", map[string]string{
		"tool_name": "team_message",
		"to":        "user",
		"body":      "hello",
	}, "")
	if !res.NeedsConfirm {
		t.Fatalf("NeedsConfirm = false, want true (rule.RequiresConfirmation must fire on its own for a Medium action; Allowed=%v RuleSource=%s)", res.Allowed, res.RuleSource)
	}
	if res.RuleSource != "confirmation_gate" {
		t.Errorf("RuleSource = %q, want confirmation_gate", res.RuleSource)
	}
	if res.EffectiveRisk != RiskMedium {
		t.Errorf("EffectiveRisk = %v, want %v (the action is Medium; the confirm is rule-driven, not risk-driven)", res.EffectiveRisk, RiskMedium)
	}
}

// TestRuleRequiresConfirmationInertWithoutArm pins the rollout posture:
// without RequireConfirmSendActions the Medium confirm-class rule stays
// advisory (Allowed=true, NeedsConfirm=false) — the standalone executor
// has no sink, so an unconditional gate would hard-deny tell-the-user
// tools (pre-#304 behavior byte-identical).
func TestRuleRequiresConfirmationInertWithoutArm(t *testing.T) {
	pc := NewPermissionChecker(Config{RequireConfirmationHigh: false})
	res := pc.CheckPermissionForAgent("send_message", map[string]string{
		"tool_name": "team_message",
		"to":        "user",
		"body":      "hello",
	}, "")
	if !res.Allowed || res.NeedsConfirm {
		t.Errorf("Allowed=%v NeedsConfirm=%v, want allowed/no-confirm (gate unarmed = advisory rule)", res.Allowed, res.NeedsConfirm)
	}
}

// TestOutOfAllowlistRulesUnaffected pins the boundary: the arming change
// touches ONLY the base-rule path. OutOfAllowlistRules carried its
// unconditional RequiresConfirmation semantics before #304 and must keep
// them regardless of the arm flag (checked structurally: the #304 gate
// reads BuiltinRules, never the out-of-allowlist table).
func TestOutOfAllowlistRulesUnaffected(t *testing.T) {
	for action, rule := range OutOfAllowlistRules {
		if !rule.RequiresConfirmation {
			continue
		}
		// The unarmed checker (no RequireConfirmSendActions) must still
		// demand confirmation for an out-of-allowlist action: the
		// recipient-allowlist hazard is exact and never depended on
		// arming.
		pc := NewPermissionChecker(Config{})
		res := pc.CheckPermissionForAgent(action, map[string]string{
			"tool_name": action,
			"recipient": "someone@example.com",
		}, "")
		if !res.NeedsConfirm {
			t.Errorf("out-of-allowlist action %s: NeedsConfirm = false with the gate UNARMED — the pre-#304 unconditional rule regressed", action)
		}
	}
	if len(OutOfAllowlistRules) == 0 {
		t.Skip("no out-of-allowlist rules seeded; structural pin vacuous")
	}
}
