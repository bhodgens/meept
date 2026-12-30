package agent

// 02-routing TEST-GATE T4 (W13; R7/A9; session-steering A6; master C3/C5,
// matrix F8).
//
// Two continuation pins:
//
//  1. TestDraftRefinementRoute - a non-command follow-up to a session
//     holding a PARKED PLANNING task with plan_draft metadata must refine
//     the SAME task's draft (SaveDraft), never mint a new task.
//
// Drives the REAL production entry points.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// continuationGateDispatcher builds a dispatcher over a real task
// registry and session store, with a canned classifier verdict.
func continuationGateDispatcher(t *testing.T, verdict string) (*Dispatcher, *task.Store, *session.MemoryStore) {
	t.Helper()
	logger := testLogger()

	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, logger), logger)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := reg.Close(); closeErr != nil {
			t.Errorf("close registry: %v", closeErr)
		}
	})

	ss := session.NewMemoryStore(logger)
	t.Cleanup(func() {
		if closeErr := ss.Close(); closeErr != nil {
			t.Errorf("close session store: %v", closeErr)
		}
	})

	d := NewDispatcher(DispatcherConfig{
		Registry:         NewAgentRegistry(RegistryConfig{Logger: logger}),
		TaskStore:        reg.Store(),
		TaskRegistry:     reg,
		ClassifierClient: newClassifierJSONServer(t, verdict),
		Logger:           logger,
	})
	d.SetSessionStore(ss)
	return d, reg.Store(), ss
}

// seedParkedDraftTask creates a StatePlanning task with a seeded plan
// draft, linked to the session's conversation id (the live linkage).
func seedParkedDraftTask(t *testing.T, d *Dispatcher, store *task.Store, convID, request string) *task.Task {
	t.Helper()
	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore:      store,
		StepStore:      store.StepStore(),
		Logger:         testLogger(),
		TemplateLoader: newPlannerTemplateLoader(t.TempDir()),
	})

	tsk := newTestTask("parked planning task", request)
	tsk.SetState(task.StatePlanning)
	tsk.LinkSession(convID)
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create parked task: %v", err)
	}
	if err := store.LinkSession(tsk.ID, convID); err != nil {
		t.Fatalf("link session: %v", err)
	}
	if err := sp.SaveDraft(tsk.ID, "# Plan: draft v1\n\nGoal: "+request+"\n"); err != nil {
		t.Fatalf("seed draft: %v", err)
	}
	return tsk
}

// draftVersionOf reads the parked task's draft version from metadata.
func draftVersionOf(t *testing.T, store *task.Store, taskID string) int {
	t.Helper()
	sp := NewStrategicPlanner(StrategicPlannerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
		Logger:    testLogger(),
	})
	d, ok := sp.DraftFor(taskID)
	if !ok || d == nil {
		t.Fatalf("task %s has no plan_draft metadata", taskID)
	}
	return d.Version
}

// TestDraftRefinementRoute_FollowupRefinesSameTask pins the continuation
// contract: given a parked planning task with a draft, a non-command
// refinement follow-up must SaveDraft on the SAME task (version bumps,
// no new task row). RED today: the follow-up mints a second task.
func TestDraftRefinementRoute_FollowupRefinesSameTask(t *testing.T) {
	// The canned verdict mirrors the live misroute: the refinement reads
	// as work to the classifier (code lane), which is exactly why the
	// pre-task-creation continuation branch must intercept it.
	d, store, ss := continuationGateDispatcher(t, `{"intent":"code","confidence":0.9}`)

	sess, err := ss.Create("draft-refinement")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.ProjectPath = t.TempDir()

	const request = "build a translator script covering three languages"
	parked := seedParkedDraftTask(t, d, store, sess.ConversationID, request)
	versionBefore := draftVersionOf(t, store, parked.ID)

	const refinement = "make it five languages instead"
	res, err := d.ClassifyAndRoute(context.Background(), refinement, sess.ID, nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute(follow-up): %v", err)
	}

	// No new task: the refinement belongs to the parked draft.
	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	for _, tsk := range active {
		if tsk.ID != parked.ID {
			t.Errorf("follow-up minted a new task %s (%q); a refinement of a parked planning draft must continue the SAME task (SaveDraft), not create work", tsk.ID, tsk.Name)
		}
	}
	if res != nil && res.Task != nil && res.Task.ID != parked.ID {
		t.Errorf("DispatchResult.Task = %s, want the parked task %s or nil", res.Task.ID, parked.ID)
	}

	// The draft advanced on the SAME task.
	versionAfter := draftVersionOf(t, store, parked.ID)
	if versionAfter <= versionBefore {
		t.Errorf("parked draft version stayed at %d after the refinement follow-up; SaveDraft must run on task %s with the FULL follow-up text (C3: never Intent.Summary)",
			versionBefore, parked.ID)
	}
}

// TestDraftRefinementRoute_NewWorkStillCreatesTask is the discrimination
// guard: an explicit NEW-WORK command on the same session must still
// create a task - the continuation branch must not swallow fresh work.
func TestDraftRefinementRoute_NewWorkStillCreatesTask(t *testing.T) {
	d, store, ss := continuationGateDispatcher(t, `{"intent":"code","confidence":0.9}`)

	sess, err := ss.Create("draft-new-work")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.ProjectPath = t.TempDir()

	parked := seedParkedDraftTask(t, d, store, sess.ConversationID, "build a translator script")
	versionBefore := draftVersionOf(t, store, parked.ID)

	const newWork = "Create a file named notes.txt in the project directory with the text 'fresh work'."
	if _, err := d.ClassifyAndRoute(context.Background(), newWork, sess.ID, nil, "", ""); err != nil {
		t.Fatalf("ClassifyAndRoute(new work): %v", err)
	}

	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	var foundNew bool
	for _, tsk := range active {
		if tsk.ID != parked.ID {
			foundNew = true
		}
	}
	if !foundNew {
		t.Error("explicit new-work command created no task: the continuation branch must only intercept refinements of the parked draft, never fresh work")
	}
	if v := draftVersionOf(t, store, parked.ID); v != versionBefore {
		t.Errorf("new-work command touched the parked draft (version %d -> %d)", versionBefore, v)
	}
}
