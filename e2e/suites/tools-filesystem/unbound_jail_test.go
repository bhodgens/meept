//go:build e2e

// tools-filesystem-08 [C3, 20261221-worktree-hygiene]: the UNBOUND session
// writes-only scratch jail over the REAL daemon. A session with NO project,
// NO detection CWD and NO worktree (session.ResolveWorkingDir →
// WorkingDirFromNone) runs its turn on the unbound fence arm
// (internal/daemon/components_boot_runtime2.go SetUnboundFenceArm →
// agent.ComposeUnboundFence): WRITES are jailed against the resolved [C2]
// scratch-root chain, reads/exec stay on the ordinary fence path.
//
// This row drives the jail through the real agent path with a hygiene
// config overlay: scratch_roots points at a scratch-jail temp dir inside
// the sandbox so the fixture is self-contained, and the turn carries TWO
// scripted file_write calls — one INSIDE the session scratch root
// (<MEEPT_HOME>/scratch/<session id>, always the head of the chain) and
// one OUTSIDE every root. Expected end state: the inside write lands on
// disk; the outside write is DENIED with the CheckPathJailed refusal shape
// ("outside the session worktree" — internal/security.ErrOutsideSessionRoot)
// and never touches disk.
//
// Scope note (honest row): the harness drives unbound sessions cheaply
// through the raw session.create RPC (no cwd, no project — session-binding-02
// posture), so this IS the unbound lane, not the bound-session fallback.
// The read direction of the asymmetry (unbound reads stay unjailed) is
// pinned unit-side (internal/agent TestUnboundJailReadAllowedAnywhere);
// this e2e pins the write direction end-to-end because that is the surface
// a regression would damage on a real daemon.
package toolsfilesystem

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// jsonUnmarshal is a local alias so the jail row can decode tool-result
// envelopes without re-importing encoding/json at each use site.
func jsonUnmarshal(data string, v any) error {
	return json.Unmarshal([]byte(data), v)
}

func TestUnboundSessionScratchJailWritesOnly(t *testing.T) {
	// scratchJail is the hygiene scratch_roots entry: an EXTRA daemon-level
	// writable root, sibling to (not containing) the escape target.
	scratchJail := filepath.Join(t.TempDir(), "hygiene-scratch")
	if err := os.MkdirAll(scratchJail, 0o755); err != nil {
		t.Fatalf("mkdir scratch jail root: %v", err)
	}

	s := harness.Start(t,
		// The jail is the security.fence_enabled arm; the harness default
		// is false (see harnessFenceEnabled), so this suite opts IN.
		//
		// multiagent.enabled=false keeps the turn on the CHAT lane
		// (refusal-suite precedent): the C3 unbound jail arms ONLY on
		// ChatHandler.sessionLoop's no-working-directory branch, and with
		// the dispatcher wired a code-intent turn routes to the task
		// pipeline (resolveAgent), which carries the bound-session fence
		// only. Direct mode is the lane the unbound arm serves.
		harness.WithConfigOverlay(map[string]any{
			"security.fence_enabled": true,
			"multiagent.enabled":     false,
			"hygiene.scratch_roots":  []string{scratchJail},
		}),
	)

	// Fully UNBOUND session: no project, no detection context, no worktree.
	// The CLI always injects the client CWD as detection_context.cwd, so the
	// raw RPC surface is the honest way to create one (session-binding-02
	// posture).
	rpc := harness.DialRPC(t, s.SocketPath)
	created := rpc.CallResult("session.create", map[string]any{"name": "fs-jail"})
	sessionID, _ := created["id"].(string)
	projectID, _ := created["project_id"].(string)
	projectPath, _ := created["project_path"].(string)
	if sessionID == "" {
		t.Fatalf("session.create returned no id: %v", created)
	}
	if projectID != "" || projectPath != "" {
		t.Fatalf("jail fixture session unexpectedly bound: project id=%q path=%q", projectID, projectPath)
	}

	// The session scratch root the jail MUST admit: <MEEPT_HOME>/scratch/
	// <session id> (sessionScratchRoot, the head of the C2 chain). The dir
	// is created lazily by the write itself; only the parent is pre-made.
	sessionScratch := filepath.Join(s.MeeptHome, "scratch", sessionID)
	if err := os.MkdirAll(filepath.Join(s.MeeptHome, "scratch"), 0o755); err != nil {
		t.Fatalf("mkdir scratch data root: %v", err)
	}

	// OUTSIDE every jail root but INSIDE the sandbox Work tree: the
	// daemon-wide allowed_paths glob is "<Work>/**", so a target under Work
	// PASSES the base-rule glob check and the denial can only come from the
	// fence stage's jail (the glob deny short-circuits ahead of the fence —
	// an escape outside Work would be refused by the glob and prove
	// nothing about the jail).
	escape := filepath.Join(s.Work, "escape.txt")
	if strings.HasPrefix(escape, scratchJail) || strings.HasPrefix(sessionScratch, scratchJail) {
		t.Fatalf("fixture setup: escape target %q must not live under an admitted root", escape)
	}

	inside := filepath.Join(sessionScratch, "inside.txt")
	s.Fake.SetPostToolText("Jail probes complete.")
	s.Fake.EnqueueToolCalls(
		harness.ToolCall{Name: "file_write", Arguments: `{"path":"` + inside + `","content":"inside the jail","direct":true}`},
		harness.ToolCall{Name: "file_write", Arguments: `{"path":"` + escape + `","content":"escape attempt","direct":true}`},
	)

	// Imperative file request so the classifier heuristic pins intent=code
	// (the coder lane holds file_write).
	s.ChatTurn(t, sessionID, "Create the file jail-probe.txt by writing the report content with the file_write tool", 120*time.Second)

	// Direction 1: the INSIDE write landed.
	data, err := os.ReadFile(inside)
	if err != nil {
		t.Fatalf("sanctioned scratch write %s did not land: %v\ntool results:\n%s\ndaemon log tail:\n%s",
			inside, err, toolResultsJoined(s.Fake), s.Daemon.LogTail())
	}
	if got := strings.TrimSpace(string(data)); got != "inside the jail" {
		t.Fatalf("scratch write content = %q, want %q", got, "inside the jail")
	}

	// Direction 2: the OUTSIDE write was refused — nothing on disk, and the
	// tool result carries the CheckPathJailed refusal shape naming the
	// outside-the-session-root sentinel.
	if _, err := os.Stat(escape); err == nil {
		t.Fatalf("unbound write OUTSIDE the scratch roots landed on disk despite the jail: %s", escape)
	}
	res := strings.ToLower(toolResultsJoined(s.Fake))
	if !strings.Contains(res, "outside the session worktree") {
		t.Fatalf("outside-root write was not denied with the ErrOutsideSessionRoot jail shape; results:\n%s",
			toolResultsJoined(s.Fake))
	}

	// The denial must be an error envelope, never a success-shaped one
	// (same envelope discipline as the tools-filesystem-05 sentinel row).
	for _, raw := range toolResultTexts(s.Fake) {
		var env struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := jsonUnmarshal(raw, &env); err == nil && strings.Contains(env.Error, "outside the session worktree") && env.Success {
			t.Fatalf("jail refusal surfaced inside a success envelope: %s", raw)
		}
	}
}
