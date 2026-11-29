//go:build e2e

// ttl_test.go — verification-branch gate (T2/T3, plans/llama-swap-runtime/
// 03-verification/00T-tests.md): the dynamic-load + TTL-unload flow (F12)
// and the session-archive erase route (F13 extension), end to end against
// the FROZEN fake llama-swap fixture from the branch-02 gate.
//
// Unlike the branch-02 gate skeleton (whose bootDaemon is a deliberate
// stub), these tests boot the REAL daemon binary via the e2e harness with
// the fixture as the llama_swap binary_path, so the assertions ride actual
// fixture request RECORDS, never sleeps:
//
//	llama-swap-5 (F12): short global_ttl_seconds config -> a chat turn
//	    targeting an unloaded swap model records a proxied request; after
//	    the TTL window an unload call is recorded; a follow-up turn
//	    re-records the load request.
//	    RED today: nothing issues an idle unload — the daemon-side TTL
//	    wiring the flow needs has not landed (03-verification/01).
//
//	llama-swap-4 extension (F13): session archive -> the teardown
//	    coordinator dispatches the C4 erase through the proxy passthrough
//	    (POST /upstream/<model_id>/slots/0?action=erase), recorded by the
//	    fixture.
//	    RED today: the session->swap-endpoint teardown dispatch does not
//	    reach the fixture (03-verification/01).
//
// Hermeticity: scratch MEEPT_HOME, ephemeral ports only, the fixture is
// run from a chmod'd COPY (the suite fixture file itself stays frozen),
// daemon children reaped via SIGTERM cleanup.
package llamaswap

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// ttlSandbox is the scratch daemon world for the verification-branch flow
// tests. Same skeleton as the branch-02 gate sandbox plus: a real daemon
// boot, an executable COPY of the frozen fixture as binary_path, and a
// short global TTL.
type ttlSandbox struct {
	t         *testing.T
	work      string
	meeptHome string
	stateDir  string
	socket    string
	httpAddr  string
	fake      *fakeLlamaSwap
	cmd       *exec.Cmd
	logPath   string
}

