package tui

// Session column (plan 20261231-rail-shell-theme-parity, master C6; lane
// parity audit 2026-12-31-tui-ux-A A-06).
//
// The shell's left-hand column renders two lanes selected by the header lane
// tabs `sessions  collections`: the session list (one header row plus a
// right-aligned count, lowercase project group labels, one row per session
// with a status dot, name and compact age) and the collections lane (one
// three-line row per collection: name with selection/active markers, the
// `N sessions · M automations` member split, and the derived hot/aging
// state). Left/Right (and h/l) cycle the lanes with wrap and the configured
// lane key (`c` by default) toggles too; entering the collections lane
// triggers one lazy fetch through the sessions model.
//
// Enter on a collection makes it the active filter and returns to the
// sessions lane filtered to its member session ids; the sessions lane header
// then carries a `col: <name> · ←/→ lanes` row. Enter on the active
// collection again (after moving back to the collections lane) clears the
// filter, and `col:` disappears.
//
// Colours come from the active palette (Current()) and the shared Styles
// panel roles at render time, so a live theme swap repaints the column with
// no extra wiring and no literal hex lives in this file. The column owns no
// RPC: rows arrive via SessionListMsg / SessionColumnCollectionsMsg, which
// App feeds from the sessions model's accessors.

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

// defaultColumnLaneKey is the default lane-toggle accelerator, matching
// keybindings.sessions.lane's `c` default.
const defaultColumnLaneKey = "c"

// sessionColumnLane is the lane shown in the column's sessions|collections
// tab pair. The numeric values are the toggle order.
type sessionColumnLane int

const (
	columnLaneSessions sessionColumnLane = iota
	columnLaneCollections
	columnLaneCount
)

// String returns the lowercase lane name used by the header tabs.
func (l sessionColumnLane) String() string {
	if l == columnLaneCollections {
		return "collections"
	}
	return "sessions"
}

// SessionColumnCollection is one row of the column's collections lane,
// assembled by App from the sessions model's cached collections (member split
// and derived hot/aging state included) so the column owns no RPC and never
// duplicates the state logic.
type SessionColumnCollection struct {
	ID        string
	Name      string
	Members   string   // "N sessions · M automations"
	State     string   // derived hot/aging state
	MemberIDs []string // member session ids for the sessions-lane filter
}

// SessionColumnCollectionsMsg replaces the column's collections-lane state.
// App pushes it after the sessions model consumes a collections update.
type SessionColumnCollectionsMsg struct {
	Collections []SessionColumnCollection
	ActiveID    string
	Loading     bool
	Loaded      bool
	Err         error
}

// SessionColumnFetchCollectionsMsg asks App to fetch the collections list
// through the sessions model (lazy, once on entering the collections lane).
type SessionColumnFetchCollectionsMsg struct{}

// SessionColumnModel renders the shell's session column (master C6).
type SessionColumnModel struct {
	styles *Styles

	sessions []types.Session
	selected int  // index into sessions; -1 = nothing selected
	focused  bool // keyboard focus (Tab cycle); keeps the active lane tab primary

	lane    sessionColumnLane
	laneKey string

	collections         []SessionColumnCollection
	collectionsActiveID string
	collectionsSelected int // index into collections; -1 = none
	collectionsLoading  bool
	collectionsLoaded   bool
	collectionsErr      error
}

// NewSessionColumnModel builds the session column. cfg is accepted for the
// shell's uniform sub-model constructor signature; the lane key comes from
// keybindings.sessions.lane (default `c`).
func NewSessionColumnModel(styles *Styles, cfg *ClientConfig) *SessionColumnModel {
	if styles == nil {
		styles = DefaultStyles()
	}
	laneKey := defaultColumnLaneKey
	if cfg != nil && cfg.Keybindings.Sessions.Lane != "" {
		laneKey = cfg.Keybindings.Sessions.Lane
	}
	// A lane key reserved by the shell (Tab/Shift+Tab/Esc) or by the
	// column's own navigation (arrows/h/j/k/l, enter) would be pre-empted
	// or would shadow navigation (A-06/D-12); fall back to the default.
	switch laneKey {
	case KeyTab, "shift+tab", KeyEsc, KeyEnter, KeyUp, KeyDown, KeyLeft, KeyRight,
		"h", "j", "k", "l":
		laneKey = defaultColumnLaneKey
	}
	return &SessionColumnModel{
		styles:              styles,
		selected:            -1,
		collectionsSelected: -1,
		lane:                columnLaneSessions,
		laneKey:             laneKey,
	}
}

