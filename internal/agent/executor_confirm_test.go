package agent

// executor_confirm_test.go — issue #304 pins: the confirm sink parks
// NeedsConfirm tool calls as operator-confirmable pending calls
// (reply_to_user auto-passes; team_message parks with a confirmation
// id); a sink-less executor keeps the legacy hard-deny.

import (
	"context"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

// newConfirmTestExecutor builds an executor with the armed #304 checker
// and (optionally) the confirm sink, over a registry with one mock tool.
func newConfirmTestExecutor(t *testing.T, withSink bool) (*Executor, *ConfirmPendingRegistry, *int) {
	t.Helper()
	calls := 0
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("team_message", "Send a team message", func(_ context.Context, _ map[string]any) (any, error) {
		calls++
		return map[string]any{"sent": true}, nil
	}))
	registry.Register(NewMockTool("reply_to_user", "Reply to the user", func(_ context.Context, _ map[string]any) (any, error) {
		calls++
		return map[string]any{"replied": true}, nil
	}))
	checker := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{
		RequireConfirmSendActions: true,
	})
	e := NewExecutor(registry, checker)
	var reg *ConfirmPendingRegistry
	if withSink {
		reg = NewConfirmPendingRegistry()
		e.SetConfirmSink(reg)
	}
	return e, reg, &calls
}

func confirmToolCall(name string) llm.ToolCall {
	args := `{"to":"user","body":"hello"}`
	return llm.ToolCall{
		ID:   "call_304",
		Type: "function",
		Function: llm.ToolCallFunction{
			Name:      name,
			Arguments: args,
		},
	}
}

// TestExecutorReplyToUserAutoPassesConfirmGate pins (b): with the sink
// wired and the gate armed, reply_to_user (on the autoPassTools set)
// EXECUTES — the mock tool body runs — and nothing parks.
func TestExecutorReplyToUserAutoPassesConfirmGate(t *testing.T) {
	e, reg, calls := newConfirmTestExecutor(t, true)

	res := e.Execute(context.Background(), confirmToolCall("reply_to_user"))
	if !res.Success {
		t.Fatalf("reply_to_user did not execute (auto-pass failed): %s", res.Error)
	}
	if *calls != 1 {
		t.Errorf("tool body ran %d times, want 1", *calls)
	}
	if parked := reg.GetBySessions(nil); len(parked) != 0 {
		t.Errorf("registry parked %d rows, want 0 (auto-pass never parks)", len(parked))
	}
}

// TestExecutorTeamMessageParksWithConfirmationID pins (c): with the sink
// wired, team_message (send_message, RequiresConfirmation=true, not on
// the auto-pass set) parks with a conf- id, returns the actionable
// awaiting-confirmation error naming the id, and the tool body never
// runs.
func TestExecutorTeamMessageParksWithConfirmationID(t *testing.T) {
	e, reg, calls := newConfirmTestExecutor(t, true)
	ctx := tools.ContextWithSessionID(context.Background(), "sess-304")

	res := e.Execute(ctx, confirmToolCall("team_message"))
	if res.Success {
		t.Fatal("team_message executed; want a park (NeedsConfirm must not run the tool)")
	}
	if *calls != 0 {
		t.Errorf("tool body ran %d times, want 0 (parked calls never pre-execute)", *calls)
	}
	if !strings.Contains(res.Error, "awaiting operator confirmation") && !strings.Contains(res.Error, "requires operator confirmation") {
		t.Errorf("park result text lacks the awaiting-confirmation wording: %q", res.Error)
	}
	if !strings.Contains(res.Error, "confirmation_id:") {
		t.Errorf("park result text lacks the confirmation id: %q", res.Error)
	}
	if !strings.Contains(res.Error, "Do not retry this call") {
		t.Errorf("park result text lacks the do-not-retry directive: %q", res.Error)
	}
	parked := reg.GetBySessions([]string{"sess-304"})
	if len(parked) != 1 {
		t.Fatalf("registry parked %d rows for sess-304, want 1", len(parked))
	}
	row := parked[0]
	if row.ToolName != "team_message" {
		t.Errorf("parked row tool = %q, want team_message", row.ToolName)
	}
	if row.Action != "send_message" {
		t.Errorf("parked row action = %q, want send_message", row.Action)
	}
	if !strings.Contains(res.Error, row.ID) {
		t.Errorf("park result names id %q but the row is %q", extractedConfirmID(res.Error), row.ID)
	}
}

// TestExecutorNeedsConfirmHardDenyWithoutSink pins the fail-closed leg:
// a sink-less (standalone) executor keeps the legacy hard-deny text —
// never a silent allow, never a park into a nil registry.
func TestExecutorNeedsConfirmHardDenyWithoutSink(t *testing.T) {
	e, _, calls := newConfirmTestExecutor(t, false)

	res := e.Execute(context.Background(), confirmToolCall("team_message"))
	if res.Success {
		t.Fatal("sink-less executor allowed a NeedsConfirm call; want the legacy hard-deny")
	}
	if res.Error != "action requires user confirmation" {
		t.Errorf("hard-deny text changed: %q (must stay byte-identical)", res.Error)
	}
	if *calls != 0 {
		t.Errorf("tool body ran %d times, want 0", *calls)
	}
}

// extractedConfirmID pulls the conf- id out of a park error text (test
// helper only).
func extractedConfirmID(errText string) string {
	marker := "confirmation_id: "
	idx := strings.Index(errText, marker)
	if idx < 0 {
		return ""
	}
	rest := errText[idx+len(marker):]
	if end := strings.IndexAny(rest, "). "); end >= 0 {
		return rest[:end]
	}
	return rest
}

// TestConfirmRegistryParkGetRemove exercises the registry surface the
// RPC/feed consume (park -> get -> aggregate read -> remove).
func TestConfirmRegistryParkGetRemove(t *testing.T) {
	reg := NewConfirmPendingRegistry()
	row := reg.Park("sess-a", "agent-1", "team_message", map[string]any{"body": "hi"}, llm.ToolCall{}, "send_message", "MEDIUM")
	if row.ID == "" || !strings.HasPrefix(row.ID, "conf-") {
		t.Fatalf("parked row id = %q, want a conf- prefixed id", row.ID)
	}
	if got, ok := reg.Get(row.ID); !ok || got.ToolName != "team_message" {
		t.Fatalf("Get(%q) = %v,%v", row.ID, got, ok)
	}
	if rows := reg.GetBySessions([]string{"sess-a"}); len(rows) != 1 {
		t.Errorf("GetBySessions = %d rows, want 1", len(rows))
	}
	if rows := reg.GetBySessions([]string{"sess-other"}); len(rows) != 0 {
		t.Errorf("GetBySessions(other) = %d rows, want 0 (session scoping)", len(rows))
	}
	reg.Remove(row.ID)
	if _, ok := reg.Get(row.ID); ok {
		t.Error("row still present after Remove")
	}
}
