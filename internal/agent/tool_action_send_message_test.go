// Tool-name -> action coverage for the send_message rule class (#256).
//
// internal/agent/executor.go gates the live loop through pkg/security, not the
// DB engine. The tools below all resolve to the send_message action, so the
// risk level and confirmation flag on that ONE BuiltinRules row decide how the
// loop treats every tell-the-user / tell-a-teammate call. When the row said
// confirm=false, none of them carried a confirm class; the DB engine said
// Medium+confirm the whole time.
//
// Package agent_test (not agent) for the same reason as
// tool_action_completeness_test.go: it needs internal/agent AND pkg/security.
package agent_test

import (
	"slices"
	"sort"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/pkg/security"
)

// sendMessageTools is the pinned set of tool names mapped to the send_message
// action. A new mapping must be added here deliberately: it inherits this row's
// gate class.
var sendMessageTools = []string{
	"ask",
	"exit_plan_mode",
	"reply_to_user",
	"request_handoff",
	"send_agent_message",
	"team_message",
}

// TestToolActionMapSendMessageToolsCarryConfirmSeed asserts every tool mapped
// to send_message resolves to a Medium + requires_confirmation rule on the
// pkg/security table the executor consults.
func TestToolActionMapSendMessageToolsCarryConfirmSeed(t *testing.T) {
	var mapped []string
	for tool, action := range agent.ToolActionMap {
		if action == "send_message" {
			mapped = append(mapped, tool)
		}
	}
	sort.Strings(mapped)
	if !slices.Equal(mapped, sendMessageTools) {
		t.Fatalf("tools mapped to send_message = %v, pinned %v (add the tool to sendMessageTools after checking its class)", mapped, sendMessageTools)
	}

	pc := security.NewPermissionChecker(security.Config{RequireConfirmationHigh: true})
	for _, tool := range sendMessageTools {
		action := agent.ToolActionMap[tool]
		rule, ok := security.BuiltinRules[action]
		if !ok {
			t.Errorf("tool %q -> action %q has no BuiltinRules row (unknown actions deny every call)", tool, action)
			continue
		}
		if rule.RiskLevel != security.RiskMedium {
			t.Errorf("tool %q (action %q) risk = %s, want MEDIUM (parity with internal/security seed)", tool, action, rule.RiskLevel)
		}
		if !rule.RequiresConfirmation {
			t.Errorf("tool %q (action %q) RequiresConfirmation = false, want true (parity with internal/security seed)", tool, action)
		}

		res := pc.CheckPermission(action, map[string]string{"tool_name": tool, "to": "user", "body": "hello"})
		if res.RuleSource == "unknown_action" {
			t.Errorf("tool %q (action %q) resolves to unknown_action at check time: %s", tool, action, res.Reason)
		}
		if res.EffectiveRisk != security.RiskMedium {
			t.Errorf("tool %q (action %q) EffectiveRisk = %s, want MEDIUM", tool, action, res.EffectiveRisk)
		}
	}
}