// sessionColumnRowKind distinguishes the row shapes the column emits.
type sessionColumnRowKind int8

const (
	sessionColumnHeaderRow sessionColumnRowKind = iota
	sessionColumnFilterRow
	sessionColumnRuleRow
	sessionColumnGroupRow
	sessionColumnSessionRow
	sessionColumnCollectionRow
	sessionColumnCollectionMetaRow
)

// sessionColumnRow is one laid-out line of the column. Layout is derived
// from the active lane's data alone (never from width/height), so View and
// HandleClick map row offsets to sessions/collections through the same
// computation.
type sessionColumnRow struct {
	kind       sessionColumnRowKind
	session    int    // index into sessions (session rows only)
	collection int    // index into collections (collection rows only)
	label      string // group / filter label
}

// Update consumes the session list broadcast (SessionListMsg) and the
// collections state push (SessionColumnCollectionsMsg). Errors leave the
// previous rows in place; a clean list replaces them and preserves the
// selection by session id, falling back to the first session.
func (m *SessionColumnModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case SessionListMsg:
		if msg.Err != nil {
			return nil
		}
		prevID := m.selectedID()
		m.sessions = append(m.sessions[:0], msg.Sessions...)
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
	case SessionColumnCollectionsMsg:
		m.applyCollections(msg)
	}
	return nil
}

// applyCollections replaces the collections-lane state, preserving the
// collection selection by id and clamping it into range.
func (m *SessionColumnModel) applyCollections(msg SessionColumnCollectionsMsg) {
	prevID := ""
	if m.collectionsSelected >= 0 && m.collectionsSelected < len(m.collections) {
		prevID = m.collections[m.collectionsSelected].ID
	}
	m.collections = append(m.collections[:0], msg.Collections...)
	m.collectionsActiveID = msg.ActiveID
	m.collectionsLoading = msg.Loading
	m.collectionsLoaded = msg.Loaded
	m.collectionsErr = msg.Err
	m.collectionsSelected = -1
	if prevID != "" {
		for i := range m.collections {
			if m.collections[i].ID == prevID {
				m.collectionsSelected = i
				break
			}
		}
	}
	if len(m.collections) == 0 {
		m.collectionsSelected = -1
	} else if m.collectionsSelected < 0 {
		m.collectionsSelected = 0
	}
}

// Lane returns the active lane name: "sessions" or "collections".
func (m *SessionColumnModel) Lane() string { return m.lane.String() }

// LaneKey returns the configured lane-toggle key (default `c`).
func (m *SessionColumnModel) LaneKey() string {
	if m.laneKey == "" {
		return defaultColumnLaneKey
	}
	return m.laneKey
}

// CycleLane moves the lane by delta with wrap (two lanes, so ±1 toggles
// either way). Entering the collections lane returns the lazy fetch command
// once — until a collections fetch has landed or one is in flight.
func (m *SessionColumnModel) CycleLane(delta int) tea.Cmd {
	n := int(columnLaneCount)
	next := ((int(m.lane)+delta)%n + n) % n
	return m.setLane(sessionColumnLane(next))
}

// ToggleLane flips sessions <-> collections (the `c` lane key).
func (m *SessionColumnModel) ToggleLane() tea.Cmd {
	if m.lane == columnLaneSessions {
		return m.setLane(columnLaneCollections)
	}
	return m.setLane(columnLaneSessions)
}

// ShowSessions makes the sessions lane active (idempotent; ctrl+x s).
func (m *SessionColumnModel) ShowSessions() tea.Cmd {
	return m.setLane(columnLaneSessions)
}

