//go:build e2e

// TestAttentionList_* are the T-G1 gate pins for overwatch-tab contract
// OW-C2 (plans/20261218-overwatch-tab/master.md): RPC attention.list
// params {"project_id": ""} synthesizing operator-asks from EXISTING
// state — task_approval (tasks state awaiting_approval), reopen (steps
// rejected w/o successful revision), blocked (pending task w/ unmet dep).
// Leaf 02 implements it.
//
// Kinds pinned here: task_approval, reopen, blocked (seedable through the
// existing store state cheaply). Kinds DEFERRED to leaf 02's behavior
// tests + the impl's own gate: gate_approval (parked internal/gate
// approval gates need a live planning turn to park — no cheap post-boot
// seed surface; the approval-wait suite parks via a full chat turn, too
// heavy and racy for a gate fixture) and budget (in-memory Budget
// snapshots, no persisted seed path — master.md Open Question 1). Their
// item SHAPE is still covered here: every returned item — whatever its
// kind — must satisfy the frozen OW-C2 key set and kind enum, so a
// gate/budget item synthesized by the impl is shape-checked the moment it
// appears.
//
// RED: attention.list is not registered, so every pinned call answers
// JSON-RPC -32601 "method not found: attention.list".
package overwatch_apis

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// TestAttentionList_Sources (gate T2, matrix F2) pins the item shape and
// the seeded-source synthesis:
//
//	Given one project whose goal has: a task in state awaiting_approval;
//	      a task with a step in state rejected (no successful revision);
//	      a pending task with a pending step blocked on an unsatisfied
//	      dependency;
//	When  attention.list {"project_id": ""};
//	Then  an item exists per seeded source with kind == task_approval /
//	      reopen / blocked, deterministic id "att:<kind>:<subject_id>"
//	      (subject = task for task_approval/blocked, step for reopen),
//	      correct linkage ids, and every OW-C2 key present
//	      (question, why, options[] key/label, recommendation|null,
//	      evidence[], created_at, age_secs, resolve).
func TestAttentionList_Sources(t *testing.T) {
	s := harness.Start(t)
	const (
		empID     = "ovw-attention-emp"
		projID    = "ovw-proj-attention"
		apprTask  = "ovw-task-awaiting-approval"
		rejTask   = "ovw-task-rejected-step"
		rejStep   = "ovw-step-rejected"
		blockedTk = "ovw-task-blocked"
		depStep   = "ovw-step-dependency"
		blockedSt = "ovw-step-blocked"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projID, "attention", s.ProjectDir)
	client := harness.DialRPC(t, s.SocketPath)

	goalID := createGoal(t, s, empID, "attention mission", "attention mandate", 5)
	seedPlan(t, s, "ovw-plan-attention", goalID, projID, apprTask, "attention plan", "executing", nil)

	// Source 1 — task_approval: task parked at awaiting_approval (the
	// state plan approval produces; internal/task/task.go:20).
	seedTask(t, s, apprTask, goalID, "coder", "awaiting_approval",
		[][2]string{{"ovw-step-awaiting", "pending"}}, nil)

	// Source 2 — reopen: a rejected step with no successful revision.
	seedTask(t, s, rejTask, goalID, "coder", "executing",
		[][2]string{{rejStep, "rejected"}}, nil)

	// Source 3 — blocked: a pending step whose dependency is not
	// satisfied (pending + blocked-on, OW-C2 source mapping).
	seedTask(t, s, blockedTk, goalID, "coder", "pending",
		[][2]string{{depStep, "rejected"}, {blockedSt, "pending"}},
		[][]int{nil, {0}})

	resp := client.Call("attention.list", map[string]any{"project_id": ""})
	requireMethodNotRegistered(t, resp, "attention.list", "leaf 02")

	result := asObject(t, resp["result"], "attention.list result")
	requireKeys(t, result, "attention.list result", "items")
	items := asArray(t, result["items"], "attention.list result.items")

	// -- task_approval item ------------------------------------------------
	appr := findItemByID(t, items, "att:task_approval:"+apprTask, "attention items")
	requireAttentionItemKeys(t, appr, "task_approval")
	if kind := asString(t, appr["kind"], "task_approval.kind"); kind != "task_approval" {
		t.Errorf("task_approval item kind = %v", appr["kind"])
	}
	if got := asString(t, appr["task_id"], "task_approval.task_id"); got != apprTask {
		t.Errorf("task_approval.task_id = %q, want %s", got, apprTask)
	}
	if got := asString(t, appr["goal_id"], "task_approval.goal_id"); got != goalID {
		t.Errorf("task_approval.goal_id = %q, want %s", got, goalID)
	}
	if got := asString(t, appr["project_id"], "task_approval.project_id"); got != projID {
		t.Errorf("task_approval.project_id = %q, want %s (project linkage via the OW-C1 join)", got, projID)
	}
	// Deterministic id exactly "att:<kind>:<subject_id>".
	if got := asString(t, appr["id"], "task_approval.id"); got != "att:task_approval:"+apprTask {
		t.Errorf("task_approval.id = %q, want %q", got, "att:task_approval:"+apprTask)
	}

	// -- reopen item --------------------------------------------------------
	reopen := findItemByID(t, items, "att:reopen:"+rejStep, "attention items")
	requireAttentionItemKeys(t, reopen, "reopen")
	if got := asString(t, reopen["kind"], "reopen.kind"); got != "reopen" {
		t.Errorf("reopen item kind = %v", reopen["kind"])
	}
	if got := asString(t, reopen["step_id"], "reopen.step_id"); got != rejStep {
		t.Errorf("reopen.step_id = %q, want %s", got, rejStep)
	}

	// -- blocked item -------------------------------------------------------
	// OW-C2 blocked source = "tasks pending with unmet deps", so the
	// deterministic subject_id is the TASK id (the unmet dep is a step).
	blocked := findItemByID(t, items, "att:blocked:"+blockedTk, "attention items")
	requireAttentionItemKeys(t, blocked, "blocked")
	if got := asString(t, blocked["kind"], "blocked.kind"); got != "blocked" {
		t.Errorf("blocked item kind = %v", blocked["kind"])
	}
	if got := asString(t, blocked["task_id"], "blocked.task_id"); got != blockedTk {
		t.Errorf("blocked.task_id = %q, want %s", got, blockedTk)
	}
	// resolve is nullable per OW-C2; when absent it must be JSON null, the
	// key still present (requireAttentionItemKeys asserts presence).

	// -- every item's kind stays inside the frozen enum ---------------------
	for i, e := range items {
		obj, ok := e.(map[string]any)
		if !ok {
			t.Fatalf("items[%d]: not an object: %v", i, e)
		}
		requireAttentionItemKeys(t, obj, "items["+itoa(i)+"]")
		kind, _ := obj["kind"].(string)
		switch kind {
		// `changes` joined the enum with issue #287 (staged file changes,
		// session-scoped at the source, project-attributed through the
		// session binding). It is pinned by attention_changes_test.go.
		case "gate_approval", "task_approval", "budget", "reopen", "blocked", "changes":
		default:
			t.Errorf("items[%d].kind = %q, not in the OW-C2 kind enum", i, kind)
		}
		// id must be the deterministic att:<kind>:<subject_id> form.
		id, _ := obj["id"].(string)
		if !strings.HasPrefix(id, "att:"+kind+":") {
			t.Errorf("items[%d].id = %q, want prefix %q", i, id, "att:"+kind+":")
		}
	}
}

