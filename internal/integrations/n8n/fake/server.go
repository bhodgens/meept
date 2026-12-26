package fake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ProtocolVersion is the MCP protocol version advertised by the fake
// (master.md C2 pins "MCP-Protocol-Version: 2025-03-26").
const ProtocolVersion = "2025-03-26"

// ProtectedBlockMessage is the verbatim protected-instance error message,
// copied byte-for-byte from docs/plans/n8n-spec-refs/mcp-tools-reference.md
// line 7 (trap 5). Do not paraphrase.
const ProtectedBlockMessage = "This instance is protected. Use read-only operations or production workflow executions."

// NotActiveExecuteMessage is the exact production-execute-of-unpublished
// error string pinned by the leaf doc trap 5. The string is NOT present in
// the three pinned dumps under docs/plans/n8n-spec-refs/; it IS quoted
// verbatim on n8n's official Call n8n Workflow Tool doc page
// (https://docs.n8n.io/integrations/builtin/cluster-nodes/sub-nodes/n8n-nodes-langchain.toolworkflow
// — "the tool call fails with the error Workflow is not active and cannot
// be executed"), verified via n8n docs 2026-12-25 (orchestrator ruling).
// mcp-tools-reference.md:161 is the local anchor for the behavior ("the
// workflow must have a published (active) version"). Tests pin the string
// byte-for-byte — do not paraphrase.
const NotActiveExecuteMessage = "Workflow is not active and cannot be executed"

// MCPPath is the endpoint path clients dial (master.md C2).
const MCPPath = "/mcp-server/http"

// Failure is a tool-level error injected through an Options hook. The
// message lands verbatim in the error envelope's "error" field.
type Failure struct {
	Message   string
	ErrorCode string
	Hint      string
	// Extra merges additional top-level keys into the error envelope
	// JSON (e.g. "errors": [...]).
	Extra map[string]any
}

// Options configures a fake world. Zero value = normal instance,
// publish activates immediately.
type Options struct {
	// Protected models an n8n >= 2.47.0 read-only instance: every tool
	// without readOnlyHint returns ProtectedBlockMessage, except
	// execute_workflow with executionMode "production"
	// (mcp-tools-reference.md:7, 166).
	Protected bool

	// PublishActivationPolls is the number of get_workflow_details
	// calls a publication stays "in_progress" before flipping to
	// "published" (trap 3 async-activation model). 0 = immediate.
	PublishActivationPolls int

	// FailCreate, when set, is consulted before create validation; a
	// non-nil return short-circuits the call with that tool error.
	FailCreate func(code, name string) *Failure
	// FailUpdate, when set, short-circuits update_workflow.
	FailUpdate func(workflowID string, opCount int) *Failure
	// FailPublish, when set, short-circuits publish_workflow.
	FailPublish func(workflowID, versionID string) *Failure
	// FailTest, when set, short-circuits test_workflow.
	FailTest func(workflowID string) *Failure

	// TestDuration reports how long a test_workflow run "takes" for a
	// workflow; if it exceeds the call's timeout (seconds), the test
	// execution returns status "error" with a timeout message. nil =
	// always fast (trap 2 timeout-honoring model, sleep-free).
	TestDuration func(workflowID string) time.Duration
}

// Server is one fake n8n instance. All state is in-memory under a mutex;
// one Server == one test's world.
type Server struct {
	mu       sync.Mutex
	opts     Options
	ts       *httptest.Server
	down     bool
	reqCount atomic.Int64

	workflows  map[string]*StoredWorkflow
	creds      map[string]*storedCred
	credOrder  []string
	executions map[string]*storedExecution
	seq        int
}

// New starts the fake on a loopback httptest listener and registers a
// t.Cleanup that closes it (no goroutine leak past the test).
func New(t *testing.T, opts Options) *Server {
	t.Helper()
	s := &Server{
		opts:       opts,
		workflows:  map[string]*StoredWorkflow{},
		creds:      map[string]*storedCred{},
		executions: map[string]*storedExecution{},
	}
	s.ts = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.ts.Close)
	return s
}

