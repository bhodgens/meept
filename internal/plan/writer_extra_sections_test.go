package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUpdatePlanStatus_PreservesExtraSections pins the issue #331 fix:
// UpdatePlanStatus rewrites the plan file via parse → write, and third-party
// `##` sections written concurrently (the n8n promotion engine's
// `## Preview` / `## Promotion failed` blocks) must survive the re-render
// verbatim — including nested `###` headings and fenced code containing
// `##`-looking lines. Before the fix, WritePlanFromParsed silently dropped
// every unknown section, erasing the disclosure blocks the promotion
// package carefully appends with surgical rewrites.
func TestUpdatePlanStatus_PreservesExtraSections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "promo-plan-331.md")

	// Baseline plan with known sections only.
	p := NewPlan("Promote workflow: nightly digest", "d", "", path, "")
	phases := []ParsedPhase{
		{
			Name:     "Publish",
			Sequence: 1,
			State:    PhasePending,
			Steps: []ParsedStep{
				{Number: 1, Description: "create workflow", State: StepStatusPending},
			},
		},
	}
	if err := WritePlanMarkdown(path, p, phases); err != nil {
		t.Fatalf("WritePlanMarkdown: %v", err)
	}

	// A third-party `## Preview` block with nested ###, a fenced code block
	// containing a `##`-looking line, and a trailing `## Promotion failed`
	// block with an empty-body neighbour check below.
	const previewBlock = `## Preview

**Promotion preview** for proposal evo-promote-nightly-000001.

### Diff summary
- 1 node added
- trigger: schedule

` + "```" + `javascript
// fenced code containing a bare heading-looking line:
## NotARealHeading
const wf = new Workflow({ name: "nightly" });
` + "```" + `

Payload excerpt follows.

## Promotion failed

error: n8n returned 502 on CreateFromCode
detail: retry scheduled
`
	base, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	stamped := string(base) + previewBlock
	if err := os.WriteFile(path, []byte(stamped), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}

	// The status update Synthesize performs after approval — the exact
	// re-render that used to erase the custom sections.
	if err := UpdatePlanStatus(path, StateExecuting, nil); err != nil {
		t.Fatalf("UpdatePlanStatus: %v", err)
	}

	// 1. The custom sections must be present verbatim in the file bytes.
	after, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), previewBlock) {
		t.Errorf("round-trip mangled or dropped the third-party sections\nfile:\n%s", after)
	}
	if !strings.Contains(string(after), "status: executing") {
		t.Errorf("status update lost\nfile:\n%s", after)
	}

	// 2. The production parser must surface both sections on the model.
	parsed, err := ParsePlan(path)
	if err != nil {
		t.Fatalf("ParsePlan: %v", err)
	}
	if len(parsed.ExtraSections) != 2 {
		t.Fatalf("ExtraSections count = %d, want 2: %+v", len(parsed.ExtraSections), parsed.ExtraSections)
	}
	if got, want := parsed.ExtraSections[0].Name, "Preview"; got != want {
		t.Errorf("ExtraSections[0].Name = %q, want %q", got, want)
	}
	if got, want := parsed.ExtraSections[1].Name, "Promotion failed"; got != want {
		t.Errorf("ExtraSections[1].Name = %q, want %q", got, want)
	}
	// Nested ### and the fenced block survive intact inside the body.
	if !strings.Contains(parsed.ExtraSections[0].Body, "### Diff summary") {
		t.Errorf("nested ### lost from Preview body:\n%s", parsed.ExtraSections[0].Body)
	}
	if !strings.Contains(parsed.ExtraSections[0].Body, "## NotARealHeading") {
		t.Errorf("fenced ##-looking line lost (section split mid-fence?):\n%s", parsed.ExtraSections[0].Body)
	}
	if !strings.Contains(parsed.ExtraSections[1].Body, "error: n8n returned 502") {
		t.Errorf("Promotion failed body lost:\n%s", parsed.ExtraSections[1].Body)
	}

	// 3. Idempotence: a second re-render must produce byte-identical
	// output (no blank-line drift across repeated round-trips).
	first := string(after)
	if err := UpdatePlanStatus(path, StateCompleted, nil); err != nil {
		t.Fatalf("second UpdatePlanStatus: %v", err)
	}
	second, err := ParsePlan(path)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if len(second.ExtraSections) != 2 {
		t.Fatalf("sections lost on second round-trip: %+v", second.ExtraSections)
	}
	again, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	// Only the status line differs between the two renders.
	if !strings.Contains(string(again), previewBlock) {
		t.Errorf("sections not stable across repeated re-renders\nfile:\n%s", again)
	}
	if strings.Count(string(again), "\n\n\n\n") > strings.Count(first, "\n\n\n\n") {
		t.Errorf("blank-line drift between round-trips\nfirst:\n%s\nagain:\n%s", first, again)
	}
}

// TestParsePlanContent_ExtraSectionsOrdering verifies sections keep original
// document order and that an unknown section sandwiched between known
// sections still round-trips (relocated to the tail by design, content kept).
func TestParsePlanContent_ExtraSectionsOrdering(t *testing.T) {
	content := `# Plan: Ordered

## Meta

- plan_id: ord-1
- status: planning

## Interlude A

first custom

## Phase 1: Build [pending]

1. do it [pending]

## Interlude B

second custom

## Notes

- a note
`
	parsed, err := ParsePlanContent(content)
	if err != nil {
		t.Fatalf("ParsePlanContent: %v", err)
	}
	if len(parsed.ExtraSections) != 2 {
		t.Fatalf("ExtraSections = %+v, want 2", parsed.ExtraSections)
	}
	if parsed.ExtraSections[0].Name != "Interlude A" || parsed.ExtraSections[1].Name != "Interlude B" {
		t.Errorf("section order not preserved: %+v", parsed.ExtraSections)
	}
	if parsed.ExtraSections[0].Body != "first custom" {
		t.Errorf("Interlude A body = %q", parsed.ExtraSections[0].Body)
	}
	if len(parsed.Phases) != 1 {
		t.Errorf("known phase parsing broken: %+v", parsed.Phases)
	}
	if len(parsed.Notes) != 1 || parsed.Notes[0] != "a note" {
		t.Errorf("known notes parsing broken: %v", parsed.Notes)
	}
}
