package main

// Delta-C C-04 pin: `meept session verify --fix` refuses to repair a session
// store owned by a live daemon.
//
// The refusal is a pre-flight guard (no daemon-side fix verb exists), so the
// test drives newSessionVerifyCmd() with a LIVE pid in the home's pidfile and
// asserts the command fails naming the daemon. The paired control runs the same
// command against a home with NO pidfile and asserts it reaches the store
// (failing with "session store not found"), which proves the refusal comes from
// the guard and not from a blanket error.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
)

// runVerifyFixCmd executes `session verify --fix` with the daemon dial and exit
// seams stubbed, returning the command error and its combined output.
func runVerifyFixCmd(t *testing.T, home string) (error, string) {
	t.Helper()
	origConnect := sessionVerifyConnectDaemon
	sessionVerifyConnectDaemon = func() (transport.Client, error) {
		return nil, errors.New("no daemon in test")
	}
	origExit := sessionVerifyExit
	sessionVerifyExit = func(int) {}
	t.Cleanup(func() {
		sessionVerifyConnectDaemon = origConnect
		sessionVerifyExit = origExit
	})
	t.Setenv("MEEPT_HOME", home)
	if stateDir != "" {
		// The guard prefers --state-dir; keep the test on the MEEPT_HOME path.
		old := stateDir
		stateDir = ""
		t.Cleanup(func() { stateDir = old })
	}

	cmd := newSessionVerifyCmd()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--all", "--fix"})
	err := cmd.Execute()
	return err, out.String()
}

// TestPinSessionVerifyFixRefusesLiveDaemon is the RED-provable half: a live
// daemon pid in <MEEPT_HOME>/meept.pid blocks the repair before the store is
// opened.
func TestPinSessionVerifyFixRefusesLiveDaemon(t *testing.T) {
	home := t.TempDir()
	self := os.Getpid()
	if err := os.WriteFile(filepath.Join(home, "meept.pid"), []byte(strconv.Itoa(self)), 0o600); err != nil {
		t.Fatalf("write pidfile: %v", err)
	}

	err, out := runVerifyFixCmd(t, home)
	if err == nil {
		t.Fatalf("session verify --fix under a live daemon = nil error, want a refusal\noutput:\n%s", out)
	}
	msg := err.Error()
	for _, want := range []string{"--fix", "daemon is running", strconv.Itoa(self), "meept daemon stop"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q is missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "session store not found") {
		t.Errorf("refusal must come from the daemon guard, not the missing-store path: %q", msg)
	}
}

// TestPinSessionVerifyFixRunsWithoutDaemon is the paired control: with no live
// pidfile the command proceeds to open the store (and fails there, because the
// scratch home has none), so the guard is not a blanket refusal.
func TestPinSessionVerifyFixRunsWithoutDaemon(t *testing.T) {
	home := t.TempDir()

	err, out := runVerifyFixCmd(t, home)
	if err == nil {
		t.Fatalf("session verify --fix on an empty home = nil error, want the missing-store error\noutput:\n%s", out)
	}
	if !strings.Contains(err.Error(), "session store not found") {
		t.Fatalf("empty-home error = %q, want the missing-store error (guard must not fire)", err.Error())
	}
	if strings.Contains(err.Error(), "daemon is running") {
		t.Fatalf("empty-home error cites a running daemon: %q", err.Error())
	}
}

// TestPinSessionVerifyFixIgnoresStalePIDFile: a pidfile naming a dead process
// is not a live daemon, so the repair proceeds (and the stale file is left for
// doctor --fix, not deleted by a verification command).
func TestPinSessionVerifyFixIgnoresStalePIDFile(t *testing.T) {
	home := t.TempDir()
	pidFile := filepath.Join(home, "meept.pid")
	// 999999 is far above any live pid on the test host, so the probe reads it
	// as a dead process (Signal 0 fails with ESRCH).
	if err := os.WriteFile(pidFile, []byte("999999"), 0o600); err != nil {
		t.Fatalf("write stale pidfile: %v", err)
	}

	err, out := runVerifyFixCmd(t, home)
	if err == nil || strings.Contains(err.Error(), "daemon is running") {
		t.Fatalf("stale pidfile blocked the repair: %v\noutput:\n%s", err, out)
	}
	if _, statErr := os.Stat(pidFile); statErr != nil {
		t.Errorf("verification command removed the stale pidfile: %v", statErr)
	}
}
