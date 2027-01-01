package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

type mcpCRUDCall struct {
	method string
	params map[string]any
}

func decodeMCPCRUDParams(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatalf("decode rpc params %s: %v", raw, err)
	}
	return params
}

// TestMCPServersCreate_Route verifies POST /api/v1/mcp/servers dispatches
// mcp.create with the config payload, returns 200, and masks the reply.
func TestMCPServersCreate_Route(t *testing.T) {
	var got mcpCRUDCall
	s := &Server{
		rpcCall: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			got = mcpCRUDCall{method: method, params: decodeMCPCRUDParams(t, raw)}
			return mcp.ServerStatusEntry{
				Config: mcp.ServerConfig{
					Name:    "n8n",
					Type:    "http",
					URL:     "https://user:create-url-secret@n8n.example.com/mcp",
					Headers: map[string]string{"Authorization": "Bearer create-header-secret"},
					Env:     map[string]string{"API_TOKEN": "create-env-secret"},
					Command: []string{"npx", "-y", "srv", "--api-key", "create-argv-secret"},
				},
				Stats: mcp.ServerStats{State: mcp.StateActive},
			}, nil
		},
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp/servers",
		strings.NewReader(`{"config":{"name":"n8n","type":"http","url":"http://n8n:5678/mcp","headers":{"Authorization":"new-secret"}}}`))
	w := httptest.NewRecorder()
	s.handleMCPServersCreate(w, req)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	if got.method != "mcp.create" {
		t.Errorf("rpc method = %q, want mcp.create", got.method)
	}
	config, ok := got.params["config"].(map[string]any)
	if !ok {
		t.Fatalf("rpc params config = %#v, want object", got.params["config"])
	}
	if config["name"] != "n8n" {
		t.Errorf("rpc config name = %v, want n8n", config["name"])
	}

	body := w.Body.String()
	for _, secret := range []string{"create-url-secret", "create-header-secret", "create-env-secret", "create-argv-secret"} {
		if strings.Contains(body, secret) {
			t.Errorf("create reply leaked %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, `"***"`) {
		t.Errorf("create reply not masked with ***: %s", body)
	}
	if !strings.Contains(body, `"name":"n8n"`) {
		t.Errorf("create reply missing entry: %s", body)
	}
}

// TestMCPServersCreate_ErrorMapping verifies the create handler's status-code
// mapping for RPC sentinel errors, missing config, and unavailable rpc.
func TestMCPServersCreate_ErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		rpcCall    func(context.Context, string, json.RawMessage) (any, error)
		body       string
		wantStatus int
	}{
		{
			name: "already exists",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: n8n", rpc.ErrMCPAlreadyExists)
			},
			body:       `{"config":{"name":"n8n","type":"http","url":"http://n8n/mcp"}}`,
			wantStatus: http.StatusConflict,
		},
		{
			name: "invalid config",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: bad", rpc.ErrMCPInvalidConfig)
			},
			body:       `{"config":{"name":"n8n","type":"nope","url":"http://n8n/mcp"}}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "not found sentinel",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: n8n", rpc.ErrMCPNotFound)
			},
			body:       `{"config":{"name":"n8n","type":"http","url":"http://n8n/mcp"}}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "rpc internal error",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, errors.New("boom")
			},
			body:       `{"config":{"name":"n8n","type":"http","url":"http://n8n/mcp"}}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "missing config",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				t.Error("rpcCall must not be invoked when config is missing")
				return nil, nil
			},
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "rpc unavailable",
			rpcCall:    nil,
			body:       `{"config":{"name":"n8n","type":"http","url":"http://n8n/mcp"}}`,
			wantStatus: http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{rpcCall: tc.rpcCall}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp/servers", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			s.handleMCPServersCreate(w, req)
			if w.Result().StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Result().StatusCode, tc.wantStatus, w.Body.String())
			}
		})
	}
}

// TestMCPServerUpdate_Route verifies PUT /api/v1/mcp/servers/{name} dispatches
// mcp.update with the path name and forwarded config (masked sentinels
// preserved for the RPC layer to restore) and masks the reply.
func TestMCPServerUpdate_Route(t *testing.T) {
	var got mcpCRUDCall
	s := &Server{
		rpcCall: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			got = mcpCRUDCall{method: method, params: decodeMCPCRUDParams(t, raw)}
			return mcp.ServerStatusEntry{
				Config: mcp.ServerConfig{
					Name:    "n8n",
					Type:    "http",
					Headers: map[string]string{"Authorization": "Bearer update-header-secret"},
				},
				Stats: mcp.ServerStats{State: mcp.StateDisabled},
			}, nil
		},
	}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/mcp/servers/n8n",
		strings.NewReader(`{"config":{"name":"","type":"","env":{"TOKEN":"***"},"description":"new"}}`))
	req.SetPathValue("name", "n8n")
	w := httptest.NewRecorder()
	s.handleMCPServerUpdate(w, req)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	if got.method != "mcp.update" {
		t.Errorf("rpc method = %q, want mcp.update", got.method)
	}
	if got.params["name"] != "n8n" {
		t.Errorf("rpc params name = %v, want n8n", got.params["name"])
	}
	config, ok := got.params["config"].(map[string]any)
	if !ok {
		t.Fatalf("rpc params config = %#v, want object", got.params["config"])
	}
	env, _ := config["env"].(map[string]any)
	if env["TOKEN"] != mcp.SecretMask {
		t.Errorf("forwarded env TOKEN = %v, want mask sentinel preserved for RPC restore", env["TOKEN"])
	}
	if config["description"] != "new" {
		t.Errorf("forwarded description = %v, want new", config["description"])
	}

	body := w.Body.String()
	if strings.Contains(body, "update-header-secret") {
		t.Errorf("update reply leaked header value: %s", body)
	}
	if !strings.Contains(body, `"***"`) {
		t.Errorf("update reply not masked: %s", body)
	}
}

// TestMCPServerUpdate_ErrorMapping verifies the update handler's status codes
// for sentinel errors, missing path name, missing config, and unavailable rpc.
func TestMCPServerUpdate_ErrorMapping(t *testing.T) {
	okRPC := func(context.Context, string, json.RawMessage) (any, error) { return nil, nil }
	cases := []struct {
		name       string
		rpcCall    func(context.Context, string, json.RawMessage) (any, error)
		pathName   string
		body       string
		wantStatus int
	}{
		{
			name: "not found",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: n8n", rpc.ErrMCPNotFound)
			},
			pathName:   "n8n",
			body:       `{"config":{"description":"x"}}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "invalid config",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: bad", rpc.ErrMCPInvalidConfig)
			},
			pathName:   "n8n",
			body:       `{"config":{"description":"x"}}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "internal error",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, errors.New("boom")
			},
			pathName:   "n8n",
			body:       `{"config":{"description":"x"}}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "missing path name",
			rpcCall:    okRPC,
			pathName:   "",
			body:       `{"config":{"description":"x"}}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing config",
			rpcCall:    okRPC,
			pathName:   "n8n",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "rpc unavailable",
			rpcCall:    nil,
			pathName:   "n8n",
			body:       `{"config":{"description":"x"}}`,
			wantStatus: http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{rpcCall: tc.rpcCall}
			req := httptest.NewRequest(http.MethodPut, "/api/v1/mcp/servers/"+tc.pathName, strings.NewReader(tc.body))
			if tc.pathName != "" {
				req.SetPathValue("name", tc.pathName)
			}
			w := httptest.NewRecorder()
			s.handleMCPServerUpdate(w, req)
			if w.Result().StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Result().StatusCode, tc.wantStatus, w.Body.String())
			}
		})
	}
}

// TestMCPServerDelete_Route verifies DELETE /api/v1/mcp/servers/{name}
// dispatches mcp.delete with the path name and returns {"deleted": name}.
func TestMCPServerDelete_Route(t *testing.T) {
	var got mcpCRUDCall
	s := &Server{
		rpcCall: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			got = mcpCRUDCall{method: method, params: decodeMCPCRUDParams(t, raw)}
			return map[string]any{"deleted": "n8n"}, nil
		},
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/mcp/servers/n8n", http.NoBody)
	req.SetPathValue("name", "n8n")
	w := httptest.NewRecorder()
	s.handleMCPServerDelete(w, req)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	if got.method != "mcp.delete" {
		t.Errorf("rpc method = %q, want mcp.delete", got.method)
	}
	if got.params["name"] != "n8n" {
		t.Errorf("rpc params name = %v, want n8n", got.params["name"])
	}
	if !strings.Contains(w.Body.String(), `"deleted":"n8n"`) {
		t.Errorf("delete body = %s, want deleted n8n", w.Body.String())
	}
}

// TestMCPServerDelete_ErrorMapping verifies the delete handler's status codes:
// 404 not found, 400 missing name, 500 generic error, 503 unavailable rpc.
func TestMCPServerDelete_ErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		rpcCall    func(context.Context, string, json.RawMessage) (any, error)
		pathName   string
		wantStatus int
	}{
		{
			name: "not found",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: n8n", rpc.ErrMCPNotFound)
			},
			pathName:   "n8n",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "invalid name",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, fmt.Errorf("%w: bad", rpc.ErrMCPInvalidConfig)
			},
			pathName:   "n8n",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "internal error",
			rpcCall: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, errors.New("boom")
			},
			pathName:   "n8n",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "missing path name",
			rpcCall:    func(context.Context, string, json.RawMessage) (any, error) { return nil, nil },
			pathName:   "",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "rpc unavailable",
			rpcCall:    nil,
			pathName:   "n8n",
			wantStatus: http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{rpcCall: tc.rpcCall}
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/mcp/servers/"+tc.pathName, http.NoBody)
			if tc.pathName != "" {
				req.SetPathValue("name", tc.pathName)
			}
			w := httptest.NewRecorder()
			s.handleMCPServerDelete(w, req)
			if w.Result().StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Result().StatusCode, tc.wantStatus, w.Body.String())
			}
		})
	}
}