// ShowCollections makes the collections lane active (idempotent; ctrl+x c).
// Entering the lane arms the lazy fetch command the first time.
func (m *SessionColumnModel) ShowCollections() tea.Cmd {
	return m.setLane(columnLaneCollections)
}

// setLane switches lanes and arms the collections fetch the first time the
// collections lane is entered.
func (m *SessionColumnModel) setLane(l sessionColumnLane) tea.Cmd {
	if l == m.lane {
		return nil
	}
	m.lane = l
	if l == columnLaneCollections {
		if len(m.collections) > 0 && (m.collectionsSelected < 0 || m.collectionsSelected >= len(m.collections)) {
			m.collectionsSelected = 0
		}
		if !m.collectionsLoaded && !m.collectionsLoading {
			m.collectionsLoading = true
			return func() tea.Msg { return SessionColumnFetchCollectionsMsg{} }
		}
	}
	return nil
}

// MoveCollectionSelection moves the collections-lane cursor by delta and
// reports whether it moved.
func (m *SessionColumnModel) MoveCollectionSelection(delta int) bool {
	if len(m.collections) == 0 {
		return false
	}
	cur := m.collectionsSelected
	if cur < 0 {
		cur = 0
		next := cur + delta
		if next < 0 || next >= len(m.collections) {
			return false
		}
		m.collectionsSelected = next
		return true
	}
	next := cur + delta
	if next < 0 || next >= len(m.collections) {
		return false
	}
	m.collectionsSelected = next
	return true
}

// SelectedCollection returns the collection under the collections-lane
// cursor.
func (m *SessionColumnModel) SelectedCollection() (SessionColumnCollection, bool) {
	if m.collectionsSelected < 0 || m.collectionsSelected >= len(m.collections) {
		return SessionColumnCollection{}, false
	}
	return m.collections[m.collectionsSelected], true
}

// ActiveCollectionID returns the collection id filtering the sessions lane,
// or "" when unfiltered.
func (m *SessionColumnModel) ActiveCollectionID() string { return m.collectionsActiveID }

// PickCollection applies id as the active filter (empty clears it) and
// returns to the sessions lane. The sessions lane renders only sessions whose
// id is a member of the active collection.
func (m *SessionColumnModel) PickCollection(id string) {
	m.collectionsActiveID = id
	m.lane = columnLaneSessions
}

// HandleClick selects the row at column-relative cell (x, y). A click on the
// header lane tabs (sessions / collections) switches lanes (D-03); clicks on
// a group label, a collection meta line or below the list are ignored. A
// session row returns the switch command; a collection row only moves the
// collections cursor (Enter applies the pick).
func (m *SessionColumnModel) HandleClick(x, y int) tea.Cmd {
	if x < 0 || y < 0 {
		return nil
	}
	rows := m.buildRows()
	if y >= len(rows) {
		return nil
	}
	// Header row (row 0): the lane tabs sit at fixed label spans, matching
	// headerLine ("sessions" at 0-7, two-space gap, "collections" at 10-20).
	if rows[y].kind == sessionColumnHeaderRow {
		switch {
		case x < len("sessions"):
			return m.ShowSessions()
		case x >= len("sessions")+2 && x < len("sessions")+2+len("collections"):
			return m.ShowCollections()
		}
		return nil
	}
	switch rows[y].kind {
	case sessionColumnSessionRow:
		if m.lane != columnLaneSessions {
			return nil
		}
		m.selected = rows[y].session
		return sessionSwitchCmd(m.sessions[m.selected])
	case sessionColumnCollectionRow:
		if m.lane != columnLaneCollections {
			return nil
		}
		m.collectionsSelected = rows[y].collection
	}
	return nil
}

// SetFocused records whether the column holds keyboard focus.
func (m *SessionColumnModel) SetFocused(focused bool) { m.focused = focused }

// SelectedSession returns the session under the selection marker.
func (m *SessionColumnModel) SelectedSession() (types.Session, bool) {
	if m.selected < 0 || m.selected >= len(m.sessions) {
		return types.Session{}, false
	}
	return m.sessions[m.selected], true
}

