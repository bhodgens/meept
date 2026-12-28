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

// TestMCPServersList_MasksEnvValues (A1/B-M1, bughunt 2026-12-27): env is the
// SECOND credential carrier on ServerConfig — stdio MCP servers keep their
// tokens there (GITHUB_TOKEN, SLACK_BOT_TOKEN, BRAVE_API_KEY), and the
// shipped catalog does exactly that. Before this pin the masker visited only
// config.headers, so GET /api/v1/mcp/servers and the PUT .../enabled reply
// printed every env secret verbatim.
//
// Covered on all three shapes:
//   - the {"servers": [...]} generic-map list envelope (mcp.list as maps),
//   - the TYPED []mcp.ServerStatusEntry the production handler returns,
//   - the bare ServerStatusEntry reply of mcp.set_enabled.
func TestMCPServersList_MasksEnvValues(t *testing.T) {
	const githubToken = "ghp_env_secret_abc123"
	const slackToken = "xoxb-env-secret-999"

	genericEntry := map[string]any{
		"config": map[string]any{
			"name":    "github",
			"type":    "stdio",
			"command": []string{"npx", "-y", "@modelcontextprotocol/server-github"},
			"env": map[string]any{
				"GITHUB_TOKEN":                 githubToken,
				"GITHUB_PERSONAL_ACCESS_TOKEN": githubToken,
			},
		},
		"stats": map[string]any{"state": "active"},
	}
	typedEntry := mcp.ServerStatusEntry{
		Config: mcp.ServerConfig{
			Name:    "slack",
			Type:    "stdio",
			Command: []string{"npx", "-y", "@modelcontextprotocol/server-slack"},
			Env:     map[string]string{"SLACK_BOT_TOKEN": slackToken, "SLACK_TEAM_ID": "T01234567"},
		},
	}

	rpcCall := func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "mcp.list" {
			return map[string]any{"servers": []any{genericEntry, typedEntry}}, nil
		}
		return typedEntry, nil
	}
	s := &Server{rpcCall: rpcCall}

	// GET /api/v1/mcp/servers
	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/servers", http.NoBody)
	w := httptest.NewRecorder()
	s.handleMCPServersList(w, req)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	listBody := w.Body.String()
	for _, secret := range []string{githubToken, slackToken} {
		if strings.Contains(listBody, secret) {
			t.Errorf("GET /mcp/servers leaked env secret %q: %s", secret, listBody)
		}
	}
	for _, key := range []string{"GITHUB_TOKEN", "GITHUB_PERSONAL_ACCESS_TOKEN", "SLACK_BOT_TOKEN", "SLACK_TEAM_ID"} {
		if !strings.Contains(listBody, `"`+key+`"`) {
			t.Errorf("env key %q should stay visible in the listing: %s", key, listBody)
		}
	}
	if !strings.Contains(listBody, `"***"`) {
		t.Errorf("env values are not masked to ***: %s", listBody)
	}

	// Typed decode: every served env value must be exactly "***".
	var envelope struct {
		Servers []struct {
			Config struct {
				Env map[string]string `json:"env"`
			} `json:"config"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode list: %v (body %s)", err, listBody)
	}
	if len(envelope.Servers) != 2 {
		t.Fatalf("servers len = %d, want 2: %s", len(envelope.Servers), listBody)
	}
	for i, srv := range envelope.Servers {
		if len(srv.Config.Env) == 0 {
			t.Fatalf("servers[%d] env vanished through the masker: %s", i, listBody)
		}
		for k, v := range srv.Config.Env {
			if v != "***" {
				t.Errorf("servers[%d].env[%q] = %q, want ***", i, k, v)
			}
		}
	}

	// PUT /api/v1/mcp/servers/{name}/enabled — the bare-entry reply.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/mcp/servers/slack/enabled",
		strings.NewReader(`{"enabled":true}`))
	req.SetPathValue("name", "slack")
	w = httptest.NewRecorder()
	s.handleMCPServerSetEnabled(w, req)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("toggle status = %d, want 200 (body %s)", w.Result().StatusCode, w.Body.String())
	}
	toggleBody := w.Body.String()
	if strings.Contains(toggleBody, slackToken) {
		t.Errorf("set_enabled reply leaked env secret: %s", toggleBody)
	}
	if !strings.Contains(toggleBody, `"SLACK_BOT_TOKEN":"***"`) {
		t.Errorf("set_enabled reply must mask the env value with the key intact: %s", toggleBody)
	}
}
