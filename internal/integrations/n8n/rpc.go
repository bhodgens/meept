package n8n

// rpc.go — private JSON-RPC 2.0 frame codec for the MCP streamable-HTTP
// transport (master.md C2). Framing style mirrors
// internal/tools/mcp/transport/http.go (Send / parseSSEResponse); reuse was
// rejected for SSRF-default and protocol-version reasons documented in
// doc.go.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/bhodgens/meept/internal/version"
)

const (
	// mcpPath and protocolVersion are frozen by master.md C2.
	mcpPath = "/mcp-server/http"

	// protocolVersion: master.md C2 pins MCP-Protocol-Version 2025-03-26
	// (n8n's instance MCP server requirement; note internal/tools/mcp's
	// older protocol.go constant is 2024-11-05 — deliberately not reused).
	protocolVersion = "2025-03-26"

	// maxResponseBytes caps a single response body read (memory guard,
	// mirrors transport.MaxResponseSize).
	maxResponseBytes = 10 * 1024 * 1024

	// maxErrBody limits how much of an HTTP error body lands in an
	// APIError.Message.
	maxErrBody = 512
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"` // nil => notification
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// rpcResp matches a JSON-RPC response envelope. Result/Error are kept raw
// so either member parses. (Renamed from rpcResp: the package test file
// testhelper_test.go owns that identifier.)
type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcErrorObj    `json:"error"`
}

type rpcErrorObj struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// toolCallResult is the MCP tools/call result object (spec: content blocks;
// n8n adds structuredContent, master.md C2).
type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	// StructuredContent keeps the raw JSON object so it can be handed
	// straight to json.Unmarshal as the C2 fallback payload.
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

type initResult struct {
	ProtocolVersion string `json:"protocolVersion"`
	ServerInfo      struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

// initialize performs the C2 handshake: initialize request followed by the
// notifications/initialized notification. Single-flight (A10): initMu is
// held across the whole handshake, so concurrent first callers serialize
// and every loser observes initialized==true instead of handshaking a
// second time (which would overwrite the winner's Mcp-Session-Id and break
// every request already in flight on it). c.mu still guards
// initialized/sessionID for the short read+write windows; initMu is always
// taken first, so the post() path (c.mu only) can never deadlock here.
func (c *Client) initialize(ctx context.Context) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()

	c.mu.Lock()
	done := c.initialized
	c.mu.Unlock()
	if done {
		return nil
	}

	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "meept-daemon",
			"version": versionString(),
		},
	}
	var res initResult
	if err := c.rpcCall(ctx, "initialize", params, &res); err != nil {
		return err
	}

	// Notification: fire-and-forget; the server answers 202 with no body.
	if _, _, err := c.post(ctx, &rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"}); err != nil {
		return err
	}

	c.mu.Lock()
	c.initialized = true
	c.mu.Unlock()
	return nil
}

// resetInit clears the handshake flag so the next call re-initializes (used
// after a transport failure so a restarted n8n instance recovers). It takes
// initMu too: a reset that landed mid-handshake would be erased by the
// handshake's own initialized=true write, leaving the caller retrying on
// the session it just invalidated.
func (c *Client) resetInit() {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	c.mu.Lock()
	c.initialized = false
	c.mu.Unlock()
}

func versionString() string {
	if v := version.Version; v != "" {
		return v
	}
	return "dev"
}

// rpcCall performs one JSON-RPC request/response round trip and unmarshals
// the `result` payload into out (when out is non-nil). Protocol-level
// errors become *APIError with Tool=method.
func (c *Client) rpcCall(ctx context.Context, method string, params any, out any) error {
	id := c.nextID.Add(1)
	env, err := c.roundTrip(ctx, &rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}, id)
	if err != nil {
		return err
	}
	if env.Error != nil {
		return &APIError{
			Tool:    method,
			Code:    fmt.Sprintf("JSONRPC_%d", env.Error.Code),
			Message: env.Error.Message,
		}
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return &APIError{Tool: method, Code: "PARSE", Message: "malformed result: " + err.Error()}
		}
	}
	return nil
}

