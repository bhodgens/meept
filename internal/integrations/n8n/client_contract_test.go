package n8n

// client_contract_test.go — gate tests for master.md C1/C2/C7 (leaf 00T, T1).
// These tests encode the FROZEN contract: exact JSON-RPC request params per
// MCP tool, the C2 header/sequence contract (asserted in testhelper_test.go),
// result.content[0].text parsing into the C1 wire structs, the
// structuredContent fallback, and APIError population + C7 transient matrix.
//
// Wire source of truth:
// docs/plans/n8n-spec-refs/mcp-tools-reference.md — search_workflows:11,
// get_workflow_details:55, execute_workflow:118, test_workflow:168,
// prepare_workflow_pin_data:212, publish_workflow:244,
// unpublish_workflow:277, create_workflow_from_code:1135,
// archive_workflow:1288, get_workflow_execution:535.
//
// RED by design: NewClient, Config, and the C1 result types do not exist
// until leaf 01-client lands.

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

const testToken = "gatetest-token-xyz"

// stringOfActiveVersionID reads Workflow.ActiveVersionID regardless of
// whether the impl models the nullable wire field as string or *string.
// C1 pins the struct name, not that field's Go nullability.
func stringOfActiveVersionID(wf *Workflow) string {
	v := reflect.ValueOf(wf).Elem().FieldByName("ActiveVersionID")
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Ptr:
		if v.IsNil() {
			return ""
		}
		return v.Elem().String()
	default:
		return "<unexpected kind " + v.Kind().String() + ">"
	}
}

// newTestClient builds a Client against the echo MCP server with the token
// the server checks (C2: Authorization: Bearer <token>).
func newTestClient(t *testing.T, e *echoMCP) *Client {
	t.Helper()
	return NewClient(Config{
		BaseURL:  e.baseURL(),
		APIToken: testToken,
		Timeout:  5 * time.Second,
	})
}

// ---------------------------------------------------------------------------
// T1a: per-tool request param shapes (C1 signatures -> C2 wire params)
// ---------------------------------------------------------------------------

