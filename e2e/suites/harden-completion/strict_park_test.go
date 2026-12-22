//go:build e2e

// Issue #293(b) e2e: HI-1 strict completion in a REVIEW-DISABLED deployment
// must park, not fail. With agent.review.enabled=false every step
// terminalizes Unreviewed and carries no evidence rows, so the strict
// completion gate parks the task at awaiting_approval. Before this fix the
// park was invisible to the Ralph loop: it re-read "evidence insufficient",
// burned its 3-attempt budget and failed the task ("could not verify the
// work after 3 attempts"), handing the operator a failed answer for work
// whose real state is "approve or reject this".
//
// The suite boots a real daemon through the shared hermetic harness with an
// EXPLICIT agent.completion_strict=true overlay (the harness pins strict
// false), runs one chat turn, and grades the four contracts of the owner's
// option (b):
//
//	(i)   the task reaches awaiting_approval (not completed, not failed);
//	(ii)  no failure reply is pushed — no "could not verify" turn.terminal
//	      and no task.failed event for the task;
//	(iii) the park surfaces in the EXISTING approval surface: the
//	      task.pending_approval publication the plan/gate approval path
//	      already uses, plus the attention.list task_approval item the same
//	      park produces (the feed's only task_approval source is
//	      state='awaiting_approval');
//	(iv)  the turn does not retry: one stand-down, zero replans, and the
//	      task keeps its single planned step (a replan mints more).
package harden_completion

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// parkStack boots the review-disabled + strict-completion world. Both keys
// are explicit: the harness default pins agent.review.enabled=false and
// agent.completion_strict=false, and this suite grades the combination the
// shipped daemon runs (review off) WITHOUT the test-bed strict pin.
// plans.mode=always routes the scripted quick_plan intent through the
// plan-contract lane so the task carries a real goal/plan linkage — the
// attention feed's task_approval source is goal-scoped through the plans
// table (internal/rpc/attention.go scopeGoals).
func parkStack(t *testing.T) *harness.Stack {
	t.Helper()
	return harness.Start(t, harness.WithConfigOverlay(map[string]any{
		"agent.review.enabled":    false,
		"agent.completion_strict": true,
		"plans.mode":              "always",
	}))
}

// parkRPC issues one RPC and returns its result object.
func parkRPC(t *testing.T, client *rpcClient, method string, params any) map[string]any {
	t.Helper()
	raw := client.call(method, params)
	if errVal, ok := raw["error"]; ok && errVal != nil {
		client.t.Fatalf("rpc %s failed: %v", method, errVal)
	}
	out, ok := raw["result"].(map[string]any)
	if !ok {
		client.t.Fatalf("rpc %s returned no object result: %v", method, raw["result"])
	}
	return out
}

// rpcClient is the thin JSON-RPC surface this suite needs: one persistent
// connection (bus subscriptions die with their client) plus result
// unwrapping. harness.RPCClient already speaks the wire; this wrapper keeps
// the suite's call sites short.
type rpcClient struct {
	inner *harness.RPCClient
	t     *testing.T
}

func (c *rpcClient) call(method string, params any) map[string]any {
	return c.inner.Call(method, params)
}

func dialParkRPC(t *testing.T, s *harness.Stack) *rpcClient {
	t.Helper()
	return &rpcClient{inner: harness.DialRPC(t, s.SocketPath), t: t}
}

// hireParkEmployee creates the employee the session goal needs (agents.create).
func hireParkEmployee(t *testing.T, c *rpcClient, id string) {
	t.Helper()
	created := parkRPC(t, c, "agents.create", map[string]any{
		"id":      id,
		"name":    id,
		"prompt":  "You are " + id + ", an e2e strict-park employee.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       "e2e #293(b) strict-park probe",
			"role":          "e2e strict-park employee",
			"charter":       "Complete the assigned goal. Never delete data.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{},
				"risk_ceiling":  "medium",
				"never":         []string{"delete production data"},
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"max_active_plans": 3,
			"version":          1,
			"authored_by":      "user",
		},
	})
	if got, _ := created["id"].(string); got != id {
		t.Fatalf("agents.create returned id %q, want %q: %v", got, id, created)
	}
}

// createParkGoal creates an active goal for the employee and returns its id.
func createParkGoal(t *testing.T, c *rpcClient, employeeID, title string) string {
	t.Helper()
	created := parkRPC(t, c, "agents.goals.create", map[string]any{
		"employee_id": employeeID,
		"title":       title,
		"mandate":     "Produce the requested artifact, then park for sign-off.",
		"source":      "user",
	})
	goal, _ := created["goal"].(map[string]any)
	gid, _ := goal["id"].(string)
	if gid == "" {
		t.Fatalf("agents.goals.create returned no goal id: %v", created)
	}
	return gid
}

