package agent

// C6 multi-lane posture pins (leaf 03-unattended-perms follow-up). The
// unattended posture used to arm ONLY on the handler's direct-loop path;
// with multiagent.enabled (the daemon default) scheduler chat.requests
// classified into dispatcher lanes bypassed enforcement entirely. These
// pins lock the dual-lane fix, mirroring the RequestModel travel:
//
//   - ctx stamp: handler threads posture -> ClassifyAndRoute ctx ->
//     DispatchResult.Unattended (deferred stamp covers every lane)
//   - sync lane: RouteToAgent arms the EXECUTING loop one-shot (set +
//     deferred zero-clear), like the direct path's arm; handoff hops
//     inherit the posture
//   - async lane: posture rides publishPlanRequest -> PlanRequest flat
//     wire fields (RequestModel/Difficulty siblings) -> StrategicPlanner
//     merges an unattended_posture block onto the task metadata (the
//     same channel model_override/turn_difficulty use)
//   - D2: an interactive dispatch stamps nothing — unstamped ctx leaves
//     every result byte-identical, RouteToAgent never arms, no metadata
//     block is written.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
)

// postureObservingChatter records the executing loop's posture at the
// loop boundary (during the run): executeToolCallsUngated threads
// l.GetUnattendedPosture() onto the tool context, so what the chatter
// reads is what the executor posture gate sees.
type postureObservingChatter struct {
	loop       *AgentLoop
	seenDuring []tools.UnattendedPosture
}

func (m *postureObservingChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	if m.loop != nil {
		m.seenDuring = append(m.seenDuring, m.loop.GetUnattendedPosture())
		if m.loop.stateMachine != nil {
			_ = m.loop.stateMachine.Transition(StateIdle, "test_chatter_reset", map[string]any{})
		}
	}
	return &llm.Response{Content: "posture probe reply", Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (m *postureObservingChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, msgs, opts...)
}

func (m *postureObservingChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "posture-observing-chatter"}
}

// newRoutePostureDispatcher wires the real RouteToAgent chain: task
// registry, chat agent, capturing chatter. With no session store wired,
// resolveAgent falls through to the registry singleton loop — the loop
// the pre-fix dispatcher lane never armed.
func newRoutePostureDispatcher(t *testing.T) (*Dispatcher, *postureObservingChatter, *AgentLoop) {
	t.Helper()

	logger := slogDiscardLogger()
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, nil), logger)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	registry := NewAgentRegistry(RegistryConfig{Logger: logger})
	if err := registry.RegisterSpec(&AgentSpec{
		ID:   config.AgentIDChat,
		Name: "chat",
		Role: "executor",
	}); err != nil {
		t.Fatalf("RegisterSpec: %v", err)
	}
	template, terr := registry.Get(config.AgentIDChat)
	if terr != nil || template == nil {
		t.Fatalf("registry template: %v", terr)
	}
	chatter := &postureObservingChatter{loop: template}
	template.llm = chatter

	d := NewDispatcher(DispatcherConfig{
		Registry:     registry,
		TaskStore:    reg.Store(),
		TaskRegistry: reg,
		Logger:       logger,
	})
	return d, chatter, template
}

// The scheduler posture on the result must arm the EXECUTING loop for the
// sync RouteToAgent lane: observed set DURING the run and cleared after —
// the same one-shot idiom as the handler direct path.
func TestRouteToAgent_ArmsSchedulerPostureOneShot(t *testing.T) {
	d, chatter, loop := newRoutePostureDispatcher(t)

	result := &DispatchResult{
		AgentID:       config.AgentIDChat,
		Intent:        &Intent{Type: string(IntentChat), Summary: "c6 sync lane probe"},
		OriginalInput: "c6 sync lane probe",
		Unattended: &tools.UnattendedPosture{
			Source:      "scheduler",
			JobID:       "job-c6-sync",
			Permission:  "read-only",
			SessionRoot: "/tmp/c6-root",
		},
	}

	if _, err := d.RouteToAgent(context.Background(), result, "sess-c6-sync"); err != nil {
		t.Fatalf("RouteToAgent: %v", err)
	}
	if len(chatter.seenDuring) == 0 {
		t.Fatal("no LLM call captured — the loop never ran")
	}
	for i, p := range chatter.seenDuring {
		if p.Source != "scheduler" || p.JobID != "job-c6-sync" || p.Permission != "read-only" || p.SessionRoot != "/tmp/c6-root" {
			t.Errorf("call %d: loop posture during run = %+v, want the armed scheduler posture", i, p)
		}
	}
	// One-shot: after the route the shared loop must not latch the posture.
	if after := loop.GetUnattendedPosture(); after.Source != "" {
		t.Errorf("loop posture after RouteToAgent = %+v, want zero (the deferred clear must run — a latched posture poisons later interactive turns on the shared loop)", after)
	}
}

