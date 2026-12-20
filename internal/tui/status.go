package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Status line (TUI-C1): "1 line, 3 zones".
//
//	left   state dot and idle|working · turn N
//	middle contextual key hint — the zone that truncates FIRST
//	right  chips (verbosity, acp, branch, changes) — never truncated
//
// statusLine is the pure composition seam the gate pins: it takes the three
// already-rendered zones and composes one line of at most width cells.
const (
	// statusZoneSep separates the three zones.
	statusZoneSep = " │ "
	// statusHintMinWidth is the narrowest middle zone worth showing. Below
	// it the hint is dropped whole rather than reduced to an ellipsis, so
	// the left zone and the chips keep their cells.
	statusHintMinWidth = 8
)

// statusLine composes the three status zones into one line of at most width
// cells. Truncation order is the contract: the middle hint gives way first,
// then the left zone; the chips never lose a cell while anything else can
// give way.
func statusLine(width int, left, hint, chips string) string {
	if width <= 0 {
		return ""
	}
	sepW := ansi.StringWidth(statusZoneSep)
	lw, hw, cw := ansi.StringWidth(left), ansi.StringWidth(hint), ansi.StringWidth(chips)

	// Everything fits: pad the middle zone so the chips sit flush right.
	if lw+sepW+hw+sepW+cw <= width {
		pad := width - lw - sepW - hw - sepW - cw
		return left + statusZoneSep + hint + strings.Repeat(" ", pad) + statusZoneSep + chips
	}

	// The hint truncates first, keeping its leading (most useful) keys.
	if avail := width - lw - sepW - cw - sepW; avail >= statusHintMinWidth {
		return left + statusZoneSep + truncateHint(hint, avail) + statusZoneSep + chips
	}

	// The hint is gone entirely: the left zone and the chips share the line.
	if lw+sepW+cw <= width {
		return left + statusZoneSep + strings.Repeat(" ", width-lw-sepW-cw) + chips
	}

	// The chips outrank the left zone as well.
	if cw <= width {
		return strings.Repeat(" ", width-cw) + chips
	}

	// A chip wider than the whole terminal: nothing can stay whole, so clip
	// the line instead of wrapping it.
	return truncateCells(chips, width)
}

// truncateCells clips s to at most width cells, marking the cut with an
// ellipsis. Styled input keeps its escape sequences intact.
func truncateCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// truncateHint clips the middle zone at a HINT BOUNDARY: the zone is a list of
// "<key> <label>" tokens joined by two spaces, and a cut inside a token leaves
// a fragment like "^P…" that names no key and reads as garbage. Whole tokens
// are kept while they fit, then the cell budget ends with the ellipsis.
func truncateHint(hint string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(hint) <= width {
		return hint
	}
	const ellipsis = "…"
	budget := width - ansi.StringWidth(ellipsis)

	var kept []string
	used := 0
	for i, token := range strings.Split(hint, "  ") {
		add := ansi.StringWidth(token)
		if i > 0 {
			add += 2
		}
		if used+add > budget {
			break
		}
		kept = append(kept, token)
		used += add
	}
	if len(kept) == 0 {
		// A single token wider than the zone: fall back to a cell cut.
		return truncateCells(hint, width)
	}
	return strings.Join(kept, "  ") + ellipsis
}
