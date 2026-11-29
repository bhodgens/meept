//go:build e2e

// Package llamaswap covers llama-swap-1: the deps check/install script
// (scripts/install-llama-swap.sh) reports the right verdict and exit code
// for the three install states the Makefile gate distinguishes: binary
// present, binary absent (advisory), binary absent under REQUIRE (hard
// failure). The script is intentionally invoked against a FIXTURE prefix —
// this suite never downloads or builds anything.
package llamaswap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scriptPath resolves scripts/install-llama-swap.sh relative to this
// file's location in the repo tree (two levels up), with no cwd
// assumption beyond the package dir go test always runs in.
const scriptRelPath = "../../scripts/install-llama-swap.sh"

func scriptPath(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat(scriptRelPath); err != nil {
		t.Fatalf("scripts/install-llama-swap.sh missing (RED until 01-foundation/01 lands): %v", err)
	}
	abs, err := filepath.Abs(scriptRelPath)
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	return abs
}

// runCheck runs the script's check mode against a fixture prefix and
// returns combined stdout/stderr plus the exit code. Env is fully
// controlled: the real user's MEEPT_HOME can never leak into the verdict.
func runCheck(t *testing.T, script, prefix string, require bool) (string, int) {
	t.Helper()

	cmd := exec.Command("bash", script, "check")
	cmd.Env = append(os.Environ(),
		"MEEPT_HOME="+prefix,
		"MEEPT_DEPS="+filepath.Join(prefix, "deps"),
		"LLAMA_SWAP_PREFIX="+filepath.Join(prefix, "deps", "llama-swap"),
	)
	if require {
		cmd.Env = append(cmd.Env, "LLAMA_SWAP_REQUIRE=1")
	} else {
		cmd.Env = append(cmd.Env, "LLAMA_SWAP_REQUIRE=")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running %s check: %v. output:\n%s", script, err, out)
		}
		return string(out), exitErr.ExitCode()
	}
	return string(out), 0
}

// fixtureBinaryWithBuild writes a fake llama-swap executable under the
// prefix. The script's resolution detail (bin/ vs build/bin layout) is its
// own concern; this fixture provides the canonical installed layout
// mirroring install-llama-cpp.sh's `$PREFIX/bin/<binary>`.
func fixtureBinaryWithBuild(t *testing.T, prefix, versionOut string) {
	t.Helper()
	binDir := filepath.Join(prefix, "deps", "llama-swap", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir prefix bin: %v", err)
	}
	bin := filepath.Join(binDir, "llama-swap")
	sh := "#!/bin/sh\ncat <<'EOF'\n" + versionOut + "\nEOF\n"
	if err := os.WriteFile(bin, []byte(sh), 0o755); err != nil {
		t.Fatalf("write fake llama-swap: %v", err)
	}
}

// llama-swap-1a: a fixture prefix WITH a llama-swap binary -> check mode
// prints an OK verdict and exits 0.
func TestDepsCheckOKWithBinary(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir()
	fixtureBinaryWithBuild(t, prefix, "llama-swap version 1.0.0 (build 100, commit abc1234)\n")

	out, code := runCheck(t, script, prefix, false)
	if code != 0 {
		t.Fatalf("check with binary present exited %d; want 0. output:\n%s", code, out)
	}
	if !strings.Contains(out, "OK") {
		t.Errorf("check with binary present printed no OK verdict. output:\n%s", out)
	}
}

// llama-swap-1b: no binary anywhere under the prefix -> MISSING verdict,
// exit 0 (advisory: absence alone must not fail `make deps`).
func TestDepsCheckMissingBinaryAdvisory(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir() // empty prefix, no binary

	out, code := runCheck(t, script, prefix, false)
	if code != 0 {
		t.Fatalf("check without binary and without REQUIRE exited %d; want 0. output:\n%s", code, out)
	}
	if !strings.Contains(out, "MISSING") {
		t.Errorf("check without binary printed no MISSING verdict. output:\n%s", out)
	}
}

// llama-swap-1c: LLAMA_SWAP_REQUIRE=1 + no binary -> non-zero exit (the
// REQUIRE env var name is pinned HERE, single source of truth; the
// Makefile and CI must use this exact name).
func TestDepsCheckRequireFailsHard(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir() // empty prefix, no binary

	out, code := runCheck(t, script, prefix, true)
	if code == 0 {
		t.Fatalf("check with LLAMA_SWAP_REQUIRE=1 and no binary exited 0; want non-zero. output:\n%s", out)
	}
}
