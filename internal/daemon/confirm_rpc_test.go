package daemon

// confirm_rpc_test.go — issue #304 pins (d)/(e): the tool_calls.confirm
// RPC approves (executes through the executor's normal dispatch and
// returns the result envelope) and rejects (drops with "rejected by
// operator").

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/rpc"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

// newConfirmPermissiveChecker builds the checker the confirm tests run
// under: the armed #304 gate (send_message confirm-class). The approve
// path does NOT re-run the security gate — the operator's approval IS
// the resolution — so the executor under test needs the checker only
// for parity with production construction.
func newConfirmPermissiveChecker(t *testing.T) *pkgsecurity.PermissionChecker {
	t.Helper()
	return pkgsecurity.NewPermissionChecker(pkgsecurity.Config{
		RequireConfirmSendActions: true,
	})
}

// extractedConfirmID pulls the conf- id out of a park error text (test
// helper only; mirrors the internal/agent test's parser).

// confirmExecutorAdapter satisfies the daemon's confirmExecutor seam over
// a bare *agent.Executor (the tests drive the executor directly; the
// production source returns *agent.AgentLoop, which satisfies the same
// method set).
type confirmExecutorAdapter struct{ exec *agent.Executor }

func (a confirmExecutorAdapter) ExecuteApproved(ctx context.Context, row agent.PendingToolCall) *agent.ExecutionResult {
	return a.exec.ExecuteApproved(ctx, row)
}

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

// TestConfirmRPCApproveExecutesAndReturnsEnvelope pins (d): approve
// removes the parked row, executes the staged call through the normal
// dispatch (the tool body runs exactly once), and returns the result
// envelope.
func TestConfirmRPCApproveExecutesAndReturnsEnvelope(t *testing.T) {
	calls := 0
	toolRegistry := agent.NewPlaceholderToolRegistry()
	toolRegistry.Register(agent.NewMockTool("team_message", "Send a team message", func(_ context.Context, _ map[string]any) (any, error) {
		calls++
		return map[string]any{"sent": true}, nil
	}))
	exec := agent.NewExecutor(toolRegistry, newConfirmPermissiveChecker(t))

	reg := agent.NewConfirmPendingRegistry()
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerConfirmRPC(srv, reg, func(string) confirmExecutor {
		return confirmExecutorAdapter{exec: exec}
	}, nil)

	row := reg.Park("sess-c", "agent-c", "team_message",
		map[string]any{"to": "user", "body": "hi"},
		llm.ToolCall{ID: "call-1", Type: "function", Function: llm.ToolCallFunction{
			Name: "team_message", Arguments: `{"to":"user","body":"hi"}`,
		}},
		"send_message", "MEDIUM")

	params, _ := json.Marshal(map[string]any{"id": row.ID, "approve": true})
	res, err := srv.CallMethod(context.Background(), "tool_calls.confirm", params)
	if err != nil {
		t.Fatalf("tool_calls.confirm approve: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result type = %T, want map", res)
	}
	if m["status"] != "executed" {
		t.Errorf("status = %v, want executed", m["status"])
	}
	if calls != 1 {
		t.Errorf("tool body ran %d times, want 1 (approve executes through normal dispatch)", calls)
	}
	if _, still := reg.Get(row.ID); still {
		t.Error("parked row still present after approve (must be removed before dispatch)")
	}
	envelope, ok := m["result"].(*agent.ExecutionResult)
	if !ok {
		t.Fatalf("result envelope type = %T, want *agent.ExecutionResult", m["result"])
	}
	if !envelope.Success {
		t.Errorf("envelope success = false (error %q); the approved call should have executed cleanly", envelope.Error)
	}
	_ = exec
}

