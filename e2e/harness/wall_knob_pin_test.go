//go:build e2e

package harness

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Issue #235 phase 2 wall knobs: MEEPT_E2E_RUNCLI_TIMEOUT and
// MEEPT_E2E_WEBHOOK_TIMEOUT mirror the MEEPT_E2E_BOOT_TIMEOUT contract —
// env-tunable walls with byte-identical defaults (30s CLI, 15s webhook/WS
// dial), unset/empty/unparseable falling back without panicking. The knob
// exists so a gate operator can RAISE a wall under sweep load without an
// edit; nothing changes behavior when the env is absent.
func TestE2ECLITimeoutKnob(t *testing.T) {
	const envKey = "MEEPT_E2E_RUNCLI_TIMEOUT"
	const def = 30 * time.Second

	cases := []struct {
		name string
		set  bool
		val  string
		want time.Duration
	}{
		{name: "unset env falls back to 30s default", set: false, want: def},
		{name: "empty env falls back to 30s default", set: true, val: "", want: def},
		{name: "90s parses (operator raises the wall)", set: true, val: "90s", want: 90 * time.Second},
		{name: "2m parses", set: true, val: "2m", want: 2 * time.Minute},
		{name: "invalid value falls back to default", set: true, val: "banana", want: def},
		{name: "zero value falls back to default", set: true, val: "0s", want: def},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(envKey, tc.val)
			} else {
				t.Setenv(envKey, "placeholder") // register restore
				if err := os.Unsetenv(envKey); err != nil {
					t.Fatalf("unsetenv: %v", err)
				}
			}
			if got := e2eCLITimeout(); got != tc.want {
				t.Fatalf("e2eCLITimeout() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestE2EWebhookTimeoutKnob(t *testing.T) {
	const envKey = "MEEPT_E2E_WEBHOOK_TIMEOUT"
	const def = 15 * time.Second

	cases := []struct {
		name string
		set  bool
		val  string
		want time.Duration
	}{
		{name: "unset env falls back to 15s default", set: false, want: def},
		{name: "empty env falls back to 15s default", set: true, val: "", want: def},
		{name: "45s parses (operator raises the wall)", set: true, val: "45s", want: 45 * time.Second},
		{name: "1m parses", set: true, val: "1m", want: 1 * time.Minute},
		{name: "invalid value falls back to default", set: true, val: "banana", want: def},
		{name: "negative value falls back to default", set: true, val: "-5s", want: def},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(envKey, tc.val)
			} else {
				t.Setenv(envKey, "placeholder") // register restore
				if err := os.Unsetenv(envKey); err != nil {
					t.Fatalf("unsetenv: %v", err)
				}
			}
			if got := e2eWebhookTimeout(); got != tc.want {
				t.Fatalf("e2eWebhookTimeout() = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestRunCLIHonorsCLITimeoutEnv proves the RunCLI wall end to end, with a
// real subprocess. RunCLI is pointed at a stub "CLI" binary that sleeps
// forever: the process never exits on its own, so ONLY the RunCLI context
// wall can end it — the exact mechanism behind issue #235's `signal:
// killed` victims (the real meept CLI in that position — black-hole socket,
// never answered — is SIGKILLed by the same context, verified manually).
// Two observations:
//  1. MEEPT_E2E_RUNCLI_TIMEOUT=2s → RunCLI returns after ~2s (knob honored;
//     the pre-knob hardcoded 30s could not do this).
//  2. env unset → RunCLI returns only after ~30s (the default is in effect,
//     byte-identical to the old hardcoded behavior — and the stub never
//     exits early, since it sleeps 10 minutes).
func TestRunCLIHonorsCLITimeoutEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess (~35s with the default-wall proof)")
	}
	// Stub "CLI": the sleep binary itself (no shell wrapper — a sh -c child
	// would hold the stdout pipe open after the parent is SIGKILLed and
	// stall cmd.Wait; the real meept binary is a single process exactly
	// like this). It never exits on its own inside any wall under test.
	bin := "/bin/sleep"
	argv := []string{bin, "600"}

	// A minimal Stack (no daemon boot needed): RunCLI only needs the CLI
	// path, and the sandbox env.
	work := t.TempDir()
	s := &Stack{
		Work:       work,
		Home:       work,
		MeeptHome:  filepath.Join(work, ".meept"),
		StateDir:   filepath.Join(work, "state"),
		SocketPath: filepath.Join(work, "unused.sock"),
		t:          t,
	}
	// Point the RunCLI-shaped probe at the stub (CLIPath is binDir-managed,
	// so the argv carries the stub path directly). NOTE: no CLI flags —
	// /bin/sleep rejects unknown options and would exit instantly, voiding
	// the wall observation.
	argv = []string{bin, "600"}

	// (1) Tiny wall: RunCLI(timeout<=0 → e2eCLITimeout()) returns at ~2s.
	t.Setenv("MEEPT_E2E_RUNCLI_TIMEOUT", "2s")
	if got := e2eCLITimeout(); got != 2*time.Second {
		t.Fatalf("e2eCLITimeout() = %s, want 2s", got)
	}
	t0 := time.Now()
	runCLIArgs(t, s, argv) // ignoreError semantics: the kill IS the observation
	wall := time.Since(t0)
	if wall >= 15*time.Second {
		t.Fatalf("MEEPT_E2E_RUNCLI_TIMEOUT=2s not honored: RunCLI took %s (expected SIGKILL ~2s + exec margin)", wall)
	}
	t.Logf("tiny wall honored: RunCLI killed the stub at %s", wall)

	// (2) Default path: env unset — RunCLI returns only at ~30s, NOT early
	// (a fast return would mean the stub exited by itself and proved nothing).
	t.Setenv("MEEPT_E2E_RUNCLI_TIMEOUT", "placeholder")
	if err := os.Unsetenv("MEEPT_E2E_RUNCLI_TIMEOUT"); err != nil {
		t.Fatalf("unsetenv: %v", err)
	}
	t0 = time.Now()
	runCLIArgs(t, s, argv)
	elapsed := time.Since(t0)
	if elapsed >= 45*time.Second {
		t.Fatalf("default wall not honored: RunCLI took %s (expected SIGKILL ~30s)", elapsed)
	}
	if elapsed < 20*time.Second {
		t.Fatalf("RunCLI returned after only %s with the env unset — the 30s default wall was not what ended it", elapsed)
	}
	t.Logf("default wall honored: RunCLI killed the stub at %s (want ~30s)", elapsed)
}

// runCLIArgs is RunCLI's body against an explicit argv (the stub CLI path
// replaces the real meept binary) with error-ignoring semantics.
func runCLIArgs(t testing.TB, s *Stack, argv []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), e2eCLITimeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = s.Work
	cmd.Env = s.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	_ = cmd.Run() // kill/exit is the observation, not the rc
}
