package builtin

// Owner ruling 3b stamping pins (2026-11-27): schedule_create and
// cron_create persist the CREATOR's session working directory into
// ShellJobConfig.SessionRoot at creation time — the same context-injected
// root the creation-time fence arm judges (06fb3b657's details
// ["working_dir"] path resolves from the SAME tools.WorkingDirFromContext
// source). The daemon's JobDependencies.FenceFactory arms the execution-time
// fence from this persisted root (F15 handoff), so the pin pair here closes
// the loop: no stamp → nothing for the factory to arm.
//
// Non-vacuity: the pins read the job row back through the REAL scheduler
// store. On a tree without the stamp, the SessionRoot assertion fails with
// an empty field; the no-session control proves absence stays empty (legacy
// posture byte-identical).

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
)

// TestScheduleCreateStampsCreatorSessionRoot: a shell job created from a
// session-bound context carries the creator's working directory in the
// persisted row.
func TestScheduleCreateStampsCreatorSessionRoot(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	tool := NewScheduleCreateTool(sched)

	creatorRoot := "/tmp/r3b-creator-root-schedule"
	ctx := tools.ContextWithWorkingDir(context.Background(), creatorRoot)
	result, err := tool.Execute(ctx, map[string]any{
		"name":     "r3b stamped",
		"job_type": "shell",
		"command":  "echo hi",
		"schedule": "@yearly",
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	createResult := result.(ScheduleCreateResult)
	if !createResult.Success {
		t.Fatalf("expected success, got error %q", createResult.Error)
	}

	cfg, ok := sched.Store().Get(createResult.JobID)
	if !ok {
		t.Fatalf("job %s not found in the scheduler store", createResult.JobID)
	}
	if cfg.ShellConfig == nil {
		t.Fatal("shell job persisted without ShellConfig")
	}
	if cfg.ShellConfig.SessionRoot != creatorRoot {
		t.Fatalf("STAMPING: persisted SessionRoot = %q; want the creator's session root %q", cfg.ShellConfig.SessionRoot, creatorRoot)
	}
}

// TestCronCreateStampsCreatorSessionRoot: same pin for cron_create (no
// working_dir schema key — the injected turn dir IS the root).
func TestCronCreateStampsCreatorSessionRoot(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	tool := NewCronCreateTool(sched)

	creatorRoot := "/tmp/r3b-creator-root-cron"
	ctx := tools.ContextWithWorkingDir(context.Background(), creatorRoot)
	result, err := tool.Execute(ctx, map[string]any{
		"name":     "r3b cron stamped",
		"interval": "hourly",
		"job_type": "shell",
		"command":  "echo hi",
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	cronResult := result.(CronCreateResult)
	if !cronResult.Success {
		t.Fatalf("expected success, got error %q", cronResult.Error)
	}

	cfg, ok := sched.Store().Get(cronResult.JobID)
	if !ok {
		t.Fatalf("job %s not found in the scheduler store", cronResult.JobID)
	}
	if cfg.ShellConfig == nil {
		t.Fatal("shell job persisted without ShellConfig")
	}
	if cfg.ShellConfig.SessionRoot != creatorRoot {
		t.Fatalf("STAMPING: persisted SessionRoot = %q; want the creator's session root %q", cfg.ShellConfig.SessionRoot, creatorRoot)
	}
}

// TestSchedulerToolStampingAbsentSessionStaysLegacy: without a
// session-bound context (sessionless caller), SessionRoot stays empty —
// the legacy unfenced posture byte-identical.
func TestSchedulerToolStampingAbsentSessionStaysLegacy(t *testing.T) {
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	ctx := context.Background() // no working-dir injection

	sResult, err := NewScheduleCreateTool(sched).Execute(ctx, map[string]any{
		"name": "no session", "job_type": "shell", "command": "echo hi", "schedule": "@yearly",
	})
	if err != nil {
		t.Fatalf("schedule_create failed: %v", err)
	}
	sr := sResult.(ScheduleCreateResult)
	if !sr.Success {
		t.Fatalf("schedule_create error: %q", sr.Error)
	}
	cfg, ok := sched.Store().Get(sr.JobID)
	if !ok || cfg.ShellConfig == nil {
		t.Fatal("schedule_create row missing")
	}
	if cfg.ShellConfig.SessionRoot != "" {
		t.Fatalf("sessionless schedule_create stamped %q; want empty (legacy posture)", cfg.ShellConfig.SessionRoot)
	}

	cResult, err := NewCronCreateTool(sched).Execute(ctx, map[string]any{
		"name": "no session cron", "interval": "hourly", "job_type": "shell", "command": "echo hi",
	})
	if err != nil {
		t.Fatalf("cron_create failed: %v", err)
	}
	cr := cResult.(CronCreateResult)
	if !cr.Success {
		t.Fatalf("cron_create error: %q", cr.Error)
	}
	ccfg, ok := sched.Store().Get(cr.JobID)
	if !ok || ccfg.ShellConfig == nil {
		t.Fatal("cron_create row missing")
	}
	if ccfg.ShellConfig.SessionRoot != "" {
		t.Fatalf("sessionless cron_create stamped %q; want empty (legacy posture)", ccfg.ShellConfig.SessionRoot)
	}
}