// URL is the instance BaseURL for a C1 client (no trailing slash).
func (s *Server) URL() string { return s.ts.URL }

// SetDown simulates an unreachable-but-still-listening instance: healthz
// and every /mcp-server/http POST answer 503 while the listener stays
// open, so the client sees HTTP_503 (transient per master.md C7 — the
// error-classification contract; C8 is the proposal type, unrelated)
// rather than a connection error. SetDown(false) restores service.
func (s *Server) SetDown(d bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = d
}

// RequestCount is the total HTTP requests served — lets breaker tests
// assert "no network call while open" (branch review checklist).
func (s *Server) RequestCount() int64 { return s.reqCount.Load() }

// nextID hands out deterministic fake ids (never time/rand per repo
// rules; a fake world is single-threaded per test).
func (s *Server) nextID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s_fake_%04d", prefix, s.seq)
}

// ---------------------------------------------------------------- HTTP

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.reqCount.Add(1)
	switch {
	case r.URL.Path == "/healthz" && r.Method == http.MethodGet:
		s.serveHealthz(w)
	case r.URL.Path == MCPPath && r.Method == http.MethodPost:
		s.serveMCP(w, r)
	case r.URL.Path == MCPPath:
		// Streamable HTTP: GET (SSE) / DELETE (session) unsupported.
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *Server) serveHealthz(w http.ResponseWriter) {
	s.mu.Lock()
	down := s.down
	s.mu.Unlock()
	if down {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		writeStatic(w, `{"status":"unavailable"}`)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	writeStatic(w, `{"status":"ok"}`)
}

// writeStatic emits a fixed body; a write error means the peer already
// vanished (httptest teardown) — nothing left to report (errors-gate rule).
func writeStatic(w http.ResponseWriter, body string) {
	if _, err := w.Write([]byte(body)); err != nil {
		return
	}
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	down := s.down
	s.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeStatic(w, `{"error":"service unavailable"}`)
		return
	}

	var req rpcRequest
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		writeRPC(w, nil, nil, &rpcError{Code: -32700, Message: "parse error"})
		return
	}
	// Notification (no id): 202 Accepted, empty body.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		writeRPC(w, req.ID, s.initializeResult(req.Params), nil)
	case "notifications/initialized":
		writeRPC(w, req.ID, map[string]any{}, nil)
	case "ping":
		writeRPC(w, req.ID, map[string]any{}, nil)
	case "tools/list":
		writeRPC(w, req.ID, map[string]any{"tools": toolList()}, nil)
	case "tools/call":
		s.toolsCall(w, req)
	default:
		writeRPC(w, req.ID, nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method})
	}
}

func (s *Server) initializeResult(params json.RawMessage) map[string]any {
	clientVersion := ProtocolVersion
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &p) == nil && p.ProtocolVersion != "" {
		clientVersion = p.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": clientVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "fake-n8n-mcp", "version": "2.50.0-fake"},
	}
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *rpcError) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"jsonrpc": "2.0"}
	if len(id) > 0 {
		resp["id"] = json.RawMessage(id)
	}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		// Client vanished mid-response (httptest teardown); nothing left
		// to write — mirrors the daemon webhook handler's write-error shape.
		return
	}
}

