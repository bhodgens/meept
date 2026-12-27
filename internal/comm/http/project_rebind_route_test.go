package http

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProjectRebindRoute pins the HTTP mirror of project.rebind (the
// project_info_dialog 'change directory...' power): POST
// /api/v1/projects/{id}/rebind dispatches to the project.rebind RPC with
// the contract params and echoes the result verbatim (pattern:
// TestProjectMissionsRoute).
func TestProjectRebindRoute(t *testing.T) {
	t.Run("nil rpcCall => 503", func(t *testing.T) {
		s := &Server{} // s.rpcCall nil by default

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/rebind", strings.NewReader(`{"path":"/tmp/x"}`))
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectRebind(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("nil rpcCall: status = %d, want 503", w.Code)
		}
	})

	t.Run("proxies project.rebind with id+path", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{
			"status":     "rebound",
			"id":         "p1",
			"name":       "elsewhere",
			"local_path": "/tmp/elsewhere",
		}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/rebind", strings.NewReader(`{"path":"/tmp/elsewhere"}`))
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectRebind(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("proxy: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if fake.Method != "project.rebind" {
			t.Errorf("rpcCall method = %q, want %q", fake.Method, "project.rebind")
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("params %q not a JSON object: %v", string(fake.Params), err)
		}
		if params["id"] != "p1" {
			t.Errorf("id = %q, want p1", params["id"])
		}
		if params["path"] != "/tmp/elsewhere" {
			t.Errorf("path = %q, want /tmp/elsewhere", params["path"])
		}
		for _, want := range []string{`"rebound"`, `"/tmp/elsewhere"`} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("body %q missing %q", w.Body.String(), want)
			}
		}
	})

	t.Run("missing path => 400", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/rebind", strings.NewReader(`{}`))
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectRebind(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("missing path: status = %d, want 400", w.Code)
		}
	})

	t.Run("rpc error propagates", func(t *testing.T) {
		// The RPC layer refuses a rebind while sessions with live work are
		// bound; the HTTP mirror must surface that as an error status, not
		// a 200 with the refusal swallowed. handleServiceError logs via
		// s.logger, so give the bare Server one (pattern: handlers that
		// reach the error branch need a non-nil logger).
		fake := &fakeRPCCall{Err: fmt.Errorf("project %q has sessions with live work bound", "p1")}
		s := &Server{rpcCall: fake.Call, logger: slog.Default()}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/rebind", strings.NewReader(`{"path":"/tmp/x"}`))
		req.SetPathValue("id", "p1")
		w := httptest.NewRecorder()
		s.handleProjectRebind(w, req)

		if w.Code == http.StatusOK {
			t.Errorf("rpc error: status = %d, want an error status (body %s)", w.Code, w.Body.String())
		}
	})
}

// TestProjectMkdirRoute pins the HTTP mirror of project.mkdir (the
// directory browser's create-folder power): POST /api/v1/projects/mkdir
// dispatches to the project.mkdir RPC with the path param.
func TestProjectMkdirRoute(t *testing.T) {
	t.Run("nil rpcCall => 503", func(t *testing.T) {
		s := &Server{}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/mkdir", strings.NewReader(`{"path":"newdir"}`))
		w := httptest.NewRecorder()
		s.handleProjectMkdir(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("nil rpcCall: status = %d, want 503", w.Code)
		}
	})

	t.Run("proxies project.mkdir with path", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{
			"status": "created",
			"path":   "/base/newdir",
		}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/mkdir", strings.NewReader(`{"path":"newdir"}`))
		w := httptest.NewRecorder()
		s.handleProjectMkdir(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("proxy: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if fake.Method != "project.mkdir" {
			t.Errorf("rpcCall method = %q, want %q", fake.Method, "project.mkdir")
		}
		var params map[string]string
		if err := json.Unmarshal(fake.Params, &params); err != nil {
			t.Fatalf("params %q not a JSON object: %v", string(fake.Params), err)
		}
		if params["path"] != "newdir" {
			t.Errorf("path = %q, want newdir", params["path"])
		}
	})

	t.Run("missing path => 400", func(t *testing.T) {
		fake := &fakeRPCCall{Result: map[string]any{}}
		s := &Server{rpcCall: fake.Call}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/mkdir", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		s.handleProjectMkdir(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("missing path: status = %d, want 400", w.Code)
		}
	})
}