// MoveSelection moves the session selection by delta session rows (group
// labels and rules are skipped) and returns the newly selected session. ok
// is false when there is no session to move to (empty list, or already at an
// edge).
func (m *SessionColumnModel) MoveSelection(delta int) (types.Session, bool) {
	idx := make([]int, 0, len(m.sessions))
	for _, row := range m.buildRows() {
		if row.kind == sessionColumnSessionRow {
			idx = append(idx, row.session)
		}
	}
	if len(idx) == 0 {
		return types.Session{}, false
	}
	cur := -1
	for i, s := range idx {
		if s == m.selected {
			cur = i
			break
		}
	}
	next := cur + delta
	if cur < 0 {
		next = 0
	}
	if next < 0 || next >= len(idx) {
		return types.Session{}, false
	}
	m.selected = idx[next]
	return m.sessions[m.selected], true
}

// sessionSwitchCmd builds the switch message for the session copy the column
// already holds, so a click or an arrow key loads the transcript with no RPC.
func sessionSwitchCmd(s types.Session) tea.Cmd {
	return func() tea.Msg {
		sess := s
		return SessionSwitchMsg{Session: &sess, SwitchToChat: true}
	}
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

// activeMembers returns the member-id set of the active collection filter,
// or nil when no filter is active (or the active id is unknown).
func (m *SessionColumnModel) activeMembers() map[string]bool {
	if m.collectionsActiveID == "" {
		return nil
	}
	for _, c := range m.collections {
		if c.ID != m.collectionsActiveID {
			continue
		}
		members := make(map[string]bool, len(c.MemberIDs))
		for _, id := range c.MemberIDs {
			members[id] = true
		}
		return members
	}
	return nil
}

// activeCollectionName returns the active collection's lowercase name, or ""
// when no filter is active.
func (m *SessionColumnModel) activeCollectionName() string {
	if m.collectionsActiveID == "" {
		return ""
	}
	for _, c := range m.collections {
		if c.ID == m.collectionsActiveID {
			return strings.ToLower(c.Name)
		}
	}
	return ""
}

// visibleSessions returns the sessions the sessions lane renders: all of
// them, or only the members of the active collection.
func (m *SessionColumnModel) visibleSessions() []types.Session {
	members := m.activeMembers()
	if members == nil {
		return m.sessions
	}
	out := make([]types.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if members[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

// laneCount is the right-aligned header count: visible sessions in the
// sessions lane, collections in the collections lane.
func (m *SessionColumnModel) laneCount() int {
	if m.lane == columnLaneCollections {
		return len(m.collections)
	}
	return len(m.visibleSessions())
}

// buildRows lays the column out top to bottom: header, the optional active
// collection filter row, the full-width bottom rule, then the active lane's
// rows.
func (m *SessionColumnModel) buildRows() []sessionColumnRow {
	rows := make([]sessionColumnRow, 0, 4+len(m.sessions)*2)
	rows = append(rows, sessionColumnRow{kind: sessionColumnHeaderRow, session: -1, collection: -1})
	if m.lane == columnLaneSessions {
		if name := m.activeCollectionName(); name != "" {
			rows = append(rows, sessionColumnRow{kind: sessionColumnFilterRow, session: -1, collection: -1, label: name})
		}
	}
	rows = append(rows, sessionColumnRow{kind: sessionColumnRuleRow, session: -1, collection: -1})

	if m.lane == columnLaneCollections {
		for i := range m.collections {
			rows = append(rows, sessionColumnRow{kind: sessionColumnCollectionRow, session: -1, collection: i})
			rows = append(rows,
				sessionColumnRow{kind: sessionColumnCollectionMetaRow, session: -1, collection: i},
				sessionColumnRow{kind: sessionColumnCollectionMetaRow, session: -1, collection: i},
			)
		}
		return rows
	}

	members := m.activeMembers()
	type sessionGroup struct {
		label    string
		sessions []int
	}
	var order []string
	groups := make(map[string]*sessionGroup)
	for i := range m.sessions {
		if members != nil && !members[m.sessions[i].ID] {
			continue
		}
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
		rows = append(rows, sessionColumnRow{kind: sessionColumnGroupRow, session: -1, collection: -1, label: g.label})
		for _, idx := range g.sessions {
			rows = append(rows, sessionColumnRow{kind: sessionColumnSessionRow, session: idx, collection: -1})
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
	rows := m.buildRows()
	lines := make([]string, 0, height)
	contentRows := 0
	for _, row := range rows {
		if len(lines) >= height {
			break
		}
		switch row.kind {
		case sessionColumnHeaderRow:
			lines = append(lines, m.headerLine(width))
		case sessionColumnFilterRow:
			lines = append(lines, m.filterLine(row.label, width))
		case sessionColumnRuleRow:
			lines = append(lines, m.ruleLine(width))
		case sessionColumnGroupRow:
			contentRows++
			lines = append(lines, sessionColumnGroupLine(row.label, width))
		case sessionColumnSessionRow:
			contentRows++
			lines = append(lines, m.sessionLine(row.session, width))
		case sessionColumnCollectionRow:
			contentRows++
			lines = append(lines, m.collectionLines(row.collection, width)...)
		case sessionColumnCollectionMetaRow:
			// Emitted together with its collection row above.
		}
	}
	if contentRows == 0 && len(lines) < height {
		if text := m.emptyStateText(); text != "" {
			lines = append(lines, m.styles.PanelHeader.Render(fitCells(text, width)))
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

// emptyStateText is the lowercase placeholder for an empty lane. The
// collections lane never paints "no collections" before the fetch has landed
// (audit E-04): loading and error states say what they are.
func (m *SessionColumnModel) emptyStateText() string {
	if m.lane == columnLaneCollections {
		switch {
		case m.collectionsErr != nil:
			return "collections: " + strings.ToLower(m.collectionsErr.Error())
		case m.collectionsLoading || !m.collectionsLoaded:
			return "loading collections"
		default:
			return "no collections"
		}
	}
	if name := m.activeCollectionName(); name != "" {
		return "no sessions in " + name
	}
	return "no sessions"
}

// headerLine renders the header row: the two lane tabs (active styled like
// the panel's active tab, inactive muted) on the left, the lane count
// right-aligned, padded to width on the surface fill.
func (m *SessionColumnModel) headerLine(width int) string {
	count := strconv.Itoa(m.laneCount())
	countW := ansi.StringWidth(count)
	tabs := []struct {
		name string
		lane sessionColumnLane
	}{
		{"sessions", columnLaneSessions},
		{"collections", columnLaneCollections},
	}
	var b strings.Builder
	leftW := 0
	for i, t := range tabs {
		if i > 0 {
			b.WriteString(m.styles.PanelTab.Render("  "))
			leftW += 2
		}
		st := m.styles.PanelTab
		if m.lane == t.lane {
			st = m.styles.PanelTabActive
			if m.focused {
				// Focused column (D-04): the active lane tab is underlined
				// so the pane that owns the keys is visible.
				st = st.Underline(true)
			}
		}
		b.WriteString(st.Render(t.name))
		leftW += ansi.StringWidth(t.name)
	}
	left := b.String()
	gap := width - leftW - countW - 1
	if gap < 0 {
		// Absurdly narrow: keep the tabs, drop the count.
		if ansi.StringWidth(left) > width {
			return ansi.Truncate(left, width, "")
		}
		return fitCells(left, width)
	}
	line := left + m.styles.PanelTab.Render(strings.Repeat(" ", gap+1)) + m.styles.PanelBody.Render(count)
	if ansi.StringWidth(line) > width {
		line = ansi.Truncate(line, width, "")
	}
	return fitCells(line, width)
}

// filterLine renders the active-collection filter row shown in the sessions
// lane header while a collections filter is active: the collection name and
// the way back (left/right cycle lanes).
func (m *SessionColumnModel) filterLine(name string, width int) string {
	text := "col: " + strings.ToLower(name) + " · ←/→ lanes"
	return m.styles.PanelHeader.Render(fitCells(ellipsisCells(text, width), width))
}

// ruleLine renders the full-width header bottom rule in the border role, or
// in the primary role while the column holds focus (D-04 focus indicator).
func (m *SessionColumnModel) ruleLine(width int) string {
	if width <= 0 {
		return ""
	}
	rule := Current().Border
	if m.focused {
		rule = Current().Primary
	}
	return lipgloss.NewStyle().Foreground(rule).Background(Current().Surface).Render(strings.Repeat("─", width))
}

// sessionColumnGroupLine renders a lowercase project group label padded to
// width.
func sessionColumnGroupLine(label string, width int) string {
	plain := fitCells(label, width)
	return lipgloss.NewStyle().Bold(true).Foreground(Current().TextMuted).Render(plain)
}

// collectionLines renders one collections-lane row: the name line with the
// selection marker and the active-collection dot, then the member split and
// the derived hot/aging state.
func (m *SessionColumnModel) collectionLines(idx, width int) []string {
	if idx < 0 || idx >= len(m.collections) {
		return nil
	}
	c := m.collections[idx]
	selected := idx == m.collectionsSelected
	active := c.ID != "" && c.ID == m.collectionsActiveID

	// Unselected rows sit on the column's default background (no Surface
	// fill), matching sessionLine (D-08). A selected row paints the
	// SurfaceAlt background across ALL THREE lines so the selection reads
	// as one bar.
	marker := " "
	activeCell := " "
	nameStyle := lipgloss.NewStyle().Foreground(Current().TextPrimary)
	markerStyle := lipgloss.NewStyle().Foreground(Current().TextPrimary)
	activeStyle := nameStyle
	metaStyle := lipgloss.NewStyle().Foreground(Current().TextMuted)
	if active {
		activeCell = "●"
		activeStyle = lipgloss.NewStyle().Foreground(Current().Primary)
	}
	if selected {
		bg := Current().SurfaceAlt
		marker = railActiveMarker
		markerStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().Primary).Bold(true)
		nameStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().TextPrimary)
		activeStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().Primary)
		metaStyle = lipgloss.NewStyle().Background(bg).Foreground(Current().TextMuted)
	}

	nameW := max(width-3, 1)
	nameCell := fitCells(ellipsisCells(strings.ToLower(c.Name), nameW), nameW)
	line1 := markerStyle.Render(marker) + activeStyle.Render(activeCell) + nameStyle.Render(" "+nameCell)
	if ansi.StringWidth(line1) > width {
		line1 = ansi.Truncate(line1, width, "")
	}

	metaW := max(width-2, 1)
	line2 := metaStyle.Render("  " + fitCells(ellipsisCells(c.Members, metaW), metaW))
	line3 := metaStyle.Render("  " + fitCells(ellipsisCells(c.State, metaW), metaW))
	return []string{line1, line2, line3}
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
	name := sessionDisplayName(s)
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
	// The project group label is the human project name. The session wire
	// carries no project name, so the directory basename of the bound
	// project path (or worktree path) stands in for it. A project id is
	// a UUID: it is never a label, so a session whose only project field
	// is a UUID id groups under "unbound" instead of showing the UUID.
	for _, dir := range []string{s.ProjectPath, s.WorktreePath} {
		if dir == "" {
			continue
		}
		base := path.Base(dir)
		if base != "" && base != "." && base != "/" {
			return strings.ToLower(base)
		}
	}
	if s.ProjectID != "" && !looksLikeUUID(s.ProjectID) {
		return strings.ToLower(s.ProjectID)
	}
	return "unbound"
}

// sessionDisplayName is the row title: the session name, else its
// description, else "untitled". A UUID-looking name or description is
// treated as unset - the daemon can stamp the session id into those fields
// for unnamed sessions, and a row must never render a raw UUID.
func sessionDisplayName(s types.Session) string {
	for _, candidate := range []string{s.Name, s.Description} {
		if candidate != "" && !looksLikeUUID(candidate) && candidate != "default" {
			return candidate
		}
	}
	return "untitled"
}

// looksLikeUUID reports whether s is a canonical 8-4-4-4-12 hex UUID.
func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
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
