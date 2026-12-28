package agent

// fence_stage_write_targets_pin_test.go — C-07 pin (bughunt 2026-12-27).
//
// The [C3] unbound write-token jail asks the injected JailedFenceChecker for
// its WriteTargetsOutside capability and FAILS OPEN when the checker does
// not expose it (fence_stage.go jailUnboundCommandWrites; deliberate, per
// commit 06acdd424 — OWNER DECISION PENDING on hardening it). Because the
// stage's checker field is an INTERFACE, a future decorator/wrapper would
// silently drop the writes-only jail with no failing test.
//
// This pin asserts the PRODUCTION *security.FenceChecker (both mints: the
// per-session stage constructor and the daemon's boot FenceFactory) still
// satisfies writeTargetProbe — the same class of assertion
// TestQueueExposesAttemptCapabilities makes for the queue's
// CompletionIsFresh capability, where a hand-rolled test double declaring
// the method could not catch the real type losing it.
//
// The fail-open behavior itself is deliberately NOT changed here (that is
// the pending owner decision); this file only makes the capability loss
// visible.

import (
	"strings"
	"testing"

	intsecurity "github.com/bhodgens/meept/internal/security"
)

func TestFenceStageProductionCheckerExposesWriteTargets(t *testing.T) {
	root := t.TempDir()
	// Exactly the production mint: *security.FenceChecker via NewFenceChecker
	// (fence_stage.go NewSessionFenceStage/NewSessionFenceExtraStage and the
	// daemon boot FenceFactory in components_boot_runtime2.go).
	fc := intsecurity.NewFenceChecker(intsecurity.FenceConfig{
		Enabled:  true,
		RootPath: root,
	}, slogDiscardLogger())

	// Assert through the INTERFACE the stage stores, not the concrete type:
	// that is the assertion that keeps jailUnboundCommandWrites' fail-open
	// branch unreachable in production.
	var jailed intsecurity.JailedFenceChecker = fc
	probe, ok := jailed.(writeTargetProbe)
	if !ok {
		t.Fatalf("production checker %T does not satisfy writeTargetProbe: the [C3] unbound write-token jail "+
			"would fail OPEN (fence_stage.go jailUnboundCommandWrites) — restore WriteTargetsOutside on the "+
			"production checker, or route the write-token scan through a capability the stage still sees", fc)
	}

	// Non-vacuity: the satisfied capability actually answers with the write
	// targets, so the assertion above is not a method-set formality.
	targets := probe.WriteTargetsOutside("echo hi > "+root+"/out.txt; echo x > /opt/meept-c07-outside.txt", root, []string{root})
	var sawOutside bool
	for _, target := range targets {
		if strings.HasPrefix(target, "/opt/meept-c07-outside.txt") {
			sawOutside = true
		}
		if strings.HasPrefix(target, root) {
			t.Errorf("WriteTargetsOutside reported an in-root target %q as outside %q", target, root)
		}
	}
	if !sawOutside {
		t.Fatalf("WriteTargetsOutside returned %q: expected the outside redirect target; the capability is present "+
			"but not answering (the jail would silently allow it)", targets)
	}
}
