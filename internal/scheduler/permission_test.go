package scheduler

// C6 unattended-posture plumbing pins (leaf 03-unattended-perms/01): the
// JobConfig.Permission enum validation, the posture constants, and the
// deliver() payload stamp with its D2 byte-identity guard (unset/full
// posture => the payload map is exactly today's shape, no extra keys).

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
)

func permissionJobFixture(p string) JobConfig {
	return JobConfig{
		ID:          "j-perm",
		Name:        "perm",
		Type:        JobTypeAgent,
		Schedule:    "* * * * *",
		Enabled:     true,
		CreatedAt:   time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
		Permission:  p,
		AgentConfig: &AgentJobConfig{Prompt: "p"},
	}
}

// T1: ValidateJobConfig accepts exactly {"", full, workspace-write,
// read-only} and rejects anything else with the contracted error text.
func TestValidateJobConfig_PermissionEnum(t *testing.T) {
	for _, ok := range []string{"", PermissionFull, PermissionWorkspaceWrite, PermissionReadOnly} {
		if err := ValidateJobConfig(permissionJobFixture(ok)); err != nil {
			t.Errorf("permission %q rejected: %v", ok, err)
		}
	}
	err := ValidateJobConfig(permissionJobFixture("sudo-mode"))
	if err == nil || !strings.Contains(err.Error(), `invalid permission posture "sudo-mode"`) {
		t.Fatalf("bad posture accepted/misreported: %v", err)
	}
	// Posture is type-independent: shell/reminder rows persist it too
	// (master A1 R14), validation fires on all.
	shell := permissionJobFixture("nope")
	shell.Type = JobTypeShell
	shell.ShellConfig = &ShellJobConfig{Command: "echo hi"}
	shell.AgentConfig = nil
	if err := ValidateJobConfig(shell); err == nil ||
		!strings.Contains(err.Error(), `invalid permission posture "nope"`) {
		t.Errorf("shell posture not validated: %v", err)
	}
}

// Posture consts + payload key match the frozen wire contract.
func TestPermissionConstants(t *testing.T) {
	if PermissionFull != "full" || PermissionWorkspaceWrite != "workspace-write" ||
		PermissionReadOnly != "read-only" || SchedulerKeyPermission != "permission" {
		t.Fatalf("posture constants drifted: %q %q %q %q",
			PermissionFull, PermissionWorkspaceWrite, PermissionReadOnly, SchedulerKeyPermission)
	}
}

// JobConfig.Permission JSON contract: omitempty (legacy rows byte-identical)
// + snake-free plain key.
func TestJobConfig_PermissionJSON(t *testing.T) {
	cfg := permissionJobFixture("")
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "permission") {
		t.Errorf("empty permission must be omitted, got %s", out)
	}
	cfg2 := permissionJobFixture(PermissionReadOnly)
	out2, err := json.Marshal(cfg2)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out2), `"permission":"read-only"`) {
		t.Errorf("permission wire key lost: %s", out2)
	}
	var back JobConfig
	if err := json.Unmarshal(out2, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Permission != PermissionReadOnly {
		t.Fatalf("round-trip permission = %q", back.Permission)
	}
}

// T3: deliver() payload stamp. read-only adds "permission";
// workspace-write additionally adds "session_root" when the agent config
// carries one; an UNSTAMPED (never declared) permission adds NOTHING (D2
// byte-identity against the frozen legacy map), while an EXPLICIT "full"
// rides the wire (bughunt C-03) so the handler can keep the
// [scheduler] default_permission knob off a declared-unrestricted job.
func TestAgentJobDeliver_PermissionPayload(t *testing.T) {
	legacyPayload := map[string]any{
		"message":  "p",
		"prompt":   "p",
		"source":   "scheduler",
		"job_id":   "j-perm",
		"job_name": "perm",
		"turn_id":  "turn-pin",
	}

	deliverPayload := func(t *testing.T, cfg JobConfig) map[string]any {
		t.Helper()
		msgBus := bus.New(nil, nil)
		sub := msgBus.Subscribe("perm-deliver", "chat.request")
		defer msgBus.Unsubscribe(sub)
		aj, err := NewAgentJob(cfg, msgBus)
		if err != nil {
			t.Fatalf("NewAgentJob: %v", err)
		}
		if err := aj.deliver(context.Background(), "turn-pin"); err != nil {
			t.Fatalf("deliver: %v", err)
		}
		return recvPayload(t, sub)
	}

	// D2: Permission unset => the map equals the frozen legacy snapshot.
	got := deliverPayload(t, permissionJobFixture(""))
	if !reflect.DeepEqual(got, legacyPayload) {
		t.Fatalf("unset posture payload changed: got %v want %v", got, legacyPayload)
	}
	// C-03: an EXPLICIT "full" is a DECLARATION and must reach the wire —
	// otherwise the handler cannot tell it from "never declared" and the
	// [scheduler] default_permission knob silently tightens it. It carries
	// no session_root (that key is workspace-write only).
	got = deliverPayload(t, permissionJobFixture(PermissionFull))
	if got["permission"] != PermissionFull {
		t.Fatalf("explicit full posture not stamped: %v", got)
	}
	if _, ok := got["session_root"]; ok {
		t.Errorf("session_root must not ride a full delivery: %v", got)
	}
	delete(got, "permission")
	if !reflect.DeepEqual(got, legacyPayload) {
		t.Fatalf("full payload gained unexpected keys: %v", got)
	}
	// read-only: permission stamped, no session_root.
	cfg := permissionJobFixture(PermissionReadOnly)
	cfg.AgentConfig.SessionRoot = "/srv/creator-root"
	got = deliverPayload(t, cfg)
	if got["permission"] != PermissionReadOnly {
		t.Fatalf("read-only payload permission = %v", got["permission"])
	}
	if _, ok := got["session_root"]; ok {
		t.Errorf("session_root must not ride a read-only delivery: %v", got)
	}
	delete(got, "permission")
	if !reflect.DeepEqual(got, legacyPayload) {
		t.Fatalf("read-only payload gained unexpected keys: %v", got)
	}
	// workspace-write with a non-empty root: permission + session_root.
	cfg = permissionJobFixture(PermissionWorkspaceWrite)
	cfg.AgentConfig.SessionRoot = "/srv/creator-root"
	got = deliverPayload(t, cfg)
	if got["permission"] != PermissionWorkspaceWrite || got["session_root"] != "/srv/creator-root" {
		t.Fatalf("workspace-write payload = %v", got)
	}
	// workspace-write WITHOUT a root: permission only (root may be empty).
	cfg = permissionJobFixture(PermissionWorkspaceWrite)
	got = deliverPayload(t, cfg)
	if got["permission"] != PermissionWorkspaceWrite {
		t.Fatalf("workspace-write payload permission = %v", got["permission"])
	}
	if _, ok := got["session_root"]; ok {
		t.Errorf("empty root must not stamp session_root: %v", got)
	}
}

// AgentJobConfig.SessionRoot JSON contract (omitempty + snake_case key).
func TestAgentJobConfig_SessionRootJSON(t *testing.T) {
	raw := `{"prompt":"p","session_root":"/srv/root"}`
	var ac AgentJobConfig
	if err := json.Unmarshal([]byte(raw), &ac); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if ac.SessionRoot != "/srv/root" {
		t.Fatalf("session_root = %q", ac.SessionRoot)
	}
	out, err := json.Marshal(AgentJobConfig{Prompt: "p"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "session_root") {
		t.Errorf("empty session_root must be omitted: %s", out)
	}
}
