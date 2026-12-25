package n8n

// error_test.go — C7 classification matrix tests (T4). Names are prefixed
// errTest*/implErr* to avoid collisions with the sibling gate-leaf files.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// implCtx returns a context bound to the test lifetime.
func implCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx
}

func implMustAPIError(t *testing.T, err error) *APIError {
	t.Helper()
	var aerr *APIError
	if !errors.As(err, &aerr) {
		t.Fatalf("error type %T (%v), want *APIError", err, err)
	}
	return aerr
}

// TestErrClassificationMatrix pins C7 exactly: the listed transient codes
// plus deadline-wrapped failures are transient; everything else terminal.
func TestErrClassificationMatrix(t *testing.T) {
	cases := []struct {
		code      string
		transient bool
	}{
		{"TRANSPORT", true},
		{"breaker_open", true},
		{"HTTP_429", true},
		{"HTTP_500", true},
		{"HTTP_502", true},
		{"HTTP_503", true},
		{"HTTP_504", true},
		// terminal per C7: validation 4xx, review_required, policy
		// refusals, unknown
		{"HTTP_400", false},
		{"HTTP_401", false},
		{"HTTP_403", false},
		{"HTTP_404", false},
		{"HTTP_409", false},
		{"review_required", false},
		{"review_pending", false},
		{"UNKNOWN_ERROR", false},
		{"tool_error", false},
		{"PARSE", false},
		{"", false},
	}
	for _, tc := range cases {
		e := &APIError{Tool: "publish_workflow", Code: tc.code, Message: "x"}
		if got := e.IsTransient(); got != tc.transient {
			t.Errorf("APIError{Code:%q}.IsTransient() = %v, want %v (master C7)", tc.code, got, tc.transient)
		}
	}
	// deadline-wrapped transport failure is transient via Unwrap
	e := &APIError{Code: "TRANSPORT", Message: "request failed: context deadline exceeded"}
	if !e.IsTransient() || !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("deadline-wrapped TRANSPORT must be transient: %+v", e)
	}
}

// TestErrToolErrorShape: an isError tool result decodes errorCode/message
// into APIError{Tool, Code, Message} (spec ref §create_workflow_from_code
// note: errorCode holds HTTP_<status> | own code | UNKNOWN_ERROR).
func TestErrToolErrorShape(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respondError("create_workflow_from_code", `{"errorCode":"HTTP_400","error":"node type not found: bogus","hint":"check spelling"}`)
	c := implNewClient(t, e)
	_, err := c.CreateFromCode(implCtx(t), "x", "", "", nil)
	aerr := implMustAPIError(t, aerrOr(err))
	if aerr.Tool != "create_workflow_from_code" || aerr.Code != "HTTP_400" ||
		!strings.Contains(aerr.Message, "node type not found") || aerr.IsTransient() {
		t.Fatalf("classification wrong: %+v", aerr)
	}
}

// TestErrProtectedInstance: the documented protected-instance refusal
// (mcp-tools-reference.md:7) is TERMINAL with an HTTP_-shaped code.
func TestErrProtectedInstance(t *testing.T) {
	e := newEchoMCP(t, implToken)
	e.respondError("publish_workflow", `"This instance is protected. Use read-only operations or production workflow executions."`)
	c := implNewClient(t, e)
	_, err := c.PublishWorkflow(implCtx(t), "w1", "v1")
	aerr := implMustAPIError(t, err)
	if aerr.Code != "HTTP_403" || aerr.IsTransient() {
		t.Fatalf("protected-instance class = %q transient=%v, want HTTP_403 terminal", aerr.Code, aerr.IsTransient())
	}
}

// TestErrTransportHTTPStatus: an HTTP 503 reply must classify as
// HTTP_503 (transient) — TRANSPORT must never swallow a real status
// (leaf review checklist).
func TestErrTransportHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("n8n down"))
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, APIToken: implToken, Timeout: 2 * time.Second})
	_, err := c.SearchWorkflows(implCtx(t), SearchQuery{})
	aerr := implMustAPIError(t, err)
	if aerr.Code != "HTTP_503" || !aerr.IsTransient() {
		t.Fatalf("503 => %+v, want HTTP_503 transient", aerr)
	}
	if strings.Contains(aerr.Error(), implToken) {
		t.Fatal("token leaked")
	}
}

// TestErrConnRefused: a dead instance yields TRANSPORT transient.
func TestErrConnRefused(t *testing.T) {
	c := NewClient(Config{BaseURL: "http://127.0.0.1:1", APIToken: implToken, Timeout: time.Second})
	_, err := c.SearchWorkflows(implCtx(t), SearchQuery{})
	aerr := implMustAPIError(t, err)
	if aerr.Code != "TRANSPORT" || !aerr.IsTransient() {
		t.Fatalf("conn refused => %+v, want TRANSPORT transient", aerr)
	}
}

// TestErrReinitOnce: transport failure resets the handshake flag; the next
// call re-initializes exactly once more, then succeeds if the server is
// back (leaf Context: re-initializes once then fails).
func TestErrReinitOnce(t *testing.T) {
	var bust atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bust.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		var env rpcResp
		dec := json.NewDecoder(r.Body)
		var raw map[string]json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		_ = env
		method := string(raw["method"])
		method = strings.Trim(method, "\"")
		id := raw["id"]
		w.Header().Set("Content-Type", "application/json")
		switch method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":{"protocolVersion":"2025-03-26"}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":{"content":[{"type":"text","text":"{\"success\":true,\"workflowId\":\"w1\"}"}]}}`))
		default:
			http.Error(w, "method?", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, APIToken: implToken, Timeout: 2 * time.Second})

	bust.Store(true)
	if err := c.UnpublishWorkflow(implCtx(t), "w1"); err == nil {
		t.Fatal("expected transport error while busting")
	}
	bust.Store(false)
	if err := c.UnpublishWorkflow(implCtx(t), "w1"); err != nil {
		t.Fatalf("after recovery: %v", err)
	}
}

// aerrOr passes through non-nil errors (helper for readability).
func aerrOr(err error) error { return err }
