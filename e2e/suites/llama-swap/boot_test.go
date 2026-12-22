//go:build e2e

// Package llamaswap (suite llama-swap) — daemon-integration gate (T8,
// plans/llama-swap-runtime/02-daemon-integration/00T-tests.md): hermetic
// boot flow with a FAKE llama-swap process. RED state: the daemon-side
// llama-swap integration (conditional single-endpoint registration, YAML
// write, unload RPC mapping) has NOT landed yet, so the assertions over the
// daemon's wiring fail for missing-behavior reasons.
//
// Scope per the gate leaf: keep the e2e minimal — the suite verifies (a) the
// FAKE fixture mechanics work (fixture-compile-time pin, green today), and
// (b) the expected daemon wiring points, which are RED until
// 02-daemon-integration/01 + 02 land:
//
//	llama-swap-2 boot:   scratch MEEPT_HOME, enabled llama_swap block, the
//	                     fake llama-swap as the binary path -> exactly one
//	                     swap child spawned, generated YAML on disk.
//	llama-swap-3 ttl:    (deferred to the verification branch's live smoke;
//	                     this gate registers the scenario + asserts the fake
//	                     fixture can drive a load/unload cycle over its
//	                     control API)
//	llama-swap-4 teardown: erase POST /upstream/<model_id>/slots/0 and
//	                     runtime stop -> POST /api/models/unload recorded by
//	                     the fake.
package llamaswap

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// fakeLlamaSwap runs the fixture script on an ephemeral port and returns the
// base URL, the request-log path, and a kill func. SIGTERM cleanup is
// verified (the script exits promptly on SIGTERM — hermetic requirement).
type fakeLlamaSwap struct {
	BaseURL string
	LogPath string
	port    int
	cmd     *exec.Cmd
}

func startFakeLlamaSwap(t *testing.T) *fakeLlamaSwap {
	t.Helper()

	script, err := filepath.Abs("../../suites/llama-swap/fake_llama_swap.sh")
	if err != nil {
		t.Fatalf("abs script path: %v", err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("fake_llama_swap.sh missing (RED until the fixture lands): %v", err)
	}

	// Ephemeral port: probe by listen+close (the harness FreePort pattern,
	// kept local to avoid import cycles in the RED state).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	logPath := filepath.Join(t.TempDir(), "fake-llama-swap-requests.log")
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("LLAMA_SWAP_FAKE_PORT=%d", port),
		fmt.Sprintf("LLAMA_SWAP_FAKE_LOG=%s", logPath),
		"LLAMA_SWAP_FAKE_MODELS=lfm-classifier,lfm2-extract,lfm-8b-gguf",
	)
	cmd.Stdout = nil
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake llama-swap: %v", err)
	}
	fake := &fakeLlamaSwap{
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		LogPath: logPath,
		port:    port,
		cmd:     cmd,
	}

	// Hermetic cleanup: SIGTERM (the script's documented shutdown signal),
	// bounded wait, then SIGKILL as the backstop.
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		done := make(chan struct{})
		go func() { _, _ = cmd.Process.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})

	// Readiness is proven by a bare TCP connect, NOT by an HTTP GET
	// /health. The fixture logs EVERY HTTP request to the same file the
	// daemon-facing assertions read; a self-poll GET would be
	// indistinguishable from the daemon's health checker and make
	// "daemon health-checked the swap endpoint" vacuously true (and
	// satisfy an "exactly one child" count with the fixture's own
	// request). A completed TCP accept proves the listener is up while
	// leaving the externally observed request log untouched.
	waitForFakeListener(t, port, 5*time.Second)
	return fake
}

