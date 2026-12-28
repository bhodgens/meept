package task

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// T1 (IC1/IC2): task.steps rows expose conversation_id and phase on the wire
// for steps with known values; legacy empty values stay absent (omitempty).
func TestStepPayload_ConversationIDAndPhase(t *testing.T) {
	store := newInteractiveStepStore(t)

	bound := NewTaskStep("task-payload-1", "phase-bound step", 0)
	bound.ConversationID = "phase-phase-1-" + bound.ID
	bound.Phase = "phase-1"
	if err := store.Create(bound); err != nil {
		t.Fatalf("create bound step: %v", err)
	}
	legacy := NewTaskStep("task-payload-1", "legacy step", 1)
	if err := store.Create(legacy); err != nil {
		t.Fatalf("create legacy step: %v", err)
	}

	// Both read paths used by task.steps / task.list_extended.
	listSteps, err := store.ListByTaskID("task-payload-1")
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	byID, err := store.GetByID(bound.ID)
	if err != nil {
		t.Fatalf("GetByID bound: %v", err)
	}
	if len(listSteps) != 2 {
		t.Fatalf("ListByTaskID returned %d steps, want 2", len(listSteps))
	}

	checkWire := func(t *testing.T, label string, st *TaskStep, wantBound bool) {
		t.Helper()
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatalf("%s: marshal: %v", label, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s: unmarshal: %v", label, err)
		}
		if wantBound {
			if m["conversation_id"] != bound.ConversationID {
				t.Errorf("%s: conversation_id = %v, want %q", label, m["conversation_id"], bound.ConversationID)
			}
			if m["phase"] != "phase-1" {
				t.Errorf("%s: phase = %v, want phase-1", label, m["phase"])
			}
			return
		}
		if _, ok := m["conversation_id"]; ok {
			t.Errorf("%s: legacy conversation_id must be absent, got %v", label, m["conversation_id"])
		}
		if _, ok := m["phase"]; ok {
			t.Errorf("%s: legacy phase must be absent, got %v", label, m["phase"])
		}
	}

	checkWire(t, "GetByID", byID, true)
	for _, st := range listSteps {
		checkWire(t, "ListByTaskID/"+st.ID, st, st.ID == bound.ID)
	}
}

