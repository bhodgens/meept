package agent

// Review deleg_dab1e423 task-2 findings 1 & 4 pins for the [C3] unbound
// writes-only jail arm (20261221-worktree-hygiene ruling 4).
//
// Finding 4 (MAJOR, singleton leak): ChatHandler.sessionLoop's unbound
// early-return used to mutate the SHARED singleton loop
// (h.loop.SetSecurityChecker(armed)) and never restore it. A later bound
// turn with sess.NoFence=true inherited the stale write-jail
// (composeLoopFence uses the armed checker as its base; a NoFence session
// mints no session stage, so injectSessionFenceStage returned the armed
// base unchanged), two concurrent unbound turns cross-applied each other's
// roots, and h.loop.security was read without the loop mutex. The fix
// builds a PER-TURN scoped loop carrying the armed checker; the singleton
// is left byte-identical. These pins prove the singleton's checker pointer
// never changes across an unbound→bound-NoFence turn sequence and that the
// unbound turn itself carries the armed checker.
//
// Finding 1 (BLOCKER, daemon-side) is pinned in internal/daemon
// (unbound_fence_base_checker_test.go): the base checker's root moved from
// the empty-by-default cfg.Daemon.DefaultWorkingDir (valid=false ⇒ every
// check returned "fence: misconfigured", refusing even sanctioned scratch
// writes) to the always-resolvable MeeptHome scratch data root, with the
// dead `if base == nil` replaced by a Valid() short-circuit.

import (
	"testing"

	"github.com/bhodgens/meept/internal/session"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
)

// unboundPinHandler builds a ChatHandler whose singleton carries a base
// checker, with a loop manager wired (sessionLoop's per-session path) and
// an unbound arm returning the given armed checker.
func unboundPinHandler(t *testing.T, armed *pkgsecurity.PermissionChecker) *ChatHandler {
	t.Helper()
	loop := NewAgentLoop("daemon-template", "",
		WithLoopLogger(silentLogger()),
		WithSecurityChecker(pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})),
	)
	if loop == nil {
		t.Fatalf("template loop construction failed")
	}
	h := NewChatHandler(loop, nil, nil, silentLogger())
	h.SetAgentLoopManager(NewManager(ManagerConfig{}))
	h.SetUnboundFenceArm(func(sessionID string) *pkgsecurity.PermissionChecker {
		return armed
	})
	return h
}

// TestSessionLoopUnboundTurnDoesNotMutateSingleton is the finding-4
// regression pin: an unbound turn followed by a bound NoFence turn must
// leave the bound turn's checker WITHOUT the unbound stage — pre-fix, the
// first call planted the armed checker on the SHARED singleton and the
// second turn composed from that stale base.
func TestSessionLoopUnboundTurnDoesNotMutateSingleton(t *testing.T) {
	armed := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})
	h := unboundPinHandler(t, armed)

	boundWd := t.TempDir() // the bound turn must resolve a working dir
	singletonBefore := h.loop.Security()

	// Turn 1: unbound (no session row → no working dir, NoFence=false).
	loop1 := h.sessionLoop("conv-unbound")
	if loop1 == nil {
		t.Fatalf("unbound turn resolved no loop")
	}
	if loop1.Security() != armed {
		t.Fatalf("unbound turn: want the armed checker on the turn's loop, got a different checker (or nil)")
	}
	if loop1 == h.loop {
		t.Errorf("unbound turn returned the singleton loop; want a per-turn scoped loop")
	}
	if got := h.loop.Security(); got != singletonBefore {
		t.Fatalf("singleton checker mutated by the unbound turn: want %p, got %p", singletonBefore, got)
	}

	// Turn 2: bound session with NoFence=true — the exact leak scenario.
	bound := &session.Session{ID: "sess-bound", ConversationID: "conv-bound", ProjectPath: boundWd, NoFence: true}
	h.SetSessionStore(unboundPinStore{sessions: map[string]*session.Session{"sess-bound": bound}})
	loop2 := h.sessionLoop("conv-bound")
	if loop2 == nil {
		t.Fatalf("bound turn resolved no loop")
	}
	if loop2.Security() == armed {
		t.Fatalf("bound NoFence turn inherited the unbound write-jail (the singleton leak this pin guards)")
	}
	if got := h.loop.Security(); got != singletonBefore {
		t.Fatalf("singleton checker mutated by the bound turn: want %p, got %p", singletonBefore, got)
	}
}

