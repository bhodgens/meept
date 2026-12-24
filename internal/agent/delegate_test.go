package agent

// T2 gate (01-delegation/00T-tests.md): B1 child-registry type pins.
// Contract .hermes/contracts/01-delegation.md B1:
//   ChildState string ("pending"|"running"|"completed"|"interrupted"|"failed")
//   ChildRecord{ChildID, AgentID, ParentSessionID, Mode, State, Model,
//               Provider, ReasoningEffort, CreatedAt, Result, Err, Descriptor}
//   NewDelegateManager(reg *AgentRegistry, publisher func(string, any),
//                      cancelHook func(string) error) *DelegateManager
//   Spawn / Children / Lookup / Join.
//
// RED until leaf 01-spawn-async lands (symbols undefined).
// Fast unit gate: struct shape + registry transitions only; the live seam
// is the e2e suite (T1/T5/T6/T7).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

func TestChildRecord_StateTransitions(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })

	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "worker",
		Message: "say hi",
		Mode:    "spawn",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if res.ChildID == "" {
		t.Fatal("async spawn must return a child_id")
	}
	if res.Status != "running" {
		t.Fatalf("Spawn status = %q, want running (async)", res.Status)
	}

	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatalf("Lookup(%q) not found right after spawn", res.ChildID)
	}
	if rec.State != ChildStateRunning {
		t.Errorf("record state = %q, want running", rec.State)
	}
	if rec.ParentSessionID != "sess-parent" {
		t.Errorf("ParentSessionID = %q, want sess-parent", rec.ParentSessionID)
	}

	// Settle the child through the manager's test seam and re-read.
	mgr.SettleForTest(res.ChildID, ChildStateCompleted, "hi", "")
	rec, _ = mgr.Lookup(res.ChildID)
	if rec.State != ChildStateCompleted {
		t.Errorf("state after settle = %q, want completed", rec.State)
	}
	if rec.Result != "hi" {
		t.Errorf("Result = %q, want hi", rec.Result)
	}
	if rec.Err != "" {
		t.Errorf("Err = %q on completed child, want empty", rec.Err)
	}
}

func TestChildRecord_InterruptedAndFailedStates(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })

	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "worker", Message: "long task",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	if err := mgr.Cancel(res.ChildID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	rec, _ := mgr.Lookup(res.ChildID)
	if rec.State != ChildStateInterrupted {
		t.Errorf("state after cancel = %q, want interrupted", rec.State)
	}

	res2, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "worker", Message: "boom",
	}, "sess-parent")
	if err != nil {
		t.Fatalf("Spawn 2: %v", err)
	}
	mgr.SettleForTest(res2.ChildID, ChildStateFailed, "", "provider exploded")
	rec2, _ := mgr.Lookup(res2.ChildID)
	if rec2.State != ChildStateFailed {
		t.Errorf("state = %q, want failed", rec2.State)
	}
	if rec2.Err != "provider exploded" {
		t.Errorf("Err = %q, want provider exploded", rec2.Err)
	}
}

func TestDelegateManager_ChildrenFiltersByParent(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })

	if _, err := mgr.Spawn(context.Background(),
		DelegateRequest{AgentID: "w", Message: "a"}, "sess-a"); err != nil {
		t.Fatalf("spawn a: %v", err)
	}
	if _, err := mgr.Spawn(context.Background(),
		DelegateRequest{AgentID: "w", Message: "b"}, "sess-a"); err != nil {
		t.Fatalf("spawn b: %v", err)
	}
	if _, err := mgr.Spawn(context.Background(),
		DelegateRequest{AgentID: "w", Message: "c"}, "sess-b"); err != nil {
		t.Fatalf("spawn c: %v", err)
	}

	got := mgr.Children("sess-a")
	if len(got) != 2 {
		t.Errorf("Children(sess-a) = %d records, want 2", len(got))
	}
	for _, r := range got {
		if r.ParentSessionID != "sess-a" {
			t.Errorf("foreign record leaked into Children(sess-a): %q", r.ParentSessionID)
		}
	}
	if n := len(mgr.Children("sess-unknown")); n != 0 {
		t.Errorf("Children(unknown parent) = %d, want 0", n)
	}
}

func TestDelegateManager_LookupUnknownChild(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })
	if _, ok := mgr.Lookup("child-does-not-exist"); ok {
		t.Error("Lookup on unknown child returned ok=true")
	}
}