// T2 (IC3): pending steps leave started_at null; SetState/SetStateWithReason
// stamp it in the same transition to running (first transition only).
func TestStepStore_SetStateSetsStartedAt(t *testing.T) {
	store := newInteractiveStepStore(t)

	step := NewTaskStep("task-start-1", "run this", 0)
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}
	pending, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID pending: %v", err)
	}
	if pending.StartedAt != nil {
		t.Fatalf("pending StartedAt = %v, want nil", pending.StartedAt)
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatalf("marshal pending: %v", err)
	}
	if strings.Contains(string(raw), "started_at") {
		t.Errorf("pending step JSON must omit started_at, got %s", raw)
	}

	before := time.Now().UTC().Add(-2 * time.Second)
	if err := store.SetState(step.ID, StepRunning); err != nil {
		t.Fatalf("SetState(running): %v", err)
	}
	running, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID running: %v", err)
	}
	if running.StartedAt == nil {
		t.Fatal("SetState(running) did not stamp StartedAt")
	}
	if running.StartedAt.Before(before) || running.StartedAt.After(time.Now().UTC().Add(2*time.Second)) {
		t.Errorf("StartedAt = %v, want near now", running.StartedAt)
	}
	raw, err = json.Marshal(running)
	if err != nil {
		t.Fatalf("marshal running: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal running: %v", err)
	}
	if got, _ := wire["started_at"].(string); got == "" {
		t.Fatalf("running step JSON missing RFC3339 started_at: %s", raw)
	} else if _, perr := time.Parse(time.RFC3339, got); perr != nil {
		t.Errorf("started_at %q is not RFC3339: %v", got, perr)
	}

	// Re-entry must not overwrite the first stamp: backdate it, leave and
	// re-enter running, assert the original value survives.
	const backdated = "2020-01-01T00:00:00Z"
	if _, err := store.db.Exec(`UPDATE task_steps SET started_at = ? WHERE id = ?`, backdated, step.ID); err != nil {
		t.Fatalf("backdate started_at: %v", err)
	}
	if err := store.SetState(step.ID, StepCompleted); err != nil {
		t.Fatalf("SetState(completed): %v", err)
	}
	if err := store.SetState(step.ID, StepRunning); err != nil {
		t.Fatalf("SetState(running re-entry): %v", err)
	}
	reentered, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID re-entry: %v", err)
	}
	if reentered.StartedAt == nil || reentered.StartedAt.UTC().Format(time.RFC3339) != backdated {
		t.Errorf("StartedAt after re-entry = %v, want preserved %s", reentered.StartedAt, backdated)
	}

	// SetStateWithReason stamps on its own running transition too.
	step2 := NewTaskStep("task-start-1", "reasoned run", 1)
	if err := store.Create(step2); err != nil {
		t.Fatalf("create step2: %v", err)
	}
	if err := store.SetStateWithReason(step2.ID, StepRunning, "dispatch"); err != nil {
		t.Fatalf("SetStateWithReason(running): %v", err)
	}
	got2, err := store.GetByID(step2.ID)
	if err != nil {
		t.Fatalf("GetByID step2: %v", err)
	}
	if got2.StartedAt == nil {
		t.Error("SetStateWithReason(running) did not stamp StartedAt")
	}

	// DM-1: StepScheduled is the de-facto in-flight state the scheduler
	// writes on dispatch (StepRunning is never set in production), so the
	// dispatch transition must stamp started_at too.
	scheduled := NewTaskStep("task-start-1", "scheduled dispatch", 2)
	if err := store.Create(scheduled); err != nil {
		t.Fatalf("create scheduled step: %v", err)
	}
	if err := store.SetState(scheduled.ID, StepScheduled); err != nil {
		t.Fatalf("SetState(scheduled): %v", err)
	}
	gotScheduled, err := store.GetByID(scheduled.ID)
	if err != nil {
		t.Fatalf("GetByID scheduled: %v", err)
	}
	if gotScheduled.StartedAt == nil {
		t.Fatal("SetState(scheduled) did not stamp StartedAt")
	}
	raw, err = json.Marshal(gotScheduled)
	if err != nil {
		t.Fatalf("marshal scheduled: %v", err)
	}
	if !strings.Contains(string(raw), `"started_at"`) {
		t.Errorf("scheduled step JSON missing started_at: %s", raw)
	}

	// Re-entry through running after a dispatch stamp preserves the first
	// stamp (COALESCE).
	if _, err := store.db.Exec(`UPDATE task_steps SET started_at = ? WHERE id = ?`, backdated, scheduled.ID); err != nil {
		t.Fatalf("backdate scheduled started_at: %v", err)
	}
	if err := store.SetState(scheduled.ID, StepRunning); err != nil {
		t.Fatalf("SetState(scheduled->running): %v", err)
	}
	afterRun, err := store.GetByID(scheduled.ID)
	if err != nil {
		t.Fatalf("GetByID scheduled after running: %v", err)
	}
	if afterRun.StartedAt == nil || afterRun.StartedAt.UTC().Format(time.RFC3339) != backdated {
		t.Errorf("StartedAt after scheduled->running = %v, want preserved %s", afterRun.StartedAt, backdated)
	}

	// SetStateWithReason stamps on a scheduled dispatch transition too.
	step3 := NewTaskStep("task-start-1", "reasoned schedule", 3)
	if err := store.Create(step3); err != nil {
		t.Fatalf("create step3: %v", err)
	}
	if err := store.SetStateWithReason(step3.ID, StepScheduled, "dispatch"); err != nil {
		t.Fatalf("SetStateWithReason(scheduled): %v", err)
	}
	got3, err := store.GetByID(step3.ID)
	if err != nil {
		t.Fatalf("GetByID step3: %v", err)
	}
	if got3.StartedAt == nil {
		t.Error("SetStateWithReason(scheduled) did not stamp StartedAt")
	}
}