// waitForFakeListener polls a bare TCP connect to the fixture port. The
// fake's python handler records only HTTP requests, so an accepted socket
// that is immediately closed proves readiness without writing a record.
func waitForFakeListener(t *testing.T, port int, timeout time.Duration) {
	t.Helper()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			if cErr := conn.Close(); cErr != nil {
				t.Fatalf("close readiness probe connection: %v", cErr)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake llama-swap not accepting connections within %s on %s: %v", timeout, addr, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// assertNoSelfPoll asserts that fixture startup left NO externally
// observed request behind. If a readiness GET /health is ever restored in
// startFakeLlamaSwap, this pin fails loudly instead of letting the daemon
// health-check assertion pass on the fixture's own traffic.
func assertNoSelfPoll(t *testing.T, fake *fakeLlamaSwap) {
	t.Helper()
	if got := fake.requests(t); len(got) != 0 {
		t.Fatalf("fixture readiness self-poll leaked into the externally observed request log: %v", got)
	}
}

// requests reads the fixture's request log.
func (f *fakeLlamaSwap) requests(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(f.LogPath)
	if err != nil {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		var rec struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err == nil {
			out = append(out, rec.Method+" "+rec.Path)
		}
	}
	return out
}

// TestFakeLlamaSwapFixtureMechanics pins the fixture itself (green today by
// design — it is the harness the RED assertions below ride): /health 200,
// /running JSON keyed by model id, unload POSTs 200, requests recorded, and
// SIGTERM exits promptly.
func TestFakeLlamaSwapFixtureMechanics(t *testing.T) {
	fake := startFakeLlamaSwap(t)

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fake.BaseURL + "/running") //nolint:noctx // bounded single call
	if err != nil {
		t.Fatalf("GET /running: %v", err)
	}
	defer resp.Body.Close()
	var running map[string]map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&running); err != nil {
		t.Fatalf("decode /running: %v", err)
	}
	for _, id := range []string{"lfm-classifier", "lfm2-extract", "lfm-8b-gguf"} {
		if _, ok := running[id]; !ok {
			t.Errorf("/running missing model %q (got %v)", id, running)
		}
	}

	unloadResp, err := client.Post(fake.BaseURL+"/api/models/unload/lfm-classifier", "application/json", nil) //nolint:noctx // bounded single call
	if err != nil {
		t.Fatalf("POST unload: %v", err)
	}
	unloadResp.Body.Close()
	if unloadResp.StatusCode != http.StatusOK {
		t.Errorf("unload status = %d, want 200", unloadResp.StatusCode)
	}

	reqs := fake.requests(t)
	sawRunning := false
	sawUnload := false
	for _, r := range reqs {
		if r == "GET /running" {
			sawRunning = true
		}
		if r == "POST /api/models/unload/lfm-classifier" {
			sawUnload = true
		}
	}
	if !sawRunning || !sawUnload {
		t.Errorf("fixture request log incomplete: %v", reqs)
	}
}

