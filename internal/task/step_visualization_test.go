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
