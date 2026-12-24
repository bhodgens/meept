package builtin

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/scheduler"
)

// TestScheduleCreateToolTiming covers the T5 wire (leaf 05-schedule/01-timing-kinds):
// the schedule_create tool exposes an optional "timing" string param, exclusive
// with "schedule" (Required keeps name+job_type), and a timing-only invocation
// builds a JobConfig from the parsed TimingSpec and schedules it.
func TestScheduleCreateToolTiming(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	tool := NewScheduleCreateTool(sched)

	// Parameters(): timing documented, schedule no longer required.
	params := tool.Parameters()
	if _, ok := params.Properties["timing"]; !ok {
		t.Error("expected a 'timing' property in schedule_create Parameters()")
	}
	required := map[string]bool{}
	for _, r := range params.Required {
		required[r] = true
	}
	if !required["name"] || !required["job_type"] {
		t.Errorf("expected name+job_type to remain required, got %v", params.Required)
	}
	if required["schedule"] {
		t.Error("schedule should no longer be required")
	}

	ctx := context.Background()

	// Timing-only invocation schedules a job.
	result, err := tool.Execute(ctx, map[string]any{
		"name":     "timing reminder",
		"job_type": "reminder",
		"message":  "Daily",
		"timing":   "daily 08:00:00 UTC",
	})
	if err != nil {
		t.Fatalf("Execute with timing failed: %v", err)
	}
	createResult := result.(ScheduleCreateResult)
	if !createResult.Success {
		t.Fatalf("expected success scheduling with timing, got error %q", createResult.Error)
	}
	if createResult.JobID == "" {
		t.Error("expected a job_id from timing-only scheduling")
	}

	// Both schedule and timing are mutually exclusive.
	result, err = tool.Execute(ctx, map[string]any{
		"name":     "both",
		"job_type": "reminder",
		"message":  "X",
		"schedule": "0 8 * * *",
		"timing":   "daily 08:00:00 UTC",
	})
	if err != nil {
		t.Fatalf("Execute with both failed: %v", err)
	}
	if createResult := result.(ScheduleCreateResult); createResult.Success {
		t.Error("expected failure when both schedule and timing are provided")
	}

	// Neither schedule nor timing provided.
	result, err = tool.Execute(ctx, map[string]any{
		"name":     "none",
		"job_type": "reminder",
		"message":  "X",
	})
	if err != nil {
		t.Fatalf("Execute with neither failed: %v", err)
	}
	if createResult := result.(ScheduleCreateResult); createResult.Success {
		t.Error("expected failure when neither schedule nor timing is provided")
	}
}

