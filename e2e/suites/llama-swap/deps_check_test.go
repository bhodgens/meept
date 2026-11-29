//go:build e2e

// Package llamaswap covers llama-swap-1: the deps check/install script
// (scripts/install-llama-swap.sh) reports the right verdict and exit code
// for the install states the Makefile gate distinguishes: binary present
// and current, binary present but BELOW the floor, binary absent
// (advisory), and binary absent under REQUIRE (hard failure). The script is
// intentionally invoked against a FIXTURE prefix — this suite never
// downloads or builds anything.
package llamaswap

import (
	"fmt"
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

// currentRelease and oldRelease bracket the script's floor. The floor is
// passed to every fixture run explicitly, so these pins stay valid even if
// the production default changes: "current" is floor+1, "old" is floor-1.
const (
	depsFloor      = 277
	currentRelease = depsFloor + 1 // 278: above the floor
	oldRelease     = depsFloor - 1 // 276: below the floor
)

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

// runCheck runs the script's check mode against a fixture prefix with the
// pinned floor and returns combined stdout/stderr plus the exit code. Env
// is fully controlled: the real user's MEEPT_HOME can never leak into the
// verdict.
func runCheck(t *testing.T, script, prefix string, require bool) (string, int) {
	t.Helper()

	cmd := exec.Command("bash", script, "check")
	cmd.Env = append(os.Environ(),
		"MEEPT_HOME="+prefix,
		"MEEPT_DEPS="+filepath.Join(prefix, "deps"),
		"LLAMA_SWAP_PREFIX="+filepath.Join(prefix, "deps", "llama-swap"),
		fmt.Sprintf("LLAMA_SWAP_MIN_RELEASE=%d", depsFloor),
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
// prefix and pins the release number it reports. Fixtures deliberately emit
// the BARE-DIGIT shape ("version: 277 (...)") because that is the one token
// BOTH parser shapes accept: the committed bare-digits-only sed and the
// v-aware sed ([v^]*) that may land later. A v-prefixed token takes the
// UNKNOWN branch on the committed parser and would make the OK/OLD verdict
// assertions vacuous; the flag exists so a negative-control run can feed
// that unparseable shape without editing the committed fixtures.
func fixtureBinaryWithBuild(t *testing.T, prefix string, release int, vPrefix bool) {
	t.Helper()
	binDir := filepath.Join(prefix, "deps", "llama-swap", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir prefix bin: %v", err)
	}
	bin := filepath.Join(binDir, "llama-swap")
	token := fmt.Sprintf("%d", release)
	if vPrefix {
		token = "v" + token
	}
	// The script parses `bin --version`, so the fixture must answer there.
	sh := fmt.Sprintf("#!/bin/sh\nprintf 'version: %s (1112737), built at 2026-11-01T00:00:00Z\\n'\n", token)
	if err := os.WriteFile(bin, []byte(sh), 0o755); err != nil {
		t.Fatalf("write fake llama-swap: %v", err)
	}
}

// assertVerdict pins the EXACT verdict word at the start of a line. A
// plain strings.Contains(out, "OK") passes vacuously when the t.TempDir()
// path embeds the test name (e.g. TestDepsCheckOKWithBinary), so every
// verdict assertion here anchors on a line beginning with the verdict plus
// ": ". The matched text never includes the fixture binary path.
func assertVerdict(t *testing.T, out, want string) {
	t.Helper()
	prefix := want + ": "
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) || line == strings.TrimSuffix(prefix, " ") {
			return
		}
	}
	t.Errorf("check output has no %q verdict line. output:\n%s", want, out)
}

// assertNoVerdict guards the inverse: the OK fixture must not silently
// fall into the UNKNOWN branch, which would make the OK assertion vacuous.
func assertNoVerdict(t *testing.T, out, unwanted string) {
	t.Helper()
	prefix := unwanted + ": "
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			t.Errorf("check output unexpectedly contains a %q verdict. output:\n%s", unwanted, out)
			return
		}
	}
}

// llama-swap-1a: a fixture prefix WITH a current llama-swap binary -> OK
// verdict, exit 0. The fixture release is above the floor by construction
// and in the bare-digit shape the committed release parser reads.
func TestDepsCheckOKWithBinary(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir()
	fixtureBinaryWithBuild(t, prefix, currentRelease, false)

	out, code := runCheck(t, script, prefix, false)
	if code != 0 {
		t.Fatalf("check with binary present exited %d; want 0. output:\n%s", code, out)
	}
	assertVerdict(t, out, "OK")
	assertNoVerdict(t, out, "UNKNOWN")
	assertNoVerdict(t, out, "OLD")
}

// llama-swap-1a-OLD: a fixture BELOW the floor -> OLD verdict, exit 0 when
// REQUIRE is unset (advisory). Pinning the exact OLD word catches a script
// that misparses the release and silently reports OK/UNKNOWN. This fixture
// uses the bare-digit shape to cover the older upstream output format.
func TestDepsCheckOldBinaryAdvisory(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir()
	fixtureBinaryWithBuild(t, prefix, oldRelease, false)

	out, code := runCheck(t, script, prefix, false)
	if code != 0 {
		t.Fatalf("check with below-floor binary and no REQUIRE exited %d; want 0. output:\n%s", code, out)
	}
	assertVerdict(t, out, "OLD")
	assertNoVerdict(t, out, "OK")
	assertNoVerdict(t, out, "UNKNOWN")
}

// llama-swap-1a-REQUIRE+OLD: a fixture BELOW the floor with
// LLAMA_SWAP_REQUIRE=1 -> OLD verdict AND non-zero exit (hard failure).
func TestDepsCheckRequireOldFailsHard(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir()
	fixtureBinaryWithBuild(t, prefix, oldRelease, false)

	out, code := runCheck(t, script, prefix, true)
	if code == 0 {
		t.Fatalf("check with below-floor binary and LLAMA_SWAP_REQUIRE=1 exited 0; want non-zero. output:\n%s", out)
	}
	assertVerdict(t, out, "OLD")
	assertNoVerdict(t, out, "OK")
	assertNoVerdict(t, out, "UNKNOWN")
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
	assertVerdict(t, out, "MISSING")
}

// llama-swap-1c: LLAMA_SWAP_REQUIRE=1 + no binary -> MISSING verdict and
// non-zero exit (the REQUIRE env var name is pinned HERE, single source of
// truth; the Makefile and CI must use this exact name).
func TestDepsCheckRequireFailsHard(t *testing.T) {
	script := scriptPath(t)
	prefix := t.TempDir() // empty prefix, no binary

	out, code := runCheck(t, script, prefix, true)
	if code == 0 {
		t.Fatalf("check with LLAMA_SWAP_REQUIRE=1 and no binary exited 0; want non-zero. output:\n%s", out)
	}
	assertVerdict(t, out, "MISSING")
}
