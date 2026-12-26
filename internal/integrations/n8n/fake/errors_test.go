package fake

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestErrorsTrap5 covers trap 5: unknown workflow id, unpublished
// production execute with the exact documented string, and the verbatim
// protected-mode block message (spec ref line 7 — byte-equal check).
func TestErrorsTrap5(t *testing.T) {
	// The protected message must be byte-equal to the string on line 7 of
	// the spec reference file, not a paraphrase. The pinned dump is a tree
	// invariant: its absence fails the test rather than silently skipping.
	specLine, err := specRefLine7(t)
	if err != nil {
		t.Fatalf("pinned spec dump missing or unreadable — tree invariant: %v", err)
	}
	if !strings.Contains(specLine, ProtectedBlockMessage) {
		t.Errorf("ProtectedBlockMessage not found verbatim in mcp-tools-reference.md line 7:\n line: %q\n  got: %q", specLine, ProtectedBlockMessage)
	}

	t.Run("unknown_workflow_id", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		for _, tool := range []string{"get_workflow_details", "publish_workflow", "unpublish_workflow", "archive_workflow", "test_workflow", "update_workflow", "execute_workflow"} {
			args := map[string]any{"workflowId": "wf-does-not-exist"}
			switch tool {
			case "test_workflow":
				args["pinData"] = map[string]any{}
			case "update_workflow":
				args["operations"] = []any{map[string]any{"type": "renameNode", "oldName": "a", "newName": "b"}}
			case "execute_workflow":
				args["executionMode"] = "production"
			}
			env := c.toolError(tool, args)
			msg, _ := env["error"].(string)
			if !strings.Contains(msg, "wf-does-not-exist") {
				t.Errorf("%s: error %q should name the missing id", tool, msg)
			}
			if code, _ := env["errorCode"].(string); code != "HTTP_404" {
				t.Errorf("%s: errorCode = %q, want HTTP_404", tool, code)
			}
		}
	})

	t.Run("get_workflow_execution_requires_workflow_id", func(t *testing.T) {
		// workflowId is REQUIRED by the spec tool (mcp-tools-reference.md:539);
		// the fake rejects missing/empty and cross-workflow lookups so the
		// widened C1 GetExecution(ctx, workflowID, executionID) stays honest.
		s := New(t, Options{})
		c := newClient(t, s)
		created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
		wfid := created["workflowId"].(string)

		env := c.toolError("get_workflow_execution", map[string]any{"executionId": "exec-whatever"})
		if env["error"] != "Missing required parameter: workflowId" {
			t.Errorf("missing workflowId: error = %v, want Missing required parameter", env["error"])
		}
		env = c.toolError("get_workflow_execution", map[string]any{"workflowId": "", "executionId": "exec-whatever"})
		if env["error"] != "Missing required parameter: workflowId" {
			t.Errorf("empty workflowId: error = %v, want Missing required parameter", env["error"])
		}
		// executionId is Required=Yes in the spec (mcp-tools-reference.md:546);
		// missing/empty mirrors the workflowId pattern.
		env = c.toolError("get_workflow_execution", map[string]any{"workflowId": "wf-any"})
		if env["error"] != "Missing required parameter: executionId" {
			t.Errorf("missing executionId: error = %v, want Missing required parameter", env["error"])
		}
		env = c.toolError("get_workflow_execution", map[string]any{"workflowId": "wf-any", "executionId": ""})
		if env["error"] != "Missing required parameter: executionId" {
			t.Errorf("empty executionId: error = %v, want Missing required parameter", env["error"])
		}
		// right execution under the WRONG workflowId -> 404 not found
		other := s.AddWorkflow(&StoredWorkflow{Name: "Other", AvailableInMCP: true})
		running := c.payload("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "manual"})
		execID, _ := running["executionId"].(string)
		env = c.toolError("get_workflow_execution", map[string]any{"workflowId": other, "executionId": execID})
		if code, _ := env["errorCode"].(string); code != "HTTP_404" {
			t.Errorf("cross-workflow lookup: errorCode = %v, want HTTP_404", env["errorCode"])
		}
		// correct pair works
		ok := c.payload("get_workflow_execution", map[string]any{"workflowId": wfid, "executionId": execID})
		if ok["execution"].(map[string]any)["id"] != execID {
			t.Errorf("correct pair: %v", ok)
		}
	})

	t.Run("test_workflow_requires_pin_data", func(t *testing.T) {
		// pinData is Required=Yes (mcp-tools-reference.md:181). The C1
		// client always sends it (client.go TestWorkflow: empty object
		// allowed); the fake rejects its absence like n8n's param
		// validation does.
		s := New(t, Options{})
		c := newClient(t, s)
		wfid := s.AddWorkflow(&StoredWorkflow{Name: "NoPin", AvailableInMCP: true})
		env := c.toolError("test_workflow", map[string]any{"workflowId": wfid})
		if env["error"] != "Missing required parameter: pinData" {
			t.Errorf("missing pinData: error = %v, want Missing required parameter", env["error"])
		}
		// present-but-empty is accepted (spec: empty object allowed)
		c.payload("test_workflow", map[string]any{"workflowId": wfid, "pinData": map[string]any{}})
	})

	t.Run("production_execute_requires_active", func(t *testing.T) {
		s := New(t, Options{})
		c := newClient(t, s)
		created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
		wfid := created["workflowId"].(string)

		env := c.toolError("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "production"})
		if env["error"] != NotActiveExecuteMessage {
			t.Errorf("error = %q, want exactly %q", env["error"], NotActiveExecuteMessage)
		}
		// manual mode is allowed on an unpublished workflow
		c.payload("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "manual"})
	})

	t.Run("protected_mode_blocks_non_read_only_tools", func(t *testing.T) {
		s := New(t, Options{Protected: true})
		c := newClient(t, s)
		// create/publish are themselves blocked on a protected instance,
		// so seed an ACTIVE workflow directly.
		vid := "ver_seeded_active"
		wfid := s.AddWorkflow(&StoredWorkflow{
			Name:            "Active",
			Nodes:           []map[string]any{{"id": "n1", "name": "Schedule Trigger", "type": "n8n-nodes-base.scheduleTrigger"}},
			AvailableInMCP:  true,
			Active:          true,
			ActiveVersionID: &vid,
			Publication:     &PublicationStatus{Status: "published", LiveVersionID: &vid, VersionID: &vid},
		})

		for _, tool := range []string{"create_workflow_from_code", "update_workflow", "test_workflow", "publish_workflow", "unpublish_workflow", "archive_workflow"} {
			args := map[string]any{"workflowId": wfid}
			switch tool {
			case "create_workflow_from_code":
				args = map[string]any{"code": sampleSDKCode}
			case "update_workflow":
				args["operations"] = []any{map[string]any{"type": "renameNode", "oldName": "a", "newName": "b"}}
			case "test_workflow":
				args["pinData"] = map[string]any{}
			}
			env := c.toolError(tool, args)
			if env["error"] != ProtectedBlockMessage {
				t.Errorf("%s on protected instance: error = %q, want verbatim block message", tool, env["error"])
			}
			if env["errorCode"] != "HTTP_403" {
				t.Errorf("%s: errorCode = %v, want HTTP_403", tool, env["errorCode"])
			}
		}

		// read-only tools still work
		c.payload("search_workflows", map[string]any{})
		c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
		c.payload("prepare_workflow_pin_data", map[string]any{"workflowId": wfid})

		// documented exception: execute_workflow in production mode
		// (mcp-tools-reference.md:7, 166)
		ex := c.payload("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "production"})
		if ex["status"] != "started" {
			t.Errorf("production execute on protected instance: %v", ex)
		}
		// ...but manual mode gets the block message
		env := c.toolError("execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "manual"})
		if env["error"] != ProtectedBlockMessage {
			t.Errorf("manual execute on protected instance: %q, want block message", env["error"])
		}
	})

	t.Run("injection_hooks", func(t *testing.T) {
		s := New(t, Options{
			FailCreate: func(code, name string) *Failure {
				return &Failure{Message: "instance refuses SDK code", ErrorCode: "HTTP_400"}
			},
			FailPublish: func(workflowID, versionID string) *Failure {
				return &Failure{Message: "review_required", ErrorCode: "review_required",
					Extra: map[string]any{"reason": "review_required", "success": false}}
			},
		})
		c := newClient(t, s)
		env := c.toolError("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
		if env["error"] != "instance refuses SDK code" {
			t.Errorf("FailCreate injection: %v", env)
		}
		// publish injection needs a workflow; add one directly
		wfid := s.AddWorkflow(&StoredWorkflow{Name: "pre", Nodes: []map[string]any{}})
		env2 := c.toolError("publish_workflow", map[string]any{"workflowId": wfid})
		if env2["errorCode"] != "review_required" {
			t.Errorf("FailPublish injection: %v", env2)
		}
	})
}

// TestDownMode covers trap 6: SetDown(true) keeps the listener but 503s
// healthz and tools/call; SetDown(false) recovers fully.
func TestDownMode(t *testing.T) {
	s := New(t, Options{})
	c := newClient(t, s)
	base := s.URL()

	// up: healthz ok
	if code := getJSON(t, base+"/healthz"); code != 200 {
		t.Fatalf("healthz up: status = %d, want 200", code)
	}

	s.SetDown(true)
	if code := getJSON(t, base+"/healthz"); code != 503 {
		t.Errorf("healthz down: status = %d, want 503", code)
	}
	res, rpcErr := c.raw("tools/list", map[string]any{})
	if rpcErr == nil || rpcErr.Code != 503 {
		t.Errorf("tools/call down: want HTTP 503 rpc-layer error, got result=%v err=%v", res, rpcErr)
	}
	_, rpcErr = c.call("search_workflows", map[string]any{})
	if rpcErr == nil || rpcErr.Code != 503 {
		t.Errorf("search while down: want 503, got %v", rpcErr)
	}

	s.SetDown(false)
	if code := getJSON(t, base+"/healthz"); code != 200 {
		t.Errorf("healthz after recovery: %d, want 200", code)
	}
	c.payload("search_workflows", map[string]any{})
}

// TestHealthz pins the success body shape: {"status":"ok"} exactly.
func TestHealthz(t *testing.T) {
	s := New(t, Options{})
	body := getString(t, s.URL()+"/healthz")
	var v map[string]string
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("healthz body not JSON: %q", body)
	}
	if v["status"] != "ok" {
		t.Errorf("healthz = %v, want {\"status\":\"ok\"}", v)
	}
}