func TestDelegateManager_JoinBoundedWait(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })

	res, err := mgr.Spawn(context.Background(),
		DelegateRequest{AgentID: "w", Message: "settle soon"}, "sess-j")
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// Settle asynchronously, then Join must return the completed result.
	go func() {
		time.Sleep(50 * time.Millisecond)
		mgr.SettleForTest(res.ChildID, ChildStateCompleted, "done", "")
	}()

	joined, err := mgr.Join(context.Background(), "sess-j", res.ChildID, 5*time.Second)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if joined.Status != "completed" || joined.Response != "done" {
		t.Errorf("Join result = {status:%q response:%q}, want {completed done}",
			joined.Status, joined.Response)
	}

	// Join on an unsettled child with a tiny timeout must NOT hang forever.
	res2, _ := mgr.Spawn(context.Background(),
		DelegateRequest{AgentID: "w", Message: "never settles"}, "sess-j")
	if _, err := mgr.Join(context.Background(), "sess-j", res2.ChildID, 200*time.Millisecond); err == nil {
		t.Error("Join past its timeout returned nil error, want a deadline error")
	}
}

// --- per-child execution budget + stall stop-reason (2026-12-02) ------

func TestDelegate_SpawnBudgetValidationAndClamp(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })

	// Negative tool_calls / wall_minutes: visible failure, no child.
	res, err := mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "worker", Message: "x",
		Budget: &DelegateBudget{ToolCallBudget: -5},
	}, "sess-1")
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if res.Success {
		t.Error("negative budget must fail the spawn visibly")
	}
	if _, ok := mgr.Lookup(res.ChildID); ok && res.ChildID != "" {
		t.Error("failed spawn must not register a child")
	}

	// Oversized budget: clamped to the ceilings, child spawns.
	res, err = mgr.Spawn(context.Background(), DelegateRequest{
		AgentID: "worker", Message: "x",
		Budget: &DelegateBudget{ToolCallBudget: 999999, StallSeconds: 999999, WallMinutes: 15},
	}, "sess-1")
	if err != nil || !res.Success {
		t.Fatalf("Spawn clamped = %+v err %v", res, err)
	}
	rec, ok := mgr.Lookup(res.ChildID)
	if !ok {
		t.Fatal("child missing")
	}
	if rec.Budget == nil || rec.Budget.ToolCallBudget != maxDelegateToolBudget ||
		rec.Budget.StallSeconds != maxDelegateStallSeconds {
		t.Errorf("budget not clamped: %+v", rec.Budget)
	}
	if rec.Budget.WallMinutes != 15 {
		t.Errorf("WallMinutes = %d, want 15", rec.Budget.WallMinutes)
	}
}

func TestDelegate_BudgetContextRoundTrip(t *testing.T) {
	b := &DelegateBudget{StallSeconds: 120, ToolCallBudget: 50}
	ctx := ContextWithDelegateBudget(context.Background(), b)
	got := DelegateBudgetFromContext(ctx)
	if got == nil || *got != *b {
		t.Errorf("round trip = %+v, want %+v", got, b)
	}
	if DelegateBudgetFromContext(context.Background()) != nil {
		t.Error("unstamped context must read nil (legacy posture)")
	}
	// nil stamp is a no-op (byte-identical context).
	if v := ContextWithDelegateBudget(context.Background(), nil); v.Value(delegateBudgetKey{}) != nil {
		t.Error("nil budget must not stamp")
	}
}

func TestDelegate_SettleStallStopReason(t *testing.T) {
	for _, tc := range []struct {
		abort string
		want  StopReason
	}{
		{"llm_stalled", StopReasonStalled},
		{"tool_stalled", StopReasonStalled},
		{"budget_exceeded", StopReasonBudget},
		{"", StopReasonError},
	} {
		mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })
		res, err := mgr.Spawn(context.Background(), DelegateRequest{
			AgentID: "worker", Message: "x",
		}, "sess-1")
		if err != nil || !res.Success {
			t.Fatalf("Spawn: %+v %v", res, err)
		}
		rec, _ := mgr.Lookup(res.ChildID)
		conv := rec.ConversationID
		abort := tc.abort
		mgr.SetAbortReasonReader(func(id string) (string, bool) {
			if abort != "" && id == conv {
				return abort, true
			}
			return "", false
		})
		mgr.SettleForTest(res.ChildID, ChildStateFailed, "", "context canceled")
		settled, _ := mgr.Lookup(res.ChildID)
		if settled.StopReason != tc.want {
			t.Errorf("abort %q -> stop_reason %q, want %q", abort, settled.StopReason, tc.want)
		}
		if settled.AbortReason != tc.abort {
			t.Errorf("AbortReason = %q, want %q", settled.AbortReason, tc.abort)
		}
	}
}

