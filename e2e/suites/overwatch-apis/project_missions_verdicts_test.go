//go:build e2e

// TestProjectMissions_VerdictsFoldIn pins the leaf-07 contract-gap fold-in
// (plans/20261218-overwatch-tab/master.md, Leaf 05 addendum gap 1): the
// OW-C1 missions[] entry gains an additive `verdicts` key carrying the C3
// GoalGraphVerdict rows (subject_id/verdict/judge_model_id/created_at) for
// the mission's steps, built by the SAME reader goal.graph uses.
//
// The frozen T-G1 gate (project_missions_gate_test.go) only requireKeys the
// five contract keys, so this addition violates nothing; this file is the
// leaf-07 regression pin for the new half.
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon; seeding
// reuses the suite's helpers (seedPlan/seedTask/seedVerdict).
package overwatch_apis

import (
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

func TestProjectMissions_VerdictsFoldIn(t *testing.T) {
	s := harness.Start(t)
	const (
		empID  = "ovw-emp-verdicts"
		projID = "ovw-proj-verdicts"
		planID = "ovw-plan-verdicts"
		taskID = "ovw-task-verdicts"
		stepA  = "ovw-step-verdicts-a"
		stepB  = "ovw-step-verdicts-b"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projID, "verdicts", s.ProjectDir)

	client := harness.DialRPC(t, s.SocketPath)
	goalID := createGoal(t, s, empID, "verdicts mission", "verdicts mandate", 3)

	seedPlan(t, s, planID, goalID, projID, taskID, "verdicts plan", "executing",
		[][2]string{{"01", "in_progress"}})
	seedTask(t, s, taskID, goalID, "coder", "executing",
		[][2]string{{stepA, "approved"}, {stepB, "rejected"}}, nil)
	seedVerdict(t, s, stepA, "judge-alpha", "pass")
	seedVerdict(t, s, stepB, "judge-beta", "logic_error")

	resp := client.Call("project.missions", map[string]any{"project_id": projID})
	requireMethodNotRegistered(t, resp, "project.missions", "leaf 01")
	result := asObject(t, resp["result"], "project.missions result")
	missions := asArray(t, result["missions"], "result.missions")
	mission := findMissionByGoal(t, missions, goalID, "result.missions")

	// -- additive key present with C3 block shape -------------------------
	requireKeys(t, mission, "result.missions[]", "verdicts")
	verdicts := asArray(t, mission["verdicts"], "mission.verdicts")
	if len(verdicts) != 2 {
		t.Fatalf("mission.verdicts len = %d, want 2 (one row per verdicted step)", len(verdicts))
	}
	bySubject := map[string]map[string]any{}
	for _, v := range verdicts {
		obj, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("mission.verdicts element is not an object: %v", v)
		}
		subj, _ := obj["subject_id"].(string)
		bySubject[subj] = obj
	}
	for _, tc := range []struct {
		step, judge, category string
	}{
		{stepA, "judge-alpha", "pass"},
		{stepB, "judge-beta", "logic_error"},
	} {
		obj, seen := bySubject[tc.step]
		if !seen {
			t.Errorf("mission.verdicts missing row for step %s (subjects: %v)", tc.step, verdictSubjects(verdicts))
			continue
		}
		if got, _ := obj["verdict"].(string); got != tc.category {
			t.Errorf("verdicts[%s].verdict = %q, want %q", tc.step, got, tc.category)
		}
		if got, _ := obj["judge_model_id"].(string); got != tc.judge {
			t.Errorf("verdicts[%s].judge_model_id = %q, want %q", tc.step, got, tc.judge)
		}
		if got, _ := obj["created_at"].(string); got == "" {
			t.Errorf("verdicts[%s].created_at empty, want stored timestamp", tc.step)
		}
	}

	// -- scope: another project's mission stays verdict-clean --------------
	// (no shared step ids; the reader filters by the mission's own steps).
	other := client.Call("project.missions", map[string]any{"project_id": "ovw-proj-nope"})
	if e, ok := other["error"]; !ok || e == nil {
		// unknown project answers an error per leaf 01; if it ever
		// answers, its missions must not carry these verdict rows.
		oRes := asObject(t, other["result"], "unknown-project result")
		for _, m := range asArray(t, oRes["missions"], "unknown result.missions") {
			obj := m.(map[string]any)
			if vs := asArray(t, obj["verdicts"], "unknown mission.verdicts"); len(vs) != 0 {
				t.Errorf("unknown-project mission carries %d verdict rows, want 0", len(vs))
			}
		}
	}
}

func verdictSubjects(verdicts []any) []string {
	out := make([]string, 0, len(verdicts))
	for _, v := range verdicts {
		if obj, ok := v.(map[string]any); ok {
			if s, _ := obj["subject_id"].(string); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}
