package fake

import (
	"strings"
	"testing"
	"time"
)

// TestInitialize is the T1 gate: JSON-RPC shell + initialize handshake +
// tools/list serving exactly the 11 C2 tool names.
func TestInitialize(t *testing.T) {
	s := New(t, Options{})
	c := newClient(t, s)

	res, rpcErr := c.raw("tools/list", map[string]any{})
	if rpcErr != nil {
		t.Fatalf("tools/list rpc error: %+v", rpcErr)
	}
	rawTools, _ := res["tools"].([]any)
	if len(rawTools) != len(catalog) {
		t.Fatalf("tools/list returned %d tools, want %d", len(rawTools), len(catalog))
	}
	got := map[string]bool{}
	for _, rt := range rawTools {
		tm, _ := rt.(map[string]any)
		name, _ := tm["name"].(string)
		got[name] = true
		ann, _ := tm["annotations"].(map[string]any)
		if ann == nil {
			t.Errorf("tool %s missing annotations (readOnlyHint needed for trap 5)", name)
		}
	}
	want := []string{
		"search_workflows", "get_workflow_details", "execute_workflow",
		"test_workflow", "prepare_workflow_pin_data", "publish_workflow",
		"unpublish_workflow", "create_workflow_from_code", "update_workflow",
		"archive_workflow", "get_workflow_execution",
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("tools/list missing C2 tool %q", w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("tools/list has %d distinct names, want %d", len(got), len(want))
	}
}

// TestLifecycle is the T2 matrix: create -> test -> publish(polls) ->
// unpublish -> archive, checking state transitions at each step.
func TestLifecycle(t *testing.T) {
	s := New(t, Options{PublishActivationPolls: 2})
	s.SeedCredential("ReportHeader", "httpHeaderAuth")
	c := newClient(t, s)

	// create
	created := c.payload("create_workflow_from_code", map[string]any{
		"code": sampleSDKCode, "name": "meept-promotion/evo-x-1",
	})
	wfid, _ := created["workflowId"].(string)
	if wfid == "" {
		t.Fatalf("create returned no workflowId: %v", created)
	}
	if created["nodeCount"].(float64) != 3 {
		t.Errorf("nodeCount = %v, want 3", created["nodeCount"])
	}

	// details right after create: draft only
	details := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
	wf := details["workflow"].(map[string]any)
	if wf["active"] != false {
		t.Errorf("fresh create: active = %v, want false", wf["active"])
	}
	if wf["activeVersionId"] != nil {
		t.Errorf("fresh create: activeVersionId = %v, want null", wf["activeVersionId"])
	}
	if wf["versionId"] == "" || wf["versionId"] == nil {
		t.Errorf("fresh create: draft versionId missing")
	}
	pub := wf["publicationStatus"].(map[string]any)
	if pub["status"] != "not_published" {
		t.Errorf("publicationStatus = %v, want not_published", pub["status"])
	}

	// prepare pin data + test
	pin := c.payload("prepare_workflow_pin_data", map[string]any{"workflowId": wfid})
	if pin["nodeSchemasToGenerate"] == nil {
		t.Errorf("prepare_pin_data missing nodeSchemasToGenerate: %v", pin)
	}
	tested := c.payload("test_workflow", map[string]any{
		"workflowId": wfid,
		"pinData": map[string]any{
			"Schedule Trigger": []any{map[string]any{"json": map[string]any{}}},
			"Fetch Data":       []any{map[string]any{"json": map[string]any{"ok": true}}},
		},
		"timeout": 60,
	})
	if tested["status"] != "success" {
		t.Fatalf("test_workflow status = %v, want success (%v)", tested["status"], tested)
	}

	// publish -> in_progress (Polls=1) -> published after 1 details poll
	pubRes := c.payload("publish_workflow", map[string]any{"workflowId": wfid})
	if pubRes["success"] != false {
		t.Errorf("publish with async activation: success = %v, want false while in_progress", pubRes["success"])
	}
	ps := pubRes["publicationStatus"].(map[string]any)
	if ps["status"] != "in_progress" {
		t.Fatalf("publicationStatus.status = %v, want in_progress", ps["status"])
	}
	if pubRes["activeVersionId"] == nil {
		t.Errorf("publish set no activeVersionId")
	}
	d1 := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
	if d1["workflow"].(map[string]any)["publicationStatus"].(map[string]any)["status"] != "in_progress" {
		t.Errorf("first poll (budget 2) should still be in_progress")
	}
	// pollUntil: bounded polling loop, no blind sleep
	pollUntil(t, 2*time.Second, func() bool {
		d := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
		return d["workflow"].(map[string]any)["publicationStatus"].(map[string]any)["status"] == "published"
	})
	final := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
	fwf := final["workflow"].(map[string]any)
	if fwf["active"] != true {
		t.Errorf("after activation: active = %v, want true", fwf["active"])
	}

	// production execute now works and returns an execution id
	ex := c.payload("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "production"})
	if ex["status"] != "started" || ex["executionId"] == "" || ex["executionId"] == nil {
		t.Errorf("production execute after publish: %v", ex)
	}
	execID, _ := ex["executionId"].(string)
	eget := c.payload("get_workflow_execution", map[string]any{"workflowId": wfid, "executionId": execID})
	if eget["execution"].(map[string]any)["status"] != "success" {
		t.Errorf("get_workflow_execution status = %v", eget)
	}

	// unpublish -> production execute blocked again with exact string
	c.payload("unpublish_workflow", map[string]any{"workflowId": wfid})
	errEnv := c.toolError("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "production"})
	if errEnv["error"] != NotActiveExecuteMessage {
		t.Errorf("unpublished production exec error = %q, want %q", errEnv["error"], NotActiveExecuteMessage)
	}

	// archive
	arch := c.payload("archive_workflow", map[string]any{"workflowId": wfid})
	if arch["archived"] != true || arch["workflowId"] != wfid {
		t.Errorf("archive result = %v", arch)
	}
	if s.Workflows()[wfid].IsArchived != true {
		t.Errorf("stored workflow not archived")
	}
	// search omits archived workflows
	sr := c.payload("search_workflows", map[string]any{"query": "meept-promotion"})
	if sr["count"].(float64) != 0 {
		t.Errorf("search after archive: count = %v, want 0", sr["count"])
	}
}

// TestCredsTrap1 (T3 + trap 1) covers create_workflow_from_code fidelity:
// availableInMCP, draft version, autoAssignedCredentials, no-publish,
// builder metadata, unseeded-type note.
func TestCredsTrap1(t *testing.T) {
	s := New(t, Options{})
	s.SeedCredential("SkyKey", "httpHeaderAuth")
	c := newClient(t, s)

	created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
	wfid, _ := created["workflowId"].(string)

	// name comes from the code when not provided
	if created["name"] != "Daily Report" {
		t.Errorf("name = %v, want Daily Report (from code)", created["name"])
	}
	// autoAssignedCredentials: Set node requests nothing; the credential
	// trap fires on nodes declaring credentials — "Fetch Data" declares
	// httpHeaderAuth BUT it is an httpRequest node => SKIPPED (1187).
	// So create must NOT auto-assign to it; seeded cred remains unused.
	if aac, ok := created["autoAssignedCredentials"]; ok {
		t.Errorf("httpRequest node must be skipped in auto-assign, got %v", aac)
	}
	if note, _ := created["note"].(string); note == "" {
		t.Errorf("expected note about skipped HTTP Request nodes, got none: %v", created)
	}

	stored := s.Workflows()[wfid]
	if !stored.AvailableInMCP {
		t.Errorf("trap 1: availableInMCP not set on stored workflow")
	}
	if stored.ActiveVersionID != nil {
		t.Errorf("trap 1: create must not publish, activeVersionId=%v", *stored.ActiveVersionID)
	}
	if stored.VersionID == "" {
		t.Errorf("trap 1: no draft versionId recorded")
	}
	if stored.Meta["aiBuilderAssisted"] != true || stored.Meta["builderVariant"] != "mcp" {
		t.Errorf("trap 1: builder metadata missing: %v", stored.Meta)
	}
	// seeded credential auto-assign on a NON-http node:
	s.SeedCredential("BotKey", "slackApi")
	code2 := `export default const wf = workflow("Cred Test")
  .add(trigger("schedule", "Tick"))
  .add(node("slack", "Post").credentials("slackApi", "Bot"));`
	created2 := c.payload("create_workflow_from_code", map[string]any{"code": code2})
	wfid2, _ := created2["workflowId"].(string)
	aac, _ := created2["autoAssignedCredentials"].([]any)
	if len(aac) != 1 {
		t.Fatalf("autoAssignedCredentials = %v, want 1 entry (slackApi via seeded type match is nil here)", created2["autoAssignedCredentials"])
	}
	_ = wfid2
	entry := aac[0].(map[string]any)
	if entry["nodeName"] != "Post" || entry["credentialName"] != "BotKey" || entry["credentialType"] != "slackApi" {
		t.Errorf("autoAssigned entry = %v", entry)
	}
	// unseeded type yields note-only skip
	code3 := `export default const wf = workflow("Unseeded")
  .add(trigger("schedule", "Tick"))
  .add(node("gmail", "Send").credentials("gmailOAuth2Api", "Mail"));`
	created3 := c.payload("create_workflow_from_code", map[string]any{"code": code3})
	if aac3, ok := created3["autoAssignedCredentials"]; ok {
		t.Errorf("unseeded credential type must not auto-assign, got %v", aac3)
	}
	if note, _ := created3["note"].(string); note == "" {
		t.Errorf("unseeded type should produce a note, got none: %v", created3)
	}
	_ = code3
}

// TestTrap2 covers test_workflow pinning + timeout semantics.
func TestTrap2(t *testing.T) {
	s := New(t, Options{})
	s.SeedCredential("H", "httpHeaderAuth")
	c := newClient(t, s)
	created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
	wfid, _ := created["workflowId"].(string)

	// Pinned nodes (trigger + httpRequest) serve pin data; the Set node
	// executes. Missing pin data for a pinned node errors that node.
	res := c.payload("test_workflow", map[string]any{
		"workflowId": wfid,
		"pinData": map[string]any{
			"Schedule Trigger": []any{map[string]any{"json": map[string]any{}}},
			"Fetch Data":       []any{map[string]any{"json": map[string]any{"v": 1}}},
		},
	})
	if res["status"] != "success" {
		t.Fatalf("status = %v, want success", res["status"])
	}
	nrs, _ := res["nodeResults"].([]any)
	if len(nrs) != 3 {
		t.Fatalf("nodeResults len = %d, want 3: %v", len(nrs), res)
	}
	byName := map[string]map[string]any{}
	for _, n := range nrs {
		m := n.(map[string]any)
		byName[m["nodeName"].(string)] = m
	}
	if byName["Shape Output"]["status"] != "success" {
		t.Errorf("logic node should execute with success: %v", byName["Shape Output"])
	}
	// httpRequest node missing pin data -> that node errors, not the run.
	res2 := c.payload("test_workflow", map[string]any{
		"workflowId": wfid,
		"pinData":    map[string]any{"Schedule Trigger": []any{map[string]any{"json": map[string]any{}}}},
	})
	if res2["status"] != "error" {
		t.Errorf("missing pin data for pinned node: status = %v, want error", res2["status"])
	}
	var fetchErr bool
	for _, n := range res2["nodeResults"].([]any) {
		m := n.(map[string]any)
		if m["nodeName"] == "Fetch Data" && m["status"] == "error" {
			fetchErr = true
		}
	}
	if !fetchErr {
		t.Errorf("expected Fetch Data node error entry: %v", res2["nodeResults"])
	}

	// Timeout honored WITHOUT sleeping: declared duration > timeout.
	s.SetTestDuration(wfid, 10*time.Second)
	res3 := c.payload("test_workflow", map[string]any{
		"workflowId": wfid,
		"pinData": map[string]any{
			"Schedule Trigger": []any{map[string]any{"json": map[string]any{}}},
			"Fetch Data":       []any{map[string]any{"json": map[string]any{}}},
		},
		"timeout": 1,
	})
	if res3["status"] != "error" {
		t.Errorf("timeout: status = %v, want error", res3["status"])
	}
	if errStr, _ := res3["error"].(string); errStr == "" {
		t.Errorf("timeout: missing error message: %v", res3)
	}
}

// TestTrap3 covers async publication activation with poll counts.
func TestTrap3(t *testing.T) {
	t.Run("immediate_by_default", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
		wfid := created["workflowId"].(string)
		res := c.payload("publish_workflow", map[string]any{"workflowId": wfid})
		if res["success"] != true {
			t.Errorf("default polls=0: success = %v, want true", res["success"])
		}
		ps := res["publicationStatus"].(map[string]any)
		if ps["status"] != "published" {
			t.Errorf("status = %v, want published", ps["status"])
		}
		if ps["liveVersionId"] != res["activeVersionId"] {
			t.Errorf("liveVersionId %v != activeVersionId %v", ps["liveVersionId"], res["activeVersionId"])
		}
	})

	t.Run("versionId_pinning_and_2_polls", func(t *testing.T) {
		s := New(t, Options{PublishActivationPolls: 2})
		c := newClient(t, s)
		created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
		wfid := created["workflowId"].(string)
		v1 := s.Workflows()[wfid].VersionID

		res := c.payload("publish_workflow", map[string]any{"workflowId": wfid, "versionId": v1})
		if res["activeVersionId"] != v1 {
			t.Errorf("activeVersionId = %v, want pinned %v", res["activeVersionId"], v1)
		}
		d1 := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
		st1 := d1["workflow"].(map[string]any)["publicationStatus"].(map[string]any)["status"]
		if st1 != "in_progress" {
			t.Fatalf("poll 1 status = %v, want in_progress", st1)
		}
		d2 := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
		st2 := d2["workflow"].(map[string]any)["publicationStatus"].(map[string]any)["status"]
		if st2 != "published" {
			t.Fatalf("poll 2 status = %v, want published", st2)
		}
		if d2["workflow"].(map[string]any)["active"] != true {
			t.Errorf("active should be true after activation")
		}
	})
}

// TestSearchFilterFidelity pins the search_workflows filters the fake
// enforces: projectId (mcp-tools-reference.md:20) and tags with AND
// semantics (line 21), alongside the pre-existing availableInMCP filter
// (line 26). folderId is deliberately NOT enforced (no folder model —
// see doc.go §search_workflows filter fidelity).
func TestSearchFilterFidelity(t *testing.T) {
	s := New(t, Options{})
	c := newClient(t, s)
	tagged := map[string]any{"id": "tag_a", "name": "nightly"}
	tagged2 := map[string]any{"id": "tag_b", "name": "reporting"}
	w1 := s.AddWorkflow(&StoredWorkflow{Name: "Alpha", AvailableInMCP: true,
		ProjectID: "proj_personal_fake", Tags: []map[string]any{tagged, tagged2}})
	w2 := s.AddWorkflow(&StoredWorkflow{Name: "Beta", AvailableInMCP: true,
		ProjectID: "proj_team_x", Tags: []map[string]any{tagged}})
	w3 := s.AddWorkflow(&StoredWorkflow{Name: "Gamma", AvailableInMCP: false,
		ProjectID: "proj_personal_fake"})
	_ = w3

	counts := func(args map[string]any) (int, []string) {
		res := c.payload("search_workflows", args)
		ids := []string{}
		for _, it := range res["data"].([]any) {
			ids = append(ids, it.(map[string]any)["id"].(string))
		}
		return int(res["count"].(float64)), ids
	}
	if n, _ := counts(map[string]any{"projectId": "proj_personal_fake"}); n != 2 {
		t.Errorf("projectId=personal: count = %d, want 2", n)
	}
	if n, _ := counts(map[string]any{"projectId": "proj_team_x"}); n != 1 {
		t.Errorf("projectId=team: count = %d, want 1", n)
	}
	if n, _ := counts(map[string]any{"tags": []any{"nightly"}}); n != 2 {
		t.Errorf("tags=[nightly]: count = %d, want 2", n)
	}
	// AND semantics: only w1 has both tags.
	n, ids := counts(map[string]any{"tags": []any{"nightly", "reporting"}})
	if n != 1 || len(ids) != 1 || ids[0] != w1 {
		t.Errorf("tags AND: count = %d ids = %v, want 1 ([%s])", n, ids, w1)
	}
	n, _ = counts(map[string]any{"tags": []any{"nightly", "nonexistent"}})
	if n != 0 {
		t.Errorf("tags AND with unknown tag: count = %d, want 0", n)
	}
	if n, _ := counts(map[string]any{"availableInMCP": true}); n != 2 {
		t.Errorf("availableInMCP=true: count = %d, want 2", n)
	}
	// folderId is documented-unsupported: ignored, everything still matches.
	if n, _ := counts(map[string]any{"folderId": "folder-anything"}); n != 3 {
		t.Errorf("folderId (unsupported filter): count = %d, want 3 (all)", n)
	}
	// sanity: w2 is the team-project one
	_ = w2
}

// TestTriggerSelection pins the minimal execute_workflow triggerNodeName
// rules (mcp-tools-reference.md:128, 162-163): unknown name errors
// listing triggers; >1 eligible or input-only triggers require the name;
// a single no-input trigger auto-picks.
func TestTriggerSelection(t *testing.T) {
	node := func(name, typ string) map[string]any {
		return map[string]any{"id": "n_" + name, "name": name, "type": typ}
	}
	t.Run("unknown_name_errors_with_names", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		id := s.AddWorkflow(&StoredWorkflow{Name: "T", AvailableInMCP: true,
			Nodes: []map[string]any{node("Schedule A", "n8n-nodes-base.scheduleTrigger")}})
		env := c.toolError("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual", "triggerNodeName": "Nope"})
		msg, _ := env["error"].(string)
		if !strings.Contains(msg, "Nope") || !strings.Contains(msg, "Schedule A") {
			t.Errorf("unknown-name error should name both the bad and the available trigger: %q", msg)
		}
	})
	t.Run("two_triggers_require_name", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		id := s.AddWorkflow(&StoredWorkflow{Name: "T2", AvailableInMCP: true,
			Nodes: []map[string]any{
				node("Schedule A", "n8n-nodes-base.scheduleTrigger"),
				node("Schedule B", "n8n-nodes-base.scheduleTrigger"),
			}})
		env := c.toolError("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual"})
		msg, _ := env["error"].(string)
		if !strings.Contains(msg, "Schedule A") || !strings.Contains(msg, "Schedule B") {
			t.Errorf("multi-trigger error must list available names: %q", msg)
		}
		// naming one succeeds
		c.payload("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual", "triggerNodeName": "Schedule B"})
	})
	t.Run("webhook_only_requires_name", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		id := s.AddWorkflow(&StoredWorkflow{Name: "W", AvailableInMCP: true,
			Nodes: []map[string]any{node("My Hook", "n8n-nodes-base.webhook")}})
		env := c.toolError("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual"})
		msg, _ := env["error"].(string)
		if !strings.Contains(msg, "My Hook") {
			t.Errorf("input-requiring-only trigger error must list the name: %q", msg)
		}
		c.payload("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual", "triggerNodeName": "My Hook"})
	})
	t.Run("single_schedule_autopicks", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		id := s.AddWorkflow(&StoredWorkflow{Name: "S", AvailableInMCP: true,
			Nodes: []map[string]any{node("Schedule A", "n8n-nodes-base.scheduleTrigger")}})
		res := c.payload("execute_workflow", map[string]any{
			"workflowId": id, "executionMode": "manual"})
		if res["status"] != "started" {
			t.Errorf("single no-input trigger should auto-pick: %v", res)
		}
	})
}