// FQ-1: completed_at stamps on the first terminal transition only (failed,
// completed, and every other terminal state), stays null for non-terminal
// states, and round-trips through Create/GetByID/Update(PhaseSteps) and JSON.
func TestStepStore_SetStateSetsCompletedAt(t *testing.T) {
	store := newInteractiveStepStore(t)

	step := NewTaskStep("task-complete-1", "run then finish", 0)
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}
	pending, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID pending: %v", err)
	}
	if pending.CompletedAt != nil {
		t.Fatalf("pending CompletedAt = %v, want nil", pending.CompletedAt)
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatalf("marshal pending: %v", err)
	}
	if strings.Contains(string(raw), "completed_at") {
		t.Errorf("pending step JSON must omit completed_at, got %s", raw)
	}

	// Scheduled/running are non-terminal: no completed_at stamp.
	if err := store.SetState(step.ID, StepScheduled); err != nil {
		t.Fatalf("SetState(scheduled): %v", err)
	}
	if err := store.SetState(step.ID, StepRunning); err != nil {
		t.Fatalf("SetState(running): %v", err)
	}
	mid, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID mid: %v", err)
	}
	if mid.CompletedAt != nil {
		t.Errorf("running CompletedAt = %v, want nil", mid.CompletedAt)
	}

	// First terminal transition stamps completed_at near now.
	before := time.Now().UTC().Add(-2 * time.Second)
	if err := store.SetState(step.ID, StepFailed); err != nil {
		t.Fatalf("SetState(failed): %v", err)
	}
	failed, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if failed.CompletedAt == nil {
		t.Fatal("SetState(failed) did not stamp CompletedAt")
	}
	if failed.CompletedAt.Before(before) || failed.CompletedAt.After(time.Now().UTC().Add(2*time.Second)) {
		t.Errorf("CompletedAt = %v, want near now", failed.CompletedAt)
	}
	raw, err = json.Marshal(failed)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	got, _ := wire["completed_at"].(string)
	if got == "" {
		t.Fatalf("terminal step JSON missing RFC3339 completed_at: %s", raw)
	}
	if _, perr := time.Parse(time.RFC3339, got); perr != nil {
		t.Errorf("completed_at %q is not RFC3339: %v", got, perr)
	}

	// Re-entry into another terminal state preserves the first stamp.
	const backdated = "2020-01-01T00:00:00Z"
	if _, err := store.db.Exec(`UPDATE task_steps SET completed_at = ? WHERE id = ?`, backdated, step.ID); err != nil {
		t.Fatalf("backdate completed_at: %v", err)
	}
	if err := store.SetState(step.ID, StepCompleted); err != nil {
		t.Fatalf("SetState(completed): %v", err)
	}
	reentered, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID re-entry: %v", err)
	}
	if reentered.CompletedAt == nil || reentered.CompletedAt.UTC().Format(time.RFC3339) != backdated {
		t.Errorf("CompletedAt after re-entry = %v, want preserved %s", reentered.CompletedAt, backdated)
	}

	// Every terminal state stamps, including SetStateWithReason.
	for i, terminal := range []StepState{StepCompleted, StepApproved, StepFailed, StepSkipped, StepRejected, StepNeedsInfo} {
		s := NewTaskStep("task-complete-1", "terminal "+string(terminal), i+1)
		if err := store.Create(s); err != nil {
			t.Fatalf("create %s: %v", terminal, err)
		}
		if err := store.SetStateWithReason(s.ID, terminal, "terminal"); err != nil {
			t.Fatalf("SetStateWithReason(%s): %v", terminal, err)
		}
		done, err := store.GetByID(s.ID)
		if err != nil {
			t.Fatalf("GetByID %s: %v", terminal, err)
		}
		if done.CompletedAt == nil {
			t.Errorf("SetStateWithReason(%s) did not stamp CompletedAt", terminal)
		}
	}
}

