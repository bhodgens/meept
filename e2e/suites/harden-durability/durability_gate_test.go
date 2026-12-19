//go:build e2e

// TestDegradedBoot_* are the G-DUR gate pins for HI-2 (review-hardening
// finding B: the silent in-memory session-store fallback at
// internal/daemon/components.go:3495-3505).
//
// Seam: behavior-at-the-process over the scratch daemon. The SQLite init
// failure is forced hermetically by planting a DIRECTORY at
// <daemon.data_dir>/sessions.db before boot (sqlite can never open it), so
// no fault-injection seam into daemon internals is needed.
//
// RED classification: behavior-assertion. Both tests compile and run today;
// they fail because (T1) the daemon currently WARNs and boots healthy on
// the in-memory fallback instead of refusing boot when
// daemon.allow_in_memory is false (the default), and (T2) the RPC status
// payload carries no "persistence" field. After leaf 04 ships the flag +
// DegradedPersistence status field, both flip GREEN with no test edits.
package harden_durability

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/config"
)

// plantBlockedSessionsDB creates a DIRECTORY where the daemon expects
// sessions.db (<data_dir>/sessions.db, components.go:3490), forcing the
// SQLite session-store init to fail at boot.
func plantBlockedSessionsDB(t *testing.T, dataDir string) string {
	t.Helper()
	blocked := filepath.Join(dataDir, "sessions.db")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatalf("harden-durability: plant blocked sessions.db dir: %v", err)
	}
	return blocked
}

// scratchSandbox is a minimal hand-rolled boot world (same config shape as
// the harness's writeConfigs / the daemon-lifecycle suite) that allows
// asserting on a FAILED boot — harness.Start calls t.Fatalf on boot
// failure, so it cannot be used for the refuse case.
type scratchSandbox struct {
	Work       string
	Home       string
	MeeptHome  string
	StateDir   string
	SocketPath string
	HTTPAddr   string
	logPath    string
	cmd        *exec.Cmd
}