// D2: a result without posture (every interactive dispatch) must not
// touch the loop's posture state at all.
func TestRouteToAgent_NoPostureLeavesLoopUnarmed(t *testing.T) {
	d, chatter, loop := newRoutePostureDispatcher(t)

	result := &DispatchResult{
		AgentID:       config.AgentIDChat,
		Intent:        &Intent{Type: string(IntentChat), Summary: "interactive chat"},
		OriginalInput: "interactive chat",
	}
	if _, err := d.RouteToAgent(context.Background(), result, "sess-c6-interactive"); err != nil {
		t.Fatalf("RouteToAgent: %v", err)
	}
	if len(chatter.seenDuring) == 0 {
		t.Fatal("no LLM call captured")
	}
	for i, p := range chatter.seenDuring {
		if p.Source != "" {
			t.Errorf("call %d: interactive turn armed a posture on the shared loop: %+v", i, p)
		}
	}
	if got := loop.GetUnattendedPosture(); got.Source != "" {
		t.Errorf("loop posture after interactive route = %+v, want zero", got)
	}
}

// The dispatch-ctx carrier: a posture with a Source stamps, the zero
// posture is a no-op (every interactive ctx stays unchanged), and the
// parent is never mutated.
func TestUnattendedDispatchContext_RoundTrip(t *testing.T) {
	base := context.Background()

	if _, ok := UnattendedPostureFromDispatchContext(base); ok {
		t.Error("bare ctx unexpectedly carries a dispatch posture")
	}
	// Zero posture (interactive request): ctx unchanged.
	if got := ContextWithUnattendedPostureForDispatch(base, tools.UnattendedPosture{}); got != base {
		t.Error("zero posture mutated the dispatch ctx")
	}

	posture := tools.UnattendedPosture{Source: "scheduler", JobID: "job-1", Permission: "read-only"}
	stamped := ContextWithUnattendedPostureForDispatch(base, posture)
	if stamped == base {
		t.Fatal("scheduler posture did not stamp the ctx")
	}
	got, ok := UnattendedPostureFromDispatchContext(stamped)
	if !ok || got != posture {
		t.Errorf("stamped posture = %+v (ok=%v), want %+v", got, ok, posture)
	}
	if _, ok := UnattendedPostureFromDispatchContext(base); ok {
		t.Error("stamping leaked into the parent ctx")
	}
}

// The ctx threading seam preserves end-to-end: a posture stamped before
// ClassifyAndRoute rides the classification ctx down onto the
// DispatchResult (the route the handler takes — the scheduler delivery's
// ctx reaches ClassifyAndRoute unchanged, the deferred stamp covers every
// early-return lane).
func TestClassifyAndRoute_CarriesCtxPosture(t *testing.T) {
	d, _ := requestModelTestDispatcher(t)

	ctx := ContextWithUnattendedPostureForDispatch(context.Background(),
		tools.UnattendedPosture{Source: "scheduler", JobID: "job-ctx", Permission: "read-only"})

	res, err := d.ClassifyAndRoute(ctx, "please write some code for me", "sess-c6-ctx", nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute: %v", err)
	}
	if res == nil {
		t.Fatal("nil DispatchResult")
	}
	if res.Unattended == nil || res.Unattended.JobID != "job-ctx" {
		t.Fatalf("DispatchResult.Unattended = %+v, want the ctx-stamped posture to ride the result", res.Unattended)
	}

	// An unstamped ctx leaves the field nil (D2: interactive lane), and
	// the posture never reaches user-facing JSON.
	res2, err := d.ClassifyAndRoute(context.Background(), "please write some code for me", "sess-c6-ctx2", nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute (unstamped): %v", err)
	}
	if res2.Unattended != nil {
		t.Errorf("unstamped dispatch carried a posture: %+v", res2.Unattended)
	}
	raw, mErr := json.Marshal(res)
	if mErr != nil {
		t.Fatalf("marshal: %v", mErr)
	}
	if strings.Contains(string(raw), "nattended") {
		t.Errorf("DispatchResult JSON leaks unattended posture: %s", raw)
	}
}

// Async lane part 1: publishPlanRequest must copy the result's posture
// onto the PlanRequest (Unattended *tools.UnattendedPosture) — and it
// must survive the bus JSON round-trip the orchestrator decodes (the
// channel RequestModel/Difficulty use).
func TestPublishPlanRequest_CarriesPosture(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	sub := msgBus.Subscribe("test", "orchestrator.plan")
	defer msgBus.Unsubscribe(sub)

	handler := NewChatHandler(nil, nil, msgBus, slogDiscardLogger())

	posture := tools.UnattendedPosture{Source: "scheduler", JobID: "job-async", Permission: "workspace-write", SessionRoot: "/tmp/j"}
	result := &DispatchResult{
		Task:       &task.Task{ID: "task-posture-1", Description: "async c6 probe"},
		AgentID:    "planner",
		Intent:     &Intent{Type: "code", Summary: "s"},
		Unattended: &posture,
	}
	handler.publishPlanRequest(result, "sess-posture")

	select {
	case msg := <-sub.Channel:
		var req PlanRequest
		if err := json.Unmarshal(msg.Payload, &req); err != nil {
			t.Fatalf("unmarshal plan request: %v", err)
		}
		if req.Unattended == nil || *req.Unattended != posture {
			t.Fatalf("PlanRequest.Unattended after bus round-trip = %+v, want %+v", req.Unattended, posture)
		}
	default:
		t.Fatal("publishPlanRequest published nothing")
	}
}

