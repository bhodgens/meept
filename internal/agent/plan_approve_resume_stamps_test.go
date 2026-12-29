package agent

// Issue #324 pins: the approval-resume re-publish carries the per-turn
// loop stamp block (C6 posture / per-request model / turn difficulty).
//
// Bug class (from 64909b70e's known-residual note): a scheduler-stamped
// dispatch whose quick_plan contract parks at the approval gate re-enters
// execution via Dispatcher.planApproveResumer, which MINTS A FRESH TASK
// and re-publishes an orchestrator.plan PlanRequest. Pre-fix the
// re-publish carried none of the original dispatch's stamps: posture
// enforcement, the requested model, and the classified difficulty were
// silently dropped for the whole deferred run.
//
// Fix shape: ONE shared turnLoopStamps block (strategic.go, beside the
// Plan() merge site) written by BOTH the original dispatch lane
// (publishPlanRequest -> Plan merge) and the resume lane (park-time
// capture in routeToPlanWithOverride -> takeParkedTurnStamps applied to
// the re-published request). The pins below drive the REAL park + REAL
// resumer (not fixture re-implementations) and assert the resumed
// PlanRequest — and, end to end, the resumed task's metadata block —
// carry the same fields.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// parkAndCapture runs the production park lane: routeToPlanWithOverride
// with a quick_plan intent carrying ApprovalRequested, on a dispatch ctx
// stamped with the posture and the request model (the exact carrier the
// handler threads for a scheduler delivery). Returns the parked plan id.
func parkAndCapture(t *testing.T, d *Dispatcher, posture *tools.UnattendedPosture, requestModel string) string {
	t.Helper()
	ctx := context.Background()
	if posture != nil {
		ctx = ContextWithUnattendedPostureForDispatch(ctx, *posture)
	}
	ctx = ContextWithRequestModelForDispatch(ctx, requestModel)

	intent := quickPlanIntent()
	intent.SuggestedMode = IntentQuickPlan.SuggestedMode()
	intent.ApprovalRequested = true

	res, err := d.routeToPlanWithOverride(ctx, "ship the migration end to end", intent, "sess-324-park", false)
	if err != nil {
		t.Fatalf("routeToPlanWithOverride (park): %v", err)
	}
	if res.Plan == nil {
		t.Fatal("park produced no plan row")
	}
	return res.Plan.ID
}

// resumeAndCapturePlanRequest drives the production resume function and
// returns the PlanRequest it re-publishes on the orchestrator.plan topic.
func resumeAndCapturePlanRequest(t *testing.T, d *Dispatcher, planID string) PlanRequest {
	t.Helper()
	bus := d.taskRegistry.Bus()
	if bus == nil {
		t.Fatal("test rig has no bus")
	}
	sub := bus.Subscribe("test-324-resume", "orchestrator.plan")
	defer bus.Unsubscribe(sub)

	if err := d.planApproveResumer(context.Background(), planID); err != nil {
		t.Fatalf("planApproveResumer: %v", err)
	}
	select {
	case msg := <-sub.Channel:
		var req PlanRequest
		if err := json.Unmarshal(msg.Payload, &req); err != nil {
			t.Fatalf("unmarshal resumed plan request: %v", err)
		}
		return req
	case <-time.After(2 * time.Second):
		t.Fatal("planApproveResumer published no orchestrator.plan request")
	}
	return PlanRequest{}
}

// TestIssue324_ResumeRePublishCarriesStamps is the core pin: a parked
// scheduler job resumed through the production resumer re-publishes a
// PlanRequest carrying the SAME posture, request-model, and difficulty
// fields the original dispatch rode to the StrategicPlanner.Plan merge
// site. Revert probe: deleting the takeParkedTurnStamps/apply call in
// plan_approve_resume.go fails the posture and model assertions.
func TestIssue324_ResumeRePublishCarriesStamps(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	posture := &tools.UnattendedPosture{
		Source:      "scheduler",
		JobID:       "job-324",
		Permission:  "read-only",
		SessionRoot: "/tmp/324-root",
	}
	planID := parkAndCapture(t, d, posture, "local/user-requested-model")

	req := resumeAndCapturePlanRequest(t, d, planID)

	if req.Unattended == nil || *req.Unattended != *posture {
		t.Fatalf("resumed PlanRequest.Unattended = %+v, want the parked dispatch's posture %+v",
			req.Unattended, posture)
	}
	if req.RequestModel != "local/user-requested-model" {
		t.Errorf("resumed PlanRequest.RequestModel = %q, want local/user-requested-model", req.RequestModel)
	}
	// Difficulty parity with the dispatch lane: both sides derive over
	// the SAME frozen C11 row (quick_plan + requiresPlanning = 5), so
	// the resumed request must carry exactly what publishPlanRequest
	// would have published for the original dispatch.
	wantDiff := llm.DeriveDifficulty(IntentQuickPlan.SuggestedMode(), true, len("ship the migration end to end"))
	if req.Difficulty != wantDiff {
		t.Errorf("resumed PlanRequest.Difficulty = %d, want %d (frozen C11 quick_plan row)", req.Difficulty, wantDiff)
	}
	if req.Mode != "quick_plan" || req.Intent != string(IntentQuickPlan) {
		t.Errorf("resumed request shape drifted: mode=%q intent=%q", req.Mode, req.Intent)
	}
}

