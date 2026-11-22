package plan

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// setupTestManager creates a PlanManager backed by a temporary SQLite store
// with nil bus and nil taskCreator.
func setupTestManager(t *testing.T) *PlanManager {
	t.Helper()
	logger := slog.Default()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, err := NewSQLiteStore(dbPath, logger)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg := config.PlansConfig{
		Mode: "threshold",
		Threshold: config.PlansThresholdConfig{
			MinSteps:           3,
			ComplexityKeywords: []string{"refactor", "migrate", "implement"},
			AlwaysPlanIntents:  []string{"plan", "implement", "build"},
		},
		Storage: config.PlansStorageConfig{
			DefaultPath:      "docs/plans",
			FilenameTemplate: "{{slug}}.md",
		},
		Approval: config.PlansApprovalConfig{
			RequireApproval: true,
			AllowRevision:   true,
			MaxRevisions:    3,
		},
		Confirmation: config.PlansConfirmationConfig{
			RequireSignoff: true,
		},
	}

	return NewPlanManager(store, nil, cfg, nil, logger)
}

// setupTestManagerWithDir is like setupTestManager but returns the temp dir
// so tests can inspect files on disk.
func setupTestManagerWithDir(t *testing.T) (*PlanManager, string) {
	t.Helper()
	logger := slog.Default()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, err := NewSQLiteStore(dbPath, logger)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg := config.PlansConfig{
		Mode: "threshold",
		Threshold: config.PlansThresholdConfig{
			MinSteps:           3,
			ComplexityKeywords: []string{"refactor", "migrate", "implement"},
			AlwaysPlanIntents:  []string{"plan", "implement", "build"},
		},
		Storage: config.PlansStorageConfig{
			DefaultPath:      "docs/plans",
			FilenameTemplate: "{{slug}}.md",
		},
		Approval: config.PlansApprovalConfig{
			RequireApproval: true,
			AllowRevision:   true,
			MaxRevisions:    3,
		},
		Confirmation: config.PlansConfirmationConfig{
			RequireSignoff: true,
		},
	}

	return NewPlanManager(store, nil, cfg, nil, logger), dir
}

// --------------------------------------------------------------------------
// Tests
// --------------------------------------------------------------------------

