package n8n

// testhelper_test.go — minimal inline JSON-RPC echo MCP server (httptest,
// loopback-only, in-process) used ONLY by client_contract_test.go to assert
// REQUEST shape + headers, and by breaker_test.go to count traffic.
//
// Per master.md C2: endpoint {BaseURL}/mcp-server/http, JSON-RPC 2.0 over
// streamable HTTP, headers on every POST: Authorization: Bearer <token>,
// MCP-Protocol-Version: 2025-03-26, Accept: application/json,
// text/event-stream. Sequence: initialize -> notifications/initialized ->
// tools/call. Tool results arrive as result.content[0].text holding JSON
// (fallback: result.structuredContent).
//
// The full fake n8n server arrives in leaf 02-fake; nothing here may be
// depended on outside this package's tests.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

const (
	// Frozen by master.md C2.
	mcpEndpointPath = "/mcp-server/http"
	healthzPath     = "/healthz"
	// docs/plans/n8n-spec-refs/mcp-tools-reference.md; master.md C2.
	wantProtocolVersion = "2025-03-26"
)

// toolCall is a captured tools/call request from the client.
type toolCall struct {
	Tool   string
	Params map[string]any
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// echoMCP is an in-process JSON-RPC echo server that records everything the
// client sends and replies with per-tool canned results. It asserts the
// frozen C2 headers on every POST.
type echoMCP struct {
	t     *testing.T
	srv   *httptest.Server
	token string

	mu           sync.Mutex
	rpcMethods   []string // JSON-RPC method names seen, in order
	calls        []toolCall
	healthzCount int
	toolsCount   int
	bust         bool // when true, kill MCP POSTs -> transport error
	healthzDown  bool // when true, /healthz answers 503 (breaker probe fails)

	// tool -> canned reply
	payloads map[string]toolPayload
}

type toolPayload struct {
	textJSON      string
	isError       bool
	viaStructured bool // deliver result in structuredContent instead of content[0].text
}

func newEchoMCP(t *testing.T, token string) *echoMCP {
	t.Helper()
	e := &echoMCP{
		t:        t,
		token:    token,
		payloads: map[string]toolPayload{},
	}
	e.srv = httptest.NewServer(http.HandlerFunc(e.handle))
	t.Cleanup(e.srv.Close)
	return e
}

// respond sets the tools/call reply for a tool name. textJSON is placed in
// result.content[0].text (or structuredContent when viaStructured).
func (e *echoMCP) respond(tool, textJSON string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.payloads[tool] = toolPayload{textJSON: textJSON}
}

// respondError sets an isError=true reply (result.isError) holding textJSON.
func (e *echoMCP) respondError(tool, textJSON string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.payloads[tool] = toolPayload{textJSON: textJSON, isError: true}
}

// respondStructured delivers the reply via result.structuredContent only
// (the C2 documented fallback parse path).
func (e *echoMCP) respondStructured(tool, textJSON string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.payloads[tool] = toolPayload{textJSON: textJSON, viaStructured: true}
}

// bustTransport makes every subsequent MCP POST die at the TCP layer
// (connection closed with no response) => client must see a TRANSPORT
// error. /healthz keeps answering so breaker tests can separate "instance
// down for RPC" from "probe endpoint down" (C3 probe = Health()).
func (e *echoMCP) bustTransport(bust bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bust = bust
}

// failHealthz makes GET /healthz answer 503 — breaker probe failures.
func (e *echoMCP) failHealthz(down bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.healthzDown = down
}

func (e *echoMCP) baseURL() string { return e.srv.URL }

func (e *echoMCP) toolCalls() []toolCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]toolCall, len(e.calls))
	copy(out, e.calls)
	return out
}

// lastParams returns the arguments object of the most recent tools/call.
func (e *echoMCP) lastParams(t *testing.T) map[string]any {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.calls) == 0 {
		t.Fatalf("no tools/call captured")
	}
	return e.calls[len(e.calls)-1].Params
}

