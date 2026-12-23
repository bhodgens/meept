//go:build gate_pending

package agent

// 20261221-worktree-hygiene TEST-GATE 00T (C3 unbound writes-only jail).
// RED by design: the writes-only posture does not exist at HEAD —
// NewSessionFenceStage returns nil for an empty rootPath (fence_stage.go),
// so an unbound session never carries ANY jail stage, and
// jailedFenceStage/CheckPathJailed have no op=="write"-only branch. The
// symbols referenced below (newUnboundFenceStage or its equivalent seam and
// the posture it must produce) are undefined at HEAD, so compiling under
// `-tags gate_pending` fails on undefined symbols, never on syntax.
// Excluded behind gate_pending; the implementing leaf (02-scratch-policy/
// 04-jail-root-wiring T2) lifts the tag.
//
// Pinned contract [C3]: when jailRoot is empty AND extra roots exist, the
// stage jails ONLY op == "write"; read and exec pass through unchanged (the
// ordinary fence path — which, with no fence root, means allowed). Bound
// sessions (jailRoot non-empty) keep the shipped both-directions jail
// byte-identically. The branch lives in jailedFenceStage
// (internal/agent/fence_stage.go), NOT in internal/security — CheckPathJailed
// already treats jailRoot=="" + extras as a full jail, so the STAGE must
// decide.
//
// The seam this gate pins (04-jail-root-wiring T2's sanctioned surface) is
// the unbound stage constructor:
//
//	func newUnboundFenceStage(fc intsecurity.JailedFenceChecker, extraRoots []string) security.FenceStage
//
// minting a jailedFenceStage-shaped stage with jailRoot == "" and the given
// extra roots. Tests drive it through the FenceStage interface only.
//
// Both asymmetry directions are pinned:
//   - write outside every extra root -> denied (ErrOutsideSessionRoot),
//     even though the fence itself would allow it
//   - read of an outside-the-roots home file -> allowed (ordinary fence
//     path, no jail narrowing)

