package n8n

// client.go — typed n8n MCP client (master.md C1 methods over the C2 wire;
// C7 error classification lives here on APIError). One method per MCP tool;
// each sends tools/call with exactly the params docs/plans/n8n-spec-refs/
// mcp-tools-reference.md lists as required/used for that tool.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Code strings frozen by master.md C7 (plus non-transient codes the client
// produces for locally-detectable failures).
const (
	// CodeTransport is a dial/connection/parse-level failure — always
	// transient (C7).
	codeTransport = "TRANSPORT"
	// CodeBreakerOpen is produced by the breaker (leaf 03) around every
	// Client method — transient (C7).
	CodeBreakerOpen = "breaker_open"
)

// transientCodes: master.md C7 — everything not listed here (validation
// 4xx, review_required, policy refusals, unknown) is TERMINAL.
var transientCodes = map[string]bool{
	"TRANSPORT":    true,
	"breaker_open": true,
	"HTTP_429":     true,
	"HTTP_500":     true,
	"HTTP_502":     true,
	"HTTP_503":     true,
	"HTTP_504":     true,
}

// Config selects and authenticates an n8n instance.
type Config struct {
	BaseURL  string        // instance root, e.g. http://10.9.8.47:5678 (no trailing /mcp-server/http)
	APIToken string        // bearer token for /mcp-server/http (n8n personal access token)
	Timeout  time.Duration // per-request; 0 -> 15s default
}

// Client is a typed wrapper over n8n's instance-level MCP server.
// Safe for concurrent use. Stateless per request (one http.Client held for
// connection reuse; Close releases idle connections).
type Client struct {
	cfg        Config
	httpClient *http.Client

	mu          sync.Mutex
	initialized bool   // C2 handshake done (initialize + notifications/initialized)
	sessionID   string // echoed Mcp-Session-Id, when the server supplies one

	// initMu serializes the C2 handshake itself (A10): initialize is
	// check-then-act, so without it two concurrent first calls both
	// handshake and the losing session id breaks in-flight requests.
	// Lock order: initMu BEFORE mu, never the reverse (post and
	// resetInit take mu alone).
	initMu sync.Mutex

	nextID atomic.Int64

	brk *breaker // C3 fail-open breaker (breaker.go)
}

// NewClient builds a Client from cfg. BaseURL is trimmed of any trailing
// slash; a trailing /mcp-server/http on the configured value is tolerated
// (normalized back to the instance root).
func NewClient(cfg Config) *Client {
	base := strings.TrimRight(cfg.BaseURL, "/")
	base = strings.TrimSuffix(base, mcpPath)
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	cfg.BaseURL = base
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: cfg.Timeout,
		},
		brk: newBreaker(),
	}
}

// Close releases idle pooled connections. Safe to call multiple times.
// (No persistent connection is required by the protocol; n8n's MCP HTTP
// endpoint is stateless per request.)
func (c *Client) Close() {
	c.httpClient.CloseIdleConnections()
}

// APIError is the single error type this package returns for every
// n8n-facing failure. Tool is the MCP tool name (empty for handshake/
// transport failures outside a tool call). Code is n8n's errorCode (e.g.
// "HTTP_403", "review_required") or a client-side code: "TRANSPORT",
// "breaker_open" (C3), "PARSE", "JSONRPC_<n>". Message never contains the
// bearer token.
type APIError struct {
	Tool    string // MCP tool name that failed
	Code    string // n8n errorCode (e.g. "HTTP_403") or "TRANSPORT"
	Message string
}

func (e *APIError) Error() string {
	tool := e.Tool
	if tool == "" {
		tool = "n8n"
	}
	return fmt.Sprintf("n8n %s: %s: %s", tool, e.Code, e.Message)
}

// IsTransient implements master.md C7: retryable iff Code is in
// {TRANSPORT, breaker_open, HTTP_429/500/502/503/504} or the error chain
// wraps context.DeadlineExceeded. Everything else is TERMINAL — the stage
// machine records failed + surfaces to the user (R2, no auto-retry).
func (e *APIError) IsTransient() bool {
	if transientCodes[e.Code] {
		return true
	}
	return errors.Is(e, context.DeadlineExceeded)
}

// Unwrap surfaces context.Cause/DeadlineExceeded for callers doing
// errors.Is on ctx errors against transport failures whose cause is a
// context deadline (the http.Client reports those as *url.Error wrapping
// context.DeadlineExceeded).
func (e *APIError) Unwrap() error {
	if e.Code == codeTransport && strings.Contains(e.Message, context.DeadlineExceeded.Error()) {
		return context.DeadlineExceeded
	}
	return nil
}

// callToolDispatch is the rpc.go entry (initialize + tools/call), kept as a
// method-level indirection so the breaker leaf has a single wrap point.
// Leaf 03-breaker routes it through the C3 state machine (breaker.go):
// every C1 method's tools/call is gated, counted, and (when open)
// short-circuited with APIError{Code:"breaker_open"} — zero network.
func (c *Client) callToolDispatch(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	return c.callWithBreaker(ctx, tool, args)
}