func TestManagerCreatePlan(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	plan, err := mgr.CreatePlan(ctx, "Refactor Auth System", "Refactor the auth module", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}

	// State should be draft after creation (planning -> draft transition).
	if plan.State != StateDraft {
		t.Errorf("state after create: got %q, want %q", plan.State, StateDraft)
	}

	// Plan file should exist on disk.
	if plan.FilePath == "" {
		t.Fatal("FilePath should not be empty")
	}

	// Verify the file path follows expected pattern.
	expectedSlug := "refactor-auth-system.md"
	gotBase := filepath.Base(plan.FilePath)
	if gotBase != expectedSlug {
		t.Errorf("file basename: got %q, want %q", gotBase, expectedSlug)
	}

	// Verify plan is retrievable from store by ID.
	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if got.State != StateDraft {
		t.Errorf("stored state: got %q, want %q", got.State, StateDraft)
	}

	// Verify session is linked.
	plans, err := mgr.store.GetPlansForSession(ctx, "sess-001")
	if err != nil {
		t.Fatalf("GetPlansForSession: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("plans for session: got %d, want 1", len(plans))
	}
	if plans[0].ID != plan.ID {
		t.Errorf("linked plan ID: got %q, want %q", plans[0].ID, plan.ID)
	}
}

func TestManagerCreatePlanSlugCollisionDisambiguates(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	first, err := mgr.CreatePlan(ctx, "Refactor Auth System", "first", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("first CreatePlan: %v", err)
	}
	second, err := mgr.CreatePlan(ctx, "Refactor Auth System", "second", "proj-1", dir, "sess-002")
	if err != nil {
		t.Fatalf("second CreatePlan (same title): %v", err)
	}

	if first.FilePath == second.FilePath {
		t.Fatalf("same-title plans share a file path %q; the second CreatePlan clobbers the first", first.FilePath)
	}
	if first.ID == second.ID {
		t.Fatal("plan IDs should differ")
	}

	// The first plan's meta must be untouched: the original plan_id is
	// still on disk and the second plan's ID is not in the first file.
	firstData, err := os.ReadFile(first.FilePath)
	if err != nil {
		t.Fatalf("read first plan file: %v", err)
	}
	if !strings.Contains(string(firstData), "- plan_id: "+first.ID) {
		t.Errorf("first plan file lost its own plan_id; got:\n%s", firstData)
	}
	if strings.Contains(string(firstData), second.ID) {
		t.Errorf("first plan file was overwritten with the second plan's meta:\n%s", firstData)
	}

	// The second plan lands on a -2 disambiguated name.
	wantSecond := filepath.Join(filepath.Dir(first.FilePath), "refactor-auth-system-2.md")
	if second.FilePath != wantSecond {
		t.Errorf("second plan path: got %q, want %q", second.FilePath, wantSecond)
	}
	secondData, err := os.ReadFile(second.FilePath)
	if err != nil {
		t.Fatalf("read second plan file: %v", err)
	}
	if !strings.Contains(string(secondData), "- plan_id: "+second.ID) {
		t.Errorf("second plan file does not carry its plan_id; got:\n%s", secondData)
	}
}

// TestManagerCreatePlan_ConcurrentSameTitleNeverClobbers (bughunt M1) is the pin
// the sequential collision test could not provide.
//
// TestManagerCreatePlanSlugCollisionDisambiguates calls CreatePlan twice in
// sequence, so it passes against the OLD stat-then-write loop: the second call
// observed the first file already on disk. Two CONCURRENT calls both observe
// "missing" and both pick the same suffix, so both write the same path — the
// exact clobber the guard exists to prevent, just at a narrower window. This
// test runs them in parallel and asserts every plan gets its own file and keeps
// its own plan_id on disk.
func TestManagerCreatePlan_ConcurrentSameTitleNeverClobbers(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	const n = 8
	start := make(chan struct{})
	paths := make([]string, n)
	ids := make([]string, n)
	errs := make([]error, n)

	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start // release the herd so the calls genuinely race
			p, err := mgr.CreatePlan(ctx, "Refactor Auth System", "desc", "proj-1", dir, fmt.Sprintf("sess-%03d", i))
			if err != nil {
				errs[i] = err
				return
			}
			paths[i] = p.FilePath
			ids[i] = p.ID
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("CreatePlan[%d]: %v", i, err)
		}
	}

	seen := make(map[string]int, n)
	for i, p := range paths {
		if prev, dup := seen[p]; dup {
			t.Fatalf("plans %d and %d share file path %q; one clobbers the other", prev, i, p)
		}
		seen[p] = i
	}

	// Every plan's own plan_id must survive on disk: the clobber's signature is
	// one file carrying another plan's meta.
	for i, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read plan file %s: %v", p, err)
		}
		if !strings.Contains(string(data), "- plan_id: "+ids[i]) {
			t.Errorf("plan file %s does not carry plan %d's own plan_id; got:\n%s", p, i, data)
		}
	}
}

func TestManagerApproveFlow(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	// Create a plan.
	plan, err := mgr.CreatePlan(ctx, "Migrate Database", "Migrate from Postgres to SQLite", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if plan.State != StateDraft {
		t.Fatalf("state after create: got %q, want %q", plan.State, StateDraft)
	}

	// Submit the plan (draft -> pending_approval).
	if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
		t.Fatalf("SubmitPlan: %v", err)
	}
	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after submit: %v", err)
	}
	if got.State != StatePendingApproval {
		t.Errorf("state after submit: got %q, want %q", got.State, StatePendingApproval)
	}

	// Approve the plan. taskCreator is nil, so Synthesize fails before the
	// claim. That post-commit failure is non-fatal: ApprovePlan returns nil
	// and the plan stays StateApproved. runSynthesisReclaimPass retries
	// synthesis for approved plans that have no task.
	if err := mgr.ApprovePlan(ctx, plan.ID, "sess-001", "reviewer"); err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}
	got, err = mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after approve: %v", err)
	}
	if got.State != StateApproved {
		t.Errorf("state after approve (synthesis failed): got %q, want %q", got.State, StateApproved)
	}
	t.Logf("ApprovePlan err=<nil> state=%s", got.State)
}

