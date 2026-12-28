package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// executorLedgerProbe is a minimal offline tool for the completion-event
// contract pin: returns a known string so result_size is deterministic.
type executorLedgerProbe struct{}

func (executorLedgerProbe) Name() string                          { return "platform_status" }
func (executorLedgerProbe) Description() string                   { return "offline ledger probe" }
func (executorLedgerProbe) IsReadOnly(map[string]any) bool        { return true }
func (executorLedgerProbe) IsConcurrencySafe(map[string]any) bool { return true }
func (executorLedgerProbe) TimeoutMs() time.Duration              { return 0 }
func (executorLedgerProbe) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (executorLedgerProbe) Execute(context.Context, map[string]any) (any, error) {
	return "probe-complete", nil
}

// T4 capture: tool.execution.complete carries the additive IC1 ledger fields
// (args_summary, result_size, error, duration_ms, timestamp) beside the
// existing keys (tool_call_id, tool_name, agent_id, success, ...).
func TestExecutor_ToolCompleteEventCarriesLedgerFields(t *testing.T) {
	registry := NewPlaceholderToolRegistry()
	registry.Register(executorLedgerProbe{})
	b := bus.New(nil, nil)
	sub := b.Subscribe("ledger-fields-test", "tool.execution.complete")
	defer b.Unsubscribe(sub)

	executor := NewExecutor(registry, nil, WithExecutorBus(b), WithExecutorAgentID("researcher"))
	executor.SetConversationID("conv-ledger-1")

	result := executor.Execute(context.Background(), llm.ToolCall{
		ID:   "call-ledger-1",
		Type: "function",
		Function: llm.ToolCallFunction{
			Name:      "platform_status",
			Arguments: `{"path":"/tmp/ledger.txt"}`,
		},
	})
	if !result.Success {
		t.Fatalf("tool execution failed: %s", result.Error)
	}

	select {
	case msg := <-sub.Channel:
		var payload map[string]any
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal completion payload: %v", err)
		}
		// Existing keys unchanged.
		for _, key := range []string{"tool_call_id", "tool_name", "agent_id", "success", "terminate", "cached", "conversation_id"} {
			if _, ok := payload[key]; !ok {
				t.Errorf("payload missing existing key %q: %v", key, payload)
			}
		}
		// Additive IC1 fields.
		if got := payload["args_summary"]; got != `{"path":"/tmp/ledger.txt"}` {
			t.Errorf("args_summary = %v", got)
		}
		if got, ok := payload["result_size"].(float64); !ok || int(got) != len("probe-complete") {
			t.Errorf("result_size = %v, want %d", payload["result_size"], len("probe-complete"))
		}
		if _, ok := payload["error"]; !ok {
			t.Errorf("payload missing error key: %v", payload)
		}
		dur, ok := payload["duration_ms"].(float64)
		if !ok || dur < 0 {
			t.Errorf("duration_ms = %v, want non-negative number", payload["duration_ms"])
		}
		ts, ok := payload["timestamp"].(string)
		if !ok {
			t.Fatalf("timestamp missing or not a string: %v", payload["timestamp"])
		}
		if _, err := time.Parse(time.RFC3339, ts); err != nil {
			t.Errorf("timestamp %q is not RFC3339: %v", ts, err)
		}
		if got := payload["conversation_id"]; got != "conv-ledger-1" {
			t.Errorf("conversation_id = %v, want conv-ledger-1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for tool.execution.complete")
	}
}

