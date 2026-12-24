package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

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
	for _, p := range []string{"job_id", "name", "schedule", "timing", "enabled", "prompt", "command", "working_dir", "target_kind", "target_session_id", "floor_seconds", "permission", "expected_updated_at"} {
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

// mustStoreListJobID returns the single job row the store holds (every
// schedule_history pin seeds exactly one).
func mustStoreListJobID(t *testing.T, sched *scheduler.Scheduler) string {
	t.Helper()
	rows := sched.Store().List()
	if len(rows) != 1 {
		t.Fatalf("store holds %d rows, want 1", len(rows))
	}
	return rows[0].ID
}

// ---------------------------------------------------------------------------
// schedule_history (leaf 02-manage-surface/02): newest-first paging over a
// job's persisted delivery receipts, read-only, Store-only.
// ---------------------------------------------------------------------------

// seedHistoryJob adds an agent job to the scheduler and writes N delivery
// receipts (message ids m1..mN, chronologically ascending — the store
// order Appendix pins) straight onto the persisted row via the store.
func seedHistoryJob(t *testing.T, sched *scheduler.Scheduler, jobID string, n int, pruned bool) {
	t.Helper()
	res, err := NewScheduleCreateTool(sched).Execute(context.Background(), map[string]any{
		"name": "history host", "job_type": "reminder", "message": "hi",
		"timing": "daily 08:00:00 UTC",
	})
	if err != nil {
		t.Fatalf("seed create: %v", err)
	}
	created := res.(ScheduleCreateResult)
	if !created.Success {
		t.Fatalf("seed create failed: %s", created.Error)
	}
	if jobID != "" && jobID != created.JobID {
		t.Fatalf("seeded job id %s, want %s", created.JobID, jobID)
	}
	hist := scheduler.NewDeliveryHistory()
	// Recent timestamps: Append enforces the 30-day retention prune, so
	// epoch-shaped times would be evicted on seeding (the age lane belongs
	// to scheduler's own tests; these pins page a live-shaped history).
	base := time.Now().UTC().Add(-time.Hour)
	for i := 1; i <= n; i++ {
		hist.Append(scheduler.ScheduleDeliveryReceipt{
			ScheduleID:      created.JobID,
			ScheduledAt:     base.Add(time.Duration(i) * time.Minute),
			MessageID:       fmt.Sprintf("m%d", i),
			TargetSessionID: fmt.Sprintf("sess-%d", i),
			Status:          scheduler.DeliveryDelivered,
			DeliveredAt:     base.Add(time.Duration(i)*time.Minute + 5*time.Second),
		})
	}
	if pruned {
		hist.EarlierRecordsPruned = true
	}
	cfg, ok := sched.Store().Get(created.JobID)
	if !ok {
		t.Fatalf("seeded row missing from store")
	}
	cfg.DeliveryHistory = hist
	if err := sched.Store().UpdateBookkeeping(cfg); err != nil {
		t.Fatalf("seed history write: %v", err)
	}
}

func historyPage(t *testing.T, tool *ScheduleHistoryTool, args map[string]any) ScheduleHistoryResult {
	t.Helper()
	res, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("schedule_history execute: %v", err)
	}
	out, ok := res.(ScheduleHistoryResult)
	if !ok {
		t.Fatalf("result type %T, want ScheduleHistoryResult", res)
	}
	return out
}

// TestScheduleHistory_NewestFirstTailPaging is the anti-brief pin (doc T1):
// Records are stored chronologically ASCENDING (receipts.go Append), so
// page 1 must be the slice TAIL walked backwards: 30 records + default
// limit returns r30..r11, then the before cursor continues oldest-side.
func TestScheduleHistory_NewestFirstTailPaging(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	seedHistoryJob(t, sched, "", 30, false)
	jobID := mustStoreListJobID(t, sched)
	tool := NewScheduleHistoryTool(sched)

	page := historyPage(t, tool, map[string]any{"job_id": jobID})
	if !page.Success {
		t.Fatalf("page 1: %s", page.Error)
	}
	if len(page.Deliveries) != 20 {
		t.Fatalf("page 1 len = %d, want 20 (default limit)", len(page.Deliveries))
	}
	if page.Deliveries[0].MessageID != "m30" || page.Deliveries[19].MessageID != "m11" {
		t.Errorf("page 1 window = %s..%s, want m30..m11 (tail-walk newest-first)",
			page.Deliveries[0].MessageID, page.Deliveries[19].MessageID)
	}
	if page.NextBefore != "m11" {
		t.Errorf("next_before = %q, want m11 (oldest id on the page)", page.NextBefore)
	}
	if page.EarlierRecordsUnavailable {
		t.Error("earlier_records_unavailable = true, want false (nothing pruned)")
	}
	// Wire tags: the first delivery carries every contract key with an
	// RFC3339 time.
	raw, err := json.Marshal(page.Deliveries[0])
	if err != nil {
		t.Fatalf("marshal delivery: %v", err)
	}
	var dto map[string]any
	json.Unmarshal(raw, &dto)
	for _, key := range []string{"scheduled_at", "occurrence_at", "delivered_at", "message_id", "target_session_id", "status", "recovery_note", "prompt"} {
		if _, ok := dto[key]; !ok {
			t.Errorf("delivery JSON missing contract key %q: %s", key, raw)
		}
	}
	if s := fmt.Sprint(dto["scheduled_at"]); s == "" {
		t.Errorf("scheduled_at = %v, want a non-empty RFC3339 stamp", dto["scheduled_at"])
	} else if _, err := time.Parse(time.RFC3339, s); err != nil {
		t.Errorf("scheduled_at %q is not RFC3339: %v", s, err)
	}
	// Zero receipt time -> empty string (OccurrenceAt is never seeded).
	if dto["occurrence_at"] != "" {
		t.Errorf("occurrence_at = %v, want \"\" for a zero receipt time", dto["occurrence_at"])
	}

	// Second page via the exclusive before cursor: m10..m1.
	page2 := historyPage(t, tool, map[string]any{"job_id": jobID, "before": "m11"})
	if !page2.Success {
		t.Fatalf("page 2: %s", page2.Error)
	}
	if len(page2.Deliveries) != 10 || page2.Deliveries[0].MessageID != "m10" || page2.Deliveries[9].MessageID != "m1" {
		ids := make([]string, len(page2.Deliveries))
		for i, d := range page2.Deliveries {
			ids[i] = d.MessageID
		}
		t.Fatalf("page 2 = %v, want m10..m1", ids)
	}
	if page2.NextBefore != "" {
		t.Errorf("final page next_before = %q, want empty", page2.NextBefore)
	}
}

