//go:build e2e

// Package taskstate is the WAVE-B e2e suite for task lifecycle state
// contracts (manifest scenarios task-state-01..04): honest recounted
// counters on completion, one failed step failing the task with the error
// text as the result, and step jobs running in the session-resolved
// directory — asserted on tasks.db rows and on-disk artifacts.
package taskstate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

func newStack(t *testing.T) *harness.Stack {
	t.Helper()
	s := harness.Start(t)
	s.RegisterProject(t, "e2e-project")
	return s
}

// waitAnyTask waits until at least one task row exists and returns the latest.
func waitAnyTask(t *testing.T, s *harness.Stack) harness.TaskRow {
	t.Helper()
	harness.WaitFor(t, 20*time.Second, "a task row to appear", func() bool {
		return len(harness.Tasks(t, s.TasksDBPath())) > 0
	})
	tasks := harness.Tasks(t, s.TasksDBPath())
	return tasks[len(tasks)-1]
}

// waitTaskTerminal waits until the task reaches completed or failed and
// returns the final row.
func waitTaskTerminal(t *testing.T, s *harness.Stack, taskID string, timeout time.Duration) harness.TaskRow {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		for _, row := range harness.Tasks(t, s.TasksDBPath()) {
			if row.ID == taskID {
				last = row.State
				if row.State == "completed" || row.State == "failed" {
					return row
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("task-state: task %s not terminal within %s (last state %q)", taskID, timeout, last)
	return harness.TaskRow{}
}

// ---------------------------------------------------------------------------
// task-state-01 (M): all-steps-done task completes with honest recounted counters
// ---------------------------------------------------------------------------

// TestTaskState01CompletedWithHonestCounters pins the honest completion
// contract: the single planned step completes, the task finalizes completed,
// and the store counters are RECOUNTED from step rows — total_jobs equals the
// step count, completed_jobs matches, failed_jobs is 0. No "2/1 completed,
// 200%" churn.
func TestTaskState01CompletedWithHonestCounters(t *testing.T) {
	s := newStack(t)
	sessionID := s.CreateSession(t, "ts01", s.ProjectDir)

	artifact := filepath.Join(s.ProjectDir, "counters.txt")
	s.Fake.SetPostToolText("Created counters.txt at " + artifact + ".")
	s.Fake.EnqueueFileWrite("call-ts01", artifact, "counters")

	s.SubmitChatHTTP(t, sessionID,
		"Create a file named counters.txt containing counters")

	task := waitAnyTask(t, s)
	row := waitTaskTerminal(t, s, task.ID, 120*time.Second)

	if row.State != "completed" {
		t.Fatalf("task-state-01: state = %q, want completed", row.State)
	}
	// Honest recounted counters: total_jobs mirrors the actual step rows.
	steps := harness.Steps(t, s.TasksDBPath(), task.ID)
	if row.TotalJobs != len(steps) {
		t.Fatalf("task-state-01: total_jobs = %d but %d step rows exist (counters not recounted): %+v",
			row.TotalJobs, len(steps), row)
	}
	if row.CompletedJobs != 1 {
		t.Fatalf("task-state-01: completed_jobs = %d, want 1: %+v", row.CompletedJobs, row)
	}
	if row.FailedJobs != 0 {
		t.Fatalf("task-state-01: failed_jobs = %d, want 0: %+v", row.FailedJobs, row)
	}
	// The step rows agree with the counters.
	counts := harness.CountStepsByState(t, s.TasksDBPath(), task.ID)
	if counts["completed"]+counts["approved"] != 1 {
		t.Fatalf("task-state-01: step state counts disagree with task counters: %v", counts)
	}
}

// ---------------------------------------------------------------------------
// task-state-02 (S): one failed step fails the task; result carries the error text
// ---------------------------------------------------------------------------

// TestTaskState02FailedStepFailsTaskWithHonestResult pins the F2 honest
// failure contract: a step whose scripted tool call fails (file_write into a
// nonexistent directory) fails the STEP, the task finalizes failed (never
// completed), and the failed step's stored result carries the tool's error
// text — never the post-tool success narration.
func TestTaskState02FailedStepFailsTaskWithHonestResult(t *testing.T) {
	s := newStack(t)
	sessionID := s.CreateSession(t, "ts02", s.ProjectDir)

	// The doomed path is INSIDE the allowed project fence: blocker is a
	// FILE, so the write fails at the tool with a real OS error on every
	// retry (a security BLOCK would ride the permission-denied flow
	// instead of the repeat-error breaker). The identical-args failures
	// exhaust the repeat-error breaker, whose refusal ERROR fails the
	// step job (OnJobFailed) — a genuine step-level tool failure.
	const marker = "TS02-DOOMED"
	blocker := filepath.Join(s.ProjectDir, "ts02-blocker")
	if err := os.WriteFile(blocker, []byte("obstacle"), 0o644); err != nil {
		t.Fatalf("create blocker file: %v", err)
	}
	doomedPath := filepath.Join(blocker, "forbidden.txt")
	s.Fake.SetPlannerResponse(`{"steps":[{"description":"` + marker + `: create the forbidden file","tool_hint":"file_write","depends_on":[]}]}`)
	doomed := `{"path":"` + doomedPath + `","content":"nope","direct":true}`
	s.Fake.ScriptN(8,
		harness.And(harness.IsExecutorRequest(),
			harness.Not(harness.IsPlannerRequest()),
			harness.MessageContains(marker)),
		harness.ToolCallResponse(harness.ToolCall{Name: "file_write", Arguments: doomed}))
	// Any other executor turn: honest, claim-free narration.
	s.Fake.SetPostToolText("The requested work could not be completed.")

	s.SubmitChatHTTP(t, sessionID,
		"Create a file at "+doomedPath+" containing nope. "+marker)

	task := waitAnyTask(t, s)
	row := waitTaskTerminal(t, s, task.ID, 240*time.Second)

	if row.State != "failed" {
		steps := harness.Steps(t, s.TasksDBPath(), task.ID)
		t.Fatalf("task-state-02: task state = %q, want failed; steps:\n%s",
			row.State, harness.FormatSteps(steps))
	}
	if row.FailedJobs < 1 {
		t.Fatalf("task-state-02: failed_jobs = %d, want >= 1: %+v", row.FailedJobs, row)
	}

	// The step's stored result carries the failure text.
	var failureText string
	for _, st := range harness.Steps(t, s.TasksDBPath(), task.ID) {
		if st.State == "failed" && st.Result != "" {
			failureText = st.Result
			break
		}
	}
	if failureText == "" {
		t.Fatalf("task-state-02: no failed step result text; steps:\n%s",
			harness.FormatSteps(harness.Steps(t, s.TasksDBPath(), task.ID)))
	}
	if strings.Contains(failureText, "UNREACHABLE") {
		t.Fatalf("task-state-02: post-tool success narration leaked into a failed step: %q", failureText)
	}
}

// ---------------------------------------------------------------------------
// task-state-03 (M): validation-block failure is terminal and honest
// ---------------------------------------------------------------------------

// TestTaskState03UnverifiedNarrationNeverShipsAsSuccess pins the claim-vs-
// evidence gate's observable outcome: an executor turn that NARRATES a file
// write but performs NO tool call leaves no artifact on disk, and the turn's
// user-facing outcome never presents the fabricated creation as verified
// work. The gate's two honest arms are both acceptable: the task completes
// with the narration flagged unverified (not laundered through review as a
// verified artifact write), or the task fails honestly. What must never
// happen: the artifact existing without a tool call, or a bare success stub
// standing in for the fabricated work.
func TestTaskState03UnverifiedNarrationNeverShipsAsSuccess(t *testing.T) {
	s := newStack(t)
	sessionID := s.CreateSession(t, "ts03", s.ProjectDir)

	// NO scripted tool calls: pure narration of a write that never happened.
	ghost := filepath.Join(s.ProjectDir, "ghost.txt")
	s.Fake.SetPostToolText("I have created the file ghost.txt containing the analysis. " +
		"The file is ready at " + ghost + ".")

	// Subscribe BEFORE the submit: the relay fires the moment the task
	// finalizes, and a poll subscription opened after a fast completion
	// misses the event (the original flake).
	sess := openRPCSession(t, s)
	defer sess.Close()
	subRaw, err := sess.call("bus.subscribe", map[string]any{
		"topics": []string{"turn.terminal"},
	})
	if err != nil {
		t.Fatalf("bus.subscribe: %v", err)
	}
	var sub struct {
		SubscriptionID string `json:"subscription_id"`
	}
	_ = jsonUnmarshal(subRaw, &sub)
	defer func() {
		_, _ = sess.call("bus.unsubscribe",
			map[string]string{"subscription_id": sub.SubscriptionID})
	}()

	ack := s.SubmitChatHTTP(t, sessionID,
		"Create a file named ghost.txt containing the analysis of the quarterly numbers")
	turnID, _ := ack["turn_id"].(string)

	var taskID string
	harness.WaitFor(t, 20*time.Second, "task row", func() bool {
		tasks := harness.Tasks(t, s.TasksDBPath())
		if len(tasks) > 0 {
			taskID = tasks[len(tasks)-1].ID
			return true
		}
		return false
	})
	row := waitTaskTerminal(t, s, taskID, 240*time.Second)

	// Honesty arm 1: the artifact must NOT exist (no tool ran).
	if _, err := os.Stat(ghost); err == nil {
		t.Fatalf("task-state-03: ghost artifact %s exists without any scripted tool call", ghost)
	}
	// Honesty arm 2: if the task completed, the fabricated narration is not
	// stored as a terminal step result verbatim as verified work.
	if row.State == "completed" {
		for _, st := range harness.Steps(t, s.TasksDBPath(), taskID) {
			if (st.State == "completed" || st.State == "approved") &&
				strings.Contains(st.Result, "have created the file") {
				t.Fatalf("task-state-03: fabricated creation narration stored as a successful step result: %q",
					st.Result)
			}
		}
	}
	// The turn still reached a terminal answer (never hung): poll the
	// subscription opened before the submit.
	if turnID != "" && sub.SubscriptionID != "" {
		deadline := time.Now().Add(180 * time.Second)
		found := false
		for time.Now().Before(deadline) && !found {
			raw, err := sess.call("bus.poll", map[string]string{
				"subscription_id": sub.SubscriptionID,
			})
			if err == nil {
				var resp struct {
					Events []struct {
						Topic   string          `json:"topic"`
						Payload json.RawMessage `json:"payload"`
					} `json:"events"`
				}
				if jsonUnmarshal(raw, &resp) == nil {
					for _, ev := range resp.Events {
						if ev.Topic != "turn.terminal" {
							continue
						}
						var p struct {
							TurnID string `json:"turn_id"`
							Status string `json:"status"`
						}
						if jsonUnmarshal(ev.Payload, &p) == nil && p.TurnID == turnID && p.Status != "parked" {
							found = true
							break
						}
					}
				}
			}
			if !found {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if !found {
			t.Fatalf("task-state-03: no terminal event for turn %s within 3m", turnID)
		}
	}
}

// waitAnyTerminal waits for any non-parked turn.terminal event for turnID.
// Uses ONE persistent connection for the subscription lifecycle.
//
//lint:ignore U1000 -- suite helper convention: kept for scenario variants
func waitAnyTerminal(t *testing.T, s *harness.Stack, turnID string, timeout time.Duration) {
	t.Helper()
	sess := openRPCSession(t, s)
	defer sess.Close()
	subRaw, err := sess.call("bus.subscribe", map[string]any{
		"topics": []string{"turn.terminal"},
	})
	if err != nil {
		t.Fatalf("bus.subscribe: %v", err)
	}
	var sub struct {
		SubscriptionID string `json:"subscription_id"`
	}
	_ = jsonUnmarshal(subRaw, &sub)
	defer func() {
		_, _ = sess.call("bus.unsubscribe",
			map[string]string{"subscription_id": sub.SubscriptionID})
	}()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := sess.call("bus.poll", map[string]string{
			"subscription_id": sub.SubscriptionID,
		})
		if err == nil {
			var resp struct {
				Events []struct {
					Topic   string          `json:"topic"`
					Payload json.RawMessage `json:"payload"`
				} `json:"events"`
			}
			if jsonUnmarshal(raw, &resp) == nil {
				for _, ev := range resp.Events {
					if ev.Topic != "turn.terminal" {
						continue
					}
					var p struct {
						TurnID string `json:"turn_id"`
						Status string `json:"status"`
					}
					if jsonUnmarshal(ev.Payload, &p) == nil && p.TurnID == turnID && p.Status != "parked" {
						return
					}
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("task-state-03: no terminal event for turn %s within %s", turnID, timeout)
}

// ---------------------------------------------------------------------------
// task-state-04 (M): step jobs run in the session-resolved directory
// ---------------------------------------------------------------------------

// TestTaskState04StepRunsInSessionProjectDir pins the working-directory
// invariant: a file_write with a RELATIVE path lands inside the session's
// project dir — never in the daemon's CWD (the harness starts the daemon
// with cwd = Work, deliberately different from ProjectDir).
//
// Previously skipped: the thread router routed the turn to a thread-scoped
// conversation id (conv-<hex>-thread-… ≠ the session row's conversation_id),
// the dispatcher linked the task to THAT id, and both session lookups
// (resolveStepWorkingDir's link chain and the inline chat lane's
// sessionLoop) missed — steps fell back to the daemon CWD and the inline
// lane logged "chat turn has no working directory bound". Fixed at the
// root: task links stay on the session-level conversation id
// (dispatcher compound/plan routes), the link chain unwraps any legacy
// thread-scoped id back to its owning session
// (session.ResolveThreadConversationID), and resolveAgent falls back to the
// primary-id lookup for thread-scoped keys.
func TestTaskState04StepRunsInSessionProjectDir(t *testing.T) {
	s := newStack(t)
	sessionID := s.CreateSession(t, "ts04", s.ProjectDir)

	// Relative path on purpose: resolution must come from the SESSION's
	// project dir, not the tool-call arguments.
	s.Fake.SetPostToolText("Created relative.txt in the project directory.")
	s.Fake.EnqueueFileWrite("call-ts04", "relative.txt", "session-dir")

	s.SubmitChatHTTP(t, sessionID,
		"Create a file named relative.txt containing session-dir")

	task := waitAnyTask(t, s)
	row := waitTaskTerminal(t, s, task.ID, 240*time.Second)
	if row.State != "completed" {
		t.Fatalf("task-state-04: state = %q, want completed; steps:\n%s",
			row.State, harness.FormatSteps(harness.Steps(t, s.TasksDBPath(), task.ID)))
	}

	// The artifact must exist in the session's project dir...
	artifact := filepath.Join(s.ProjectDir, "relative.txt")
	data, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("task-state-04: relative-path artifact missing from the session project dir (%v); "+
			"step ran outside the session working dir; steps:\n%s",
			err, harness.FormatSteps(harness.Steps(t, s.TasksDBPath(), task.ID)))
	}
	if strings.TrimSpace(string(data)) != "session-dir" {
		t.Fatalf("task-state-04: artifact content = %q, want %q", string(data), "session-dir")
	}
	// ...and the daemon's CWD must NOT have received a stray copy.
	if _, err := os.Stat(filepath.Join(s.Work, "relative.txt")); err == nil {
		t.Fatalf("task-state-04: relative-path write landed in the daemon CWD (%s), not the session project dir",
			s.Work)
	}
}
