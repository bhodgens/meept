package scheduler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// C1 ScheduleTarget JSON contract (leaf 01-delivery-targets/01-target-kind):
// the target struct round-trips with the contracted snake_case tags, and a
// legacy row without a target loads with a nil Target (D2 augment-never-
// replace).

func TestScheduleTarget_JSONRoundTrip(t *testing.T) {
	raw := `{"id":"j1","name":"n","type":"agent","schedule":"* * * * *",` +
		`"enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0,` +
		`"target":{"kind":"new_once","session_id":"session-x","workspace_cwd":"/tmp/w","agent_preset":"scout"}}`
	var cfg JobConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.Target == nil || cfg.Target.Kind != TargetKindNewOnce ||
		cfg.Target.SessionID != "session-x" || cfg.Target.WorkspaceCwd != "/tmp/w" ||
		cfg.Target.AgentPreset != "scout" {
		t.Fatalf("target not parsed: %+v", cfg.Target)
	}
	// legacy row without target stays nil
	var legacy JobConfig
	if err := json.Unmarshal([]byte(`{"id":"j2","name":"n","type":"shell","schedule":"* * * * *","enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0}`), &legacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if legacy.Target != nil {
		t.Fatalf("legacy target must be nil, got %+v", legacy.Target)
	}

	// Re-marshal keeps the snake_case wire keys byte-stable through a
	// load/save cycle (Store persists JobConfig as JSON round-trip).
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{`"kind":"new_once"`, `"session_id":"session-x"`, `"workspace_cwd":"/tmp/w"`, `"agent_preset":"scout"`} {
		if !strings.Contains(string(out), key) {
			t.Errorf("re-marshalled row lost %s: %s", key, out)
		}
	}
	var again JobConfig
	if err := json.Unmarshal(out, &again); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	out2, err := json.Marshal(again)
	if err != nil {
		t.Fatalf("re-marshal: %v", err)
	}
	if string(out) != string(out2) {
		t.Errorf("bytes not stable: %s vs %s", out, out2)
	}
}

// R3 (master A1): JobConfig carries floor_seconds as a plain int with
// omitempty; 0 means the default floor and never appears on the wire.
func TestScheduleTarget_FloorSecondsJSON(t *testing.T) {
	raw := `{"id":"j3","name":"n","type":"agent","schedule":"* * * * *","enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0,"floor_seconds":90}`
	var cfg JobConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.FloorSeconds != 90 {
		t.Fatalf("floor_seconds = %d, want 90", cfg.FloorSeconds)
	}
	var legacy JobConfig
	if err := json.Unmarshal([]byte(`{"id":"j4","name":"n","type":"agent","schedule":"* * * * *","enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0}`), &legacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if legacy.FloorSeconds != 0 {
		t.Fatalf("legacy floor_seconds must be 0, got %d", legacy.FloorSeconds)
	}
	out, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "floor_seconds") {
		t.Errorf("zero floor_seconds must be omitted, got %s", out)
	}
}

func TestValidateJobConfig_Target(t *testing.T) {
	base := func() JobConfig {
		return JobConfig{ID: "j", Name: "n", Type: JobTypeAgent, Schedule: "* * * * *",
			AgentConfig: &AgentJobConfig{Prompt: "p"}}
	}
	cases := []struct {
		name    string
		mutate  func(*JobConfig)
		wantErr bool
	}{
		{"nil target legacy", func(*JobConfig) {}, false},
		{"empty kind legacy", func(c *JobConfig) { c.Target = &ScheduleTarget{} }, false},
		{"session with target id", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindSession, SessionID: "session-a"} }, false},
		{"session via legacy TargetSessionID", func(c *JobConfig) {
			c.AgentConfig.TargetSessionID = "session-b"
			c.Target = &ScheduleTarget{Kind: TargetKindSession}
		}, false},
		{"session without id", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindSession} }, true},
		{"new_once unpinned reserved ok", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindNewOnce} }, false},
		{"new ok", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindNew} }, false},
		{"unknown kind", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: "always"} }, true},
		{"target on reminder", func(c *JobConfig) {
			c.Type = JobTypeReminder
			c.ReminderConfig = &ReminderJobConfig{Message: "m"}
			c.Target = &ScheduleTarget{Kind: TargetKindNew}
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			tc.mutate(&cfg)
			err := ValidateJobConfig(cfg)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// Error strings are part of the contract surfaced to tool/GUI callers.
func TestValidateJobConfig_TargetErrorTexts(t *testing.T) {
	agent := func(tgt *ScheduleTarget) JobConfig {
		return JobConfig{ID: "j", Name: "n", Type: JobTypeAgent, Schedule: "* * * * *",
			AgentConfig: &AgentJobConfig{Prompt: "p"}, Target: tgt}
	}
	if err := ValidateJobConfig(agent(&ScheduleTarget{Kind: TargetKindSession})); err == nil ||
		err.Error() != "agent job with session target requires a session id" {
		t.Errorf("session-without-id error = %v", err)
	}
	if err := ValidateJobConfig(agent(&ScheduleTarget{Kind: "always"})); err == nil ||
		!strings.Contains(err.Error(), `unknown schedule target kind: always`) {
		t.Errorf("unknown kind error = %v", err)
	}
	reminder := JobConfig{ID: "j", Name: "n", Type: JobTypeReminder, Schedule: "* * * * *",
		ReminderConfig: &ReminderJobConfig{Message: "m"}, Target: &ScheduleTarget{Kind: TargetKindNew}}
	if err := ValidateJobConfig(reminder); err == nil ||
		err.Error() != "schedule target is only valid for agent jobs" {
		t.Errorf("non-agent target error = %v", err)
	}
}

// T4 (D2 guard): a Target-less JobConfig marshals without any of the new
// keys, and the bytes are stable through a load/save cycle — exactly the
// shape a pre-change row on disk has.
func TestScheduleTarget_LegacyBytesIdentical(t *testing.T) {
	cfg := JobConfig{ID: "j1", Name: "legacy", Type: JobTypeShell, Schedule: "*/5 * * * *",
		Enabled: true, CreatedAt: mustParseTime(t, "2026-12-24T00:00:00Z"),
		ShellConfig: &ShellJobConfig{Command: "ls"}}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(raw)
	for _, key := range []string{`"target"`, `"last_run_session_id"`, `"floor_ends_at"`, `"floor_seconds"`} {
		if strings.Contains(s, key) {
			t.Errorf("legacy row leaked %s: %s", key, s)
		}
	}
	// Pre-change golden: additive omitempty fields must not move a single
	// byte of a legacy row's encoding.
	const golden = `{"id":"j1","name":"legacy","type":"shell","schedule":"*/5 * * * *","enabled":true,"run_count":0,"shell_config":{"command":"ls","capture_output":false},"created_at":"2026-12-24T00:00:00Z"}`
	if s != golden {
		t.Errorf("legacy bytes changed:\n got %s\nwant %s", s, golden)
	}
	// Store round-trip: load then save produces identical bytes.
	var again JobConfig
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	raw2, err := json.Marshal(again)
	if err != nil {
		t.Fatalf("re-marshal: %v", err)
	}
	if s != string(raw2) {
		t.Errorf("round-trip bytes unstable:\n %s\n %s", s, raw2)
	}
}

func mustParseTime(t *testing.T, s string) (tm time.Time) {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time: %v", err)
	}
	return tm
}
