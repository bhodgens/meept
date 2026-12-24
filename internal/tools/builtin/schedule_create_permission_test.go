package builtin

// C6 schedule_create posture pins (leaf 03-unattended-perms/01): the tool
// gains a `permission` enum param, refuses invalid values IN-RESULT
// (Success:false, never a job row), persists the posture on every job type
// (master A1 R14), and mirrors the shell-case creator-root stamp for
// AGENT jobs (AgentConfig.SessionRoot <- tools.WorkingDirFromContext(ctx)).

import (
	"context"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
)

func permissionCreateScheduler(t *testing.T) *scheduler.Scheduler {
	t.Helper()
	sched, err := scheduler.NewScheduler(config.SchedulerConfig{}, nil, scheduler.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	return sched
}

func TestScheduleCreate_PermissionParam(t *testing.T) {
	sched := permissionCreateScheduler(t)
	tool := NewScheduleCreateTool(sched)

	// Schema: the enum property exists.
	props := tool.Parameters().Properties
	perm, ok := props["permission"]
	if !ok {
		t.Fatal("schedule_create Parameters() has no 'permission' property")
	}
	want := []string{"full", "workspace-write", "read-only"}
	if strings.Join(perm.Enum, ",") != strings.Join(want, ",") {
		t.Fatalf("permission enum = %v, want %v", perm.Enum, want)
	}

	// Valid posture persists on the agent job + creator root is stamped.
	creatorRoot := "/tmp/c6-creator-root"
	ctx := tools.ContextWithWorkingDir(context.Background(), creatorRoot)
	res, err := tool.Execute(ctx, map[string]any{
		"name":       "c6 read-only",
		"job_type":   "agent",
		"prompt":     "do the thing",
		"schedule":   "@yearly",
		"permission": "read-only",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	create := res.(ScheduleCreateResult)
	if !create.Success {
		t.Fatalf("valid posture refused: %q", create.Error)
	}
	cfg, ok := sched.Store().Get(create.JobID)
	if !ok {
		t.Fatal("job not persisted")
	}
	if cfg.Permission != "read-only" {
		t.Fatalf("persisted Permission = %q, want read-only", cfg.Permission)
	}
	if cfg.AgentConfig == nil || cfg.AgentConfig.SessionRoot != creatorRoot {
		t.Fatalf("agent-case SessionRoot stamp missing: %+v", cfg.AgentConfig)
	}

	// Invalid enum value: IN-RESULT refusal with the contract error text,
	// no job row written.
	res, err = tool.Execute(ctx, map[string]any{
		"name":       "c6 bogus",
		"job_type":   "agent",
		"prompt":     "x",
		"schedule":   "@yearly",
		"permission": "sudo-mode",
	})
	if err != nil {
		t.Fatalf("Execute (invalid): %v", err)
	}
	bad := res.(ScheduleCreateResult)
	if bad.Success {
		t.Fatal("invalid posture accepted")
	}
	if !strings.Contains(bad.Error, `invalid permission posture "sudo-mode"`) {
		t.Fatalf("refusal text = %q, want the enum error", bad.Error)
	}
	if _, found := sched.Store().Get(bad.JobID); found {
		t.Fatal("invalid-posture create wrote a job row")
	}

	// Absent param: legacy posture stays "" (D2 — nothing stamped).
	res, err = tool.Execute(ctx, map[string]any{
		"name":     "c6 default",
		"job_type": "agent",
		"prompt":   "x",
		"schedule": "@yearly",
	})
	if err != nil {
		t.Fatalf("Execute (absent): %v", err)
	}
	def := res.(ScheduleCreateResult)
	if !def.Success {
		t.Fatalf("posture-less create refused: %q", def.Error)
	}
	cfg, _ = sched.Store().Get(def.JobID)
	if cfg.Permission != "" {
		t.Fatalf("absent permission persisted as %q, want \"\"", cfg.Permission)
	}

	// Shell/reminder jobs accept + persist the posture too (A1 R14).
	res, err = tool.Execute(ctx, map[string]any{
		"name":       "c6 shell",
		"job_type":   "shell",
		"command":    "echo hi",
		"schedule":   "@yearly",
		"permission": "workspace-write",
	})
	if err != nil {
		t.Fatalf("Execute (shell): %v", err)
	}
	sh := res.(ScheduleCreateResult)
	if !sh.Success {
		t.Fatalf("shell posture refused: %q", sh.Error)
	}
	cfg, _ = sched.Store().Get(sh.JobID)
	if cfg.Permission != "workspace-write" {
		t.Fatalf("shell persisted Permission = %q", cfg.Permission)
	}
}
