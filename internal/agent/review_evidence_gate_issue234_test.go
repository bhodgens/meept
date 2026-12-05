package agent

// Issue #234 pins: the code-reviewer's file-evidence ledger must cover a
// step's ENTIRE lifecycle, including the revision lane.
//
// Reproduction shape (bench session-workdir-bound, results/scratch-rig-
// 20261204-190516): the ORIGINAL step conversation runs zero file tools ->
// the file-evidence gate rejects ("tool ledger shows zero file-tool
// executions") and arms one bounded revision. The revision runs in a NEW
// conversation (step-...-rev-1001-...) and successfully writes the file
// (tool_write success, file_exists/file_hash evidence). The revision step
// must PASS review — its fresh tool-issued ledger, not the original's stale
// zero ledger, decides.
//
// The mechanism (verified file:line):
//   - the gate judges ONLY the reviewed step row's own persisted Evidence
//     (review_evidence_gate.go fileEvidenceGate, step.Evidence filter);
//   - a revision row starts with a FRESH EMPTY Evidence ledger
//     (internal/task/step.go CreateRevision does not copy Evidence);
//   - the revision job's completion envelope projects tool_evidence onto
//     the revision row (tactical.go OnJobCompleted, execResult.ToolEvidence
//     -> step.Evidence), keyed by the revision's OWN job id.
//   - therefore the revision's review sees its own successful file-tool
//     ledger and the gate stays silent.
//
// Pin 2 guards the opposite edge: a revision that genuinely executes zero
// file tools across BOTH lanes is still terminally rejected with the
// production copy ("even after a retry") — the check is not weakened.
//
// Red-proof (2026-12-05, see .hermes/audits/2026-12-05-fix-234-review-ledger.md):
// mutating the revision-completion path to leave the revision ledger empty
// (the hypothesized #234 mechanism: revision-lane executions invisible)
// makes pin 1 fail terminally with the production rejection text — the pins
// are load-bearing, not vacuous.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// #234Env carries the fixture between the two completion rounds.
type issue234Env struct {
	ts       *TacticalScheduler
	parentID string
	origStep *task.TaskStep
}

func newIssue234Env(t *testing.T) *issue234Env {
	t.Helper()
	ts, _, _, cleanup := newGateTestScheduler(t, func(cfg *TacticalSchedulerConfig) {
		cfg.ReviewManager = NewReviewManager(ReviewManagerConfig{
			StepStore: cfg.StepStore,
			TaskStore: cfg.TaskStore,
		})
	})
	t.Cleanup(cleanup)

	parent := newGateTestTask(t, ts, "issue-234", 1)
	step := newGateTestStep(t, ts, parent.ID, "job-234-orig", "file_write",
		`{"success": true, "result": "wrote cwd.txt", "claims": ["Created cwd.txt"]}`)
	return &issue234Env{ts: ts, parentID: parent.ID, origStep: step}
}

// completeOriginal runs the original step's job completion with ZERO
// tool-issued evidence (the #234 shape: the model narrated a write but no
// file tool executed) and returns the created revision.
func (e *issue234Env) completeOriginal(t *testing.T) *task.TaskStep {
	t.Helper()
	origResult, err := json.Marshal(map[string]any{
		"success": true,
		"result":  "wrote cwd.txt",
		"claims":  []string{"Created cwd.txt file in repository root"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ts.OnJobCompleted(t.Context(), "job-234-orig", origResult); err != nil {
		t.Fatalf("OnJobCompleted (original): %v", err)
	}
	revs, err := e.ts.stepStore.ListByTaskID(e.parentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range revs {
		if task.IsRevisionStep(s.ID) {
			return s
		}
	}
	t.Fatal("no revision step created after the zero-evidence rejection")
	return nil
}

// Pin 1 — the #234 reproduction through the real completion API: the
// original lane has zero file ops; the revision lane writes the file
// successfully; the revision must pass review (approved/completed).
func TestIssue234_RevisionLaneWritePassesReview(t *testing.T) {
	env := newIssue234Env(t)
	rev := env.completeOriginal(t)

	// Sanity: the original really was gate-rejected on a zero ledger.
	origAfter, err := env.ts.stepStore.GetByID(env.origStep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if origAfter.State != task.StepRejected {
		t.Fatalf("original state = %q, want rejected (gate must fire on the zero ledger)", origAfter.State)
	}

	// The revision lane executes file_write successfully. Its job envelope
	// carries the tool-issued projection (components.go -> tool_evidence).
	if err := env.ts.stepStore.SetJobID(rev.ID, "job-234-rev"); err != nil {
		t.Fatal(err)
	}
	revResult, err := json.Marshal(map[string]any{
		"success": true,
		"result":  `{"claims": ["Created cwd.txt"]}`,
		"tool_evidence": []models.Evidence{
			models.NewEvidence(models.EvidenceFileExists, "/wt/cwd.txt", "size=83", "file_write"),
			models.NewEvidence(models.EvidenceFileHash, "/wt/cwd.txt", "sha256=deadbeef", "file_write"),
		},
		"claims": []string{"Created cwd.txt file in repository root with absolute path"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ts.OnJobCompleted(t.Context(), "job-234-rev", revResult); err != nil {
		t.Fatalf("OnJobCompleted (revision): %v", err)
	}

	revAfter, err := env.ts.stepStore.GetByID(rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !revAfter.State.IsSuccessfullyTerminal() {
		t.Fatalf("DEFECT #234: revision whose lane successfully wrote the file landed %q; want approved/completed. result=%.200s",
			revAfter.State, revAfter.Result)
	}
	if len(revAfter.Evidence) == 0 {
		t.Fatal("revision evidence ledger empty after a successful file_write completion (projection lost)")
	}
}

// Pin 2 — over-weakening guard: a revision whose lane executes ZERO file
// tools (both lanes empty) is still terminally rejected with the production
// bounded-retry copy. The rejection check itself is untouched.
func TestIssue234_ZeroOpsBothLanesStillRejected(t *testing.T) {
	env := newIssue234Env(t)
	rev := env.completeOriginal(t)

	if err := env.ts.stepStore.SetJobID(rev.ID, "job-234-rev-zero"); err != nil {
		t.Fatal(err)
	}
	// The revision's turn narrates completion but executes no file tool:
	// no tool_evidence on the envelope.
	revResult, err := json.Marshal(map[string]any{
		"success": true,
		"result":  "The file has been created as requested.",
		"claims":  []string{"Created cwd.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ts.OnJobCompleted(t.Context(), "job-234-rev-zero", revResult); err != nil {
		t.Fatalf("OnJobCompleted (revision, zero ops): %v", err)
	}

	revAfter, err := env.ts.stepStore.GetByID(rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if revAfter.State != task.StepFailed {
		t.Fatalf("revision with zero file ops in BOTH lanes landed %q; want failed terminal (no over-weakening)",
			revAfter.State)
	}
	if !strings.Contains(revAfter.Result, "even after a retry") {
		t.Errorf("terminal copy lost the production bounded-retry text, got %.200s", revAfter.Result)
	}
}