// TestIssue324_ResumeCarriesRecordedDifficulty pins bughunt C-11 on the REAL
// park + resume lane: the difficulty that travels is the RECORDED dispatch
// level, not the resume's own re-derivation. The park-time block is overwritten
// with a level the resume's derivation can never produce for this input
// (quick_plan + requiresPlanning derives 5 unconditionally), so the assertion
// cannot pass by coincidence — pre-fix the fill-only rule left the derived 5 in
// place and the carry was inert.
func TestIssue324_ResumeCarriesRecordedDifficulty(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)
	planID := parkAndCapture(t, d, nil, "")

	const recorded = 2
	derived := llm.DeriveDifficulty(IntentQuickPlan.SuggestedMode(), true, len("ship the migration end to end"))
	if recorded == derived {
		t.Fatalf("test premise broken: recorded level %d equals the derived level", recorded)
	}
	d.recordParkedTurnStamps(planID, turnLoopStamps{Difficulty: recorded})

	req := resumeAndCapturePlanRequest(t, d, planID)
	if req.Difficulty != recorded {
		t.Fatalf("resumed PlanRequest.Difficulty = %d, want the recorded %d (carry inert; derived would be %d)",
			req.Difficulty, recorded, derived)
	}
}

// TestIssue324_ResumeDifficultyFallsBackWhenRecordLost pins the other half of
// the C-11 contract: with no recorded block (daemon restart between park and
// approve) the resume keeps its own derived level — never zero, never garbage.
func TestIssue324_ResumeDifficultyFallsBackWhenRecordLost(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)
	planID := parkAndCapture(t, d, nil, "")

	// Drop the record the park just wrote: the resume must degrade to the
	// derived level, the pre-fix shape.
	d.takeParkedTurnStamps(planID)

	req := resumeAndCapturePlanRequest(t, d, planID)
	want := llm.DeriveDifficulty(IntentQuickPlan.SuggestedMode(), true, len("ship the migration end to end"))
	if req.Difficulty != want {
		t.Fatalf("resumed PlanRequest.Difficulty = %d, want the derived fallback %d", req.Difficulty, want)
	}
}

// TestIssue324_ResumeTaskMetadataCarriesStampBlock closes the loop: the
// resumed PlanRequest fed through the production StrategicPlanner.Plan
// lands the full merged block (model_override / turn_difficulty /
// unattended_posture) on the RESUMED task's metadata — the durable
// channel the step-job processor arms the loop from. This pins that the
// resume and the original dispatch share ONE merge implementation.
func TestIssue324_ResumeTaskMetadataCarriesStampBlock(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	posture := &tools.UnattendedPosture{
		Source:     "scheduler",
		JobID:      "job-324-meta",
		Permission: "workspace-write",
	}
	planID := parkAndCapture(t, d, posture, "local/resume-model")
	req := resumeAndCapturePlanRequest(t, d, planID)

	logger := slogDiscardLogger()
	store, err := newTestTaskStore(t.TempDir())
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	tsk := newTestTask("resumed c6 task", "ship the migration end to end")
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	req.TaskID = tsk.ID

	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
		Bus:       d.taskRegistry.Bus(),
		Logger:    logger,
	})
	_ = sp.Plan(context.Background(), req) // no planner LLM: merge sits at the head

	reloaded, gErr := store.GetByID(tsk.ID)
	if gErr != nil || reloaded == nil {
		t.Fatalf("reload task: %v", gErr)
	}
	var meta map[string]any
	if mErr := json.Unmarshal(reloaded.Metadata, &meta); mErr != nil {
		t.Fatalf("parse task metadata %s: %v", reloaded.Metadata, mErr)
	}
	if meta["model_override"] != "local/resume-model" {
		t.Errorf("resumed task metadata model_override = %v, want local/resume-model", meta["model_override"])
	}
	if diff, _ := meta["turn_difficulty"].(float64); int(diff) != req.Difficulty || req.Difficulty <= 0 {
		t.Errorf("resumed task metadata turn_difficulty = %v, want %d", meta["turn_difficulty"], req.Difficulty)
	}
	block, ok := meta["unattended_posture"].(map[string]any)
	if !ok {
		t.Fatalf("resumed task metadata missing unattended_posture block: %s", reloaded.Metadata)
	}
	if block["source"] != "scheduler" || block["job_id"] != "job-324-meta" || block["permission"] != "workspace-write" {
		t.Errorf("resumed posture block = %v, want scheduler/job-324-meta/workspace-write", block)
	}
	// The block parses back through the same fail-closed reader the
	// step-job processor uses.
	parsed, ok := UnattendedPostureFromTaskMetadata(reloaded.Metadata)
	if !ok || parsed.JobID != "job-324-meta" || parsed.Permission != "workspace-write" {
		t.Errorf("reader round-trip = %+v (ok=%v), want the armed posture", parsed, ok)
	}
}