// TestAttentionList_ResolvePassthrough (gate T3, matrix F2) pins the
// resolve envelope: a task_approval item must carry
// resolve{rpc,params} naming a REAL registered method — task.approve —
// with params that handler can load (its request struct binds task_id;
// internal/rpc/task_approval.go).
//
//	Given a task parked at awaiting_approval;
//	When  attention.list;
//	Then  the att:task_approval:<task> item's resolve.rpc ==
//	      "task.approve", resolve.params carries the task id under
//	      "task_id", and marshalling resolve.params into the registered
//	      task.approve request shape yields that task id (passthrough —
//	      the client executes resolve.rpc verbatim, leaf 06).
func TestAttentionList_ResolvePassthrough(t *testing.T) {
	s := harness.Start(t)
	const (
		empID    = "ovw-resolve-emp"
		projID   = "ovw-proj-resolve"
		apprTask = "ovw-resolve-task"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projID, "resolve", s.ProjectDir)
	client := harness.DialRPC(t, s.SocketPath)

	goalID := createGoal(t, s, empID, "resolve mission", "resolve mandate", 5)
	seedPlan(t, s, "ovw-plan-resolve", goalID, projID, apprTask, "resolve plan", "executing", nil)
	seedTask(t, s, apprTask, goalID, "coder", "awaiting_approval",
		[][2]string{{"ovw-resolve-step", "pending"}}, nil)

	resp := client.Call("attention.list", map[string]any{"project_id": projID})
	requireMethodNotRegistered(t, resp, "attention.list (scoped)", "leaf 02")
	result := asObject(t, resp["result"], "attention.list result")
	items := asArray(t, result["items"], "attention.list result.items")

	appr := findItemByID(t, items, "att:task_approval:"+apprTask, "attention items (scoped)")

	resolve := appr["resolve"]
	if resolve == nil {
		t.Fatalf("task_approval item resolve is null — passthrough target for task.approve is frozen in OW-C2")
	}
	obj := asObject(t, resolve, "item.resolve")
	requireKeys(t, obj, "item.resolve", "rpc", "params")

	if rpc := asString(t, obj["rpc"], "item.resolve.rpc"); rpc != "task.approve" {
		t.Errorf("item.resolve.rpc = %q, want %q", obj["rpc"], "task.approve")
	}
	// The named method must actually be registered on the daemon: call it
	// with an id that cannot exist; "not found"-style handler errors prove
	// the method resolves, while -32601 would mean resolve names a
	// fictional method.
	params := asObject(t, obj["params"], "item.resolve.params")
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal resolve.params: %v", err)
	}
	var probe struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(rawParams, &probe); err != nil {
		t.Fatalf("resolve.params does not match the task.approve request shape (%v): %v", err, string(rawParams))
	}
	if probe.TaskID != apprTask {
		t.Errorf("resolve.params task_id = %q, want %s", probe.TaskID, apprTask)
	}

	// passthrough liveness: task.approve is a real registered method, so
	// resolving it for THIS parked task must not answer method-not-found.
	live := client.CallError("task.approve", params)
	if e, ok := live["error"].(map[string]any); ok {
		if code, _ := e["code"].(float64); code == -32601 {
			t.Errorf("resolve.rpc %q answered method-not-found — resolve must name a registered RPC", obj["rpc"])
		}
	}
}

