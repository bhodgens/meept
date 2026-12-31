package tui

// Session column (plan 20261231-rail-shell-theme-parity, master C6).
//
// The shell's left-hand column renders the session list in place of the old
// sidebar: one header row ("sessions" plus the right-aligned count), then a
// lowercase project group label per project and one row per session carrying
// a status dot, the session name (ellipsis-clipped) and the compact age
// (42m, 1h, 1d). The selected row carries the surfaceAlt background and a
// primary left marker; a click on a session row selects it.
//
// Colours are read from the active palette (Current()) at render time, so a
// live theme swap (ApplyTheme) repaints the column with no extra wiring and
// no literal hex lives in this file. The column owns no RPC: rows arrive via
// SessionListMsg, which App feeds from the sessions model's Rows() accessor.

import (
	"fmt"
	"image/color"
	"path"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/types"
)

// SessionColumnModel renders the shell's session column (master C6).
type SessionColumnModel struct {
	styles *Styles

	sessions []types.Session
	selected int // index into sessions; -1 = nothing selected
}

// NewSessionColumnModel builds the session column. cfg is accepted for the
// shell's uniform sub-model constructor signature; the column's content is
// identical for every client config today.
func NewSessionColumnModel(styles *Styles, _ *ClientConfig) *SessionColumnModel {
	if styles == nil {
		styles = DefaultStyles()
	}
	return &SessionColumnModel{styles: styles, selected: -1}
}

// sessionColumnRowKind distinguishes the three row shapes the column emits.
type sessionColumnRowKind int8

const (
	sessionColumnHeaderRow sessionColumnRowKind = iota
	sessionColumnRuleRow
	sessionColumnGroupRow
	sessionColumnSessionRow
)

// sessionColumnRow is one laid-out line of the column. Layout is derived
// from the session list alone (never from width/height), so View and
// HandleClick map row offsets to sessions through the same computation.
type sessionColumnRow struct {
	kind    sessionColumnRowKind
	session int    // index into sessions (session rows only)
	label   string // group label (group rows only)
}

// Update consumes the session list broadcast (SessionListMsg). Errors leave
// the previous rows in place; a clean list replaces them and preserves the
// selection by session id, falling back to the first session.
func (m *SessionColumnModel) Update(msg tea.Msg) tea.Cmd {
	list, ok := msg.(SessionListMsg)
	if !ok || list.Err != nil {
		return nil
	}
	prevID := m.selectedID()
	m.sessions = append(m.sessions[:0], list.Sessions...)
	m.selected = -1
	if prevID != "" {
		for i := range m.sessions {
			if m.sessions[i].ID == prevID {
				m.selected = i
				break
			}
		}
	}
	if m.selected < 0 && len(m.sessions) > 0 {
		m.selected = 0
	}
	return nil
}

// HandleClick selects the session row at column-relative cell (x, y). Clicks
// on the header, a group label or below the list are ignored.
func (m *SessionColumnModel) HandleClick(x, y int) tea.Cmd {
	if x < 0 || y < 0 {
		return nil
	}
	rows := m.buildRows()
	if y >= len(rows) || rows[y].kind != sessionColumnSessionRow {
		return nil
	}
	m.selected = rows[y].session
	return nil
}

// selectByID moves the selection to the session with the given id when the
// column holds it; empty or unknown ids leave the selection alone.
func (m *SessionColumnModel) selectByID(id string) {
	if id == "" {
		return
	}
	for i := range m.sessions {
		if m.sessions[i].ID == id {
			m.selected = i
			return
		}
	}
}

// selectedID returns the selected session's id, or "" when nothing is
// selected.
func (m *SessionColumnModel) selectedID() string {
	if m.selected < 0 || m.selected >= len(m.sessions) {
		return ""
	}
	return m.sessions[m.selected].ID
}

// buildRows lays the column out top to bottom: header, its full-width bottom
// rule, then each project group in first-appearance order with its sessions
// underneath.
func (m *SessionColumnModel) buildRows() []sessionColumnRow {
	rows := make([]sessionColumnRow, 0, 2+len(m.sessions)*2)
	rows = append(rows,
		sessionColumnRow{kind: sessionColumnHeaderRow, session: -1},
		sessionColumnRow{kind: sessionColumnRuleRow, session: -1},
	)

	type sessionGroup struct {
		label    string
		sessions []int
	}
	var order []string
	groups := make(map[string]*sessionGroup)
	for i := range m.sessions {
		label := sessionProjectLabel(m.sessions[i])
		g, ok := groups[label]
		if !ok {
			g = &sessionGroup{label: label}
			groups[label] = g
			order = append(order, label)
		}
		g.sessions = append(g.sessions, i)
	}
	for _, label := range order {
		g := groups[label]
		rows = append(rows, sessionColumnRow{kind: sessionColumnGroupRow, session: -1, label: g.label})
		for _, idx := range g.sessions {
			rows = append(rows, sessionColumnRow{kind: sessionColumnSessionRow, session: idx})
		}
	}
	return rows
}