// TestApprovePlanSynthesisErrorKeepsApproval pins a task creator that returns
// an error: ApprovePlan still returns nil, the approval stands (signoff row
// and ApprovedBy), and the plan is StateApproved. runSynthesisReclaimPass
// retries synthesis for that approved-with-no-task residue.
func TestApprovePlanSynthesisErrorKeepsApproval(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()
	mgr.taskCreator = &countingCreator{alwaysFailPar: true}

	plan, err := mgr.CreatePlan(ctx, "Failing Synthesis", "creator returns an error", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	seedExpandablePhase(t, mgr, plan.ID)
	if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
		t.Fatalf("SubmitPlan: %v", err)
	}

	if err := mgr.ApprovePlan(ctx, plan.ID, "sess-001", "reviewer"); err != nil {
		t.Fatalf("ApprovePlan: %v; synthesis failure after a committed approval must not fail the call", err)
	}

	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after approve: %v", err)
	}
	if got.State != StateApproved {
		t.Errorf("state after approve (synthesis failed): got %q, want %q", got.State, StateApproved)
	}
	if got.ApprovedBy != "reviewer" {
		t.Errorf("ApprovedBy = %q, want %q", got.ApprovedBy, "reviewer")
	}

	signoffs, err := mgr.store.GetSignoffs(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetSignoffs: %v", err)
	}
	found := false
	for _, so := range signoffs {
		if so.Action == "approved" && so.By == "reviewer" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected an approved signoff from reviewer")
	}
	t.Logf("ApprovePlan err=<nil> state=%s approved_by=%s signoff=%t", got.State, got.ApprovedBy, found)
}

func TestManagerRejectPlan(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	// Create -> Submit -> Reject.
	plan, err := mgr.CreatePlan(ctx, "Test Plan", "desc", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
		t.Fatalf("SubmitPlan: %v", err)
	}
	if err := mgr.RejectPlan(ctx, plan.ID, "sess-001", "reviewer", "not good enough"); err != nil {
		t.Fatalf("RejectPlan: %v", err)
	}

	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after reject: %v", err)
	}
	if got.State != StateCancelled {
		t.Errorf("state after reject: got %q, want %q", got.State, StateCancelled)
	}

	// Verify a rejection signoff was recorded.
	signoffs, err := mgr.store.GetSignoffs(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetSignoffs: %v", err)
	}
	found := false
	for _, so := range signoffs {
		if so.Action == "rejected" {
			found = true
			if so.By != "reviewer" {
				t.Errorf("reject signoff by: got %q, want %q", so.By, "reviewer")
			}
			break
		}
	}
	if !found {
		t.Error("expected a 'rejected' signoff to be recorded")
	}
}

func TestManagerRevisePlan(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	// Create -> Submit -> Revise.
	plan, err := mgr.CreatePlan(ctx, "Test Plan", "desc", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
		t.Fatalf("SubmitPlan: %v", err)
	}
	if err := mgr.RevisePlan(ctx, plan.ID, "sess-001", "needs more detail"); err != nil {
		t.Fatalf("RevisePlan: %v", err)
	}

	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after revise: %v", err)
	}

	// State should be back to planning.
	if got.State != StatePlanning {
		t.Errorf("state after revise: got %q, want %q", got.State, StatePlanning)
	}

	// Revision count should be 1.
	if got.RevisionCount != 1 {
		t.Errorf("revision count after 1 revise: got %d, want 1", got.RevisionCount)
	}
}

func TestManagerMaxRevisions(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	plan, err := mgr.CreatePlan(ctx, "Test Plan", "desc", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
		t.Fatalf("SubmitPlan: %v", err)
	}

	// Revise 3 times (up to max revisions = 3).
	// After each revise, state goes to planning. Simulate the re-work cycle:
	// planning -> draft (via store) -> pending_approval (via SubmitPlan).
	for i := range 3 {
		if err := mgr.RevisePlan(ctx, plan.ID, "sess-001", "revision feedback"); err != nil {
			t.Fatalf("RevisePlan(%d): %v", i+1, err)
		}
		// Simulate re-work: set to draft, then submit.
		if err := mgr.store.SetPlanState(ctx, plan.ID, StateDraft); err != nil {
			t.Fatalf("SetPlanState(draft) after revise %d: %v", i+1, err)
		}
		if err := mgr.SubmitPlan(ctx, plan.ID); err != nil {
			t.Fatalf("SubmitPlan after revise %d: %v", i+1, err)
		}
	}

	// The 4th revision should fail.
	err = mgr.RevisePlan(ctx, plan.ID, "sess-001", "one more try")
	if err == nil {
		t.Error("expected error on 4th revision (exceeds max), got nil")
	}

	// Verify the plan is still in a valid state (should be pending_approval).
	got, getErr := mgr.store.GetPlan(ctx, plan.ID)
	if getErr != nil {
		t.Fatalf("GetPlan after failed revise: %v", getErr)
	}
	if got.State != StatePendingApproval {
		t.Errorf("state after failed revise: got %q, want %q", got.State, StatePendingApproval)
	}
}

