package models

// C-G4 compaction outcome telemetry trace surface (session-fidelity 07/04).
//
// Compaction entries persist as session_messages rows with
// entry_type='compaction' whose content is a CompactionContent JSON object
// (summary, compressed_ids, attempt, fallback_used, tokens_before,
// tokens_after, summary_model, failures). The chat loader intentionally hides
// those rows as bubbles (C-C2); this parser/model decodes them so the TUI
// trace surface can render the outcome telemetry when present.

import (
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/types"
)

// CompactionTrace is the decoded compaction entry content. All fields are
// optional on legacy rows (zero values when absent).
type CompactionTrace struct {
	Summary       string   `json:"summary"`
	CompressedIDs []int64  `json:"compressed_ids"`
	Attempt       int      `json:"attempt"`
	FallbackUsed  bool     `json:"fallback_used"`
	TokensBefore  int      `json:"tokens_before"`
	TokensAfter   int      `json:"tokens_after"`
	SummaryModel  string   `json:"summary_model"`
	Failures      []string `json:"failures"`
}

// ParseCompactionTrace decodes the JSON content of a compaction row. It
// returns ok=false when entryType is not "compaction" or the content is not
// valid JSON, so callers never invent telemetry.
func ParseCompactionTrace(entryType, content string) (*CompactionTrace, bool) {
	if entryType != "compaction" {
		return nil, false
	}
	var trace CompactionTrace
	if err := json.Unmarshal([]byte(content), &trace); err != nil {
		return nil, false
	}
	return &trace, true
}

// HasTelemetry reports whether any C-G4 outcome telemetry field is populated.
// Legacy rows (summary + compressed_ids only) return false.
func (ct *CompactionTrace) HasTelemetry() bool {
	return ct != nil && (ct.Attempt > 0 || ct.FallbackUsed ||
		ct.TokensBefore > 0 || ct.TokensAfter > 0 ||
		ct.SummaryModel != "" || len(ct.Failures) > 0)
}

// FormatCompactionTrace renders one lowercase outcome line for the trace
// surface. Only populated fields are shown; failures render their count and
// first error so the line stays compact.
func FormatCompactionTrace(ct *CompactionTrace) string {
	if ct == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("compaction")
	if ct.Attempt > 0 {
		fmt.Fprintf(&b, " · attempt=%d", ct.Attempt)
	}
	if ct.FallbackUsed {
		b.WriteString(" · fallback=true")
	}
	if ct.TokensBefore > 0 || ct.TokensAfter > 0 {
		fmt.Fprintf(&b, " · tokens=%d→%d", ct.TokensBefore, ct.TokensAfter)
	}
	if ct.SummaryModel != "" {
		fmt.Fprintf(&b, " · model=%s", ct.SummaryModel)
	}
	if len(ct.Failures) > 0 {
		fmt.Fprintf(&b, " · failures=%d", len(ct.Failures))
	}
	return b.String()
}

// renderCompactionTraces renders the parsed compaction outcome lines under
// the trace expansion. Empty slice or telemetry-less legacy rows return "".
func renderCompactionTraces(traces []CompactionTrace) string {
	if len(traces) == 0 {
		return ""
	}
	label := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Italic(true)
	var b strings.Builder
	for i := range traces {
		ct := &traces[i]
		if ct.Summary == "" && !ct.HasTelemetry() {
			continue
		}
		b.WriteString("  " + label.Render(FormatCompactionTrace(ct)) + "\n")
		if ct.Summary != "" {
			b.WriteString("    " + label.Render("summary: "+types.TruncateString(ct.Summary, 60)) + "\n")
		}
		if len(ct.Failures) > 0 {
			b.WriteString("    " + label.Render("failure: "+types.TruncateString(ct.Failures[0], 60)) + "\n")
		}
	}
	return b.String()
}
