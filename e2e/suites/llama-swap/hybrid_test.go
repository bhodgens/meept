//go:build e2e

// Package llamaswap — hybrid-mode coverage (llama-swap-6).
//
// Contract under test (live-boot finding, 2026-11-29): in llama-swap mode,
// a lifecycle provider whose spawn_command has NO --port token (a python
// sidecar such as the prompt-router) is NOT routed behind the proxy. It
// keeps a DIRECT lifecycle endpoint — spawned, supervised, and
// health-checked by the ordinary RuntimeManager path — while the routable
// providers swap behind llama-swap. One unroutable provider must never
// block the routable models from swapping (the original error contract
// aborted the whole registration and, via the F-D8 gate, the boot).
//
// Three behaviors pinned, all terminal-state or log facts (no sleeps):
//  1. exactly ONE llama-swap runtime registers (the routable provider);
//  2. an unroutable provider WITH a model_path ALSO registers as a direct
//     runtime, spawns, and serves /health on its own port;
//  3. an unroutable provider WITHOUT a model_path (the real prompt-router
//     shape) is skipped with the documented WARN and registers nothing —
//     mirroring the shipped non-swap behavior.
//
// verify: go test -tags e2e ./e2e/suites/llama-swap/ -run LlamaSwapHybridMode -count=1
package llamaswap

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var hybridHTTPClient = &http.Client{Timeout: 5 * time.Second}

// fetchHTTP GETs url and returns the body. Any status >= 400 is an error
// so the caller's poll loop keeps waiting for genuine readiness.
func fetchHTTP(url string) (string, error) {
	resp, err := hybridHTTPClient.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close() //nolint:errcheck // read-side drain below
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("status %d: %s", resp.StatusCode, string(buf[:n]))
	}
	return string(buf[:n]), nil
}

