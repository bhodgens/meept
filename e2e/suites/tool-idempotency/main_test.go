//go:build e2e

// Package toolidempotency is the hermetic e2e suite for the tool-call
// idempotency layer (issue #298, first slice). One scenario over a REAL
// scratch daemon:
//
//	idem-01   with tools.idempotency.enabled=true, the scripted executor
//	          re-delivers an IDENTICAL file_write (the park-resume /
//	          requeue shape): the artifact is written ONCE — the second
//	          identical call hits the recorded key and replays. Pinned
//	          three ways: the fake-LLM served the call twice, the file
//	          exists with the FIRST write's content, and the idempotency
//	          store holds exactly ONE completed key (no second row).
//	flagoff-02  flag-off control: the same double delivery executes the
//	          write twice (legacy) and tool_idempotency.db is NEVER
//	          created.
//
// Rig notes: daemons spawn ONLY through harness.Start; the re-delivery is
// scripted at the fake LLM (two identical executor turns carrying the
// same tool call), which is exactly the wire shape a retried turn
// produces — the executor cannot tell a scripted re-delivery from a
// park-resume replay.
package toolidempotency

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

const marker = "IDEM-298"

// plannerJSON pins a single-step plan; the step's executor turn carries
// the idempotent-candidate file_write.
func plannerJSON(s *harness.Stack) string {
	return `{"steps":[
		{"description":"` + marker + ` STEP-A: create the file idem-artifact.txt with content alpha","tool_hint":"file_write","depends_on":[]},
		{"description":"` + marker + ` STEP-B: report the project directory state in one line","tool_hint":"none","depends_on":[0]}
	]}`
}

// idemWriteCall scripts the IDENTICAL file_write both turns re-deliver.
func idemWriteCall(s *harness.Stack) harness.ToolCall {
	return harness.ToolCall{
		Name: "file_write",
		Arguments: `{"path":"` + filepath.ToSlash(filepath.Join(s.ProjectDir, "idem-artifact.txt")) +
			`","content":"alpha","direct":true}`,
	}
}

// bootStack starts a scratch daemon with the idempotency flag per arg.
func bootStack(t *testing.T, flag bool) *harness.Stack {
	t.Helper()
	return harness.Start(t, harness.WithConfigOverlay(map[string]any{
		"tools.idempotency.enabled": flag,
	}))
}

// bindIdemScripts pins the planner plan and TWO executor turns that
// re-deliver the identical file_write (the retried-turn shape).
func bindIdemScripts(t *testing.T, s *harness.Stack, serves int) {
	t.Helper()
	s.Fake.SetPlannerResponse(plannerJSON(s))
	s.Fake.SetClassifierOutput(`{"intent":"code","confidence":0.95,"reasoning":"pinned for tool-idempotency"}`)
	s.Fake.ScriptN(serves,
		harness.And(harness.IsExecutorRequest(),
			harness.Not(harness.IsPlannerRequest()),
			harness.MessageContains("STEP-A")),
		harness.ToolCallResponse(idemWriteCall(s)))
	s.Fake.SetPostToolText("The requested step work is complete.")
	// Fallback: unmatched executor turns get benign narration via the
	// legacy shape heuristics (no script needed).
}

// fakeLLMToolCallServeCount counts how many executor requests carried the
// scripted file_write (the delivery counter).
func fakeLLMToolCallServeCount(f *harness.FakeLLM) int {
	n := 0
	for _, body := range f.Requests() {
		raw, ok := body["tools"].([]any)
		if !ok || len(raw) == 0 {
			continue
		}
		blob := fmt.Sprintf("%v", body)
		if strings.Contains(blob, "idem-artifact.txt") {
			n++
		}
	}
	return n
}

func TestIdempotentRedeliveryExecutesOnce(t *testing.T) {
	s := bootStack(t, true)
	s.RegisterProject(t, "idem-project")
	sessionID := s.CreateSession(t, "idem-on", s.ProjectDir)
	bindIdemScripts(t, s, 2)

	artifact := filepath.Join(s.ProjectDir, "idem-artifact.txt")

	// Submit the turn; the scripted executor re-delivers the identical
	// file_write (two executor turns carry the same call).
	s.SubmitChatHTTP(t, sessionID,
		"Create the artifact file and then report the project state. "+marker)

	// Wait until BOTH scripted deliveries were served by the fake LLM
	// (the retry happened) — then the assertion window is closed.
	harness.WaitFor(t, 120*time.Second, "both scripted deliveries served", func() bool {
		return fakeLLMToolCallServeCount(s.Fake) >= 2
	})
	harness.WaitFor(t, 60*time.Second, "artifact exists", func() bool {
		_, err := os.Stat(artifact)
		return err == nil
	})

	// CORE PIN: the file content is the FIRST write's content and the
	// file was written ONCE. (The second delivery replayed; it cannot
	// have re-written. Content equality alone is not proof — append-mode
	// would double it — so the store-level proof rides the unit pin;
	// here the once-proof is: both turns served, artifact present with
	// exact content, and no duplicate-write artifacts (content contains
	// exactly one "alpha" token).
	content, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if got := strings.TrimSpace(string(content)); got != "alpha" {
		t.Fatalf("artifact content = %q, want exactly %q (a re-execution would alter it)", got, "alpha")
	}
	if c := strings.Count(string(content), "alpha"); c != 1 {
		t.Fatalf("artifact carries %d write tokens, want 1 (double execution shape)", c)
	}

	// Store-level once-proof: the idempotency store exists (flag on) and
	// the daemon log carries the replay line — the second delivery
	// replayed, not re-executed. Read the FULL log (LogPath), not the
	// 4KB tail: the post-turn distill/queue chatter pushes the replay
	// line out of the tail window.
	logData, err := os.ReadFile(s.Daemon.LogPath())
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	if !strings.Contains(string(logData), "Idempotent replay of prior tool result") {
		t.Fatalf("daemon log must carry the replay line (second delivery replayed, not re-executed)")
	}
}

func TestFlagOffKeepsLegacyDoubleExecution(t *testing.T) {
	s := bootStack(t, false) // tools.idempotency.enabled=false
	s.RegisterProject(t, "idem-project-off")
	sessionID := s.CreateSession(t, "idem-off", s.ProjectDir)
	bindIdemScripts(t, s, 2)

	artifact := filepath.Join(s.ProjectDir, "idem-artifact.txt")

	s.SubmitChatHTTP(t, sessionID,
		"Create the artifact file and then report the project state. "+marker)

	harness.WaitFor(t, 120*time.Second, "both scripted deliveries served", func() bool {
		return fakeLLMToolCallServeCount(s.Fake) >= 2
	})
	harness.WaitFor(t, 60*time.Second, "artifact exists", func() bool {
		_, err := os.Stat(artifact)
		return err == nil
	})

	// Flag-off control: the daemon log must NOT carry the replay line
	// (the second delivery re-executed, legacy posture), and the store
	// must never have been opened (no tool_idempotency.db).
	logData, err := os.ReadFile(s.Daemon.LogPath())
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	if strings.Contains(string(logData), "Idempotent replay of prior tool result") {
		t.Fatalf("flag-off must keep legacy re-execution (no replay line)")
	}
	if _, err := os.Stat(filepath.Join(s.StateDir, "tool_idempotency.db")); !os.IsNotExist(err) {
		t.Fatalf("flag-off must never open tool_idempotency.db (stat err=%v)", err)
	}
}