func newScratch(t *testing.T, daemonOverlay map[string]any) *scratchSandbox {
	t.Helper()
	work, err := os.MkdirTemp("", "gdur-*")
	if err != nil {
		t.Fatalf("harden-durability: temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	// Short prefix, NO EvalSymlinks: the resolved /private/var spelling
	// overflows the macOS 104-byte sun_path cap for the RPC socket
	// (daemon-lifecycle lesson).
	s := &scratchSandbox{
		Work:       work,
		Home:       filepath.Join(work, "home"),
		StateDir:   filepath.Join(work, "state"),
		SocketPath: filepath.Join(work, "state", "meept.sock"),
		HTTPAddr:   harness.PortString(harness.FreePort(t)),
		logPath:    filepath.Join(work, "daemon.log"),
	}
	s.MeeptHome = filepath.Join(s.Home, ".meept")
	for _, d := range []string{s.Home, s.MeeptHome, s.StateDir, filepath.Join(work, "project")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("harden-durability: mkdir %s: %v", d, err)
		}
	}

	daemon := map[string]any{
		"socket_path": s.SocketPath,
		"pid_file":    filepath.Join(s.StateDir, "meept.pid"),
		"data_dir":    s.StateDir,
		"log_level":   "INFO",
	}
	for k, v := range daemonOverlay {
		daemon[k] = v
	}
	cfg := map[string]any{
		"daemon": daemon,
		"transport": map[string]any{
			"rpc": map[string]any{"enabled": true, "socket_path": s.SocketPath},
			"http": map[string]any{
				"enabled": true, "addr": s.HTTPAddr, "require_auth": false,
				"tls_cert_file": filepath.Join(s.StateDir, "tls", "cert.pem"),
				"tls_key_file":  filepath.Join(s.StateDir, "tls", "key.pem"),
				"rest":          true, "websocket": false, "mcp": false,
			},
		},
		"memory":   map[string]any{"data_dir": filepath.Join(s.StateDir, "memory")},
		"projects": map[string]any{"enabled": true, "base_dir": filepath.Join(work, "project"), "auto_detect": false},
		"security": map[string]any{
			"audit_db_path": filepath.Join(s.StateDir, "audit.db"),
			"allowed_paths": []string{filepath.ToSlash(filepath.Join(work, "**"))},
		},
		"multiagent": map[string]any{"enabled": true},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("harden-durability: marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.MeeptHome, "meept.json5"), raw, 0o600); err != nil {
		t.Fatalf("harden-durability: write meept.json5: %v", err)
	}

	fake := harness.NewFakeLLM()
	t.Cleanup(fake.Close)
	models := fmt.Sprintf(`{
  "model": "fake/fake-model",
  "small_model": "fake/fake-model",
  "classifier_model": "classifier",
  "summarizer_model": "summarizer",
  "default_timeout": 300,
  "model_aliases": {
    "classifier": { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "summarizer": { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 }
  },
  "providers": {
    "fake": {
      "api": "openai",
      "options": { "baseURL": %q, "noAuth": true },
      "models": { "fake-model": { "name": "fake-model", "capabilities": ["completion", "tool_use"], "context_limit": 65536, "max_output": 4096 } }
    }
  }
}`, fake.URL()+"/v1")
	if err := os.WriteFile(filepath.Join(s.MeeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("harden-durability: write models.json5: %v", err)
	}
	return s
}

// spawn starts one daemon generation (no health wait).
func (s *scratchSandbox) spawn(t *testing.T) {
	t.Helper()
	logFile, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("harden-durability: open log: %v", err)
	}
	s.cmd = exec.Command(harness.DaemonPath(t),
		"-c", filepath.Join(s.MeeptHome, "meept.json5"),
		"-d", s.StateDir,
		"-s", s.SocketPath,
	)
	s.cmd.Dir = s.Work
	s.cmd.Stdout = logFile
	s.cmd.Stderr = logFile
	s.cmd.Env = append(os.Environ(), "HOME="+s.Home, "MEEPT_HOME="+s.MeeptHome)
	if err := s.cmd.Start(); err != nil {
		logFile.Close()
		t.Fatalf("harden-durability: start daemon: %v", err)
	}
	logFile.Close()
	t.Cleanup(func() {
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan struct{})
			go func() { _, _ = s.cmd.Process.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				_ = s.cmd.Process.Kill()
				<-done
			}
		}
	})
}

// waitForExit polls until the process exits or the deadline passes
// (returns false).
//
// Fix (leaf 04): the previous liveness probe was Signal(0), which on
// macOS SUCCEEDS for a zombie — a child that has exited but not yet been
// Wait()ed by this process. A refuse-boot daemon dies within seconds,
// stayed unreaped (spawn deliberately does not Wait), and looked alive
// for the whole deadline: a CORRECT refuse-boot could never pass. The
// goroutine below reaps the child for real and reports its exit status;
// the assertions on (exited, code) are unchanged.
func (s *scratchSandbox) waitForExit(deadline time.Duration) (exitCode int, exited bool) {
	type reap struct {
		state *os.ProcessState
	}
	done := make(chan reap, 1)
	go func() {
		state, _ := s.cmd.Process.Wait()
		done <- reap{state: state}
	}()
	select {
	case r := <-done:
		if r.state != nil {
			return r.state.ExitCode(), true
		}
		return -1, true
	case <-time.After(deadline):
		return 0, false
	}
}

func (s *scratchSandbox) healthy() bool {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // scratch self-signed cert
			ForceAttemptHTTP2: false,
		},
	}
	resp, err := client.Get("https://" + s.HTTPAddr + "/health") //nolint:noctx // bounded probe
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *scratchSandbox) logContains(t *testing.T, needle string) bool {
	t.Helper()
	data, err := os.ReadFile(s.logPath)
	if err != nil {
		t.Fatalf("harden-durability: read daemon log: %v", err)
	}
	return strings.Contains(strings.ToLower(string(data)), strings.ToLower(needle))
}