// TestTrap4 proves update_workflow is partial-ops and never
// auto-publishes through the MCP path.
func TestTrap4(t *testing.T) {
	s := New(t, Options{})
	c := newClient(t, s)
	created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
	wfid := created["workflowId"].(string)
	c.payload("publish_workflow", map[string]any{"workflowId": wfid})
	before := s.Workflows()[wfid]
	activeVer := *before.ActiveVersionID
	draftVer := before.VersionID

	upd := c.payload("update_workflow", map[string]any{
		"workflowId": wfid,
		"operations": []any{
			map[string]any{"type": "addNode", "node": map[string]any{"name": "Extra", "type": "n8n-nodes-base.set"}},
		},
	})
	if upd["appliedOperations"].(float64) != 1 {
		t.Errorf("appliedOperations = %v", upd["appliedOperations"])
	}
	if upd["nodeCount"].(float64) != 4 {
		t.Errorf("nodeCount = %v, want 4", upd["nodeCount"])
	}
	after := s.Workflows()[wfid]
	if after.VersionID == draftVer {
		t.Errorf("update must produce a NEW draft version (still %s)", draftVer)
	}
	// Trap 4: published state untouched — no auto-publish, active version
	// still the old one while draft advanced.
	if after.ActiveVersionID == nil || *after.ActiveVersionID != activeVer {
		t.Errorf("MCP update changed activeVersionId: %v != %v", after.ActiveVersionID, activeVer)
	}
	if after.Publication.Status != "published" {
		t.Errorf("update touched publication: %v", after.Publication)
	}

	// Atomicity: a batch whose second op fails must save nothing.
	nodesBefore := len(after.Nodes)
	verBefore := after.VersionID
	c.toolError("update_workflow", map[string]any{
		"workflowId": wfid,
		"operations": []any{
			map[string]any{"type": "addNode", "node": map[string]any{"name": "Ghost", "type": "n8n-nodes-base.set"}},
			map[string]any{"type": "removeNode", "nodeName": "does-not-exist"},
		},
	})
	after2 := s.Workflows()[wfid]
	if len(after2.Nodes) != nodesBefore || after2.VersionID != verBefore {
		t.Errorf("failed batch must be atomic: nodes %d (was %d), version %s (was %s)",
			len(after2.Nodes), nodesBefore, after2.VersionID, verBefore)
	}
	for _, n := range after2.Nodes {
		if n["name"] == "Ghost" {
			t.Errorf("partial application leaked node from failed batch")
		}
	}
}