// DM-2: denied and tool-error exit paths publish one tool.execution.complete
// with error text (they previously returned without publishing, so failures
// never reached the IC1 ledger).
func TestExecutor_FailedAndDeniedCallsEmitToolComplete(t *testing.T) {
	waitComplete := func(t *testing.T, ch <-chan *models.BusMessage, label string) map[string]any {
		t.Helper()
		select {
		case msg := <-ch:
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				t.Fatalf("%s: unmarshal completion payload: %v", label, err)
			}
			return payload
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: timeout waiting for tool.execution.complete", label)
			return nil
		}
	}
	assertNoExtra := func(t *testing.T, ch <-chan *models.BusMessage, label string) {
		t.Helper()
		select {
		case extra := <-ch:
			t.Errorf("%s: unexpected extra tool.execution.complete: %s", label, extra.Payload)
		case <-time.After(100 * time.Millisecond):
		}
	}

	t.Run("denied call publishes one completion with error", func(t *testing.T) {
		registry := NewPlaceholderToolRegistry()
		registry.Register(NewMockTool("file_read", "read", func(context.Context, map[string]any) (any, error) {
			return "ok", nil
		}))
		cap := &capturePreExec{allowed: false, reason: "denied_by_test"}
		pc := security.NewPermissionChecker(security.Config{})
		pc.SetPreExecChecker("researcher", cap)
		b := bus.New(nil, nil)
		sub := b.Subscribe("dm2-deny-test", "tool.execution.complete")
		defer b.Unsubscribe(sub)

		executor := NewExecutor(registry, pc, WithExecutorBus(b), WithExecutorAgentID("researcher"))
		executor.SetConversationID("step-dm2-deny")

		res := executor.Execute(context.Background(), makeToolCall("call-dm2-deny", "file_read", `{"path":"/tmp/denied.txt"}`))
		if res.Success {
			t.Fatalf("denied call reported success: %+v", res)
		}
		if !strings.Contains(res.Error, "permission denied") {
			t.Fatalf("Error = %q, want permission denied", res.Error)
		}

		payload := waitComplete(t, sub.Channel, "denied")
		if got, _ := payload["success"].(bool); got {
			t.Errorf("payload success = %v, want false", payload["success"])
		}
		if got, _ := payload["tool_name"].(string); got != "file_read" {
			t.Errorf("payload tool_name = %v, want file_read", payload["tool_name"])
		}
		if got, _ := payload["error"].(string); got != res.Error {
			t.Errorf("payload error = %q, want %q", got, res.Error)
		}
		if got, _ := payload["args_summary"].(string); !strings.Contains(got, "/tmp/denied.txt") {
			t.Errorf("payload args_summary = %q, want path", got)
		}
		if got, ok := payload["duration_ms"].(float64); !ok || got != 0 {
			t.Errorf("payload duration_ms = %v, want 0 for never-executed deny", payload["duration_ms"])
		}
		if ts, _ := payload["timestamp"].(string); ts == "" {
			t.Errorf("payload timestamp missing: %v", payload)
		}
		assertNoExtra(t, sub.Channel, "denied")
	})

	t.Run("tool error publishes one completion with error and duration", func(t *testing.T) {
		registry := NewPlaceholderToolRegistry()
		registry.Register(NewMockTool("file_read", "read", func(context.Context, map[string]any) (any, error) {
			return nil, errors.New("boom")
		}))
		b := bus.New(nil, nil)
		sub := b.Subscribe("dm2-toolerr-test", "tool.execution.complete")
		defer b.Unsubscribe(sub)

		executor := NewExecutor(registry, security.NewPermissionChecker(security.Config{}),
			WithExecutorBus(b), WithExecutorAgentID("coder"))
		executor.SetConversationID("step-dm2-toolerr")

		res := executor.Execute(context.Background(), makeToolCall("call-dm2-toolerr", "file_read", `{"path":"/tmp/boom.txt"}`))
		if res.Success {
			t.Fatalf("tool error reported success: %+v", res)
		}
		if !strings.Contains(res.Error, "boom") {
			t.Fatalf("Error = %q, want boom", res.Error)
		}

		payload := waitComplete(t, sub.Channel, "tool-error")
		if got, _ := payload["success"].(bool); got {
			t.Errorf("payload success = %v, want false", payload["success"])
		}
		if got, _ := payload["error"].(string); got != res.Error {
			t.Errorf("payload error = %q, want %q", got, res.Error)
		}
		if got, ok := payload["duration_ms"].(float64); !ok || got < 0 {
			t.Errorf("payload duration_ms = %v, want non-negative number", payload["duration_ms"])
		}
		if got, _ := payload["args_summary"].(string); !strings.Contains(got, "boom.txt") {
			t.Errorf("payload args_summary = %q, want path", got)
		}
		if ts, _ := payload["timestamp"].(string); ts == "" {
			t.Errorf("payload timestamp missing: %v", payload)
		}
		assertNoExtra(t, sub.Channel, "tool-error")
	})
}

// TestResultPayloadSize pins the result_size helper on the common result
// shapes.
func TestResultPayloadSize(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want int
	}{
		{"nil", nil, 0},
		{"string", "hello", 5},
		{"bytes", []byte("abc"), 3},
		{"object", map[string]any{"a": 1}, len(`{"a":1}`)},
	}
	for _, tc := range cases {
		if got := resultPayloadSize(tc.in); got != tc.want {
			t.Errorf("%s: resultPayloadSize = %d, want %d", tc.name, got, tc.want)
		}
	}
}
