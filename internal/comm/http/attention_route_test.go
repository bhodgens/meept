package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAttentionRoute pins the OW-C2 HTTP mirror (overwatch-tab leaf 02):
// GET /api/v1/attention dispatches attention.list with the project_id
// query param (absent = "" = all) and echoes the result verbatim
// (pattern: TestProjectMissionsRoute; the live-socket pin lives in the
// hermetic e2e gate suite, e2e/suites/overwatch-apis/attention_gate_test.go).
func TestAttentionRoute(t *testing.T) {
	t.Run("nil rpcCall => 503", func(t *testing.T) {
		s := &Server{} // s.rpcCall nil by default

		req := httptest.NewRequest(http.MethodGet, "/api/v1/attention", nil)
		w := httptest.NewRecorder()
		s.handleAttentionList(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("nil rpcCall: status = %d, want 503", w.Code)
		}
	})

	t.Run("proxies attention.list with project_id", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{
			"items": []any{},
		}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/attention?project_id=p1", nil)
		w := httptest.NewRecorder()
		s.handleAttentionList(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("proxy: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if fake.Method != "attention.list" {
			t.Errorf("proxy: rpcCall method = %q, want %q", fake.Method, "attention.list")
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("proxy: params %q not a JSON object: %v", string(fake.Params), err)
		}
		if params["project_id"] != "p1" {
			t.Errorf("proxy: project_id = %q, want p1", params["project_id"])
		}
		if !strings.Contains(w.Body.String(), `"items"`) {
			t.Errorf("proxy: body %q missing %q", w.Body.String(), "items")
		}
	})

	t.Run("no query param scopes to all", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{"items": []any{}}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/attention", nil)
		w := httptest.NewRecorder()
		s.handleAttentionList(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("all-scope: status = %d, want 200", w.Code)
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("all-scope: params %q not a JSON object: %v", string(fake.Params), err)
		}
		if params["project_id"] != "" {
			t.Errorf("all-scope: project_id = %q, want \"\"", params["project_id"])
		}
	})
}
