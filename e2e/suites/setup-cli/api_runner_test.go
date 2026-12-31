//go:build e2e

package setupcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestSetupAPIRunner pins issue #581: `setup --transport http` selects the API
// runner instead of the in-process local runner. The fake daemon asserts the
// bearer key, serves GET /api/v1/setup/status and POST /api/v1/setup/verify,
// and the CLI's --json envelope must reflect the server's status.
func TestSetupAPIRunner(t *testing.T) {
	sb := newSandbox(t)
	const apiKey = "meept-api-runner-key"

	var (
		mu   sync.Mutex
		reqs []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if got := r.Header.Get("Authorization"); got != "Bearer "+apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/setup/status":
			payload := map[string]any{
				"version":        3,
				"instance_id":    "inst-api-runner",
				"role":           "server",
				"exposure":       "lan",
				"complete":       true,
				"daemon_running": true,
				"checks": []map[string]any{
					{"name": "api_check", "ok": true, "warn": false, "detail": "from setup api"},
				},
				"service": map[string]any{"installed": true, "running": true, "scope": "user"},
			}
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/setup/verify":
			payload := map[string]any{
				"checks": []map[string]any{
					{"name": "api_check", "ok": true, "warn": false, "detail": "from setup api"},
				},
			}
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	run := runMeept(t, sb, map[string]string{"MEEPT_API_KEY": apiKey},
		"setup", "status", "--transport", "http", "--http-url", srv.URL, "--json")
	if run.exit != 0 {
		t.Fatalf("meept setup status --transport http: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	if !out.OK {
		t.Fatalf("setup status --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}
	if out.Stage != "status" {
		t.Fatalf("setup status --json: stage = %q, want %q", out.Stage, "status")
	}

	var st stateConfig
	if err := json.Unmarshal(out.State, &st); err != nil {
		t.Fatalf("decode state: %v\nstate: %s", err, out.State)
	}
	if st.Version != 3 || st.InstanceID != "inst-api-runner" || st.Role != "server" || st.Exposure != "lan" {
		t.Fatalf("state does not reflect the API server status: %+v", st)
	}

	var verify struct {
		Checks []struct {
			Name   string `json:"name"`
			OK     bool   `json:"ok"`
			Detail string `json:"detail"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(out.Verify, &verify); err != nil {
		t.Fatalf("decode verify: %v\nverify: %s", err, out.Verify)
	}
	if len(verify.Checks) != 1 || verify.Checks[0].Name != "api_check" || !verify.Checks[0].OK {
		t.Fatalf("verify does not reflect the API server response: %+v", verify.Checks)
	}

	mu.Lock()
	gotReqs := append([]string(nil), reqs...)
	mu.Unlock()
	if !contains(gotReqs, "GET /api/v1/setup/status") {
		t.Fatalf("server never received GET /api/v1/setup/status; requests: %v", gotReqs)
	}
	if !contains(gotReqs, "POST /api/v1/setup/verify") {
		t.Fatalf("server never received POST /api/v1/setup/verify; requests: %v", gotReqs)
	}
}

// TestSetupAPIRunnerDevKey pins the key fallback: with MEEPT_API_KEY unset the
// CLI reads the trimmed $MEEPT_HOME/dev_key value and submits it as the bearer
// key.
func TestSetupAPIRunnerDevKey(t *testing.T) {
	sb := newSandbox(t)
	const apiKey = "meept-dev-key-value"
	if err := os.WriteFile(filepath.Join(sb.meeptHome, "dev_key"), []byte("  "+apiKey+"\n"), 0o600); err != nil {
		t.Fatalf("seed dev_key: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/setup/status":
			payload := map[string]any{
				"version":        1,
				"instance_id":    "inst-dev-key",
				"role":           "local",
				"exposure":       "loopback",
				"complete":       false,
				"daemon_running": true,
				"checks":         []map[string]any{},
				"service":        map[string]any{"installed": false, "running": false},
			}
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/setup/verify":
			payload := map[string]any{"checks": []map[string]any{}}
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	run := runMeept(t, sb, nil,
		"setup", "status", "--transport", "http", "--http-url", srv.URL, "--json")
	if run.exit != 0 {
		t.Fatalf("meept setup status --transport http (dev_key): exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	if strings.Contains(run.stdout, apiKey) || strings.Contains(run.stderr, apiKey) {
		t.Fatalf("setup echoed the dev key value\nstdout:\n%s\nstderr:\n%s", run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	var st stateConfig
	if err := json.Unmarshal(out.State, &st); err != nil {
		t.Fatalf("decode state: %v\nstate: %s", err, out.State)
	}
	if st.InstanceID != "inst-dev-key" {
		t.Fatalf("state does not reflect the API server status: %+v", st)
	}
}