// TestScheduleHistory_LimitClamp pins silent clamping to [1,100] and the
// unknown-cursor choice (start at tail, no error — documented deviation).
func TestScheduleHistory_LimitClamp(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	seedHistoryJob(t, sched, "", 5, false)
	jobID := mustStoreListJobID(t, sched)
	tool := NewScheduleHistoryTool(sched)

	page := historyPage(t, tool, map[string]any{"job_id": jobID, "limit": float64(101)})
	if len(page.Deliveries) != 5 {
		t.Errorf("limit 101 over 5 records = %d rows, want 5 (clamped, all delivered)", len(page.Deliveries))
	}
	page = historyPage(t, tool, map[string]any{"job_id": jobID, "limit": float64(-3)})
	// Non-positive limit = the default page (the HTTP route's posture,
	// mirrored so GUI/CLI/tool agree).
	if len(page.Deliveries) != 5 {
		t.Errorf("limit -3 = %d rows, want 5 (default page)", len(page.Deliveries))
	}
	page = historyPage(t, tool, map[string]any{"job_id": jobID, "limit": float64(0)})
	// 0 = default page size (20); the job only has 5 records.
	if len(page.Deliveries) != 5 {
		t.Errorf("limit 0 = %d rows, want 5 (default page covers all)", len(page.Deliveries))
	}
	// Unknown cursor: documented choice = page from the tail, no error.
	page = historyPage(t, tool, map[string]any{"job_id": jobID, "before": "nope"})
	if !page.Success {
		t.Errorf("unknown cursor errored: %s", page.Error)
	}
	if len(page.Deliveries) != 5 || page.Deliveries[0].MessageID != "m5" {
		t.Errorf("unknown cursor window = %d rows head %v, want 5 rows from m5", len(page.Deliveries), page.Deliveries[0].MessageID)
	}
}

// TestScheduleHistory_EmptyAndMissing pins the boundary shapes: nil
// history = success with empty (non-nil) deliveries; unknown job =
// visible not_found, no activation attempt.
func TestScheduleHistory_EmptyAndMissing(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	seedHistoryJob(t, sched, "", 0, false)
	jobID := mustStoreListJobID(t, sched)
	tool := NewScheduleHistoryTool(sched)

	page := historyPage(t, tool, map[string]any{"job_id": jobID})
	if !page.Success {
		t.Fatalf("empty history errored: %s", page.Error)
	}
	if page.Deliveries == nil || len(page.Deliveries) != 0 {
		t.Errorf("deliveries = %v, want empty non-nil slice", page.Deliveries)
	}
	if page.EarlierRecordsUnavailable {
		t.Error("pruned flag set on an unpaged empty history")
	}

	missing := historyPage(t, tool, map[string]any{"job_id": "does-not-exist"})
	if missing.Success || !contains(missing.Error, "job not found: does-not-exist") {
		t.Errorf("missing job = %+v, want visible job not found", missing)
	}

	// Pruned flag forwards the store's retention bit.
	sched2, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	seedHistoryJob(t, sched2, "", 3, true)
	page = historyPage(t, NewScheduleHistoryTool(sched2), map[string]any{"job_id": mustStoreListJobID(t, sched2)})
	if !page.EarlierRecordsUnavailable {
		t.Error("earlier_records_unavailable = false, want true (pruned history)")
	}
}

// TestScheduleHistory_ReadOnlyContract pins the read posture and the nil
// scheduler guard.
func TestScheduleHistory_ReadOnlyContract(t *testing.T) {
	tool := NewScheduleHistoryTool(nil)
	if !tool.IsReadOnly(nil) || !tool.IsConcurrencySafe(nil) {
		t.Error("schedule_history must be read-only + concurrency-safe")
	}
	if tool.Category() != "scheduling" || tool.Name() != "schedule_history" {
		t.Errorf("identity = %s/%s", tool.Name(), tool.Category())
	}
	res := historyPage(t, tool, map[string]any{"job_id": "x"})
	if res.Success || res.Error != errSchedulerNotAvailable {
		t.Errorf("nil scheduler = %+v, want %q", res, errSchedulerNotAvailable)
	}
	res = historyPage(t, NewScheduleHistoryTool(&scheduler.Scheduler{}), map[string]any{})
	if res.Success || res.Error != errJobIDRequired {
		t.Errorf("missing job_id = %+v, want %q", res, errJobIDRequired)
	}
}
