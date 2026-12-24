//go:build e2e

// project-binding-03 [C6, 20261221-worktree-hygiene]: the per-install
// project scratch override REACHES THE LIVE JAIL over the real daemon.
//
// Chain under test: `project.scratch.set` (internal/rpc/project_scratch.go)
// stores the override column-side in the project store; the daemon's
// ScratchRootResolver (internal/agent/session_roots_resolver.go) folds it
// into the [C2] extra-root chain at the fence mint; the bound session's
// jailed fence stage admits writes inside it. A file_write to the override
// dir must succeed, and `project.get` must carry the override back on the
// out-of-band scratch_path field (ruling 3a: never inside the Project
// model, so no sync payload can pick it up).
//
// This row is a BOUND-session row by design: the override is repo scratch
// (root 4 of the chain), which only arms for a session whose working dir
// resolves to the project. The unbound writes-only posture is covered by
// tools-filesystem-08.
package projectbinding

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

func TestProjectScratchOverrideReachesJail(t *testing.T) {
	s := harness.Start(t,
		// The jail is the security.fence_enabled arm; the harness default
		// is false (see harnessFenceEnabled), so this row opts IN. Without
		// the fence there is no jail for the override to reach and the row
		// proves nothing.
		harness.WithConfigOverlay(map[string]any{"security.fence_enabled": true}),
	)

	// Register the project the fixture session will bind to.
	s.RegisterProject(t, "e2e-project")

	rpc := harness.DialRPC(t, s.SocketPath)
	list := rpc.CallResult("project.list", map[string]any{})
	projects, _ := list["projects"].([]any)
	if len(projects) == 0 {
		t.Fatalf("project.list returned no rows after RegisterProject: %v", list)
	}
	var projectID string
	for _, row := range projects {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if path, _ := m["local_path"].(string); filepath.Clean(path) == filepath.Clean(s.ProjectDir) {
			projectID, _ = m["id"].(string)
		}
	}
	if projectID == "" {
		t.Fatalf("registered project not found in project.list for %s: %v", s.ProjectDir, list)
	}

	// The override: a dedicated scratch dir OUTSIDE the project dir (so a
	// pass proves the override — not <projectPath>/.scratch — armed the
	// root) but INSIDE the sandbox Work tree, because the daemon-wide
	// allowed_paths glob is "<Work>/**" and a glob deny short-circuits
	// ahead of the fence stage. Inside Work the base rule admits the path
	// and the verdict provably comes from the jail's extra-root chain.
	override := filepath.Join(s.Work, "proj-scratch-override")
	if err := os.MkdirAll(override, 0o755); err != nil {
		t.Fatalf("mkdir override dir: %v", err)
	}

	set := rpc.CallResult("project.scratch.set", map[string]any{
		"project_id":   projectID,
		"scratch_path": override,
	})
	if setPath, _ := set["scratch_path"].(string); setPath != override {
		t.Fatalf("project.scratch.set echoed scratch_path=%q, want %q", setPath, override)
	}

	// project.get carries the override out-of-band (ruling 3a).
	get := rpc.CallResult("project.get", map[string]any{"id": projectID})
	if got, _ := get["scratch_path"].(string); got != override {
		t.Fatalf("project.get scratch_path=%q, want the stored override %q", got, override)
	}

	// Bind a session to the project and drive a REAL write into the
	// override dir through the jailed fence stage.
	sessionID := s.CreateSession(t, "pb-scratch", s.ProjectDir)

	target := filepath.Join(override, "override-artifact.txt")
	s.Fake.SetClassifierOutput(`{"intent":"code","confidence":0.95,"reasoning":"pinned code (scratch override row)"}`)
	s.Fake.SetPostToolText("Override probe complete.")
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "file_write",
		Arguments: `{"path":"` + target + `","content":"written via the scratch override","direct":true}`,
	})

	s.ChatTurn(t, sessionID, "Create the report file scratch-report.txt by writing its content with the file_write tool", 120*time.Second)

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("write into the scratch override dir did not land: %v\ntool results:\n%s\ndaemon log tail:\n%s",
			err, toolResultsJoinedPB(s.Fake), s.Daemon.LogTail())
	}
	if got := strings.TrimSpace(string(data)); got != "written via the scratch override" {
		t.Fatalf("override write content = %q, want %q", got, "written via the scratch override")
	}
	if res := strings.ToLower(toolResultsJoinedPB(s.Fake)); strings.Contains(res, "outside the session worktree") {
		t.Fatalf("the scratch override was NOT admitted by the jail (refusal surfaced): %s",
			toolResultsJoinedPB(s.Fake))
	}

	// Clear path coverage: an empty scratch_path clears, and project.get
	// reflects the cleared state.
	rpc.CallResult("project.scratch.set", map[string]any{
		"project_id":   projectID,
		"scratch_path": "",
	})
	getAfter := rpc.CallResult("project.get", map[string]any{"id": projectID})
	if got, _ := getAfter["scratch_path"].(string); got != "" {
		t.Fatalf("project.get scratch_path=%q after the clear, want empty", got)
	}
}
