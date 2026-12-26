package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tools/mcp"
)

// TestMCPServersList_MasksHeaderValues (F4-mask read-side): an mcp.list
// reply carrying a materialized Authorization bearer value must never be
// served verbatim over HTTP — the response JSON shows the header KEY with
// the value replaced by "***", and the secret string appears nowhere.
func TestMCPServersList_MasksHeaderValues(t *testing.T) {
	const secret = "Bearer super-secret-token-abc123"
	fakeResult := map[string]any{
		"servers": []map[string]any{
			{
				"config": map[string]any{
					"name": "n8n",
					"type": "http",
					"url":  "http://n8n:5678/mcp-server/http",
					"headers": map[string]any{
						"Authorization": secret,
						"X-Api-Key":     "key-material-999",
					},
				},
				"stats": map[string]any{"state": "active"},
			},
		},
	}
	s := &Server{
		rpcCall: func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method != "mcp.list" {
				t.Errorf("rpc method = %q, want mcp.list", method)
			}
			return fakeResult, nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/servers", http.NoBody)
	w := httptest.NewRecorder()
	s.handleMCPServersList(w, req)

	body := w.Body.String()
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Result().StatusCode)
	}
	if strings.Contains(body, "super-secret-token-abc123") {
		t.Errorf("response leaked bearer token value: %s", body)
	}
	if strings.Contains(body, "key-material-999") {
		t.Errorf("response leaked api key header value: %s", body)
	}
	if !strings.Contains(body, `"Authorization"`) {
		t.Errorf("header key names should stay visible: %s", body)
	}

	var env struct {
		Servers []struct {
			Config struct {
				Headers map[string]string `json:"headers"`
			} `json:"config"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body %s)", err, body)
	}
	if len(env.Servers) != 1 {
		t.Fatalf("servers len = %d, want 1", len(env.Servers))
	}
	if got := env.Servers[0].Config.Headers["Authorization"]; got != "***" {
		t.Errorf("Authorization value = %q, want ***", got)
	}
	if got := env.Servers[0].Config.Headers["X-Api-Key"]; got != "***" {
		t.Errorf("X-Api-Key value = %q, want ***", got)
	}
}

// TestMCPServersList_NoHeadersPassThrough: entries with no headers map are
// served unchanged and the masking never errors.
func TestMCPServersList_NoHeadersPassThrough(t *testing.T) {
	s := &Server{
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			return map[string]any{
				"servers": []map[string]any{
					{"config": map[string]any{"name": "fs", "type": "stdio"}, "stats": map[string]any{"state": "inactive"}},
				},
			}, nil
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/servers", http.NoBody)
	w := httptest.NewRecorder()
	s.handleMCPServersList(w, req)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Result().StatusCode)
	}
	if !strings.Contains(w.Body.String(), `"name":"fs"`) {
		t.Errorf("entry vanished through masker: %s", w.Body.String())
	}
}

// TestMCPServerSetEnabled_MasksHeaderValues: the toggle reply embeds the
// full ServerStatusEntry; its header values are masked the same way.
func TestMCPServerSetEnabled_MasksHeaderValues(t *testing.T) {
	s := &Server{
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			return map[string]any{
				"config": map[string]any{
					"name":    "n8n",
					"headers": map[string]any{"Authorization": "Bearer toggle-secret-xyz"},
				},
				"stats": map[string]any{"state": "active"},
			}, nil
		},
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/mcp/servers/n8n/enabled",
		strings.NewReader(`{"enabled":true}`))
	req.SetPathValue("name", "n8n")
	w := httptest.NewRecorder()
	s.handleMCPServerSetEnabled(w, req)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "toggle-secret-xyz") {
		t.Errorf("set_enabled reply leaked header value: %s", w.Body.String())
	}
}

// TestMCPServersList_MasksTypedServerStatusEntry_Pin (#332 read-side):
// the production mcp.list handler returns TYPED mcp.ServerStatusEntry
// values (not generic maps) — the masker must blank header values on the
// real struct serialization too, on both GET /api/v1/mcp/servers and the
// toggle reply.
func TestMCPServersList_MasksTypedServerStatusEntry_Pin(t *testing.T) {
	const secret = "Bearer typed-entry-secret-55d"
	entries := []mcp.ServerStatusEntry{
		{
			Config: mcp.ServerConfig{
				Name:    "n8n",
				Type:    "http",
				URL:     "http://n8n:5678/mcp-server/http",
				Headers: map[string]string{"Authorization": secret, "X-Api-Key": "typed-key-999"},
			},
		},
	}
	s := &Server{
		rpcCall: func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method == "mcp.list" {
				return map[string]any{"servers": entries}, nil
			}
			return entries[0], nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/servers", http.NoBody)
	w := httptest.NewRecorder()
	s.handleMCPServersList(w, req)
	body := w.Body.String()
	if strings.Contains(body, "typed-entry-secret-55d") || strings.Contains(body, "typed-key-999") {
		t.Errorf("typed ServerStatusEntry list leaked header values: %s", body)
	}
	if !strings.Contains(body, `"Authorization"`) || !strings.Contains(body, `"***"`) {
		t.Errorf("typed entry not masked to *** with visible keys: %s", body)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/v1/mcp/servers/n8n/enabled",
		strings.NewReader(`{"enabled":true}`))
	req.SetPathValue("name", "n8n")
	w = httptest.NewRecorder()
	s.handleMCPServerSetEnabled(w, req)
	if strings.Contains(w.Body.String(), "typed-entry-secret-55d") {
		t.Errorf("typed ServerStatusEntry toggle reply leaked header value: %s", w.Body.String())
	}
}
