package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/validator"
)

// Note: slogDiscardLogger is defined in handler_test.go (same package).

func TestSelectAgent(t *testing.T) {
	ts := &TacticalScheduler{}

	tests := []struct {
		toolHint  string
		wantAgent string
	}{
		{"code", "coder"},
		{"refactor", "coder"},
		{"debug", "debugger"},
		{"fix", "debugger"},
		{"analyze", "analyst"},
		{"research", "researcher"},
		// Fetch-and-write tasks: file_write routes to coder (stateful
		// executor with file tools). The old comment claimed chat via
		// GAP-2 researcher ownership, but DB history shows file_write
		// always executed as chat because the router had no case — the
		// deflection bug this table fixes.
		{"file_write", "coder"},
		{"git", "committer"},
		{"commit", "committer"},
		{"schedule", "scheduler"},
		{"plan", "planner"},
		{"chat", "chat"},
		{"", "chat"},
		{"unknown", "chat"},
		// Regression: tool_hint=coder should route to coder, not chat.
		{"coder", "coder"},
	}

	for _, tt := range tests {
		step := &task.TaskStep{ToolHint: tt.toolHint}
		got := ts.selectAgent(step)
		if got != tt.wantAgent {
			t.Errorf("selectAgent(%q) = %q, want %q", tt.toolHint, got, tt.wantAgent)
		}
	}
}

func TestTacticalScheduler_SelectAgentForHint(t *testing.T) {
	ts := &TacticalScheduler{}

	// Known hint → coder.
	if got := ts.SelectAgentForHint("code"); got != "coder" {
		t.Errorf("SelectAgentForHint(code) = %q, want coder", got)
	}
	// Unknown hint → chat fallback.
	if got := ts.SelectAgentForHint("nonexistent-hint"); got != "chat" {
		t.Errorf("SelectAgentForHint(nonexistent-hint) = %q, want chat", got)
	}
	// Empty hint → chat fallback.
	if got := ts.SelectAgentForHint(""); got != "chat" {
		t.Errorf("SelectAgentForHint(empty) = %q, want chat", got)
	}
}

