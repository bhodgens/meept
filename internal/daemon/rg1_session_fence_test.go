package daemon

// rg1_session_fence_test.go — Owner ruling 1a (R2 / conversationID-as-
// sessionID): the per-turn employee clone's fence mint must key on the
// employee's SESSION id (the spill-keyed primary identity the fence seam
// names `sessionID` for), never the loop conversation id. On this lane the
// conversation id is the standing-employee chat session id
// (employee.EmployeeChatSessionID — ensureEmployeeChatSession Ensures the
// row under exactly that primary key, and Ensure sets
// ConversationID = id), so today the two coincide and a naive assertion
// cannot tell them apart (vacuous). These pins split the identity axes by
// construction: template loop id ≠ conversation id, and the mint's
// scratch-root namespace — the ONLY consumer of the fence seam's id —
// names the session, not the conversation.
//
// Both probes run the REAL employeeTurnClone fence arm (the production
// seam, not a re-implementation), so a regression in the arm itself or a
// revert to the conversation-scoped mint fails the pin.

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/pkg/security"
)

// r1aFenceMint mirrors the daemon's production mint shape but records the
// sessionID the clone's fence arm actually threads through
// ComposeSessionFence, so a pin can assert the fence-scope identity
// directly (the same recording pattern the wiring pin in
// rg1_fence_wiring_test.go uses for its chain assertions).
func r1aFenceMint(sessionID *string) func(string, bool, string) security.FenceStage {
	return func(rootPath string, noFence bool, sessionIDArg string) security.FenceStage {
		*sessionID = sessionIDArg
		return agent.NewSessionFenceExtraStage(rootPath, []string{"/usr", "/bin", "/sbin", "/etc"}, noFence, sessionIDArg, nil, slog.Default())
	}
}

// r1aSplitTemplate builds a live template loop whose id is deliberately
// distinct from the conversation id passed to employeeTurnClone — the
// identity split the ruling is about: the conversation id scopes the
// loop's conversation history (RunOnce); the session id scopes the fence
// mint. Kept alive by the returned close func, mirroring
// h4FencedTemplate's shape.
func r1aSplitTemplate(t *testing.T, dir string) *agent.AgentLoop {
	t.Helper()
	tpl := agent.NewAgentLoop("tpl-r1a-daemon-template", dir, agent.WithAgentID("worker"))
	if tpl == nil {
		t.Fatal("NewAgentLoop(template) returned nil")
	}
	tpl.SetSecurityChecker(security.NewPermissionChecker(security.Config{}))
	return tpl
}

// TestEmployeeTurnClone_FenceScopeIsSessionID — the clone's fence mint is
// invoked with the SESSION id (the employee's bound standing session),
// even when that id differs from the conversation id the loop runs on.
// Probe-proven non-vacuous: the same call with the seam deleted (nil
// fence) leaves mintSessionID empty, proving the recording actually rode
// the production arm.
func TestEmployeeTurnClone_FenceScopeIsSessionID(t *testing.T) {
	root := t.TempDir()
	template := r1aSplitTemplate(t, root)

	const conversationID = "conv-r1a-loop-identity" // the loop identity axis
	const sessionID = "sess-r1a-fence-scope"        // the fence-scope axis

	var minted string
	clone := employeeTurnClone(template, conversationID, "secretary", &employee.Constitution{}, r1aFenceMint(&minted), sessionID)
	if clone == nil {
		t.Fatal("employeeTurnClone returned nil for a live template")
	}
	defer clone.Close()

	if !clone.Security().FenceStageSet() {
		t.Fatal("clone carries no fence stage — fence arm regressed")
	}
	if minted != sessionID {
		t.Fatalf("fence mint keyed on %q, want SESSION id %q — the fence seam is conversation-scoped (R2 regression)", minted, sessionID)
	}
	if minted == conversationID {
		t.Fatal("vacuous pin: minted id equals the conversation id; the identity axes were not split")
	}
}

// TestEmployeeTurnClone_FenceScopeArmsSessionScratchUnderSessionID —
// consequence-level pin: the scratch root the fence stage arms is derived
// from the SESSION id under the MEEPT_HOME data root, never a
// conversation-named sibling. This is the consumer the fence seam's id
// actually feeds (sessionScratchRoot), so this is the property the ruling
// changes end to end.
func TestEmployeeTurnClone_FenceScopeArmsSessionScratchUnderSessionID(t *testing.T) {
	root := t.TempDir()
	template := r1aSplitTemplate(t, root)

	meeptHome := t.TempDir()
	t.Setenv(config.EnvMeeptHome, meeptHome)

	const conversationID = "conv-r1a-loop-identity"
	// The REAL standing-employee session id shape: what
	// ensureEmployeeChatSession Ensures and what the voice lane's
	// GetOrCreateWired fence composes with (sess.ID). Sanitized — it must
	// survive sessionScratchRoot's allow set ([A-Za-z0-9-_]).
	sessionID := employee.EmployeeChatSessionID("secretary-r1a")

	// Pre-create the session's scratch dir so the minted stage must point
	// INTO it for the write to pass: a conversation-scoped id would derive
	// a different scratch root and deny this write.
	scratch := filepath.Join(meeptHome, "scratch", sessionID)
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatalf("pre-create scratch root: %v", err)
	}

	clone := employeeTurnClone(template, conversationID, "secretary", &employee.Constitution{}, r1aFenceMint(&(&struct{ s string }{}).s), sessionID)
	if clone == nil {
		t.Fatal("employeeTurnClone returned nil for a live template")
	}
	defer clone.Close()

	checker := clone.Security()
	if !checker.FenceStageSet() {
		t.Fatal("clone carries no fence stage — fence arm regressed")
	}
	// The consequence: a write into the SESSION scratch root is admitted
	// (the mint named the session); a conversation-named sibling scratch
	// root is NOT (nothing minted it).
	if err := checker.CheckPathFence(filepath.Join(scratch, "w.txt"), "write"); err != nil {
		t.Fatalf("write into the SESSION scratch root denied — fence mint is not session-keyed: %v", err)
	}
	convScratch := filepath.Join(meeptHome, "scratch", conversationID)
	if err := checker.CheckPathFence(filepath.Join(convScratch, "w.txt"), "write"); err == nil {
		t.Fatal("write into a CONVERSATION-named scratch root allowed — the fence seam is conversation-scoped (R2 regression)")
	}
	// The jail itself still rides the template's working directory.
	outside := t.TempDir()
	if err := checker.CheckPathFence(filepath.Join(outside, "w.txt"), "write"); err == nil {
		t.Fatal("out-of-root write allowed — jail not armed")
	}
}
