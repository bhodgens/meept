package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
	_ "modernc.org/sqlite"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// mockQueue is a no-op implementation of queue.Queue for testing.
type mockQueue struct{}

func (m *mockQueue) Enqueue(_ context.Context, _ *queue.Job) error { return nil }
func (m *mockQueue) Claim(_ context.Context, _ string, _ []string, _ string) (*queue.Job, error) {
	return nil, nil //nolint:nilnil // no-op test mock: "no job" contract
}
func (m *mockQueue) MarkProcessing(_ context.Context, _ string, _ string) error { return nil }
func (m *mockQueue) Complete(_ context.Context, _ string, _ any) error          { return nil }
func (m *mockQueue) Fail(_ context.Context, _ string, _ error) error            { return nil }
func (m *mockQueue) Retry(_ context.Context, _ string) error                    { return nil }
func (m *mockQueue) Get(_ context.Context, _ string) (*queue.Job, error) {
	return nil, nil //nolint:nilnil // no-op test mock: "not found" contract
}
func (m *mockQueue) ListByState(_ context.Context, _ queue.JobState, _ int) ([]*queue.Job, error) {
	return nil, nil
}
func (m *mockQueue) ListByTaskID(_ context.Context, _ string) ([]*queue.Job, error) {
	return nil, nil
}
func (m *mockQueue) Stats(_ context.Context) (*queue.QueueStats, error) {
	return nil, nil //nolint:nilnil // no-op test mock
}
func (m *mockQueue) RecoverFromDeadLetter(_ context.Context, _ string) (*queue.Job, error) {
	return nil, nil //nolint:nilnil // no-op test mock
}
func (m *mockQueue) ListDeadLetter(_ context.Context, _ int) ([]*queue.Job, error) {
	return nil, nil
}
func (m *mockQueue) DeadLetterStats(_ context.Context) (int, error) { return 0, nil }
func (m *mockQueue) Close() error                                   { return nil }

// newTestTaskAndStepStore creates a task store (with step store) for testing.
// The task store creates both tables in the same DB.
func newTestTaskAndStepStore(t *testing.T) (*task.Store, *task.StepStore) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	store, err := task.NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("failed to create task store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	// The store internally creates a StepStore; access it through a separate
	// connection to the same DB so both stores see each other's data.
	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		t.Fatalf("failed to open db for step store: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	stepStore, err := task.NewStepStore(db, nil)
	if err != nil {
		t.Fatalf("failed to create step store: %v", err)
	}

	return store, stepStore
}

// handoffBusMsg creates a BusMessage from a HandoffRequest.
func handoffBusMsg(req HandoffRequest) *models.BusMessage {
	payload, _ := json.Marshal(req)
	return &models.BusMessage{
		Type:      models.MessageTypeEvent,
		Topic:     "orchestrator.handoff",
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
}

func TestTacticalScheduler_HandleHandoff_CreatesNewStep(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Create a task
	tk := task.NewTask("task-handoff-1", "test handoff task")
	tk.TotalJobs = 2
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create the originating step (in completed state so handoff step can be promoted)
	fromStep := task.NewTaskStep(tk.ID, "initial coding step", 1)
	fromStep.State = task.StepCompleted
	fromStep.ToolHint = "code"
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	// Create scheduler with mock queue (step gets promoted since from step is completed)
	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Queue:     &mockQueue{},
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	// Build handoff request
	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    fromStep.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Debug the failing test",
		Reason:        "Tests are failing after implementation",
		PartialResult: "Implemented feature X",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)

	// Execute
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleHandoff failed: %v", err)
	}

	// Verify new step was created
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}

	// Find the new step (not the from step)
	var newStep *task.TaskStep
	for _, s := range steps {
		if s.ID != fromStep.ID {
			newStep = s
			break
		}
	}
	if newStep == nil {
		t.Fatal("new step not found")
	}

	// Verify properties
	if newStep.Description != "Debug the failing test" {
		t.Errorf("expected description %q, got %q", "Debug the failing test", newStep.Description)
	}
	if newStep.ToolHint != "debug" {
		t.Errorf("expected tool_hint %q, got %q", "debug", newStep.ToolHint)
	}
	if len(newStep.DependsOn) != 1 || newStep.DependsOn[0] != fromStep.ID {
		t.Errorf("expected depends_on [%s], got %v", fromStep.ID, newStep.DependsOn)
	}

	// Verify accumulated context
	if len(newStep.AccumulatedContext) == 0 {
		t.Error("expected accumulated_context to be set")
	}
	if newStep.AccumulatedContext == "" {
		t.Error("expected non-empty accumulated_context")
	}

	// Verify task TotalJobs incremented
	updated, err := taskStore.GetByID(tk.ID)
	if err != nil {
		t.Fatalf("failed to get updated task: %v", err)
	}
	if updated.TotalJobs != 3 {
		t.Errorf("expected TotalJobs 3, got %d", updated.TotalJobs)
	}
}

