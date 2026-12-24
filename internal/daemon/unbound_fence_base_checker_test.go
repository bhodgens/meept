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
	"path/filepath"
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