// Async lane part 2: StrategicPlanner.Plan merges the posture into the
// task's metadata under unattended_posture — the SAME storage channel as
// model_override/turn_difficulty the step-job processor reads — so the
// durable task row carries the posture to the step loop.
func TestStrategicPlan_MergesPostureIntoTaskMetadata(t *testing.T) {
	logger := slogDiscardLogger()
	store, err := newTestTaskStore(t.TempDir())
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	tsk := newTestTask("c6 posture task", "probe the async lane")
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}

	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
		Bus:       bus.New(nil, logger),
		Logger:    logger,
	})
	// No planner LLM chatter: the merge sits at the head of Plan (beside
	// the model_override/difficulty merges) and persists BEFORE any
	// decomposition, so the later failure still pins the merge.
	_ = sp.Plan(context.Background(), PlanRequest{
		TaskID:     tsk.ID,
		SessionID:  "sess-meta",
		Input:      "probe the async lane",
		Unattended: &tools.UnattendedPosture{Source: "scheduler", JobID: "job-meta", Permission: "read-only"},
	})

	reloaded, gErr := store.GetByID(tsk.ID)
	if gErr != nil || reloaded == nil {
		t.Fatalf("reload task: %v", gErr)
	}
	var meta map[string]any
	if mErr := json.Unmarshal(reloaded.Metadata, &meta); mErr != nil {
		t.Fatalf("parse task metadata %s: %v", reloaded.Metadata, mErr)
	}
	block, ok := meta["unattended_posture"].(map[string]any)
	if !ok {
		t.Fatalf("task metadata missing unattended_posture block: %s", reloaded.Metadata)
	}
	if block["source"] != "scheduler" || block["job_id"] != "job-meta" || block["permission"] != "read-only" {
		t.Errorf("metadata posture block = %v, want scheduler/job-meta/read-only", block)
	}
}

// A posture-less (interactive) plan request writes no metadata block:
// the async lane stays byte-identical for every non-scheduler dispatch
// (D2), and a nil posture never deletes a block a prior write left.
func TestStrategicPlan_NoPostureWritesNoMetadata(t *testing.T) {
	logger := slogDiscardLogger()
	store, err := newTestTaskStore(t.TempDir())
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	tsk := newTestTask("c6 clean task", "interactive probe")
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
		Bus:       bus.New(nil, logger),
		Logger:    logger,
	})
	_ = sp.Plan(context.Background(), PlanRequest{
		TaskID:    tsk.ID,
		SessionID: "sess-clean",
		Input:     "interactive probe",
	})

	reloaded, gErr := store.GetByID(tsk.ID)
	if gErr != nil || reloaded == nil {
		t.Fatalf("reload task: %v", gErr)
	}
	if strings.Contains(string(reloaded.Metadata), "unattended_posture") {
		t.Errorf("interactive plan wrote an unattended_posture block: %s", reloaded.Metadata)
	}
}

// The metadata block parses back into the enforcement posture — the
// shape the daemon step-job processor arms the task-scoped loop from.
// Junk/non-map shapes fail closed (not a posture, not a panic).
func TestUnattendedPostureFromTaskMetadata(t *testing.T) {
	good := json.RawMessage(`{"unattended_posture":{"source":"scheduler","job_id":"j9","permission":"read-only","session_root":"/tmp/r"}}`)
	p, ok := UnattendedPostureFromTaskMetadata(good)
	if !ok || p.Source != "scheduler" || p.JobID != "j9" || p.Permission != "read-only" || p.SessionRoot != "/tmp/r" {
		t.Errorf("parsed posture = %+v (ok=%v), want the full block", p, ok)
	}

	for _, bad := range []json.RawMessage{
		nil,
		json.RawMessage(`{}`),
		json.RawMessage(`{"unattended_posture":"scheduler"}`),
		json.RawMessage(`{"unattended_posture":{"source":""}}`),
		json.RawMessage(`not json`),
	} {
		if p2, ok2 := UnattendedPostureFromTaskMetadata(bad); ok2 || p2.Source != "" {
			t.Errorf("bad metadata %s parsed to %+v (ok=%v), want fail-closed zero", bad, p2, ok2)
		}
	}
}