// callTool runs a tools/call for the named MCP tool and returns the tool
// payload as raw JSON (result.content[0].text per C2, fallback
// result.structuredContent). An isError result becomes *APIError{Tool:
// toolName, ...} classified by classifyToolError (C7-relevant codes come
// from n8n's errorCode field, spec ref §create_workflow_from_code notes).
//
// One re-initialization attempt: if the client believes it is initialized
// and the round trip fails at the transport level, it re-handshakes once
// and retries (leaf 01-client Context: "a failed call to an uninitialized
// client re-initializes once then fails").
func (c *Client) callTool(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	if err := c.initialize(ctx); err != nil {
		return nil, err
	}

	payload, err := c.callToolOnce(ctx, tool, args)
	if err != nil {
		if apiErr, ok := err.(*APIError); ok && apiErr.Code == codeTransport {
			// The instance may have restarted; re-handshake once and retry.
			c.resetInit()
			if initErr := c.initialize(ctx); initErr != nil {
				return nil, err // report the original transport failure
			}
			return c.callToolOnce(ctx, tool, args)
		}
	}
	return payload, err
}

func (c *Client) callToolOnce(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	params := map[string]any{"name": tool}
	if args != nil {
		params["arguments"] = args
	}
	env, err := c.roundTrip(ctx, &rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  "tools/call",
		Params:  params,
	}, id)
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		return nil, &APIError{
			Tool:    tool,
			Code:    fmt.Sprintf("JSONRPC_%d", env.Error.Code),
			Message: env.Error.Message,
		}
	}
	if len(env.Result) == 0 {
		return nil, &APIError{Tool: tool, Code: "PARSE", Message: "empty tools/call result"}
	}
	var res toolCallResult
	if err := json.Unmarshal(env.Result, &res); err != nil {
		return nil, &APIError{Tool: tool, Code: "PARSE", Message: "malformed tools/call result: " + err.Error()}
	}

	var raw json.RawMessage
	for _, block := range res.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			raw = json.RawMessage(block.Text)
			break
		}
	}
	if raw == nil && len(res.StructuredContent) > 0 {
		raw = res.StructuredContent
	}
	if res.IsError {
		code, message := classifyToolError(raw)
		return nil, &APIError{Tool: tool, Code: code, Message: message}
	}
	if raw == nil {
		return nil, &APIError{Tool: tool, Code: "PARSE", Message: "tools/call result carried no text payload"}
	}
	return raw, nil
}