// busEvent is one drained bus.poll event.
type busEvent struct {
	Topic   string          `json:"topic"`
	Payload json.RawMessage `json:"payload"`
}

// drainBus polls every queued event under one subscription.
func drainBus(t *testing.T, c *rpcClient, subID string) []busEvent {
	t.Helper()
	raw := parkRPC(t, c, "bus.poll", map[string]any{"subscription_id": subID})
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal bus.poll result: %v", err)
	}
	var page struct {
		Events []busEvent `json:"events"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatalf("decode bus.poll page: %v", err)
	}
	return page.Events
}

// taskRowState returns the row for one task id (nil when absent).
func taskRowState(t *testing.T, s *harness.Stack, taskID string) *harness.TaskRow {
	t.Helper()
	for _, row := range harness.Tasks(t, s.TasksDBPath()) {
		if row.ID == taskID {
			copied := row
			return &copied
		}
	}
	return nil
}

// waitTaskState polls tasks.db until the task reaches want (or fails the
// test with the observed rows and the daemon log tail).
func waitTaskState(t *testing.T, s *harness.Stack, taskID, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		if row := taskRowState(t, s, taskID); row != nil {
			last = row.State
			if row.State == want {
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("task %s never reached %q (last %q)\ntasks: %+v\ndaemon log tail:\n%s",
		taskID, want, last, harness.Tasks(t, s.TasksDBPath()), s.Daemon.LogTail())
}

// firstTaskNamed returns the id of the first task whose name contains marker.
func firstTaskNamed(t *testing.T, s *harness.Stack, marker string) string {
	t.Helper()
	for _, row := range harness.Tasks(t, s.TasksDBPath()) {
		if strings.Contains(row.Name, marker) {
			return row.ID
		}
	}
	return ""
}

// TestStrictPark_ReviewDisabledTurnParksAtApproval is the load-bearing
// #293(b) pin: one chat turn in a review-disabled, strict-completion
// daemon must end as a VISIBLE APPROVAL, never as a failed answer.
func TestStrictPark_ReviewDisabledTurnParksAtApproval(t *testing.T) {
	s := parkStack(t)
	s.RegisterProject(t, "strict-park-project")
	const marker = "STRICTPARK"
	const employeeID = "strict-park-employee"

	sessionID := s.CreateSession(t, "strict-park", s.ProjectDir)

	client := dialParkRPC(t, s)
	hireParkEmployee(t, client, employeeID)
	goalID := createParkGoal(t, client, employeeID, marker+" goal")
	parkRPC(t, client, "agents.goals.bind_session", map[string]any{
		"session_id": sessionID,
		"goal_id":    goalID,
	})

	// One step, no tool calls: with review disabled the step
	// terminalizes Unreviewed with zero evidence rows — the exact D1 shape
	// the strict gate parks. The classifier pin is the REAL lane string
	// ("quickplan", internal/agent/intent.go): an unknown lane falls back
	// to clarification and the task's summary stops carrying the marker.
	s.Fake.SetClassifierOutput(`{"intent":"quickplan","confidence":0.95,"reasoning":"#293(b) strict-park e2e pin"}`)
	s.Fake.SetPlannerResponse(`{"steps":[{"description":"` + marker + `: produce the requested artifact","tool_hint":"analyze","depends_on":[]}]}`)
	s.Fake.SetPostToolText("The requested work is complete.")

	sub := parkRPC(t, client, "bus.subscribe", map[string]any{
		"topics": []string{"turn.terminal", "task.failed", "task.pending_approval"},
	})
	subID, _ := sub["subscription_id"].(string)
	if subID == "" {
		t.Fatalf("bus.subscribe returned no subscription_id: %v", subID)
	}

	ack := s.SubmitChatHTTP(t, sessionID, marker+": produce the requested artifact")
	turnID, _ := ack["turn_id"].(string)
	if turnID == "" {
		t.Fatalf("chat.submit ack missing turn_id: %+v", ack)
	}

	// (i) Object: the task itself, identified before the park so the
	// assertion cannot pass on a task the strict gate never saw.
	taskID := ""
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) && taskID == "" {
		taskID = firstTaskNamed(t, s, marker)
		if taskID == "" {
			time.Sleep(250 * time.Millisecond)
		}
	}
	if taskID == "" {
		t.Fatalf("no task carried the %q marker within 120s; tasks: %+v\ndaemon log tail:\n%s",
			marker, harness.Tasks(t, s.TasksDBPath()), s.Daemon.LogTail())
	}
	waitTaskState(t, s, taskID, "awaiting_approval", 180*time.Second)

	row := taskRowState(t, s, taskID)
	if row == nil {
		t.Fatalf("task %s vanished after parking", taskID)
	}
	if row.State != "awaiting_approval" {
		t.Fatalf("state = %q, want awaiting_approval — issue #293(b): a strict-blocked completion parks the task", row.State)
	}

	// (iv) No retries: a replan mints steps, so the planned single step
	// surviving unchanged is the structural no-retry proof.
	if steps := harness.Steps(t, s.TasksDBPath(), taskID); len(steps) != 1 {
		t.Fatalf("task %s has %d steps, want 1 — a replan ran (issue #293(b) must stand the Ralph loop down)\n%s",
			taskID, len(steps), harness.FormatSteps(steps))
	}

	// (ii)/(iii) Let any late relay land, then drain the bus.
	time.Sleep(8 * time.Second)
	events := drainBus(t, client, subID)
	var approval, failed, verifyFailure int
	var terminals []string
	for _, ev := range events {
		var payload map[string]any
		_ = json.Unmarshal(ev.Payload, &payload)
		evTask, _ := payload["task_id"].(string)
		switch ev.Topic {
		case "task.pending_approval":
			if evTask == taskID {
				approval++
			}
		case "task.failed":
			failed++
			terminals = append(terminals, "task.failed: "+string(ev.Payload))
		case "turn.terminal":
			body := string(ev.Payload)
			terminals = append(terminals, "turn.terminal: "+body)
			if strings.Contains(strings.ToLower(body), "could not verify") {
				verifyFailure++
			}
		}
	}

	// (ii) No failure reply, and specifically no "could not verify the work
	// after N attempts" text.
	if verifyFailure != 0 {
		t.Fatalf("issue #293(b): the turn surfaced %d 'could not verify the work after N attempts' terminal(s) for a PARKED task\n%v",
			verifyFailure, terminals)
	}
	if failed != 0 {
		t.Fatalf("issue #293(b): a parked task must not publish task.failed (%d event(s))\n%v", failed, terminals)
	}

	// (iii) The park surfaces through the EXISTING approval publication —
	// the task.pending_approval topic the plan/gate approval path
	// (strategic.go) already emits and the TUI renders as an approval card.
	if approval != 1 {
		t.Fatalf("issue #293(b): %d task.pending_approval event(s) for task %s, want exactly 1 — the park must surface through the existing approval publication\n%v",
			approval, taskID, terminals)
	}

	// (iii, second half) attention.list — the operator feed the allowances
	// asks read — must show the task_approval item the park creates.
	attention := parkRPC(t, client, "attention.list", map[string]any{"project_id": ""})
	items, _ := attention["items"].([]any)
	wantID := "att:task_approval:" + taskID
	found := false
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := item["id"].(string); id == wantID {
			found = true
			if kind, _ := item["kind"].(string); kind != "task_approval" {
				t.Fatalf("attention item %s kind = %q, want task_approval", wantID, kind)
			}
			break
		}
	}
	if !found {
		// Diagnostic: show what the feed DID return so a linkage change is
		// readable, not a bare bool.
		t.Fatalf("issue #293(b): attention.list has no %s item — the parked task must surface in the approval feed; items: %v",
			wantID, items)
	}

	// (iv) The Ralph loop stood down exactly once: no replan was triggered
	// and no cap failure was logged.
	logBytes, err := os.ReadFile(s.Daemon.LogPath())
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	logText := string(logBytes)
	taskField := "task_id=" + taskID
	standDown := countLines(logText, "Ralph loop standing down", taskID)
	if standDown < 1 {
		t.Fatalf("no \"RalphLoop standing down\" log line for task %s — the retry loop ran instead of parking\n%s",
			taskID, tailLines(logText, 40))
	}
	if n := countLines(logText, "Triggered replan", taskField); n != 0 {
		t.Fatalf("%d replan(s) triggered for parked task %s, want 0 (issue #293(b))\n%s",
			n, taskID, tailLines(logText, 40))
	}
	if n := countLines(logText, "Max Ralph loop iterations reached", taskField); n != 0 {
		t.Fatalf("%d Ralph cap failures for parked task %s, want 0 (issue #293(b))\n%s",
			n, taskID, tailLines(logText, 40))
	}
	if n := countLines(logText, "Replan cap reached", taskField); n != 0 {
		t.Fatalf("%d replan-cap failures for parked task %s, want 0 (issue #293(b))\n%s",
			n, taskID, tailLines(logText, 40))
	}
	if n := countLines(logText, "could not verify", ""); n != 0 {
		t.Fatalf("daemon log carries %d \"could not verify\" failure line(s) in a review-disabled strict run, want 0\n%s",
			n, tailLines(logText, 40))
	}
}

// countLines counts log lines containing needle (and field, when non-empty).
func countLines(logText, needle, field string) int {
	n := 0
	for line := range strings.SplitSeq(logText, "\n") {
		if strings.Contains(line, needle) && (field == "" || strings.Contains(line, field)) {
			n++
		}
	}
	return n
}

// tailLines returns the last n lines of text (failure diagnostics).
func tailLines(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) <= n {
		return text
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
