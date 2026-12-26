package n8n

// client_impl_test.go — leaf-01-client fine-grained tests (the 00T gate
// files client_contract_test.go / breaker_test.go are authored by the
// sibling gate leaf; this file only adds implementation-level coverage and
// deliberately uses the testhelper_test.go echo server, prefixing its own
// symbols with impl* to avoid collisions).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const implToken = "tok_test_123"

// implNewClient wires a Client against the echo server.
func implNewClient(t *testing.T, e *echoMCP) *Client {
	t.Helper()
	return NewClient(Config{BaseURL: e.baseURL(), APIToken: implToken, Timeout: 5 * time.Second})
}

// TestImplHandshakeSequence asserts C2 sequence: initialize -> notifications/
// initialized -> tools/call, with the version string in the params.
func TestImplHandshakeSequence(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respond("search_workflows", `{"data":[],"count":0}`)
	c := implNewClient(t, e)
	if _, err := c.SearchWorkflows(implCtx(t), SearchQuery{}); err != nil {
		t.Fatalf("SearchWorkflows: %v", err)
	}
	// second call must NOT re-handshake (cached initialized flag)
	if _, err := c.SearchWorkflows(implCtx(t), SearchQuery{}); err != nil {
		t.Fatalf("second call: %v", err)
	}
	seq := e.rpcSequence()
	want := []string{"initialize", "notifications/initialized", "tools/call", "tools/call"}
	if len(seq) != len(want) {
		t.Fatalf("rpc sequence = %v, want %v", seq, want)
	}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("rpc sequence = %v, want %v", seq, want)
		}
	}
}