func (e *echoMCP) rpcSequence() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, len(e.rpcMethods))
	copy(out, e.rpcMethods)
	return out
}

// counts returns (tools/call count, healthz count) observed so far.
func (e *echoMCP) counts() (tools, healthz int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.toolsCount, e.healthzCount
}

func (e *echoMCP) handle(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	bust := e.bust
	e.mu.Unlock()
	// Per this file's bustTransport doc ("kill MCP POSTs ... /healthz
	// keeps answering") and the breaker gate's "healthz stays healthy"
	// pin: the TCP-level bust applies ONLY to the MCP endpoint. /healthz
	// failure is controlled independently by failHealthz.
	if bust && r.URL.Path == mcpEndpointPath {
		// Simulate a transport failure: hijack and close without a response.
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}

	switch r.URL.Path {
	case healthzPath:
		// master.md C1: Health(ctx) is GET {BaseURL}/healthz — NOT MCP-gated.
		e.mu.Lock()
		e.healthzCount++
		down := e.healthzDown
		e.mu.Unlock()
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	case mcpEndpointPath:
		// header assertions below
	default:
		e.t.Errorf("client hit unexpected path %q (want %q or %q per C2/C1)",
			r.URL.Path, mcpEndpointPath, healthzPath)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// C2 header contract, asserted on every MCP POST.
	if got := r.Header.Get("Authorization"); got != "Bearer "+e.token {
		e.t.Errorf("Authorization header = %q, want %q (master.md C2)", got, "Bearer "+e.token)
	}
	if got := r.Header.Get("MCP-Protocol-Version"); got != wantProtocolVersion {
		e.t.Errorf("MCP-Protocol-Version header = %q, want %q (master.md C2)", got, wantProtocolVersion)
	}
	if accept := r.Header.Get("Accept"); accept == "" {
		e.t.Errorf("missing Accept header (master.md C2: application/json, text/event-stream)")
	}

	var env rpcEnvelope
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		e.t.Errorf("client sent non-JSON-RPC body: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	e.mu.Lock()
	e.rpcMethods = append(e.rpcMethods, env.Method)
	e.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch env.Method {
	case "initialize":
		writeJSONRPCResult(w, env.ID, map[string]any{
			"protocolVersion": wantProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "meept-gate-echo", "version": "0"},
		})
	case "notifications/initialized":
		// Notifications get a 202 with no body per streamable HTTP.
		w.WriteHeader(http.StatusAccepted)
	case "tools/call":
		e.mu.Lock()
		e.toolsCount++
		e.mu.Unlock()
		var p toolCallParams
		if err := json.Unmarshal(env.Params, &p); err != nil {
			e.t.Errorf("bad tools/call params: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		e.mu.Lock()
		e.calls = append(e.calls, toolCall{Tool: p.Name, Params: p.Arguments})
		pl, ok := e.payloads[p.Name]
		e.mu.Unlock()
		if !ok {
			// Unknown tool in a gate test = test bug, not wire behavior.
			e.t.Errorf("no canned payload for tool %q", p.Name)
			writeJSONRPCResult(w, env.ID, map[string]any{
				"content": []any{map[string]any{"type": "text", "text": `{}`}},
			})
			return
		}
		res := map[string]any{}
		if pl.viaStructured {
			var parsed any
			if err := json.Unmarshal([]byte(pl.textJSON), &parsed); err != nil {
				e.t.Errorf("bad canned payload JSON for %q: %v", p.Name, err)
			}
			res["structuredContent"] = parsed
		} else {
			res["content"] = []any{map[string]any{"type": "text", "text": pl.textJSON}}
		}
		if pl.isError {
			res["isError"] = true
		}
		writeJSONRPCResult(w, env.ID, res)
	default:
		e.t.Errorf("unexpected JSON-RPC method %q", env.Method)
		writeJSONRPCError(w, env.ID, -32601, "method not found: "+env.Method)
	}
}

func writeJSONRPCResult(w http.ResponseWriter, id json.RawMessage, result map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeJSONRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
}
