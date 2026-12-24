package scheduler

// C2 SessionMinter dispatch pins (leaf 01-delivery-targets/02-agentjob-mint):
//   - Target{Kind:"new"}      -> fresh mint per fire, pinned payload +
//     receipts, LastRunSessionID = latest minted id
//   - Target{Kind:"new_once"} -> one mint, reused every fire; id persisted
//     into Target.SessionID (lazy fire-time branch)
//   - D9 create-time          -> ScheduleConfig reserves the new_once session
//     when a minter is bound (Title = job name, Origin = "daemon")
//   - Target{Kind:"session"}  -> existing pinned id, zero mints
//   - nil minter + creating target -> visible error, NO chat.request publish
//   - nil Target (D2)         -> legacy broadcast path byte-identical

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
)

type fakeMinter struct {
	calls []MintOptions
	ids   []string
}

func (f *fakeMinter) MintSession(_ context.Context, opts MintOptions) (string, error) {
	id := fmt.Sprintf("session-minted-%d", len(f.calls))
	f.calls = append(f.calls, opts)
	f.ids = append(f.ids, id)
	return id, nil
}

func newMintTestScheduler(t *testing.T) (*Scheduler, *bus.Subscriber) {
	t.Helper()
	msgBus := bus.New(nil, nil)
	s, err := NewScheduler(config.SchedulerConfig{Enabled: true, Timezone: "UTC"}, msgBus, WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	sub := msgBus.Subscribe("mint-test", "chat.request")
	t.Cleanup(func() { msgBus.Unsubscribe(sub) })
	return s, sub
}

func agentJobFor(t *testing.T, s *Scheduler, jobID string) *AgentJob {
	t.Helper()
	s.mu.RLock()
	defer s.mu.RUnlock()
	aj, ok := s.jobs[jobID].(*AgentJob)
	if !ok {
		t.Fatalf("job %s not registered as *AgentJob", jobID)
	}
	return aj
}

func recvPayload(t *testing.T, sub *bus.Subscriber) map[string]any {
	t.Helper()
	select {
	case msg := <-sub.Channel:
		var payload map[string]any
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		return payload
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for chat.request")
		return nil
	}
}

func assertNoMessage(t *testing.T, sub *bus.Subscriber) {
	t.Helper()
	select {
	case msg := <-sub.Channel:
		t.Fatalf("unexpected chat.request published: %v", string(msg.Payload))
	default:
	}
}

func TestAgentJobMint_NewPerRun(t *testing.T) {
	s, sub := newMintTestScheduler(t)
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)

	if _, err := s.ScheduleConfig(JobConfig{
		ID:       "job-new",
		Name:     "New Per Run",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "fresh each time",
		},
		Target: &ScheduleTarget{Kind: TargetKindNew, WorkspaceCwd: "/tmp/w"},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	aj := agentJobFor(t, s, "job-new")
	for i := range 2 {
		if err := aj.Execute(context.Background()); err != nil {
			t.Fatalf("Execute[%d]: %v", i, err)
		}
		payload := recvPayload(t, sub)
		want := fmt.Sprintf("session-minted-%d", i)
		if got, _ := payload["session_id"].(string); got != want {
			t.Errorf("Execute[%d] payload session_id = %v, want %s", i, payload["session_id"], want)
		}
		if got, _ := payload["source"].(string); got != "scheduler" {
			t.Errorf("payload source = %q, want scheduler", got)
		}
	}

	if len(minter.calls) != 2 {
		t.Fatalf("minter calls = %d, want 2", len(minter.calls))
	}
	if minter.calls[0].Cwd != "/tmp/w" {
		t.Errorf("mint Cwd = %q, want /tmp/w", minter.calls[0].Cwd)
	}

	row, ok := s.Store().Get("job-new")
	if !ok {
		t.Fatal("job-new missing from store")
	}
	if row.LastRunSessionID != "session-minted-1" {
		t.Errorf("LastRunSessionID = %q, want session-minted-1", row.LastRunSessionID)
	}
	// `new` mints must NEVER leak into AgentConfig.TargetSessionID.
	if row.AgentConfig != nil && row.AgentConfig.TargetSessionID != "" {
		t.Errorf("persisted AgentConfig.TargetSessionID = %q, want empty for kind new", row.AgentConfig.TargetSessionID)
	}
	// Receipts ride the minted ids on the existing TargetSessionID field.
	if row.DeliveryHistory == nil || len(row.DeliveryHistory.Records) == 0 {
		t.Fatal("delivery history empty after two pinned executes")
	}
	seen := map[string]bool{}
	for _, r := range row.DeliveryHistory.Records {
		if r.TargetSessionID != "session-minted-0" && r.TargetSessionID != "session-minted-1" {
			t.Errorf("receipt TargetSessionID = %q, want a minted id", r.TargetSessionID)
		}
		if r.Status == DeliveryDelivered {
			seen[r.TargetSessionID] = true
		}
	}
	if !seen["session-minted-0"] || !seen["session-minted-1"] {
		t.Errorf("delivered receipts missing minted ids: %v", seen)
	}
}

func TestAgentJobMint_NewOnceReuse(t *testing.T) {
	s, sub := newMintTestScheduler(t)
	// D9 lazy branch: no minter at create, bound before the first fire.
	if _, err := s.ScheduleConfig(JobConfig{
		ID:       "job-once",
		Name:     "New Once",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "reuse me",
		},
		Target: &ScheduleTarget{Kind: TargetKindNewOnce},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)

	aj := agentJobFor(t, s, "job-once")
	for i := range 2 {
		if err := aj.Execute(context.Background()); err != nil {
			t.Fatalf("Execute[%d]: %v", i, err)
		}
		payload := recvPayload(t, sub)
		if got, _ := payload["session_id"].(string); got != "session-minted-0" {
			t.Errorf("Execute[%d] payload session_id = %v, want session-minted-0 (reserved reuse)", i, payload["session_id"])
		}
	}
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls = %d, want exactly 1 (reserved session reused)", len(minter.calls))
	}
	row, ok := s.Store().Get("job-once")
	if !ok {
		t.Fatal("job-once missing from store")
	}
	if row.Target == nil || row.Target.SessionID != "session-minted-0" {
		t.Errorf("persisted Target.SessionID = %+v, want session-minted-0", row.Target)
	}
	// new_once must not write LastRunSessionID (that lane belongs to kind new).
	if row.LastRunSessionID != "" {
		t.Errorf("LastRunSessionID = %q, want empty for new_once", row.LastRunSessionID)
	}
}

