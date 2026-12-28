package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// T4 collector: the ordered per-conversation tool-call ledger is fed from the
// same tool.execution.complete payloads as evidence/invocations, preserves
// order, bounds args + length, drops malformed payloads, and drains once.
func TestToolEvidenceCollector_ToolCallLedger(t *testing.T) {
	c := newToolEvidenceCollector()

	payloads := []string{
		`{"conversation_id":"step-conv-a","agent_id":"coder","tool_call_id":"call-1","tool_name":"file_read","success":true,"args_summary":"{\"path\":\"/a\"}","result_size":11,"duration_ms":4,"error":"","timestamp":"2026-12-27T00:00:00Z"}`,
		`{"conversation_id":"step-conv-a","agent_id":"coder","tool_call_id":"call-2","tool_name":"shell_exec","success":false,"args_summary":"{\"cmd\":\"false\"}","result_size":0,"duration_ms":9,"error":"exit 1","timestamp":"2026-12-27T00:00:01Z"}`,
	}
	for _, p := range payloads {
		c.absorb(json.RawMessage(p))
	}
	// Malformed / incomplete payloads never enter the ledger.
	c.absorb(json.RawMessage(`{not json`))
	c.absorb(json.RawMessage(`{"conversation_id":"step-conv-a"}`))
	c.absorb(json.RawMessage(`{"tool_name":"file_read","success":true}`))

	calls := c.drainToolCalls("step-conv-a")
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
	if again := c.drainToolCalls("step-conv-a"); again == nil || len(again) != 0 {
		t.Fatalf("second drain = %#v, want non-nil empty", again)
	}

	// Isolation across conversations.
	c.absorb(json.RawMessage(`{"conversation_id":"step-conv-b","tool_name":"json_extract","args_summary":"{}","timestamp":"2026-12-27T00:00:02Z"}`))
	if a := c.drainToolCalls("step-conv-a"); len(a) != 0 {
		t.Errorf("step-conv-a leaked into drain: %+v", a)
	}
	if b := c.drainToolCalls("step-conv-b"); len(b) != 1 || b[0].Tool != "json_extract" {
		t.Errorf("step-conv-b drain = %+v, want one json_extract call", b)
	}

	// Args summary is bounded to 200 runes; list length is capped.
	long := strings.Repeat("x", 500)
	c.absorb(json.RawMessage(`{"conversation_id":"step-conv-long","tool_name":"big","args_summary":"` + long + `","timestamp":"2026-12-27T00:00:03Z"}`))
	got := c.drainToolCalls("step-conv-long")
	if len(got) != 1 {
		t.Fatalf("step-conv-long calls = %d, want 1", len(got))
	}
	if n := len([]rune(got[0].ArgsSummary)); n != maxToolCallArgsRunes {
		t.Errorf("args summary length = %d runes, want %d", n, maxToolCallArgsRunes)
	}

	for i := 0; i < maxToolCallsPerConversation+5; i++ {
		payload, err := json.Marshal(map[string]any{
			"conversation_id": "step-conv-cap",
			"tool_name":       "t",
			"timestamp":       "2026-12-27T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("marshal cap payload: %v", err)
		}
		c.absorb(payload)
	}
	if n := len(c.drainToolCalls("step-conv-cap")); n != maxToolCallsPerConversation {
		t.Errorf("capped ledger length = %d, want %d", n, maxToolCallsPerConversation)
	}
}

// DM-3/SEC-3/SEC-4 retention bounds: non-step conversations are never
// retained in the ledger map, the number of tracked conversations is capped,
// and error text is rune-bounded.
func TestToolEvidenceCollector_ToolCallLedgerRetentionBounds(t *testing.T) {
	c := newToolEvidenceCollector()

	// Non-step conversation (chat/voice/employee turn) is not retained.
	c.absorb(json.RawMessage(`{"conversation_id":"conv-chat-1","tool_name":"file_read","args_summary":"{\"path\":\"/a\"}","timestamp":"2026-12-27T00:00:00Z"}`))
	if got := c.drainToolCalls("conv-chat-1"); len(got) != 0 {
		t.Errorf("non-step conversation retained %d records, want 0", len(got))
	}
	if len(c.toolCalls) != 0 {
		t.Errorf("collector map holds %d conversations after non-step payload, want 0", len(c.toolCalls))
	}

	// Tracked-conversation cap: fill to the limit, then a new conversation
	// is dropped while existing entries stay intact.
	for i := 0; i < maxToolCallConversations; i++ {
		conv := fmt.Sprintf("step-cap-%d", i)
		c.absorb(json.RawMessage(`{"conversation_id":"` + conv + `","tool_name":"t","timestamp":"2026-12-27T00:00:00Z"}`))
	}
	if got := len(c.toolCalls); got != maxToolCallConversations {
		t.Fatalf("tracked conversations = %d, want %d", got, maxToolCallConversations)
	}
	overflow := "step-overflow"
	c.absorb(json.RawMessage(`{"conversation_id":"` + overflow + `","tool_name":"t","timestamp":"2026-12-27T00:00:00Z"}`))
	if got := c.drainToolCalls(overflow); len(got) != 0 {
		t.Errorf("overflow conversation retained %d records, want 0", len(got))
	}
	if got := len(c.toolCalls); got != maxToolCallConversations {
		t.Errorf("tracked conversations after overflow = %d, want %d", got, maxToolCallConversations)
	}
	if got := c.drainToolCalls("step-cap-0"); len(got) != 1 {
		t.Errorf("existing conversation lost entries on overflow: got %d, want 1", len(got))
	}

	// SEC-4: error text is bounded rune-safe to maxToolCallErrorRunes.
	longErr := strings.Repeat("é", maxToolCallErrorRunes+50)
	payload, err := json.Marshal(map[string]any{
		"conversation_id": "step-err-bound",
		"tool_name":       "shell_exec",
		"error":           longErr,
		"timestamp":       "2026-12-27T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	c.absorb(payload)
	got := c.drainToolCalls("step-err-bound")
	if len(got) != 1 {
		t.Fatalf("step-err-bound calls = %d, want 1", len(got))
	}
	if n := utf8.RuneCountInString(got[0].Error); n != maxToolCallErrorRunes {
		t.Errorf("error rune length = %d, want %d", n, maxToolCallErrorRunes)
	}
	if !strings.HasSuffix(got[0].Error, "…") || !utf8.ValidString(got[0].Error) {
		t.Errorf("bounded error must be valid UTF-8 ending in ellipsis, got %q", got[0].Error[len(got[0].Error)-8:])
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
	// Simulate the tool call arriving DURING this attempt (DM-4 discards any
	// ledger present at attempt start, so seeding before Process would be
	// discarded by design). The turn-context observer fires after that
	// discard and before RunOnce.
	p.turnContextObserver = func(context.Context) {
		p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","agent_id":"coder","tool_call_id":"call-9","tool_name":"file_read","success":true,"args_summary":"{\"path\":\"/x\"}","result_size":12,"duration_ms":6,"timestamp":"2026-12-27T00:00:00Z"}`))
	}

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

// DM-4: a leftover ledger entry under the deterministic step conversation id
// (from a failed/requeued prior attempt) is discarded at attempt start and
// must not appear in this attempt's drained tool_calls.
func TestAgentJobProcessor_ProcessDiscardsLeftoverLedger(t *testing.T) {
	p, _, _ := newTestAgentJobProcessor(t)
	p.agentLoop = newReportHintLoop(t, hintReport(`{"status":"completed","accomplished":["did the thing"]}`))
	p.toolEvidence = newToolEvidenceCollector()

	const taskID, stepID = "task-dm4-drain", "step-dm4-drain"
	conversationID := "step-" + taskID + "-" + stepID
	p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","tool_name":"stale_tool","args_summary":"{}","timestamp":"2026-12-27T00:00:00Z"}`))

	job := &queue.Job{
		ID:      "job-dm4-drain-1",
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
	if len(calls) != 0 {
		t.Errorf("stale ledger leaked into next attempt: %+v", calls)
	}
}

// DM-4: a failed attempt discards its ledger (and any leftover) on the error
// early return so a retried/requeued attempt starts clean.
func TestAgentJobProcessor_FailedAttemptDiscardsLedger(t *testing.T) {
	p, _, _ := newTestAgentJobProcessor(t)
	chatter := &quotaFailChatter{err: errors.New("kaboom")}
	p.agentLoop = newQuotaTestLoop(t, chatter)
	p.toolEvidence = newToolEvidenceCollector()

	const taskID, stepID = "task-dm4-fail", "step-dm4-fail"
	conversationID := "step-" + taskID + "-" + stepID
	p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","tool_name":"stale_tool","args_summary":"{}","timestamp":"2026-12-27T00:00:01Z"}`))
	p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","tool_name":"failed_attempt_tool","args_summary":"{}","timestamp":"2026-12-27T00:00:02Z"}`))

	job := &queue.Job{
		ID:      "job-dm4-fail-1",
		TaskID:  taskID,
		AgentID: "coder",
		Type:    queue.JobTypeProjectTask,
		Payload: stepJobPayload(t, stepID, taskID, "do the step work"),
	}
	if _, err := p.Process(context.Background(), job); err == nil {
		t.Fatal("Process = nil error, want failure to propagate")
	}
	if got := p.toolEvidence.drainToolCalls(conversationID); len(got) != 0 {
		t.Errorf("failed attempt left ledger behind: %+v", got)
	}
}

// DM-7 (UAC 2026-12-27): a completion flagged cached (a result-cache hit, or
// an idempotent replay — replayedExecutionResult sets Cached=true) did NOT
// execute this turn, so it must not add an unmarked zero-duration ledger row.
// Fresh completions (cached:false, or a legacy payload without the key) are
// recorded as before.
func TestToolEvidenceCollector_SkipsCachedAndReplayCompletions(t *testing.T) {
	c := newToolEvidenceCollector()
	const conv = "step-conv-dm7"

	payloads := []string{
		// fresh execution: recorded
		`{"conversation_id":"step-conv-dm7","tool_name":"file_read","success":true,"cached":false,"args_summary":"{\"path\":\"/a\"}","duration_ms":3,"timestamp":"2026-12-27T00:00:00Z"}`,
		// result-cache hit: skipped
		`{"conversation_id":"step-conv-dm7","tool_name":"file_read","success":true,"cached":true,"args_summary":"{\"path\":\"/a\"}","duration_ms":0,"timestamp":"2026-12-27T00:00:01Z"}`,
		// idempotent replay (executor stamps Cached=true on it): skipped
		`{"conversation_id":"step-conv-dm7","tool_name":"file_write","success":true,"cached":true,"args_summary":"{\"path\":\"/b\"}","duration_ms":0,"timestamp":"2026-12-27T00:00:02Z"}`,
		// legacy payload without the cached key: defaults false -> recorded
		`{"conversation_id":"step-conv-dm7","tool_name":"json_extract","success":true,"timestamp":"2026-12-27T00:00:03Z"}`,
	}
	for _, p := range payloads {
		c.absorb(json.RawMessage(p))
	}

	calls := c.drainToolCalls(conv)
	if len(calls) != 2 {
		t.Fatalf("drained %d calls, want 2 (fresh + legacy; cached/replay skipped): %+v", len(calls), calls)
	}
	if calls[0].Tool != "file_read" || calls[1].Tool != "json_extract" {
		t.Errorf("drained tools = [%s, %s], want [file_read, json_extract]", calls[0].Tool, calls[1].Tool)
	}

	// A conversation that ONLY saw cached/replay completions records nothing.
	c.absorb(json.RawMessage(`{"conversation_id":"step-conv-dm7-only","tool_name":"file_write","success":true,"cached":true,"timestamp":"2026-12-27T00:00:04Z"}`))
	if got := c.drainToolCalls("step-conv-dm7-only"); len(got) != 0 {
		t.Errorf("cached-only conversation recorded %+v, want none", got)
	}
}

// DM-6 (UAC 2026-12-27): a failed step attempt persists its own drained
// tool-call ledger onto the step row before Process returns the error, and
// drains the collector so the retried/requeued attempt (same deterministic
// conversation id) starts clean (DM-4).
func TestAgentJobProcessor_FailedAttemptPersistsLedger(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)
	p.agentLoop = newQuotaTestLoop(t, &quotaFailChatter{err: errors.New("kaboom")})
	p.toolEvidence = newToolEvidenceCollector()

	const taskID = "task-dm6-fail"
	tk := task.NewTask("dm6-fail", "failed step keeps its tool calls")
	tk.ID = taskID
	if err := ts.Create(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := task.NewTaskStep(taskID, "failing step", 0)
	if err := ts.StepStore().Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}

	conversationID := "step-" + taskID + "-" + step.ID
	// A tool ran during the failing attempt (absorbed after the attempt-start
	// discard, before RunOnce returns the error).
	p.turnContextObserver = func(context.Context) {
		p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","agent_id":"coder","tool_call_id":"call-fail-1","tool_name":"shell_exec","success":false,"args_summary":"{\"cmd\":\"false\"}","result_size":0,"duration_ms":4,"error":"exit 1","timestamp":"2026-12-27T00:00:00Z"}`))
	}

	job := &queue.Job{
		ID:      "job-dm6-fail-1",
		TaskID:  taskID,
		AgentID: "coder",
		Type:    queue.JobTypeProjectTask,
		Payload: stepJobPayload(t, step.ID, taskID, "do the step work"),
	}
	if _, err := p.Process(context.Background(), job); err == nil {
		t.Fatal("Process = nil error, want failure to propagate")
	}

	got, err := ts.StepStore().GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.ToolCalls) != 1 {
		t.Fatalf("failed step tool_calls = %+v, want 1 drained record", got.ToolCalls)
	}
	want := task.StepToolCall{
		Tool:        "shell_exec",
		ArgsSummary: `{"cmd":"false"}`,
		ResultSize:  0,
		DurationMS:  4,
		Error:       "exit 1",
		Timestamp:   "2026-12-27T00:00:00Z",
	}
	if got.ToolCalls[0] != want {
		t.Errorf("failed step tool_calls[0] = %+v, want %+v", got.ToolCalls[0], want)
	}
	if left := p.toolEvidence.drainToolCalls(conversationID); len(left) != 0 {
		t.Errorf("failed attempt left ledger records in the collector: %+v", left)
	}
}

// DM-12 (UAC 2026-12-27): the settle barrier returns immediately when the
// conversation has no recorded entries, waits for a late record to land
// inside the quiet window, and is bounded by maxWait under a steady trickle.
func TestToolEvidenceCollector_SettleToolCalls(t *testing.T) {
	t.Run("no entries returns immediately", func(t *testing.T) {
		c := newToolEvidenceCollector()
		start := time.Now()
		c.settleToolCalls(context.Background(), "step-no-records", toolCallSettleQuiet, toolCallSettleMaxWait)
		if d := time.Since(start); d > toolCallSettleQuiet/2 {
			t.Errorf("settleToolCalls on empty conversation took %v, want immediate return", d)
		}
	})

	t.Run("waits for a late record inside the quiet window", func(t *testing.T) {
		c := newToolEvidenceCollector()
		const conv = "step-settle-late"
		c.absorb(json.RawMessage(`{"conversation_id":"` + conv + `","tool_name":"first","timestamp":"2026-12-27T00:00:00Z"}`))
		go func() {
			time.Sleep(10 * time.Millisecond)
			c.absorb(json.RawMessage(`{"conversation_id":"` + conv + `","tool_name":"late","timestamp":"2026-12-27T00:00:01Z"}`))
		}()
		start := time.Now()
		c.settleToolCalls(context.Background(), conv, toolCallSettleQuiet, toolCallSettleMaxWait)
		if d := time.Since(start); d < 10*time.Millisecond {
			t.Errorf("settleToolCalls returned after %v, want it to wait for the late record", d)
		}
		calls := c.drainToolCalls(conv)
		if len(calls) != 2 || calls[1].Tool != "late" {
			t.Fatalf("drained calls = %+v, want first + late", calls)
		}
	})

	t.Run("bounded by maxWait under a steady trickle", func(t *testing.T) {
		c := newToolEvidenceCollector()
		const conv = "step-settle-cap"
		c.absorb(json.RawMessage(`{"conversation_id":"` + conv + `","tool_name":"t0","timestamp":"2026-12-27T00:00:00Z"}`))
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(2 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					c.absorb(json.RawMessage(`{"conversation_id":"` + conv + `","tool_name":"tick","timestamp":"2026-12-27T00:00:01Z"}`))
				}
			}
		}()
		start := time.Now()
		// quiet (60ms) > maxWait (30ms): the steady trickle never goes quiet,
		// so the maxWait cap is what ends the barrier.
		c.settleToolCalls(context.Background(), conv, 60*time.Millisecond, 30*time.Millisecond)
		elapsed := time.Since(start)
		close(stop)
		<-done
		if elapsed > 150*time.Millisecond {
			t.Errorf("settleToolCalls took %v, want it bounded by maxWait (30ms)", elapsed)
		}
		if elapsed < 25*time.Millisecond {
			t.Errorf("settleToolCalls returned after %v, want it to wait until maxWait", elapsed)
		}
	})
}

// DM-12 (UAC 2026-12-27): Process settles before draining, so a
// tool.execution.complete published shortly AFTER RunOnce returns (delivered
// asynchronously through the real bus subscriber) still lands in the drained
// tool_calls ledger.
func TestAgentJobProcessor_ProcessSettleBarrierCatchesLateCompletion(t *testing.T) {
	p, _, _ := newTestAgentJobProcessor(t)
	b := bus.New(nil, slog.New(slog.DiscardHandler))
	p.WithBus(b)
	p.agentLoop = newReportHintLoop(t, hintReport(`{"status":"completed","accomplished":["did the thing"]}`))

	const taskID, stepID = "task-dm12-settle", "step-dm12-settle"
	conversationID := "step-" + taskID + "-" + stepID

	p.turnContextObserver = func(context.Context) {
		// One record absorbed before RunOnce returns: the settle barrier only
		// engages when the conversation already has an absorbed record.
		p.toolEvidence.absorb(json.RawMessage(`{"conversation_id":"` + conversationID + `","agent_id":"coder","tool_call_id":"call-early","tool_name":"file_read","success":true,"args_summary":"{\"path\":\"/a\"}","result_size":5,"duration_ms":2,"timestamp":"2026-12-27T00:00:00Z"}`))
		// Last-moment completion: published 10ms later on the REAL bus so the
		// subscriber goroutine absorbs it while Process is settling.
		go func() {
			time.Sleep(10 * time.Millisecond)
			msg, err := models.NewBusMessage(models.MessageTypeStatusUpdate, "executor", map[string]any{
				"conversation_id": conversationID,
				"agent_id":        "coder",
				"tool_call_id":    "call-late",
				"tool_name":       "shell_exec",
				"success":         true,
				"args_summary":    `{"cmd":"echo done"}`,
				"result_size":     5,
				"duration_ms":     8,
				"timestamp":       "2026-12-27T00:00:01Z",
			})
			if err != nil {
				return
			}
			b.Publish("tool.execution.complete", msg)
		}()
	}

	job := &queue.Job{
		ID:      "job-dm12-settle-1",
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
	if len(calls) != 2 {
		t.Fatalf("drained %d tool calls, want 2 (late completion missed?): %+v", len(calls), calls)
	}
	if calls[0].Tool != "file_read" || calls[1].Tool != "shell_exec" {
		t.Errorf("drained tools = [%s, %s], want [file_read, shell_exec]", calls[0].Tool, calls[1].Tool)
	}
}