func TestDelegate_ResultCarriesStalledReason(t *testing.T) {
	mgr := NewDelegateManager(nil, func(string, any) {}, func(string) error { return nil })
	res, _ := mgr.Spawn(context.Background(), DelegateRequest{AgentID: "worker", Message: "x"}, "s")
	rec, _ := mgr.Lookup(res.ChildID)
	conv := rec.ConversationID
	mgr.SetAbortReasonReader(func(id string) (string, bool) {
		if id == conv {
			return "llm_stalled", true
		}
		return "", false
	})
	mgr.SettleForTest(res.ChildID, ChildStateFailed, "", "context canceled")
	out, err := mgr.Join(context.Background(), "s", res.ChildID, time.Second)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if out.StopReason != StopReasonStalled {
		t.Errorf("result stop_reason = %q, want stalled", out.StopReason)
	}
	if out.Success {
		t.Error("a stalled child is not a success")
	}
}

// ---------------------------------------------------------------------------
// C7 delegated-agent guard (leaf 02-manage-surface/03): a delegated child
// turn's tool dispatch refuses every "scheduling"-category tool at the
// executor boundary with the frozen token; top-level and non-scheduling
// turns are byte-identical.
// ---------------------------------------------------------------------------

// stubCategorizedTool is a counting executor test double with an explicit
// category (the agent package cannot import builtin's real scheduler tools
// — import cycle, delegate.go cache.go:37-38 note; the census stubs the
// category per the leaf doc).
type stubCategorizedTool struct {
	name     string
	category string
	runs     *int
}

func (t *stubCategorizedTool) Name() string        { return t.name }
func (t *stubCategorizedTool) Description() string { return "c7 census stub" }
func (t *stubCategorizedTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object", Properties: map[string]llm.ParameterProperty{}}
}
func (t *stubCategorizedTool) Category() string                      { return t.category }
func (t *stubCategorizedTool) IsReadOnly(map[string]any) bool        { return false }
func (t *stubCategorizedTool) IsConcurrencySafe(map[string]any) bool { return true }
func (t *stubCategorizedTool) TimeoutMs() time.Duration              { return 0 }
func (t *stubCategorizedTool) Execute(_ context.Context, _ map[string]any) (any, error) {
	*t.runs++
	return map[string]any{"ran": t.name}, nil
}

func newC7Executor(t *testing.T, names []string, category string, runs *int) *Executor {
	t.Helper()
	registry := NewPlaceholderToolRegistry()
	for _, n := range names {
		registry.Register(&stubCategorizedTool{name: n, category: category, runs: runs})
	}
	return NewExecutor(registry, pkgsecurity.NewPermissionChecker(pkgsecurity.Config{}))
}

func c7Call(name string) llm.ToolCall {
	args, _ := json.Marshal(map[string]any{"name": "x"})
	return llm.ToolCall{
		ID:   "call_c7",
		Type: "function",
		Function: llm.ToolCallFunction{
			Name:      name,
			Arguments: string(args),
		},
	}
}

// TestDelegatedSession_RefusesSchedulingCategory: depth-stamped ctx +
// scheduling category => refusal BEFORE the tool body (runs stays 0) with
// the verbatim token.
func TestDelegatedSession_RefusesSchedulingCategory(t *testing.T) {
	runs := 0
	e := newC7Executor(t, []string{"sched_stub"}, "scheduling", &runs)
	ctx := contextWithDelegateDepth(context.Background(), 1)

	res := e.Execute(ctx, c7Call("sched_stub"))
	if res.Success {
		t.Fatal("delegated child executed a scheduling tool")
	}
	if !strings.Contains(res.Error, "not_available_for_delegated_agents") {
		t.Errorf("refusal lacks the frozen token: %q", res.Error)
	}
	if !strings.Contains(res.Error, "sched_stub") {
		t.Errorf("refusal does not name the tool: %q", res.Error)
	}
	if runs != 0 {
		t.Errorf("tool body ran %d times, want 0 (refusal is PRE-execution)", runs)
	}
}