func TestTacticalScheduler_HandleHandoff_InvalidPayload(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	msg := &models.BusMessage{
		Type:      models.MessageTypeEvent,
		Topic:     "orchestrator.handoff",
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   []byte(`{invalid json garbage}`),
	}

	err := scheduler.HandleHandoff(context.Background(), msg)
	if err == nil {
		t.Fatal("expected error for invalid payload, got nil")
	}
}

func TestTacticalScheduler_HandleHandoff_MissingTask(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	req := HandoffRequest{
		TaskID:        "nonexistent-task",
		FromStepID:    "step-nonexistent",
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Debug",
		Reason:        "tests fail",
		PartialResult: "partial",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)

	err := scheduler.HandleHandoff(context.Background(), msg)
	if err == nil {
		t.Fatal("expected error for missing task, got nil")
	}
}

func TestTacticalScheduler_HandleHandoff_RewiresDownstreamDependencies(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Create task
	tk := task.NewTask("task-rewire-1", "rewire test task")
	tk.TotalJobs = 3
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create 3-step DAG: A -> B -> C
	stepA := task.NewTaskStep(tk.ID, "Step A", 1)
	stepA.State = task.StepCompleted

	stepB := task.NewTaskStep(tk.ID, "Step B", 2)
	stepB.DependsOn = []string{stepA.ID}

	stepC := task.NewTaskStep(tk.ID, "Step C", 3)
	stepC.DependsOn = []string{stepB.ID}

	if err := stepStore.Create(stepA); err != nil {
		t.Fatalf("failed to create step A: %v", err)
	}
	if err := stepStore.Create(stepB); err != nil {
		t.Fatalf("failed to create step B: %v", err)
	}
	if err := stepStore.Create(stepC); err != nil {
		t.Fatalf("failed to create step C: %v", err)
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Queue:     &mockQueue{},
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	// Handoff after A: inject step, should rewire B's dependency from A to injected
	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    stepA.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Debug step A output",
		Reason:        "Found potential issues",
		PartialResult: "Implemented initial version",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleHandoff failed: %v", err)
	}

	// Verify B now depends on the injected step instead of A
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(steps))
	}

	// Find step B
	var bAfter *task.TaskStep
	for _, s := range steps {
		if s.Description == "Step B" {
			bAfter = s
			break
		}
	}
	if bAfter == nil {
		t.Fatal("step B not found after handoff")
	}

	// B should no longer depend on A
	for _, dep := range bAfter.DependsOn {
		if dep == stepA.ID {
			t.Errorf("step B should not depend on step A after rewiring, but still does")
		}
	}

	// B should depend on the injected step
	// Find injected step
	var injected *task.TaskStep
	for _, s := range steps {
		if s.Description == "Debug step A output" {
			injected = s
			break
		}
	}
	if injected == nil {
		t.Fatal("injected step not found")
	}

	if !slices.Contains(bAfter.DependsOn, injected.ID) {
		t.Errorf("step B should depend on injected step, but depends on %v", bAfter.DependsOn)
	}
}

func TestTacticalScheduler_HandleHandoff_ToolHintDerivedFromAgent(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	tk := task.NewTask("task-hint-test", "tool hint test")
	tk.TotalJobs = 1
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	fromStep := task.NewTaskStep(tk.ID, "Step A", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     0, // disable rate limiting for this test
		HandoffUseAmendment: false,
	})

	tests := []struct {
		name     string
		agentID  string
		wantHint string
		explicit string // if non-empty, use this instead of deriving
	}{
		{"coder", config.AgentIDCoder, "code", ""},
		{"debugger", config.AgentIDDebugger, "debug", ""},
		{"analyst", config.AgentIDAnalyst, "analyze", ""},
		{"committer", config.AgentIDCommitter, "git", ""},
		{"planner", config.AgentIDPlanner, "plan", ""},
		{"explicit override", config.AgentIDCoder, "custom", "custom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := HandoffRequest{
				TaskID:        tk.ID,
				FromStepID:    fromStep.ID,
				FromAgentID:   config.AgentIDChat,
				ToAgentID:     tt.agentID,
				Description:   "test step " + tt.name,
				Reason:        "testing",
				PartialResult: "partial",
				InjectAfter:   true,
			}
			if tt.explicit != "" {
				req.ToolHint = tt.explicit
			}

			msg := handoffBusMsg(req)
			err := scheduler.HandleHandoff(context.Background(), msg)
			if err != nil {
				t.Fatalf("HandleHandoff failed: %v", err)
			}

			steps, err := stepStore.ListByTaskID(tk.ID)
			if err != nil {
				t.Fatalf("failed to list steps: %v", err)
			}

			// Find the latest step
			var latest *task.TaskStep
			for _, s := range steps {
				if s.Description == "test step "+tt.name {
					latest = s
					break
				}
			}
			if latest == nil {
				t.Fatal("step not found")
			}
			if latest.ToolHint != tt.wantHint {
				t.Errorf("expected tool_hint %q, got %q", tt.wantHint, latest.ToolHint)
			}
		})
	}
}