// TestImplParamsPerTool captures the exact arguments object each method
// sends (orchestrator diffs this against the spec-ref tables).
func TestImplParamsPerTool(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respond("search_workflows", `{"data":[],"count":0}`)
	e.respond("get_workflow_details", `{"workflow":{"id":"w1"}}`)
	e.respond("execute_workflow", `{"executionId":"e1","status":"started"}`)
	e.respond("get_workflow_execution", `{"execution":{"id":"e1","status":"success"}}`)
	e.respond("create_workflow_from_code", `{"workflowId":"w1","name":"n","nodeCount":2}`)
	e.respond("test_workflow", `{"executionId":"e2","status":"success"}`)
	e.respond("prepare_workflow_pin_data", `{"nodeSchemasToGenerate":{},"nodesWithoutSchema":[],"nodesSkipped":[]}`)
	e.respond("publish_workflow", `{"success":true,"workflowId":"w1","activeVersionId":"v1"}`)
	e.respond("unpublish_workflow", `{"success":true,"workflowId":"w1"}`)
	e.respond("archive_workflow", `{"archived":true,"workflowId":"w1"}`)
	c := implNewClient(t, e)
	ctx := implCtx(t)

	sub := func(name string, fn func()) {
		t.Run(name, func(t *testing.T) {
			before := len(e.toolCalls())
			fn()
			calls := e.toolCalls()
			if len(calls) != before+1 {
				t.Fatalf("expected exactly one tools/call, got %d", len(calls)-before)
			}
			got := calls[before]
			b, _ := json.Marshal(got.Params)
			t.Logf("%s params: %s", got.Tool, b)
		})
	}

	inc := true
	sub("search_full", func() {
		_, err := c.SearchWorkflows(ctx, SearchQuery{
			Query: "weekly report", ProjectID: "p1", Tags: []string{"meept"},
			Limit: 50, SortBy: "name:asc", FolderID: "0",
			IncludeSubfolders: &inc, AvailableInMCP: &inc,
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["query"] != "weekly report" || p["limit"] != float64(50) ||
		p["projectId"] != "p1" || p["folderId"] != "0" || p["availableInMCP"] != true {
		t.Fatalf("search params wrong: %v", p)
	}
	if _, ok := e.lastParams(t)["includeSubfolders"]; !ok {
		t.Fatal("includeSubfolders should be sent when set")
	}

	sub("search_minimal", func() {
		if _, err := c.SearchWorkflows(ctx, SearchQuery{}); err != nil {
			t.Fatal(err)
		}
	})
	// Minimal query sends NO keys (server normalizes defaults, master C2).
	if p := e.lastParams(t); len(p) != 0 {
		t.Fatalf("empty SearchQuery should send no params, got %v", p)
	}

	sub("details_execution", func() {
		if _, err := c.GetWorkflowDetails(ctx, "w1", "execution"); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["workflowId"] != "w1" || p["detailLevel"] != "execution" {
		t.Fatalf("details params: %v", p)
	}

	sub("details_default_full", func() {
		if _, err := c.GetWorkflowDetails(ctx, "w1", ""); err != nil {
			t.Fatal(err)
		}
	})
	if _, ok := e.lastParams(t)["detailLevel"]; ok {
		t.Fatal("empty detail must omit detailLevel (server default full)")
	}

	sub("execute", func() {
		inputs := map[string]any{"type": "webhook", "webhookData": map[string]any{"method": "POST", "body": map[string]any{"x": 1}}}
		if _, err := c.ExecuteWorkflow(ctx, "w1", "manual", "Webhook", inputs); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["workflowId"] != "w1" || p["executionMode"] != "manual" ||
		p["triggerNodeName"] != "Webhook" || p["inputs"] == nil {
		t.Fatalf("execute params: %v", p)
	}

	sub("execution_get", func() {
		if _, err := c.GetExecution(ctx, "w1", "e1"); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["workflowId"] != "w1" || p["executionId"] != "e1" {
		t.Fatalf("execution get params: %v", p)
	}

	sub("create", func() {
		if _, err := c.CreateFromCode(ctx, "export const wf = workflow({...})", "meept-promotion/evo-x", "desc", []string{"http-request"}); err != nil {
			t.Fatal(err)
		}
	})
	// review checklist: ONLY code/name/description/skillsUsed.
	if p := e.lastParams(t); len(p) != 4 {
		t.Fatalf("create params keys = %v, want exactly code/name/description/skillsUsed", keysOf(p))
	}
	if p := e.lastParams(t); p["code"] == nil || p["name"] != "meept-promotion/evo-x" ||
		p["description"] != "desc" || fmt.Sprint(p["skillsUsed"]) != "[http-request]" {
		t.Fatalf("create params values: %v", p)
	}

	sub("create_minimal", func() {
		if _, err := c.CreateFromCode(ctx, "code", "", "", nil); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); len(p) != 1 {
		t.Fatalf("minimal create should send only code, got %v", keysOf(p))
	}

	sub("test", func() {
		pin := map[string]json.RawMessage{"HTTP Request": json.RawMessage(`[{"json":{"ok":true}}]`)}
		if _, err := c.TestWorkflow(ctx, "w1", pin, 600); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["workflowId"] != "w1" || p["timeout"] != float64(600) || p["pinData"] == nil {
		t.Fatalf("test params: %v", p)
	}

	sub("test_no_pin", func() {
		if _, err := c.TestWorkflow(ctx, "w1", nil, 0); err != nil {
			t.Fatal(err)
		}
	})
	p2 := e.lastParams(t)
	if p2["pinData"] == nil {
		t.Fatal("pinData is required by the tool — must always be sent (empty object ok)")
	}
	if _, ok := p2["timeout"]; ok {
		t.Fatal("timeout=0 must omit the key")
	}

	sub("prepare_pin", func() {
		if _, err := c.PreparePinData(ctx, "w1"); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); len(p) != 1 || p["workflowId"] != "w1" {
		t.Fatalf("prepare params: %v", p)
	}

	sub("publish", func() {
		if _, err := c.PublishWorkflow(ctx, "w1", "v9"); err != nil {
			t.Fatal(err)
		}
	})
	if p := e.lastParams(t); p["workflowId"] != "w1" || p["versionId"] != "v9" {
		t.Fatalf("publish params: %v", p)
	}

	sub("unpublish", func() {
		if err := c.UnpublishWorkflow(ctx, "w1"); err != nil {
			t.Fatal(err)
		}
	})
	sub("archive", func() {
		if err := c.ArchiveWorkflow(ctx, "w1"); err != nil {
			t.Fatal(err)
		}
	})
}

// TestImplResultParsing covers content[0].text parse, structuredContent
// fallback, nullable fields, and the publicationStatus pointer absence.
func TestImplResultParsing(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respond("search_workflows", `{"data":[{"id":"a","name":"Alpha","active":true,"triggerCount":1,"availableInMCP":true,"tags":[{"id":"t1","name":"meept"}]}],"count":1}`)
	e.respondStructured("publish_workflow", `{"success":true,"workflowId":"w1","activeVersionId":"v2","publicationStatus":{"status":"published","liveVersionId":"v2","triggers":[{"nodeId":"n1","status":"activated"}]}}`)
	e.respondStructured("get_workflow_details", `{"workflow":{"id":"w1","name":"W","active":true,"versionId":"v3","activeVersionId":null,"nodeCount":4,"nodes":[{"id":"n1","name":"When called","type":"n8n-nodes-base.webhook","typeVersion":2,"parameters":{"httpMethod":"POST"}}],"connections":{},"unknownNewField":{"nested":true}},"triggerInfo":"POST to ..."}`)
	c := implNewClient(t, e)
	ctx := implCtx(t)

	got, err := c.SearchWorkflows(ctx, SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 1 || got[0].ID != "a" || got[0].Name != "Alpha" ||
		!got[0].AvailableInMCP || len(got[0].Tags) != 1 {
		t.Fatalf("preview decode wrong: %+v", got[0])
	}

	pr, err := c.PublishWorkflow(ctx, "w1", "v2")
	if err != nil {
		t.Fatalf("publish via structuredContent: %v", err)
	}
	if !pr.Success || pr.PublicationStatus == nil || pr.PublicationStatus.Status != "published" ||
		pr.PublicationStatus.LiveVersionID != "v2" ||
		len(pr.PublicationStatus.Triggers) != 1 {
		t.Fatalf("publish decode wrong: %+v", pr)
	}

	w, err := c.GetWorkflowDetails(ctx, "w1", "full")
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	if w.ID != "w1" || w.ActiveVersionID != "" || w.PublicationStatus != nil ||
		w.NodeCount != 4 || len(w.Nodes) != 1 || w.Nodes[0].Type != "n8n-nodes-base.webhook" ||
		w.TriggerInfo == "" {
		t.Fatalf("workflow decode wrong: %+v", w)
	}
}

// TestImplPublicationStatusAbsent proves the < 2.50 shape decodes with a
// nil pointer (master C1 requirement).
func TestImplPublicationStatusAbsent(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respond("publish_workflow", `{"success":true,"workflowId":"w1","activeVersionId":"v7"}`)
	c := implNewClient(t, e)
	pr, err := c.PublishWorkflow(implCtx(t), "w1", "v7")
	if err != nil {
		t.Fatal(err)
	}
	if pr.PublicationStatus != nil {
		t.Fatal("publicationStatus must stay nil when absent (instances < 2.50)")
	}
	if pr.ActiveVersionID != "v7" {
		t.Fatalf("activeVersionId: %v", pr.ActiveVersionID)
	}
}

// TestImplSSE asserts the text/event-stream parse path: skip comments and
// non-matching ids, stop at the data: line carrying our request id.
func TestImplSSE(t *testing.T) {
	var seen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := seen.Add(1) - 1
		if strings.HasSuffix(r.URL.Path, "/mcp-server/http") {
			if n == 0 { // initialize
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":99,\"result\":{\"protocolVersion\":\"2025-03-26\"}}\n\n")
				fmt.Fprint(w, ": keepalive\n")
				fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-03-26\",\"serverInfo\":{\"name\":\"sse\",\"version\":\"0\"}}}\n\n")
				return
			}
			if n == 1 { // notifications/initialized
				w.WriteHeader(http.StatusAccepted)
				return
			}
			// tools/call: matching id 2, plus a trailing event after it
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"success\\\":true,\\\"workflowId\\\":\\\"w1\\\",\\\"activeVersionId\\\":\\\"v5\\\"}\"}]}}\n\n")
			fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[]}}\n\n")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(Config{BaseURL: srv.URL, APIToken: implToken, Timeout: 5 * time.Second})
	pr, err := c.PublishWorkflow(implCtx(t), "w1", "v5")
	if err != nil {
		t.Fatalf("publish over SSE: %v", err)
	}
	if !pr.Success || pr.ActiveVersionID != "v5" {
		t.Fatalf("SSE payload decode wrong: %+v", pr)
	}
}

// TestImplInFlightTimeout: a per-request ctx deadline surfaces as a
// transient error (C7's context.DeadlineExceeded arm).
func TestImplInFlightTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp-server/http" {
			// Stall longer than any client deadline here (Go's HTTP/1
			// server does not cancel r.Context() on client disconnect, so
			// a bounded sleep — srv.Close waits at most this long).
			time.Sleep(400 * time.Millisecond)
			http.Error(w, "too late", http.StatusGatewayTimeout)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, APIToken: implToken, Timeout: 2 * time.Second})
	ctx, cancel := context.WithTimeout(implCtx(t), 150*time.Millisecond)
	defer cancel()
	_, err := c.SearchWorkflows(ctx, SearchQuery{})
	aerr := implMustAPIError(t, err)
	if !aerr.IsTransient() {
		t.Fatalf("dial/deadline must be transient, got %+v", aerr)
	}
}

// TestImplTokenNeverLeaks: every failure path's message must not contain
// the bearer token.
func TestImplTokenNeverLeaks(t *testing.T) {
	e := newEchoMCP(t, "sekret-token-DO-NOT-LEAK")
	e.bustTransport(true)
	c := implNewClient(t, e)
	_, err := c.SearchWorkflows(implCtx(t), SearchQuery{})
	aerr := implMustAPIError(t, err)
	if strings.Contains(aerr.Error(), "sekret") || strings.Contains(aerr.Error(), "Bearer") {
		t.Fatalf("token leaked into error: %v", aerr)
	}
	// bustTransport is MCP-only (see testhelper_test.go handle); bring
	// /healthz down explicitly to exercise the Health() error surface.
	e.failHealthz(true)
	if err := c.Health(implCtx(t)); err == nil {
		t.Fatal("expected health error")
	} else if strings.Contains(err.Error(), "sekret") {
		t.Fatalf("token leaked into health error: %v", err)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
