package daemon

// Review deleg_dab1e423 task-2 finding 1 (BLOCKER) pin for the [C3]
// unbound writes-only jail: the SetUnboundFenceArm closure used to mint the
// base FenceChecker at cfg.Daemon.DefaultWorkingDir — EMPTY by default, so
// NewFenceChecker set valid=false and every check returned
// "fence: misconfigured": the unbound jail refused EVERYTHING, including
// sanctioned scratch writes. The mint now anchors at the MeeptHome scratch
// data root (<home>/scratch — always resolvable), and the dead
// `if base == nil` guard (NewFenceChecker never returns nil) became a
// Valid() short-circuit through unboundFenceBaseChecker.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// TestUnboundFenceBaseCheckerValidRoot pins the mint's happy path: a
// resolvable root produces a checker that reports Valid — the shape the
// production closure needs so the jail admits sanctioned scratch writes.
func TestUnboundFenceBaseCheckerValidRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scratch")
	base := unboundFenceBaseChecker(root, []string{"/usr", "/bin", "/sbin", "/etc"}, nil)
	if base == nil {
		t.Fatalf("unboundFenceBaseChecker(%q): want a valid checker, got nil", root)
	}
	if !base.Valid() {
		t.Fatalf("unboundFenceBaseChecker(%q): checker reports invalid", root)
	}
}

// TestUnboundFenceBaseCheckerEmptyRootFallsBack pins the finding-1
// short-circuit: the pre-fix mint root (empty DefaultWorkingDir) must yield
// nil — the caller then returns nil and the turn takes the legacy unfenced
// posture instead of a misconfigured jail that refuses everything.
func TestUnboundFenceBaseCheckerEmptyRootFallsBack(t *testing.T) {
	if base := unboundFenceBaseChecker("", nil, nil); base != nil {
		t.Fatalf("empty root: want nil (legacy posture), got a misconfigured checker")
	}
}

// TestUnboundFenceBaseCheckerMeeptHomeScratchResolvable pins the production
// root choice: MeeptHome()/scratch validates under the fence's own
// root-path rules in a normal environment, so the closure's mint can never
// reproduce the empty-root misconfiguration.
func TestUnboundFenceBaseCheckerMeeptHomeScratchResolvable(t *testing.T) {
	t.Setenv(config.EnvMeeptHome, t.TempDir())
	root := filepath.Join(config.MeeptHome(), "scratch")
	if strings.TrimSpace(root) == "" || !filepath.IsAbs(root) {
		t.Fatalf("MeeptHome scratch root %q is not an absolute path", root)
	}
	base := unboundFenceBaseChecker(root, nil, nil)
	if base == nil || !base.Valid() {
		t.Fatalf("production root %q failed to mint a valid checker (base=%v, valid=%v)", root, base != nil, base != nil && base.Valid())
	}
}

// TestUnboundFenceBootSiteMintsFromMeeptHome is the call-site pin the unit
// pins above cannot be: those pass the correct root THEMSELVES, so
// re-introducing the audited BLOCKER (minting the base at
// cfg.Daemon.DefaultWorkingDir — empty by default, NewFenceChecker sets
// valid=false, every check returns "fence: misconfigured") would leave them
// green. This reads the real boot site and asserts the SetUnboundFenceArm
// closure mints the base checker at MeeptHome()/scratch and never at
// DefaultWorkingDir. It is a source pin on purpose: the closure is inline at
// the wire site and has no runnable seam short of a full daemon boot.
func TestUnboundFenceBootSiteMintsFromMeeptHome(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed; cannot locate the boot site")
	}
	src, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "components_boot_runtime2.go"))
	if err != nil {
		t.Fatalf("read boot site: %v", err)
	}
	body := string(src)
	start := strings.Index(body, "c.ChatHandler.SetUnboundFenceArm(func(")
	if start < 0 {
		t.Fatalf("boot site: SetUnboundFenceArm closure not found — the unbound jail wiring moved; re-point this pin")
	}
	rest := body[start:]
	end := strings.Index(rest, "\n		})")
	if end < 0 {
		end = len(rest)
	}
	// Whitespace-insensitive so gofmt line wrapping can never false-RED.
	norm := strings.Join(strings.Fields(rest[:end]), "")
	if !strings.Contains(norm, `filepath.Join(config.MeeptHome(),"scratch")`) {
		t.Errorf("boot site: the unbound fence base is not minted at filepath.Join(config.MeeptHome(), \"scratch\"); the [C3] jail can silently revert to the empty-root misconfiguration")
	}
	if strings.Contains(norm, "DefaultWorkingDir") {
		t.Errorf("boot site: the unbound fence base references DefaultWorkingDir — empty by default, it mints an invalid checker and every check returns \"fence: misconfigured\" (audited BLOCKER)")
	}
	if !strings.Contains(norm, "unboundFenceBaseChecker(") {
		t.Errorf("boot site: the closure no longer mints through unboundFenceBaseChecker")
	}
}
