package plan

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// ParsedPlan holds the structured data extracted from a plan.md file.
type ParsedPlan struct {
	Title   string
	PlanID  string
	Project string
	Status  string
	Summary string
	Phases  []ParsedPhase
	Notes   []string
	// ExtraMeta holds `## Meta` key/value lines beyond the structured
	// fields above (plan_id/project/status). Preserved so the parse →
	// write round-trip (UpdatePlanStatus) never strips third-party Meta
	// keys such as the skill-evolver provenance stamp or the approval
	// actuator's applied marker.
	ExtraMeta []ParsedMetaKV
	// ExtraSections holds third-party `##` sections (anything that is not
	// Meta/Summary/Phase N/Notes — e.g. the n8n promotion engine's
	// `## Preview` / `## Promotion failed` blocks) captured verbatim in
	// document order. Preserved so the parse → write round-trip
	// (UpdatePlanStatus) never strips sections written concurrently with
	// a status change. Issue #331.
	ExtraSections []ParsedSection
}

// ParsedSection is one verbatim third-party `##` section: Name is the
// heading text after `## `, Body is every following line up to the next
// top-level `##` heading, raw and newline-joined (nested `###` headings
// and code fences are part of the Body).
type ParsedSection struct {
	Name string
	Body string
}

// ParsedMetaKV is one `- key: value` Meta line.
type ParsedMetaKV struct {
	Key   string
	Value string
}

// ParsedPhase holds a phase and its steps.
type ParsedPhase struct {
	Name     string
	Sequence int
	State    PhaseState
	Steps    []ParsedStep
	// Produces/Consumes are optional artifact declarations rendered by the
	// writer when non-empty. They are not parsed from markdown (write-only).
	Produces []Artifact
	Consumes []Artifact
}

// ParsedStep holds a single step from a plan.
type ParsedStep struct {
	Number      int
	Description string
	State       StepStatus
	DependsOn   []int // Step numbers this depends on
}

// StepStatus represents the status annotation on a step.
type StepStatus string

const (
	StepStatusPending   StepStatus = "pending"
	StepStatusCompleted StepStatus = "completed"
	StepStatusFailed    StepStatus = "failed"
	StepStatusSkipped   StepStatus = "skipped"
)

// Regex patterns for parsing plan.md lines.
var (
	// Matches: # Plan: Title Here
	rePlanTitle = regexp.MustCompile(`^#\s+Plan:\s+(.+)$`)

	// Matches: ## Meta
	reMetaHeading = regexp.MustCompile(`^##\s+Meta\s*$`)

	// Matches: ## Summary
	reSummaryHeading = regexp.MustCompile(`^##\s+Summary\s*$`)

	// Matches: ## Phase N: Name [state]
	rePhaseHeading = regexp.MustCompile(`^##\s+Phase\s+(\d+):\s+(.+?)\s*\[(\w+)\]\s*$`)

	// Matches: ## Notes
	reNotesHeading = regexp.MustCompile(`^##\s+Notes\s*$`)

	// Matches: ## Anything (generic heading)
	reHeading = regexp.MustCompile(`^##\s+`)

	// Matches: ## Anything (heading name capture). The \s+ after the two
	// hashes excludes nested ### lines (third char is '#', not space), so
	// they stay body content inside a third-party section.
	reHeadingCapture = regexp.MustCompile(`^##\s+(.+)$`)

	// Matches: - key: value (meta key-value pair). The key class admits
	// hyphens: the n8n promotion stage machine's C4 Meta keys (promo-stage,
	// promo-wfid, ...) are hyphenated and must round-trip through
	// UpdatePlanStatus via ExtraMeta like origin/proposal_id/action.
	reMetaKV = regexp.MustCompile(`^-\s+(\w[\w\s-]*?):\s+(.+)$`)

	// Matches: N. ~~text~~ [status] (completed step with strikethrough)
	reStepStrikethrough = regexp.MustCompile(`^(\d+)\.\s+~~(.+?)~~\s*\[(\w+)\]\s*(?:\(depends:\s*([\d,\s]+)\))?\s*$`)

	// Matches: N. text [status] (depends: N, M)
	reStepWithDeps = regexp.MustCompile(`^(\d+)\.\s+(.+?)\s*\[(\w+)\]\s*\(depends:\s*([\d,\s]+)\)\s*$`)

	// Matches: N. text [status] (basic step)
	reStepBasic = regexp.MustCompile(`^(\d+)\.\s+(.+?)\s*\[(\w+)\]\s*$`)

	// Matches: - note text
	reNoteLine = regexp.MustCompile(`^-\s+(.+)$`)
)