func TestManagerConfirmPlan(t *testing.T) {
	mgr, dir := setupTestManagerWithDir(t)
	ctx := context.Background()

	// Create a plan.
	plan, err := mgr.CreatePlan(ctx, "Test Plan", "desc", "proj-1", dir, "sess-001")
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}

	// Manually set state to completed via store (simulating plan execution finish).
	if err := mgr.store.SetPlanState(ctx, plan.ID, StateCompleted); err != nil {
		t.Fatalf("SetPlanState(completed): %v", err)
	}

	// Confirm the plan.
	if err := mgr.ConfirmPlan(ctx, plan.ID, "sess-001", "manager"); err != nil {
		t.Fatalf("ConfirmPlan: %v", err)
	}

	got, err := mgr.store.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetPlan after confirm: %v", err)
	}
	if got.State != StateConfirmed {
		t.Errorf("state after confirm: got %q, want %q", got.State, StateConfirmed)
	}
	if got.ConfirmedBy != "manager" {
		t.Errorf("confirmed_by: got %q, want %q", got.ConfirmedBy, "manager")
	}
	if got.ConfirmedAt == nil {
		t.Error("confirmed_at should not be nil")
	}

	// Verify a confirmation signoff was recorded.
	signoffs, err := mgr.store.GetSignoffs(ctx, plan.ID)
	if err != nil {
		t.Fatalf("GetSignoffs: %v", err)
	}
	found := false
	for _, so := range signoffs {
		if so.Action == "confirmed" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected a 'confirmed' signoff to be recorded")
	}
}

func TestShouldCreatePlanThreshold(t *testing.T) {
	mgr := setupTestManager(t)

	tests := []struct {
		name      string
		intent    string
		stepCount int
		want      bool
	}{
		{"chat intent with enough steps returns true", "chat", 5, true},
		{"implement is always-plan intent", "implement", 2, true},
		{"code with enough steps", "code", 4, true},
		{"code below threshold", "code", 2, false},
		{"build is always-plan intent", "build", 1, true},
		{"refactor keyword match", "refactor module", 1, true},
		{"plan is always-plan intent", "plan", 0, true},
		{"unknown intent below threshold", "search", 1, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mgr.ShouldCreatePlan(tt.intent, tt.stepCount)
			if got != tt.want {
				t.Errorf("ShouldCreatePlan(%q, %d) = %v, want %v", tt.intent, tt.stepCount, got, tt.want)
			}
		})
	}
}

func TestShouldCreatePlanAlways(t *testing.T) {
	mgr := setupTestManager(t)
	mgr.config.Mode = "always"

	tests := []struct {
		name      string
		intent    string
		stepCount int
	}{
		{"chat always", "chat", 0},
		{"code always", "code", 1},
		{"empty always", "", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mgr.ShouldCreatePlan(tt.intent, tt.stepCount)
			if !got {
				t.Errorf("ShouldCreatePlan(%q, %d) in 'always' mode = false, want true", tt.intent, tt.stepCount)
			}
		})
	}
}

func TestShouldCreatePlanOff(t *testing.T) {
	mgr := setupTestManager(t)
	mgr.config.Mode = "off"

	tests := []struct {
		name      string
		intent    string
		stepCount int
	}{
		{"implement off", "implement", 10},
		{"code off", "code", 100},
		{"refactor off", "refactor", 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mgr.ShouldCreatePlan(tt.intent, tt.stepCount)
			if got {
				t.Errorf("ShouldCreatePlan(%q, %d) in 'off' mode = true, want false", tt.intent, tt.stepCount)
			}
		})
	}
}

func TestResolvePlanDir(t *testing.T) {
	mgr := setupTestManager(t)

	// With empty external_path, should return projectPath + default_path.
	got := mgr.resolvePlanDir("/home/user/project")
	want := "/home/user/project/docs/plans"
	if got != want {
		t.Errorf("resolvePlanDir with empty external_path: got %q, want %q", got, want)
	}

	// Empty project path must not be relative to the process CWD.
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	got = mgr.resolvePlanDir("")
	want = filepath.Join(home, "plans")
	if got != want {
		t.Errorf("resolvePlanDir with empty project path: got %q, want %q", got, want)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("resolvePlanDir(\"\") = %q, want an absolute path", got)
	}

	got = mgr.resolvePlanDir("/home/user/project")
	want = "/home/user/project/docs/plans"
	if got != want {
		t.Errorf("resolvePlanDir with empty external_path: got %q, want %q", got, want)
	}

	// With external_path set, should return the expanded external_path.
	mgr.config.Storage.ExternalPath = "/tmp/external-plans"
	got = mgr.resolvePlanDir("/home/user/project")
	want = "/tmp/external-plans"
	if got != want {
		t.Errorf("resolvePlanDir with external_path: got %q, want %q", got, want)
	}

	// With env var in external_path.
	mgr.config.Storage.ExternalPath = "$TMPDIR/plans"
	got = mgr.resolvePlanDir("/home/user/project")
	// Result should contain the expanded TMPDIR, not the literal string.
	if got == "$TMPDIR/plans" {
		t.Error("resolvePlanDir should expand env vars in external_path")
	}
}