// FQ-1 roundtrip: CompletedAt persists via Create/GetByID and survives the
// full-width Update / UpdatePhaseSteps writers.
func TestStepStore_CompletedAtRoundTrip(t *testing.T) {
	store := newInteractiveStepStore(t)

	started := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 12, 27, 10, 0, 42, 0, time.UTC)
	step := NewTaskStep("task-roundtrip-1", "timed step", 0)
	step.StartedAt = &started
	step.CompletedAt = &completed
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.CompletedAt == nil || got.CompletedAt.UTC().Format(time.RFC3339) != completed.Format(time.RFC3339) {
		t.Fatalf("Created CompletedAt = %v, want %s", got.CompletedAt, completed.Format(time.RFC3339))
	}
	if got.StartedAt == nil || got.StartedAt.UTC().Format(time.RFC3339) != started.Format(time.RFC3339) {
		t.Fatalf("Created StartedAt = %v, want %s", got.StartedAt, started.Format(time.RFC3339))
	}

	got.Description = "updated description"
	if err := store.Update(got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	afterUpdate, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID after Update: %v", err)
	}
	if afterUpdate.CompletedAt == nil || afterUpdate.CompletedAt.UTC().Format(time.RFC3339) != completed.Format(time.RFC3339) {
		t.Errorf("CompletedAt after Update = %v, want %s", afterUpdate.CompletedAt, completed.Format(time.RFC3339))
	}
	if err := store.UpdatePhaseSteps([]*TaskStep{afterUpdate}); err != nil {
		t.Fatalf("UpdatePhaseSteps: %v", err)
	}
	afterPhase, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID after UpdatePhaseSteps: %v", err)
	}
	if afterPhase.CompletedAt == nil || afterPhase.CompletedAt.UTC().Format(time.RFC3339) != completed.Format(time.RFC3339) {
		t.Errorf("CompletedAt after UpdatePhaseSteps = %v, want %s", afterPhase.CompletedAt, completed.Format(time.RFC3339))
	}
}

// FQ-1 migration: a pre-migration database (user_version 36, no completed_at
// column) gains the column on reopen; legacy rows scan with nil CompletedAt.
func TestMigration37AddsCompletedAtToPreMigrationDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")

	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	legacyStep := NewTaskStep("task-mig-37", "pre-migration step", 0)
	if err := store.StepStore().Create(legacyStep); err != nil {
		t.Fatalf("create legacy step: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	db := openRawStepsDB(t, dbPath)
	if _, err := db.Exec(`ALTER TABLE task_steps DROP COLUMN completed_at`); err != nil {
		t.Fatalf("drop completed_at (legacy shape): %v", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 36`); err != nil {
		t.Fatalf("freeze user_version=36: %v", err)
	}
	var colCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name = 'completed_at'`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check pre: %v", err)
	}
	if colCount != 0 {
		t.Fatal("pre-condition failed: completed_at still present after DROP")
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("re-open store on pre-migration database: %v", err)
	}
	defer func() {
		if cerr := reopened.Close(); cerr != nil {
			t.Errorf("close reopened store: %v", cerr)
		}
	}()

	rd := openRawStepsDB(t, dbPath)
	defer func() {
		if cerr := rd.Close(); cerr != nil {
			t.Errorf("close read db: %v", cerr)
		}
	}()
	var n int
	if err := rd.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name = 'completed_at'`).Scan(&n); err != nil {
		t.Fatalf("pragma check: %v", err)
	}
	if n != 1 {
		t.Errorf("migration did not add task_steps.completed_at")
	}
	var version int
	if err := rd.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version < 37 {
		t.Errorf("user_version = %d, want >= 37 after re-open", version)
	}

	got, err := reopened.StepStore().GetByID(legacyStep.ID)
	if err != nil {
		t.Fatalf("GetByID legacy step: %v", err)
	}
	if got.CompletedAt != nil {
		t.Errorf("legacy step CompletedAt = %v, want nil", got.CompletedAt)
	}
}

// T2/T4 migration: an existing pre-migration database (user_version 34,
// no started_at/tool_calls columns) gains both columns on reopen and legacy
// rows scan with null started_at / absent tool_calls.
func TestMigration35_36AddStartedAtAndToolCallsToPreMigrationDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")

	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	legacyStep := NewTaskStep("task-mig-1", "pre-migration step", 0)
	if err := store.StepStore().Create(legacyStep); err != nil {
		t.Fatalf("create legacy step: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	db := openRawStepsDB(t, dbPath)
	for _, col := range []string{"started_at", "tool_calls"} {
		if _, err := db.Exec(`ALTER TABLE task_steps DROP COLUMN ` + col); err != nil {
			t.Fatalf("drop %s (legacy shape): %v", col, err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 34`); err != nil {
		t.Fatalf("freeze user_version=34: %v", err)
	}
	var colCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name IN ('started_at','tool_calls')`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check pre: %v", err)
	}
	if colCount != 0 {
		t.Fatal("pre-condition failed: columns still present after DROP")
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("re-open store on pre-migration database: %v", err)
	}
	defer func() {
		if cerr := reopened.Close(); cerr != nil {
			t.Errorf("close reopened store: %v", cerr)
		}
	}()

	rd := openRawStepsDB(t, dbPath)
	defer func() {
		if cerr := rd.Close(); cerr != nil {
			t.Errorf("close read db: %v", cerr)
		}
	}()
	for _, col := range []string{"started_at", "tool_calls"} {
		var n int
		if err := rd.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name = ?`, col).Scan(&n); err != nil {
			t.Fatalf("pragma check %s: %v", col, err)
		}
		if n != 1 {
			t.Errorf("migration did not add task_steps.%s", col)
		}
	}
	var version int
	if err := rd.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version < 36 {
		t.Errorf("user_version = %d, want >= 36 after re-open", version)
	}

	got, err := reopened.StepStore().GetByID(legacyStep.ID)
	if err != nil {
		t.Fatalf("GetByID legacy step: %v", err)
	}
	if got.StartedAt != nil {
		t.Errorf("legacy step StartedAt = %v, want nil", got.StartedAt)
	}
	if len(got.ToolCalls) != 0 {
		t.Errorf("legacy step ToolCalls = %v, want empty", got.ToolCalls)
	}
}