// TestSessionLoopUnboundTurnsGetIndependentScopes pins the concurrent-turn
// half of finding 4: two unbound turns whose arm returns different armed
// checkers (simulating different session roots) each get their OWN armed
// checker — pre-fix both mutated the one singleton and the second arm's
// checker won for both turns.
func TestSessionLoopUnboundTurnsGetIndependentScopes(t *testing.T) {
	armedA := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})
	armedB := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})
	// Both sessions are UNBOUND (no worktree, no project, no detection CWD)
	// but resolve distinct session rows — the concurrent-unbound-turn shape
	// finding 4 describes. (A session WITH a working dir never reaches the
	// unbound arm: it takes the manager path and is per-session fenced
	// there.)
	h := NewChatHandler(NewAgentLoop("daemon-template", "", WithLoopLogger(silentLogger()),
		WithSecurityChecker(pkgsecurity.NewPermissionChecker(pkgsecurity.Config{}))), nil, nil, silentLogger())
	h.SetAgentLoopManager(NewManager(ManagerConfig{}))
	h.SetSessionStore(unboundPinStore{sessions: map[string]*session.Session{
		"sess-a": {ID: "sess-a", ConversationID: "conv-a"},
		"sess-b": {ID: "sess-b", ConversationID: "conv-b"},
	}})
	h.SetUnboundFenceArm(func(sessionID string) *pkgsecurity.PermissionChecker {
		if sessionID == "sess-a" {
			return armedA
		}
		if sessionID == "sess-b" {
			return armedB
		}
		return nil
	})

	loopA := h.sessionLoop("conv-a")
	loopB := h.sessionLoop("conv-b")
	if loopA.Security() != armedA || loopB.Security() != armedB {
		t.Fatalf("unbound turns crossed armed checkers: A got %v, B got %v", loopA.Security() == armedA, loopB.Security() == armedB)
	}
	if loopA == loopB || loopA == h.loop || loopB == h.loop {
		t.Fatalf("unbound turns shared a loop with each other or the singleton")
	}
}

// TestSessionLoopNilArmLeavesLegacyPosture pins the nil-arm gate: with the
// seam nil (tests, non-daemon callers) or the closure declining (legacy
// unfenced posture), the unbound turn returns the singleton untouched.
func TestSessionLoopNilArmLeavesLegacyPosture(t *testing.T) {
	singleton := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})

	// nil seam.
	h := NewChatHandler(NewAgentLoop("daemon-template", "", WithLoopLogger(silentLogger()),
		WithSecurityChecker(singleton)), nil, nil, silentLogger())
	h.SetAgentLoopManager(NewManager(ManagerConfig{}))
	if loop := h.sessionLoop("conv-legacy"); loop != h.loop {
		t.Fatalf("nil seam: want the singleton loop, got a scoped loop")
	}
	if h.loop.Security() != singleton {
		t.Fatalf("nil seam: singleton checker changed")
	}

	// seam armed but the closure declines.
	h2 := unboundPinHandler(t, nil)
	before := h2.loop.Security()
	if loop := h2.sessionLoop("conv-declined"); loop != h2.loop {
		t.Fatalf("declining closure: want the singleton loop, got a scoped loop")
	}
	if h2.loop.Security() != before {
		t.Fatalf("declining closure: singleton checker changed")
	}
}

// TestUnboundArmedCheckerNilSafety pins the accessor gate: the armed
// checker is only minted when the seam AND the singleton's checker are
// non-nil, and the singleton read goes through Security() (the accessor
// that takes the lock) — pinned indirectly by the race detector running
// the same call concurrently with checker swaps.
func TestUnboundArmedCheckerNilSafety(t *testing.T) {
	armed := pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})

	// No loop checker: the arm must not even be consulted.
	h := NewChatHandler(NewAgentLoop("daemon-template", "", WithLoopLogger(silentLogger())), nil, nil, silentLogger())
	h.SetUnboundFenceArm(func(string) *pkgsecurity.PermissionChecker {
		t.Errorf("arm consulted while the singleton has no checker")
		return armed
	})
	if got := h.unboundArmedChecker("sess-x"); got != nil {
		t.Fatalf("unboundArmedChecker with a checker-less singleton: want nil, got %v", got)
	}

	// Loop checker present: the arm's result flows through.
	loop := NewAgentLoop("daemon-template", "", WithLoopLogger(silentLogger()),
		WithSecurityChecker(pkgsecurity.NewPermissionChecker(pkgsecurity.Config{})))
	h2 := NewChatHandler(loop, nil, nil, silentLogger())
	h2.SetUnboundFenceArm(func(string) *pkgsecurity.PermissionChecker { return armed })
	if got := h2.unboundArmedChecker("sess-x"); got != armed {
		t.Fatalf("unboundArmedChecker: want the armed checker, got nil")
	}

	// Nil seam.
	h2.SetUnboundFenceArm(nil)
	if got := h2.unboundArmedChecker("sess-x"); got != nil {
		t.Fatalf("nil seam: want nil, got %v", got)
	}
}

// unboundPinStore is the narrow SessionStoreReader double for the pins.
type unboundPinStore struct {
	sessions map[string]*session.Session
}

func (s unboundPinStore) lookup(pred func(*session.Session) bool) *session.Session {
	for _, sess := range s.sessions {
		if pred(sess) {
			return sess
		}
	}
	return nil
}

func (s unboundPinStore) Get(id string) *session.Session {
	return s.lookup(func(sess *session.Session) bool { return sess.ID == id })
}

func (s unboundPinStore) GetByConversationID(id string) *session.Session {
	return s.lookup(func(sess *session.Session) bool { return sess.ConversationID == id })
}