// ---------------------------------------------------------------------------
// C1 methods — one per MCP tool. Params per docs/plans/n8n-spec-refs/
// mcp-tools-reference.md (line map in master.md C2).
// ---------------------------------------------------------------------------

// SearchWorkflows calls search_workflows (spec ref line 11) and returns
// only the match page. Callers that need the instance's total match count
// (the wire's search_workflows.count, which exceeds len(page) whenever
// limit truncates it) must use SearchWorkflowsWithCount.
func (c *Client) SearchWorkflows(ctx context.Context, q SearchQuery) ([]WorkflowPreview, error) {
	data, _, err := c.SearchWorkflowsWithCount(ctx, q)
	return data, err
}

// SearchWorkflowsWithCount is SearchWorkflows plus the server-reported
// total match count (search_workflows.count — mcp-tools-reference.md:32-
// 34: the count is the number of matching workflows, computed BEFORE the
// limit cut, so a Limit:1 probe reports the instance count rather than 1).
func (c *Client) SearchWorkflowsWithCount(ctx context.Context, q SearchQuery) ([]WorkflowPreview, int, error) {
	args := map[string]any{}
	putStr(args, "query", q.Query)
	putStr(args, "projectId", q.ProjectID)
	if len(q.Tags) > 0 {
		args["tags"] = q.Tags
	}
	if q.Limit > 0 {
		args["limit"] = q.Limit
	}
	putStr(args, "sortBy", q.SortBy)
	putStr(args, "folderId", q.FolderID)
	putBool(args, "includeSubfolders", q.IncludeSubfolders)
	putBool(args, "availableInMCP", q.AvailableInMCP)

	var res struct {
		Data  []WorkflowPreview `json:"data"`
		Count int               `json:"count"`
	}
	if err := c.invoke(ctx, "search_workflows", args, &res); err != nil {
		return nil, 0, err
	}
	return res.Data, res.Count, nil
}

// GetWorkflowDetails calls get_workflow_details (spec ref line 55).
// detail is "full" or "execution" (spec field name: detailLevel); an empty
// detail omits the parameter and lets the server default to "full".
func (c *Client) GetWorkflowDetails(ctx context.Context, id string, detail string) (*Workflow, error) {
	args := map[string]any{"workflowId": id}
	putStr(args, "detailLevel", detail)
	var res struct {
		Workflow    Workflow `json:"workflow"`
		TriggerInfo string   `json:"triggerInfo"`
	}
	if err := c.invoke(ctx, "get_workflow_details", args, &res); err != nil {
		return nil, err
	}
	w := res.Workflow
	w.TriggerInfo = res.TriggerInfo
	return &w, nil
}

