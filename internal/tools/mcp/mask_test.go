package mcp

// Delta-C C-06 pin: one transport-independent masker covers every
// credential-bearing shape an MCP server entry carries — header VALUES, env
// VALUES, URL userinfo and credential flags in a stdio command — and it is
// applied on both the HTTP and the RPC read surfaces (the RPC handlers pass
// their payload through the same function; see internal/rpc/mcp_test.go).

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodeMasked re-encodes a masked payload the way the wire would.
func decodeMasked(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal masked payload: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal masked payload: %v", err)
	}
	return m
}

func serverConfigOf(t *testing.T, payload map[string]any, idx int) map[string]any {
	t.Helper()
	servers, ok := payload["servers"].([]any)
	if !ok || len(servers) <= idx {
		t.Fatalf("payload has no servers[%d]: %v", idx, payload)
	}
	entry, ok := servers[idx].(map[string]any)
	if !ok {
		t.Fatalf("servers[%d] is not an object: %v", idx, servers[idx])
	}
	cfg, ok := entry["config"].(map[string]any)
	if !ok {
		t.Fatalf("servers[%d].config is not an object: %v", idx, entry)
	}
	return cfg
}

// TestMaskServerStatusSecrets_HeadersAndEnv pins the original two shapes.
func TestMaskServerStatusSecrets_HeadersAndEnv(t *testing.T) {
	masked := decodeMasked(t, MaskServerStatusSecrets(map[string]any{
		"servers": []ServerStatusEntry{{
			Config: ServerConfig{
				Name:    "n8n",
				Type:    "http",
				Headers: map[string]string{"Authorization": "Bearer super-secret-token"},
				Env:     map[string]string{"GITHUB_TOKEN": "ghp_secret_value"},
			},
		}},
	}))
	cfg := serverConfigOf(t, masked, 0)

	headers := cfg["headers"].(map[string]any)
	if headers["Authorization"] != SecretMask {
		t.Errorf("header value = %v, want %q", headers["Authorization"], SecretMask)
	}
	if _, ok := headers["Authorization"]; !ok {
		t.Error("header KEY must stay visible")
	}
	env := cfg["env"].(map[string]any)
	if env["GITHUB_TOKEN"] != SecretMask {
		t.Errorf("env value = %v, want %q", env["GITHUB_TOKEN"], SecretMask)
	}
	if strings.Contains(mustJSON(t, masked), "ghp_secret_value") ||
		strings.Contains(mustJSON(t, masked), "super-secret-token") {
		t.Errorf("masked payload still carries a secret: %s", mustJSON(t, masked))
	}
}

// TestMaskServerStatusSecrets_URLUserinfo pins the URL gap C-06 named: an
// http server configured as https://user:token@host leaks through config.url
// unless the userinfo is scrubbed.
func TestMaskServerStatusSecrets_URLUserinfo(t *testing.T) {
	masked := decodeMasked(t, MaskServerStatusSecrets(map[string]any{
		"servers": []ServerStatusEntry{{
			Config: ServerConfig{
				Name: "hosted",
				Type: "http",
				URL:  "https://user:tok_live_abc123@mcp.example.com:8443/mcp?v=2",
			},
		}},
	}))
	got := serverConfigOf(t, masked, 0)["url"].(string)
	if strings.Contains(got, "tok_live_abc123") || strings.Contains(got, "user:") {
		t.Errorf("url userinfo not masked: %s", got)
	}
	if !strings.HasPrefix(got, "https://") || !strings.Contains(got, "mcp.example.com:8443/mcp?v=2") {
		t.Errorf("url lost its scheme/host/path: %s", got)
	}
}