func TestOrchestrator_HandoffSubscription(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	orchestrator := &Orchestrator{
		bus:    msgBus,
		logger: slogDiscardLogger(),
	}

	ctx := t.Context()
	if err := orchestrator.Start(ctx); err != nil {
		t.Fatalf("Failed to start orchestrator: %v", err)
	}
	defer func() { _ = orchestrator.Stop(context.Background()) }()

	time.Sleep(10 * time.Millisecond)

	stats := msgBus.Stats()
	count, ok := stats["orchestrator.handoff"]
	if !ok {
		t.Error("expected subscriber for topic orchestrator.handoff, not found")
	}
	if count < 1 {
		t.Errorf("expected at least 1 subscriber for topic orchestrator.handoff, got %d", count)
	}
}

func TestOrchestrator_HandoffSubscription_FullFlow(t *testing.T) {
	// 3-step DAG A -> B -> C, handoff after A, verify chain becomes A -> injected -> B -> C
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Create task
	tk := task.NewTask("task-fullflow-1", "full flow test")
	tk.TotalJobs = 3
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create 3-step chain: A (completed) -> B -> C
	stepA := task.NewTaskStep(tk.ID, "Step A", 1)
	stepA.State = task.StepCompleted

	stepB := task.NewTaskStep(tk.ID, "Step B", 2)
	stepB.DependsOn = []string{stepA.ID}

	stepC := task.NewTaskStep(tk.ID, "Step C", 3)
	stepC.DependsOn = []string{stepB.ID}

	if err := stepStore.Create(stepA); err != nil {
		t.Fatalf("failed to create step A: %v", err)
	}
	if err := stepStore.Create(stepB); err != nil {
		t.Fatalf("failed to create step B: %v", err)
	}
	if err := stepStore.Create(stepC); err != nil {
		t.Fatalf("failed to create step C: %v", err)
	}

	// Create tactical scheduler with mock queue
	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Queue:     &mockQueue{},
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	// Create orchestrator with tactical
	orchestrator := NewOrchestrator(OrchestratorDeps{
		Tactical: scheduler,
		Bus:      msgBus,
		Logger:   slogDiscardLogger(),
	})

	ctx := t.Context()
	if err := orchestrator.Start(ctx); err != nil {
		t.Fatalf("Failed to start orchestrator: %v", err)
	}
	defer func() { _ = orchestrator.Stop(context.Background()) }()

	time.Sleep(10 * time.Millisecond)

	// Publish handoff event
	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    stepA.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Review and debug step A",
		Reason:        "Need validation of approach",
		PartialResult: "Implemented feature X with approach Y",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)
	msgBus.Publish("orchestrator.handoff", msg)

	// Wait for async handler to process
	time.Sleep(200 * time.Millisecond)

	// Verify the chain: A -> injected -> B -> C
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(steps))
	}

	// Build step map for easy lookup
	stepMap := make(map[string]*task.TaskStep)
	for _, s := range steps {
		stepMap[s.ID] = s
	}

	// Find injected step
	var injected *task.TaskStep
	for _, s := range steps {
		if s.Description == "Review and debug step A" {
			injected = s
			break
		}
	}
	if injected == nil {
		t.Fatal("injected step not found")
	}

	// Verify injected depends on A
	if len(injected.DependsOn) != 1 || injected.DependsOn[0] != stepA.ID {
		t.Errorf("injected step should depend on A, got %v", injected.DependsOn)
	}

	// Verify B now depends on injected (not A)
	bAfter := stepMap[stepB.ID]
	for _, dep := range bAfter.DependsOn {
		if dep == stepA.ID {
			t.Error("step B should not depend on step A after rewiring")
		}
	}
	if !slices.Contains(bAfter.DependsOn, injected.ID) {
		t.Errorf("step B should depend on injected step, got %v", bAfter.DependsOn)
	}

	// Verify C still depends on B
	cAfter := stepMap[stepC.ID]
	if len(cAfter.DependsOn) != 1 || cAfter.DependsOn[0] != stepB.ID {
		t.Errorf("step C should still depend on B, got %v", cAfter.DependsOn)
	}

	// Verify task TotalJobs incremented
	updated, err := taskStore.GetByID(tk.ID)
	if err != nil {
		t.Fatalf("failed to get updated task: %v", err)
	}
	if updated.TotalJobs != 4 {
		t.Errorf("expected TotalJobs 4, got %d", updated.TotalJobs)
	}
}

func TestTacticalScheduler_HandleHandoff_NoRewireWhenNotInjectAfter(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	tk := task.NewTask("task-norewire", "no rewire test")
	tk.TotalJobs = 3
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	stepA := task.NewTaskStep(tk.ID, "Step A", 1)
	stepA.State = task.StepCompleted

	stepB := task.NewTaskStep(tk.ID, "Step B", 2)
	stepB.DependsOn = []string{stepA.ID}

	if err := stepStore.Create(stepA); err != nil {
		t.Fatalf("failed to create step A: %v", err)
	}
	if err := stepStore.Create(stepB); err != nil {
		t.Fatalf("failed to create step B: %v", err)
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore: stepStore,
		TaskStore: taskStore,
		Queue:     &mockQueue{},
		Bus:       msgBus,
		Logger:    slogDiscardLogger(),
	})

	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    stepA.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Debug independently",
		Reason:        "parallel debug",
		PartialResult: "partial result",
		InjectAfter:   false, // no inject_after = no rewiring
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleHandoff failed: %v", err)
	}

	// Verify B still depends on A (not rewired)
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}

	for _, s := range steps {
		if s.Description == "Step B" {
			if len(s.DependsOn) != 1 || s.DependsOn[0] != stepA.ID {
				t.Errorf("step B should still depend on A (no rewire), got %v", s.DependsOn)
			}
			break
		}
	}
}