func TestTacticalScheduler_IsRateLimitError(t *testing.T) {
	ts := &TacticalScheduler{}

	cases := []struct {
		msg  string
		want bool
	}{
		{"HTTP 429: Too Many Requests", true},
		{"anthropic: rate limit exceeded", true},
		{"quota exceeded for model", true},
		{"rate_limit_error on provider X", true},
		{"", false},
		{"context deadline exceeded", false},
		{"permission denied", false},
	}
	for _, tc := range cases {
		if got := ts.isRateLimitError(tc.msg); got != tc.want {
			t.Errorf("isRateLimitError(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

func TestTacticalScheduler_Semaphore(t *testing.T) {
	// Test that semaphores are initialized correctly
	ts := NewTacticalScheduler(TacticalSchedulerConfig{
		MaxConcurrentJobs:     5,
		MaxConcurrentPerAgent: 2,
	})

	if ts.globalSemaphore == nil {
		t.Fatal("globalSemaphore should be initialized")
	}
	if cap(ts.globalSemaphore) != 5 {
		t.Errorf("globalSemaphore cap = %d, want 5", cap(ts.globalSemaphore))
	}

	if ts.agentSemaphore == nil {
		t.Fatal("agentSemaphore should be initialized")
	}

	// Test acquireSlots and releaseSlots
	t.Run("AcquireAndRelease", func(t *testing.T) {
		// Should be able to acquire slots for known agents
		if !ts.acquireSlots("coder") {
			t.Error("should be able to acquire slots for coder")
		}

		// Acquire again (up to limit)
		if !ts.acquireSlots("coder") {
			t.Error("should be able to acquire second slot for coder")
		}

		// Third acquire should fail (limit is 2)
		if ts.acquireSlots("coder") {
			t.Error("should not be able to acquire third slot for coder")
		}

		// Release one slot
		ts.releaseSlots("coder")

		// Should be able to acquire again
		if !ts.acquireSlots("coder") {
			t.Error("should be able to acquire slot after release")
		}
	})

	t.Run("GlobalSemaphoreLimit", func(t *testing.T) {
		// Create a new scheduler with small limits for testing
		ts2 := NewTacticalScheduler(TacticalSchedulerConfig{
			MaxConcurrentJobs:     3,
			MaxConcurrentPerAgent: 10,
		})

		// Acquire all global slots
		for i := range 3 {
			if !ts2.acquireSlots("coder") {
				t.Errorf("should acquire global slot %d", i)
			}
		}

		// Next acquire should fail
		if ts2.acquireSlots("coder") {
			t.Error("should not acquire when global semaphore full")
		}

		// Release all
		for range 3 {
			ts2.releaseSlots("coder")
		}
	})

	t.Run("ReleaseUnknownAgent", func(t *testing.T) {
		// Should not panic when releasing unknown agent
		ts.releaseSlots("unknown-agent")
	})

	t.Run("ConcurrentAccess", func(t *testing.T) {
		ts3 := NewTacticalScheduler(TacticalSchedulerConfig{
			MaxConcurrentJobs:     10,
			MaxConcurrentPerAgent: 5,
		})

		var wg sync.WaitGroup
		acquired := make(chan bool, 20)
		done := make(chan struct{})

		// Try to acquire from multiple goroutines, holding slots until done
		for range 20 {
			wg.Go(func() {
				if ts3.acquireSlots("coder") {
					acquired <- true
					<-done // Hold slot until signaled
					ts3.releaseSlots("coder")
				} else {
					acquired <- false
				}
			})
		}

		// Give goroutines time to acquire
		time.Sleep(100 * time.Millisecond)
		close(done) // Release all goroutines

		wg.Wait()
		close(acquired)

		// Count successful acquisitions
		count := 0
		for ok := range acquired {
			if ok {
				count++
			}
		}

		// Should have at most 10 successful (global limit)
		if count > 10 {
			t.Errorf("too many successful acquisitions: got %d, want <= 10", count)
		}
	})
}

// newTacticalTestSetup creates a TacticalScheduler backed by real stores and a message bus.
func newTacticalTestSetup(t *testing.T) (*TacticalScheduler, *bus.MessageBus, func()) {
	t.Helper()

	taskStore, err := task.NewStore(t.TempDir()+"/tasks.db", nil)
	if err != nil {
		t.Fatalf("failed to create task store: %v", err)
	}

	msgBus := bus.New(nil, slogDiscardLogger())

	ts := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: taskStore.StepStore(),
		TaskStore: taskStore,
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	cleanup := func() {
		taskStore.Close()
	}

	return ts, msgBus, cleanup
}

// TestTacticalScheduler_AggregateTokens verifies that OnJobCompleted aggregates
// step token usage to the parent task and publishes a task.progress event
// with token_usage data.
func TestTacticalScheduler_AggregateTokens(t *testing.T) {
	ts, msgBus, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	// Subscribe to task.progress events
	progressSub := msgBus.Subscribe("test-aggregate", "task.progress")
	defer msgBus.Unsubscribe(progressSub)

	// Create a task with 2 total jobs
	parentTask := task.NewTask("aggregate-test", "token aggregation test")
	parentTask.TotalJobs = 2
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create a step and link it to the task
	step1 := task.NewTaskStep(parentTask.ID, "first step", 0)
	step1.State = task.StepCompleted
	step1.AgentID = "coder"
	// Fresh step (no recorded usage): the legacy scalar envelope carries the
	// 500 and the idempotent ApplyStepTokenUsage path records it.
	if err := ts.stepStore.Create(step1); err != nil {
		t.Fatalf("failed to create step: %v", err)
	}

	// Build a job result payload with token_usage
	resultPayload := map[string]any{
		"success":     true,
		"result":      "step completed successfully",
		"token_usage": 500,
	}
	resultJSON, _ := json.Marshal(resultPayload)

	// We need to call OnJobCompleted, but it looks up the step by job ID.
	// Set a job ID on the step so GetByJobID can find it.
	if err := ts.stepStore.SetJobID(step1.ID, "job-test-1"); err != nil {
		t.Fatalf("failed to set job ID: %v", err)
	}

	// Also need to make sure the step state is running so the flow proceeds.
	// OnJobCompleted reads the step, so we need it to be in a non-terminal state
	// initially (it will set completed/approved). Reset to scheduled.
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("failed to set step state: %v", err)
	}

	// Create a second step so AreAllCompleted returns false (task stays executing).
	// Give it a dependency on a non-existent step so PromoteReadySteps won't
	// promote it, avoiding the need for a mock queue.
	step2 := task.NewTaskStep(parentTask.ID, "second step", 1)
	step2.State = task.StepPending
	step2.DependsOn = []string{"nonexistent-step-dep"}
	if err := ts.stepStore.Create(step2); err != nil {
		t.Fatalf("failed to create step 2: %v", err)
	}

	// Call OnJobCompleted
	err := ts.OnJobCompleted(t.Context(), "job-test-1", resultJSON)
	if err != nil {
		t.Fatalf("OnJobCompleted failed: %v", err)
	}

	// Verify the task's token usage was aggregated
	updatedTask, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatalf("failed to get task after completion: %v", err)
	}
	if updatedTask.TokenUsage != 500 {
		t.Errorf("expected task token_usage 500, got %d", updatedTask.TokenUsage)
	}
	if updatedTask.CompletedJobs != 1 {
		t.Errorf("expected completed_jobs 1, got %d", updatedTask.CompletedJobs)
	}

	// Verify a task.progress event was published with token_usage
	select {
	case msg := <-progressSub.Channel:
		var payload map[string]any
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("failed to unmarshal progress event: %v", err)
		}
		if payload["task_id"] != parentTask.ID {
			t.Errorf("progress event task_id = %v, want %s", payload["task_id"], parentTask.ID)
		}
		if tokens, ok := payload["token_usage"].(float64); !ok || int(tokens) != 500 {
			t.Errorf("progress event token_usage = %v, want 500", payload["token_usage"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for task.progress event")
	}
}

// TestTacticalScheduler_LegacyTokenUsageAccruesOnRetry pins B-03 on the
// legacy scalar envelope path: a RETRIED step's completion must record its
// spend instead of being dropped by a blanket "already recorded" no-op. The
// C-05 attempt reset clears only the timestamps, so attempt 2 is a real
// second spend and the totals accrue. Duplicate suppression for a STALE
// completion of a superseded attempt is the queue's completion guard (wired
// in production; this rig wires no queue), not the accounting layer.
func TestTacticalScheduler_LegacyTokenUsageAccruesOnRetry(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("legacy-idem", "retry idempotency")
	parentTask.TotalJobs = 2
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	step1 := task.NewTaskStep(parentTask.ID, "legacy step", 0)
	step1.AgentID = "coder"
	if err := ts.stepStore.Create(step1); err != nil {
		t.Fatalf("failed to create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step1.ID, "job-legacy-idem"); err != nil {
		t.Fatalf("failed to set job id: %v", err)
	}
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("failed to set step state: %v", err)
	}
	// Second step stays pending so the task does not finalize after step1.
	step2 := task.NewTaskStep(parentTask.ID, "blocked step", 1)
	step2.State = task.StepPending
	step2.DependsOn = []string{"nonexistent-legacy-dep"}
	if err := ts.stepStore.Create(step2); err != nil {
		t.Fatalf("failed to create step 2: %v", err)
	}

	resultJSON, err := json.Marshal(map[string]any{
		"success":     true,
		"result":      "step completed successfully",
		"token_usage": 750,
	})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}

	if err := ts.OnJobCompleted(t.Context(), "job-legacy-idem", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted (first): %v", err)
	}
	if got, err := ts.taskStore.GetByID(parentTask.ID); err != nil || got == nil {
		t.Fatalf("get task after first completion: %v", err)
	} else if got.TokenUsage != 750 {
		t.Fatalf("task token_usage after first completion = %d, want 750", got.TokenUsage)
	}

	// Retried completion: same job/envelope arrives again with the step
	// already carrying token_usage from the first completion.
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("reset step state for retry: %v", err)
	}
	if err := ts.OnJobCompleted(t.Context(), "job-legacy-idem", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted (retry): %v", err)
	}
	got, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil || got == nil {
		t.Fatalf("get task after retry: %v", err)
	}
	if got.TokenUsage != 1500 {
		t.Errorf("task token_usage after retry = %d, want 1500 (both attempts accrued, B-03)", got.TokenUsage)
	}
}

// TestTacticalScheduler_TokenProgressIncludesUsage verifies that all three
// task.progress publish sites in OnJobCompleted and OnJobFailed include
// the token_usage field.
func TestTacticalScheduler_TokenProgressIncludesUsage(t *testing.T) {
	ts, msgBus, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	progressSub := msgBus.Subscribe("test-includes", "task.progress")
	defer msgBus.Unsubscribe(progressSub)

	// Create a task
	parentTask := task.NewTask("progress-tokens", "progress token test")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	parentTask.TokenUsage = 1200 // Pre-existing tokens
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create and schedule a step (mark as validated so task-level validation passes)
	step1 := task.NewTaskStep(parentTask.ID, "step with tokens", 0)
	step1.AgentID = "coder"
	step1.Validated = true
	if err := ts.stepStore.Create(step1); err != nil {
		t.Fatalf("failed to create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step1.ID, "job-progress-1"); err != nil {
		t.Fatalf("failed to set job ID: %v", err)
	}
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("failed to set step state: %v", err)
	}

	resultPayload := map[string]any{
		"success":     true,
		"result":      "done",
		"token_usage": 300,
	}
	resultJSON, _ := json.Marshal(resultPayload)

	err := ts.OnJobCompleted(t.Context(), "job-progress-1", resultJSON)
	if err != nil {
		t.Fatalf("OnJobCompleted failed: %v", err)
	}

	// Drain events - there should be at least one task.progress with token_usage
	foundTokenUsage := false
	deadline := time.After(2 * time.Second)
	for !foundTokenUsage {
		select {
		case msg := <-progressSub.Channel:
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if tokens, ok := payload["token_usage"]; ok {
				tokenVal := int(tokens.(float64))
				if tokenVal > 0 {
					foundTokenUsage = true
					// Task should have 1200 (pre-existing) + 300 (step) = 1500
					if tokenVal != 1500 {
						t.Errorf("expected token_usage 1500, got %d", tokenVal)
					}
				}
			}
		case <-deadline:
			t.Fatal("timeout waiting for task.progress event with token_usage")
		}
	}
}

// TestTacticalScheduler_PublishTokenProgress verifies the publishTokenProgress method.
func TestTacticalScheduler_PublishTokenProgress(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	sub := msgBus.Subscribe("test-pub", "task.progress")
	defer msgBus.Unsubscribe(sub)

	ts := &TacticalScheduler{
		bus:    msgBus,
		logger: slogDiscardLogger(),
	}

	testTask := &task.Task{
		ID:            "task-pub-test",
		CompletedJobs: 3,
		TotalJobs:     5,
		TokenUsage:    2500,
	}

	ts.publishTokenProgress(testTask)

	select {
	case msg := <-sub.Channel:
		var payload map[string]any
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("failed to unmarshal: %v", err)
		}
		if payload["task_id"] != "task-pub-test" {
			t.Errorf("task_id = %v, want task-pub-test", payload["task_id"])
		}
		if tokens, ok := payload["token_usage"].(float64); !ok || int(tokens) != 2500 {
			t.Errorf("token_usage = %v, want 2500", payload["token_usage"])
		}
		if completed, ok := payload["completed_jobs"].(float64); !ok || int(completed) != 3 {
			t.Errorf("completed_jobs = %v, want 3", payload["completed_jobs"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for publishTokenProgress event")
	}
}

// TestTacticalScheduler_IsRateLimitError_FromError tests the error-based
// rate-limit classifier that uses errcls.IsRateLimit (structured errors.As)
// instead of substring matching on the error message.
func TestTacticalScheduler_IsRateLimitError_FromError(t *testing.T) {
	ts := &TacticalScheduler{}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"RateLimitError", &llm.RateLimitError{ProviderID: "x", ModelID: "y"}, true},
		{"APIError 429", &llm.APIError{StatusCode: 429}, true},
		{"APIError 500", &llm.APIError{StatusCode: 500}, false},
		{"wrapped RateLimitError", fmt.Errorf("ctx: %w", &llm.RateLimitError{}), true},
		{"plain error", errors.New("something else"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ts.isRateLimitErrorFromErr(tt.err); got != tt.want {
				t.Errorf("isRateLimitErrorFromErr(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestTacticalScheduler_IsRetryableError_FromError tests the error-based
// retryable classifier. Key improvements over the string-based version:
//   - context.DeadlineExceeded is now correctly retryable (was a false negative)
//   - *llm.APIError 529 is now correctly retryable
//   - *llm.BudgetExceededError and *llm.ContextSizeExceededError are non-retryable
func TestTacticalScheduler_IsRetryableError_FromError(t *testing.T) {
	ts := &TacticalScheduler{}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"RateLimitError", &llm.RateLimitError{}, true},
		{"APIError 429", &llm.APIError{StatusCode: 429}, true},
		{"APIError 500", &llm.APIError{StatusCode: 500}, true},
		{"APIError 529 overload", &llm.APIError{StatusCode: 529}, true},
		{"APIError 400", &llm.APIError{StatusCode: 400}, false},
		{"BudgetExceededError (non-retryable)", &llm.BudgetExceededError{}, false},
		{"ContextSizeExceededError (non-retryable)", &llm.ContextSizeExceededError{}, false},
		{"context deadline exceeded (was false negative)", context.DeadlineExceeded, true},
		{"plain internal error", errors.New("internal failure"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ts.isRetryableErrorFromErr(tt.err); got != tt.want {
				t.Errorf("isRetryableErrorFromErr(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestTacticalScheduler_IsRetryableError_StringFallback verifies the
// string-based fallback still works for errors serialized through the bus.
// This includes the fix for "context deadline exceeded" which the old
// substring method missed (no "timeout" substring).
func TestTacticalScheduler_IsRetryableError_StringFallback(t *testing.T) {
	ts := &TacticalScheduler{}

	tests := []struct {
		msg  string
		want bool
	}{
		// Rate limit strings still detected
		{"HTTP 429: Too Many Requests", true},
		{"rate limit exceeded", true},
		// Budget strings still non-retryable
		{"token budget exceeded", false},
		{"budget exceeded for session", false},
		{"context size exceeds model limit", false},
		// "context deadline exceeded" — old code missed this (no "timeout")
		// We now add "deadline" to transient patterns to catch it.
		{"context deadline exceeded", true},
		// Plain non-retryable
		{"permission denied", false},
		{"", false},
	}
	for _, tc := range tests {
		if got := ts.isRetryableError(tc.msg); got != tc.want {
			t.Errorf("isRetryableError(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

// TestTacticalScheduler_CompletesWhenValidatorAbsent: Validated stays false
// when no validatorManager is wired. That must not block task completion.
func TestTacticalScheduler_CompletesWhenValidatorAbsent(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("no-validator", "write a file")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("create task: %v", err)
	}

	step1 := task.NewTaskStep(parentTask.ID, "write answer.txt", 0)
	step1.AgentID = "coder"
	if err := ts.stepStore.Create(step1); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step1.ID, "job-noval-1"); err != nil {
		t.Fatalf("set job id: %v", err)
	}
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("set state: %v", err)
	}
	// HI-1 (plan 20261218-review-hardening): this pin guards the legacy
	// "no validator wired => a successful step still completes the task"
	// contract (the F3 regression). Under strict default a review-disabled,
	// evidence-less step parks at awaiting_approval instead — pinned by the
	// gate suite. Run this one with the rollback flag off.
	ts.completionStrict = false

	resultJSON, err := json.Marshal(map[string]any{"success": true, "result": "wrote 42"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.OnJobCompleted(t.Context(), "job-noval-1", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	got, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil || got == nil {
		t.Fatalf("get task: %v", err)
	}
	if got.State != task.StateCompleted {
		t.Fatalf("task state = %s, want %s", got.State, task.StateCompleted)
	}
}

// TestTacticalScheduler_RejectedWithoutRevisionFinalizes is the M8
// regression test: a task whose steps are ALL terminal but that contains a
// rejected step with no successful revision (and no failed step) used to be
// unfinalizable — AreAllCompleted refuses it (success-only) and
// allStepsTerminalWithFailures required a StepFailed — so it hung until
// RecoverStaleTasks force-marked daemon_shutdown. The extended check must
// treat this shape as failure-finalizable.
func TestTacticalScheduler_RejectedWithoutRevisionFinalizes(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("m8-rejected", "rejected without revision")
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Rejected step, never revised; a sibling completed step (both terminal).
	rejected := task.NewTaskStep(parentTask.ID, "will be rejected", 0)
	if err := ts.stepStore.Create(rejected); err != nil {
		t.Fatalf("create rejected step: %v", err)
	}
	if err := ts.stepStore.SetState(rejected.ID, task.StepRejected); err != nil {
		t.Fatalf("set rejected: %v", err)
	}
	done := task.NewTaskStep(parentTask.ID, "fine step", 1)
	if err := ts.stepStore.Create(done); err != nil {
		t.Fatalf("create completed step: %v", err)
	}
	if err := ts.stepStore.SetState(done.ID, task.StepCompleted); err != nil {
		t.Fatalf("set completed: %v", err)
	}

	// Precondition: AreAllCompleted refuses this task (that's why it hung).
	allDone, err := ts.stepStore.AreAllCompleted(parentTask.ID)
	if err != nil {
		t.Fatalf("AreAllCompleted: %v", err)
	}
	if allDone {
		t.Fatal("AreAllCompleted = true, want false (task shape must not be success-finalizable)")
	}

	// The extended terminal-with-failures check must finalize it.
	terminal, err := ts.allStepsTerminalWithFailures(parentTask.ID)
	if err != nil {
		t.Fatalf("allStepsTerminalWithFailures: %v", err)
	}
	if !terminal {
		t.Fatal("allStepsTerminalWithFailures = false, want true (rejected-without-revision is failure-finalizable)")
	}

	// A successfully-revised rejection does NOT count as failure-shaped.
	rev := task.NewTaskStep(parentTask.ID, "revision of rejected", 1000)
	rev.ID = fmt.Sprintf("step-%s-rev-1001-abc123", parentTask.ID)
	rev.DependsOn = []string{rejected.ID}
	rev.State = task.StepCompleted
	if err := ts.stepStore.Create(rev); err != nil {
		t.Fatalf("create revision: %v", err)
	}
	terminal, err = ts.allStepsTerminalWithFailures(parentTask.ID)
	if err != nil {
		t.Fatalf("allStepsTerminalWithFailures (revised): %v", err)
	}
	if terminal {
		t.Fatal("revised rejection still counts as failure-shaped, want false")
	}

	// Non-terminal steps still block finalization.
	pending := task.NewTaskStep(parentTask.ID, "not done yet", 2)
	if err := ts.stepStore.Create(pending); err != nil {
		t.Fatalf("create pending step: %v", err)
	}
	terminal, err = ts.allStepsTerminalWithFailures(parentTask.ID)
	if err != nil {
		t.Fatalf("allStepsTerminalWithFailures (pending): %v", err)
	}
	if terminal {
		t.Fatal("pending step did not block finalization, want false")
	}
}

// slotScriptFilter fails the first fails Process calls, then passes. One
// failure is one filter-retry requeue; the next completion is terminal.
type slotScriptFilter struct {
	fails int
	calls int
}

func (f *slotScriptFilter) Name() string                { return "slot_script" }
func (f *slotScriptFilter) Applies(*task.TaskStep) bool { return true }
func (f *slotScriptFilter) Process(context.Context, *task.TaskStep, string) validator.FilterResult {
	f.calls++
	if f.calls <= f.fails {
		return validator.FilterResult{Outcome: validator.FilterFail, Filter: f.Name(), Reason: "bad shape"}
	}
	return validator.FilterResult{Outcome: validator.FilterPass, Filter: f.Name()}
}

func newSlotPinScheduler(t *testing.T, jobs, perAgent int, q queue.Queue) *TacticalScheduler {
	t.Helper()
	store, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:             store.StepStore(),
		TaskStore:             store,
		Queue:                 q,
		Logger:                slogDiscardLogger(),
		MaxConcurrentJobs:     jobs,
		MaxConcurrentPerAgent: perAgent,
	})
}

func scheduleHeldStep(t *testing.T, ts *TacticalScheduler, name string) *task.TaskStep {
	t.Helper()
	parent := task.NewTask(name, "slot pin")
	parent.TotalJobs = 1
	parent.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parent); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := task.NewTaskStep(parent.ID, "do the thing", 0)
	step.ToolHint = "shell"
	step.AgentID = "coder"
	step.State = task.StepReady
	if err := ts.stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := ts.scheduleStep(t.Context(), step); err != nil {
		t.Fatalf("scheduleStep: %v", err)
	}
	got, err := ts.stepStore.GetByID(step.ID)
	if err != nil || got == nil {
		t.Fatalf("reload step: %v", err)
	}
	return got
}

func requireGlobalHeld(t *testing.T, ts *TacticalScheduler, want int, what string) {
	t.Helper()
	if got := len(ts.globalSemaphore); got != want {
		t.Fatalf("%s: global slots held = %d, want %d", what, got, want)
	}
}

// TestTacticalScheduler_RetryRequeueDoesNotDoubleReleaseSlot pins the
// semaphore ownership rule: releaseSlots drains a token only when this
// execution acquired one, and a retry requeue does not release the slot
// scheduleStep acquired. A second release must not steal a bystander's slot.
func TestTacticalScheduler_RetryRequeueDoesNotDoubleReleaseSlot(t *testing.T) {
	t.Run("unmatched release does not steal", func(t *testing.T) {
		ts := NewTacticalScheduler(TacticalSchedulerConfig{
			MaxConcurrentJobs:     1,
			MaxConcurrentPerAgent: 1,
			Logger:                slogDiscardLogger(),
		})
		if !ts.acquireSlots("coder") {
			t.Fatal("acquire coder slot")
		}
		requireGlobalHeld(t, ts, 1, "after acquire")
		ts.releaseSlots("unknown-agent")
		requireGlobalHeld(t, ts, 1, "unmatched release stole a held slot")
		ts.releaseSlots("coder")
		requireGlobalHeld(t, ts, 0, "matched release")
		// A second release has no lease. It must not block and must not
		// invent a free slot for a later acquire beyond the cap.
		ts.releaseSlots("coder")
		if !ts.acquireSlots("coder") {
			t.Fatal("slot should be free after the matched release")
		}
		if ts.acquireSlots("coder") {
			t.Fatal("cap exceeded after extra release")
		}
	})

	t.Run("filter retry keeps the acquired slot", func(t *testing.T) {
		rq := &recordingQueue{}
		ts := newSlotPinScheduler(t, 2, 2, rq)
		filter := &slotScriptFilter{fails: 1}
		ts.SetFilterChain(validator.NewFilterChain([]validator.OutputFilter{filter}, 2))

		step := scheduleHeldStep(t, ts, "filter-slot")
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		requireGlobalHeld(t, ts, 2, "step plus bystander")

		env := stepCompletedEnvelope(t, `{"broken":true}`)
		if err := ts.OnJobCompleted(t.Context(), step.JobID, env); err != nil {
			t.Fatalf("filter retry completion: %v", err)
		}
		requireGlobalHeld(t, ts, 2, "filter requeue released a slot it must keep")

		retried, err := ts.stepStore.GetByID(step.ID)
		if err != nil || retried == nil {
			t.Fatalf("reload retried step: %v", err)
		}
		if retried.State != task.StepScheduled || retried.JobID == "" || retried.JobID == step.JobID {
			t.Fatalf("filter retry did not requeue: state=%s job=%s", retried.State, retried.JobID)
		}
		if err := ts.OnJobCompleted(t.Context(), retried.JobID, env); err != nil {
			t.Fatalf("terminal completion: %v", err)
		}
		requireGlobalHeld(t, ts, 1, "terminal completion stole the bystander slot or leaked the step slot")
		ts.releaseSlots("coder")
		requireGlobalHeld(t, ts, 0, "bystander release")
	})

	t.Run("validation retry keeps the acquired slot", func(t *testing.T) {
		ts := newSlotPinScheduler(t, 2, 2, &recordingQueue{})
		vm := validator.NewValidatorManager()
		vm.RegisterValidator("shell", &recordingValidator{trace: &traceRecorder{alwaysApplies: true}, fail: true})
		ts.validatorManager = vm

		step := scheduleHeldStep(t, ts, "validation-slot")
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		requireGlobalHeld(t, ts, 2, "step plus bystander")

		env := stepCompletedEnvelope(t, `{"ok":true}`)
		if err := ts.OnJobCompleted(t.Context(), step.JobID, env); err != nil {
			t.Fatalf("validation retry completion: %v", err)
		}
		requireGlobalHeld(t, ts, 2, "validation requeue released a slot it must keep")
		retried, err := ts.stepStore.GetByID(step.ID)
		if err != nil || retried == nil {
			t.Fatalf("reload step: %v", err)
		}
		if retried.State != task.StepScheduled {
			t.Fatalf("validation retry did not requeue: state=%s", retried.State)
		}
	})

	t.Run("quota deferral keeps the acquired slot", func(t *testing.T) {
		q := newRequeueableQueue()
		ts := newSlotPinScheduler(t, 2, 2, q)
		step := scheduleHeldStep(t, ts, "quota-slot")
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		requireGlobalHeld(t, ts, 2, "step plus bystander")

		resetAt := time.Now().UTC().Add(3 * time.Hour)
		if err := ts.OnJobFailed(t.Context(), step.JobID, quotaFailureMsg(resetAt)); err != nil {
			t.Fatalf("quota deferral: %v", err)
		}
		if _, ok := q.requeues[step.JobID]; !ok {
			t.Fatal("quota failure did not requeue")
		}
		requireGlobalHeld(t, ts, 2, "quota requeue released a slot it must keep")

		if err := ts.OnJobFailed(t.Context(), step.JobID, "permission denied"); err != nil {
			t.Fatalf("terminal failure after deferral: %v", err)
		}
		requireGlobalHeld(t, ts, 1, "terminal failure after quota deferral stole the bystander slot")
		ts.releaseSlots("coder")
		requireGlobalHeld(t, ts, 0, "bystander release")
	})

	t.Run("transient retry keeps the acquired slot", func(t *testing.T) {
		q := newRequeueableQueue()
		ts := newSlotPinScheduler(t, 2, 2, q)
		step := scheduleHeldStep(t, ts, "retry-slot")
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		requireGlobalHeld(t, ts, 2, "step plus bystander")

		if err := ts.OnJobFailed(t.Context(), step.JobID, "connection reset by peer"); err != nil {
			t.Fatalf("transient retry: %v", err)
		}
		if len(q.retryCalls) != 1 || q.retryCalls[0] != step.JobID {
			t.Fatalf("transient failure did not retry: %v", q.retryCalls)
		}
		requireGlobalHeld(t, ts, 2, "transient requeue released a slot it must keep")
	})

	t.Run("terminal failure releases only the acquired slot", func(t *testing.T) {
		ts := newSlotPinScheduler(t, 2, 2, newRequeueableQueue())
		step := scheduleHeldStep(t, ts, "fail-slot")
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		requireGlobalHeld(t, ts, 2, "step plus bystander")
		if err := ts.OnJobFailed(t.Context(), step.JobID, "permission denied"); err != nil {
			t.Fatalf("terminal failure: %v", err)
		}
		requireGlobalHeld(t, ts, 1, "terminal failure did not release the step slot, or stole the bystander")
		ts.releaseSlots("coder")
		requireGlobalHeld(t, ts, 0, "bystander release")
	})

	t.Run("enqueue failure releases only the acquired slot", func(t *testing.T) {
		rq := &recordingQueue{enqErr: errors.New("enqueue failed")}
		ts := newSlotPinScheduler(t, 2, 2, rq)
		if !ts.acquireSlots("coder") {
			t.Fatal("bystander acquire")
		}
		parent := task.NewTask("enqueue-fail", "slot pin")
		parent.SetState(task.StateExecuting)
		if err := ts.taskStore.Create(parent); err != nil {
			t.Fatalf("create task: %v", err)
		}
		step := task.NewTaskStep(parent.ID, "do the thing", 0)
		step.AgentID = "coder"
		step.State = task.StepReady
		if err := ts.stepStore.Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}
		err := ts.scheduleStep(t.Context(), step)
		if err == nil || !errors.Is(err, rq.enqErr) {
			t.Fatalf("scheduleStep err = %v, want enqueue failure", err)
		}
		requireGlobalHeld(t, ts, 1, "enqueue failure leaked a slot or stole the bystander")
		ts.releaseSlots("coder")
		requireGlobalHeld(t, ts, 0, "bystander release")
	})
}