// View renders the column at width x height: exactly height lines, each
// exactly width cells (C6 fills its region).
func (m *SessionColumnModel) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := make([]string, 0, height)
	lines = append(lines, m.headerLine(width))
	if len(m.sessions) == 0 {
		if len(lines) < height {
			lines = append(lines, m.ruleLine(width))
		}
		if height > len(lines) {
			lines = append(lines, lipgloss.NewStyle().Foreground(Current().TextMuted).Render(fitCells("no sessions", width)))
		}
	} else {
		rows := m.buildRows()
		for _, row := range rows[1:] {
			if len(lines) >= height {
				break
			}
			switch row.kind {
			case sessionColumnRuleRow:
				lines = append(lines, m.ruleLine(width))
			case sessionColumnGroupRow:
				lines = append(lines, sessionColumnGroupLine(row.label, width))
			case sessionColumnSessionRow:
				lines = append(lines, m.sessionLine(row.session, width))
			}
		}
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

// headerLine renders the header row: "sessions" on the left, the session
// count right-aligned, padded to width on the surface fill.
func (m *SessionColumnModel) headerLine(width int) string {
	count := strconv.Itoa(len(m.sessions))
	countW := ansi.StringWidth(count)
	gap := max(width-countW-1, 0)
	label := ansi.Truncate("sessions", gap, "")
	pad := max(width-ansi.StringWidth(label)-countW, 0)
	labelStyle := lipgloss.NewStyle().Bold(true).Foreground(Current().TextMuted).Background(Current().Surface)
	countStyle := lipgloss.NewStyle().Foreground(Current().TextPrimary).Background(Current().Surface)
	line := labelStyle.Render(label+strings.Repeat(" ", pad)) + countStyle.Render(count)
	if ansi.StringWidth(line) > width {
		line = ansi.Truncate(line, width, "")
	}
	return line
}

// ruleLine renders the full-width header bottom rule in the border role.
func (m *SessionColumnModel) ruleLine(width int) string {
	if width <= 0 {
		return ""
	}
	return lipgloss.NewStyle().Foreground(Current().Border).Background(Current().Surface).Render(strings.Repeat("─", width))
}

// sessionColumnGroupLine renders a lowercase project group label padded to
// width.
func sessionColumnGroupLine(label string, width int) string {
	plain := fitCells(label, width)
	return lipgloss.NewStyle().Bold(true).Foreground(Current().TextMuted).Render(plain)
}

// sessionLine renders one session row: [marker][space][dot][space][name][space][age].
func (m *SessionColumnModel) sessionLine(idx, width int) string {
	s := m.sessions[idx]
	selected := idx == m.selected

	marker := " "
	if selected {
		marker = railActiveMarker
	}
	dot, dotColor := sessionColumnDot(s)

	age := sessionColumnAge(sessionActivityTime(s), time.Now())
	ageW := ansi.StringWidth(age)
	nameW := width - 5 - ageW
	if nameW < 1 {
		age, ageW = "", 0
		nameW = max(width-5, 1)
	}
	name := s.Name
	if name == "" {
		name = s.Description
	}
	nameCell := fitCells(ellipsisCells(name, nameW), nameW)
	rest := nameCell + " " + age

	var markerStyle, dotStyle, textStyle lipgloss.Style
	if selected {
		// C6: selected row carries the surfaceAlt background and a primary
		// left marker. Every segment shares the background so the row reads
		// as one bar.
		bg := Current().SurfaceAlt
		markerStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().Primary).Bold(true)
		dotStyle = lipgloss.NewStyle().Background(bg).Foreground(dotColor)
		textStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().TextPrimary)
	} else {
		dotStyle = lipgloss.NewStyle().Foreground(dotColor)
		textStyle = lipgloss.NewStyle().Foreground(Current().TextPrimary)
		if s.Archived {
			textStyle = lipgloss.NewStyle().Foreground(Current().TextMuted)
		}
	}

	line := markerStyle.Render(marker) + dotStyle.Render(" "+dot+" ") + textStyle.Render(rest)
	if ansi.StringWidth(line) > width {
		line = ansi.Truncate(line, width, "")
	}
	return line
}

// sessionColumnDot returns the status dot glyph and its colour for a session:
// archived sessions get a hollow dot, designation states map to their own
// glyphs, and everything else is the active dot.
func sessionColumnDot(s types.Session) (string, color.Color) {
	if s.Archived {
		return "○", Current().TextMuted
	}
	if s.Designation != nil {
		switch s.Designation.Status {
		case "requires_approval":
			return "✕", Current().ErrorC
		case "waiting_human":
			return "◐", Current().Warning
		case "bot_thinking":
			return "◐", Current().Primary
		case "human_responded":
			return "●", Current().Success
		}
	}
	return "●", Current().Success
}

// sessionProjectLabel is the lowercase group label for a session: the
// project id when bound, the project path's base name when only a path is
// stamped, and "unbound" otherwise.
func sessionProjectLabel(s types.Session) string {
	switch {
	case s.ProjectID != "":
		return strings.ToLower(s.ProjectID)
	case s.ProjectPath != "":
		base := path.Base(s.ProjectPath)
		if base == "" || base == "." || base == "/" {
			base = s.ProjectPath
		}
		return strings.ToLower(base)
	default:
		return "unbound"
	}
}

// sessionActivityTime parses LastActivity, falling back to CreatedAt; a
// missing or malformed stamp yields the zero time.
func sessionActivityTime(s types.Session) time.Time {
	for _, ts := range []string{s.LastActivity, s.CreatedAt} {
		if ts == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			return t
		}
	}
	return time.Time{}
}

// sessionColumnAge renders the compact age C6 pins (42m, 1h, 1d): minutes
// under an hour, whole hours under a day, whole days under a week, weeks
// under a month, then the calendar date.
func sessionColumnAge(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/24/7))
	default:
		return t.Format("Jan 2")
	}
}

// ellipsisCells clips s to width cells, marking the cut with an ellipsis.
func ellipsisCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	return ansi.Truncate(s, width, "…")
}