// mockAmendmentManager implements AmendmentSubmitter for testing.
type mockAmendmentManager struct {
	submitFn  func(ctx context.Context, req *task.AmendmentRequest) error
	processFn func(ctx context.Context, requestID string) (*task.AmendmentReply, error)
}

func (m *mockAmendmentManager) Submit(ctx context.Context, req *task.AmendmentRequest) error {
	if m.submitFn != nil {
		return m.submitFn(ctx, req)
	}
	return nil
}

func (m *mockAmendmentManager) Process(ctx context.Context, requestID string) (*task.AmendmentReply, error) {
	if m.processFn != nil {
		return m.processFn(ctx, requestID)
	}
	return &task.AmendmentReply{
		Success:  true,
		Metadata: json.RawMessage(`{"step_id":"step-mock-1"}`),
	}, nil
}

func TestTacticalScheduler_HandleHandoff_RateLimitReached(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Create a task
	tk := task.NewTask("task-ratelimit-1", "rate limit test")
	tk.TotalJobs = 3
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	// Create the from step (completed so handoff steps can be promoted)
	fromStep := task.NewTaskStep(tk.ID, "initial step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	// Create 5 handoff steps (max) to hit the rate limit
	for i := range 5 {
		handoffStep := task.NewTaskStep(tk.ID, fmt.Sprintf("handoff step %d", i), 100+i)
		handoffStep.State = task.StepPending
		handoffStep.AccumulatedContext = fmt.Sprintf("[Handoff from coder]: partial result %d", i)
		if err := stepStore.Create(handoffStep); err != nil {
			t.Fatalf("failed to create handoff step %d: %v", i, err)
		}
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5,
		HandoffUseAmendment: false, // direct path for simplicity
	})

	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    fromStep.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "This should be rejected",
		Reason:        "exceeds rate limit",
		PartialResult: "too many handoffs",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err == nil {
		t.Fatal("expected error for rate limit, got nil")
	}
	if !strings.Contains(err.Error(), "handoff rate limit reached") {
		t.Errorf("expected rate limit error, got: %v", err)
	}
}

func TestTacticalScheduler_HandleHandoff_AmendmentPath(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Create a task
	tk := task.NewTask("task-amend-1", "amendment path test")
	tk.TotalJobs = 1
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	fromStep := task.NewTaskStep(tk.ID, "initial step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	var submittedReq *task.AmendmentRequest
	var processedID string
	mockAmend := &mockAmendmentManager{
		submitFn: func(ctx context.Context, req *task.AmendmentRequest) error {
			submittedReq = req
			return nil
		},
		processFn: func(ctx context.Context, requestID string) (*task.AmendmentReply, error) {
			processedID = requestID

			// Create the step that the amendment handler would create
			steps, _ := stepStore.ListByTaskID(tk.ID)
			sequence := len(steps) + 1
			newStep := task.NewTaskStep(tk.ID, "Debug the failing test", sequence)
			newStep.ToolHint = "debug"
			newStep.DependsOn = []string{fromStep.ID}
			if err := stepStore.Create(newStep); err != nil {
				t.Logf("failed to create step in mock: %v", err)
			}

			meta, _ := json.Marshal(map[string]string{"step_id": newStep.ID})
			return &task.AmendmentReply{
				Success:  true,
				Message:  fmt.Sprintf("Step %s added", newStep.ID),
				Metadata: meta,
			}, nil
		},
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5,
		HandoffUseAmendment: true,
		AmendmentManager:    mockAmend,
	})

	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    fromStep.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "Debug the failing test",
		Reason:        "Tests are failing",
		PartialResult: "Implemented feature X",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleHandoff failed: %v", err)
	}

	// Verify Submit was called with correct metadata
	if submittedReq == nil {
		t.Fatal("expected amendment to be submitted")
	}
	if submittedReq.Type != task.AmendmentAddStep {
		t.Errorf("expected amendment type %s, got %s", task.AmendmentAddStep, submittedReq.Type)
	}
	if submittedReq.TaskID != tk.ID {
		t.Errorf("expected task ID %s, got %s", tk.ID, submittedReq.TaskID)
	}

	// Verify metadata contains expected fields
	var meta map[string]any
	if err := json.Unmarshal(submittedReq.Metadata, &meta); err != nil {
		t.Fatalf("failed to unmarshal amendment metadata: %v", err)
	}
	if meta["description"] != "Debug the failing test" {
		t.Errorf("expected description in metadata, got: %v", meta["description"])
	}
	if meta["tool_hint"] != "debug" {
		t.Errorf("expected tool_hint in metadata, got: %v", meta["tool_hint"])
	}
	if meta["agent_id"] != config.AgentIDDebugger {
		t.Errorf("expected agent_id %s in metadata, got: %v", config.AgentIDDebugger, meta["agent_id"])
	}

	// Verify Process was called
	if processedID == "" {
		t.Fatal("expected amendment to be processed")
	}
	if processedID != submittedReq.ID {
		t.Errorf("expected Process to be called with submit ID %s, got %s", submittedReq.ID, processedID)
	}

	// Verify accumulated context was set on the created step
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}

	var createdStep *task.TaskStep
	for _, s := range steps {
		if s.Description == "Debug the failing test" {
			createdStep = s
			break
		}
	}
	if createdStep == nil {
		t.Fatal("created step not found")
	}
	if createdStep.AccumulatedContext == "" {
		t.Error("expected accumulated context to be set on amendment-created step")
	}
	if !strings.Contains(createdStep.AccumulatedContext, "[Handoff from") {
		t.Errorf("expected accumulated context to contain handoff marker, got: %s", createdStep.AccumulatedContext)
	}
}