// TestDelegatedSession_TopLevelUnaffected: depth 0 (no stamp) => today's
// behavior, byte-identical (the block is unreachable). The stub carries a
// census name so the base checker resolves its action (unknown stub names
// deny on the pre-existing "Unknown action" path, not this gate).
func TestDelegatedSession_TopLevelUnaffected(t *testing.T) {
	runs := 0
	e := newC7Executor(t, []string{"schedule_create"}, "scheduling", &runs)
	res := e.Execute(context.Background(), c7Call("schedule_create"))
	if !res.Success {
		t.Errorf("top-level scheduling call refused: %s", res.Error)
	}
	if runs != 1 {
		t.Errorf("tool ran %d times, want 1", runs)
	}
}

// TestDelegatedSession_NonSchedulingCategoryUnaffected: a "general"-
// category tool executes even at depth 2 (the category match is exact;
// tools.GetCategory's fallback can never trip it).
func TestDelegatedSession_NonSchedulingCategoryUnaffected(t *testing.T) {
	runs := 0
	e := newC7Executor(t, []string{"file_read"}, "general", &runs)
	ctx := contextWithDelegateDepth(context.Background(), 2)
	res := e.Execute(ctx, c7Call("file_read"))
	if !res.Success {
		t.Errorf("non-scheduling tool refused under depth: %s", res.Error)
	}
	if runs != 1 {
		t.Errorf("tool ran %d times, want 1", runs)
	}
}

// TestDelegatedSession_SchedulingCategoryCensus is master F6's executor-
// guard row: EVERY registered scheduling-family name (the 13 after
// leaves 01+02: create/list/get/delete/pause/resume/run_now, cron_create,
// schedule_update, schedule_history, job_start/status/stop — all verified
// Category()=="scheduling" in internal/tools/builtin) refuses under a
// child ctx and runs under depth 0. Category-keyed, so the census lists
// intent; a future category member is covered by the gate itself.
func TestDelegatedSession_SchedulingCategoryCensus(t *testing.T) {
	census := []string{
		"schedule_create", "schedule_update", "schedule_list", "schedule_get",
		"schedule_delete", "schedule_pause", "schedule_resume",
		"schedule_run_now", "cron_create", "schedule_history",
		"job_start", "job_status", "job_stop",
	}
	if len(census) != 13 {
		t.Fatalf("census = %d names, want 13", len(census))
	}
	runs := 0
	e := newC7Executor(t, census, "scheduling", &runs)

	for _, name := range census {
		res := e.Execute(contextWithDelegateDepth(context.Background(), 1), c7Call(name))
		if res.Success || !strings.Contains(res.Error, "not_available_for_delegated_agents") {
			t.Errorf("census %s under child ctx: %+v", name, res)
		}
	}
	if runs != 0 {
		t.Errorf("census tools ran %d times under child ctx, want 0", runs)
	}

	// Depth 0: every name reaches its normal path (stub ran).
	runs = 0
	e2 := newC7Executor(t, census, "scheduling", &runs)
	for _, name := range census {
		res := e2.Execute(context.Background(), c7Call(name))
		if !res.Success {
			t.Errorf("top-level census %s refused: %s", name, res.Error)
		}
	}
	if runs != len(census) {
		t.Errorf("top-level census ran %d times, want %d", runs, len(census))
	}
}

// TestDelegatedSession_ComposesWithUnattendedPosture: with BOTH a depth
// stamp and a read-only posture, the identity (C7) refusal wins — the
// parent-capability message is the actionable one (leaf 03/02's Notes
// composition adjudication).
func TestDelegatedSession_ComposesWithUnattendedPosture(t *testing.T) {
	runs := 0
	e := newC7Executor(t, []string{"schedule_create"}, "scheduling", &runs)
	ctx := tools.ContextWithUnattendedPosture(
		contextWithDelegateDepth(context.Background(), 1),
		tools.UnattendedPosture{Source: "scheduler", Permission: "read-only"})
	res := e.Execute(ctx, c7Call("schedule_create"))
	if res.Success {
		t.Fatal("call executed")
	}
	if !strings.Contains(res.Error, "not_available_for_delegated_agents") {
		t.Errorf("C7 token lost under a stacked posture: %q", res.Error)
	}
	if strings.Contains(res.Error, "tool_not_permitted_unattended_read_only") {
		t.Errorf("posture refusal shadowed the identity refusal: %q", res.Error)
	}
}