// TestIssue324_InteractiveParkResumeStaysClean pins D2 on the resume
// lane: an interactive park (no ctx stamps) resumes with no posture and
// no model on the re-published request, and Plan writes no metadata
// block on the resumed task (only the derived difficulty, exactly like
// the pre-fix behavior).
func TestIssue324_InteractiveParkResumeStaysClean(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	planID := parkAndCapture(t, d, nil, "")
	req := resumeAndCapturePlanRequest(t, d, planID)

	if req.Unattended != nil {
		t.Errorf("interactive resume carried a posture: %+v", req.Unattended)
	}
	if req.RequestModel != "" {
		t.Errorf("interactive resume carried a request model: %q", req.RequestModel)
	}
	if req.Difficulty != llm.DeriveDifficulty(IntentQuickPlan.SuggestedMode(), true, len("ship the migration end to end")) {
		t.Errorf("interactive resume difficulty = %d, want the derived quick_plan row", req.Difficulty)
	}

	logger := slogDiscardLogger()
	store, err := newTestTaskStore(t.TempDir())
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	tsk := newTestTask("interactive resume task", "ship the migration end to end")
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	req.TaskID = tsk.ID
	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
		Bus:       d.taskRegistry.Bus(),
		Logger:    logger,
	})
	_ = sp.Plan(context.Background(), req)

	reloaded, gErr := store.GetByID(tsk.ID)
	if gErr != nil || reloaded == nil {
		t.Fatalf("reload task: %v", gErr)
	}
	raw := string(reloaded.Metadata)
	if strings.Contains(raw, "unattended_posture") || strings.Contains(raw, "model_override") {
		t.Errorf("interactive resume wrote stamp blocks it never carried: %s", raw)
	}
}

// TestIssue324_ParkedStampsConsumedOnce pins the delete-on-read contract:
// a re-drive after the resume must not re-apply a stale block (a second
// resume of a re-parked/re-driven row falls back to the derived shape),
// and an unknown plan id is a clean miss.
func TestIssue324_ParkedStampsConsumedOnce(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	stamps := turnLoopStamps{
		RequestModel: "local/once",
		Unattended:   &tools.UnattendedPosture{Source: "scheduler", JobID: "j-once", Permission: "read-only"},
		Difficulty:   llm.DeriveDifficulty("quick_plan", true, 100),
	}
	d.recordParkedTurnStamps("plan-once", stamps)

	got, ok := d.takeParkedTurnStamps("plan-once")
	if !ok || got.RequestModel != "local/once" || got.Unattended == nil {
		t.Fatalf("first take = %+v (ok=%v), want the recorded block", got, ok)
	}
	if _, ok := d.takeParkedTurnStamps("plan-once"); ok {
		t.Error("second take succeeded — the record must be consumed once")
	}
	if _, ok := d.takeParkedTurnStamps("plan-never-parked"); ok {
		t.Error("unknown plan id reported a record")
	}
}