func TestTacticalScheduler_HandleHandoff_AmendmentPathRejected(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	tk := task.NewTask("task-amend-rej-1", "amendment rejection test")
	tk.TotalJobs = 1
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	fromStep := task.NewTaskStep(tk.ID, "initial step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	mockAmend := &mockAmendmentManager{
		submitFn: func(ctx context.Context, req *task.AmendmentRequest) error {
			return nil
		},
		processFn: func(ctx context.Context, requestID string) (*task.AmendmentReply, error) {
			return &task.AmendmentReply{
				Success: false,
				Message: "handoff exceeds task capacity",
			}, nil
		},
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5,
		HandoffUseAmendment: true,
		AmendmentManager:    mockAmend,
	})

	req := HandoffRequest{
		TaskID:        tk.ID,
		FromStepID:    fromStep.ID,
		FromAgentID:   config.AgentIDCoder,
		ToAgentID:     config.AgentIDDebugger,
		Description:   "This should be rejected",
		Reason:        "exceeds capacity",
		PartialResult: "partial",
		InjectAfter:   true,
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err == nil {
		t.Fatal("expected error for rejected amendment, got nil")
	}
	if !strings.Contains(err.Error(), "handoff amendment rejected") {
		t.Errorf("expected amendment rejection error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "exceeds task capacity") {
		t.Errorf("expected rejection message in error, got: %v", err)
	}

	// Verify no new step was created
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	if len(steps) != 1 {
		t.Errorf("expected 1 step (from step only), got %d", len(steps))
	}
}

func TestTacticalScheduler_HandleHandoff_AmendmentFallbackToDirect(t *testing.T) {
	// When handoffUseAmendment is true but amendmentMgr is nil,
	// it should fall through to the direct creation path without error.
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	tk := task.NewTask("task-fallback-1", "amendment fallback test")
	tk.TotalJobs = 1
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	fromStep := task.NewTaskStep(tk.ID, "initial step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	// Amendment enabled but no manager — should fall through to direct path
	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5,
		HandoffUseAmendment: true,
		AmendmentManager:    nil, // nil manager triggers fallback
	})

	req := HandoffRequest{
		TaskID:      tk.ID,
		FromStepID:  fromStep.ID,
		FromAgentID: config.AgentIDCoder,
		ToAgentID:   config.AgentIDDebugger,
		Description: "Fallback to direct creation",
		Reason:      "amendment manager unavailable",
		InjectAfter: true,
	}

	msg := handoffBusMsg(req)
	err := scheduler.HandleHandoff(context.Background(), msg)
	if err != nil {
		t.Fatalf("expected fallback to direct path, got error: %v", err)
	}

	// Verify step was created via direct path
	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps (from + created), got %d", len(steps))
	}

	// Find the new step
	var created *task.TaskStep
	for _, s := range steps {
		if s.ID != fromStep.ID {
			created = s
			break
		}
	}
	if created == nil {
		t.Fatal("created step not found")
	}
	if created.Description != "Fallback to direct creation" {
		t.Errorf("unexpected description: %q", created.Description)
	}
	if created.AccumulatedContext == "" {
		t.Error("expected accumulated context to be set")
	}
}

// ---------------------------------------------------------------------------
// StepHandoff tests (Plan B Task 1: structured plan-step handoff types).
// ---------------------------------------------------------------------------

func TestStepHandoff_RenderMarkdown(t *testing.T) {
	h := &StepHandoff{
		StepID:          "s1",
		StepDescription: "Refactor auth middleware",
		Summary:         "Extracted JWT validation into separate function",
		FilesModified: []FileChange{
			{Path: "internal/auth/middleware.go", Change: "modified", Summary: "Extracted JWT validation"},
		},
		Decisions: []Decision{
			{Name: "jwt-package", Rationale: "Standard library support"},
		},
		Artifacts: []plan.Artifact{
			{Name: "auth-middleware", Kind: "file", Description: "JWT validation function"},
		},
		FollowUpHints: []string{"run tests"},
		ToolHighlights: []ToolHighlight{
			{Tool: "file_edit", Summary: "Modified middleware.go"},
		},
	}
	md := h.RenderMarkdown()
	if !strings.Contains(md, "Refactor auth middleware") {
		t.Errorf("missing step description")
	}
	if !strings.Contains(md, "internal/auth/middleware.go") {
		t.Errorf("missing file")
	}
	if !strings.Contains(md, "jwt-package") {
		t.Errorf("missing decision")
	}
}