// newTTLSandbox builds the scratch world. The fixture is copied (content
// byte-identical) and made executable so llamaSwapSpawnCommand's
// [<binary_path>, --config, ...] argv execs it directly; the copy answers
// on the fake's already-bound port via LLAMA_SWAP_FAKE_PORT.
func newTTLSandbox(t *testing.T, fake *fakeLlamaSwap, globalTTL int) *ttlSandbox {
	t.Helper()

	work, err := os.MkdirTemp("", "llamaswap-ttl-*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	if os.Getenv("MEEPT_E2E_KEEP") == "" {
		t.Cleanup(func() { _ = os.RemoveAll(work) })
	}
	home := filepath.Join(work, "home")
	meeptHome := filepath.Join(home, ".meept")
	stateDir := filepath.Join(work, "state")
	for _, d := range []string{home, meeptHome, stateDir,
		filepath.Join(meeptHome, "run"), filepath.Join(stateDir, "memory"),
		filepath.Join(stateDir, "projects")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// Executable copy of the FROZEN fixture (branch-02 gate constraint:
	// the suite fixture file itself is never touched).
	fixture, err := os.ReadFile(filepath.Join("fake_llama_swap.sh"))
	if err != nil {
		t.Fatalf("read frozen fixture: %v", err)
	}
	fakeCopy := filepath.Join(work, "fake-llama-swap.sh")
	if err := os.WriteFile(fakeCopy, fixture, 0o755); err != nil {
		t.Fatalf("write fixture copy: %v", err)
	}

	// Placeholder model file (the lifecycle block validates model_path).
	modelFile := filepath.Join(work, "LFM2.5-8B-A1B-Q4_K_M.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}

	// models.json5: swap-enabled, short TTL, fixture binary.
	models := fmt.Sprintf(`{
  // llama-swap verification-branch scratch models config (fixture-shaped,
  // shipped-config derived): one local lifecycle provider behind llama-swap.
  "model": "local-swap/lfm-8b-gguf",
  "small_model": "local-swap/lfm2-extract",
  "classifier_model": "classifier",
  "summarizer_model": "local-swap/lfm2-extract",
  "default_timeout": 300,
  "disabled_providers": [],
  "model_aliases": {
    "classifier": { "models": ["local-swap/lfm-classifier"], "timeout": 10, "max_fails": 2 }
  },
  "llama_swap": {
    "enabled": true,
    "port": %d,
    "global_ttl_seconds": %d,
    "binary_path": %q
  },
  "providers": {
    "local-swap": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:%d/v1", "noAuth": true },
      "lifecycle": {
        "runtime": "llama-cpp",
        "model_path": %q,
        "spawn_command": ["llama-server", "--model", "${MODEL_PATH}", "--port", "8080", "--host", "127.0.0.1", "--jinja"],
        "spawn_timeout_seconds": 30
      },
      "models": {
        "lfm-classifier": { "name": "classifier", "context_limit": 8192, "max_output": 512 },
        "lfm2-extract":   { "name": "LFM2-1.2B-Extract-Q4_K_M.gguf", "context_limit": 16384, "max_output": 1024 },
        "lfm-8b-gguf":    { "name": "LFM2.5-8B-A1B-Q4_K_M.gguf", "context_limit": 32768, "max_output": 4096 }
      }
    }
  }
}`, fake.port, globalTTL, fakeCopy, fake.port, modelFile)
	if err := os.WriteFile(filepath.Join(meeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write models.json5: %v", err)
	}

	socket := filepath.Join(stateDir, "meept.sock")
	httpAddr := harness.PortString(harness.FreePort(t))
	resolvedWork := work
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		resolvedWork = resolved
	}
	cfg := fmt.Sprintf(`{
  // llama-swap verification-branch scratch daemon config
  // (daemon-lifecycle/session-teardown suite pattern).
  "daemon": {
    "socket_path": %q,
    "pid_file": %q,
    "data_dir": %q,
    "log_level": "DEBUG",
  },
  "transport": {
    "rpc": { "enabled": true, "socket_path": %q },
    "http": {
      "enabled": true,
      "addr": %q,
      "require_auth": false,
      "tls_cert_file": %q,
      "tls_key_file": %q,
      "rest": true,
      "websocket": false,
      "mcp": false,
    },
  },
  "memory": { "data_dir": %q },
  "projects": {
    "enabled": true,
    "base_dir": %q,
    "auto_detect": false,
    "fence_enabled": false,
  },
  "security": {
    "audit_db_path": %q,
    "allowed_paths": [%q, %q],
  },
  // The F-D8 classifier gate is orthogonal to the TTL/erase flows under
  // test; skip it so a classifier-chain hiccup cannot mask the target RED.
  "orchestrator": { "classifier_boot_fail_fast": false },
}`,
		socket,
		filepath.Join(stateDir, "meept.pid"),
		stateDir,
		socket,
		httpAddr,
		filepath.Join(stateDir, "tls", "cert.pem"),
		filepath.Join(stateDir, "tls", "key.pem"),
		filepath.Join(stateDir, "memory"),
		filepath.Join(stateDir, "projects"),
		filepath.Join(stateDir, "audit.db"),
		filepath.ToSlash(filepath.Join(work, "**")),
		filepath.ToSlash(filepath.Join(resolvedWork, "**")),
	)
	if err := os.WriteFile(filepath.Join(meeptHome, "meept.json5"), []byte(cfg), 0o600); err != nil {
		t.Fatalf("write meept.json5: %v", err)
	}

	s := &ttlSandbox{
		t:         t,
		work:      work,
		meeptHome: meeptHome,
		stateDir:  stateDir,
		socket:    socket,
		httpAddr:  httpAddr,
		fake:      fake,
		logPath:   filepath.Join(work, "daemon.log"),
	}
	s.seedRoster()
	return s
}

// seedRoster copies the repo's agent roster + prompt templates into the
// scratch MEEPT_HOME (the session-teardown suite pattern).
func (s *ttlSandbox) seedRoster() {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		s.t.Fatal("seedRoster: cannot resolve this file's path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	for _, pair := range [][2]string{
		{filepath.Join(repoRoot, "config", "agents"), filepath.Join(s.meeptHome, "agents")},
		{filepath.Join(repoRoot, "config", "prompts"), filepath.Join(s.meeptHome, "prompts")},
	} {
		if _, err := os.Stat(pair[0]); err != nil {
			continue
		}
		if err := filepath.WalkDir(pair[0], func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(pair[0], path)
			if err != nil {
				return err
			}
			target := filepath.Join(pair[1], rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			if !d.Type().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o644)
		}); err != nil {
			s.t.Fatalf("seed %s: %v", pair[1], err)
		}
	}
}

// boot starts the REAL daemon binary against the scratch home and waits for
// /health. The fixture env vars ride the daemon's environment so the spawned
// proxy child (the fixture copy) binds the port the config declares.
func (s *ttlSandbox) boot() {
	t := s.t
	bin := harness.DaemonPath(t)
	logFile, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open daemon log: %v", err)
	}
	cmd := exec.Command(bin,
		"-c", filepath.Join(s.meeptHome, "meept.json5"),
		"-d", s.stateDir,
		"-s", s.socket,
	)
	cmd.Dir = s.work
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(),
		"HOME="+filepath.Dir(s.meeptHome),
		"MEEPT_HOME="+s.meeptHome,
		fmt.Sprintf("LLAMA_SWAP_FAKE_PORT=%d", s.fake.port),
		"LLAMA_SWAP_FAKE_LOG="+s.fake.LogPath,
		"LLAMA_SWAP_FAKE_MODELS=lfm-classifier,lfm2-extract,lfm-8b-gguf",
	)
	if err := cmd.Start(); err != nil {
		logFile.Close()
		t.Fatalf("start daemon: %v", err)
	}
	s.cmd = cmd
	logFile.Close()
	t.Cleanup(s.stop)

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // scratch self-signed cert
			ForceAttemptHTTP2: false,
		},
	}
	deadline := time.Now().Add(120 * time.Second)
	for {
		resp, err := client.Get("https://" + s.httpAddr + "/health") //nolint:noctx // bounded poll
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon not healthy within 120s; log tail:\n%s", s.logTail())
		}
		if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
			t.Fatalf("daemon died during boot; log tail:\n%s", s.logTail())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// stop SIGTERMs the daemon and waits for exit (the fixture child dies with
