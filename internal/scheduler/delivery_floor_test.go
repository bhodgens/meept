package scheduler

// C4 delivery-floor pins (leaf 01-delivery-targets/03-fences-notify).
//
// The floor is the durable, cross-restart backstop to the in-memory
// runningJobs overlap guard: every ACCEPTED-SUCCESSFUL delivery of a
// TARGET-kind agent job stamps FloorEndsAt = now + floor on the store row,
// and while the floor is active RunNow refuses (error text pinned to the
// exact substring the HTTP run route maps to 409) and the timed dispatch
// lane skips the fire — both publish a floor_blocked NotificationEvent. A
// FAILED Execute does NOT stamp (retry stays unblocked, master A1 ruling).
// Nil-Target / non-agent jobs are never stamped, never refused, never
// notified (D2 byte-identity).
//
// Deliveries are driven synchronously through s.executeJob (the same seam
// claims_test.go uses) so the minter/emitter assertions have no races with
// RunNow's dispatch goroutine; the RunNow lanes are pinned for their refusal
// behavior, which is fully synchronous before dispatch.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
)

// captureEmitter records every NotificationEvent published through the
// notifEmitter seam so pins can assert floor_blocked surfacing.
type captureEmitter struct {
	mu     sync.Mutex
	events []*NotificationEvent
}

func (e *captureEmitter) Publish(ev *NotificationEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, ev)
}

func (e *captureEmitter) ofType(typ string) []*NotificationEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*NotificationEvent
	for _, ev := range e.events {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

// floorTestCfg builds an agent job config with an optional target.
func floorTestCfg(id string, target *ScheduleTarget) JobConfig {
	return JobConfig{
		ID:          id,
		Name:        "floor " + id,
		Type:        JobTypeAgent,
		Schedule:    "@yearly",
		Enabled:     true,
		AgentConfig: &AgentJobConfig{Prompt: "floor probe " + id},
		Target:      target,
	}
}

// newFloorTestScheduler boots a RUNNING scheduler over a real bus with a
// fake minter and a capture emitter. Jobs are scheduled with @yearly cron
// so no unsolicited fires race the pins.
func newFloorTestScheduler(t *testing.T, floor time.Duration, knob int) (*Scheduler, *bus.Subscriber, *fakeMinter, *captureEmitter) {
	t.Helper()
	msgBus := bus.New(nil, nil)
	emitter := &captureEmitter{}
	opts := []Option{
		WithDataDir(t.TempDir()),
		WithNotificationEmitter(emitter),
	}
	if floor > 0 {
		opts = append(opts, WithDeliveryFloor(floor))
	}
	s, err := NewScheduler(config.SchedulerConfig{
		Enabled:              true,
		Timezone:             "UTC",
		DeliveryFloorSeconds: knob,
	}, msgBus, opts...)
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)
	sub := msgBus.Subscribe("floor-test", "chat.request")
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		msgBus.Unsubscribe(sub)
	})
	return s, sub, minter, emitter
}

// drainDiscard empties the subscriber channel (used where a pin asserts
// that NOTHING further was published).
func drainDiscard(t *testing.T, sub *bus.Subscriber) {
	t.Helper()
	for {
		select {
		case <-sub.Channel:
		default:
			return
		}
	}
}