func TestClientRequestShapes(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name       string
		tool       string
		call       func(c *Client) error
		wantParams map[string]any
	}{
		{
			// docs/plans/n8n-spec-refs/mcp-tools-reference.md §search_workflows
			name: "SearchWorkflows query+limit",
			tool: "search_workflows",
			call: func(c *Client) error {
				_, err := c.SearchWorkflows(ctx, SearchQuery{Query: "daily-report", Limit: 5})
				return err
			},
			wantParams: map[string]any{"query": "daily-report", "limit": float64(5)},
		},
		{
			// C2: "Client sends only the params the doc lists as required/used"
			// — all search fields optional, so empty query sends no params.
			name: "SearchWorkflows empty omits optionals",
			tool: "search_workflows",
			call: func(c *Client) error {
				_, err := c.SearchWorkflows(ctx, SearchQuery{})
				return err
			},
			wantParams: map[string]any{},
		},
		{
			// §get_workflow_details: workflowId (yes), detailLevel.
			name: "GetWorkflowDetails full",
			tool: "get_workflow_details",
			call: func(c *Client) error {
				_, err := c.GetWorkflowDetails(ctx, "wf-1", "full")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-1", "detailLevel": "full"},
		},
		{
			name: "GetWorkflowDetails execution",
			tool: "get_workflow_details",
			call: func(c *Client) error {
				_, err := c.GetWorkflowDetails(ctx, "wf-2", "execution")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-2", "detailLevel": "execution"},
		},
		{
			// §execute_workflow: workflowId, executionMode required;
			// triggerNodeName + inputs optional.
			name: "ExecuteWorkflow manual with trigger+inputs",
			tool: "execute_workflow",
			call: func(c *Client) error {
				_, err := c.ExecuteWorkflow(ctx, "wf-3", "manual", "Webhook", map[string]any{"body": map[string]any{"k": "v"}})
				return err
			},
			wantParams: map[string]any{
				"workflowId":      "wf-3",
				"executionMode":   "manual",
				"triggerNodeName": "Webhook",
				"inputs":          map[string]any{"body": map[string]any{"k": "v"}},
			},
		},
		{
			name: "ExecuteWorkflow omits empty optionals",
			tool: "execute_workflow",
			call: func(c *Client) error {
				_, err := c.ExecuteWorkflow(ctx, "wf-4", "production", "", nil)
				return err
			},
			wantParams: map[string]any{
				"workflowId":    "wf-4",
				"executionMode": "production",
			},
		},
		{
			// §get_workflow_execution: workflowId + executionId required.
			// Orchestrator ruling (2026-12-25): spec wins over C1 — the
			// 00T tension is resolved by widening GetExecution to take
			// workflowId; this case now pins the 2-arg shape.
			name: "GetExecution",
			tool: "get_workflow_execution",
			call: func(c *Client) error {
				_, err := c.GetExecution(ctx, "wf-9", "exec-9")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-9", "executionId": "exec-9"},
		},
		{
			// §create_workflow_from_code: code required; name, description,
			// skillsUsed optional (normalized server-side).
			name: "CreateFromCode full",
			tool: "create_workflow_from_code",
			call: func(c *Client) error {
				_, err := c.CreateFromCode(ctx, "const wf = workflow()", "meept-promotion/evo-x-1", "desc", []string{"meept-evolver"})
				return err
			},
			wantParams: map[string]any{
				"code":        "const wf = workflow()",
				"name":        "meept-promotion/evo-x-1",
				"description": "desc",
				"skillsUsed":  []any{"meept-evolver"},
			},
		},
		{
			name: "CreateFromCode omits empty optionals",
			tool: "create_workflow_from_code",
			call: func(c *Client) error {
				_, err := c.CreateFromCode(ctx, "code", "n", "", nil)
				return err
			},
			wantParams: map[string]any{"code": "code", "name": "n"},
		},
		{
			// §test_workflow: workflowId + pinData required, timeout optional
			// (available from n8n 2.33.0; C1 always passes it).
			name: "TestWorkflow with pin data and timeout",
			tool: "test_workflow",
			call: func(c *Client) error {
				pin := map[string]json.RawMessage{"Fetch": json.RawMessage(`[{"json":{"a":1}}]`)}
				_, err := c.TestWorkflow(ctx, "wf-5", pin, 60)
				return err
			},
			wantParams: map[string]any{
				"workflowId": "wf-5",
				"pinData":    map[string]any{"Fetch": []any{map[string]any{"json": map[string]any{"a": float64(1)}}}},
				"timeout":    float64(60),
			},
		},
		{
			// §prepare_workflow_pin_data: workflowId only.
			name: "PreparePinData",
			tool: "prepare_workflow_pin_data",
			call: func(c *Client) error {
				_, err := c.PreparePinData(ctx, "wf-6")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-6"},
		},
		{
			// §publish_workflow: workflowId required, versionId optional
			// (version-pinned publish is the whole point of C4).
			name: "PublishWorkflow pinned version",
			tool: "publish_workflow",
			call: func(c *Client) error {
				_, err := c.PublishWorkflow(ctx, "wf-7", "ver-42")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-7", "versionId": "ver-42"},
		},
		{
			name: "PublishWorkflow empty version omits versionId",
			tool: "publish_workflow",
			call: func(c *Client) error {
				_, err := c.PublishWorkflow(ctx, "wf-7b", "")
				return err
			},
			wantParams: map[string]any{"workflowId": "wf-7b"},
		},
		{
			// §unpublish_workflow: workflowId only.
			name: "UnpublishWorkflow",
			tool: "unpublish_workflow",
			call: func(c *Client) error {
				return c.UnpublishWorkflow(ctx, "wf-8")
			},
			wantParams: map[string]any{"workflowId": "wf-8"},
		},
		{
			// §archive_workflow: workflowId only.
			name: "ArchiveWorkflow",
			tool: "archive_workflow",
			call: func(c *Client) error {
				return c.ArchiveWorkflow(ctx, "wf-9")
			},
			wantParams: map[string]any{"workflowId": "wf-9"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEchoMCP(t, testToken)
			e.respond(tc.tool, `{}`)
			c := newTestClient(t, e)
			if err := tc.call(c); err != nil {
				t.Fatalf("call returned error: %v", err)
			}
			calls := e.toolCalls()
			if len(calls) == 0 {
				t.Fatalf("no tools/call captured for %s", tc.tool)
			}
			last := calls[len(calls)-1]
			if last.Tool != tc.tool {
				t.Errorf("tool name = %q, want %q (C2 verbatim names)", last.Tool, tc.tool)
			}
			// Compare only the contract-listed keys (server normalizes the
			// rest, so extra keys are allowed; wanted keys must match).
			for k, want := range tc.wantParams {
				got, ok := last.Params[k]
				if !ok {
					t.Errorf("params missing %q (want %v); got %v", k, want, last.Params)
					continue
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("params[%q] = %#v, want %#v", k, got, want)
				}
			}
			for k := range last.Params {
				if _, ok := tc.wantParams[k]; !ok {
					t.Errorf("params sent undocumented key %q for %s (C2: send only listed params) — if the impl needs it, raise to orchestrator", k, tc.tool)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// T1b: C2 sequence + result parsing
// ---------------------------------------------------------------------------

func TestClientInitializeSequence(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respond("archive_workflow", `{"archived":true,"workflowId":"wf-a"}`)
	c := newTestClient(t, e)
	if err := c.ArchiveWorkflow(context.Background(), "wf-a"); err != nil {
		t.Fatalf("ArchiveWorkflow: %v", err)
	}
	seq := e.rpcSequence()
	if len(seq) == 0 || seq[0] != "initialize" {
		t.Fatalf("first JSON-RPC method = %v, want initialize first (C2 sequence)", seq)
	}
	// notifications/initialized must precede any tools/call.
	toolsIdx, notifIdx := -1, -1
	for i, m := range seq {
		if m == "notifications/initialized" && notifIdx < 0 {
			notifIdx = i
		}
		if m == "tools/call" && toolsIdx < 0 {
			toolsIdx = i
		}
	}
	if toolsIdx < 0 {
		t.Fatalf("no tools/call in sequence %v", seq)
	}
	if notifIdx < 0 || notifIdx > toolsIdx {
		t.Errorf("notifications/initialized (idx %d) must precede tools/call (idx %d); seq=%v", notifIdx, toolsIdx, seq)
	}
}

func TestClientResultParsing(t *testing.T) {
	ctx := context.Background()

	t.Run("SearchWorkflows preview fields", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("search_workflows", `{
			"data":[{"id":"wf-1","name":"Daily","description":"d","active":true,
			         "createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z",
			         "triggerCount":1,"availableInMCP":true,"parentFolderId":null,"tags":[]}],
			"count":1}`)
		c := newTestClient(t, e)
		got, err := c.SearchWorkflows(ctx, SearchQuery{})
		if err != nil {
			t.Fatalf("SearchWorkflows: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("len(preview) = %d, want 1", len(got))
		}
		if got[0].ID != "wf-1" || got[0].Name != "Daily" || !got[0].Active || !got[0].AvailableInMCP {
			t.Errorf("preview fields misparsed: %+v", got[0])
		}
	})

	t.Run("GetWorkflowDetails full struct", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("get_workflow_details", `{
			"workflow":{"id":"wf-2","name":"Promo","active":false,
				"isArchived":false,"versionId":"ver-2","activeVersionId":null,
				"triggerCount":1,"nodeCount":3,
				"settings":{"executionOrder":"v1"},
				"connections":{"A":{"main":[[{"node":"B","type":"main","index":0}]]}},
				"nodes":[{"id":"n1","name":"A","type":"n8n-nodes-base.set","typeVersion":3,"position":[0,0],"parameters":{}}]},
			"triggerInfo":"Webhook: POST /webhook/x"}`)
		c := newTestClient(t, e)
		wf, err := c.GetWorkflowDetails(ctx, "wf-2", "full")
		if err != nil {
			t.Fatalf("GetWorkflowDetails: %v", err)
		}
		if wf.ID != "wf-2" || wf.VersionID != "ver-2" {
			t.Errorf("workflow ids misparsed: id=%q version=%q", wf.ID, wf.VersionID)
		}
		// activeVersionId is JSON null -> must parse to the zero value
		// (empty string or nil pointer), never the literal "null".
		if av := stringOfActiveVersionID(wf); av != "" {
			t.Errorf("ActiveVersionID = %q for JSON null, want empty", av)
		}
		if len(wf.Nodes) != 1 || wf.Nodes[0].Type != "n8n-nodes-base.set" || wf.Nodes[0].Name != "A" {
			t.Errorf("nodes misparsed: %+v", wf.Nodes)
		}
		if len(wf.Connections) == 0 {
			t.Error("connections misparsed (empty)")
		}
		if wf.Active {
			t.Error("active=true, want false")
		}
	})

	t.Run("GetWorkflowDetails publicationStatus (>=2.50)", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("get_workflow_details", `{
			"workflow":{"id":"wf-2b","versionId":"ver-b","activeVersionId":"ver-b",
				"publicationStatus":{"status":"published","liveVersionId":"ver-b","pendingVersionId":null}}}`)
		c := newTestClient(t, e)
		wf, err := c.GetWorkflowDetails(ctx, "wf-2b", "full")
		if err != nil {
			t.Fatalf("GetWorkflowDetails: %v", err)
		}
		if wf.PublicationStatus == nil {
			t.Fatalf("PublicationStatus = nil, want parsed (C1: *PublicationStatus)")
		}
		if wf.PublicationStatus.Status != "published" || wf.PublicationStatus.LiveVersionID != "ver-b" {
			t.Errorf("PublicationStatus misparsed: %+v", wf.PublicationStatus)
		}
	})

	t.Run("ExecuteWorkflow RunResult", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("execute_workflow", `{"executionId":"exec-1","status":"started"}`)
		c := newTestClient(t, e)
		res, err := c.ExecuteWorkflow(ctx, "wf-3", "manual", "", nil)
		if err != nil {
			t.Fatalf("ExecuteWorkflow: %v", err)
		}
		if res.ExecutionID != "exec-1" || res.Status != "started" {
			t.Errorf("RunResult misparsed: %+v", res)
		}
	})

	t.Run("GetExecution Execution", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("get_workflow_execution", `{
			"execution":{"id":"exec-2","workflowId":"wf-4","mode":"manual","status":"success",
				"startedAt":"2026-01-01T00:00:00.000Z","stoppedAt":"2026-01-01T00:00:05.000Z"}}`)
		c := newTestClient(t, e)
		ex, err := c.GetExecution(ctx, "wf-4", "exec-2")
		if err != nil {
			t.Fatalf("GetExecution: %v", err)
		}
		if ex.ID != "exec-2" || ex.WorkflowID != "wf-4" || ex.Status != "success" {
			t.Errorf("Execution misparsed: %+v", ex)
		}
	})

	t.Run("CreateFromCode CreateResult", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("create_workflow_from_code", `{
			"workflowId":"wf-5","name":"meept-promotion/evo-1","nodeCount":4,
			"url":"http://host/wf-5",
			"autoAssignedCredentials":[{"nodeName":"N","credentialName":"C","credentialType":"httpHeaderAuth"}],
			"targetProject":{"id":"p1","name":"meept-promoter","type":"personal"}}`)
		c := newTestClient(t, e)
		res, err := c.CreateFromCode(ctx, "code", "meept-promotion/evo-1", "", nil)
		if err != nil {
			t.Fatalf("CreateFromCode: %v", err)
		}
		if res.WorkflowID != "wf-5" || res.NodeCount != 4 {
			t.Errorf("CreateResult misparsed: %+v", res)
		}
		if len(res.AutoAssignedCredentials) != 1 ||
			res.AutoAssignedCredentials[0].CredentialName != "C" ||
			res.AutoAssignedCredentials[0].CredentialType != "httpHeaderAuth" {
			t.Errorf("autoAssignedCredentials misparsed: %+v", res.AutoAssignedCredentials)
		}
	})

	t.Run("TestWorkflow TestResult incl nodeResults", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("test_workflow", `{
			"executionId":"exec-3","status":"success",
			"nodeResults":[{"nodeName":"A","status":"success","itemCounts":[2]}],
			"truncated":false}`)
		c := newTestClient(t, e)
		res, err := c.TestWorkflow(ctx, "wf-6", map[string]json.RawMessage{}, 0)
		if err != nil {
			t.Fatalf("TestWorkflow: %v", err)
		}
		if res.ExecutionID != "exec-3" || res.Status != "success" {
			t.Errorf("TestResult misparsed: %+v", res)
		}
		if len(res.NodeResults) != 1 || res.NodeResults[0].NodeName != "A" {
			t.Errorf("nodeResults misparsed: %+v", res.NodeResults)
		}
	})

	t.Run("PreparePinData PinSchemas", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("prepare_workflow_pin_data", `{
			"nodeSchemasToGenerate":{"Fetch":{"type":"object"}},
			"nodesWithoutSchema":["Cred"],
			"nodesSkipped":["Set1"],
			"coverage":{"withSchemaFromExecution":1,"withSchemaFromDefinition":0,"withoutSchema":1,"skipped":1,"total":3}}`)
		c := newTestClient(t, e)
		ps, err := c.PreparePinData(ctx, "wf-7")
		if err != nil {
			t.Fatalf("PreparePinData: %v", err)
		}
		if _, ok := ps.NodeSchemasToGenerate["Fetch"]; !ok {
			t.Errorf("nodeSchemasToGenerate misparsed: %+v", ps.NodeSchemasToGenerate)
		}
		if len(ps.NodesWithoutSchema) != 1 || ps.NodesWithoutSchema[0] != "Cred" {
			t.Errorf("nodesWithoutSchema misparsed: %+v", ps.NodesWithoutSchema)
		}
		if len(ps.NodesSkipped) != 1 || ps.NodesSkipped[0] != "Set1" {
			t.Errorf("nodesSkipped misparsed: %+v", ps.NodesSkipped)
		}
	})

	t.Run("PublishWorkflow publicationStatus present", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("publish_workflow", `{
			"success":true,"workflowId":"wf-8","activeVersionId":"ver-8",
			"publicationStatus":{"status":"published","liveVersionId":"ver-8"}}`)
		c := newTestClient(t, e)
		res, err := c.PublishWorkflow(ctx, "wf-8", "ver-8")
		if err != nil {
			t.Fatalf("PublishWorkflow: %v", err)
		}
		if !res.Success || res.WorkflowID != "wf-8" || res.ActiveVersionID != "ver-8" {
			t.Errorf("PublishResult misparsed: %+v", res)
		}
		if res.PublicationStatus == nil || res.PublicationStatus.Status != "published" {
			t.Errorf("PublicationStatus misparsed: %+v", res.PublicationStatus)
		}
	})

	t.Run("PublishWorkflow tolerates absent publicationStatus (<2.50)", func(t *testing.T) {
		// C1: "PublishResult must tolerate an absent publicationStatus
		// (instances < 2.50): field is *PublicationStatus; fall back to
		// comparing ActiveVersionID." (§publish_workflow notes: when
		// N8N_USE_WORKFLOW_PUBLICATION_SERVICE is false there is none.)
		e := newEchoMCP(t, testToken)
		e.respond("publish_workflow", `{"success":true,"workflowId":"wf-9","activeVersionId":"ver-9"}`)
		c := newTestClient(t, e)
		res, err := c.PublishWorkflow(ctx, "wf-9", "ver-9")
		if err != nil {
			t.Fatalf("PublishWorkflow on pre-2.50 payload: %v", err)
		}
		if res.PublicationStatus != nil {
			t.Errorf("PublicationStatus = %+v, want nil for absent field", res.PublicationStatus)
		}
		if res.ActiveVersionID != "ver-9" {
			t.Errorf("ActiveVersionID = %q, want ver-9 (fallback comparison input)", res.ActiveVersionID)
		}
	})

	t.Run("structuredContent fallback (C2 documented)", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respondStructured("unpublish_workflow", `{"success":true,"workflowId":"wf-10"}`)
		c := newTestClient(t, e)
		if err := c.UnpublishWorkflow(ctx, "wf-10"); err != nil {
			t.Fatalf("UnpublishWorkflow via structuredContent: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// T1c: APIError population (C1) + transient matrix (C7)
// ---------------------------------------------------------------------------

func TestClientErrorResults(t *testing.T) {
	ctx := context.Background()

	t.Run("tool error result populates APIError", func(t *testing.T) {
		// errorCode shape per spec ref note (§create_workflow_from_code:1197):
		// "HTTP_" + status, the error's own code, or UNKNOWN_ERROR.
		e := newEchoMCP(t, testToken)
		e.respondError("publish_workflow", `{"success":false,"error":"forbidden","errorCode":"HTTP_403"}`)
		c := newTestClient(t, e)
		_, err := c.PublishWorkflow(ctx, "wf-1", "v1")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err = %v (%T), want *APIError", err, err)
		}
		if apiErr.Tool != "publish_workflow" {
			t.Errorf("APIError.Tool = %q, want publish_workflow", apiErr.Tool)
		}
		if apiErr.Code != "HTTP_403" {
			t.Errorf("APIError.Code = %q, want HTTP_403", apiErr.Code)
		}
		if apiErr.Message != "forbidden" {
			t.Errorf("APIError.Message = %q, want forbidden", apiErr.Message)
		}
		if apiErr.IsTransient() {
			t.Error("HTTP_403 must be TERMINAL (C7)")
		}
	})

	t.Run("review_required is terminal (Enterprise policy)", func(t *testing.T) {
		// §publish_workflow:268 reason values.
		e := newEchoMCP(t, testToken)
		e.respondError("publish_workflow",
			`{"success":false,"error":"review needed","reason":"review_required","versionId":"v9","errorCode":"review_required"}`)
		c := newTestClient(t, e)
		_, err := c.PublishWorkflow(ctx, "wf-2", "v9")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err = %v, want *APIError", err)
		}
		if apiErr.IsTransient() {
			t.Error("review_required must be TERMINAL per C7")
		}
	})

	t.Run("text-only error result yields terminal APIError", func(t *testing.T) {
		// §archive_workflow note: from n8n 3.6.0 an error result holds only
		// the error message as text, no structured output.
		e := newEchoMCP(t, testToken)
		e.respondError("archive_workflow", `"workflow not found"`)
		c := newTestClient(t, e)
		err := c.ArchiveWorkflow(ctx, "wf-3")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err = %v (%T), want *APIError", err, err)
		}
		if apiErr.Message == "" {
			t.Error("APIError.Message empty; text-only error must surface the message")
		}
		if apiErr.IsTransient() {
			t.Error("unknown/unclassified error must be TERMINAL (C7 default)")
		}
	})

	t.Run("transport failure yields Code TRANSPORT", func(t *testing.T) {
		e := newEchoMCP(t, testToken)
		e.respond("search_workflows", `{}`)
		e.bustTransport(true)
		c := newTestClient(t, e)
		_, err := c.SearchWorkflows(ctx, SearchQuery{})
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err = %v (%T), want *APIError", err, err)
		}
		if apiErr.Code != "TRANSPORT" {
			t.Errorf("Code = %q, want TRANSPORT (C1)", apiErr.Code)
		}
		if !apiErr.IsTransient() {
			t.Error("TRANSPORT must be transient (C7)")
		}
	})
}

// TestAPIErrorIsTransient pins the C7 frozen classification matrix. It is a
// pure function of Code — no server needed.
func TestAPIErrorIsTransient(t *testing.T) {
	cases := []struct {
		code string
		want bool
	}{
		{"TRANSPORT", true},
		{"breaker_open", true},
		{"HTTP_429", true},
		{"HTTP_500", true},
		{"HTTP_502", true},
		{"HTTP_503", true},
		{"HTTP_504", true},
		{"HTTP_400", false},
		{"HTTP_403", false},
		{"HTTP_404", false},
		{"review_required", false},
		{"UNKNOWN_ERROR", false},
		{"", false},
		{"anything_else", false},
	}
	for _, tc := range cases {
		e := &APIError{Tool: "t", Code: tc.code, Message: "m"}
		if got := e.IsTransient(); got != tc.want {
			t.Errorf("APIError{Code:%q}.IsTransient() = %v, want %v (C7 matrix)", tc.code, got, tc.want)
		}
	}
}

// TestAPIErrorDeadlineExceeded pins the C7 wrapping clause: a call whose
// context expires must yield an error the stage machine can classify as
// transient — either errors.Is(err, context.DeadlineExceeded) survives the
// client's wrapping, or an *APIError with IsTransient()==true. Uses a
// pre-cancelled context: zero timing flake, purely behavioral.
func TestAPIErrorDeadlineExceeded(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respond("search_workflows", `{}`)
	c := newTestClient(t, e)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // deadline already blown
	_, err := c.SearchWorkflows(ctx, SearchQuery{})
	if err == nil {
		t.Fatal("call on cancelled context returned nil error")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return // context error surfaced unwrapped-but-recognizable: transient class
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if !apiErr.IsTransient() {
			t.Errorf("context-expiry error classified terminal: %+v (C7: transient)", apiErr)
		}
		return
	}
	t.Errorf("unclassifiable error from context expiry: %v (%T)", err, err)
}

// ---------------------------------------------------------------------------
// T1d: Health (C1: plain GET {BaseURL}/healthz, 5s — not an MCP tool)
// ---------------------------------------------------------------------------

func TestClientHealth(t *testing.T) {
	e := newEchoMCP(t, testToken)
	c := newTestClient(t, e)
	if err := c.Health(context.Background()); err != nil {
		t.Fatalf("Health against 200 /healthz: %v", err)
	}
	tools, healthz := e.counts()
	if tools != 0 {
		t.Errorf("Health issued %d tools/call, want 0 (C1: plain GET healthz)", tools)
	}
	if healthz != 1 {
		t.Errorf("healthz hits = %d, want 1", healthz)
	}

	e.failHealthz(true)
	if err := c.Health(context.Background()); err == nil {
		t.Fatal("Health against 503 /healthz returned nil, want error (breaker probe input, C3)")
	}
}

// TestClientConfigDefaultTimeout documents C1: Timeout 0 -> 15s default.
// Behaviorally pinned by a hanging server exceeding a shorter explicit
// timeout would be flaky; instead assert only that a zero Timeout is accepted
// and calls still work (the 15s default is implementation-internal).
func TestClientConfigDefaultTimeout(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respond("archive_workflow", `{"archived":true,"workflowId":"wf-d"}`)
	c := NewClient(Config{BaseURL: e.baseURL(), APIToken: testToken})
	if err := c.ArchiveWorkflow(context.Background(), "wf-d"); err != nil {
		t.Fatalf("ArchiveWorkflow with zero Timeout: %v", err)
	}
}