// requireAttentionItemKeys asserts the frozen OW-C2 item key set.
// recommendation and resolve are nullable; options/evidence must be
// arrays (contracts pin arrays, never null, for missing children);
// age_secs must be a number; created_at a string.
func requireAttentionItemKeys(t *testing.T, item map[string]any, where string) {
	t.Helper()
	requireKeys(t, item, "attention item "+where,
		"id", "kind", "project_id", "goal_id", "question", "why",
		"options", "recommendation", "evidence", "created_at", "age_secs", "resolve")
	if _, ok := item["plan_id"]; !ok {
		t.Errorf("attention item %s: missing OW-C2 key \"plan_id\"", where)
	}
	if opts, ok := item["options"].([]any); !ok {
		t.Errorf("attention item %s: options = %T, want JSON array", where, item["options"])
	} else {
		for j, o := range opts {
			opt, ok := o.(map[string]any)
			if !ok {
				t.Errorf("attention item %s: options[%d] = %v, want object", where, j, o)
				continue
			}
			requireKeys(t, opt, "attention item "+where+" options[]", "key", "label")
		}
	}
	if rec := item["recommendation"]; rec != nil {
		recObj := asObject(t, rec, "attention item "+where+" recommendation")
		requireKeys(t, recObj, "attention item "+where+" recommendation", "key", "rationale")
	}
	if _, ok := item["evidence"].([]any); !ok {
		t.Errorf("attention item %s: evidence = %T, want JSON array (may be empty, never null)", where, item["evidence"])
	}
	if _, ok := item["age_secs"].(float64); !ok {
		t.Errorf("attention item %s: age_secs = %T, want JSON number", where, item["age_secs"])
	}
	if _, ok := item["created_at"].(string); !ok {
		t.Errorf("attention item %s: created_at = %T, want JSON string", where, item["created_at"])
	}
	// resolve may be null; when present it is {rpc, params}.
	if res := item["resolve"]; res != nil {
		resObj := asObject(t, res, "attention item "+where+" resolve")
		requireKeys(t, resObj, "attention item "+where+" resolve", "rpc", "params")
	}
}

