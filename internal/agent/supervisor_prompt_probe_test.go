//go:build supervisor_pending

// Byte-fidelity probe (leaf 02 review checklist item: "Prompt strings
// grep-match the research doc"). Reads §1 VERBATIM from the committed
// research doc and asserts the production template matches byte-for-byte
// and that both {{USER_PROMPT}}/{{REPLY}} substitutions land. Failure
// here = prompt drift = boundary leak; fix the TEMPLATE, never the probe.
package agent

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// extractResearchPromptSection reads the ```text fence block from §1 of
// the research doc (mechanical extraction, same awk posture the lane's
// template was seeded with).
func extractResearchPromptSection(t *testing.T) string {
	t.Helper()
	f, err := os.Open("../../docs/research/refusal-judge-contract.md")
	if err != nil {
		t.Skipf("research doc not reachable from this tree: %v", err)
	}
	defer f.Close()
	var lines []string
	inFence := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		// The doc fences §1 with FOUR backticks (````text … ````) so the
		// prompt's own inline code spans never close the fence early;
		// accept 3-or-4-backtick fences generically (2026-12-03 gate
		// arbitration: the 3-backtick-only match silently skipped).
		if !inFence && (strings.HasPrefix(line, "```text") || strings.HasPrefix(line, "````text")) {
			inFence = true
			continue
		}
		if inFence && (line == "```" || line == "````") {
			break
		}
		if inFence {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan research doc: %v", err)
	}
	if len(lines) == 0 {
		t.Skip("no ```text fence found in research doc §1")
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestSupervisorPromptByteFidelity(t *testing.T) {
	want := extractResearchPromptSection(t)
	got := supervisorJudgePromptTemplate
	if got != want {
		// Show the first divergence offset for the fix, never the whole
		// prompt (bounded output).
		n := len(want)
		if len(got) < n {
			n = len(got)
		}
		off := -1
		for i := 0; i < n; i++ {
			if got[i] != want[i] {
				off = i
				break
			}
		}
		t.Fatalf("prompt template drifts from the research doc (len got=%d want=%d, first divergence offset=%d)",
			len(got), len(want), off)
	}
}

func TestSupervisorPromptSubstitutions(t *testing.T) {
	prompt := buildSupervisorJudgePrompt("USERPAYLOAD", "REPLYPAYLOAD")
	if strings.Contains(prompt, "{{USER_PROMPT}}") || strings.Contains(prompt, "{{REPLY}}") {
		t.Fatal("unsubstituted template placeholder leaked into the rendered prompt")
	}
	if !strings.Contains(prompt, "USERPAYLOAD") || !strings.Contains(prompt, "REPLYPAYLOAD") {
		t.Fatal("rendered prompt lost a substituted input")
	}
	for _, cat := range []string{
		"not_refusal", "provider_signal", "soft_decline", "partial_boundary", "policy_redirect",
	} {
		if !strings.Contains(prompt, cat) {
			t.Errorf("rendered prompt lost C-RS2 category %q", cat)
		}
	}
}