// TestMaskServerStatusSecrets_URLWithoutUserinfo pins that a plain URL (and
// an @ in the path) is returned untouched — no false positives.
func TestMaskServerStatusSecrets_URLWithoutUserinfo(t *testing.T) {
	for _, raw := range []string{
		"http://n8n:5678/mcp-server/http",
		"https://host/mcp/owner@example.com/callback",
	} {
		masked := decodeMasked(t, MaskServerStatusSecrets(map[string]any{
			"servers": []ServerStatusEntry{{Config: ServerConfig{Name: "x", Type: "http", URL: raw}}},
		}))
		if got := serverConfigOf(t, masked, 0)["url"].(string); got != raw {
			t.Errorf("url %q rewritten to %q, want unchanged", raw, got)
		}
	}
}

// TestMaskServerStatusSecrets_CommandFlags pins the stdio-argv gap: a
// credential passed as a flag value must not survive, in both the
// `--flag value` and `--flag=value` forms, while non-credential flags keep
// their values.
func TestMaskServerStatusSecrets_CommandFlags(t *testing.T) {
	masked := decodeMasked(t, MaskServerStatusSecrets(map[string]any{
		"servers": []ServerStatusEntry{{
			Config: ServerConfig{
				Name:    "stdio-server",
				Type:    "stdio",
				Command: []string{"npx", "-y", "some-server", "--api-key", "sk-live-0001", "--max-tokens", "4096", "--github-token=tok-0002"},
			},
		}},
	}))
	raw := mustJSON(t, masked)
	for _, secret := range []string{"sk-live-0001", "tok-0002"} {
		if strings.Contains(raw, secret) {
			t.Errorf("command secret %q survived masking: %s", secret, raw)
		}
	}

	argv := serverConfigOf(t, masked, 0)["command"].([]any)
	strs := make([]string, 0, len(argv))
	for _, a := range argv {
		s, _ := a.(string)
		strs = append(strs, s)
	}
	// `--api-key <value>` — the value slot is masked, the flag survives.
	spaceIdx := indexOf(strs, "--api-key")
	if spaceIdx < 0 || spaceIdx+1 >= len(strs) || strs[spaceIdx+1] != SecretMask {
		t.Errorf("space-form credential value not masked: %v", strs)
	}
	// `--github-token=<value>` — the equals form keeps the flag name.
	if !containsStr(strs, "--github-token="+SecretMask) {
		t.Errorf("equals-form credential value not masked: %v", strs)
	}
	// Non-credential flags keep their values.
	if !strings.Contains(raw, `"--max-tokens","4096"`) {
		t.Errorf("non-credential flag value was masked: %s", raw)
	}
}

func indexOf(haystack []string, needle string) int {
	for i, s := range haystack {
		if s == needle {
			return i
		}
	}
	return -1
}

func containsStr(haystack []string, needle string) bool {
	return indexOf(haystack, needle) >= 0
}

// TestMaskServerStatusSecrets_BareEntry pins the mcp.set_enabled reply shape
// (a bare ServerStatusEntry, not a list envelope), plus that a nested
// non-config subtree carrying a config object is still walked.
func TestMaskServerStatusSecrets_BareEntry(t *testing.T) {
	masked := decodeMasked(t, MaskServerStatusSecrets(ServerStatusEntry{
		Config: ServerConfig{Name: "solo", Env: map[string]string{"BRAVE_API_KEY": "brave-secret"}},
	}))
	cfg, ok := masked["config"].(map[string]any)
	if !ok {
		t.Fatalf("bare entry lost its config: %v", masked)
	}
	if cfg["env"].(map[string]any)["BRAVE_API_KEY"] != SecretMask {
		t.Errorf("bare-entry env not masked: %v", cfg["env"])
	}
}

// TestMaskServerStatusSecrets_UnmarshalablePassthrough pins the best-effort
// contract: a payload that cannot round-trip JSON is returned as-is rather
// than turning a listing into an error.
func TestMaskServerStatusSecrets_UnmarshalablePassthrough(t *testing.T) {
	bad := map[string]any{"servers": func() {}}
	got := MaskServerStatusSecrets(bad)
	if m, ok := got.(map[string]any); !ok || len(m) != 1 {
		t.Fatalf("unmarshalable payload was not passed through: %v", got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}
