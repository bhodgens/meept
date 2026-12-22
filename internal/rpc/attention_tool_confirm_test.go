package rpc

// attention_tool_confirm_test.go — issue #304: the tool_confirm kind
// renders parked NeedsConfirm tool calls as feed items resolved through
// tool_calls.confirm (item-level approve, option-level reject).

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestToolConfirmAttentionItems pins the feed synthesis: a parked row in
// a scoped session becomes a tool_confirm item whose item-level resolve
// approves and whose option B rejects — both through tool_calls.confirm
// with the confirmation id.
func TestToolConfirmAttentionItems(t *testing.T) {
	scopes := []AttentionSessionScope{{SessionID: "s1", ProjectID: "p1", GoalID: "g1"}}
	parked := []AttentionPendingToolCall{{
		ID:        "conf-abc",
		SessionID: "s1",
		AgentID:   "agent-x",
		ToolName:  "team_message",
		Action:    "send_message",
		Risk:      "MEDIUM",
		ArgsJSON:  `{"body":"hi"}`,
		CreatedAt: time.Now().UTC().Add(-time.Minute),
	}}
	h := NewAttentionHandler(AttentionDeps{
		ListSessionScopes:    func(context.Context, string) ([]AttentionSessionScope, error) { return scopes, nil },
		ListPendingToolCalls: func(context.Context, []string) ([]AttentionPendingToolCall, error) { return parked, nil },
	})

	items, err := h.toolConfirmAttentionItems(context.Background(), "", map[string]string{"g1": "pl1"})
	if err != nil {
		t.Fatalf("toolConfirmAttentionItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	item := items[0]
	if item.Kind != AttentionKindToolConfirm {
		t.Errorf("kind = %q, want %q", item.Kind, AttentionKindToolConfirm)
	}
	if item.PlanID != "pl1" {
		t.Errorf("plan_id = %q, want pl1 (the first-plan-per-goal map)", item.PlanID)
	}
	if item.Resolve == nil || item.Resolve.RPC != "tool_calls.confirm" {
		t.Fatalf("item resolve = %+v, want tool_calls.confirm", item.Resolve)
	}
	if item.Resolve.Params["id"] != "conf-abc" || item.Resolve.Params["approve"] != true {
		t.Errorf("item resolve params = %+v, want {id: conf-abc, approve: true}", item.Resolve.Params)
	}
	if len(item.Options) != 2 || item.Options[1].Resolve == nil || item.Options[1].Resolve.Params["approve"] != false {
		t.Errorf("option B = %+v, want tool_calls.confirm reject (approve=false)", item.Options)
	}
	if !strings.Contains(item.Question, "team_message") {
		t.Errorf("question = %q, want the tool named", item.Question)
	}
	if !strings.Contains(item.Why, "conf-abc") {
		t.Errorf("why = %q, want the confirmation id named", item.Why)
	}
}

// TestToolConfirmKindAbsentWithoutDeps pins the nil-safe degradation:
// no ListPendingToolCalls closure => no tool_confirm items, no error
// (the same posture as every other live kind).
func TestToolConfirmKindAbsentWithoutDeps(t *testing.T) {
	h := NewAttentionHandler(AttentionDeps{})
	items, err := h.toolConfirmAttentionItems(context.Background(), "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if items != nil {
		t.Errorf("items = %+v, want nil (kind absent)", items)
	}
}