// TestDegradedBoot_Refuses (G-DUR T1, HI-2)
//
// Given: sessions.db cannot be created (planted directory blocks it) and
//
//	daemon.allow_in_memory is NOT set (the shipped default is false).
//
// When: the daemon boots.
// Then: boot FAILS — the process exits non-zero, never serves /health, and
//
//	the log names the failing sessions.db path. No silent in-memory
//	fallback.
//
// RED (behavior-assertion): today components.go:3495-3505 logs a Warn and
// continues on the in-memory store, so the daemon boots healthy; this test
// observes a live daemon instead of a refused boot.
func TestDegradedBoot_Refuses(t *testing.T) {
	// HI-2 config default pin: daemon.allow_in_memory must exist in the
	// schema and default to false. Marshalling DefaultConfig shows the
	// key's presence + value without compile-depending on the field.
	raw, err := json.Marshal(config.DefaultConfig().Daemon)
	if err != nil {
		t.Fatalf("harden-durability: marshal daemon config: %v", err)
	}
	var daemonCfg map[string]any
	if err := json.Unmarshal(raw, &daemonCfg); err != nil {
		t.Fatalf("harden-durability: unmarshal daemon config: %v", err)
	}
	if v, ok := daemonCfg["allow_in_memory"]; !ok {
		t.Errorf("HI-2 config key daemon.allow_in_memory absent from schema (leaf 04)")
	} else if v != false {
		t.Errorf("daemon.allow_in_memory default = %v, want false", v)
	}

	s := newScratch(t, nil)
	blocked := plantBlockedSessionsDB(t, s.StateDir)
	s.spawn(t)

	code, exited := s.waitForExit(45 * time.Second)
	if !exited {
		healthy := s.healthy()
		t.Fatalf("HI-2 refuse-boot gap: with SQLite init failing at %s and allow_in_memory defaulting false, "+
			"the daemon must exit non-zero; it is still alive (serves /health=%v) on the silent in-memory fallback",
			blocked, healthy)
	}
	if code == 0 {
		t.Fatalf("daemon exited 0 despite failed session-store init at %s; refuse-boot must exit non-zero", blocked)
	}
	if !s.logContains(t, "sessions.db") {
		t.Fatalf("refusal must name the failing store: daemon log never mentions sessions.db (tail below)\n%s",
			tailFile(t, s.logPath, 4096))
	}
}

// TestDegradedBoot_SurfacesStatus (G-DUR T2, HI-2)
//
// Given: sessions.db cannot be created AND daemon.allow_in_memory=true is
//
//	set (the explicit operator opt-in).
//
// When: the daemon boots.
// Then: boot succeeds, and the RPC status payload (method "status" or
//
//	"daemon.status") carries "persistence": "degraded".
//
// RED (behavior-assertion): the field does not exist anywhere today — the
// unknown config key is ignored (loaders never DisallowUnknownFields) and
// the status result has no persistence entry, so this fails on the
// missing field, not on compile.
func TestDegradedBoot_SurfacesStatus(t *testing.T) {
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			plantBlockedSessionsDB(t, st.StateDir)
			return nil
		}),
		harness.WithConfigOverlay(map[string]any{"daemon.allow_in_memory": true}),
	)

	// Today the overlay key is unknown-but-tolerated and the daemon fell
	// back to memory, so Start succeeded; once the flag ships, this boot
	// is the explicit degraded path and must still succeed.
	client := harness.DialRPC(t, s.SocketPath)

	var persistence any
	var sawField bool
	for _, method := range []string{"status", "daemon.status"} {
		resp := client.CallError(method, nil)
		result, ok := resp["result"].(map[string]any)
		if !ok {
			continue
		}
		if v, ok := result["persistence"]; ok {
			persistence, sawField = v, true
			break
		}
	}
	if !sawField {
		t.Fatalf("HI-2 status gap: with allow_in_memory=true and SQLite failing, RPC status (checked: status, daemon.status) " +
			"must surface \"persistence\":\"degraded\"; field absent — silent in-memory fallback is invisible to clients")
	}
	if persistence != "degraded" {
		t.Fatalf("status persistence = %v, want \"degraded\"", persistence)
	}
}

func tailFile(t *testing.T, path string, n int) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("(no log: %v)", err)
	}
	if len(data) > n {
		data = data[len(data)-n:]
	}
	return string(data)
}