// ExecuteWorkflow calls execute_workflow (spec ref line 118). mode is
// "manual" or "production" (executionMode, required). inputs is the
// discriminated variant object ({type: "chat"|"form"|"webhook", ...}) and
// is passed through verbatim; nil omits it.
func (c *Client) ExecuteWorkflow(ctx context.Context, id, mode, triggerNode string, inputs map[string]any) (*RunResult, error) {
	args := map[string]any{"workflowId": id, "executionMode": mode}
	putStr(args, "triggerNodeName", triggerNode)
	if inputs != nil {
		args["inputs"] = inputs
	}
	var res RunResult
	if err := c.invoke(ctx, "execute_workflow", args, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// GetExecution calls get_workflow_execution (spec ref line 535) with
// metadata only (includeData defaults false; the promotion flow needs the
// status/timing, never the full result data).
//
// Orchestrator ruling (2026-12-25, spec wins over C1): workflowId is
// REQUIRED by the tool, so the signature carries both ids.
func (c *Client) GetExecution(ctx context.Context, workflowID, executionID string) (*Execution, error) {
	args := map[string]any{"workflowId": workflowID, "executionId": executionID}
	var res struct {
		Execution Execution `json:"execution"`
		Error     string    `json:"error"`
	}
	if err := c.invoke(ctx, "get_workflow_execution", args, &res); err != nil {
		return nil, err
	}
	return &res.Execution, nil
}

// CreateFromCode calls create_workflow_from_code (spec ref line 1135).
// Params restricted to code/name/description/skillsUsed per the leaf
// review checklist — no projectId/folderId (the actuator connection's
// personal project is the target; spec ref line 1151).
func (c *Client) CreateFromCode(ctx context.Context, code, name, description string, skills []string) (*CreateResult, error) {
	args := map[string]any{"code": code}
	putStr(args, "name", name)
	putStr(args, "description", description)
	if len(skills) > 0 {
		args["skillsUsed"] = skills
	}
	var res CreateResult
	if err := c.invoke(ctx, "create_workflow_from_code", args, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// TestWorkflow calls test_workflow (spec ref line 168). pinData maps node
// name -> pinned JSON array; timeoutS raises the MCP execution timeout
// (0 omits it, server default 300s, spec max 3600).
func (c *Client) TestWorkflow(ctx context.Context, id string, pinData map[string]json.RawMessage, timeoutS int) (*TestResult, error) {
	args := map[string]any{"workflowId": id}
	if pinData == nil {
		pinData = map[string]json.RawMessage{}
	}
	// pinData is REQUIRED by the tool (spec ref line 181) — always sent,
	// empty object allowed.
	args["pinData"] = pinData
	if timeoutS > 0 {
		args["timeout"] = timeoutS
	}
	var res TestResult
	if err := c.invoke(ctx, "test_workflow", args, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// PreparePinData calls prepare_workflow_pin_data (spec ref line 212).
func (c *Client) PreparePinData(ctx context.Context, id string) (*PinSchemas, error) {
	args := map[string]any{"workflowId": id}
	var res PinSchemas
	if err := c.invoke(ctx, "prepare_workflow_pin_data", args, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// PublishWorkflow calls publish_workflow (spec ref line 244). versionID
// pins the exact draft version the human affirmed; empty publishes the
// current draft (never used by the promotion flow, which always pins).
func (c *Client) PublishWorkflow(ctx context.Context, id, versionID string) (*PublishResult, error) {
	args := map[string]any{"workflowId": id}
	putStr(args, "versionId", versionID)
	var res PublishResult
	if err := c.invoke(ctx, "publish_workflow", args, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// UnpublishWorkflow calls unpublish_workflow (spec ref line 277).
// A success:true + error:"" result is required; an in-payload error field
// becomes a TERMINAL APIError (n8n returns success=false objects rather
// than tool errors here, spec ref line 297).
func (c *Client) UnpublishWorkflow(ctx context.Context, id string) error {
	args := map[string]any{"workflowId": id}
	var res struct {
		Success    *bool  `json:"success"`
		WorkflowID string `json:"workflowId"`
		Error      string `json:"error"`
	}
	if err := c.invoke(ctx, "unpublish_workflow", args, &res); err != nil {
		return err
	}
	// Pointer so an ABSENT success field (the echo/gate `{}` payload, and
	// n8n error-result shapes) is not misread as explicit failure; only a
	// literal success:false with an error text is an APIError.
	if res.Success != nil && !*res.Success {
		msg := res.Error
		if msg == "" {
			msg = "unpublish_workflow returned success=false"
		}
		return &APIError{Tool: "unpublish_workflow", Code: "tool_error", Message: msg}
	}
	return nil
}

// ArchiveWorkflow calls archive_workflow (spec ref line 1288). Idempotent
// server-side (skips already-archived).
func (c *Client) ArchiveWorkflow(ctx context.Context, id string) error {
	args := map[string]any{"workflowId": id}
	var res struct {
		Archived   *bool  `json:"archived"`
		WorkflowID string `json:"workflowId"`
		Error      string `json:"error"`
	}
	if err := c.invoke(ctx, "archive_workflow", args, &res); err != nil {
		return err
	}
	// Same absent-vs-false distinction as UnpublishWorkflow.
	if res.Archived != nil && !*res.Archived {
		msg := res.Error
		if msg == "" {
			msg = "archive_workflow returned archived=false"
		}
		return &APIError{Tool: "archive_workflow", Code: "tool_error", Message: msg}
	}
	return nil
}

// Health is a plain GET {BaseURL}/healthz with a 5s timeout (master.md C1:
// NOT an MCP call — breaker probe). Non-2xx becomes APIError{Code:
// "HTTP_<status>"}; a connection failure becomes TRANSPORT. Token is not
// sent (healthz is unauthenticated on n8n).
func (c *Client) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/healthz", nil)
	if err != nil {
		return &APIError{Code: codeTransport, Message: "build health request: " + err.Error()}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return &APIError{Code: codeTransport, Message: "health request failed: " + err.Error()}
	}
	defer resp.Body.Close()
	_, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return &APIError{Code: "HTTP_" + strconv.Itoa(resp.StatusCode), Message: "healthz status " + resp.Status}
	}
	if copyErr != nil {
		// A 2xx whose body dies mid-drain is a broken transport read:
		// transient by C7, never silently ignored (errors-gate rule).
		return &APIError{Code: codeTransport, Message: "health drain: " + copyErr.Error()}
	}
	return nil
}

// invoke runs one tools/call and decodes the payload into out.
func (c *Client) invoke(ctx context.Context, tool string, args map[string]any, out any) error {
	raw, err := c.callToolDispatch(ctx, tool, args)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &APIError{Tool: tool, Code: "PARSE", Message: "cannot decode tool payload: " + err.Error()}
	}
	return nil
}

// putStr sets key only when val is non-empty (client sends only the params
// the doc lists as required/used; server normalizes the rest — master C2).
func putStr(m map[string]any, key, val string) {
	if val != "" {
		m[key] = val
	}
}

func putBool(m map[string]any, key string, val *bool) {
	if val != nil {
		m[key] = *val
	}
}
