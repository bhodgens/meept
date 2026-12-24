package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// afterJobConfig builds an enabled shell one-shot job config of the
// TimingAfter kind with a pre-committed At (the shape ParseTiming produces;
// tests pin the parse-time commitment separately).
func afterJobConfig(id string, at time.Time, afterSeconds int) JobConfig {
	return JobConfig{
		ID:      id,
		Name:    id,
		Type:    JobTypeShell,
		Enabled: true,
		Timing:  &TimingSpec{Kind: TimingAfter, At: &at, AfterSeconds: afterSeconds},
		ShellConfig: &ShellJobConfig{
			Command: "true",
		},
	}
}

// T1: kind const + both wire maps. "after" is the contracted snake_case wire
// value; the legacy capitalized "TimingAfter" alias still loads.
func TestTimingAfterParseAndWire(t *testing.T) {
	before := time.Now().UTC()
	spec, err := ParseTiming("after 30m")
	if err != nil {
		t.Fatalf("ParseTiming: %v", err)
	}
	if spec.Kind != TimingAfter {
		t.Errorf("kind = %q", spec.Kind)
	}
	if spec.AfterSeconds != 1800 {
		t.Errorf("after_seconds = %d, want 1800", spec.AfterSeconds)
	}
	if spec.At == nil || spec.At.Before(before.Add(time.Second)) ||
		spec.At.After(before.Add(31*time.Minute)) {
		t.Errorf("committed At = %v, want ~now+30m", spec.At)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"kind":"after"`) {
		t.Errorf("wire: %s", raw)
	}
	if !strings.Contains(string(raw), `"after_seconds":1800`) {
		t.Errorf("wire missing after_seconds: %s", raw)
	}
	var back TimingSpec
	if err := json.Unmarshal([]byte(`{"kind":"after","after_seconds":60}`), &back); err != nil {
		t.Fatalf("after unmarshal: %v", err)
	}
	if back.Kind != TimingAfter {
		t.Errorf("fromJSON kind = %q", back.Kind)
	}
	// Legacy capitalized alias (timing_json_contract_test.go pattern).
	var legacy TimingSpec
	if err := json.Unmarshal([]byte(`{"kind":"TimingAfter","after_seconds":60}`), &legacy); err != nil {
		t.Fatalf("legacy TimingAfter unmarshal: %v", err)
	}
	if legacy.Kind != TimingAfter {
		t.Errorf("legacy kind = %q, want %q", legacy.Kind, TimingAfter)
	}
	if timingJSONKind(TimingAfter) != "after" {
		t.Errorf("timingJSONKind(TimingAfter) = %q", timingJSONKind(TimingAfter))
	}
	if !IsOneShotKind(TimingAfter) || !IsOneShotKind(TimingAt) || IsOneShotKind(TimingEvery) {
		t.Error("IsOneShotKind predicate wrong")
	}
}

// T2: Validate rules — committed At required, AfterSeconds >= 1; the every
// recurrence floor does NOT apply to after.
func TestTimingAfterValidate(t *testing.T) {
	now := time.Now().UTC()
	future := now.Add(5 * time.Minute)
	cases := []struct {
		name    string
		spec    TimingSpec
		wantErr bool
	}{
		{"ok 30m", TimingSpec{Kind: TimingAfter, At: &future, AfterSeconds: 1800}, false},
		{"ok 1s floor", TimingSpec{Kind: TimingAfter, At: &future, AfterSeconds: 1}, false},
		{"below every floor allowed", TimingSpec{Kind: TimingAfter, At: &future, AfterSeconds: 30}, false},
		{"nil At", TimingSpec{Kind: TimingAfter, AfterSeconds: 60}, true},
		{"zero AfterSeconds", TimingSpec{Kind: TimingAfter, At: &future}, true},
		{"negative AfterSeconds", TimingSpec{Kind: TimingAfter, At: &future, AfterSeconds: -5}, true},
	}
	for _, tc := range cases {
		err := tc.spec.Validate()
		if tc.wantErr && !errors.Is(err, ErrInvalidRule) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidRule", tc.name, err)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("%s: Validate() = %v, want nil", tc.name, err)
		}
	}

	// Parse-level rejects all wrap ErrInvalidRule.
	for _, bad := range []string{"after", "after 0", "after -5m", "after 500ms", "after bogus"} {
		if _, err := ParseTiming(bad); !errors.Is(err, ErrInvalidRule) {
			t.Errorf("ParseTiming(%q) err = %v, want ErrInvalidRule", bad, err)
		}
	}
	// 30s is legal for after (no MinTimingEverySeconds floor for one-shots).
	if _, err := ParseTiming("after 30s"); err != nil {
		t.Errorf("ParseTiming(\"after 30s\"): %v", err)
	}
}

// T3: one-shot lifecycle fold — CronExpr and NextOccurrence behave like the
// TimingAt arms; the horizon rejection, boot sweep fire/prune, past-window
// fail, register-on-future path, RunNow stamp, and failed-row re-register
// skip all treat TimingAfter exactly like TimingAt.
func TestTimingAfterOneShotLifecycleFold(t *testing.T) {
	after := time.Now().UTC().Add(time.Hour)
	spec := TimingSpec{Kind: TimingAfter, At: &after, AfterSeconds: 3600}

	// CronExpr: one-shot, no cron expression.
	if _, err := spec.CronExpr(); !errors.Is(err, ErrInvalidRule) ||
		!strings.Contains(err.Error(), "has no cron expression (one-shot)") {
		t.Errorf("CronExpr err = %v, want ErrInvalidRule one-shot", err)
	}

	// Horizon: an after-kind row due beyond the window is rejected at
	// schedule time, kind-agnostic error naming the window.
	s, err := NewScheduler(config.SchedulerConfig{Timezone: "UTC"}, nil, WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	defer func() { _ = s.Stop(context.Background()) }()
	far := afterJobConfig("after-far-future", time.Now().UTC().Add(3*time.Hour), 10800)
	if _, err := s.ScheduleConfig(far); !errors.Is(err, ErrOneShotBeyondHorizon) {
		t.Errorf("3h-future TimingAfter accepted: %v", err)
	}
	if _, ok := s.store.Get("after-far-future"); ok {
		t.Error("rejected one-shot row persisted")
	}
	// Within-horizon: registers on the one-shot path (entry present, no
	// CronExpr ErrInvalidRule from the cron-expression branch).
	near := afterJobConfig("after-near-future", time.Now().UTC().Add(5*time.Minute), 300)
	if _, err := s.ScheduleConfig(near); err != nil {
		t.Fatalf("5min-future TimingAfter rejected: %v", err)
	}
	s.mu.RLock()
	_, cronRegistered := s.entryIDs["after-near-future"]
	s.mu.RUnlock()
	if !cronRegistered {
		t.Error("within-horizon TimingAfter not cron-registered on the one-shot path")
	}
}

// T3 (boot sweep): a persisted overdue-after-window TimingAfter row fires via
// the shared one-shot path on boot and the row is pruned; a row past the
// window is marked failed and stays re-runnable.
func TestTimingAfterBootSweep(t *testing.T) {
	// Fire case: due 10 minutes ago, default 2h window.
	fireDir := t.TempDir()
	seed, err := NewScheduler(config.SchedulerConfig{Timezone: "UTC"}, nil, WithDataDir(fireDir))
	if err != nil {
		t.Fatalf("seed NewScheduler: %v", err)
	}
	due := time.Now().UTC().Add(-10 * time.Minute)
	if err := seed.store.Add(afterJobConfig("after-late", due, 7200)); err != nil {
		t.Fatalf("store.Add: %v", err)
	}
	_ = seed.claims.close()

	s := newStartedScheduler(t, config.SchedulerConfig{Timezone: "UTC"}, WithDataDir(fireDir))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := s.store.Get("after-late"); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := s.store.Get("after-late"); ok {
		t.Fatal("overdue TimingAfter within window did not fire on boot: row still persisted")
	}
	claims, err := s.claims.ListClaimsSince(due.Add(-time.Minute))
	if err != nil {
		t.Fatalf("ListClaimsSince: %v", err)
	}
	foundDueClaim := false
	for _, c := range claims {
		if c.JobID == "after-late" && c.Tick.Sub(due).Abs() < time.Minute {
			foundDueClaim = true
		}
	}
	if !foundDueClaim {
		t.Fatalf("due tick %s not claimed for TimingAfter boot fire; claims=%v", due, claims)
	}

	// Fail case: due 3h ago > 2h window -> marked failed, kept, not
	// cron-registered.
	failDir := t.TempDir()
	fs, err := NewScheduler(config.SchedulerConfig{Timezone: "UTC"}, nil, WithDataDir(failDir))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	oldDue := time.Now().UTC().Add(-3 * time.Hour)
	if err := fs.store.Add(afterJobConfig("after-too-late", oldDue, 7200)); err != nil {
		t.Fatalf("store.Add: %v", err)
	}
	if err := fs.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = fs.Stop(context.Background()) })

	got, ok := fs.store.Get("after-too-late")
	if !ok {
		t.Fatal("past-window TimingAfter row pruned; expected kept re-runnable")
	}
	if !got.OneShotFailed {
		t.Error("OneShotFailed not set on past-window TimingAfter")
	}
	if got.OneShotFiredAt != nil {
		t.Error("OneShotFiredAt set on a TimingAfter job that never ran")
	}
	fs.mu.RLock()
	_, firedRegistered := fs.entryIDs["after-too-late"]
	fs.mu.RUnlock()
	if firedRegistered {
		t.Error("past-window TimingAfter registered on cron; must stop looking schedulable")
	}
}

// T4: committed-target authority — the At written at parse time survives the
// JSON round-trip byte-exact and remains the NextOccurrence target; nothing
// recomputes now+offset on reload.
func TestTimingAfterCommittedTarget(t *testing.T) {
	t0 := time.Now().UTC()
	spec, err := ParseTiming("after 1h")
	if err != nil {
		t.Fatalf("ParseTiming: %v", err)
	}
	committed := *spec.At
	if committed.Sub(t0) < 59*time.Minute || committed.Sub(t0) > time.Minute+time.Hour {
		t.Fatalf("committed At = %v, want T0+1h", committed)
	}

	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var reloaded TimingSpec
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if reloaded.Kind != TimingAfter {
		t.Errorf("reloaded kind = %q", reloaded.Kind)
	}
	if reloaded.AfterSeconds != spec.AfterSeconds {
		t.Errorf("reloaded after_seconds = %d, want %d", reloaded.AfterSeconds, spec.AfterSeconds)
	}
	if reloaded.At == nil || !reloaded.At.Equal(committed) {
		t.Fatalf("reloaded At = %v, want committed %v (byte-exact round trip)", reloaded.At, committed)
	}

	// NextOccurrence answers from the committed target, not a recomputed
	// now+offset.
	next, ok := reloaded.NextOccurrence(t0.Add(30 * time.Minute))
	if !ok || !next.Equal(committed) {
		t.Errorf("NextOccurrence(T0+30m) = %v ok=%v, want committed %v", next, ok, committed)
	}
	if _, ok := reloaded.NextOccurrence(t0.Add(90 * time.Minute)); ok {
		t.Error("NextOccurrence past the committed target returned ok; one-shot must be exhausted")
	}
}