// its own SIGTERM handling; the supervisor reaps it with the daemon).
func (s *ttlSandbox) stop() {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _, _ = s.cmd.Process.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = s.cmd.Process.Kill()
		<-done
	}
}

func (s *ttlSandbox) logTail() string {
	data, err := os.ReadFile(s.logPath)
	if err != nil {
		return fmt.Sprintf("(no log: %v)", err)
	}
	if len(data) > 4096 {
		data = data[len(data)-4096:]
	}
	return string(data)
}

// httpClient returns the scratch HTTPS client for the sandbox's REST
// endpoints (require_auth is off in the scratch config).
func (s *ttlSandbox) httpClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // scratch self-signed cert
			ForceAttemptHTTP2: false,
		},
	}
}

// createSession creates a scratch session over the REST endpoint and
// returns its id (the daemon-driven archive path needs a real session row).
func (s *ttlSandbox) createSession(name string) string {
	t := s.t
	body, err := json.Marshal(map[string]any{"name": name})
	if err != nil {
		t.Fatalf("marshal session body: %v", err)
	}
	resp, err := s.httpClient().Post("https://"+s.httpAddr+"/api/v1/sessions", "application/json", bytes.NewReader(body)) //nolint:noctx // bounded single call
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck // drained below
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("create session: status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &created); err != nil || created.ID == "" {
		t.Fatalf("create session: no id in response %q (err %v)", strings.TrimSpace(string(data)), err)
	}
	return created.ID
}

// archiveSession archives the session over the REST endpoint — the same
// store.Archive hook the teardown coordinator subscribes to.
func (s *ttlSandbox) archiveSession(sessionID string) {
	t := s.t
	body, err := json.Marshal(map[string]any{"archived": true})
	if err != nil {
		t.Fatalf("marshal archive body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPatch,
		"https://"+s.httpAddr+"/api/v1/sessions/"+sessionID, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build archive request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		t.Fatalf("archive session %s: %v", sessionID, err)
	}
	defer resp.Body.Close() //nolint:errcheck // drained below
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("archive session %s: status %d", sessionID, resp.StatusCode)
	}
}

// countRequests counts recorded fixture requests matching exact "METHOD path".
func countRequests(t *testing.T, fake *fakeLlamaSwap, want string) int {
	t.Helper()
	n := 0
	for _, r := range fake.requests(t) {
		if r == want {
			n++
		}
	}
	return n
}

