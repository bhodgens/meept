package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Section rail (TUI-C1): the leftmost 4-cell column, one row per section in
// the shared GUI order (chat, sessions, plans, tasks, agents, overwatch,
// queue). Each row is "<marker><key> <glyph>"; the marker column carries the
// active-section bar, so the four cells read as one vertical rail.
//
// Keys are NEVER literals: every row renders the keybinding the client config
// resolves for that action, so a custom binding moves the rail with it.

// viewNone marks a rail section whose view does not exist yet. The row still
// renders (the rail is a fixed seven rows) but stays muted and inert.
const viewNone ViewType = -1

// railActiveMarker is the left marker cell of the current section.
const railActiveMarker = "▎"

// railSection is one row of the section rail.
type railSection struct {
	Action string   // TUI-C2 config action id, e.g. "view_chat"
	Key    string   // configured command-palette key; "" when unbound
	Label  string   // lowercase section label
	Glyph  string   // single-width section glyph
	View   ViewType // the view the row opens; viewNone when unwired
}

// railSections returns the seven rail sections in shared contract order. All
// seven keys come from clientConfig.Keybindings.CommandPalette; an unbound
// action yields an empty key and an inert row.
func railSections(cfg *ClientConfig) []railSection {
	var cp CommandPaletteKeys
	if cfg != nil {
		cp = cfg.Keybindings.CommandPalette
	}
	return []railSection{
		{Action: "view_chat", Key: cp.ViewChat, Label: "chat", Glyph: "●", View: ViewChat},
		{Action: "view_sessions", Key: cp.ViewSessions, Label: "sessions", Glyph: "▤", View: ViewSessions},
		{Action: "view_plans", Key: cp.ViewPlans, Label: "plans", Glyph: "◇", View: ViewPlans},
		{Action: "view_tasks", Key: cp.ViewTasks, Label: "tasks", Glyph: "✓", View: ViewTasks},
		{Action: "view_agents", Key: cp.ViewAgents, Label: "agents", Glyph: "✦", View: ViewAgents},
		// Overwatch is the seventh section in the shared order. Its binding
		// and its view land in leaf 05-02 (key parity + mission rows), so
		// the row renders inert until then rather than advertising a key
		// that does nothing.
		{Action: "view_overwatch", Key: cp.ViewOverwatch, Label: "overwatch", Glyph: "◈", View: viewNone},
		{Action: "view_queue", Key: cp.ViewQueue, Label: "queue", Glyph: "≡", View: ViewQueue},
	}
}

// railView renders the rail at width x height. Rows past the seventh are
// blank cells so the column keeps its width beside a taller main pane.
func (a *App) railView(width, height int) string {
	sections := railSections(a.clientConfig)
	lines := make([]string, 0, max(height, len(sections)))
	for _, s := range sections {
		key := s.Key
		if key == "" {
			key = "·" // unbound: no key is advertised
		}
		marker := " "
		style := a.styles.RailInactive
		if s.Key != "" && s.View != viewNone && s.View == a.currentView {
			marker = railActiveMarker
			style = a.styles.RailActive
		}
		lines = append(lines, style.Render(fitCells(marker+key+" "+s.Glyph, width)))
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	return strings.Join(lines, "\n")
}

// railHitSection maps a rail row offset (0 = the first section) to its
// section. Rows past the rail, or rows whose section is inert, report false.
func railHitSection(sections []railSection, row int) (railSection, bool) {
	if row < 0 || row >= len(sections) {
		return railSection{}, false
	}
	s := sections[row]
	if s.Key == "" || s.View == viewNone {
		return railSection{}, false
	}
	return s, true
}

// fitCells pads or clips s to exactly width terminal cells. Styled input
// survives both paths, so a rail row or a panel line can be styled first.
func fitCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	switch w := ansi.StringWidth(s); {
	case w > width:
		return ansi.Truncate(s, width, "")
	case w < width:
		return s + strings.Repeat(" ", width-w)
	default:
		return s
	}
}