import (
	"path/filepath"
	"strings"
	"testing"

	intsecurity "github.com/bhodgens/meept/internal/security"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

// gateUnboundChecker builds a real FenceChecker whose rig root admits
// gateAdmitRoot (so anything under it passes the ordinary fence) and whose
// session root is empty — the unbound shape. Nothing in these tests may
// depend on internal/security gaining new branches: the posture under test
// is the STAGE's.
func gateUnboundChecker(t *testing.T, admitRoot string) *intsecurity.FenceChecker {
	t.Helper()
	return intsecurity.NewFenceChecker(intsecurity.FenceConfig{
		Enabled:   true,
		RootPath:  admitRoot,
		AllowRead: []string{"/usr", "/bin", "/sbin", "/etc"},
	}, nil)
}

// gateUnboundStage mints the unbound stage under test via
// newUnboundFenceStage with extra roots = the session scratch dir. The
// stage surfaces through the pkg/security FenceStage pipeline seam (the
// same interface jailedFenceStage is adapted through).
func gateUnboundStage(t *testing.T, admitRoot, scratch string) pkgsecurity.FenceStage {
	t.Helper()
	stage := newUnboundFenceStage(gateUnboundChecker(t, admitRoot), []string{scratch})
	if stage == nil {
		t.Fatalf("newUnboundFenceStage returned nil for an unbound session with extra roots")
	}
	return stage
}

// TestUnboundJailWriteDeniedOutsideRoots pins direction 1: given an unbound
// session (no worktree, no project jail root) with scratch roots armed;
// when CheckPath is called with op == "write" on a path outside every
// root; then it is DENIED with the jail error shape naming the session
// root — even though the rig fence would have admitted it.
func TestUnboundJailWriteDeniedOutsideRoots(t *testing.T) {
	admitRoot := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch", "gate-sess")
	stage := gateUnboundStage(t, admitRoot, scratch)

	outside := filepath.Join(admitRoot, "repo-file.txt") // inside the rig allowlist, outside the scratch roots
	err := stage.CheckPath(outside, "write")
	if err == nil {
		t.Fatalf("unbound write to %q: want denied (writes-only jail), got nil", outside)
	}
	if !strings.Contains(err.Error(), "outside the session worktree") {
		t.Errorf("write denial error %q does not carry the jail error shape (ErrOutsideSessionRoot text)", err.Error())
	}

	// Relative-path writes get the same posture (the tools pass repo-relative
	// tokens): resolved against the process cwd they land outside the roots.
	err = stage.CheckPath("relative-escape.txt", "write")
	if err == nil {
		t.Errorf("unbound relative write: want denied, got nil")
	}

	// exec is jailed too on the write direction's counterpart: CheckCommand
	// tokens resolving outside the roots are refused (H1 posture carried to
	// the unbound stage).
	if err := stage.CheckCommand("tee "+outside, admitRoot); err == nil {
		t.Errorf("unbound CheckCommand writing outside roots: want denied, got nil")
	}
}

// TestUnboundJailReadAllowedAnywhere pins direction 2 — the asymmetry's
// other half: given the same unbound stage; when CheckPath is called with
// op == "read" (and op == "exec") on paths OUTSIDE every scratch root; then
// they are ALLOWED — the ordinary fence path, no jail narrowing. A
// both-directions jail here (pre-fix posture) fails this test.
func TestUnboundJailReadAllowedAnywhere(t *testing.T) {
	admitRoot := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch", "gate-sess")
	stage := gateUnboundStage(t, admitRoot, scratch)

	// A file under the rig's admitted root, outside the scratch roots.
	repoFile := filepath.Join(admitRoot, "repo-file.txt")
	if err := stage.CheckPath(repoFile, "read"); err != nil {
		t.Errorf("unbound read of %q: want allowed (ordinary fence path), got %v", repoFile, err)
	}

	// A system path allowed only via AllowRead — must stay readable.
	if err := stage.CheckPath("/usr/share/dict/words", "read"); err != nil {
		t.Errorf("unbound AllowRead read: want allowed, got %v", err)
	}

	// exec on an admitted binary passes through the ordinary fence path too.
	if err := stage.CheckPath("/usr/bin/true", "exec"); err != nil {
		t.Errorf("unbound exec of %q: want allowed (exec is NOT jailed for unbound sessions), got %v", "/usr/bin/true", err)
	}
}

// TestUnboundJailWriteInsideScratchAllowed pins the admitting half: a write
// INSIDE an armed extra root (the session scratch dir) is allowed — the
// denial in direction 1 is about location, not the write op itself.
func TestUnboundJailWriteInsideScratchAllowed(t *testing.T) {
	admitRoot := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch", "gate-sess")
	stage := gateUnboundStage(t, admitRoot, scratch)

	inside := filepath.Join(scratch, "artifact.txt")
	if err := stage.CheckPath(inside, "write"); err != nil {
		t.Errorf("unbound write inside scratch %q: want allowed, got %v", inside, err)
	}
}

// TestBoundJailKeepsBothDirections pins the byte-identical bound posture:
// with a NON-empty jailRoot the stage jails in BOTH directions exactly as
// shipped — a read outside the roots is refused (this is what the unbound
// stage must NOT do). Guarding the C3 branch from leaking onto bound
// sessions.
func TestBoundJailKeepsBothDirections(t *testing.T) {
	admitRoot := t.TempDir()
	jailRoot := filepath.Join(t.TempDir(), "worktree")

	// Mint through the production factory with a bound root so the pinned
	// bound posture is exercised through the real wiring.
	stage := NewSessionFenceStage(jailRoot, []string{"/usr", "/bin", "/sbin", "/etc"}, false, "gate-sess", nil)
	if stage == nil {
		t.Fatalf("NewSessionFenceStage returned nil for a bound session")
	}

	outside := filepath.Join(admitRoot, "repo-file.txt")
	if err := stage.CheckPath(outside, "write"); err == nil {
		t.Errorf("bound write outside roots: want denied (shipped posture), got nil")
	}
	if err := stage.CheckPath(outside, "read"); err == nil {
		t.Errorf("bound read outside roots: want denied (shipped BOTH-directions jail), got nil")
	}
	if err := stage.CheckPath(filepath.Join(jailRoot, "f.txt"), "write"); err != nil {
		t.Errorf("bound write inside jail root: want allowed, got %v", err)
	}
}