func TestStepHandoff_ParseJSON(t *testing.T) {
	raw := `{
		"step_id": "s1",
		"step_description": "x",
		"summary": "done",
		"files_modified": [{"path": "a.go", "change": "modified", "summary": "y"}],
		"decisions": [],
		"artifacts": [],
		"follow_up_hints": [],
		"tool_highlights": [],
		"error_code": ""
	}`
	h, err := parseHandoffJSON(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if h.Summary != "done" {
		t.Errorf("summary = %q", h.Summary)
	}
}

func TestStepHandoff_ErrorOnErrorCode(t *testing.T) {
	raw := `{"error_code": "E_FAILED", "summary": ""}`
	h, err := parseHandoffJSON(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if h.ErrorCode != "E_FAILED" {
		t.Errorf("ErrorCode = %q", h.ErrorCode)
	}
	if !h.Failed() {
		t.Errorf("Failed() should be true")
	}
}

func TestStepHandoff_Truncation(t *testing.T) {
	h := &StepHandoff{
		Summary: strings.Repeat("x", 500),
		FilesModified: []FileChange{
			{Summary: strings.Repeat("y", 500)},
		},
	}
	h.Truncate()
	if len(h.Summary) > 200 {
		t.Errorf("summary not truncated: %d", len(h.Summary))
	}
	if len(h.FilesModified[0].Summary) > 200 {
		t.Errorf("file summary not truncated")
	}
}

func TestStepHandoff_Truncation_StepDescription(t *testing.T) {
	h := &StepHandoff{
		StepDescription: strings.Repeat("d", 500),
	}
	h.Truncate()
	if len(h.StepDescription) > 300 {
		t.Errorf("step_description not truncated: %d", len(h.StepDescription))
	}
}

func TestStepHandoff_Truncation_FollowUpHints(t *testing.T) {
	h := &StepHandoff{
		FollowUpHints: []string{
			strings.Repeat("a", 500),
			strings.Repeat("b", 500),
		},
	}
	h.Truncate()
	for i, hint := range h.FollowUpHints {
		if len(hint) > 200 {
			t.Errorf("follow_up_hints[%d] not truncated: %d", i, len(hint))
		}
	}
}

func TestStepHandoff_Truncation_FollowUpHintsCount(t *testing.T) {
	hints := make([]string, 20)
	for i := range hints {
		hints[i] = "hint"
	}
	h := &StepHandoff{
		FollowUpHints: hints,
	}
	h.Truncate()
	if len(h.FollowUpHints) > 5 {
		t.Errorf("follow_up_hints count not capped: got %d, want <= 5", len(h.FollowUpHints))
	}
}

// stubHandoffTool is a minimal tools.Tool fixture that wraps a delegate
// Execute function, so tests can exercise a specialist tool call end-to-end
// without importing internal/tools/builtin (import cycle: builtin imports
// agent). It mirrors the real RequestHandoffTool contract: returns a
// HandoffResult-shaped map and always reports TerminateHint=true.
type stubHandoffTool struct {
	name    string
	execute func(ctx context.Context, args map[string]any) (any, error)
}

func (t *stubHandoffTool) Name() string        { return t.name }
func (t *stubHandoffTool) Description() string { return "stub handoff fixture" }
func (t *stubHandoffTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (t *stubHandoffTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	return t.execute(ctx, args)
}
func (t *stubHandoffTool) IsReadOnly(map[string]any) bool        { return true }
func (t *stubHandoffTool) IsConcurrencySafe(map[string]any) bool { return true }
func (t *stubHandoffTool) TimeoutMs() time.Duration              { return 0 }
func (t *stubHandoffTool) TerminateHint(map[string]any) bool     { return true }

// requestHandoffExecute is the request_handoff contract as the daemon wires it
// (internal/daemon/components.go): validate args, publish HandoffPayload on
// orchestrator.handoff as a BusMessage, return the HandoffResult shape. Kept
// in this test file as the tool-side mirror of HandleHandoff so the round-trip
// test proves the surfaces stay compatible even though the packages cannot
// share code.
func requestHandoffExecute(bus *bus.MessageBus, agentExists func(string) bool) func(context.Context, map[string]any) (any, error) {
	return func(_ context.Context, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		fromStepID, _ := args["from_step_id"].(string)
		toAgentID, _ := args["to_agent_id"].(string)
		description, _ := args["description"].(string)
		fromAgentID, _ := args["from_agent_id"].(string)
		partialResult, _ := args["partial_result"].(string)

		if taskID == "" || fromStepID == "" || toAgentID == "" || description == "" {
			return map[string]any{"success": false, "error": "missing required field"}, nil
		}
		if agentExists != nil && !agentExists(toAgentID) {
			return map[string]any{"success": false, "error": "agent not found"}, nil
		}

		// HandoffRequest carries the same JSON field names as the real tool's
		// builtin.HandoffPayload, so HandleHandoff's unmarshal target sees an
		// identical wire shape.
		payload, err := json.Marshal(HandoffRequest{
			TaskID:        taskID,
			FromStepID:    fromStepID,
			FromAgentID:   fromAgentID,
			ToAgentID:     toAgentID,
			Description:   description,
			PartialResult: partialResult,
			InjectAfter:   true,
		})
		if err != nil {
			// Mirrors RequestHandoffTool.Execute (internal/tools/builtin/handoff.go):
			// a serialization failure becomes a structured {success:false} result,
			// not a Go error.
			return map[string]any{"success": false, "error": err.Error()}, nil //nolint:nilerr // mirrors production tool contract
		}

		const handoffTopic = "orchestrator.handoff" // same topic the real tool publishes and the orchestrator subscribes to
		bus.Publish(handoffTopic, &models.BusMessage{
			Type:      models.MessageTypeEvent,
			Topic:     handoffTopic,
			Source:    "request_handoff",
			Timestamp: time.Now().UTC(),
			Payload:   payload,
		})

		return map[string]any{
			"success":     true,
			"task_id":     taskID,
			"to_agent_id": toAgentID,
			"description": description,
			"message":     "handoff requested",
		}, nil
	}
}

// TestSpecialistRequestHandoff_OrchestratorRoundTrip proves the wired
// capability end to end: a specialist's resolved tool surface includes
// request_handoff (via filterTools over the baseline), a call to the tool
// publishes on orchestrator.handoff, the running orchestrator consumes the
// event through HandleHandoff, and a real DAG step for the target agent
// materializes with the handoff metadata.
func TestSpecialistRequestHandoff_OrchestratorRoundTrip(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	// Task + originating step owned by "coder".
	tk := task.NewTask("task-roundtrip-1", "specialist handoff round trip")
	tk.TotalJobs = 1
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}
	fromStep := task.NewTaskStep(tk.ID, "coding step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	// Specialist's resolved surface: baseline + additional, filtered like the
	// registry does. request_handoff must be exposed through the filter.
	toolReg := NewPlaceholderToolRegistry()
	toolReg.Register(&stubHandoffTool{
		name:    ToolRequestHandoff,
		execute: requestHandoffExecute(msgBus, func(id string) bool { return id == config.AgentIDDebugger }),
	})
	coderSpec := &AgentSpec{ID: config.AgentIDCoder, Enabled: true, Role: RoleExecutor, CanDelegate: false}
	tool := NewFilteredToolRegistry(toolReg, coderSpec.AllTools()).Get(ToolRequestHandoff)
	if tool == nil {
		t.Fatal("coder spec's resolved tool surface must include request_handoff")
	}

	// Orchestrator + tactical scheduler consume the event, exactly as the
	// daemon wires them at startup. They must be RUNNING before the tool
	// publishes: the bus has no persistence, so events published with zero
	// subscribers are dropped.
	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5, // production default (config/meept.json5 max_handoff_steps)
		HandoffUseAmendment: false,
	})
	orchestrator := NewOrchestrator(OrchestratorDeps{
		Tactical: scheduler,
		Bus:      msgBus,
		Logger:   slogDiscardLogger(),
	})
	ctx := t.Context()
	if err := orchestrator.Start(ctx); err != nil {
		t.Fatalf("failed to start orchestrator: %v", err)
	}
	defer func() { _ = orchestrator.Stop(context.Background()) }()
	time.Sleep(10 * time.Millisecond)

	// Call the tool as the specialist would.
	args := map[string]any{
		"task_id":        tk.ID,
		"from_step_id":   fromStep.ID,
		"from_agent_id":  config.AgentIDCoder,
		"to_agent_id":    config.AgentIDDebugger,
		"description":    "Debug the failing test",
		"partial_result": "Implemented feature X",
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("request_handoff execute failed: %v", err)
	}
	res, ok := result.(map[string]any)
	if !ok || res["success"] != true {
		t.Fatalf("expected successful HandoffResult, got %v", result)
	}

	// Wait for the async handler to process the published event.
	deadline := time.Now().Add(2 * time.Second)
	for {
		steps, err := stepStore.ListByTaskID(tk.ID)
		if err != nil {
			t.Fatalf("failed to list steps: %v", err)
		}
		if len(steps) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("orchestrator did not materialize the handoff step within 2s")
		}
		time.Sleep(10 * time.Millisecond)
	}

	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	var injected *task.TaskStep
	for _, s := range steps {
		if s.ID != fromStep.ID {
			injected = s
			break
		}
	}
	if injected == nil {
		t.Fatal("handoff step not found after orchestrator processing")
	}
	if !isHandoffStep(injected) {
		t.Error("injected step should be marked as a handoff step")
	}
	if injected.Description != "Debug the failing test" {
		t.Errorf("injected step description = %q, want %q", injected.Description, "Debug the failing test")
	}
	if injected.ToolHint != "debug" {
		t.Errorf("injected step tool_hint = %q, want %q (derived from debugger)", injected.ToolHint, "debug")
	}
	if injected.AccumulatedContext == "" || !strings.Contains(injected.AccumulatedContext, "Implemented feature X") {
		t.Errorf("injected step should carry the partial result in AccumulatedContext, got %q", injected.AccumulatedContext)
	}
}