// Pin T2/T3 (the finding's exact pin): after one accepted delivery, a fast
// RunNow refuses inside the floor, surfaces floor_blocked with the
// earliest-retry instant, and dispatches nothing (no mint — the fence
// precedes the mint lane).
func TestDeliveryFloor_RunNowRefuses(t *testing.T) {
	s, sub, minter, emitter := newFloorTestScheduler(t, 60*time.Second, 0)

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-runnow", &ScheduleTarget{Kind: TargetKindNew}))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	// Accepted delivery via the sync dispatch seam (executeJob success
	// stamps the floor).
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1", len(minter.calls))
	}
	recvPayload(t, sub)

	cfg, ok := s.store.Get(jobID)
	if !ok {
		t.Fatal("row missing")
	}
	if cfg.FloorEndsAt == nil {
		t.Fatal("accepted delivery did not stamp FloorEndsAt")
	}
	if remaining := time.Until(*cfg.FloorEndsAt); remaining < 55*time.Second || remaining > 61*time.Second {
		t.Fatalf("floor stamp = %v remaining, want ~60s", remaining)
	}

	// Second delivery immediately: refused with the pinned error text.
	err = s.RunNow(jobID)
	if err == nil {
		t.Fatal("second RunNow accepted inside the floor")
	}
	if !strings.Contains(err.Error(), "delivery floor active") {
		t.Fatalf("refusal error = %q, want substring %q", err.Error(), "delivery floor active")
	}
	if !strings.Contains(err.Error(), cfg.FloorEndsAt.Format(time.RFC3339)) {
		t.Fatalf("refusal error = %q, want the RFC3339 earliest-retry instant", err.Error())
	}
	events := emitter.ofType("floor_blocked")
	if len(events) != 1 {
		t.Fatalf("floor_blocked events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Title != "Job delivery blocked" {
		t.Errorf("notification title = %q, want %q", ev.Title, "Job delivery blocked")
	}
	if !strings.Contains(ev.Message, jobID) || !strings.Contains(ev.Message, "60s delivery floor") {
		t.Errorf("notification message = %q, want job id + 60s floor detail", ev.Message)
	}

	// Refusal minted nothing and published nothing.
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1 (refusal must not mint)", len(minter.calls))
	}
	drainDiscard(t, sub)
	if err := s.RunNow(jobID); err == nil {
		t.Fatal("third RunNow accepted inside the floor")
	}
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1 after refused re-run", len(minter.calls))
	}
	assertNoMessage(t, sub)
}

// Pin T2 boundary: an expired FloorEndsAt never refuses — dispatch proceeds
// exactly as today (D2 posture outside the floor), and the expired
// successful delivery RE-STAMPS the floor for the next window.
func TestDeliveryFloor_ExpiredAllows(t *testing.T) {
	s, sub, minter, emitter := newFloorTestScheduler(t, 60*time.Second, 0)

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-expired", &ScheduleTarget{Kind: TargetKindNew}))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	recvPayload(t, sub)
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1", len(minter.calls))
	}

	// Rewind the stamp into the past — the floor has lapsed.
	cfg, ok := s.store.Get(jobID)
	if !ok {
		t.Fatal("row missing")
	}
	past := time.Now().UTC().Add(-time.Second)
	cfg.FloorEndsAt = &past
	if err := s.store.Update(cfg); err != nil {
		t.Fatalf("store.Update: %v", err)
	}

	// RunNow proceeds (dispatch accepted; sync completion asserted via
	// the minter after waiting out the goroutine through the bus recv).
	if err := s.RunNow(jobID); err != nil {
		t.Fatalf("RunNow after floor expiry: %v", err)
	}
	recvPayload(t, sub) // blocks until the async dispatch published
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		running := s.runningJobs[jobID]
		s.mu.RUnlock()
		if !running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cfg, ok = s.store.Get(jobID)
	if !ok {
		t.Fatal("row missing")
	}
	if cfg.FloorEndsAt == nil || !cfg.FloorEndsAt.After(time.Now().UTC()) {
		t.Fatalf("floor not re-stamped after the lapsed delivery: %v", cfg.FloorEndsAt)
	}
	if n := len(emitter.ofType("floor_blocked")); n != 0 {
		t.Fatalf("floor_blocked events = %d, want 0 for an expired floor", n)
	}
}

// Pin T3 negative + D2: a nil-Target (legacy) agent job is never stamped
// and never refused — it keeps firing at its own cadence.
func TestDeliveryFloor_NilTargetNeverStamped(t *testing.T) {
	s, sub, _, emitter := newFloorTestScheduler(t, 60*time.Second, 0)

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-legacy", nil))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	recvPayload(t, sub)
	if cfg, ok := s.store.Get(jobID); !ok {
		t.Fatal("row missing")
	} else if cfg.FloorEndsAt != nil {
		t.Fatalf("legacy job stamped FloorEndsAt=%v, want nil", cfg.FloorEndsAt)
	}
	// Even a hand-stamped floor never refuses a nil-target job (D2).
	cfg, _ := s.store.Get(jobID)
	future := time.Now().UTC().Add(time.Minute)
	cfg.FloorEndsAt = &future
	if err := s.store.Update(cfg); err != nil {
		t.Fatalf("store.Update: %v", err)
	}
	if err := s.RunNow(jobID); err != nil {
		t.Fatalf("RunNow on nil-target job with a stale stamp: %v", err)
	}
	recvPayload(t, sub)
	if n := len(emitter.ofType("floor_blocked")); n != 0 {
		t.Fatalf("floor_blocked events = %d, want 0 for a nil-target job", n)
	}
}

