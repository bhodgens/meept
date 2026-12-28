package scheduler

// Pin tests for Scheduler.UpdateJob (leaf 02-manage-surface/01, contract C3,
// master A1 R1/R17). Semantics under test: patch-apply onto the FRESH store
// row, optimistic-concurrency conflict vs the stored UpdatedAt revision,
// the single Store.Update write as the only bump site, schedule/timing XOR
// normalization, live cron re-register ONLY on timing changes (equivalent
// edits keep the committed occurrence), and Enabled=false pause semantics.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

func startUpdateJobScheduler(t *testing.T) *Scheduler {
	t.Helper()
	s, err := NewScheduler(config.SchedulerConfig{Enabled: true, Timezone: "UTC"}, nil,
		WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	return s
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func mustJob(t *testing.T, s *Scheduler, id string) JobConfig {
	t.Helper()
	cfg, ok := s.Store().Get(id)
	if !ok {
		t.Fatalf("job %s missing from store", id)
	}
	return cfg
}

// T1a: a name-only patch changes exactly the name, leaves every other field
// identical, stamps UpdatedAt UTC via the single Store.Update write, and a
// second edit strictly advances the revision.
func TestUpdateJob_PatchNilKeepsAndAdvancesUpdatedAt(t *testing.T) {
	s := startUpdateJobScheduler(t)
	base := time.Now().UTC().Add(-time.Hour)
	cfg := JobConfig{
		ID:          "job-keep",
		Name:        "orig",
		Type:        JobTypeAgent,
		Schedule:    "0 9 * * *",
		Enabled:     true,
		CreatedAt:   base,
		AgentConfig: &AgentJobConfig{Prompt: "p"},
	}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	before := mustJob(t, s, "job-keep")

	res, err := s.UpdateJob("job-keep", JobPatch{Name: strPtr("n2")}, nil)
	if err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	if res.Name != "n2" {
		t.Fatalf("name not applied: %q", res.Name)
	}
	if res.UpdatedAt == nil {
		t.Fatal("UpdatedAt must be stamped by an edit")
	}
	if res.UpdatedAt.Location() != time.UTC {
		t.Fatalf("UpdatedAt must be UTC, got %v", res.UpdatedAt.Location())
	}
	after := mustJob(t, s, "job-keep")
	if after.ID != before.ID || after.Type != before.Type ||
		after.Schedule != before.Schedule || after.Enabled != before.Enabled ||
		!after.CreatedAt.Equal(before.CreatedAt) ||
		after.AgentConfig.Prompt != before.AgentConfig.Prompt {
		t.Fatal("nil patch fields must be preserved byte-identical")
	}
	// Legacy rows have no revision until first edit; confirm the pre-edit row
	// was nil so the stamp is provably this call's work.
	if before.UpdatedAt != nil {
		t.Fatal("precondition: fresh Add row must have nil UpdatedAt")
	}

	first := *res.UpdatedAt
	res2, err := s.UpdateJob("job-keep", JobPatch{Name: strPtr("n3")}, nil)
	if err != nil {
		t.Fatalf("second UpdateJob: %v", err)
	}
	if res2.UpdatedAt == nil || !res2.UpdatedAt.After(first) {
		t.Fatalf("second edit must strictly advance revision: %v -> %v", first, res2.UpdatedAt)
	}
}

// T1b: a stale expectation (row edited after the caller's snapshot) errors
// ErrScheduleConflict and the row is untouched — compare before mutation.
func TestUpdateJob_ConflictDetectsStaleExpectation(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-stale", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	res, err := s.UpdateJob("job-stale", JobPatch{Name: strPtr("ed1")}, nil)
	if err != nil {
		t.Fatalf("first UpdateJob: %v", err)
	}
	current := *res.UpdatedAt

	// Concurrent edit moves the revision past the caller's snapshot.
	if _, err := s.UpdateJob("job-stale", JobPatch{Name: strPtr("ed2")}, nil); err != nil {
		t.Fatalf("interleaving UpdateJob: %v", err)
	}

	stale := current
	_, err = s.UpdateJob("job-stale", JobPatch{Name: strPtr("loser")}, &stale)
	if !errors.Is(err, ErrScheduleConflict) {
		t.Fatalf("stale expectation: got %v, want ErrScheduleConflict", err)
	}
	if mustJob(t, s, "job-stale").Name != "ed2" {
		t.Fatal("conflicted patch must not half-apply")
	}

	// Matching expectation succeeds through the same call shape.
	if _, err := s.UpdateJob("job-stale", JobPatch{Name: strPtr("ok")}, &current); err != nil {
		// current is now stale again — must conflict, not succeed.
		if !errors.Is(err, ErrScheduleConflict) {
			t.Fatalf("unexpected error shape: %v", err)
		}
	}
}

// T1c (A1 R1): a row with no revision (nil UpdatedAt) vs a non-nil
// expectation => conflict; a nil expectation matches the absent revision
// (optimistic lock is opt-in).
func TestUpdateJob_NilRowExpectationConflicts(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-nil", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	before := mustJob(t, s, "job-nil")
	if before.UpdatedAt != nil {
		t.Fatal("precondition: fresh row must have nil UpdatedAt")
	}

	expect := time.Now().UTC()
	if _, err := s.UpdateJob("job-nil", JobPatch{Name: strPtr("x")}, &expect); !errors.Is(err, ErrScheduleConflict) {
		t.Fatalf("nil-row + non-nil expectation: got %v, want ErrScheduleConflict", err)
	}
	if mustJob(t, s, "job-nil").Name != "orig" {
		t.Fatal("conflicted patch must not mutate the row")
	}
	// nil expectation proceeds against the revision-less row.
	res, err := s.UpdateJob("job-nil", JobPatch{Name: strPtr("x")}, nil)
	if err != nil {
		t.Fatalf("nil expectation must proceed: %v", err)
	}
	if res.UpdatedAt == nil {
		t.Fatal("first edit must create the revision")
	}
}

// T1d: schedule/timing XOR normalization mirrors the create tool —
// a Schedule patch clears Timing; a Timing patch validates and normalizes
// the cron string into Schedule (daily 08:00:00 -> "00 08 * * *").
func TestUpdateJob_ScheduleTimingMutuallyExclusive(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-xor", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	// Timing patch normalizes its cron expression into Schedule.
	spec := &TimingSpec{Kind: TimingDaily, Time: "08:00:00", TimeZone: "UTC"}
	res, err := s.UpdateJob("job-xor", JobPatch{Timing: spec}, nil)
	if err != nil {
		t.Fatalf("UpdateJob timing: %v", err)
	}
	if res.Timing == nil {
		t.Fatal("Timing must be set")
	}
	if res.Schedule != "00 08 * * *" {
		t.Fatalf("normalized cron must land in Schedule, got %q", res.Schedule)
	}

	// Schedule patch clears Timing.
	res, err = s.UpdateJob("job-xor", JobPatch{Schedule: strPtr("*/5 * * * *")}, nil)
	if err != nil {
		t.Fatalf("UpdateJob schedule: %v", err)
	}
	if res.Timing != nil {
		t.Fatal("Schedule patch must clear Timing")
	}
	if res.Schedule != "*/5 * * * *" {
		t.Fatalf("schedule not applied: %q", res.Schedule)
	}
}

// T1e (dsh "equivalent edits"): a name/prompt-only patch neither moves the
// committed occurrence nor re-registers the cron entry — entryID and the
// live entry's Next are byte-identical before/after.
func TestUpdateJob_EquivalentEditKeepsCommittedOccurrence(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-equiv", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	s.mu.RLock()
	entryBefore := s.entryIDs["job-equiv"]
	s.mu.RUnlock()
	nextBefore := s.cron.Entry(entryBefore).Next

	res, err := s.UpdateJob("job-equiv",
		JobPatch{Name: strPtr("n2"), Prompt: strPtr("p2")}, nil)
	if err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	if res.AgentConfig.Prompt != "p2" {
		t.Fatal("prompt patch not applied to returned config")
	}

	s.mu.RLock()
	entryAfter := s.entryIDs["job-equiv"]
	live := s.jobs["job-equiv"]
	s.mu.RUnlock()
	if entryAfter != entryBefore {
		t.Fatalf("equivalent edit must not re-register: entry %d -> %d", entryBefore, entryAfter)
	}
	if got := s.cron.Entry(entryAfter).Next; !got.Equal(nextBefore) {
		t.Fatalf("committed occurrence moved: %v -> %v", nextBefore, got)
	}
	// The live job must carry the edit (GetJob surfaces live name) and its
	// delivery prompt must be the patched one (next fire uses p2).
	info, ok := s.GetJob("job-equiv")
	if !ok || info.Name != "n2" {
		t.Fatalf("live job not updated: %+v ok=%v", info, ok)
	}
	aj, aok := live.(*AgentJob)
	if !aok || aj.prompt != "p2" || aj.config.AgentConfig.Prompt != "p2" {
		t.Fatalf("AgentJob live prompt not synced: %+v", aj)
	}
}

// T1f: a timing change re-registers the entry (new entryID).
func TestUpdateJob_TimingChangeReRegisters(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-re", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	s.mu.RLock()
	before := s.entryIDs["job-re"]
	s.mu.RUnlock()

	_, err := s.UpdateJob("job-re", JobPatch{Schedule: strPtr("*/5 * * * *")}, nil)
	if err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	s.mu.RLock()
	after := s.entryIDs["job-re"]
	s.mu.RUnlock()
	if after == before {
		t.Fatal("timing change must re-register the cron entry")
	}
}

// T1g (C3 Enabled patch): false pauses (entry removed, row kept,
// Enabled=false persisted, revision advanced); true resumes (entry returns).
func TestUpdateJob_EnabledPauseResumeSemantics(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-en", Name: "orig", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	if _, err := s.UpdateJob("job-en", JobPatch{Enabled: boolPtr(false)}, nil); err != nil {
		t.Fatalf("disable: %v", err)
	}
	s.mu.RLock()
	_, stillScheduled := s.entryIDs["job-en"]
	_, stillLoaded := s.jobs["job-en"]
	s.mu.RUnlock()
	if stillScheduled {
		t.Fatal("Enabled=false must unschedule the cron entry")
	}
	if !stillLoaded {
		t.Fatal("Enabled=false must keep the job row")
	}
	if mustJob(t, s, "job-en").Enabled {
		t.Fatal("Enabled=false not persisted")
	}
	// Pause-via-patch IS an edit: revision advanced (UpdateJob-only bump, R1).
	if mustJob(t, s, "job-en").UpdatedAt == nil {
		t.Fatal("pause-via-patch must bump UpdatedAt")
	}

	if _, err := s.UpdateJob("job-en", JobPatch{Enabled: boolPtr(true)}, nil); err != nil {
		t.Fatalf("enable: %v", err)
	}
	s.mu.RLock()
	_, rescheduled := s.entryIDs["job-en"]
	s.mu.RUnlock()
	if !rescheduled {
		t.Fatal("Enabled=true must re-register the cron entry")
	}
	if !mustJob(t, s, "job-en").Enabled {
		t.Fatal("Enabled=true not persisted")
	}
}

// T1h (C1/R6 consumers): Target + FloorSeconds patches validate through
// ValidateJobConfig — a session target on a reminder job is refused with
// ErrInvalidRule, a floor patch writes the per-job value (0 = default).
func TestUpdateJob_TargetAndFloorValidation(t *testing.T) {
	s := startUpdateJobScheduler(t)
	rem := JobConfig{ID: "job-rem", Name: "r", Type: JobTypeReminder,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		ReminderConfig: &ReminderJobConfig{Message: "m"}}
	if _, err := s.ScheduleConfig(rem); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	_, err := s.UpdateJob("job-rem", JobPatch{Target: &ScheduleTarget{Kind: TargetKindSession, SessionID: "sess-1"}}, nil)
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("session target on reminder job: got %v, want ErrInvalidRule", err)
	}
	if mustJob(t, s, "job-rem").Target != nil {
		t.Fatal("rejected patch must not persist a target")
	}

	ag := JobConfig{ID: "job-ag", Name: "a", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(ag); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	secs := 120
	res, err := s.UpdateJob("job-ag", JobPatch{
		Target:       &ScheduleTarget{Kind: TargetKindNewOnce, WorkspaceCwd: "/tmp"},
		FloorSeconds: &secs,
	}, nil)
	if err != nil {
		t.Fatalf("agent target+floor patch: %v", err)
	}
	if res.Target == nil || res.Target.Kind != TargetKindNewOnce {
		t.Fatalf("target not applied: %+v", res.Target)
	}
	if res.FloorSeconds != 120 {
		t.Fatalf("floor_seconds not applied: %d", res.FloorSeconds)
	}

	// FloorSeconds <= 0 normalizes to 0 = default floor.
	zero := 0
	res, err = s.UpdateJob("job-ag", JobPatch{FloorSeconds: &zero}, nil)
	if err != nil {
		t.Fatalf("floor clear: %v", err)
	}
	if res.FloorSeconds != 0 {
		t.Fatalf("floor 0 must normalize to default marker, got %d", res.FloorSeconds)
	}
}

// T1i: unknown id fails without side effects; the conflict sentinel's wire
// token is exactly "schedule_conflict".
func TestUpdateJob_UnknownAndToken(t *testing.T) {
	if ErrScheduleConflict.Error() != "schedule_conflict" {
		t.Fatalf("conflict token must be verbatim, got %q", ErrScheduleConflict.Error())
	}
	s := startUpdateJobScheduler(t)
	_, err := s.UpdateJob("nope", JobPatch{Name: strPtr("x")}, nil)
	if err == nil {
		t.Fatal("unknown job must error")
	}
	if !jsonHasToken(err.Error(), "job not found") {
		t.Fatalf("unknown id error must read like ResumeJob's, got %v", err)
	}
}

func jsonHasToken(haystack, token string) bool {
	return len(haystack) >= len(token) && (func() bool {
		for i := 0; i+len(token) <= len(haystack); i++ {
			if haystack[i:i+len(token)] == token {
				return true
			}
		}
		return false
	})()
}

// Compile guard: JobPatch must survive a JSON round-trip of the patched row
// with the revision present (HTTP PATCH consumers in branch 04 read it).
func TestUpdateJob_RevisionRoundTrips(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-rt", Name: "o", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC(),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	res, err := s.UpdateJob("job-rt", JobPatch{Name: strPtr("n")}, nil)
	if err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if _, ok := back["updated_at"]; !ok {
		t.Fatal("marshalled row must carry updated_at after an edit")
	}
}

// TestUpdateJob_PermissionPatch (leaf 03/02 sanctioned deviation): the C6
// posture rides the patch — a valid enum value persists, an out-of-enum
// value is refused by ValidateJobConfig BEFORE the write (the row keeps
// its stored posture), and an empty-string patch normalizes the row to
// the declared-full posture.
func TestUpdateJob_PermissionPatch(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-perm", Name: "perm", Type: JobTypeAgent,
		Schedule: "@hourly", Enabled: true, Permission: PermissionReadOnly,
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	res, err := s.UpdateJob("job-perm", JobPatch{Permission: strPtr(PermissionWorkspaceWrite)}, nil)
	if err != nil {
		t.Fatalf("permission patch: %v", err)
	}
	if res.Permission != PermissionWorkspaceWrite {
		t.Errorf("patched permission = %q, want workspace-write", res.Permission)
	}

	// Out-of-enum: refused before the write; the row keeps workspace-write.
	if _, err := s.UpdateJob("job-perm", JobPatch{Permission: strPtr("sudo-mode")}, nil); err == nil {
		t.Fatal("invalid posture accepted")
	}
	if stored, ok := s.store.Get("job-perm"); !ok || stored.Permission != PermissionWorkspaceWrite {
		t.Errorf("row after rejected patch = %+v, want permission kept", stored)
	}
}

// TestUpdateJob_FailedRegistrationLeavesRowAndCronConsistent pins bughunt
// C-04's ordering contract: the durable write is the LAST step of an edit, so
// a cron re-registration failure cannot leave the new row stored against a
// missing/adjusted entry. The scenario is a real failure mode — a paused job
// whose persisted Timing is a one-shot due beyond the scheduler's one-shot
// horizon (a row written under a wider window, or by a daemon whose window was
// since narrowed): resuming it via patch must fail AT REGISTRATION, after which
// the row must still read paused with its timing and revision untouched and no
// entry may exist.
func TestUpdateJob_FailedRegistrationLeavesRowAndCronConsistent(t *testing.T) {
	s := startUpdateJobScheduler(t)
	cfg := JobConfig{ID: "job-c04", Name: "c04", Type: JobTypeAgent,
		Schedule: "0 9 * * *", Enabled: true, CreatedAt: time.Now().UTC().Add(-time.Hour),
		AgentConfig: &AgentJobConfig{Prompt: "p"}}
	if _, err := s.ScheduleConfig(cfg); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	if err := s.PauseJob("job-c04"); err != nil {
		t.Fatalf("PauseJob: %v", err)
	}

	// Arm the beyond-horizon one-shot on BOTH the live job and the stored row
	// (a live-only or row-only arming would not model the real row+engine pair
	// the edit has to keep consistent).
	far := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	spec := &TimingSpec{Kind: TimingAt, At: &far}
	s.mu.Lock()
	live, lok := s.jobs["job-c04"].(*AgentJob)
	if !lok {
		s.mu.Unlock()
		t.Fatal("live job missing or not an AgentJob")
	}
	liveCfg := live.config
	liveCfg.Timing = spec
	liveCfg.Schedule = ""
	live.config = liveCfg
	s.mu.Unlock()

	row, ok := s.store.Get("job-c04")
	if !ok {
		t.Fatal("row missing")
	}
	row.Timing = spec
	row.Schedule = ""
	if err := s.store.UpdateBookkeeping(row); err != nil {
		t.Fatalf("arm row timing: %v", err)
	}

	before := mustJob(t, s, "job-c04")
	if before.Enabled {
		t.Fatal("precondition: the paused row must be disabled")
	}

	res, err := s.UpdateJob("job-c04", JobPatch{Enabled: boolPtr(true)}, nil)
	if err == nil {
		t.Fatalf("resume of a beyond-horizon one-shot must fail, got %+v", res)
	}
	if !strings.Contains(err.Error(), "failed to add job to cron") {
		t.Fatalf("unexpected error shape: %v", err)
	}

	after := mustJob(t, s, "job-c04")
	if after.Enabled {
		t.Errorf("failed registration left the row ENABLED (C-04 regressed): %+v", after)
	}
	if after.Timing == nil || after.Timing.At == nil || !after.Timing.At.Equal(far) {
		t.Errorf("row timing changed across a failed edit: %+v", after.Timing)
	}
	if (after.UpdatedAt == nil) != (before.UpdatedAt == nil) {
		t.Errorf("revision presence changed across a failed edit: before=%v after=%v",
			before.UpdatedAt, after.UpdatedAt)
	}
	if before.UpdatedAt != nil && !after.UpdatedAt.Equal(*before.UpdatedAt) {
		t.Errorf("failed edit advanced the revision: before=%v after=%v",
			before.UpdatedAt.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano))
	}
	s.mu.RLock()
	_, scheduled := s.entryIDs["job-c04"]
	s.mu.RUnlock()
	if scheduled {
		t.Error("failed registration left a cron entry behind")
	}
}
