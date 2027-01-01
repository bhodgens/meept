package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Context panel (TUI-C1): a 34-cell column on the right with ONE header row
// (the three tabs) and a scrolling body. It appears at 120 columns and up;
// below that the toggle reports why it does nothing instead of resizing the
// shell.
//
// The bodies are read-only summaries of state the shell already holds. The
// plan body is filled out by leaf 05-02 (mission rows) and the changes body by
// leaf 05-03 (change-card anatomy); this leaf owns the column, the tab header
// and the scroll frame they render into.

// panelTab identifies one context-panel tab.
type panelTab int

const (
	panelTabPlan panelTab = iota
	panelTabTools
	panelTabChanges
)

// panelTabNames are the header labels, in tab order (lowercase UI text).
var panelTabNames = []string{"plan", "tools", "changes"}

// PanelState is the context panel's state. Hidden is the user's choice and
// defaults to false (visible), so an App built without NewApp still shows the
// panel where the shell has room for it; whether the column HAS room is the
// shell's decision (ShellColumns.Panel).
type PanelState struct {
	Hidden bool
	Tab    panelTab
	Scroll int
	// Focused routes j/k to the panel body instead of the main view; a
	// click inside the column takes focus and esc releases it.
	Focused bool

	// Changes-tab interaction (leaf 05-03). Card is the selected card,
	// Armed the option key the operator picked but has not activated yet
	// (activation is the second, deliberate keystroke), PerFile the
	// per-file list option B opens, and File the row selected there.
	Card    int
	Armed   string
	PerFile bool
	File    int
}

// panelWidth is the panel's rendered width: zero when the user hid it or the
// terminal is narrower than the panel breakpoint.
func (a *App) panelWidth() int {
	if a.panel.Hidden {
		return 0
	}
	return a.cols.Panel
}

// panelViewWidth is the width View() reserves for the panel column. Named
// apart from panelWidth so the sizing pass and the composition read the same
// value by the same name.
func (a *App) panelViewWidth() int { return a.panelWidth() }

// panelView renders the context panel at width x height: one styled header
// row, then the scrolled body padded to the column height. Every row starts
// with a 1-cell border-coloured '│' rule inside the panel's 34 cells, so the
// content area is width-1 cells (C4).
func (a *App) panelView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	rule := a.styles.PanelRule.Render("│")
	contentW := max(width-1, 1)
	body := a.panelBodyLines(contentW)
	bodyH := height - 1

	lines := make([]string, 0, height)
	header := truncateCells(a.panelHeader(), contentW)
	headerPad := max(contentW-ansi.StringWidth(header), 0)
	// The panel header row sits on the surface fill across the full content
	// width; the padding cells carry the same background.
	lines = append(lines, rule+header+a.styles.PanelHeader.Render(strings.Repeat(" ", headerPad)))
	for i := range bodyH {
		if idx := a.panel.Scroll + i; idx < len(body) {
			content := truncateCells(body[idx], contentW)
			pad := max(contentW-ansi.StringWidth(content), 0)
			lines = append(lines, rule+content+a.styles.PanelHeader.Render(strings.Repeat(" ", pad)))
			continue
		}
		lines = append(lines, rule+a.styles.PanelHeader.Render(strings.Repeat(" ", contentW)))
	}
	return strings.Join(lines, "\n")
}

// panelHeader renders the single-row tab header. The active tab carries the
// primary role; the rest stay muted.
func (a *App) panelHeader() string {
	parts := make([]string, 0, len(panelTabNames))
	for i, name := range panelTabNames {
		if panelTab(i) == a.panel.Tab {
			parts = append(parts, a.styles.PanelTabActive.Render(name))
			continue
		}
		parts = append(parts, a.styles.PanelTab.Render(name))
	}
	return strings.Join(parts, "  ")
}

// panelBodyLines returns the active tab's body lines for a panel of width
// cells. Bodies stay factual: every line is read from state the app already
// holds, never from a render-time RPC.
func (a *App) panelBodyLines(width int) []string {
	switch a.panel.Tab {
	case panelTabTools:
		return a.panelToolsLines()
	case panelTabChanges:
		return a.panelChangesLines(width)
	default:
		return a.panelPlanLines()
	}
}