// Pin T4: the timed dispatch lane (executeJob with a real tick — the
// wrapJob/dispatchMissed shape) skips a due fire of a target-kind job
// inside the floor: no Execute (no mint, no chat.request), a Warn log, and
// a floor_blocked notification. The skipped tick is NOT claimed, so
// catch-up can re-offer it once the floor lapses (no wedged watermark).
func TestDeliveryFloor_TimedSkip(t *testing.T) {
	s, sub, minter, emitter := newFloorTestScheduler(t, 60*time.Second, 0)

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-timed", &ScheduleTarget{Kind: TargetKindNew}))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	// Seed an accepted delivery so the floor is stamped and live.
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	recvPayload(t, sub)
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1 after seed fire", len(minter.calls))
	}
	drainDiscard(t, sub)
	before, cErr := s.ClaimCount()
	if cErr != nil {
		t.Fatalf("ClaimCount: %v", cErr)
	}

	// A fresh cron tick inside the floor must be skipped, not delivered.
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{Tick: time.Now().UTC()})
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1 (skipped fire must not mint)", len(minter.calls))
	}
	assertNoMessage(t, sub)
	if n := len(emitter.ofType("floor_blocked")); n != 1 {
		t.Fatalf("floor_blocked events = %d, want 1 from the timed skip", n)
	}

	// The skipped tick was never claimed: catch-up stays un-wedged.
	after, cErr := s.ClaimCount()
	if cErr != nil {
		t.Fatalf("ClaimCount: %v", cErr)
	}
	if after != before {
		t.Fatalf("claimed ticks moved %d -> %d across a skipped fire; skip must not claim", before, after)
	}
}

// Pin A1 (master ruling): a FAILED Execute does NOT stamp the floor — a
// retry right after a failure stays unblocked.
func TestDeliveryFloor_FailedExecuteDoesNotStamp(t *testing.T) {
	msgBus := bus.New(nil, nil)
	s, err := NewScheduler(config.SchedulerConfig{Enabled: true, Timezone: "UTC"}, msgBus,
		WithDataDir(t.TempDir()), WithDeliveryFloor(60*time.Second))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	s.SetSessionMinter(&failingMinter{})
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-fail", &ScheduleTarget{Kind: TargetKindNew}))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	// Sync lane so the failure bookkeeping completes before the read.
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	cfg, ok := s.store.Get(jobID)
	if !ok {
		t.Fatal("row missing")
	}
	if cfg.FloorEndsAt != nil {
		t.Fatalf("failed Execute stamped FloorEndsAt=%v, want nil", cfg.FloorEndsAt)
	}
	if err := s.RunNow(jobID); err != nil {
		t.Fatalf("retry after failed delivery refused: %v", err)
	}
}

