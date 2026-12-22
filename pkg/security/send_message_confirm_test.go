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

// TestSendMessageBasePathDemandsConfirmationWhenArmed is the #304 runtime
// pin: the base gate must honor rule.RequiresConfirmation once the gate is
// armed (RequireConfirmSendActions). The call shape mirrors the executor's
// (action "send_message" + details["tool_name"], executor.go
// checkPermission): send_agent_message / team_message / request_handoff
// are outbound messaging with no auto-pass, so they come back NeedsConfirm
// on the send_message action itself.
//
// RED proof: without the gate in CheckPermissionForAgent, all three return
// Allowed=true / NeedsConfirm=false and the first assertion fails.
func TestSendMessageBasePathDemandsConfirmationWhenArmed(t *testing.T) {
	pc := NewPermissionChecker(Config{RequireConfirmationHigh: true, RequireConfirmSendActions: true})
	for _, tool := range []string{"send_agent_message", "team_message", "request_handoff"} {
		res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": tool, "to": "user", "body": "hello"}, "")
		if !res.NeedsConfirm {
			t.Errorf("tool %s: NeedsConfirm = false, want true (rule.RequiresConfirmation must gate the base path once armed; RuleSource=%s Allowed=%v)", tool, res.RuleSource, res.Allowed)
		}
		if res.RuleSource != "confirmation_gate" {
			t.Errorf("tool %s: RuleSource = %q, want confirmation_gate", tool, res.RuleSource)
		}
	}
}

// TestSendMessageTellTheUserAutoPassWhenArmed pins the other half of the
// #304 policy ruling: with the gate armed, the tell-the-user surface still
// completes (defaultSendConfirmAutoPass), so arming the gate can never
// turn reply_to_user/ask/exit_plan_mode into hard denies — the executor's
// NeedsConfirm branch is an error return, and e2e/suites/goals-plans pins
// exit_plan_mode completing.
func TestSendMessageTellTheUserAutoPassWhenArmed(t *testing.T) {
	pc := NewPermissionChecker(Config{RequireConfirmationHigh: true, RequireConfirmSendActions: true})
	for _, tool := range []string{"reply_to_user", "ask", "exit_plan_mode"} {
		res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": tool, "to": "user", "body": "hello"}, "")
		if res.NeedsConfirm {
			t.Errorf("tool %s: NeedsConfirm = true, want false (tell-the-user defaults auto-pass)", tool)
		}
		if !res.Allowed {
			t.Errorf("tool %s: Allowed = false (reason %q) — arming the gate must not hard-deny replies", tool, res.Reason)
		}
	}
}

// TestSendMessageGateInertByDefault pins the rollout safety property: a
// checker built WITHOUT RequireConfirmSendActions (every current
// production constructor site) behaves exactly as before — send_message
// is allowed on the base path even though its rule carries
// RequiresConfirmation=true. The executor has no confirm sink; a default
// flip would hard-deny every tell-the-user call.
func TestSendMessageGateInertByDefault(t *testing.T) {
	pc := NewPermissionChecker(Config{RequireConfirmationHigh: true})
	res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": "reply_to_user", "to": "user", "body": "hello"}, "")
	if !res.Allowed || res.NeedsConfirm {
		t.Errorf("send_message with the gate unarmed: Allowed=%v NeedsConfirm=%v, want allowed with no confirm (gate must be opt-in)", res.Allowed, res.NeedsConfirm)
	}
}

// TestSendMessageOperatorAutoPassOverridesDefaults pins the Config
// contract: a non-empty SendConfirmAutoPass IS the policy — it replaces
// the defaults wholesale rather than merging with them.
func TestSendMessageOperatorAutoPassOverridesDefaults(t *testing.T) {
	pc := NewPermissionChecker(Config{
		RequireConfirmationHigh:   true,
		RequireConfirmSendActions: true,
		SendConfirmAutoPass:       []string{"send_agent_message"},
	})
	if res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": "team_message", "to": "user", "body": "hello"}, ""); !res.NeedsConfirm {
		t.Error("team_message: NeedsConfirm = false, want true (operator list replaces the defaults; team_message is not on it)")
	}
	if res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": "send_agent_message", "to": "user", "body": "hello"}, ""); res.NeedsConfirm {
		t.Error("send_agent_message: NeedsConfirm = true, want false (explicitly on the operator list)")
	}
	if res := pc.CheckPermissionForAgent("send_message", map[string]string{"tool_name": "reply_to_user", "to": "user", "body": "hello"}, ""); !res.NeedsConfirm {
		t.Error("reply_to_user: NeedsConfirm = false, want true (default auto-pass no longer applies once an operator list is set)")
	}
}
