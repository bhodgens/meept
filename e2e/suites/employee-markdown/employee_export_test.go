//go:build e2e

// Suite employee-markdown (export half): `meept agents export <id> <path>`
// writes an EMPLOYEE.md for a hired employee, and that exported file
// re-imports through `agents create` into an equal employee.
//
// This is a RED gate alongside employee_markdown_test.go: the agents export
// CLI (cmd/meept/agents_export.go) and employeemd.Render do not exist yet, so
// both tests fail RED today for the missing-implementation reason (unknown
// command / file not written) — never because of a rigging/assertion bug.
//
// Assertions read state back through the LIVE daemon surfaces only: the CLI
// (agents create/list/export) and the RPC socket (agents.get). No
// implementation code is exercised or imported.
package employee_markdown

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// companionPromptFixture is the body of fixtures/companion.md — the export
// must surface it as markdown body text, and the re-imported clone must
// carry the same prompt.
const companionPromptFixture = "You are Companion. Speak for the ear, short sentences, plain words."

// exportToFrontmatter runs `agents export companion <path>` and returns the
// written file's contents. With ignoreError=false the harness fails the test
// verbatim on the CLI error, so the RED run surfaces the missing-command
// reason directly.
func exportToFrontmatter(t testing.TB, s *harness.Stack, id string) (path string, contents string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), id+".md")
	s.RunCLI(t, 60*time.Second, false, "agents", "export", id, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("agents export did not write %s: %v", path, err)
	}
	return path, string(data)
}

// constitutionPart digs constitution.<key> (or constitution.constraints.<key>)
// out of an agents.get result map.
func constitutionField(t testing.TB, got map[string]any, key string) string {
	t.Helper()
	constitution, ok := got["constitution"].(map[string]any)
	if !ok {
		t.Fatalf("agents.get result has no constitution block: %v", got)
	}
	if constraints, ok := constitution["constraints"].(map[string]any); ok {
		if v, ok := constraints[key]; ok {
			s, _ := v.(string)
			return s
		}
	}
	return strOf(constitution, key)
}

// TestExportHiredEmployeeMarkdown (employee-markdown-05): `agents export
// companion <tmp.md>` on an employee hired from fixtures/companion.md writes
// an EMPLOYEE.md whose frontmatter carries id, purpose, autonomy_tier,
// risk_ceiling and whose body carries the fixture prompt text. Fails RED
// today because the export subcommand does not exist.
func TestExportHiredEmployeeMarkdown(t *testing.T) {
	s := harness.Start(t)
	createFromMarkdown(t, s)

	out, _ := s.RunCLI(t, 30*time.Second, false, "agents", "list")
	if !strings.Contains(out, "companion") {
		t.Fatalf("agents list does not contain the newcomer employee 'companion':\n%s", out)
	}

	_, contents := exportToFrontmatter(t, s, "companion")
	for _, want := range []string{
		"id: companion",
		"purpose: " + companionPurpose,
		"tier_2_propose",
		"risk_ceiling: low",
		companionPromptFixture,
	} {
		if !strings.Contains(contents, want) {
			t.Fatalf("exported EMPLOYEE.md does not contain %q; full contents:\n%s", want, contents)
		}
	}
}

// TestExportImportRoundTrip (employee-markdown-06): the exported .md
// re-imports through `agents create` into an equal employee. The clone file
// is the export with ONLY the frontmatter id line rewritten
// (`id: companion` -> `id: companion-clone`, line-anchored so substring
// matches elsewhere cannot be hit); agents.get of both ids must then agree on
// constitution purpose, autonomy_tier, constraints.risk_ceiling, and the
// prompt body.
func TestExportImportRoundTrip(t *testing.T) {
	s := harness.Start(t)
	createFromMarkdown(t, s)

	exportPath, contents := exportToFrontmatter(t, s, "companion")

	// Line-anchored id rewrite: replace the exact frontmatter line only.
	lines := strings.Split(contents, "\n")
	rewrote := false
	for i, line := range lines {
		if line == "id: companion" && !rewrote {
			lines[i] = "id: companion-clone"
			rewrote = true
		}
	}
	if !rewrote {
		t.Fatalf("exported file %s has no exact 'id: companion' line to rewrite; contents:\n%s", exportPath, contents)
	}
	clonePath := filepath.Join(t.TempDir(), "companion_clone.md")
	if err := os.WriteFile(clonePath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatalf("write clone file: %v", err)
	}

	s.RunCLI(t, 60*time.Second, false, "agents", "create", clonePath)

	orig := getEmployee(t, s, "companion")
	clone := getEmployee(t, s, "companion-clone")

	for _, key := range []string{"purpose", "autonomy_tier", "risk_ceiling"} {
		a, b := constitutionField(t, orig, key), constitutionField(t, clone, key)
		if a != b || a == "" {
			t.Fatalf("constitution field %q: original=%q clone=%q (want equal, non-empty)", key, a, b)
		}
	}
	// Pinned values from the fixture, so equality alone cannot pass on two
	// empty fields.
	if got := constitutionField(t, clone, "purpose"); got != companionPurpose {
		t.Fatalf("clone constitution.purpose = %q, want %q", got, companionPurpose)
	}
	if got := constitutionField(t, clone, "autonomy_tier"); got != "tier_2_propose" {
		t.Fatalf("clone constitution.autonomy_tier = %q, want tier_2_propose", got)
	}
	if got := constitutionField(t, clone, "risk_ceiling"); got != "low" {
		t.Fatalf("clone constitution.constraints.risk_ceiling = %q, want low", got)
	}

	origPrompt, clonePrompt := strOf(orig, "prompt"), strOf(clone, "prompt")
	if origPrompt != clonePrompt {
		t.Fatalf("prompt mismatch after round-trip: original=%q clone=%q", origPrompt, clonePrompt)
	}
	if !strings.Contains(clonePrompt, companionPromptFixture) {
		t.Fatalf("clone prompt %q does not carry the fixture prompt text %q", clonePrompt, companionPromptFixture)
	}
}
