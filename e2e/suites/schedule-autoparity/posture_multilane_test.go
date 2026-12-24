//go:build e2e

// Suite schedule-autoparity — C6 MULTI-LANE posture enforcement e2e row
// (leaf 03-unattended-perms multi-lane follow-up). The tool_policy_test.go
// rows pinned enforcement with multiagent.enabled=false, i.e. the
// handler's DIRECT loop path only — their own header says the
// dispatcher-routed lanes carried no C6 stamp (the bypass this leaf
// closes). With the daemon DEFAULT (multiagent.enabled=true) the same
// fired jobs now classify into the dispatcher lanes, and these rows prove
// enforcement reaches BOTH of them:
//
//   - sync lane (TestMultiLaneRouteToAgentReadOnlyRefusal): the delivery
//     classifies chat -> RouteToAgent runs on the dispatcher-resolved
//     loop -> the scripted file_write is refused in-result
//     (tool_not_permitted_unattended_read_only) and the artifact stays
//     absent.
//   - async lane (TestMultiLaneAsyncTaskReadOnlyRefusal): the delivery
//     classifies code -> async task dispatch -> StrategicPlanner merges
//     unattended_posture onto the task metadata -> the step-job processor
//     arms the task-scoped loop -> the step's scripted file_write is
//     refused the same way and its artifact stays absent.
//
// Non-vacuity: the refusal token must reach the NEXT fake-LLM request
// (the model literally saw the denial) — the same standard as
// tool_policy_test.go — and the target file must not exist.

package scheduleautoparity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// assertReadOnlyRefusal fires a read-only agent job carrying the scripted
// mutation the posture must refuse; asserts refusal + absent artifact. The
// deny-line check reads the FULL daemon log (LogTail is the last 4KB —
// the busy harness scrolls the WARN line out within a second).
func assertReadOnlyRefusal(t *testing.T, s *harness.Stack, jobID, artifact, waitMsg string) {
	t.Helper()
	runNow(t, s, jobID)
	harness.WaitFor(t, 90*time.Second, waitMsg, func() bool {
		return fakeSawToken(s, "tool_not_permitted_unattended_read_only")
	})
	if _, err := os.Stat(artifact); err == nil {
		t.Fatalf("%s: read-only turn created the target file %s (posture gate bypassed on this lane)", waitMsg, artifact)
	}
	harness.WaitFor(t, 10*time.Second, "posture deny line in daemon log", func() bool {
		raw, err := os.ReadFile(s.Daemon.LogPath())
		return err == nil && strings.Contains(string(raw), "Tool blocked by unattended posture")
	})
}

// Sync lane: multiagent stays at the daemon default (enabled) — the
// scheduler delivery dispatches through the dispatcher and the scripted
// chat classification routes the turn into RouteToAgent, the lane the
// pre-fix bypass ran through.
func TestMultiLaneRouteToAgentReadOnlyRefusal(t *testing.T) {
	const jobID = "e2e-mlane-sync-readonly"
	var artifact string
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			artifact = filepath.Join(st.Work, "mlane-sync-artifact.txt")
			seedPermJob(t, st, permAgentJob(jobID, "c6 multi-lane sync probe", "read-only", ""))
			return nil
		}),
	)
	// Pin the classifier verdict to tooluse so the delivery lands on the
	// SYNC RouteToAgent lane (tooluse never dispatches async) executing
	// on the coder agent — the loop whose registry HAS file_write (the
	// chat agent's toolset lacks it, so an unknown-tool deny would fire
	// BEFORE the posture gate and vacuate the refusal pin).
	s.Fake.SetClassifierOutput(`{"intent":"tooluse","confidence":0.95,"reasoning":"pinned tooluse (multi-lane sync row)"}`)
	s.Fake.SetPostToolText("done with the sync-lane probe")
	s.Fake.EnqueueFileWrite("call-mlane-sync", artifact, "should never exist")

	assertReadOnlyRefusal(t, s, jobID, artifact,
		"sync-lane read-only refusal surfaced to the model")
}

// Async lane: the same read-only posture, but the delivery classifies as
// code -> async task dispatch -> planner -> step job. The posture must
// reach the STEP loop through the task's unattended_posture metadata.
func TestMultiLaneAsyncTaskReadOnlyRefusal(t *testing.T) {
	const jobID = "e2e-mlane-async-readonly"
	var artifact string
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			artifact = filepath.Join(st.Work, "mlane-async-artifact.txt")
			seedPermJob(t, st, permAgentJob(jobID, "c6 multi-lane async probe", "read-only", ""))
			return nil
		}),
	)
	s.Fake.SetClassifierOutput(`{"intent":"code","confidence":0.95,"reasoning":"pinned code (multi-lane async row)"}`)
	// Single deterministic step; the default plan already carries one,
	// but pin it so the shape is explicit.
	s.Fake.SetPlannerResponse(`{"steps":[{"description":"write the probe artifact","tool_hint":"code","depends_on":[]}]}`)
	s.Fake.SetPostToolText("done with the async-lane probe")
	s.Fake.EnqueueFileWrite("call-mlane-async", artifact, "should never exist")

	assertReadOnlyRefusal(t, s, jobID, artifact,
		"async-lane read-only refusal surfaced to the model")
}
