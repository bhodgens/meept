package services

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// logCaptureHandler is a minimal slog.Handler that records emitted records so
// tests can assert on warnings (this package has no shared log-capture helper).
type logCaptureHandler struct {
	mu      sync.Mutex
	records []capturedLogRecord
}

type capturedLogRecord struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

func (h *logCaptureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *logCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	rec := capturedLogRecord{level: r.Level, msg: r.Message, attrs: map[string]any{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, rec)
	h.mu.Unlock()
	return nil
}

func (h *logCaptureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *logCaptureHandler) WithGroup(string) slog.Handler { return h }

func (h *logCaptureHandler) snapshot() []capturedLogRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]capturedLogRecord, len(h.records))
	copy(out, h.records)
	return out
}

// IC2 (tasks-visualization-fidelity): the HTTP task list path
// (services.TaskService.List) carries plan_id/plan_name resolved via goal_id
// in ONE batched lookup, matching the RPC task.list_extended join.
func TestTaskService_ListPlanJoin(t *testing.T) {
	ctx := context.Background()
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), nil, nil)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := reg.Close(); cerr != nil {
			t.Errorf("close registry: %v", cerr)
		}
	})

	bound, err := reg.Create(ctx, "bound task", "has goal")
	if err != nil {
		t.Fatalf("create bound: %v", err)
	}
	if err := reg.SetGoalID(ctx, bound.ID, "goal-1"); err != nil {
		t.Fatalf("SetGoalID: %v", err)
	}
	if _, err := reg.Create(ctx, "unbound task", "no goal"); err != nil {
		t.Fatalf("create unbound: %v", err)
	}

	svc := NewTaskService(reg)
	calls := 0
	svc.SetPlanLister(func(context.Context) ([]task.PlanSummary, error) {
		calls++
		return []task.PlanSummary{{ID: "plan-1", GoalID: "goal-1", Title: "Plan One"}}, nil
	})

	rows, err := svc.List(ctx, TaskListRequest{Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if calls != 1 {
		t.Errorf("plan lister calls = %d, want 1 batched lookup for %d rows", calls, len(rows))
	}
	var foundBound bool
	for _, r := range rows {
		if r.ID == bound.ID {
			foundBound = true
			if r.PlanID != "plan-1" || r.PlanName != "Plan One" {
				t.Errorf("bound row plan fields = {%q, %q}, want {plan-1, Plan One}", r.PlanID, r.PlanName)
			}
		} else if r.PlanID != "" || r.PlanName != "" {
			t.Errorf("unbound row %s plan fields = {%q, %q}, want empty", r.ID, r.PlanID, r.PlanName)
		}
	}
	if !foundBound {
		t.Fatalf("bound task %s missing from list", bound.ID)
	}

	// Session-scoped list branch enriches the same way.
	if err := reg.LinkSession(ctx, bound.ID, "sess-1"); err != nil {
		t.Fatalf("LinkSession: %v", err)
	}
	calls = 0
	sessRows, err := svc.List(ctx, TaskListRequest{Limit: 10, SessionID: "sess-1"})
	if err != nil {
		t.Fatalf("List session-scoped: %v", err)
	}
	if calls != 1 {
		t.Errorf("session-scoped plan lister calls = %d, want 1", calls)
	}
	if len(sessRows) != 1 || sessRows[0].PlanID != "plan-1" || sessRows[0].PlanName != "Plan One" {
		t.Errorf("session-scoped rows = %+v, want plan-1/Plan One", sessRows)
	}

	// A lister failure leaves plan fields empty and never fails the list.
	svc.SetPlanLister(func(context.Context) ([]task.PlanSummary, error) {
		return nil, errors.New("plan store down")
	})
	rows, err = svc.List(ctx, TaskListRequest{Limit: 10})
	if err != nil {
		t.Fatalf("List with failing lister: %v", err)
	}
	for _, r := range rows {
		if r.PlanID != "" || r.PlanName != "" {
			t.Errorf("failing lister row %s carries plan fields {%q, %q}", r.ID, r.PlanID, r.PlanName)
		}
	}
}

// DM-8 (#468): the HTTP task list path logs a Warn when the IC2 plan lister
// fails, matching the RPC task.list_extended path, and the list still succeeds
// with plan fields empty.
func TestTaskService_ListPlanListerFailureWarns(t *testing.T) {
	ctx := context.Background()
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), nil, nil)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := reg.Close(); cerr != nil {
			t.Errorf("close registry: %v", cerr)
		}
	})
	if _, err := reg.Create(ctx, "some task", "desc"); err != nil {
		t.Fatalf("create task: %v", err)
	}

	capture := &logCaptureHandler{}
	svc := NewTaskService(reg)
	svc.SetLogger(slog.New(capture))
	listerErr := errors.New("plan store down")
	svc.SetPlanLister(func(context.Context) ([]task.PlanSummary, error) {
		return nil, listerErr
	})

	rows, err := svc.List(ctx, TaskListRequest{Limit: 10})
	if err != nil {
		t.Fatalf("List with failing lister: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].PlanID != "" || rows[0].PlanName != "" {
		t.Errorf("row plan fields = {%q, %q}, want empty on lister failure", rows[0].PlanID, rows[0].PlanName)
	}

	recs := capture.snapshot()
	if len(recs) != 1 {
		t.Fatalf("log records = %d, want exactly 1 warning on lister failure", len(recs))
	}
	if recs[0].level != slog.LevelWarn {
		t.Errorf("log level = %v, want WARN", recs[0].level)
	}
	if recs[0].msg != "task list plan lookup failed" {
		t.Errorf("log message = %q, want %q", recs[0].msg, "task list plan lookup failed")
	}
	gotErr, ok := recs[0].attrs["error"].(error)
	if !ok || !errors.Is(gotErr, listerErr) {
		t.Errorf("log error attr = %v, want the lister error", recs[0].attrs["error"])
	}
}