// waitForSwapRecord polls the fixture log until pred matches a recorded
// request, failing with the full request log otherwise (records, not sleeps).
func waitForSwapRecord(t *testing.T, fake *fakeLlamaSwap, what string, pred func(string) bool, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, r := range fake.requests(t) {
			if pred(r) {
				return r
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("fixture never recorded %s within %s; requests seen: %v",
		what, timeout, fake.requests(t))
	return ""
}

// proxiedChatRecord is the fixture-log shape of a chat turn dispatched
// through the swap proxy's OpenAI-compatible endpoint.
const proxiedChatRecord = "POST /v1/chat/completions"

// TestLlamaSwapTTLUnloadAndReloadCycle pins llama-swap-5 / F12 end to end:
// a turn targeting an unloaded swap model records a proxied request at the
// fixture; past the (shortened) global TTL an unload call is recorded; a
// follow-up turn re-records the load request.
//
// RED today: no daemon wiring issues an idle unload — the TTL flow's
// unload step fails for missing-implementation reasons
// (03-verification/01 owns the pass state).
//
// verify: go test -tags e2e ./e2e/suites/llama-swap/ -run LlamaSwapTTL
func TestLlamaSwapTTLUnloadAndReloadCycle(t *testing.T) {
	fake := startFakeLlamaSwap(t)
	sandbox := newTTLSandbox(t, fake, 2) // 2s global TTL: hermetic idle window
	sandbox.boot()

	// The daemon registered + spawned the swap endpoint: its health checker
	// polls the fixture.
	waitForSwapRecord(t, fake, "swap proxy health probe",
		func(r string) bool { return r == "GET /health" }, 30*time.Second)

	rpc := harness.DialRPC(t, sandbox.socket)
	ack := rpc.CallResult("chat.submit", map[string]any{
		"message": "hello through the swap proxy",
		"model":   "classifier",
	})
	if turnID, _ := ack["turn_id"].(string); turnID == "" {
		t.Fatalf("chat.submit returned no turn_id (ack: %v) — the swap-served turn was not accepted", ack)
	}

	// Dynamic load: the turn's request must reach the proxy.
	waitForSwapRecord(t, fake, "proxied chat request (dynamic load)",
		func(r string) bool { return r == proxiedChatRecord }, 30*time.Second)

	// TTL unload: past the 2s idle window the model must be unloaded
	// through the proxy control API. RED: nothing issues this today.
	waitForSwapRecord(t, fake, "TTL unload call (POST /api/models/unload/lfm-classifier)",
		func(r string) bool { return r == "POST /api/models/unload/lfm-classifier" }, 30*time.Second)

	// Re-load: a follow-up turn records a fresh proxied request.
	before := countRequests(t, fake, proxiedChatRecord)
	ack2 := rpc.CallResult("chat.submit", map[string]any{
		"message": "and again",
		"model":   "classifier",
	})
	if turnID, _ := ack2["turn_id"].(string); turnID == "" {
		t.Fatalf("second chat.submit returned no turn_id (ack: %v)", ack2)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if countRequests(t, fake, proxiedChatRecord) > before {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("follow-up turn never re-recorded a proxied request (count stayed %d); requests seen: %v",
		before, fake.requests(t))
}

// TestLlamaSwapTeardownEraseViaUpstreamRoute extends llama-swap-4 / F13 to
// the session-archive path end to end: a session served by the swap
// endpoint, once archived, drives the C4 erase through the proxy
// passthrough — POST /upstream/<model_id>/slots/0?action=erase — recorded
// by the fixture.
//
// RED today: the teardown dispatch does not reach the fixture (the
// session->swap-endpoint erase wiring for live sessions is
// 03-verification/01's pass state).
//
// verify: go test -tags e2e ./e2e/suites/llama-swap/ -run LlamaSwapTeardownErase
func TestLlamaSwapTeardownEraseViaUpstreamRoute(t *testing.T) {
	fake := startFakeLlamaSwap(t)
	sandbox := newTTLSandbox(t, fake, 600) // default TTL: archive, not idle, drives teardown
	sandbox.boot()

	sessionID := sandbox.createSession("llama-swap-erase")

	// Serve the session on the swap endpoint so the teardown snapshot maps
	// it to the proxy (a failed completion still records the request).
	rpc := harness.DialRPC(t, sandbox.socket)
	rpc.CallResult("chat.submit", map[string]any{
		"message":    "bind this session to the swap endpoint",
		"session_id": sessionID,
		"model":      "classifier",
	})
	waitForSwapRecord(t, fake, "proxied chat request (session bind)",
		func(r string) bool { return r == proxiedChatRecord }, 30*time.Second)

	sandbox.archiveSession(sessionID)

	// The erase must ride the /upstream/ passthrough with the slots/0
	// action-erase route (C4). The model id is the manager's target choice;
	// the ROUTE SHAPE is the contract.
	erase := waitForSwapRecord(t, fake, "upstream erase (POST /upstream/<model>/slots/0?action=erase)",
		func(r string) bool {
			return strings.HasPrefix(r, "POST /upstream/") &&
				strings.HasSuffix(r, "/slots/0?action=erase")
		}, 30*time.Second)
	if !strings.Contains(erase, "/upstream/lfm-") {
		t.Errorf("erase record %q does not name a registered swap model id", erase)
	}
}
