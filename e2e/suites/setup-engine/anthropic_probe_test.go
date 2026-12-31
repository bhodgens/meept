//go:build e2e

// Package setupengine: the setup Verify probe must select the Anthropic chat
// client for a manual endpoint whose provider api is "anthropic_messages"
// (transport choice), not only for providers named/URL'd "anthropic".
package setupengine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/setup"
)

func TestProbeUsesAnthropicClientForManualAnthropicEndpoint(t *testing.T) {
	var (
		gotPath   string
		gotKey    string
		gotMethod string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotKey = r.Header.Get("x-api-key")
		body, _ := io.ReadAll(r.Body)
		_ = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"id": "msg_e2e",
			"type": "message",
			"role": "assistant",
			"model": "claude-test",
			"content": [{"type": "text", "text": "pong"}],
			"stop_reason": "end_turn",
			"usage": {"input_tokens": 1, "output_tokens": 1}
		}`)
	}))
	t.Cleanup(srv.Close)

	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	models := `{
	  model: "manual-anthropic/claude-test",
	  providers: {
	    "manual-anthropic": {
	      api: "anthropic_messages",
	      options: { baseURL: "` + srv.URL + `", apiKey: "sk-ant-test" },
	      models: {
	        "claude-test": {
	          name: "claude-test",
	          capabilities: ["completion"],
	          context_limit: 200000,
	          max_output: 1024
	        }
	      }
	    }
	  }
	}`
	if err := os.WriteFile(filepath.Join(home, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write models.json5: %v", err)
	}

	env := &setup.RealEnv{}
	probe, err := env.Probe(context.Background(), "manual-anthropic/claude-test")
	if err != nil {
		t.Fatalf("Probe returned error: %v", err)
	}
	if probe == nil {
		t.Fatal("Probe returned nil")
	}
	if !probe.OK {
		t.Fatalf("Probe.OK = false, want true (detail: %s)", probe.Detail)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("probe method = %q, want POST", gotMethod)
	}
	if gotPath != "/v1/messages" {
		t.Fatalf("probe path = %q, want /v1/messages (Anthropic Messages endpoint)", gotPath)
	}
	if gotKey != "sk-ant-test" {
		t.Fatalf("probe x-api-key = %q, want sk-ant-test", gotKey)
	}
	if !strings.EqualFold(probe.Model, "claude-test") && probe.Model == "" {
		t.Fatalf("probe model = %q, want a non-empty model", probe.Model)
	}
}
