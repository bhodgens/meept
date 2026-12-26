package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WritePlanMarkdown generates a complete plan.md file from a Plan and its
// parsed phases. It creates parent directories as needed.
func WritePlanMarkdown(filePath string, plan *Plan, phases []ParsedPhase) error {
	var b strings.Builder

	// Title
	fmt.Fprintf(&b, "# Plan: %s\n\n", plan.Title)

	// Meta section
	b.WriteString("## Meta\n\n")
	fmt.Fprintf(&b, "- plan_id: %s\n", plan.ID)
	if plan.ProjectID != "" {
		fmt.Fprintf(&b, "- project: %s\n", plan.ProjectID)
	}
	fmt.Fprintf(&b, "- created: %s\n", plan.CreatedAt.Format("2006-01-02"))
	fmt.Fprintf(&b, "- status: %s\n", plan.State)
	b.WriteString("\n")

	// Summary section
	b.WriteString("## Summary\n\n")
	if plan.Description != "" {
		b.WriteString(plan.Description)
		b.WriteString("\n")
	}
	b.WriteString("\n")

	// Phases
	for _, phase := range phases {
		fmt.Fprintf(&b, "## Phase %d: %s [%s]\n\n", phase.Sequence, phase.Name, phase.State)

		writeArtifactsBlock(&b, "Produces", phase.Produces)
		writeArtifactsBlock(&b, "Consumes", phase.Consumes)

		for _, step := range phase.Steps {
			desc := step.Description
			status := step.State
			if status == "" {
				status = StepStatusPending
			}

			var line string
			if status == StepStatusCompleted {
				line = fmt.Sprintf("%d. ~~%s~~ [%s]", step.Number, desc, status)
			} else {
				line = fmt.Sprintf("%d. %s [%s]", step.Number, desc, status)
			}

			if len(step.DependsOn) > 0 {
				deps := make([]string, len(step.DependsOn))
				for i, d := range step.DependsOn {
					deps[i] = fmt.Sprintf("%d", d)
				}
				line += fmt.Sprintf(" (depends: %s)", strings.Join(deps, ", "))
			}

			b.WriteString(line)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	// Notes section
	b.WriteString("## Notes\n\n")

	if err := mkdirAndWrite(filePath, b.String()); err != nil {
		return fmt.Errorf("write plan markdown: %w", err)
	}
	return nil
}

// UpdatePlanStatus updates an existing plan.md file with new plan state and
// phase progress. It re-parses the file, patches the status and step states,
// then writes the file back. The read-modify-write span is serialized per
// file (see LockMarkdownWrite): the evolver approval bridge's markPlanApplied
// rewrites the same file concurrently with Synthesize on every approval, and
// an unordered rename pair would silently drop one side's change.
func UpdatePlanStatus(filePath string, planState PlanState, phases []PlanPhase) error {
	unlock := LockMarkdownWrite(filePath)
	defer unlock()

	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read plan file for update: %w", err)
	}

	parsed, err := ParsePlanContent(string(data))
	if err != nil {
		return fmt.Errorf("parse plan for update: %w", err)
	}

	// Update the status in the parsed plan.
	parsed.Status = string(planState)

	// Build a lookup from phase sequence to progress info.
	phaseProgress := make(map[int]PlanPhase)
	for _, ph := range phases {
		phaseProgress[ph.Sequence] = ph
	}

	// Update phase states and step statuses.
	for i := range parsed.Phases {
		pp := &parsed.Phases[i]
		progress, ok := phaseProgress[pp.Sequence]
		if !ok {
			continue
		}

		pp.State = progress.State

		total := progress.TotalSteps
		completed := progress.CompletedSteps
		if total == 0 {
			total = len(pp.Steps)
		}

		// Phase fully complete: all steps are completed regardless of order.
		if total > 0 && completed >= total {
			for j := range pp.Steps {
				pp.Steps[j].State = StepStatusCompleted
			}
			continue
		}

		// Partial completion: preserve existing per-step state. Only apply the
		// in-order heuristic to steps still marked pending so we never downgrade
		// a previously-completed step (out-of-order completion via DependsOn).
		for j := range pp.Steps {
			step := &pp.Steps[j]
			if step.State == StepStatusCompleted {
				// Already done — preserve.
				continue
			}
			if step.Number <= completed {
				step.State = StepStatusCompleted
			} else {
				step.State = StepStatusPending
			}
		}
	}

	// Write back using the round-trip writer.
	if err := WritePlanFromParsed(filePath, parsed); err != nil {
		return fmt.Errorf("write updated plan: %w", err)
	}
	return nil
}

// WritePlanFromParsed writes a plan.md from a ParsedPlan, enabling
// round-trip (parse -> modify -> write) workflows.
func WritePlanFromParsed(filePath string, parsed *ParsedPlan) error {
	var b strings.Builder

	// Title
	fmt.Fprintf(&b, "# Plan: %s\n\n", parsed.Title)

	// Meta section
	b.WriteString("## Meta\n\n")
	if parsed.PlanID != "" {
		fmt.Fprintf(&b, "- plan_id: %s\n", parsed.PlanID)
	}
	if parsed.Project != "" {
		fmt.Fprintf(&b, "- project: %s\n", parsed.Project)
	}
	// Extra Meta keys (anything beyond plan_id/project/status — e.g. the
	// skill-evolver provenance stamp origin/proposal_id/action and the
	// approval actuator's applied marker) are preserved verbatim on
	// round-trip, so status updates never silently strip machine-readable
	// provenance from plan files.
	for _, extra := range parsed.ExtraMeta {
		fmt.Fprintf(&b, "- %s: %s\n", extra.Key, extra.Value)
	}
	if parsed.Status != "" {
		fmt.Fprintf(&b, "- status: %s\n", parsed.Status)
	}
	b.WriteString("\n")

	// Summary section
	b.WriteString("## Summary\n\n")
	if parsed.Summary != "" {
		b.WriteString(parsed.Summary)
		if !strings.HasSuffix(parsed.Summary, "\n") {
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")

	// Phases
	for _, phase := range parsed.Phases {
		state := phase.State
		if state == "" {
			state = PhasePending
		}
		fmt.Fprintf(&b, "## Phase %d: %s [%s]\n\n", phase.Sequence, phase.Name, state)

		writeArtifactsBlock(&b, "Produces", phase.Produces)
		writeArtifactsBlock(&b, "Consumes", phase.Consumes)

		for _, step := range phase.Steps {
			desc := step.Description
			status := step.State
			if status == "" {
				status = StepStatusPending
			}

			var line string
			if status == StepStatusCompleted {
				line = fmt.Sprintf("%d. ~~%s~~ [%s]", step.Number, desc, status)
			} else {
				line = fmt.Sprintf("%d. %s [%s]", step.Number, desc, status)
			}

			if len(step.DependsOn) > 0 {
				deps := make([]string, len(step.DependsOn))
				for i, d := range step.DependsOn {
					deps[i] = fmt.Sprintf("%d", d)
				}
				line += fmt.Sprintf(" (depends: %s)", strings.Join(deps, ", "))
			}

			b.WriteString(line)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	// Notes section
	b.WriteString("## Notes\n\n")
	for _, note := range parsed.Notes {
		fmt.Fprintf(&b, "- %s\n", note)
	}
	if len(parsed.Notes) > 0 {
		b.WriteString("\n")
	}

	// Third-party `##` sections (issue #331): re-emitted verbatim after
	// the known sections, in original document order. Ordering rule: the
	// writer's known-section layout is fixed (Meta → Summary → Phases →
	// Notes), so unknown sections cannot keep their exact original slot
	// cheaply; appending preserves CONTENT, which is what the n8n
	// promotion engine's `## Preview` / `## Promotion failed` blocks need
	// to survive an UpdatePlanStatus re-render. Bodies are emitted exactly
	// as parsed (nested `###` headings and code fences untouched).
	for _, sec := range parsed.ExtraSections {
		fmt.Fprintf(&b, "## %s\n\n", sec.Name)
		if sec.Body != "" {
			b.WriteString(sec.Body)
			if !strings.HasSuffix(sec.Body, "\n") {
				b.WriteString("\n")
			}
		}
		b.WriteString("\n")
	}

	if err := mkdirAndWrite(filePath, b.String()); err != nil {
		return fmt.Errorf("write parsed plan: %w", err)
	}
	return nil
}

// mkdirAndWrite creates parent directories and writes content to filePath.
// The write is atomic (tmp + rename): concurrent readers of the plan file —
// most importantly the evolver approval bridge, which classifies the file by
// its Meta content on every plan.approved event — must never observe a
// truncated or partially rewritten document. markPlanApplied in
// internal/skills/lifecycle follows the same rule for the same reason,
// including the unique-per-call scratch name.
func mkdirAndWrite(filePath, content string) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directories: %w", err)
	}
	// Unique scratch name per call: concurrent writers to the same plan
	// file (Synthesize's UpdatePlanStatus races the evolver actuator's
	// markPlanApplied on an approval) must not share a tmp path, or one
	// writer's rename consumes the other's scratch.
	tmp, err := os.CreateTemp(dir, filepath.Base(filePath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create scratch: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after write failure
		return fmt.Errorf("write file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after close failure
		return fmt.Errorf("write file: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after chmod failure
		return fmt.Errorf("write file: %w", err)
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after rename failure
		return fmt.Errorf("commit file: %w", err)
	}
	return nil
}

// writeArtifactsBlock emits a "Produces:" or "Consumes:" subsection within a
// phase when the slice is non-empty. The label should be "Produces" or
// "Consumes". Format:
//
//	**Produces:**
//	- `name` (kind) — description
//
// For required consumes, the kind shows "(kind, required)".
func writeArtifactsBlock(b *strings.Builder, label string, arts []Artifact) {
	if len(arts) == 0 {
		return
	}
	fmt.Fprintf(b, "**%s:**\n", label)
	for _, a := range arts {
		if a.Required {
			fmt.Fprintf(b, "- `%s` (%s, required) — %s\n", a.Name, a.Kind, a.Description)
		} else {
			fmt.Fprintf(b, "- `%s` (%s) — %s\n", a.Name, a.Kind, a.Description)
		}
	}
	b.WriteString("\n")
}