// T4 persistence: SetToolCalls roundtrips the IC1 ledger and survives the
// full-width Update/UpdatePhaseSteps writers (which deliberately omit the
// dedicated-setter columns).
func TestStepStore_ToolCallsRoundTrip(t *testing.T) {
	store := newInteractiveStepStore(t)

	step := NewTaskStep("task-tc-1", "tool-call step", 0)
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}
	calls := []StepToolCall{
		{Tool: "file_read", ArgsSummary: `{"path":"/tmp/a"}`, ResultSize: 12, DurationMS: 7, Timestamp: "2026-12-27T00:00:00Z"},
		{Tool: "shell_exec", ArgsSummary: `{"cmd":"false"}`, ResultSize: 0, DurationMS: 3, Error: "exit 1", Timestamp: "2026-12-27T00:00:01Z"},
	}
	if err := store.SetToolCalls(step.ID, calls); err != nil {
		t.Fatalf("SetToolCalls: %v", err)
	}
	got, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.ToolCalls) != len(calls) {
		t.Fatalf("ToolCalls len = %d, want %d", len(got.ToolCalls), len(calls))
	}
	for i := range calls {
		if got.ToolCalls[i] != calls[i] {
			t.Errorf("ToolCalls[%d] = %+v, want %+v", i, got.ToolCalls[i], calls[i])
		}
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"tool_calls"`, `"tool":"file_read"`, `"args_summary"`, `"result_size"`, `"duration_ms"`, `"timestamp"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("marshaled step missing %s: %s", want, raw)
		}
	}

	// Full-width Update and UpdatePhaseSteps must not erase the ledger.
	got.Description = "updated description"
	if err := store.Update(got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := store.UpdatePhaseSteps([]*TaskStep{got}); err != nil {
		t.Fatalf("UpdatePhaseSteps: %v", err)
	}
	after, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID after updates: %v", err)
	}
	if len(after.ToolCalls) != len(calls) {
		t.Errorf("ToolCalls after Update/UpdatePhaseSteps = %d, want %d", len(after.ToolCalls), len(calls))
	}

	if err := store.SetToolCalls("step-missing", calls); !errors.Is(err, ErrStepNotFound) {
		t.Errorf("SetToolCalls missing step error = %v, want ErrStepNotFound", err)
	}
}