// TestScheduleUpdateTool covers the T2 wire (leaf 02-manage-surface/01,
// contract C3 + master A1 R4): the schedule_update tool's envelope, the
// verbatim schedule_conflict token, unknown-id and XOR errors, the
// expected_updated_at precondition plumbing, and RFC3339 fail-visible
// parsing (never silent nil-expectation).
func TestScheduleUpdateTool(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	tool := NewScheduleUpdateTool(sched)

	params := tool.Parameters()
	for _, p := range []string{"job_id", "name", "schedule", "timing", "enabled", "prompt", "command", "working_dir", "target_kind", "target_session_id", "floor_seconds", "expected_updated_at"} {
		if _, ok := params.Properties[p]; !ok {
			t.Errorf("expected a %q property in schedule_update Parameters()", p)
		}
	}
	if len(params.Required) != 1 || params.Required[0] != "job_id" {
		t.Errorf("expected only job_id required, got %v", params.Required)
	}

	ctx := context.Background()

	// Nil scheduler => the family's errSchedulerNotAvailable envelope.
	nilTool := NewScheduleUpdateTool(nil)
	res, err := nilTool.Execute(ctx, map[string]any{"job_id": "x"})
	if err != nil {
		t.Fatalf("nil-sched Execute: %v", err)
	}
	if r := res.(ScheduleUpdateResult); r.Success || r.Error != errSchedulerNotAvailable {
		t.Errorf("nil-sched: got %+v", r)
	}

	// Missing job_id.
	res, _ = tool.Execute(ctx, map[string]any{"name": "n"})
	if r := res.(ScheduleUpdateResult); r.Success || r.Error != errJobIDRequired {
		t.Errorf("missing job_id: got %+v", r)
	}

	// Unknown id => job-not-found error string, no panic.
	res, _ = tool.Execute(ctx, map[string]any{"job_id": "missing", "name": "n"})
	if r := res.(ScheduleUpdateResult); r.Success || !contains(r.Error, "job not found") {
		t.Errorf("unknown id: got %+v", r)
	}

	// Create a job to update.
	create := NewScheduleCreateTool(sched)
	cres, err := create.Execute(ctx, map[string]any{
		"name": "upd", "job_type": "agent", "prompt": "p", "schedule": "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	created := cres.(ScheduleCreateResult)
	if !created.Success {
		t.Fatalf("create failed: %q", created.Error)
	}

	// Valid patch => success envelope with the get-shape job.
	res, err = tool.Execute(ctx, map[string]any{"job_id": created.JobID, "name": "renamed"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	r := res.(ScheduleUpdateResult)
	if !r.Success || r.Job == nil {
		t.Fatalf("valid patch: got %+v", r)
	}
	if r.Job.ID != created.JobID || r.Job.Name != "renamed" || r.Job.Type != "agent" {
		t.Fatalf("job payload wrong: %+v", r.Job)
	}

	// XOR rejection at tool level (UpdateJob ErrInvalidRule surfaces it).
	res, _ = tool.Execute(ctx, map[string]any{
		"job_id": created.JobID, "schedule": "0 8 * * *", "timing": "daily 08:00:00 UTC",
	})
	if rr := res.(ScheduleUpdateResult); rr.Success || !contains(rr.Error, "mutually exclusive") {
		t.Errorf("XOR: got %+v", rr)
	}

	// Unparsable expected_updated_at => visible error, NOT silent proceed.
	before := mustStoreName(t, sched, created.JobID)
	res, _ = tool.Execute(ctx, map[string]any{
		"job_id": created.JobID, "name": "nope", "expected_updated_at": "not-a-timestamp",
	})
	if rr := res.(ScheduleUpdateResult); rr.Success || !contains(rr.Error, "expected_updated_at") {
		t.Errorf("bad RFC3339: got %+v", rr)
	}
	if mustStoreName(t, sched, created.JobID) != before {
		t.Error("rejected update must not mutate the row")
	}

	// Stale expectation => verbatim schedule_conflict token.
	stale := "2000-01-01T00:00:00Z"
	res, _ = tool.Execute(ctx, map[string]any{
		"job_id": created.JobID, "name": "loser", "expected_updated_at": stale,
	})
	if rr := res.(ScheduleUpdateResult); rr.Success || rr.Error != "schedule_conflict" {
		t.Errorf("conflict token: got %+v, want error exactly %q", rr, "schedule_conflict")
	}

	// Matching expectation through the tool: chain the revision the tool
	// echoes back (full precision — Store.Update stamps sub-second
	// accuracy, so an RFC3339-truncated re-serialization would mismatch).
	res, _ = tool.Execute(ctx, map[string]any{"job_id": created.JobID, "name": "rev1"})
	rr := res.(ScheduleUpdateResult)
	if !rr.Success || rr.UpdatedAt == nil {
		t.Fatalf("baseline edit: %+v", rr)
	}
	rev := *rr.UpdatedAt
	res, _ = tool.Execute(ctx, map[string]any{"job_id": created.JobID, "name": "rev2", "expected_updated_at": rev})
	if rr := res.(ScheduleUpdateResult); !rr.Success {
		t.Errorf("matching expectation: got %+v", rr)
	}

	// enabled=false => pause semantics visible in the job envelope.
	res, _ = tool.Execute(ctx, map[string]any{"job_id": created.JobID, "enabled": false})
	if rr := res.(ScheduleUpdateResult); !rr.Success || rr.Job == nil || rr.Job.Enabled {
		t.Errorf("pause via patch: got %+v", rr)
	}
}

// TestScheduleCreateToolTargetParams covers master A1 R6: schedule_create
// gains target_kind/target_session_id/workspace_cwd, builds cfg.Target, and
// validates through ValidateJobConfig (agent-only + session-id rules).
func TestScheduleCreateToolTargetParams(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	tool := NewScheduleCreateTool(sched)
	ctx := context.Background()

	params := tool.Parameters()
	for _, p := range []string{"target_kind", "target_session_id", "workspace_cwd"} {
		if _, ok := params.Properties[p]; !ok {
			t.Errorf("expected a %q property in schedule_create Parameters()", p)
		}
	}
	if tk, ok := params.Properties["target_kind"]; !ok || len(tk.Enum) != 3 {
		t.Errorf("target_kind must be a 3-value enum, got %+v", tk)
	}

	// Agent job with a session target persists Target (C1).
	res, err := tool.Execute(ctx, map[string]any{
		"name": "tgt", "job_type": "agent", "prompt": "p",
		"timing": "daily 08:00:00 UTC", "target_kind": "session", "target_session_id": "sess-7",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	created := res.(ScheduleCreateResult)
	if !created.Success {
		t.Fatalf("agent+session target: %q", created.Error)
	}
	cfg, _ := sched.Store().Get(created.JobID)
	if cfg.Target == nil || cfg.Target.Kind != "session" || cfg.Target.SessionID != "sess-7" {
		t.Fatalf("target not persisted: %+v", cfg.Target)
	}

	// new_once with a workspace cwd hint.
	res, _ = tool.Execute(ctx, map[string]any{
		"name": "mint", "job_type": "agent", "prompt": "p",
		"timing": "daily 08:00:00 UTC", "target_kind": "new_once", "workspace_cwd": "/tmp/mint",
	})
	created = res.(ScheduleCreateResult)
	if !created.Success {
		t.Fatalf("agent+new_once target: %q", created.Error)
	}
	cfg, _ = sched.Store().Get(created.JobID)
	if cfg.Target == nil || cfg.Target.Kind != "new_once" || cfg.Target.WorkspaceCwd != "/tmp/mint" {
		t.Fatalf("new_once target not persisted: %+v", cfg.Target)
	}

	// Agent-only rule: shell job + target is refused by ValidateJobConfig.
	res, _ = tool.Execute(ctx, map[string]any{
		"name": "bad", "job_type": "shell", "command": "echo hi",
		"schedule": "0 9 * * *", "target_kind": "session", "target_session_id": "sess-7",
	})
	if r := res.(ScheduleCreateResult); r.Success || !contains(r.Error, "only valid for agent") {
		t.Errorf("shell+target must be rejected: %+v", r)
	}

	// session kind without a session id is refused.
	res, _ = tool.Execute(ctx, map[string]any{
		"name": "sid", "job_type": "agent", "prompt": "p",
		"timing": "daily 08:00:00 UTC", "target_kind": "session",
	})
	if r := res.(ScheduleCreateResult); r.Success || !contains(r.Error, "session id") {
		t.Errorf("session target without id must be rejected: %+v", r)
	}

	// Unknown target kind is refused.
	res, _ = tool.Execute(ctx, map[string]any{
		"name": "kind", "job_type": "agent", "prompt": "p",
		"timing": "daily 08:00:00 UTC", "target_kind": "bogus",
	})
	if r := res.(ScheduleCreateResult); r.Success || !contains(r.Error, "unknown schedule target kind") {
		t.Errorf("unknown target kind must be rejected: %+v", r)
	}
}

func mustStoreName(t *testing.T, sched *scheduler.Scheduler, id string) string {
	t.Helper()
	cfg, ok := sched.Store().Get(id)
	if !ok {
		t.Fatalf("job %s missing", id)
	}
	return cfg.Name
}
