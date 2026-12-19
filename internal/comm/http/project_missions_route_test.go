package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProjectMissionsRoute pins the OW-C1 HTTP mirror (overwatch-tab
// leaf 01): GET /api/v1/projects/{id}/missions and the all-scope alias
// dispatch to the project.missions RPC with the contract params and echo
// the result verbatim (pattern: TestIntakeHandlers_ProxiesMethod; the
// live-socket same-JSON pin lives in the hermetic e2e gate suite,
// e2e/suites/overwatch-apis/project_missions_gate_test.go).
func TestProjectMissionsRoute(t *testing.T) {
	t.Run("nil rpcCall => 503", func(t *testing.T) {
		s := &Server{} // s.rpcCall nil by default

		req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/p1/missions", nil)
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectMissions(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("nil rpcCall: status = %d, want 503", w.Code)
		}
	})

	t.Run("scoped proxies project.missions with project_id", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{
			"project":   map[string]any{"id": "p1"},
			"missions":  []any{},
			"attention": []any{},
		}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/p1/missions", nil)
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectMissions(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("proxy: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if fake.Method != "project.missions" {
			t.Errorf("proxy: rpcCall method = %q, want %q", fake.Method, "project.missions")
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("proxy: params %q not a JSON object: %v", string(fake.Params), err)
		}
		if params["project_id"] != "p1" {
			t.Errorf("proxy: project_id = %q, want p1", params["project_id"])
		}
		for _, want := range []string{`"project"`, `"missions"`, `"attention"`} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("proxy: body %q missing %q", w.Body.String(), want)
			}
		}
	})

	t.Run("all-scope alias sends empty project_id", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{"missions": []any{}, "attention": []any{}}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/missions", nil)
		w := httptest.NewRecorder()
		s.handleMissionsAll(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("all-scope: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if fake.Method != "project.missions" {
			t.Errorf("all-scope: rpcCall method = %q, want %q", fake.Method, "project.missions")
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("all-scope: params %q not a JSON object: %v", string(fake.Params), err)
		}
		if v, ok := params["project_id"]; !ok || v != "" {
			t.Errorf("all-scope: project_id = %q (present=%v), want empty string", v, ok)
		}
	})
}
