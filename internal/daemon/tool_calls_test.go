package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/queue"
)

// T4 collector: the ordered per-conversation tool-call ledger is fed from the
// same tool.execution.complete payloads as evidence/invocations, preserves
// order, bounds args + length, drops malformed payloads, and drains once.
func TestToolEvidenceCollector_ToolCallLedger(t *testing.T) {
	c := newToolEvidenceCollector()

	payloads := []string{
		`{"conversation_id":"conv-a","agent_id":"coder","tool_call_id":"call-1","tool_name":"file_read","success":true,"args_summary":"{\"path\":\"/a\"}","result_size":11,"duration_ms":4,"error":"","timestamp":"2026-12-27T00:00:00Z"}`,
		`{"conversation_id":"conv-a","agent_id":"coder","tool_call_id":"call-2","tool_name":"shell_exec","success":false,"args_summary":"{\"cmd\":\"false\"}","result_size":0,"duration_ms":9,"error":"exit 1","timestamp":"2026-12-27T00:00:01Z"}`,
	}
	for _, p := range payloads {
		c.absorb(json.RawMessage(p))
	}
	// Malformed / incomplete payloads never enter the ledger.
	c.absorb(json.RawMessage(`{not json`))
	c.absorb(json.RawMessage(`{"conversation_id":"conv-a"}`))
	c.absorb(json.RawMessage(`{"tool_name":"file_read","success":true}`))

	calls := c.drainToolCalls("conv-a")
	if len(calls) != 2 {
		t.Fatalf("drained %d calls, want 2: %+v", len(calls), calls)
	}
	if calls[0].Tool != "file_read" || calls[0].ArgsSummary != `{"path":"/a"}` || calls[0].ResultSize != 11 || calls[0].DurationMS != 4 || calls[0].Timestamp != "2026-12-27T00:00:00Z" {
		t.Errorf("call[0] = %+v", calls[0])
	}
	if calls[1].Tool != "shell_exec" || calls[1].Error != "exit 1" || !strings.HasPrefix(calls[1].Timestamp, "2026-12-27") {
		t.Errorf("call[1] = %+v", calls[1])
	}
	// Drain clears and returns a non-nil slice.
	if again := c.drainToolCalls("conv-a"); again == nil || len(again) != 0 {
		t.Fatalf("second drain = %#v, want non-nil empty", again)
	}

	// Isolation across conversations.
	c.absorb(json.RawMessage(`{"conversation_id":"conv-b","tool_name":"json_extract","args_summary":"{}","timestamp":"2026-12-27T00:00:02Z"}`))
	if a := c.drainToolCalls("conv-a"); len(a) != 0 {
		t.Errorf("conv-a leaked into drain: %+v", a)
	}
	if b := c.drainToolCalls("conv-b"); len(b) != 1 || b[0].Tool != "json_extract" {
		t.Errorf("conv-b drain = %+v, want one json_extract call", b)
	}

	// Args summary is bounded to 200 runes; list length is capped.
	long := strings.Repeat("x", 500)
	c.absorb(json.RawMessage(`{"conversation_id":"conv-long","tool_name":"big","args_summary":"` + long + `","timestamp":"2026-12-27T00:00:03Z"}`))
	got := c.drainToolCalls("conv-long")
	if len(got) != 1 {
		t.Fatalf("conv-long calls = %d, want 1", len(got))
	}
	if n := len([]rune(got[0].ArgsSummary)); n != maxToolCallArgsRunes {
		t.Errorf("args summary length = %d runes, want %d", n, maxToolCallArgsRunes)
	}

	for i := 0; i < maxToolCallsPerConversation+5; i++ {
		payload, err := json.Marshal(map[string]any{
			"conversation_id": "conv-cap",
			"tool_name":       "t",
			"timestamp":       "2026-12-27T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("marshal cap payload: %v", err)
		}
		c.absorb(payload)
	}
	if n := len(c.drainToolCalls("conv-cap")); n != maxToolCallsPerConversation {
		t.Errorf("capped ledger length = %d, want %d", n, maxToolCallsPerConversation)
	}
}

// T4 processor drain: Process folds the drained ledger into
// result["tool_calls"] for step jobs.
func TestAgentJobProcessor_ProcessDrainsToolCallsIntoResult(t *testing.T) {
	p, _, _ := newTestAgentJobProcessor(t)
	p.agentLoop = newReportHintLoop(t, hintReport(`{"status":"completed","accomplished":["did the thing"]}`))
	p.toolEvidence = newToolEvidenceCollector()

	const taskID, stepID = "task-tc-drain", "step-tc-drain"
	conversationID := "step-" + taskID + "-" + stepID
	p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","agent_id":"coder","tool_call_id":"call-9","tool_name":"file_read","success":true,"args_summary":"{\"path\":\"/x\"}","result_size":12,"duration_ms":6,"timestamp":"2026-12-27T00:00:00Z"}`))

	job := &queue.Job{
		ID:      "job-tc-drain-1",
		TaskID:  taskID,
		AgentID: "coder",
		Type:    queue.JobTypeProjectTask,
		Payload: stepJobPayload(t, stepID, taskID, "do the step work"),
	}
	result, err := p.Process(context.Background(), job)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	env, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("Process result type %T, want map[string]any", result)
	}
	calls, ok := env["tool_calls"].([]stepToolCallRecord)
	if !ok {
		t.Fatalf("result tool_calls type %T, want []stepToolCallRecord", env["tool_calls"])
	}
	if len(calls) != 1 || calls[0].Tool != "file_read" || calls[0].ResultSize != 12 || calls[0].DurationMS != 6 {
		t.Errorf("result tool_calls = %+v", calls)
	}
	// Envelope serializes with the frozen IC1 keys.
	wire, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	for _, want := range []string{`"tool_calls"`, `"args_summary"`, `"result_size"`, `"duration_ms"`, `"timestamp"`} {
		if !strings.Contains(string(wire), want) {
			t.Errorf("serialized envelope missing %s: %s", want, wire)
		}
	}
	// Drain cleared the ledger.
	if got := p.toolEvidence.drainToolCalls(conversationID); len(got) != 0 {
		t.Errorf("ledger not drained: %+v", got)
	}
}