// ParsePlan reads a plan.md file and parses its contents.
func ParsePlan(filePath string) (*ParsedPlan, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read plan file %s: %w", filePath, err)
	}
	return ParsePlanContent(string(data))
}

// ParsePlanContent parses plan.md content from a string.
func ParsePlanContent(content string) (*ParsedPlan, error) {
	p := &ParsedPlan{}

	// Parser state machine tracks which section we're in.
	type section int
	const (
		sNone section = iota
		sMeta
		sSummary
		sPhase
		sNotes
		sExtra
	)

	var (
		currentSection section
		currentPhase   *ParsedPhase
		summaryLines   []string
		extraName      string
		extraLines     []string
		inFence        bool
	)

	// finalizeExtra closes the open third-party section, preserving its
	// body lines verbatim (raw, newline-joined). Leading and trailing
	// blank lines are trimmed — the writer always re-emits exactly one
	// blank separator after the heading and after the body, so repeated
	// round-trips stay byte-stable.
	finalizeExtra := func() {
		if currentSection == sExtra {
			body := strings.Join(extraLines, "\n")
			body = strings.Trim(body, "\n")
			p.ExtraSections = append(p.ExtraSections, ParsedSection{
				Name: extraName,
				Body: body,
			})
		}
		extraName = ""
		extraLines = nil
	}

	scanner := bufio.NewScanner(strings.NewReader(content))
	// Raise the per-line limit from 64KB to 1MB so long plan lines don't
	// trigger bufio.ErrTooLong.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		// Track fenced code blocks so a `##`-looking line inside a fence
		// never splits a third-party section (issue #331 — the n8n
		// preview block embeds fenced workflow code).
		isFenceLine := strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")

		// Inside a verbatim third-party section, only a top-level `##`
		// heading outside a code fence ends it: every other line (nested
		// `###`, fences, even an accidental `# Plan:` line) is body.
		if currentSection == sExtra {
			if isFenceLine {
				inFence = !inFence
				extraLines = append(extraLines, line)
				continue
			}
			if !(reHeading.MatchString(trimmed) && !inFence) {
				extraLines = append(extraLines, line)
				continue
			}
			// Real terminating `##` heading: fall through to the heading
			// dispatch below, which finalizes this section.
		}

		// --- Top-level plan title ---
		if m := rePlanTitle.FindStringSubmatch(trimmed); m != nil {
			p.Title = strings.TrimSpace(m[1])
			currentSection = sNone
			continue
		}

		// --- Section headings ---
		if reHeading.MatchString(trimmed) {
			// Before switching section, finalize the previous one.
			if currentSection == sSummary && len(summaryLines) > 0 {
				p.Summary = strings.TrimSpace(strings.Join(summaryLines, "\n"))
				summaryLines = nil
			}
			if currentSection == sPhase && currentPhase != nil {
				p.Phases = append(p.Phases, *currentPhase)
				currentPhase = nil
			}
			if !inFence {
				finalizeExtra()
			}

			switch {
			case reMetaHeading.MatchString(trimmed):
				currentSection = sMeta
			case reSummaryHeading.MatchString(trimmed):
				currentSection = sSummary
			case reNotesHeading.MatchString(trimmed):
				currentSection = sNotes
			default:
				if m := rePhaseHeading.FindStringSubmatch(trimmed); m != nil {
					seq, _ := strconv.Atoi(m[1])
					currentPhase = &ParsedPhase{
						Name:     strings.TrimSpace(m[2]),
						Sequence: seq,
						State:    PhaseState(m[3]),
					}
					currentSection = sPhase
				} else if !inFence {
					// Unknown `##` section (issue #331): capture the
					// heading name and keep its body verbatim so
					// UpdatePlanStatus rewrites never strip it.
					currentSection = sExtra
					if hm := reHeadingCapture.FindStringSubmatch(trimmed); hm != nil {
						extraName = strings.TrimSpace(hm[1])
					}
				}
			}
			continue
		}

		// --- Content lines by section ---
		switch currentSection {
		case sMeta:
			parseMetaLine(p, trimmed)

		case sSummary:
			// Collect all lines between ## Summary and the next ## heading.
			// Skip blank leading lines but preserve interior blank lines.
			if len(summaryLines) > 0 || trimmed != "" {
				summaryLines = append(summaryLines, line)
			}

		case sPhase:
			if currentPhase != nil {
				parseStepLine(currentPhase, trimmed)
			}

		case sNotes:
			if m := reNoteLine.FindStringSubmatch(trimmed); m != nil {
				p.Notes = append(p.Notes, strings.TrimSpace(m[1]))
			}
		}
	}

	// Finalize last section.
	if currentSection == sSummary && len(summaryLines) > 0 {
		p.Summary = strings.TrimSpace(strings.Join(summaryLines, "\n"))
	}
	if currentSection == sPhase && currentPhase != nil {
		p.Phases = append(p.Phases, *currentPhase)
	}
	finalizeExtra()

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanning plan content: %w", err)
	}

	return p, nil
}