// TestAttentionList_OptionResolve (leaf-07 addition, sanctioned single
// function) pins the option-level resolve fold-in: task_approval's paired
// reject option carries resolve{rpc:"task.reject", params.task_id} naming
// a REGISTERED rpc, while options without a backend action (reopen B
// "leave closed", blocked pair) stay envelope-free. The item-level resolve
// stays verbatim (backward shape tolerance — additive key only, the frozen
// pins above must not change).
func TestAttentionList_OptionResolve(t *testing.T) {
	s := harness.Start(t)
	const (
		empID    = "ovw-optresolve-emp"
		projID   = "ovw-proj-optresolve"
		apprTask = "ovw-optresolve-task"
		rejTask  = "ovw-optresolve-rejtask"
		rejStep  = "ovw-optresolve-rejstep"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projID, "optresolve", s.ProjectDir)
	client := harness.DialRPC(t, s.SocketPath)

	goalID := createGoal(t, s, empID, "optresolve mission", "optresolve mandate", 5)
	seedPlan(t, s, "ovw-plan-optresolve", goalID, projID, apprTask, "optresolve plan", "executing", nil)
	seedTask(t, s, apprTask, goalID, "coder", "awaiting_approval",
		[][2]string{{"ovw-optresolve-step", "pending"}}, nil)
	seedTask(t, s, rejTask, goalID, "coder", "running",
		[][2]string{{rejStep, "rejected"}}, nil)

	resp := client.Call("attention.list", map[string]any{"project_id": projID})
	requireMethodNotRegistered(t, resp, "attention.list (option resolve)", "leaf 02")
	result := asObject(t, resp["result"], "attention.list result")
	items := asArray(t, result["items"], "attention.list result.items")

	// -- task_approval: option B carries task.reject -----------------------
	appr := findItemByID(t, items, "att:task_approval:"+apprTask, "option-resolve items")
	// Item-level resolve stays (backward shape pin, unchanged).
	apprResolve := asObject(t, appr["resolve"], "appr.resolve")
	if rpc := asString(t, apprResolve["rpc"], "appr.resolve.rpc"); rpc != "task.approve" {
		t.Errorf("appr item resolve.rpc = %q, want task.approve (item-level stays)", rpc)
	}
	opts := asArray(t, appr["options"], "appr.options")
	var rejectOpt map[string]any
	for _, o := range opts {
		obj := o.(map[string]any)
		if key, _ := obj["key"].(string); key == "B" {
			rejectOpt = obj
		}
	}
	if rejectOpt == nil {
		t.Fatalf("task_approval item has no option B")
	}
	optResolve, ok := rejectOpt["resolve"].(map[string]any)
	if !ok || optResolve == nil {
		t.Fatalf("task_approval option B has no resolve envelope (leaf-07 wiring: reject -> task.reject)")
	}
	if rpc := asString(t, optResolve["rpc"], "option B resolve.rpc"); rpc != "task.reject" {
		t.Errorf("option B resolve.rpc = %q, want task.reject", rpc)
	}
	params := asObject(t, optResolve["params"], "option B resolve.params")
	if tid, _ := params["task_id"].(string); tid != apprTask {
		t.Errorf("option B resolve.params.task_id = %q, want %s", tid, apprTask)
	}
	// passthrough liveness: task.reject must be a registered method.
	live := client.CallError("task.reject", params)
	if e, ok := live["error"].(map[string]any); ok {
		if code, _ := e["code"].(float64); code == -32601 {
			t.Errorf("option resolve.rpc %q answered method-not-found — must name a registered RPC", optResolve["rpc"])
		}
	}

	// -- reopen: no option carries an envelope (no paired backend rpc) ----
	reopen := findItemByID(t, items, "att:reopen:"+rejStep, "option-resolve items")
	for _, o := range asArray(t, reopen["options"], "reopen.options") {
		obj := o.(map[string]any)
		if res, present := obj["resolve"]; present && res != nil {
			t.Errorf("reopen option %v carries an option-level resolve — only task_approval.reject has a backend rpc pair (leaf-07 wiring table)", obj["key"])
		}
	}
	// -- blocked: this fixture has no pending-task dep chain, so the
	// blocked kind is absent here; its read-only posture is pinned by the
	// frozen shape sweep in TestAttentionList_Sources above (resolve may be
	// null; option envelopes only ride task_approval B per the wiring
	// table).
}