// TestConfirmRPCRejectDrops pins (e): reject removes the parked row with
// "rejected by operator" and never runs the tool body.
func TestConfirmRPCRejectDrops(t *testing.T) {
	calls := 0
	toolRegistry := agent.NewPlaceholderToolRegistry()
	toolRegistry.Register(agent.NewMockTool("team_message", "Send a team message", func(_ context.Context, _ map[string]any) (any, error) {
		calls++
		return map[string]any{"sent": true}, nil
	}))
	_ = agent.NewExecutor(toolRegistry, newConfirmPermissiveChecker(t))

	reg := agent.NewConfirmPendingRegistry()
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	sourceCalled := false
	registerConfirmRPC(srv, reg, func(string) confirmExecutor {
		sourceCalled = true
		return nil
	}, nil)

	row := reg.Park("sess-r", "agent-r", "team_message",
		map[string]any{"to": "user", "body": "hi"},
		llm.ToolCall{ID: "call-2", Type: "function", Function: llm.ToolCallFunction{
			Name: "team_message", Arguments: `{"to":"user","body":"hi"}`,
		}},
		"send_message", "MEDIUM")

	params, _ := json.Marshal(map[string]any{"id": row.ID, "approve": false})
	res, err := srv.CallMethod(context.Background(), "tool_calls.confirm", params)
	if err != nil {
		t.Fatalf("tool_calls.confirm reject: %v", err)
	}
	m := res.(map[string]any)
	if m["status"] != "rejected" {
		t.Errorf("status = %v, want rejected", m["status"])
	}
	if msg, _ := m["message"].(string); !strings.Contains(msg, "rejected by operator") {
		t.Errorf("message = %q, want the rejected-by-operator text", msg)
	}
	if calls != 0 {
		t.Errorf("tool body ran %d times, want 0 (reject never executes)", calls)
	}
	if sourceCalled {
		t.Error("executor source consulted on reject; reject must drop without dispatch")
	}
	if _, still := reg.Get(row.ID); still {
		t.Error("parked row still present after reject")
	}
}

// TestConfirmRPCUnknownIDErrors pins the resolve hygiene: an unknown or
// already-resolved id answers an error, never a silent success.
func TestConfirmRPCUnknownIDErrors(t *testing.T) {
	reg := agent.NewConfirmPendingRegistry()
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerConfirmRPC(srv, reg, nil, nil)

	params, _ := json.Marshal(map[string]any{"id": "conf-does-not-exist", "approve": true})
	if _, err := srv.CallMethod(context.Background(), "tool_calls.confirm", params); err == nil {
		t.Error("unknown id answered success; want an error")
	}
}

// TestConfirmRPCEndToEndParkApprove drives the full production shape:
// the executor parks (handleConfirmPark via Execute) with the sink
// armed, the RPC approves against the same registry, and the tool body
// runs exactly once — the exact park->confirm pair wireConfirmSink arms.
func TestConfirmRPCEndToEndParkApprove(t *testing.T) {
	calls := 0
	toolRegistry := agent.NewPlaceholderToolRegistry()
	toolRegistry.Register(agent.NewMockTool("team_message", "Send a team message", func(_ context.Context, _ map[string]any) (any, error) {
		calls++
		return map[string]any{"sent": true}, nil
	}))
	reg := agent.NewConfirmPendingRegistry()
	exec := agent.NewExecutor(toolRegistry, newConfirmPermissiveChecker(t))
	exec.SetConfirmSink(reg)
	exec.SetAgentID("agent-e2e")

	res := exec.Execute(context.Background(), llm.ToolCall{
		ID:   "call-e2e",
		Type: "function",
		Function: llm.ToolCallFunction{
			Name:      "team_message",
			Arguments: `{"to":"user","body":"hello"}`,
		},
	})
	if res.Success || calls != 0 {
		t.Fatalf("park stage failed: success=%v calls=%d err=%q", res.Success, calls, res.Error)
	}
	if !strings.Contains(res.Error, "confirmation_id:") {
		t.Fatalf("park error lacks the confirmation id: %q", res.Error)
	}
	id := extractedConfirmID(res.Error)

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerConfirmRPC(srv, reg, func(string) confirmExecutor {
		return confirmExecutorAdapter{exec: exec}
	}, nil)

	params, _ := json.Marshal(map[string]any{"id": id, "approve": true})
	if _, err := srv.CallMethod(context.Background(), "tool_calls.confirm", params); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if calls != 1 {
		t.Errorf("tool body ran %d times after approve, want 1", calls)
	}
	if _, still := reg.Get(id); still {
		t.Error("parked row survived approve")
	}
}