// parseMetaLine extracts key-value pairs from ## Meta section lines.
func parseMetaLine(p *ParsedPlan, line string) {
	m := reMetaKV.FindStringSubmatch(line)
	if m == nil {
		return
	}
	key := strings.TrimSpace(m[1])
	value := strings.TrimSpace(m[2])

	switch key {
	case "plan_id":
		p.PlanID = value
	case "project":
		p.Project = value
	case "status":
		p.Status = value
	default:
		// Unknown key: retain for round-trip fidelity (UpdatePlanStatus
		// rewrites the Meta section, and dropping extras would silently
		// strip provenance such as origin/proposal_id/action/applied).
		p.ExtraMeta = append(p.ExtraMeta, ParsedMetaKV{Key: key, Value: value})
	}
}

// parseStepLine parses a numbered step line and appends it to the current phase.
func parseStepLine(phase *ParsedPhase, line string) {
	// Try strikethrough step first: N. ~~text~~ [status]
	if m := reStepStrikethrough.FindStringSubmatch(line); m != nil {
		num, _ := strconv.Atoi(m[1])
		step := ParsedStep{
			Number:      num,
			Description: strings.TrimSpace(m[2]),
			State:       StepStatus(m[3]),
		}
		if m[4] != "" {
			step.DependsOn = parseDepends(m[4])
		}
		phase.Steps = append(phase.Steps, step)
		return
	}

	// Try step with dependencies: N. text [status] (depends: N, M)
	if m := reStepWithDeps.FindStringSubmatch(line); m != nil {
		num, _ := strconv.Atoi(m[1])
		step := ParsedStep{
			Number:      num,
			Description: strings.TrimSpace(m[2]),
			State:       StepStatus(m[3]),
			DependsOn:   parseDepends(m[4]),
		}
		phase.Steps = append(phase.Steps, step)
		return
	}

	// Try basic step: N. text [status]
	if m := reStepBasic.FindStringSubmatch(line); m != nil {
		num, _ := strconv.Atoi(m[1])
		step := ParsedStep{
			Number:      num,
			Description: strings.TrimSpace(m[2]),
			State:       StepStatus(m[3]),
		}
		phase.Steps = append(phase.Steps, step)
		return
	}
}

// parseDepends splits "1, 2, 3" into []int{1, 2, 3}.
func parseDepends(s string) []int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var deps []int
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if n, err := strconv.Atoi(p); err == nil {
			deps = append(deps, n)
		}
	}
	return deps
}