// panelPlanLines summarises the plan context: the bound project and session.
func (a *App) panelPlanLines() []string {
	project := a.currentProjectName
	if project == "" {
		project = "none"
	}
	session := "none"
	if a.currentSession != nil {
		switch {
		case a.currentSession.Description != "":
			session = a.currentSession.Description
		case a.currentSession.Name != "":
			session = a.currentSession.Name
		}
	}
	plansKey := "unbound"
	if a.clientConfig != nil {
		if k := a.clientConfig.Keybindings.CommandPalette.ViewPlans; k != "" {
			plansKey = k
		}
	}
	return []string{
		"project: " + project,
		"session: " + session,
		"plans view: " + plansKey,
	}
}

// panelToolsLines summarises the tool plane: live acp sessions, queued
// permission relays and the voice leg when one is up.
func (a *App) panelToolsLines() []string {
	lines := []string{
		fmt.Sprintf("acp sessions: %d", a.acpLive),
		fmt.Sprintf("acp requests: %d", a.acpPermPending),
	}
	if a.voice != nil {
		if line := a.voice.StatusLine(); line != "" {
			lines = append(lines, "voice: "+line)
			return lines
		}
	}
	return append(lines, "voice: off")
}

// panelChangesLines renders the changes tab: the GUI-C4 change cards (or the
// per-file list when option B opened it), with the zero case owned by
// renderChangeCards' literal empty state.
func (a *App) panelChangesLines(width int) []string {
	if a.panel.PerFile {
		return a.panelChangeFileLines(width)
	}
	return strings.Split(renderChangeCards(a.changeCards(), width), "\n")
}

// openChangesPanel is the ctrl+d entry point (leaf 05-03): it unhides the
// panel, selects the changes tab and takes body focus in one action. The
// fetch runs immediately so the cards appear without waiting for the poll
// tick, and a session-less app says why instead of showing a stale body.
func (a *App) openChangesPanel() tea.Cmd {
	if a.cols.Panel == 0 {
		a.statusMessage = "context panel needs 120 columns"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	if a.currentSession == nil {
		a.statusMessage = "no active session"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	wasHidden := a.panel.Hidden
	a.panel.Hidden = false
	a.panel.Tab = panelTabChanges
	a.panel.Scroll = 0
	a.panel.Focused = true
	a.resetChangesInteraction()

	fetch := a.refreshPendingChanges()
	if !wasHidden {
		return fetch
	}
	// The main pane gains the column, so re-run the size pass the same way
	// the panel toggle does.
	resize := func() tea.Msg {
		return tea.WindowSizeMsg{Width: a.width, Height: a.height}
	}
	return tea.Batch(fetch, resize)
}

// handlePanelKey answers a key while the panel holds focus. The changes tab
// owns its own card vocabulary; every other tab keeps the plain body
// scroller (j/k move, esc releases focus).
func (a *App) handlePanelKey(key string) (tea.Cmd, bool) {
	if a.panel.Tab == panelTabChanges {
		if cmd, handled := a.handleChangesPanelKey(key); handled {
			return cmd, true
		}
	}
	switch key {
	case "j", KeyDown:
		a.panelScrollBy(1)
		return nil, true
	case "k", KeyUp:
		a.panelScrollBy(-1)
		return nil, true
	case KeyEsc:
		a.panel.Focused = false
		return nil, true
	}
	return nil, false
}

// togglePanel flips the context panel. Under 120 columns the column has no
// room, so the toggle says so on the status line and changes nothing.
func (a *App) togglePanel() tea.Cmd {
	if a.cols.Panel == 0 {
		a.statusMessage = "context panel needs 120 columns"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	a.panel.Hidden = !a.panel.Hidden
	a.panel.Focused = false
	// The main pane gains or loses the column, so re-run the size pass the
	// same way the sidebar toggle does.
	return func() tea.Msg {
		return tea.WindowSizeMsg{Width: a.width, Height: a.height}
	}
}

// panelScrollBy moves the body scroll offset, clamped to the content.
func (a *App) panelScrollBy(delta int) {
	bodyH := a.sectionHeight() - 1
	body := a.panelBodyLines(a.panelViewWidth())
	a.panel.Scroll = min(max(a.panel.Scroll+delta, 0), max(len(body)-bodyH, 0))
}

// panelTabAt maps an x offset inside the header row to a tab. The first
// panel cell is the border rule, so tab labels start at offset 1.
func (a *App) panelTabAt(x int) (panelTab, bool) {
	offset := 1
	for i, name := range panelTabNames {
		if x >= offset && x < offset+len(name) {
			return panelTab(i), true
		}
		offset += len(name) + 2 // the two-space gap between labels
	}
	return 0, false
}