// TestLlamaSwapHybridModeSidecarKeepsDirectEndpoint is llama-swap-6.
func TestLlamaSwapHybridModeSidecarKeepsDirectEndpoint(t *testing.T) {
	fake := startFakeLlamaSwap(t)
	assertNoSelfPoll(t, fake)

	// Reserve the sidecar port the same way the fake's port is reserved:
	// listen+close, then pass the number to the fixture via env. The
	// sidecar script reads ROUTER_PORT.
	sidecarLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("sidecar ephemeral port: %v", err)
	}
	sidecarPort := sidecarLn.Addr().(*net.TCPAddr).Port
	_ = sidecarLn.Close()

	s := newLlamaSwapHybridSandbox(t, fake, sidecarPort)

	// The daemon (and therefore its children) inherit os.Environ(); plant
	// the fixture + sidecar env before boot. Tests in this package run
	// sequentially (no t.Parallel), so the process env is test-local in
	// practice; restored via t.Cleanup for hygiene.
	setEnvForTest(t, map[string]string{
		"LLAMA_SWAP_FAKE_PORT":   fmt.Sprintf("%d", fake.port),
		"LLAMA_SWAP_FAKE_LOG":    fake.LogPath,
		"LLAMA_SWAP_FAKE_MODELS": "lfm-classifier,lfm2-extract,lfm-8b-gguf",
		"ROUTER_PORT":            fmt.Sprintf("%d", sidecarPort),
	})
	s.bootDaemon(t)

	// (1) + (2): terminal-state registry assertions. The swap runtime is
	// exactly one (the routable provider); the sidecar provider ALSO
	// registered as its own direct runtime.
	// Poll until BOTH rows settle (registration is not atomic across the
	// two providers; runtimeStatuses returns as soon as ANY row exists).
	var swapCount int
	var sidecarRegistered bool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		statuses := s.runtimeStatuses(t)
		swapCount, sidecarRegistered = 0, false
		for _, rt := range statuses {
			prov, _ := rt["provider_id"].(string)
			if prov == s.swapProviderID() {
				swapCount++
			}
			if prov == "router-sidecar" {
				sidecarRegistered = true
			}
		}
		if swapCount == 1 && sidecarRegistered {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	getStatuses := func() []map[string]any { return s.runtimeStatuses(t) }
	if swapCount != 1 {
		t.Fatalf("registered llama-swap runtimes = %d, want exactly one; all statuses: %v",
			swapCount, getStatuses())
	}
	if !sidecarRegistered {
		t.Fatalf("hybrid mode: sidecar provider router-sidecar missing from runtime.status; all statuses: %v",
			getStatuses())
	}

	// (3) generated YAML: routable model present, sidecar absent.
	data, err := os.ReadFile(s.yamlPath())
	if err != nil {
		t.Fatalf("generated YAML missing: %v", err)
	}
	yamlText := string(data)
	if !strings.Contains(yamlText, "lfm-8b-gguf") {
		t.Fatalf("generated YAML lost the routable model lfm-8b-gguf:\n%s", yamlText)
	}
	if strings.Contains(yamlText, "router-sidecar") || strings.Contains(yamlText, "sidecar.py") {
		t.Fatalf("generated YAML must NOT contain the unroutable sidecar:\n%s", yamlText)
	}

	// (4) hybrid marker lines in the daemon log (the registration decision
	// is observable, not inferred). Both markers are emitted during BOOT
	// registration, so they read the FULL log: a verbose boot can scroll
	// early registration lines out of any fixed tail window (the failure
	// dump below greps the full file for the same reason).
	logText := readFileForAssert(t, s.logPath)
	if !strings.Contains(logText, "llama-swap mode: unroutable lifecycle provider keeps a direct endpoint") {
		t.Fatalf("hybrid marker line missing from daemon log; log:\n%s", logText)
	}
	// (3b) the model-less sidecar variant skipped with the documented WARN.
	if !strings.Contains(logText, "Skipping invalid unroutable runtime config (llama-swap mode)") {
		t.Fatalf("expected the model-less sidecar WARN skip in the daemon log; log:\n%s", logText)
	}

	// (5) the sidecar process actually spawned and serves /health on its
	// own port — its own supervision path, NOT the proxy. Wait on the
	// process first so a spawn failure fails fast with the log, then poll
	// the endpoint through its own readiness window.
	sidecarDeadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(sidecarDeadline) {
		if _, err := fetchHTTP(fmt.Sprintf("http://127.0.0.1:%d/health", sidecarPort)); err == nil {
			return // healthy: hybrid mode proven end-to-end
		} else {
			lastErr = err
		}
		time.Sleep(250 * time.Millisecond)
	}
	// Failure dump: grep the FULL daemon log for the registration/spawn
	// decision lines (a tail window floods with bus DEBUG noise).
	grep := exec.Command("grep", "-E", "unroutable|router-sidecar|Starting runtime|spawn|healthy|no model in use|llama-swap mode", s.logPath)
	grepOut, _ := grep.Output()
	t.Fatalf("sidecar never served /health on port %d within 45s (last err: %v)\n--- daemon log grep ---\n%s",
		sidecarPort, lastErr, string(grepOut))
}

// setEnvForTest sets env vars for the duration of the test and restores
// them afterwards.
func setEnvForTest(t *testing.T, env map[string]string) {
	t.Helper()
	old := make(map[string]string, len(env))
	for k, v := range env {
		old[k] = os.Getenv(k)
		if err := os.Setenv(k, v); err != nil {
			t.Fatalf("setenv %s: %v", k, err)
		}
	}
	t.Cleanup(func() {
		for k, v := range old {
			_ = os.Setenv(k, v) // restore (possibly empty) prior value
		}
	})
}

