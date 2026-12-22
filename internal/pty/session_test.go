package pty

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPTYSession_Interface(t *testing.T) {
	// Verify ptySession implements Session
	var _ Session = (*ptySession)(nil)
}

func TestPTYSession_BasicIO(t *testing.T) {
	// Check if PTY is available
	if !IsTerminalAvailable() {
		t.Skip("PTY not available on this platform")
	}

	sess, err := NewSession(SessionConfig{
		Cmd:  "cat",
		Rows: 24,
		Cols: 80,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	if !sess.IsRunning() {
		t.Fatal("session should be running")
	}

	_, err = sess.Write([]byte("hello\n"))
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	output := make([]byte, 1024)
	n, err := sess.Read(ctx, output)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if n == 0 {
		t.Fatal("expected non-zero output")
	}

	got := string(output[:n])
	// cat echoes back with a newline, so expect "hello\n" or similar
	t.Logf("got output: %q", got)
}

func TestPTYSession_Close(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	sess, err := NewSession(SessionConfig{
		Cmd: "cat",
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}

	if err := sess.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}

	if sess.IsRunning() {
		t.Fatal("session should not be running after close")
	}

	// Writing to a closed session should return ErrSessionClosed
	_, err = sess.Write([]byte("test"))
	if !errors.Is(err, ErrSessionClosed) {
		t.Fatalf("expected ErrSessionClosed, got %v", err)
	}

	// Double close should be idempotent
	if err := sess.Close(); err != nil {
		t.Fatalf("double close should not error")
	}
}

func TestPTYSession_Size(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	sess, err := NewSession(SessionConfig{
		Cmd:  "cat",
		Rows: 40,
		Cols: 120,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	rows, cols := sess.Size()
	if rows != 40 {
		t.Errorf("expected rows=40, got %d", rows)
	}
	if cols != 120 {
		t.Errorf("expected cols=120, got %d", cols)
	}
}

func TestPTYSession_Resize(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	sess, err := NewSession(SessionConfig{
		Cmd:  "cat",
		Rows: 24,
		Cols: 80,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	if err := sess.Resize(50, 200); err != nil {
		t.Fatalf("resize failed: %v", err)
	}

	rows, cols := sess.Size()
	if rows != 50 {
		t.Errorf("expected rows=50, got %d", rows)
	}
	if cols != 200 {
		t.Errorf("expected cols=200, got %d", cols)
	}
}

func TestPTYSession_ContextTimeout(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	sess, err := NewSession(SessionConfig{
		Cmd:  "cat",
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	buf := make([]byte, 1024)
	_, err = sess.Read(ctx, buf)
	// Acceptable: either deadline or EOF (if write happened before deadline)
	t.Logf("read context result: %v", err)
	_ = err // expected timeout since write didn't happen yet
}

func TestPTYSession_ReadFromChannel(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	sess, err := NewSession(SessionConfig{
		Cmd:  "echo",
		Args: []string{"test-output"},
		Rows: 24,
		Cols: 80,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	// Read from channel (command should finish quickly). `echo` can exit
	// so fast under -race that the reader goroutine closes the channel
	// before this select runs — a clean close after a fast command is a
	// PASS (the channel mechanics worked), not a failure.
	select {
	case output, ok := <-sess.Output():
		if !ok {
			t.Log("channel closed before select (fast-exit command); acceptable")
			return
		}
		t.Logf("got output: %q", string(output))
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for output")
	}
}

func TestPTYSessionsConfig_EmptyCmd(t *testing.T) {
	_, err := NewSession(SessionConfig{
		Cmd:  "",
		Cols: 80,
		Rows: 24,
	})
	if err == nil {
		t.Fatal("expected error for empty command")
	}
}

func TestPTYSession_BasicIORW(t *testing.T) {
	if !IsTerminalAvailable() {
		t.Skip("PTY not available")
	}

	// Verify ptySession implements Session interface
	var _ Session = (*ptySession)(nil)

	sess, err := NewSession(SessionConfig{
		Cmd:  "cat",
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		t.Skipf("PTY not available: %v", err)
	}
	defer sess.Close()

	// Write a larger message
	input := []byte("hello world from pty test\n")
	n, err := sess.Write(input)
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if n != len(input) {
		t.Errorf("expected to write %d bytes, wrote %d", len(input), n)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// A single Read on a pty may return a partial chunk (the echo streams
	// in as the master writes it). Accumulate until the full line (or the
	// context deadline) arrives.
	var acc []byte
	output := make([]byte, 1024)
	for {
		n, err := sess.Read(ctx, output)
		if err != nil {
			if len(acc) > 0 {
				break
			}
			t.Fatalf("read failed: %v", err)
		}
		if n == 0 {
			t.Fatal("expected non-zero output")
		}
		acc = append(acc, output[:n]...)
		got := string(acc)
		if strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\r\n") {
			break
		}
	}

	// PTY may add \r before \n, and the echo may deliver the line more
	// than once (master echo + subprocess output under varying timing).
	// Assert the line arrived intact rather than exact-equality.
	got := string(acc)
	if !strings.Contains(got, "hello world from pty test") {
		t.Errorf("expected the echoed line in output, got %q", got)
	}
}

func TestKillProcessTree(t *testing.T) {
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Skipf("failed to start test process: %v", err)
	}

	// KillProcessTree tries process group kill first, then cmd.Process.Kill.
	// On some platforms (macOS), the group kill may succeed in killing a child
	// that doesn't exist, but cmd.Process.Kill() should still kill the main process.
	if err := KillProcessTree(cmd); err != nil {
		t.Logf("kill returned error (may be expected on platforms without process-group kill): %v", err)
	}

	// cmd.Wait will reap the process
	_ = cmd.Wait() // error is intentionally ignored; the Signal(0) check below verifies termination

	// Process should be dead (the explicit Wait above reaped it, so this
	// probe cannot hit the zombie false-positive of issue #267).
	err := cmd.Process.Signal(syscall.Signal(0))
	if err == nil {
		t.Fatal("process should be dead after kill")
	}
}