// TestTurnLoopStampsToMetadataGuards pins the shared block's guards —
// the single source of truth both lanes now ride: a pre-existing parsed
// user directive outranks the request model, an unclassified difficulty
// never writes, a source-less posture never writes, and the interactive
// zero block writes nothing at all.
func TestTurnLoopStampsToMetadataGuards(t *testing.T) {
	// Directive wins over the request-level model.
	meta := turnLoopStamps{RequestModel: "local/requested"}.
		toMetadata(map[string]any{"model_override": "user/zai/glm-4.7"})
	if meta["model_override"] != "user/zai/glm-4.7" {
		t.Errorf("directive was clobbered: %v", meta["model_override"])
	}
	// Difficulty <= 0 inert; source-less posture inert.
	meta = turnLoopStamps{Difficulty: 0, Unattended: &tools.UnattendedPosture{}}.toMetadata(nil)
	if len(meta) != 0 {
		t.Errorf("inert stamps wrote keys: %v", meta)
	}
	// Zero block reports isZero (D2 skip).
	if !(turnLoopStamps{}).isZero() {
		t.Error("zero block not isZero")
	}
	if (turnLoopStamps{Unattended: &tools.UnattendedPosture{Source: "scheduler"}}).isZero() {
		t.Error("stamped posture reported isZero")
	}
	// applyTurnStampsToRequest: the RECORDED difficulty wins (contract delta,
	// bughunt C-11 — the old fill-only rule made the carry structurally inert
	// because the resume always pre-derives a level); an empty record keeps
	// the value the caller derived, and model/posture never overwrite a set
	// field.
	req := PlanRequest{Difficulty: 5}
	turnLoopStamps{Difficulty: 4, RequestModel: "local/x"}.applyTurnStampsToRequest(&req)
	if req.Difficulty != 4 {
		t.Errorf("recorded difficulty did not replace the derived one: %d", req.Difficulty)
	}
	if req.RequestModel != "local/x" {
		t.Errorf("recorded model did not fill the empty field: %q", req.RequestModel)
	}
	reqKeep := PlanRequest{Difficulty: 3, RequestModel: "local/keep"}
	turnLoopStamps{}.applyTurnStampsToRequest(&reqKeep)
	if reqKeep.Difficulty != 3 || reqKeep.RequestModel != "local/keep" {
		t.Errorf("empty record clobbered caller values: %+v", reqKeep)
	}
	// The resumed task row shape (task pkg) is unaffected by nil metadata
	// on the stamp pass — merge onto nil meta yields only carried keys.
	meta = turnLoopStamps{Difficulty: 5}.toMetadata(nil)
	if len(meta) != 1 || meta["turn_difficulty"] != 5 {
		t.Errorf("difficulty-only block = %v", meta)
	}
}

// TestIssue324_UndeliveredPublishKeepsParkedStamps pins B-04: the approve
// resume must not destroy the recorded stamp block when the re-publish never
// goes out. With no subscriber on orchestrator.plan the publish delivers to
// zero and returns nil; the recorded posture/model/difficulty must still be
// there for the next attempt.
// Revert probe: popping the block before Publish (the old delete-on-read
// take) makes the post-resume peek miss and this test fail.
func TestIssue324_UndeliveredPublishKeepsParkedStamps(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	posture := &tools.UnattendedPosture{
		Source:      "scheduler",
		JobID:       "job-b04",
		Permission:  "read-only",
		SessionRoot: "/tmp/b04-root",
	}
	planID := parkAndCapture(t, d, posture, "local/b04-model")

	// Deliberately no orchestrator.plan subscriber: delivered == 0.
	if err := d.planApproveResumer(context.Background(), planID); err != nil {
		t.Fatalf("planApproveResumer (undelivered publish): %v", err)
	}

	got, ok := d.peekParkedTurnStamps(planID)
	if !ok {
		t.Fatal("stamp block lost after an undelivered publish; the next attempt cannot re-apply posture/model/difficulty (B-04)")
	}
	if got.RequestModel != "local/b04-model" || got.Unattended == nil || got.Unattended.JobID != "job-b04" {
		t.Fatalf("kept stamps = %+v, want the parked block (model local/b04-model, posture job-b04)", got)
	}
}

// TestIssue324_DeliveredPublishConsumesParkedStamps pins the other half:
// once the re-publish is delivered the block is dropped, so a re-drive can
// never re-apply a stale posture/model/difficulty.
func TestIssue324_DeliveredPublishConsumesParkedStamps(t *testing.T) {
	d, _, _ := newAdoptFailureDispatcher(t, 0)

	posture := &tools.UnattendedPosture{
		Source:     "scheduler",
		JobID:      "job-b04-delivered",
		Permission: "read-only",
	}
	planID := parkAndCapture(t, d, posture, "local/b04-delivered")

	req := resumeAndCapturePlanRequest(t, d, planID)
	if req.RequestModel != "local/b04-delivered" {
		t.Fatalf("delivered request model = %q, want local/b04-delivered", req.RequestModel)
	}
	if _, ok := d.peekParkedTurnStamps(planID); ok {
		t.Fatal("stamp block survived a delivered publish; a re-drive would re-apply a stale block")
	}
}