// newLlamaSwapHybridSandbox builds the boot sandbox PLUS two extra
// providers, mirroring the user's real prompt-router install:
//
//   - router-sidecar: port-less lifecycle WITH a model_path (a placeholder
//     file, so ValidateAndNormalize accepts it) — must register DIRECT.
//   - router-sidecar-nomodel: port-less lifecycle WITHOUT a model_path (the
//     real prompt-router block's shape) — must SKIP with the WARN.
//
// The sidecar script is a stdlib http.server answering /health 200 on
// ROUTER_PORT (no deps, hermetic).
func newLlamaSwapHybridSandbox(t *testing.T, fake *fakeLlamaSwap, sidecarPort int) *bootSandbox {
	s := newLlamaSwapBootSandbox(t, fake)

	sidecarScript := filepath.Join(s.work, "fake_sidecar.py")
	script := `#!/usr/bin/env python3
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("ROUTER_PORT", "8082"))

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"ok": true}')

    def log_message(self, *a):
        pass  # stderr stays quiet; assertions read the daemon log only

ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
`
	if err := os.WriteFile(sidecarScript, []byte(script), 0o755); err != nil {
		t.Fatalf("write sidecar script: %v", err)
	}

	// Placeholder model for the sidecar-with-model_path variant
	// (ValidateAndNormalize stats it).
	sidecarModel := filepath.Join(s.work, "router-encoder.gguf")
	if err := os.WriteFile(sidecarModel, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write sidecar placeholder model: %v", err)
	}

	// Rewrite the sandbox models.json5: add both sidecar providers, and
	// chain the sidecar model into the classifier alias so the in-use set
	// (BuildModelsInUse expands alias members) references
	// router-sidecar/prompt-router — otherwise StartAll's in-use gate
	// never spawns the sidecar endpoint.
	modelsPath := filepath.Join(s.meeptHome, "models.json5")
	models, err := os.ReadFile(modelsPath)
	if err != nil {
		t.Fatalf("read sandbox models.json5: %v", err)
	}
	text := string(models)
	text = strings.Replace(text,
		`"classifier": { "models": ["local-swap/lfm-classifier"], "timeout": 10, "max_fails": 2 }`,
		`"classifier": { "models": ["local-swap/lfm-classifier", "router-sidecar/prompt-router"], "timeout": 10, "max_fails": 2 }`,
		1)
	// Inject INSIDE the "providers" object: the base config's providers
	// block closes with the model map close (ALREADY comma-terminated by
	// the base template), the providers close, then the root close. The
	// anchor is that three-brace sequence; the replacement DROPS the
	// leading comma from the injected block (the base already supplies
	// it). Appending at the ROOT close parses fine as JSON5 but never
	// reaches the daemon's provider map — the exact bug this anchor
	// comment exists to prevent.
	anchor := "    }\n  }\n}"
	if !strings.Contains(text, anchor) {
		t.Fatalf("hybrid sandbox: providers-close anchor not found in base models.json5; tail:\n%s", text[len(text)-400:])
	}
	inject := fmt.Sprintf(`,
    "router-sidecar": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:%[1]d/v1", "noAuth": true },
      "lifecycle": {
        "runtime": "llama-cpp",
        "model_path": %[3]q,
        "auto_start": true,
        "auto_stop_on_exit": true,
        "spawn_command": ["/usr/bin/env", "ROUTER_PORT=%[1]d", "python3", %[2]q],
        "spawn_timeout_seconds": 30
      },
      "models": {
        "prompt-router": { "name": "prompt-router", "context_limit": 8192, "max_output": 256 }
      }
    },
    "router-sidecar-nomodel": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:65530/v1", "noAuth": true },
      "lifecycle": {
        "runtime": "llama-cpp",
        "auto_start": false,
        "spawn_command": ["/usr/bin/env", "python3", %[2]q]
      },
      "models": {
        "nomodel": { "name": "nomodel" }
      }
    }`, sidecarPort, sidecarScript, sidecarModel)
	inject = strings.TrimPrefix(inject, ",")
	hybrid := strings.Replace(text, anchor, "    },\n"+inject+"\n  }\n}", 1)
	if hybrid == text {
		t.Fatalf("hybrid sandbox: providers injection replaced nothing")
	}
	if err := os.WriteFile(modelsPath, []byte(hybrid), 0o600); err != nil {
		t.Fatalf("write hybrid models.json5: %v", err)
	}
	return s
}

// readFileForAssert reads the whole daemon log for a marker assertion
// ("" when unreadable - the t.Fatalf that consumes it already reports
// the failure; an unreadable log simply cannot contain the marker).
func readFileForAssert(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