func TestAgentJobMint_SessionKindUsesPinnedID(t *testing.T) {
	s, sub := newMintTestScheduler(t)
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)

	if _, err := s.ScheduleConfig(JobConfig{
		ID:       "job-sess",
		Name:     "Session Kind",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "pin me",
		},
		Target: &ScheduleTarget{Kind: TargetKindSession, SessionID: "session-pinned"},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	aj := agentJobFor(t, s, "job-sess")
	if err := aj.Execute(context.Background()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	payload := recvPayload(t, sub)
	if got, _ := payload["session_id"].(string); got != "session-pinned" {
		t.Errorf("payload session_id = %v, want session-pinned", payload["session_id"])
	}
	if len(minter.calls) != 0 {
		t.Errorf("minter calls = %d, want 0 for kind session", len(minter.calls))
	}
}

func TestAgentJobMint_NilMinterFailsVisibly(t *testing.T) {
	s, sub := newMintTestScheduler(t)
	// No SetSessionMinter call: the creating target must fail visibly.
	if _, err := s.ScheduleConfig(JobConfig{
		ID:       "job-nil",
		Name:     "Nil Minter",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "cannot deliver",
		},
		Target: &ScheduleTarget{Kind: TargetKindNew},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	aj := agentJobFor(t, s, "job-nil")
	err := aj.Execute(context.Background())
	if err == nil {
		t.Fatal("Execute with nil minter + kind new: want error, got nil")
	}
	if !strings.Contains(err.Error(), "no session minter") {
		t.Errorf("Execute error = %q, want it to name 'no session minter'", err)
	}
	// The C2 failure posture: NEVER a silent legacy-broadcast fallback.
	assertNoMessage(t, sub)
	// No receipt may be recorded for an unresolvable target.
	row, ok := s.Store().Get("job-nil")
	if !ok {
		t.Fatal("job-nil missing from store")
	}
	if row.DeliveryHistory != nil || row.LastDelivery != nil {
		t.Errorf("receipts recorded for failed mint: history=%v last=%v", row.DeliveryHistory, row.LastDelivery)
	}
}

func TestAgentJobMint_LegacyNilTargetUnchanged(t *testing.T) {
	// D2 pin: no Target and no TargetSessionID -> today's broadcast path,
	// payload must not carry a session_id key at all.
	msgBus := bus.New(nil, nil)
	cfg := JobConfig{
		ID:       "job-legacy",
		Name:     "Legacy",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "broadcast",
		},
	}
	job, err := NewAgentJob(cfg, msgBus)
	if err != nil {
		t.Fatalf("NewAgentJob: %v", err)
	}
	sub := msgBus.Subscribe("legacy-pin", "chat.request")
	defer msgBus.Unsubscribe(sub)

	if err := job.Execute(context.Background()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	payload := recvPayload(t, sub)
	if _, present := payload["session_id"]; present {
		t.Errorf("legacy broadcast payload carries session_id = %v, want absent", payload["session_id"])
	}
}

func TestAgentJobMint_SetSessionMinterNilGuard(t *testing.T) {
	// Repo typed-nil rule: a nil setter call must not wire anything — a
	// creating target then still fails visibly.
	s, sub := newMintTestScheduler(t)
	s.SetSessionMinter(nil)
	if s.sessionMinter != nil {
		t.Fatal("SetSessionMinter(nil) stored a minter")
	}

	if _, err := s.ScheduleConfig(JobConfig{
		ID:          "job-nilguard",
		Name:        "Nil Guard",
		Type:        JobTypeAgent,
		Schedule:    "@yearly",
		Enabled:     true,
		AgentConfig: &AgentJobConfig{Prompt: "no minter"},
		Target:      &ScheduleTarget{Kind: TargetKindNew},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	aj := agentJobFor(t, s, "job-nilguard")
	if aj.minter != nil {
		t.Fatal("job picked up a minter after SetSessionMinter(nil)")
	}
	if err := aj.Execute(context.Background()); err == nil {
		t.Fatal("Execute with nil minter: want error, got nil")
	}
	assertNoMessage(t, sub)
}

func TestAgentJobMint_SetterRefreshesExistingJobs(t *testing.T) {
	// Daemon ordering pin: jobs loaded/registered BEFORE the minter is
	// wired must still mint at fire time (boot loads persisted jobs, the
	// adapter is wired later in stage S22).
	s, sub := newMintTestScheduler(t)
	if _, err := s.ScheduleConfig(JobConfig{
		ID:          "job-late",
		Name:        "Late Wire",
		Type:        JobTypeAgent,
		Schedule:    "@yearly",
		Enabled:     true,
		AgentConfig: &AgentJobConfig{Prompt: "mint late"},
		Target:      &ScheduleTarget{Kind: TargetKindNew},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)

	aj := agentJobFor(t, s, "job-late")
	if aj.minter == nil {
		t.Fatal("already-registered job not refreshed by SetSessionMinter")
	}
	if err := aj.Execute(context.Background()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	payload := recvPayload(t, sub)
	if got, _ := payload["session_id"].(string); got != "session-minted-0" {
		t.Errorf("payload session_id = %v, want session-minted-0", payload["session_id"])
	}
}

func TestNewOnceReserveAtCreate(t *testing.T) {
	s, sub := newMintTestScheduler(t)
	minter := &fakeMinter{}
	s.SetSessionMinter(minter)

	if _, err := s.ScheduleConfig(JobConfig{
		ID:       "job-d9",
		Name:     "D9 Reserve",
		Type:     JobTypeAgent,
		Schedule: "@yearly",
		Enabled:  true,
		AgentConfig: &AgentJobConfig{
			Prompt: "reserved at create",
		},
		Target: &ScheduleTarget{Kind: TargetKindNewOnce, WorkspaceCwd: "/tmp/d9"},
	}); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}

	// Reservation happened at create — before any fire.
	row, ok := s.Store().Get("job-d9")
	if !ok {
		t.Fatal("job-d9 missing from store")
	}
	if row.Target == nil || row.Target.SessionID == "" {
		t.Fatalf("Target.SessionID empty after ScheduleConfig with minter: %+v", row.Target)
	}
	if len(minter.calls) != 1 {
		t.Fatalf("minter calls at create = %d, want exactly 1", len(minter.calls))
	}
	if minter.calls[0].Title != "D9 Reserve" {
		t.Errorf("mint Title = %q, want job name 'D9 Reserve'", minter.calls[0].Title)
	}
	if minter.calls[0].Origin != "daemon" {
		t.Errorf("mint Origin = %q, want daemon", minter.calls[0].Origin)
	}
	if minter.calls[0].Cwd != "/tmp/d9" {
		t.Errorf("mint Cwd = %q, want /tmp/d9", minter.calls[0].Cwd)
	}

	// First fire reuses the reserved id — no second mint.
	aj := agentJobFor(t, s, "job-d9")
	if err := aj.Execute(context.Background()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	payload := recvPayload(t, sub)
	if got, _ := payload["session_id"].(string); got != row.Target.SessionID {
		t.Errorf("fire payload session_id = %v, want reserved %v", payload["session_id"], row.Target.SessionID)
	}
	if len(minter.calls) != 1 {
		t.Errorf("minter calls after fire = %d, want 1 (create-time reservation reused)", len(minter.calls))
	}
}