// TestEnsureTaskPlan_ConcurrentSinglePlan pins the check-and-create
// atomicity: two goroutines racing EnsureTaskPlan for the same task must
// converge on ONE container plan (an earlier RLock-check → unlock → create
// → register shape let both miss and orphaned the first plan).
func TestEnsureTaskPlan_ConcurrentSinglePlan(t *testing.T) {
	// EnsureTaskPlan creates its container with an empty project path, so
	// CreatePlan resolves the markdown dir relative to the process CWD.
	// Chdir into a temp dir first, or the run overwrites the tracked
	// internal/plan/docs/plans/sealed-plan.md fixture (and any other
	// docs/plans content under whatever directory the test ran from).
	t.Chdir(t.TempDir())
	mgr := setupTestManager(t)
	ctx := context.Background()

	const goroutines = 8
	results := make([]*Plan, goroutines)
	errs := make([]error, goroutines)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range goroutines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start // maximize contention
			p, err := mgr.EnsureTaskPlan(ctx, "task-race", "Sealed plan")
			results[i], errs[i] = p, err
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: EnsureTaskPlan: %v", i, err)
		}
	}
	first := results[0].ID
	for i, p := range results[1:] {
		if p.ID != first {
			t.Errorf("goroutine %d got plan %s, want single container %s", i+1, p.ID, first)
		}
	}

	// The mapping points at that one plan.
	mgr.mu.RLock()
	mapped := mgr.taskPlanMap["task-race"]
	mgr.mu.RUnlock()
	if mapped != first {
		t.Errorf("taskPlanMap = %q, want %q", mapped, first)
	}

	// Exactly one plan row exists in the store for the container title
	// (the fresh manager holds only EnsureTaskPlan's draft-state plan).
	plans, err := mgr.store.ListPlansByState(ctx, StateDraft, 100)
	if err != nil {
		t.Fatalf("ListPlansByState: %v", err)
	}
	n := 0
	for _, p := range plans {
		if p.Title == "Sealed plan" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("store holds %d container plans titled %q, want 1", n, "Sealed plan")
	}
}

// TestEnsureTaskPlan_IdempotentSequential covers the non-racing repeat path:
// a second call for the same task returns the same plan, and a stale mapping
// (plan vanished from the store) is replaced rather than returned.
func TestEnsureTaskPlan_IdempotentSequential(t *testing.T) {
	// Same CWD hazard as the concurrent twin above: EnsureTaskPlan writes
	// its markdown relative to the process CWD. Keep the run in a temp dir.
	t.Chdir(t.TempDir())
	mgr := setupTestManager(t)
	ctx := context.Background()

	first, err := mgr.EnsureTaskPlan(ctx, "task-seq", "Sealed plan")
	if err != nil {
		t.Fatalf("first EnsureTaskPlan: %v", err)
	}
	second, err := mgr.EnsureTaskPlan(ctx, "task-seq", "Sealed plan")
	if err != nil {
		t.Fatalf("second EnsureTaskPlan: %v", err)
	}
	if first.ID != second.ID {
		t.Errorf("sequential calls returned %s then %s, want same plan", first.ID, second.ID)
	}

	// Stale mapping: point the task at a nonexistent plan, expect a fresh
	// container that no longer matches the dead ID.
	mgr.mu.Lock()
	mgr.taskPlanMap["task-seq"] = "plan-gone"
	mgr.mu.Unlock()
	third, err := mgr.EnsureTaskPlan(ctx, "task-seq", "Sealed plan")
	if err != nil {
		t.Fatalf("stale-mapping EnsureTaskPlan: %v", err)
	}
	if third.ID == "plan-gone" {
		t.Error("stale mapping returned a plan that no longer exists in the store")
	}
}