// Pin the floor-resolution ladder (behavior C4 + R3 + R15): per-job
// FloorSeconds wins over the WithDeliveryFloor injection seam, the seam
// wins over the [scheduler] delivery_floor_seconds knob, the knob wins over
// the const default; zero/negative = next layer down; sub-second clamps
// to >=1s. floorBlocked only concerns target-kind agent jobs.
func TestDeliveryFloor_EffectiveFloorResolution(t *testing.T) {
	newCfg := func(jobFloor int) JobConfig {
		cfg := floorTestCfg("resolve", &ScheduleTarget{Kind: TargetKindNew})
		cfg.FloorSeconds = jobFloor
		return cfg
	}

	// Injected seam over const (no knob, no per-job).
	s, err := NewScheduler(config.SchedulerConfig{Enabled: true}, nil,
		WithDataDir(t.TempDir()), WithDeliveryFloor(45*time.Second))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if got := s.effectiveFloor(newCfg(0)); got != 45*time.Second {
		t.Fatalf("injected default floor = %v, want 45s", got)
	}
	if got := s.effectiveFloor(newCfg(90)); got != 90*time.Second {
		t.Fatalf("per-job floor = %v, want 90s (per-job wins)", got)
	}

	// Knob over const; seam over knob; per-job over all.
	s2, err := NewScheduler(config.SchedulerConfig{Enabled: true, DeliveryFloorSeconds: 10}, nil,
		WithDataDir(t.TempDir()), WithDeliveryFloor(45*time.Second))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if got := s2.effectiveFloor(newCfg(0)); got != 45*time.Second {
		t.Fatalf("floor = %v, want 45s (injection seam beats knob in tests)", got)
	}
	if got := s2.effectiveFloor(newCfg(30)); got != 30*time.Second {
		t.Fatalf("per-job floor = %v, want 30s", got)
	}
	if got := s2.effectiveFloor(newCfg(-5)); got != 45*time.Second {
		t.Fatalf("negative per-job floor = %v, want seam 45s", got)
	}
	s2b, err := NewScheduler(config.SchedulerConfig{Enabled: true, DeliveryFloorSeconds: 10}, nil,
		WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if got := s2b.effectiveFloor(newCfg(0)); got != 10*time.Second {
		t.Fatalf("knob floor = %v, want 10s (knob beats const default)", got)
	}

	// Nothing set anywhere -> const default.
	s3, err := NewScheduler(config.SchedulerConfig{Enabled: true}, nil, WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if got := s3.effectiveFloor(newCfg(0)); got != DefaultDeliveryFloorSeconds*time.Second {
		t.Fatalf("default floor = %v, want %ds", got, DefaultDeliveryFloorSeconds)
	}
	// Sub-second seam clamps up to 1s.
	s4, err := NewScheduler(config.SchedulerConfig{Enabled: true}, nil,
		WithDataDir(t.TempDir()), WithDeliveryFloor(500*time.Millisecond))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if got := s4.effectiveFloor(newCfg(0)); got < time.Second {
		t.Fatalf("floor = %v, want clamped >= 1s", got)
	}

	// floorBlocked predicate family: only target-kind agent jobs count.
	if _, blocked := s3.floorBlocked(JobConfig{Type: JobTypeShell, Target: &ScheduleTarget{Kind: TargetKindNew}}); blocked {
		t.Fatal("shell job reported floor-blocked")
	}
	if _, blocked := s3.floorBlocked(JobConfig{Type: JobTypeAgent}); blocked {
		t.Fatal("nil-target job reported floor-blocked")
	}
	now := time.Now().UTC()
	end := now.Add(time.Minute)
	blockedCfg := JobConfig{Type: JobTypeAgent, Target: &ScheduleTarget{Kind: TargetKindNew}, FloorEndsAt: &end}
	if ends, blocked := s3.floorBlocked(blockedCfg); !blocked || !ends.Equal(end) {
		t.Fatalf("active floor = (%v, %v), want (%v, true)", ends, blocked, end)
	}
	expiredCfg := blockedCfg
	past := now.Add(-time.Second)
	expiredCfg.FloorEndsAt = &past
	if _, blocked := s3.floorBlocked(expiredCfg); blocked {
		t.Fatal("expired floor still reported blocked")
	}
}

// Pin: refusal never touches the notification surface when no emitter is
// wired (the emitter stays optional; nil-guard before every Publish).
func TestDeliveryFloor_NilEmitterSafe(t *testing.T) {
	msgBus := bus.New(nil, nil)
	s, err := NewScheduler(config.SchedulerConfig{Enabled: true, Timezone: "UTC"}, msgBus,
		WithDataDir(t.TempDir()), WithDeliveryFloor(60*time.Second))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	sub := msgBus.Subscribe("nil-emitter", "chat.request")
	t.Cleanup(func() { msgBus.Unsubscribe(sub) })

	jobID, err := s.ScheduleConfig(floorTestCfg("floor-noemit", &ScheduleTarget{Kind: TargetKindNew}))
	if err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	s.executeJob(context.Background(), s.mustJob(t, jobID), ExecutionOptions{})
	recvPayload(t, sub)
	if err := s.RunNow(jobID); err == nil || !strings.Contains(err.Error(), "delivery floor active") {
		t.Fatalf("second RunNow = %v, want floor refusal", err)
	}
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want 1", len(minter.calls))
	}
}

// failingMinter is the fakeMinter counterpart whose mint always errors, so
// AgentJob.Execute fails before any publish or receipt.
type failingMinter struct{}

func (failingMinter) MintSession(_ context.Context, _ MintOptions) (string, error) {
	return "", context.DeadlineExceeded // any error shape; contents irrelevant
}

// mustJob fetches the live registered job (in-package pin helper).
func (s *Scheduler) mustJob(t *testing.T, jobID string) Job {
	t.Helper()
	s.mu.RLock()
	defer s.mu.RUnlock()
	job, ok := s.jobs[jobID]
	if !ok {
		t.Fatalf("job %s not registered", jobID)
	}
	return job
}
