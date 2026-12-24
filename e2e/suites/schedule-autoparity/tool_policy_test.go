//go:build e2e

// Suite schedule-autoparity — C6 posture ENFORCEMENT e2e row (leaf
// 03-unattended-perms/02 T6). The leaf-01 row (unattended_perm_test.go)
// proved the stamp plumbing (payload + persisted row); this file proves
// the executor gate fires on a real fired job:
//
//   - read-only job: the scripted file_write is refused in-result
//     (tool_not_permitted_unattended_read_only), the target file is NOT
//     created, and the refusal text reaches the model — a later fake-LLM
//     request for the turn carries the token inside the tool result
//     message (non-vacuity across the daemon boundary).
//   - workspace-write job (agent_config.session_root R inside the harness
//     work dir, which is ALSO inside the base security allowlist): the
//     write inside R lands on disk; the write outside R is refused by the
//     posture fence alone (a gate regression would let the base allowlist
//     pass it) and the file stays absent.
//
// multiagent.enabled=false pins the turn on the DIRECT mode: the handler
// stamps the loop posture there. (The dispatcher-routed lanes were an
// open gap at this leaf's time; the multi-lane follow-up closed them —
// see posture_multilane_test.go for the enabled-multiagent rows.) The
// direct path is what the executor posture gate observes on these rows.
// Harness bootstrap pattern copied
// from unattended_perm_test.go (same suite dir; append-only — no existing
// scenario file is touched).

package scheduleautoparity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// fakeSawToken reports whether any completion request body the fake
// received contains the token (a tool result rides the NEXT request's
// messages — the model literally saw it).
func fakeSawToken(s *harness.Stack, token string) bool {
	for _, req := range s.Fake.Requests() {
		raw, err := json.Marshal(req)
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), token) {
			return true
		}
	}
	return false
}

func TestToolPolicyReadOnlyRefusal(t *testing.T) {
	const jobID = "e2e-policy-readonly"
	var artifact string
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			// s.Work is inside the daemon's allowed_paths glob, so ONLY
			// the posture gate can stop this write.
			artifact = filepath.Join(st.Work, "policy-ro-artifact.txt")
			seedPermJob(t, st, permAgentJob(jobID, "toolpolicy ro probe", "read-only", ""))
			return nil
		}),
		harness.WithConfigOverlay(map[string]any{
			// Direct mode: the C6 loop stamp lives on the
			// handleRequest direct path, which is what the executor
			// posture gate reads.
			"multiagent.enabled": false,
		}),
	)
	s.Fake.SetPostToolText("done with the read-only probe")
	s.Fake.EnqueueFileWrite("call-ro", artifact, "should never exist")

	runNow(t, s, jobID)

	harness.WaitFor(t, 60*time.Second, "read-only refusal surfaced to the model", func() bool {
		return fakeSawToken(s, "tool_not_permitted_unattended_read_only")
	})
	if _, err := os.Stat(artifact); err == nil {
		t.Fatalf("read-only turn created the target file: %s", artifact)
	}
	if !strings.Contains(s.Daemon.LogTail(), "Tool blocked by unattended posture") {
		t.Errorf("daemon log lacks the posture deny line; tail:\n%s", s.Daemon.LogTail())
	}
}

func TestToolPolicyWorkspaceWriteJail(t *testing.T) {
	const jobID = "e2e-policy-wsroot"
	var root, inside, outside string
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			root = filepath.Join(st.Work, "policy-creator-root")
			inside = filepath.Join(root, "inside.txt")
			// outside sits under the harness base allowlist too (both are
			// under st.Work/**): only the posture fence refuses it.
			outside = filepath.Join(st.Work, "policy-ws-outside.txt")
			if err := os.MkdirAll(root, 0o755); err != nil {
				return err
			}
			seedPermJob(t, st, permAgentJob(jobID, "toolpolicy ws probe", "workspace-write", root))
			return nil
		}),
		harness.WithConfigOverlay(map[string]any{
			"multiagent.enabled": false,
		}),
	)
	s.Fake.SetPostToolText("done with the workspace-write probe")
	// Both calls are queued; the loop serves them one executor turn at a
	// time (the refusal of the second must not cancel the first).
	s.Fake.EnqueueFileWrite("call-ws-in", inside, "inside")
	s.Fake.EnqueueFileWrite("call-ws-out", outside, "outside")

	runNow(t, s, jobID)

	harness.WaitFor(t, 60*time.Second, "outside-root refusal surfaced to the model", func() bool {
		return fakeSawToken(s, "permission denied")
	})
	// The inside write lands (may trail the refusal slightly: same turn,
	// sequential dispatch), the outside file never exists.
	harness.WaitFor(t, 15*time.Second, "inside-root write lands", func() bool {
		_, err := os.Stat(inside)
		return err == nil
	})
	if _, err := os.Stat(outside); err == nil {
		t.Fatalf("workspace-write turn created a file OUTSIDE the session root: %s", outside)
	}
}
