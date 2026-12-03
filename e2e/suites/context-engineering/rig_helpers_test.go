//go:build e2e

// Cross-file seam types + helpers for the prefix/selection/ring contract
// compile gates. agentConversation aliases the agent package type this gate
// pins (C5/C8 compile-RED surfaces reference it); the restart helper mirrors
// the goals-plans / execution-observability daemon restart idiom.
package contextengineering

import (
	"bytes"
	"crypto/tls"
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
	"github.com/bhodgens/meept/internal/agent"
)

// agentConversation is the C5/C8 pinned surface holder. The compile-RED
// symbols referenced from the test files (AppendPrefixBlock, PrefixBlocks,
// SelectBlocks, SelectionConfig) live on/next to agent.Conversation — they
// are undefined until branches 04/05 land, which is the documented gate.
type agentConversation = agent.Conversation

// osStat is a tiny indirection so test files avoid importing os twice.
func osStat(path string) (os.FileInfo, error) { return os.Stat(path) }

// ceStopDaemonPID SIGTERMs the daemon pid and waits (SIGKILL past 10s), then
// removes the socket. goals-plans stopDaemon shape.
func ceStopDaemonPID(t testing.TB, pid int, socketPath string) {
	t.Helper()
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = proc.Kill()
		<-done
	}
	_ = os.Remove(socketPath)
}

// ceBootDaemon spawns a fresh scratch daemon against the stack's sandbox and
// waits for /health (goals-plans bootDaemon shape).
func ceBootDaemon(t testing.TB, s *harness.Stack) {
	t.Helper()
	bin := harness.DaemonPath(t)
	logPath := filepath.Join(s.Work, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open daemon log: %v", err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(bin,
		"-c", filepath.Join(s.MeeptHome, "meept.json5"),
		"-d", s.StateDir,
		"-s", s.SocketPath,
	)
	cmd.Dir = s.Work
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = s.Env()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // scratch self-signed cert
			ForceAttemptHTTP2: false,
		},
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(s.HTTPBaseURL() + "/health") //nolint:noctx // bounded poll
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("re-booted daemon not healthy within 60s; log tail:\n%s", s.Daemon.LogTail())
		}
		if sigErr := cmd.Process.Signal(syscall.Signal(0)); sigErr != nil {
			t.Fatalf("re-booted daemon died during boot; log tail:\n%s", s.Daemon.LogTail())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// ceRestartDaemon stops the harness-booted daemon and re-boots against the
// SAME sandbox home. Returns a stop func for the re-booted process.
func ceRestartDaemon(t testing.TB, s *harness.Stack) func() {
	t.Helper()
	oldPID := s.Daemon.Pid()
	if oldPID == 0 {
		t.Fatal("harness daemon pid not recorded; nothing to restart")
	}
	ceStopDaemonPID(t, oldPID, s.SocketPath)

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(s.SocketPath); os.IsNotExist(err) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Belt-and-braces: drop a stale pidfile (checkExisting refuses a boot
	// while the old pid answers signal 0).
	_ = os.Remove(filepath.Join(s.StateDir, "meept.pid"))

	ceBootDaemon(t, s)
	return func() {
		data, err := os.ReadFile(filepath.Join(s.StateDir, "meept.pid"))
		if err != nil {
			return
		}
		var pid int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err == nil {
			ceStopDaemonPID(t, pid, s.SocketPath)
		}
	}
}

// cePostJSON is a small HTTPS POST helper for sandbox JSON endpoints.
func cePostJSON(t testing.TB, url string, payload []byte) (int, []byte) {
	t.Helper()
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // scratch self-signed cert
		},
	}
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload)) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, body
}