// ------------------------------------------------------------- tools/call

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) toolsCall(w http.ResponseWriter, req rpcRequest) {
	var p toolCallParams
	pdec := json.NewDecoder(bytes.NewReader(req.Params))
	pdec.UseNumber()
	if err := pdec.Decode(&p); err != nil {
		writeRPC(w, req.ID, nil, &rpcError{Code: -32602, Message: "invalid params"})
		return
	}
	args := map[string]any{}
	if len(p.Arguments) > 0 {
		// UseNumber keeps integer params (timeout, limit) exact for the
		// tool handlers, which read them as json.Number.
		adec := json.NewDecoder(bytes.NewReader(p.Arguments))
		adec.UseNumber()
		if err := adec.Decode(&args); err != nil {
			writeRPC(w, req.ID, nil, &rpcError{Code: -32602, Message: "invalid arguments"})
			return
		}
	}

	if msg, blocked := s.protectedBlock(p.Name, args); blocked {
		writeRPC(w, req.ID, toolFailure(&Failure{Message: msg, ErrorCode: "HTTP_403"}), nil)
		return
	}

	var (
		result  any
		failure *Failure
	)
	s.mu.Lock()
	switch p.Name {
	case "search_workflows":
		result, failure = s.toolSearchWorkflows(args)
	case "get_workflow_details":
		result, failure = s.toolGetWorkflowDetails(args)
	case "execute_workflow":
		result, failure = s.toolExecuteWorkflow(args)
	case "test_workflow":
		result, failure = s.toolTestWorkflow(args)
	case "prepare_workflow_pin_data":
		result, failure = s.toolPreparePinData(args)
	case "publish_workflow":
		result, failure = s.toolPublishWorkflow(args)
	case "unpublish_workflow":
		result, failure = s.toolUnpublishWorkflow(args)
	case "create_workflow_from_code":
		result, failure = s.toolCreateFromCode(args)
	case "update_workflow":
		result, failure = s.toolUpdateWorkflow(args)
	case "archive_workflow":
		result, failure = s.toolArchiveWorkflow(args)
	case "get_workflow_execution":
		result, failure = s.toolGetWorkflowExecution(args)
	default:
		s.mu.Unlock()
		writeRPC(w, req.ID, nil, &rpcError{Code: -32602, Message: "unknown tool: " + p.Name})
		return
	}
	s.mu.Unlock()

	if failure != nil {
		writeRPC(w, req.ID, toolFailure(failure), nil)
		return
	}
	writeRPC(w, req.ID, toolSuccess(result), nil)
}

// protectedBlock implements the n8n >= 2.47.0 read-only gate
// (mcp-tools-reference.md:7): tools without readOnlyHint are blocked with
// the verbatim message; execute_workflow passes only in production mode.
func (s *Server) protectedBlock(tool string, args map[string]any) (string, bool) {
	s.mu.Lock()
	protected := s.opts.Protected
	s.mu.Unlock()
	if !protected || readOnlyHint[tool] {
		return "", false
	}
	if tool == "execute_workflow" {
		if mode, _ := args["executionMode"].(string); mode == "production" {
			return "", false
		}
	}
	return ProtectedBlockMessage, true
}

// toolSuccess returns the payload in BOTH content[0].text JSON and
// structuredContent, matching what the C1 client expects (it parses
// content[0].text, falling back to structuredContent).
func toolSuccess(payload any) map[string]any {
	b, err := json.Marshal(payload)
	if err != nil {
		b = []byte(`{"error":"fake internal: unencodable result"}`)
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(b)}},
		"structuredContent": payload,
		"isError":           false,
	}
}

// toolFailure renders the documented n8n >= 3.6 error style: isError with
// the JSON error object as text, no structuredContent. The fake
// consistently wraps the message as {"error": msg, "errorCode": code,
// ...Extra} so a C1 client can parse it (see doc.go §Error envelope shape
// — a documented fake design choice).
func toolFailure(f *Failure) map[string]any {
	env := map[string]any{"error": f.Message}
	if f.ErrorCode != "" {
		env["errorCode"] = f.ErrorCode
	}
	if f.Hint != "" {
		env["hint"] = f.Hint
	}
	for k, v := range f.Extra {
		env[k] = v
	}
	b, _ := json.Marshal(env)
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": string(b)}},
		"isError": true,
	}
}

// ToolText extracts the content[0].text JSON from a tools/call result —
// shared helper for tests and future leaf consumers.
func ToolText(result map[string]any) string {
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	item, _ := content[0].(map[string]any)
	text, _ := item["text"].(string)
	return text
}