// classifyToolError maps the text payload of an isError tool result to a
// (code, message) pair. n8n puts a machine-readable errorCode in the JSON
// payload when it can (spec ref §create_workflow_from_code note: errorCode
// holds "HTTP_" + status, the error's own code, or UNKNOWN_ERROR); older
// paths (and n8n >= 3.6 error results) carry only a message string.
func classifyToolError(raw json.RawMessage) (code, message string) {
	var obj struct {
		ErrorCode string `json:"errorCode"`
		Error     string `json:"error"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if obj.ErrorCode != "" {
			if obj.Error != "" {
				return obj.ErrorCode, obj.Error
			}
			return obj.ErrorCode, obj.Message
		}
		if obj.Error != "" {
			return classifyErrorMessage(obj.Error), obj.Error
		}
		if obj.Message != "" {
			return classifyErrorMessage(obj.Message), obj.Message
		}
	}
	msg := strings.TrimSpace(string(raw))
	// Strip surrounding JSON quotes when the payload was a bare JSON string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		msg = s
	}
	if msg == "" {
		msg = "tool call failed"
	}
	return classifyErrorMessage(msg), msg
}

// classifyErrorMessage gives the documented protected-instance refusal
// (docs/plans/n8n-spec-refs/mcp-tools-reference.md:7) a TERMINAL
// HTTP_-shaped code per leaf 01-client Verified Anchors; everything else
// unstructured falls back to tool_error (also TERMINAL under C7).
func classifyErrorMessage(msg string) string {
	if strings.Contains(msg, "This instance is protected") {
		return "HTTP_403"
	}
	return "tool_error"
}

// roundTrip sends one JSON-RPC request and returns the envelope whose id
// matches wantID (SSE) or the single parsed response (JSON).
func (c *Client) roundTrip(ctx context.Context, req *rpcRequest, wantID int64) (*rpcResp, error) {
	respBody, ctype, err := c.post(ctx, req)
	if err != nil {
		return nil, err
	}
	if ctype == "text/event-stream" {
		return parseSSEForID(respBody, wantID)
	}
	var env rpcResp
	if err := json.Unmarshal(respBody, &env); err != nil {
		return nil, &APIError{Code: codeTransport, Message: "malformed JSON-RPC response"}
	}
	return &env, nil
}

// post sends one JSON-RPC message (request or notification) and returns
// the raw response body and a normalized content type ("text/event-stream"
// or "application/json"). Errors are *APIError with Code TRANSPORT (dial /
// connection failures) or HTTP_<status> (real status codes — C7 classifies
// 429/5xx as transient via the code, and the review rule forbids TRANSPORT
// swallowing an HTTP status). The bearer token never appears in errors.
func (c *Client) post(ctx context.Context, req *rpcRequest) ([]byte, string, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, "", &APIError{Code: codeTransport, Message: "marshal request: " + err.Error()}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+mcpPath, bytes.NewReader(body))
	if err != nil {
		return nil, "", &APIError{Code: codeTransport, Message: "build request: " + err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("MCP-Protocol-Version", protocolVersion)
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIToken)
	c.mu.Lock()
	sid := c.sessionID
	c.mu.Unlock()
	if sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// Never wrap err verbatim here if it could echo headers; net/http
		// error strings carry only method/URL — the URL never contains the
		// token, so this is token-safe.
		return nil, "", &APIError{Code: codeTransport, Message: "request failed: " + sanitizeURLErr(err)}
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, "application/json", nil
	}

	limited := io.LimitReader(resp.Body, maxResponseBytes)
	raw, readErr := io.ReadAll(limited)
	if readErr != nil {
		return nil, "", &APIError{Code: codeTransport, Message: "read response: " + readErr.Error()}
	}

	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > maxErrBody {
			msg = msg[:maxErrBody] + "..."
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, "", &APIError{
			Tool:    "",
			Code:    "HTTP_" + strconv.Itoa(resp.StatusCode),
			Message: msg,
		}
	}

	ctype := resp.Header.Get("Content-Type")
	if strings.Contains(ctype, "text/event-stream") {
		return raw, "text/event-stream", nil
	}
	return raw, "application/json", nil
}

// sanitizeURLErr keeps net/http error text but guarantees no Authorization
// material can leak via URL userinfo (defensive; the token lives in a
// header, never in BaseURL). The authority's userinfo is dropped WHOLE,
// userinfo and '@' both: `scheme://user:pass@host/p` becomes
// `scheme://host/p`, and the same holds for the token-only form
// `scheme://token@host/p`. An '@' that is not part of the authority (path
// segment, query, surrounding error prose) is left alone. The returned
// string carries no prefix — the caller adds the one `request failed: `.
func sanitizeURLErr(err error) string {
	msg := err.Error()
	i := strings.Index(msg, "//")
	if i < 0 {
		return msg
	}
	rest := msg[i+2:]
	at := strings.IndexByte(rest, '@')
	if at < 0 {
		return msg
	}
	// The '@' only marks userinfo when nothing that ENDS the authority
	// (path / query / fragment / the quote or space that closes the URL
	// inside the error prose) comes first.
	if end := strings.IndexAny(rest, "/?#\""); end >= 0 && end < at {
		return msg
	}
	if strings.ContainsAny(rest[:at], " 	") {
		return msg
	}
	return msg[:i+2] + rest[at+1:]
}

// parseSSEForID reads SSE data lines until one carries a JSON-RPC response
// whose id matches wantID, then stops (leaf 01-client Context: SSE rule).
// Lines may be arbitrarily long, so the scanner buffer grows to
// maxResponseBytes.
func parseSSEForID(stream []byte, wantID int64) (*rpcResp, error) {
	scanner := bufio.NewScanner(bytes.NewReader(stream))
	scanner.Buffer(make([]byte, 0, 64*1024), maxResponseBytes)
	for scanner.Scan() {
		line := scanner.Text()
		var data string
		if after, ok := strings.CutPrefix(line, "data: "); ok {
			data = after
		} else if after, ok := strings.CutPrefix(line, "data:"); ok {
			data = strings.TrimSpace(after)
		} else {
			continue
		}
		var env rpcResp
		if err := json.Unmarshal([]byte(data), &env); err != nil {
			continue
		}
		if env.Result == nil && env.Error == nil {
			continue // not a response (log/notification echo)
		}
		if idMatches(env.ID, wantID) {
			return &env, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, &APIError{Code: codeTransport, Message: "error reading SSE: " + err.Error()}
	}
	return nil, &APIError{Code: codeTransport, Message: "no matching response in SSE stream"}
}

// idMatches compares a JSON response id against our numeric request id.
func idMatches(raw json.RawMessage, want int64) bool {
	if len(raw) == 0 {
		return false
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err == nil {
		if i, err := n.Int64(); err == nil {
			return i == want
		}
	}
	// String ids (we never send them, but a proxy might echo oddly).
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s == strconv.FormatInt(want, 10)
	}
	return false
}
