package security

import (
	"strings"
	"testing"
)

// RG-12-alias pins (regression review R7): the fence stage's job arms
// (job_start, and the task_write schedule_create/cron_create arm) read
// ONLY details["working_dir"] — but the H2 shell arm also reads the
// legacy "workdir" alias (permissions.go shell_execute). An alias-only
// job_start slipped the path check while the job actually ran in that
// directory: the fence judged "." (Abs'd against the session dir) and
// the out-of-root alias dir passed unchecked. The arms now mirror the
// shell arm's dual-key shape: working_dir first, "workdir" as the
// legacy alias fallback.
//
// Failing revert: delete the `workdir` fallback in either arm — the
// alias-only deny leaks through as an allow.

// TestFenceStage_JobStart_WorkdirAliasDenied: an alias-only job_start
// whose "workdir" sits outside the fence must be DENIED (pre-fix it
// passed — the arm never read the alias).
func TestFenceStage_JobStart_WorkdirAliasDenied(t *testing.T) {
	fence := &fakeFence{denyWorkdirPrefix: "/tmp/outside", errText: "fence: command outside root"}
	pc := NewPermissionChecker(Config{})
	pc.SetFence(fence)

	got := pc.CheckPermissionForAgent("job_start", map[string]string{
		"command": "make build",
		"workdir": "/tmp/outside/repo", // legacy alias ONLY — no working_dir key
	}, "")
	if got.Allowed {
		t.Fatalf("RG-12-alias: alias-only job_start with an out-of-root workdir was ALLOWED — the job_start arm does not read the legacy alias")
	}
	if got.RuleSource != "fence" {
		t.Fatalf("RuleSource = %q, want \"fence\"", got.RuleSource)
	}
}

// TestFenceStage_JobStart_WorkdirAliasRoutedToFence: the alias value is
// what the fence judges (both surfaces), not ".".
func TestFenceStage_JobStart_WorkdirAliasRoutedToFence(t *testing.T) {
	fence := &fakeFence{}
	pc := NewPermissionChecker(Config{
		AllowedPaths: []string{"/tmp"},
	})
	pc.SetFence(fence)

	got := pc.CheckPermissionForAgent("job_start", map[string]string{
		"command": "make build",
		"workdir": "/tmp/proj-alias",
	}, "")
	if !got.Allowed {
		t.Fatalf("in-root alias-only job_start denied: %q", got.Reason)
	}
	calls := strings.Join(fence.recordedCalls(), "|")
	if !strings.Contains(calls, "path:/tmp/proj-alias:exec") {
		t.Fatalf("alias workdir not fenced as exec path; calls = %v", calls)
	}
	if !strings.Contains(calls, "cmd:make build:/tmp/proj-alias") {
		t.Fatalf("command not routed to CheckCommand with the alias workdir; calls = %v", calls)
	}
}

// TestFenceStage_ScheduleCreate_WorkdirAliasDenied: the P1 creation-time
// arm (task_write keyed on schedule_create) reads the alias too.
func TestFenceStage_ScheduleCreate_WorkdirAliasDenied(t *testing.T) {
	fence := &fakeFence{denyWorkdirPrefix: "/tmp/outside", errText: "fence: command outside root"}
	pc := NewPermissionChecker(Config{})
	pc.SetFence(fence)

	got := pc.CheckPermissionForAgent("task_write", map[string]string{
		"tool_name": "schedule_create",
		"command":   "cat /etc/hosts",
		"workdir":   "/tmp/outside/repo", // legacy alias ONLY
	}, "")
	if got.Allowed {
		t.Fatalf("RG-12-alias: alias-only schedule_create with an out-of-root workdir was ALLOWED — the task_write arm does not read the legacy alias")
	}
	if got.RuleSource != "fence" {
		t.Fatalf("RuleSource = %q, want \"fence\"", got.RuleSource)
	}
}

// TestFenceStage_PlainTaskWriteAliasUnfenced: the alias read is scoped
// to the job arms — a plain task_write (no schedule/cron tool_name)
// stays byte-identical on the legacy path.
func TestFenceStage_PlainTaskWriteAliasUnfenced(t *testing.T) {
	fence := &fakeFence{denyWorkdirPrefix: "/tmp/outside", errText: "fence: command outside root"}
	pc := NewPermissionChecker(Config{})
	pc.SetFence(fence)

	got := pc.CheckPermissionForAgent("task_write", map[string]string{
		"tool_name": "schedule_delete",
		"workdir":   "/tmp/outside/repo",
	}, "")
	if !got.Allowed {
		t.Fatalf("plain task_write with an alias workdir must stay unfenced (byte-identical legacy); denied: %q", got.Reason)
	}
	if len(fence.recordedCalls()) != 0 {
		t.Fatalf("fence consulted for a plain task_write; calls = %v", fence.recordedCalls())
	}
}