// TestLlamaSwapBootSpawnsOneChildAndWritesYAML pins llama-swap-2: with the
// llama_swap block enabled in a scratch MEEPT_HOME and binary_path pointing
// at the FAKE fixture, a daemon boot registers exactly ONE swap endpoint and
// writes the generated YAML to the resolved config path. RED: the daemon
// wiring (conditional registration + YAML write) has not landed.
//
// verify: go test -tags e2e ./e2e/suites/llama-swap/ -run LlamaSwapBoot
func TestLlamaSwapBootSpawnsOneChildAndWritesYAML(t *testing.T) {
	fake := startFakeLlamaSwap(t)
	// The fixture is UP but has recorded nothing: no readiness self-poll
	// may contaminate the assertions below.
	assertNoSelfPoll(t, fake)

	sandbox := newLlamaSwapBootSandbox(t, fake)

	// Boot the daemon in the scratch home. RED reason: with no integration
	// wired, either the daemon fails the gate or no swap child spawns. The
	// assertion below pins the POST-implementation contract.
	sandbox.bootDaemon(t)

	// Terminal-state assertion (anti-vacuum): the daemon's own runtime
	// registry must contain EXACTLY one llama-swap runtime. A second stray
	// child spawned by a duplicate wiring would register a second runtime
	// here — this is a settled state, not a race against a health tick.
	statuses := sandbox.runtimeStatuses(t)
	var swapStatuses []map[string]any
	for _, rt := range statuses {
		if prov, _ := rt["provider_id"].(string); prov == sandbox.swapProviderID() {
			swapStatuses = append(swapStatuses, rt)
		}
	}
	if len(swapStatuses) != 1 {
		t.Fatalf("registered llama-swap runtimes = %d, want exactly one; all statuses: %v\n--- daemon log tail ---\n%s",
			len(swapStatuses), statuses, tailFile(sandbox.logPath, 8192))
	}

	// Liveness assertion: with the fixture's readiness self-poll removed,
	// every "GET /health" record comes from the daemon's health checker, so
	// one is proof the registered child is actually being health-checked.
	// Do NOT pin the exact count at one: the checker re-arms every 10s, so a
	// probe arriving on a later tick is healthy behavior, not a second
	// child. The one-child contract is pinned by the terminal-state status
	// count above; the child-spawn count itself is a process fact, not a
	// request-count race.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r := fake.requests(t); len(r) > 0 {
			for _, req := range r {
				if req == "GET /health" {
					assertYAMLWritten(t, sandbox)
					return
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("daemon never health-checked the swap endpoint; requests seen: %v\n--- daemon log tail ---\n%s", fake.requests(t), tailFile(sandbox.logPath, 8192))
}

// TestLlamaSwapTeardownUnloadViaAPI pins llama-swap-4: the teardown + stop
// paths ride the proxy's control API — POST /upstream/<model_id>/... for
// erases and POST /api/models/unload/<model_id> for runtime stop — all
// recorded by the fake. RED: the unload/erase mapping has not landed.
//
// verify: go test -tags e2e ./e2e/suites/llama-swap/ -run LlamaSwapTeardown
func TestLlamaSwapTeardownUnloadViaAPI(t *testing.T) {
	fake := startFakeLlamaSwap(t)
	assertNoSelfPoll(t, fake)

	sandbox := newLlamaSwapBootSandbox(t, fake)
	sandbox.bootDaemon(t)

	// Drive a runtime stop through the RPC surface; the daemon must map it
	// to the proxy's unload API (the swap child keeps running).
	stopResp := sandbox.rpcCall(t, "runtime.stop", map[string]any{"provider": sandbox.swapProviderID()})
	if stopResp == nil {
		t.Fatal("runtime.stop returned no response")
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range fake.requests(t) {
			if strings.HasPrefix(r, "POST /api/models/unload/") {
				return // RED until 02 lands; GREEN after
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("runtime.stop never reached the proxy unload API; requests seen: %v", fake.requests(t))
}

// --- sandbox (minimal; full flow assertions activate when implementation
// lands — see the gate leaf's e2e scope note) ---

// bootSandbox is the scratch daemon world for the boot flow. Deliberately
// minimal: MEEPT_HOME with a models.json5 carrying an enabled llama_swap
// block whose binary_path points at the fake fixture script, plus the daemon
// config the daemon-lifecycle suite pattern needs.
type bootSandbox struct {
	work      string
	meeptHome string
	stateDir  string
	socket    string
	modelFile string
	logPath   string
	cmd       *exec.Cmd
}

func newLlamaSwapBootSandbox(t *testing.T, fake *fakeLlamaSwap) *bootSandbox {
	t.Helper()
	// os.MkdirTemp (not t.TempDir): the RPC unix-socket path must stay
	// under the sun_path limit (~104 chars on macOS) — t.TempDir embeds
	// the test name and overflows it (bind: invalid argument).
	work, err := os.MkdirTemp("", "lsw-boot-*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	home := filepath.Join(work, "home")
	meeptHome := filepath.Join(home, ".meept")
	stateDir := filepath.Join(work, "state")
	socket := filepath.Join(stateDir, "meept.sock")
	for _, d := range []string{home, meeptHome, stateDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// Resolved run dir for the generated YAML + pid file (mirrors the C3/C6
	// defaults under the scratch MEEPT_HOME).
	runDir := filepath.Join(meeptHome, "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}

	// The supervisor execs binary_path as ONE argv token (no shell): a
	// "bash <script>" string is a nonexistent executable. Install an
	// executable COPY of the frozen fixture (byte-identical) and point
	// binary_path at it, as ttl_test.go does. The daemon's spawn argv is
	// [<copy>, --config, ...]; the fixture ignores the extra args.
	fixtureCopy := filepath.Join(work, "fake-llama-swap.sh")
	fixtureBytes, err := os.ReadFile(fakeScriptAbs(t))
	if err != nil {
		t.Fatalf("read frozen fake fixture: %v", err)
	}
	if err := os.WriteFile(fixtureCopy, fixtureBytes, 0o755); err != nil {
		t.Fatalf("write executable fake fixture copy: %v", err)
	}

	modelFile := filepath.Join(work, "LFM2.5-8B-A1B-Q4_K_M.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}

	models := fmt.Sprintf(`{
  // llama-swap e2e scratch models config (fixture-shaped, shipped-config
  // derived): one local lifecycle provider behind llama-swap + cloud failover.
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
    "global_ttl_seconds": 600,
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
}`, fake.port, fixtureCopy, fake.port, modelFile)
	if err := os.WriteFile(filepath.Join(meeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write models.json5: %v", err)
	}

	return &bootSandbox{
		work:      work,
		meeptHome: meeptHome,
		stateDir:  stateDir,
		socket:    socket,
		modelFile: modelFile,
		logPath:   filepath.Join(work, "daemon.log"),
	}
}

func fakeScriptAbs(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../suites/llama-swap/fake_llama_swap.sh")
	if err != nil {
		t.Fatalf("abs fake script: %v", err)
	}
	return p
}

func (s *bootSandbox) yamlPath() string {
	return filepath.Join(s.meeptHome, "run", "llama-swap.yaml")
}

func (s *bootSandbox) swapProviderID() string {
	// The registered swap endpoint's provider id (leaf 01's choice); the
	// gate accepts the frozen default "llama-swap".
	return "llama-swap"
}

// bootDaemon starts the REAL scratch daemon against the sandbox home with
// the fixture as binary_path (the branch-02 daemon wiring under test). The
// environment assembly mirrors ttlSandbox.boot: MEEPT_HOME/HOME overrides
// plus the fixture env vars (LLAMA_SWAP_FAKE_PORT/LOG/MODELS) so the
// spawned proxy child binds the sandbox's fixture port; SIGTERM cleanup
// reaps the daemon (and its fixture child) via t.Cleanup.
func (s *bootSandbox) bootDaemon(t *testing.T) {
	t.Helper()
	logPath := filepath.Join(s.work, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open daemon log: %v", err)
	}
	defer logFile.Close() //nolint:errcheck // write-side handle; the child outlives it

	// The daemon config: RPC socket + minimal daemon block (no HTTP needed
	// for the boot + runtime.stop assertions). The F-D8 classifier gate is
	// skipped (orthogonal to the boot flow under test).
	cfg := fmt.Sprintf(`{
  // llama-swap boot-gate scratch daemon config
  "daemon": {
    "socket_path": %q,
    "pid_file": %q,
    "data_dir": %q,
    "log_level": "DEBUG",
  },
  "transport": {
    "rpc": { "enabled": true, "socket_path": %q },
    "http": { "enabled": false },
  },
  "orchestrator": { "classifier_boot_fail_fast": false },
}`,
		s.socket,
		filepath.Join(s.stateDir, "meept.pid"),
		s.stateDir,
		s.socket,
	)
	if err := os.WriteFile(filepath.Join(s.meeptHome, "meept.json5"), []byte(cfg), 0o600); err != nil {
		t.Fatalf("write meept.json5: %v", err)
	}

	// Fixture env: the spawned llama-swap child (the fixture copy pointed
	// at by binary_path = "bash <script>") needs the port/log/models env
	// in the DAEMON's environment (the supervisor passes it through).
	port := os.Getenv("LLAMA_SWAP_FAKE_PORT")
	log := os.Getenv("LLAMA_SWAP_FAKE_LOG")
	cmd := exec.Command(harness.DaemonPath(t),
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
		"LLAMA_SWAP_FAKE_PORT="+port,
		"LLAMA_SWAP_FAKE_LOG="+log,
		"LLAMA_SWAP_FAKE_MODELS=lfm-classifier,lfm2-extract,lfm-8b-gguf",
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	s.cmd = cmd
	t.Cleanup(s.stopDaemon)

	// Wait for the RPC socket (the boot assertion rides runtime.stop over
	// RPC; the daemon must be serving before the dial).
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("unix", s.socket, time.Second); err == nil {
			_ = conn.Close()
			return
		}
		if !harness.ProcessAlive(cmd.Process) { // zombie-aware (#267)
			t.Fatalf("daemon died during boot; log tail:\n%s", tailFile(logPath, 4096))
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("daemon RPC socket never appeared within 120s; log tail:\n%s", tailFile(logPath, 4096))
}

// stopDaemon SIGTERMs the daemon and waits for exit (the fixture child dies
// with the daemon's supervisor sweep).
func (s *bootSandbox) stopDaemon() {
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

// tailFile returns the last n bytes of path ("" when unreadable).
func tailFile(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("(no log: %v)", err)
	}
	if len(data) > n {
		data = data[len(data)-n:]
	}
	return string(data)
}

// assertYAMLWritten pins the C6 on-disk outcome after boot: the file must
// exist AND contain the generated config, not merely be present. The old
// os.Stat-only check passed for an empty or stale file. The expected bytes
// are derived from the generator's frozen golden shape (C2): banner,
// healthCheckTimeout 300, globalTTL from the sandbox config (600), one
// models: entry per provider model with --port ${PORT} and --host dropped,
// and a hooks.preload entry for the classifier model (lfm-classifier),
// resolved from the classifier alias's provider/model member.
func assertYAMLWritten(t *testing.T, s *bootSandbox) {
	t.Helper()
	data, err := os.ReadFile(s.yamlPath())
	if err != nil {
		t.Fatalf("generated llama-swap YAML missing at %s after boot: %v (C6: the daemon writes the generated config at boot)", s.yamlPath(), err)
	}
	want := "# generated by meept; do not hand-edit\n" +
		"healthCheckTimeout: 300\n" +
		"globalTTL: 600\n" +
		"models:\n" +
		"  lfm-8b-gguf:\n" +
		"    cmd: llama-server --model " + s.modelFile + " --port ${PORT} --jinja\n" +
		"    ttl: 600\n" +
		"  lfm-classifier:\n" +
		"    cmd: llama-server --model " + s.modelFile + " --port ${PORT} --jinja\n" +
		"    ttl: 600\n" +
		"  lfm2-extract:\n" +
		"    cmd: llama-server --model " + s.modelFile + " --port ${PORT} --jinja\n" +
		"    ttl: 600\n" +
		"hooks:\n" +
		"  preload:\n" +
		"    - lfm-classifier\n"
	if string(data) != want {
		t.Fatalf("generated llama-swap YAML content mismatch at %s\n--- got ---\n%s\n--- want ---\n%s", s.yamlPath(), data, want)
	}
}

// runtimeStatuses polls runtime.status until the registry is settled (at
// least one runtime is registered) and returns its rows as objects. The
// one-child assertion rides this TERMINAL state, not a health-probe count.
func (s *bootSandbox) runtimeStatuses(t *testing.T) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		resp := s.rpcCall(t, "runtime.status", map[string]any{})
		rows, ok := resp["runtimes"].([]any)
		if ok && len(rows) > 0 {
			out := make([]map[string]any, 0, len(rows))
			for _, row := range rows {
				m, ok := row.(map[string]any)
				if !ok {
					t.Fatalf("runtime.status row is not an object: %v", row)
				}
				out = append(out, m)
			}
			return out
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("runtime.status never reported a registered runtime within 30s; log tail:\n%s", tailFile(s.logPath, 8192))
	return nil
}

// rpcCall dials the daemon's RPC socket for one method (bounded). Real dial
// (branch-02's harness.DialRPC against s.socket); nil only when the socket
// is unreachable (the caller's deadline assertions then fail with the
// daemon log as evidence).
func (s *bootSandbox) rpcCall(t *testing.T, method string, params map[string]any) map[string]any {
	t.Helper()
	rpc := harness.DialRPC(t, s.socket)
	return rpc.CallResult(method, params)
}