// TestSpecialistRequestHandoff_CascadeBoundedByMaxHandoffSteps proves the
// orchestrator's maxHandoffSteps guard holds when the handoff events originate
// from specialist tool calls (the new baseline surface) rather than being
// synthesized directly: 6 tool-driven requests against a task already at the
// limit of 5 must all be rejected with the rate-limit error.
func TestSpecialistRequestHandoff_CascadeBoundedByMaxHandoffSteps(t *testing.T) {
	taskStore, stepStore := newTestTaskAndStepStore(t)
	msgBus := bus.New(nil, slogDiscardLogger())
	defer msgBus.Close()

	tk := task.NewTask("task-cascade-1", "cascade bound test")
	tk.TotalJobs = 6
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}
	fromStep := task.NewTaskStep(tk.ID, "initial step", 1)
	fromStep.State = task.StepCompleted
	if err := stepStore.Create(fromStep); err != nil {
		t.Fatalf("failed to create from step: %v", err)
	}

	// Seed 5 handoff steps — the production default max (config
	// max_handoff_steps: 5).
	for i := range 5 {
		hs := task.NewTaskStep(tk.ID, fmt.Sprintf("handoff step %d", i), 100+i)
		hs.State = task.StepPending
		hs.IsHandoff = true
		if err := stepStore.Create(hs); err != nil {
			t.Fatalf("failed to create seeded handoff step %d: %v", i, err)
		}
	}

	scheduler := NewTacticalScheduler(TacticalSchedulerConfig{
		StepStore:           stepStore,
		TaskStore:           taskStore,
		Queue:               &mockQueue{},
		Bus:                 msgBus,
		Logger:              slogDiscardLogger(),
		MaxHandoffSteps:     5,
		HandoffUseAmendment: false,
	})

	// Drive the limit through the TOOL surface: the specialist calls
	// request_handoff, the event is published on the bus, and the orchestrator
	// subscription runs HandleHandoff — the same path a real cascade takes.
	toolReg := NewPlaceholderToolRegistry()
	toolReg.Register(&stubHandoffTool{
		name:    ToolRequestHandoff,
		execute: requestHandoffExecute(msgBus, func(string) bool { return true }),
	})
	spec := &AgentSpec{ID: config.AgentIDCoder, Enabled: true, Role: RoleExecutor, CanDelegate: false}
	tool := NewFilteredToolRegistry(toolReg, spec.AllTools()).Get(ToolRequestHandoff)
	if tool == nil {
		t.Fatal("coder spec's resolved tool surface must include request_handoff")
	}

	// Orchestrator + tactical scheduler must be RUNNING before the tool
	// publishes: the bus has no persistence, so events published with zero
	// subscribers are dropped.
	orchestrator := NewOrchestrator(OrchestratorDeps{
		Tactical: scheduler,
		Bus:      msgBus,
		Logger:   slogDiscardLogger(),
	})
	ctx := t.Context()
	if err := orchestrator.Start(ctx); err != nil {
		t.Fatalf("failed to start orchestrator: %v", err)
	}
	defer func() { _ = orchestrator.Stop(context.Background()) }()
	time.Sleep(10 * time.Millisecond)

	for i := range 3 {
		result, err := tool.Execute(context.Background(), map[string]any{
			"task_id":       tk.ID,
			"from_step_id":  fromStep.ID,
			"from_agent_id": config.AgentIDCoder,
			"to_agent_id":   config.AgentIDPlanner,
			"description":   fmt.Sprintf("cascade attempt %d — must be rejected", i),
		})
		if err != nil {
			t.Fatalf("tool execute %d returned Go error: %v", i, err)
		}
		res, ok := result.(map[string]any)
		if !ok || res["success"] != true {
			t.Fatalf("tool execute %d: expected success (the tool publishes and returns; limiting happens downstream), got %v", i, result)
		}
	}

	// Give the async handlers time to (attempt to) process the events, then
	// verify none slipped past the limit.
	time.Sleep(300 * time.Millisecond)

	steps, err := stepStore.ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("failed to list steps: %v", err)
	}
	handoffCount := 0
	for _, s := range steps {
		if isHandoffStep(s) {
			handoffCount++
		}
	}
	if handoffCount > 5 {
		t.Errorf("maxHandoffSteps=5 breached via tool-surface handoffs: %d handoff steps exist", handoffCount)
	}
	if handoffCount != 5 {
		t.Errorf("expected the 5 seeded handoff steps to remain (all 3 tool requests rejected), got %d", handoffCount)
	}
}
