package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tui/tableutil"
	"github.com/bhodgens/meept/internal/tui/types"
)

// Session collections lane (session-collections C5): the sessions view gains
// a `sessions | collections` lane switch (`c` by default, overridable via
// keybindings.sessions.lane). The collections lane lists collections with
// their member count and derived hot state, picks a collection to filter
// the session feed, and hosts the `+` new-collection dialog. All UI text is
// lowercase; collection names are displayed lowercase for the same rule.
//
// F-07 (owner ruling 2026-12-29): the lane carries NO aging policy row. The
// GUI dropped its inline policy row in 19bc80c9c ("drop inline collections
// aging policy row"); the TUI matches it, so the two clients show the same
// chrome for the same lane.

// Lanes of the sessions view (C5). The numeric values are the pinned toggle
// order sessions -> collections.
const (
	laneSessions = iota
	laneCollections
)

// defaultSessionsLaneKey is the C5 default lane toggle key. Overridable via
// keybindings.sessions.lane in client.json5.
const defaultSessionsLaneKey = "c"

// Collection mirrors the C4 session.collection row shape for TUI rendering.
// AutomationIDs lists the scheduler job ids attached to the collection
// (gh#541): they count toward the lane's member total alongside MemberIDs.
type Collection struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	MemberIDs     []string `json:"member_ids"`
	AutomationIDs []string `json:"automation_ids"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

// collectionAging is the read-through snapshot of session.aging config used
// by the collections lane (derived hot state). Cached per collections fetch
// so a render never touches the filesystem.
type collectionAging struct {
	keepHotDays     int
	neverArchiveHot bool
	rollTogether    bool
}

// defaultCollectionAging is the C2 default: keep hot 90d, never archive hot
// true, roll together true.
func defaultCollectionAging() collectionAging {
	return collectionAging{keepHotDays: 90, neverArchiveHot: true, rollTogether: true}
}

// loadCollectionAging reads $MEEPT_HOME/meept.json5 through internal/config and
// resolves the C2 effective getters. Any load error falls back to the
// documented defaults - the view never fails on config.
func loadCollectionAging() collectionAging {
	def := defaultCollectionAging()
	cfg, err := config.LoadJSON5Config(config.MainConfigPath())
	if err != nil || cfg == nil {
		return def
	}
	a := cfg.Session.Aging
	out := collectionAging{
		keepHotDays:     a.KeepHotDays,
		neverArchiveHot: a.EffectiveNeverArchiveHot(),
		rollTogether:    a.EffectiveRollTogether(),
	}
	if out.keepHotDays <= 0 {
		out.keepHotDays = def.keepHotDays
	}
	return out
}

// CollectionsUpdateMsg carries the session.collection.list result plus the
// aging snapshot read alongside it.
type CollectionsUpdateMsg struct {
	Collections []Collection
	Aging       collectionAging
	Err         error
}

// CollectionCreatedMsg carries the session.collection.create result.
type CollectionCreatedMsg struct {
	Collection Collection
	Err        error
}

// CollectionJobsUpdateMsg carries the scheduler.list_jobs result for the
// new-collection dialog's automations tab (gh#541).
type CollectionJobsUpdateMsg struct {
	Jobs []types.Job
	Err  error
}

// ClearStatusMessageMsg asks the App to clear its transient status line
// (e.g. a stale "resumed session: ..." banner) after a deliberate navigation
// action such as picking a collection filter.
type ClearStatusMessageMsg struct{}

// New-collection dialog focus indices, in tab order. The picker tabs row
// (sessions | automations) sits between the search field and the picker list.
const (
	collDialogFocusName = iota
	collDialogFocusDescription
	collDialogFocusSearch
	collDialogFocusTabs
	collDialogFocusPicker
	collDialogFocusSubmit
	collDialogFocusCount
)

// New-collection dialog picker sources (gh#541).
const (
	collDialogTabSessions = iota
	collDialogTabAutomations
)

// newCollectionDialog is the C5 V1a create dialog state: name, description,
// a searchable multi-select picker over two sources (sessions and
// automations = scheduler jobs), and an `<N> selected` footer counting both.
type newCollectionDialog struct {
	active              bool
	focus               int
	name                string
	description         string
	search              string
	tab                 int
	pickerCursor        int
	selected            map[string]bool
	selectedAutomations map[string]bool
	jobs                []types.Job
	jobsErr             string
	submitting          bool
	errMsg              string
}

// newCollectionTable builds the collections-lane table with the same styling
// as the sessions table.
func newCollectionTable() table.Model {
	columns := []table.Column{
		{Title: "name", Width: 24},
		{Title: "members", Width: 24},
		{Title: "state", Width: 24},
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithFocused(true),
		table.WithHeight(10),
	)

	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(paletteColor("border")).
		BorderBottom(true).
		Bold(true).
		Foreground(paletteColor("primary"))

	s.Selected = s.Selected.
		Foreground(paletteColor("#FFFFFF")). // palette-exempt: literal kept for max-contrast white on primary
		Background(paletteColor("primary")).
		Bold(true)

	t.SetStyles(s)
	return t
}

// SetLaneKey overrides the lane toggle key (keybindings.sessions.lane). An
// empty value keeps the `c` default.
func (m *SessionsModel) SetLaneKey(laneKey string) {
	if laneKey != "" {
		m.laneKey = laneKey
	}
}

// setCollectionColumns fits the collections table columns to its viewport and
// repopulates rows from cache (resize must not blank the table).
func (m *SessionsModel) setCollectionColumns() {
	mins := []int{12, 24, 18}
	weights := []int{24, 22, 26}
	widths := tableutil.FitWidthsMin(tableutil.ContentBudget(m.collTable.Width(), len(mins)), mins, weights)

	m.collTable.SetColumns([]table.Column{
		{Title: "name", Width: widths[0]},
		{Title: "members", Width: widths[1]},
		{Title: "state", Width: widths[2]},
	})

	if len(m.collections) > 0 {
		m.updateCollectionsTable()
	}
}

// sizeCollectionTable sizes the collections table on both axes.
func (m *SessionsModel) sizeCollectionTable(width, height int) {
	tableutil.Size(&m.collTable, max(width, 1), height)
	m.setCollectionColumns()
}

// fetchCollectionsCmd loads the collections lane data and the read-through
// aging snapshot from the C4 RPC session.collection.list.
func (m *SessionsModel) fetchCollectionsCmd() tea.Cmd {
	return func() tea.Msg {
		aging := loadCollectionAging()
		if !m.rpc.IsConnected() {
			return CollectionsUpdateMsg{Aging: aging, Err: fmt.Errorf("not connected")}
		}
		raw, err := m.rpc.Call("session.collection.list", map[string]any{})
		if err != nil {
			return CollectionsUpdateMsg{Aging: aging, Err: err}
		}
		var resp struct {
			Collections []Collection `json:"collections"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return CollectionsUpdateMsg{Aging: aging, Err: fmt.Errorf("unmarshal collections: %w", err)}
		}
		if resp.Collections == nil {
			resp.Collections = []Collection{}
		}
		return CollectionsUpdateMsg{Collections: resp.Collections, Aging: aging}
	}
}

// handleCollectionsUpdate applies a landed collections fetch.
func (m *SessionsModel) handleCollectionsUpdate(msg CollectionsUpdateMsg) {
	m.collectionsLoading = false
	m.collectionsLoaded = true
	m.collectionsAging = msg.Aging
	if m.collectionsAging.keepHotDays <= 0 {
		m.collectionsAging.keepHotDays = defaultCollectionAging().keepHotDays
	}
	if msg.Err != nil {
		m.collectionsErr = msg.Err
		return
	}
	m.collectionsErr = nil
	m.collections = msg.Collections
	// The active filter collection may have vanished; clear it so the feed
	// never stays silently empty.
	if m.selectedCollectionID != "" && m.collectionByID(m.selectedCollectionID) == nil {
		m.selectedCollectionID = ""
	}
	m.updateCollectionsTable()
	if len(m.sessions) > 0 {
		m.updateSessionsTable()
	}
}

// handleCollectionCreated applies a session.collection.create result: on
// success the new collection joins the lane and the dialog closes; on error
// the dialog stays open with the message.
func (m *SessionsModel) handleCollectionCreated(msg CollectionCreatedMsg) {
	m.newCollection.submitting = false
	if msg.Err != nil {
		// E-09: dialog errors render lowercase like jobsErr and the
		// documented RPC-error rule (the HTTP/JSON-RPC message arrives
		// with its own casing).
		m.newCollection.errMsg = strings.ToLower(msg.Err.Error())
		return
	}
	m.collections = upsertCollection(m.collections, msg.Collection)
	m.newCollection = newCollectionDialog{}
	m.updateCollectionsTable()
	if len(m.sessions) > 0 {
		m.updateSessionsTable()
	}
}

func upsertCollection(list []Collection, col Collection) []Collection {
	for i := range list {
		if list[i].ID == col.ID {
			list[i] = col
			return list
		}
	}
	return append(list, col)
}

// collectionByID returns the collection with the given id, or nil.
func (m *SessionsModel) collectionByID(id string) *Collection {
	for i := range m.collections {
		if m.collections[i].ID == id {
			return &m.collections[i]
		}
	}
	return nil
}

// collectionChipsFor returns the collection names containing sessionID.
func (m *SessionsModel) collectionChipsFor(sessionID string) []string {
	var names []string
	for _, c := range m.collections {
		for _, id := range c.MemberIDs {
			if id == sessionID {
				names = append(names, c.Name)
				break
			}
		}
	}
	return names
}

// NewCollectionDialogOpen reports whether the new-collection dialog is open.
// The app shell consults this before its global non-chat escape handler so
// esc cancels the dialog instead of leaving the sessions view (gh#540).
func (m *SessionsModel) NewCollectionDialogOpen() bool {
	return m.newCollection.active
}

// ActiveCollectionFilterName returns the lowercase name of the picked
// collection filtering the session feed, or "" when the feed is unfiltered.
func (m *SessionsModel) ActiveCollectionFilterName() string {
	if m.selectedCollectionID == "" {
		return ""
	}
	if c := m.collectionByID(m.selectedCollectionID); c != nil {
		return strings.ToLower(c.Name)
	}
	return ""
}

// visibleSessions applies the picked-collection filter to the session feed.
// With no picked collection every fetched session is visible.
func (m *SessionsModel) visibleSessions() []types.Session {
	if m.selectedCollectionID == "" {
		return m.sessions
	}
	col := m.collectionByID(m.selectedCollectionID)
	if col == nil {
		return m.sessions
	}
	members := make(map[string]bool, len(col.MemberIDs))
	for _, id := range col.MemberIDs {
		members[id] = true
	}
	out := make([]types.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if members[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

// collectionState renders the C5 derived hot state for a collection:
// `hot · never archived` when never_archive_hot is effectively true, else
// `hot until <YYYY-MM-DD>` from the most recently active member
// (last_activity + keep_hot_days, UTC date). E-06: when no member session
// activity is known (an automation-only collection or a member outside the
// loaded feed) the base falls back to the collection's own updated_at /
// created_at before any n/a text — the same rule as the GUI's
// collectionDerivedState (collection.dart), which then falls back to now if
// the collection carries no timestamps either.
func (m *SessionsModel) collectionState(col Collection) string {
	if m.collectionsAging.neverArchiveHot {
		return "hot · never archived"
	}
	days := m.collectionsAging.keepHotDays
	if days <= 0 {
		days = defaultCollectionAging().keepHotDays
	}
	members := make(map[string]bool, len(col.MemberIDs))
	for _, id := range col.MemberIDs {
		members[id] = true
	}
	var newest time.Time
	found := false
	for _, s := range m.sessions {
		if !members[s.ID] {
			continue
		}
		t, ok := parseRecency(s.LastActivity)
		if ok && (!found || t.After(newest)) {
			newest = t
			found = true
		}
	}
	if !found {
		for _, ts := range []string{col.UpdatedAt, col.CreatedAt} {
			if t, ok := parseRecency(ts); ok {
				newest = t
				found = true
				break
			}
		}
	}
	if !found {
		newest = time.Now()
	}
	deadline := newest.Add(time.Duration(days) * 24 * time.Hour).UTC().Format("2006-01-02")
	return "hot until " + deadline
}

// updateCollectionsTable rebuilds the collections table rows from the cached
// list, preserving the cursor within range.
func (m *SessionsModel) updateCollectionsTable() {
	cursor := m.collTable.Cursor()
	rows := make([]table.Row, 0, len(m.collections))
	for _, c := range m.collections {
		name := strings.ToLower(c.Name)
		// E-07: the member label carries the GUI's split
		// (`N sessions · M automations`, collections_lane.dart
		// _countLabel) instead of an unlabeled "N items" total.
		sessions := len(c.MemberIDs)
		automations := len(c.AutomationIDs)
		members := fmt.Sprintf("%d sessions", sessions)
		if sessions == 1 {
			members = "1 session"
		}
		if automations > 0 {
			autoLabel := fmt.Sprintf("%d automations", automations)
			if automations == 1 {
				autoLabel = "1 automation"
			}
			members += " · " + autoLabel
		}
		rows = append(rows, table.Row{name, members, m.collectionState(c)})
	}
	tableutil.SetRows(&m.collTable, rows)
	if len(rows) == 0 {
		m.collTable.SetCursor(0)
		return
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(rows) {
		cursor = len(rows) - 1
	}
	m.collTable.SetCursor(cursor)
}

// selectedCollection returns the collection under the collections table
// cursor, or nil when the list is empty.
func (m *SessionsModel) selectedCollection() *Collection {
	idx := m.collTable.Cursor()
	if idx < 0 || idx >= len(m.collections) {
		return nil
	}
	return &m.collections[idx]
}

// toggleLane switches sessions <-> collections (C5 `c`). Switching either way
// clears the picked-collection filter; entering the collections lane reloads
// the collections list and leaves the origin filter / group mode untouched.
func (m *SessionsModel) toggleLane() tea.Cmd {
	if m.lane == laneSessions {
		m.lane = laneCollections
		m.selectedCollectionID = ""
		m.collectionsLoading = true
		return m.fetchCollectionsCmd()
	}
	m.lane = laneSessions
	m.selectedCollectionID = ""
	m.updateSessionsTable()
	return nil
}

// updateCollectionsLane handles keys while the collections lane is active.
func (m *SessionsModel) updateCollectionsLane(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "+":
		return m.openNewCollectionDialog()
	case "r":
		m.collectionsLoading = true
		return m.fetchCollectionsCmd()
	case KeyEnter:
		c := m.selectedCollection()
		if c == nil {
			return nil
		}
		if m.selectedCollectionID == c.ID {
			m.selectedCollectionID = ""
		} else {
			m.selectedCollectionID = c.ID
		}
		// Picking filters the session feed: jump to the sessions lane so the
		// filtered feed is what the user sees.
		m.lane = laneSessions
		m.updateSessionsTable()
		return func() tea.Msg {
			return ClearStatusMessageMsg{}
		}
	case "up", "down", "j", "k":
		var cmd tea.Cmd
		m.collTable, cmd = m.collTable.Update(msg)
		return cmd
	case "?":
		// E-05: the lane hint advertises `?: help`; render the sessions
		// help overlay (any next key dismisses it, per the sessions
		// showingHelp contract).
		m.showingHelp = true
		return nil
	}
	return nil
}

// openNewCollectionDialog opens the `+` new-collection dialog with a fresh
// state and fetches the scheduler jobs for its automations tab.
func (m *SessionsModel) openNewCollectionDialog() tea.Cmd {
	m.newCollection = newCollectionDialog{
		active:              true,
		focus:               collDialogFocusName,
		selected:            make(map[string]bool),
		selectedAutomations: make(map[string]bool),
	}
	return m.fetchCollectionJobsCmd()
}

// fetchCollectionJobsCmd loads the scheduler jobs through the
// scheduler.list_jobs RPC for the dialog's automations tab.
func (m *SessionsModel) fetchCollectionJobsCmd() tea.Cmd {
	return func() tea.Msg {
		if !m.rpc.IsConnected() {
			return CollectionJobsUpdateMsg{Err: fmt.Errorf("not connected")}
		}
		raw, err := m.rpc.Call("scheduler.list_jobs", nil)
		if err != nil {
			return CollectionJobsUpdateMsg{Err: err}
		}
		var resp types.JobListResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return CollectionJobsUpdateMsg{Err: fmt.Errorf("unmarshal jobs: %w", err)}
		}
		if resp.Jobs == nil {
			resp.Jobs = []types.Job{}
		}
		return CollectionJobsUpdateMsg{Jobs: resp.Jobs}
	}
}

// handleCollectionJobsUpdate applies a landed scheduler.list_jobs result to
// the open dialog. An error is shown lowercase in the dialog and leaves it
// usable; a result arriving after the dialog closed is dropped.
func (m *SessionsModel) handleCollectionJobsUpdate(msg CollectionJobsUpdateMsg) {
	if !m.newCollection.active {
		return
	}
	if msg.Err != nil {
		m.newCollection.jobsErr = strings.ToLower(msg.Err.Error())
		return
	}
	m.newCollection.jobsErr = ""
	m.newCollection.jobs = msg.Jobs
	if m.newCollection.tab == collDialogTabAutomations {
		m.clampPickerCursor()
	}
}

// pickerSessions returns the sessions the dialog picker lists, narrowed by
// the search query (case-insensitive over title, name and id).
func (m *SessionsModel) pickerSessions() []types.Session {
	q := strings.ToLower(strings.TrimSpace(m.newCollection.search))
	if q == "" {
		return m.sessions
	}
	out := make([]types.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		title := strings.ToLower(s.DisplayTitle())
		if strings.Contains(title, q) ||
			strings.Contains(strings.ToLower(s.Name), q) ||
			strings.Contains(strings.ToLower(s.ID), q) {
			out = append(out, s)
		}
	}
	return out
}

// pickerJobs returns the scheduler jobs the automations tab lists, narrowed
// by the shared search query (case-insensitive over job name and id).
func (m *SessionsModel) pickerJobs() []types.Job {
	q := strings.ToLower(strings.TrimSpace(m.newCollection.search))
	if q == "" {
		return m.newCollection.jobs
	}
	out := make([]types.Job, 0, len(m.newCollection.jobs))
	for _, j := range m.newCollection.jobs {
		if strings.Contains(strings.ToLower(j.Name), q) ||
			strings.Contains(strings.ToLower(j.ID), q) {
			out = append(out, j)
		}
	}
	return out
}

// pickerItemCount returns the row count of the active picker source.
func (m *SessionsModel) pickerItemCount() int {
	if m.newCollection.tab == collDialogTabAutomations {
		return len(m.pickerJobs())
	}
	return len(m.pickerSessions())
}

// toggleCollectionPickerTab switches the picker source between sessions and
// automations.
func (m *SessionsModel) toggleCollectionPickerTab() {
	if m.newCollection.tab == collDialogTabAutomations {
		m.newCollection.tab = collDialogTabSessions
	} else {
		m.newCollection.tab = collDialogTabAutomations
	}
	m.newCollection.pickerCursor = 0
}

// selectedSessionIDsForCreate returns the selected session ids in feed order.
func (m *SessionsModel) selectedSessionIDsForCreate() []string {
	ids := make([]string, 0, len(m.newCollection.selected))
	for _, s := range m.sessions {
		if m.newCollection.selected[s.ID] {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// selectedAutomationIDsForCreate returns the selected scheduler job ids in
// job-list order (always a non-nil slice so the RPC payload sends []).
func (m *SessionsModel) selectedAutomationIDsForCreate() []string {
	ids := make([]string, 0, len(m.newCollection.selectedAutomations))
	for _, j := range m.newCollection.jobs {
		if m.newCollection.selectedAutomations[j.ID] {
			ids = append(ids, j.ID)
		}
	}
	return ids
}

func trimLastRune(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return string(r[:len(r)-1])
}

// dialogRune extracts a single printable rune from a key press, or "" when
// the key is not text input.
func dialogRune(msg tea.KeyPressMsg) string {
	if msg.Text != "" {
		return msg.Text
	}
	s := msg.String()
	if len(s) == 1 && s[0] >= 32 && s[0] < 127 {
		return s
	}
	return ""
}

// updateNewCollectionDialog handles every key while the dialog is active.
func (m *SessionsModel) updateNewCollectionDialog(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case KeyEsc:
		m.newCollection = newCollectionDialog{}
		return nil
	case KeyTab:
		m.newCollection.focus = (m.newCollection.focus + 1) % collDialogFocusCount
		m.clampPickerCursor()
		return nil
	case "shift+tab":
		m.newCollection.focus = (m.newCollection.focus + collDialogFocusCount - 1) % collDialogFocusCount
		m.clampPickerCursor()
		return nil
	case "backspace":
		switch m.newCollection.focus {
		case collDialogFocusName:
			m.newCollection.name = trimLastRune(m.newCollection.name)
		case collDialogFocusDescription:
			m.newCollection.description = trimLastRune(m.newCollection.description)
		case collDialogFocusSearch:
			m.newCollection.search = trimLastRune(m.newCollection.search)
			m.newCollection.pickerCursor = 0
		}
		return nil
	case KeyEnter:
		switch m.newCollection.focus {
		case collDialogFocusName:
			m.newCollection.focus = collDialogFocusDescription
		case collDialogFocusDescription:
			m.newCollection.focus = collDialogFocusSearch
		case collDialogFocusSearch:
			m.newCollection.focus = collDialogFocusTabs
			m.clampPickerCursor()
		case collDialogFocusTabs:
			// Enter on the picker tabs row toggles the active source.
			m.toggleCollectionPickerTab()
		default: // picker or submit action: create
			return m.submitNewCollection()
		}
		return nil
	}

	// Space on the picker tabs row also toggles the active source (gh#541).
	if m.newCollection.focus == collDialogFocusTabs && (key == " " || key == "space") {
		m.toggleCollectionPickerTab()
		return nil
	}

	// Picker navigation and multi-select.
	if m.newCollection.focus == collDialogFocusPicker {
		switch key {
		case "up", "k":
			if m.newCollection.pickerCursor > 0 {
				m.newCollection.pickerCursor--
			}
			return nil
		case "down", "j":
			m.newCollection.pickerCursor++
			m.clampPickerCursor()
			return nil
		case " ", "space":
			if m.newCollection.tab == collDialogTabAutomations {
				if m.newCollection.selectedAutomations == nil {
					m.newCollection.selectedAutomations = make(map[string]bool)
				}
				list := m.pickerJobs()
				if idx := m.newCollection.pickerCursor; idx >= 0 && idx < len(list) {
					id := list[idx].ID
					if m.newCollection.selectedAutomations[id] {
						delete(m.newCollection.selectedAutomations, id)
					} else {
						m.newCollection.selectedAutomations[id] = true
					}
				}
				return nil
			}
			if m.newCollection.selected == nil {
				m.newCollection.selected = make(map[string]bool)
			}
			list := m.pickerSessions()
			if idx := m.newCollection.pickerCursor; idx >= 0 && idx < len(list) {
				id := list[idx].ID
				if m.newCollection.selected[id] {
					delete(m.newCollection.selected, id)
				} else {
					m.newCollection.selected[id] = true
				}
			}
			return nil
		}
		// Typing in the picker narrows the searchable list (C5).
		if r := dialogRune(msg); r != "" {
			m.newCollection.search += r
			m.newCollection.pickerCursor = 0
			return nil
		}
		return nil
	}

	// Text fields: name / description / search.
	if r := dialogRune(msg); r != "" {
		switch m.newCollection.focus {
		case collDialogFocusName:
			m.newCollection.name += r
		case collDialogFocusDescription:
			m.newCollection.description += r
		case collDialogFocusSearch:
			m.newCollection.search += r
			m.newCollection.pickerCursor = 0
		}
	}
	return nil
}

// clampPickerCursor keeps the picker cursor inside the active source's
// filtered list.
func (m *SessionsModel) clampPickerCursor() {
	n := m.pickerItemCount()
	if n == 0 {
		m.newCollection.pickerCursor = 0
		return
	}
	if m.newCollection.pickerCursor < 0 {
		m.newCollection.pickerCursor = 0
	}
	if m.newCollection.pickerCursor >= n {
		m.newCollection.pickerCursor = n - 1
	}
}

// submitNewCollection validates the name and issues session.collection.create.
func (m *SessionsModel) submitNewCollection() tea.Cmd {
	name := strings.TrimSpace(m.newCollection.name)
	if name == "" {
		m.newCollection.errMsg = "name required"
		return nil
	}
	if m.newCollection.submitting {
		return nil
	}
	m.newCollection.submitting = true
	m.newCollection.errMsg = ""
	params := map[string]any{
		"name":           name,
		"description":    strings.TrimSpace(m.newCollection.description),
		"session_ids":    m.selectedSessionIDsForCreate(),
		"automation_ids": m.selectedAutomationIDsForCreate(),
	}
	return func() tea.Msg {
		raw, err := m.rpc.Call("session.collection.create", params)
		if err != nil {
			return CollectionCreatedMsg{Err: err}
		}
		var resp struct {
			Collection Collection `json:"collection"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return CollectionCreatedMsg{Err: fmt.Errorf("unmarshal collection: %w", err)}
		}
		if resp.Collection.ID == "" {
			return CollectionCreatedMsg{Err: fmt.Errorf("create collection returned no id")}
		}
		return CollectionCreatedMsg{Collection: resp.Collection}
	}
}

// renderLaneHeader renders the C5 lane readout `sessions | collections` with
// the active lane marked and the collection count. Kept as one contiguous
// styled string so the literal readout survives in rendered content.
func (m *SessionsModel) renderLaneHeader() string {
	activeLane := "sessions"
	if m.lane == laneCollections {
		activeLane = "collections"
	}
	text := fmt.Sprintf("sessions | collections  (active: %s)  (%d)", activeLane, len(m.collections))
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary")).
		Render(text)
}

// renderCollectionsLane renders the collections lane: lane header,
// collections table (or a loading/error state) and a lowercase key hint.
// F-07: no aging policy row — the GUI removed its inline policy row on the
// 2026-12-29 owner ruling and the TUI lane matches it.
func (m *SessionsModel) renderCollectionsLane() string {
	var b strings.Builder
	b.WriteString(m.renderLaneHeader())
	b.WriteString("\n")

	// E-04: a failed refresh over a warm cache keeps the cached rows but
	// says the refresh failed (previously the error only rendered when the
	// cache was empty and a warm failure was invisible). A refresh with a
	// warm cache also shows a short in-flight note.
	if m.collectionsErr != nil && len(m.collections) > 0 {
		b.WriteString(lipgloss.NewStyle().
			Foreground(paletteColor("error")).
			Render("refresh failed: " + types.TruncateString(m.collectionsErr.Error(), max(m.width-16, 20))))
		b.WriteString("\n")
	} else if m.collectionsLoading && m.collectionsLoaded {
		b.WriteString(lipgloss.NewStyle().
			Foreground(paletteColor("textMuted")).
			Italic(true).
			Render("refreshing..."))
		b.WriteString("\n")
	}
	b.WriteString("\n")

	tableStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("border")).
		MaxWidth(max(m.width-2, 1))

	var body string
	switch {
	case m.collectionsLoading && !m.collectionsLoaded:
		// E-04: first fetch in flight — never paint the empty state (or
		// imply no collections exist) before the list has landed.
		body = lipgloss.NewStyle().
			Foreground(paletteColor("textMuted")).
			Italic(true).
			Padding(1, 2).
			Render("loading collections...")
	case m.collectionsErr != nil && len(m.collections) == 0:
		body = lipgloss.NewStyle().
			Foreground(paletteColor("error")).
			Padding(1, 2).
			Render("error: " + types.TruncateString(m.collectionsErr.Error(), max(m.width-16, 20)))
	case len(m.collections) == 0:
		body = lipgloss.NewStyle().
			Foreground(paletteColor("textMuted")).
			Italic(true).
			Padding(1, 2).
			Render("no collections. press + to create one.")
	default:
		body = m.collTable.View()
	}
	b.WriteString(tableStyle.Render(body))
	b.WriteString("\n\n")

	// The collections lane carries its own key hint (all lowercase). E-08:
	// the lane key comes from config (keybindings.sessions.lane), never a
	// hardcoded "c".
	laneKey := m.laneKey
	if laneKey == "" {
		laneKey = defaultSessionsLaneKey
	}
	collHint := fmt.Sprintf("+: new collection | enter: filter sessions | %s: lane | r: refresh | up/down: navigate | ?: help", laneKey)
	b.WriteString(lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(max(m.width, 1)).
		MaxWidth(max(m.width, 1)).
		Render(collHint))
	return b.String()
}

// renderNewCollectionDialog renders the C5 `new collection` dialog (name,
// description, searchable multi-select session picker, `<N> selected` footer)
// reusing the detail modal's double-border overlay pattern.
func (m *SessionsModel) renderNewCollectionDialog() string {
	modalWidth := min(max(m.width-8, 30), 80)

	modalStyle := lipgloss.NewStyle().
		Border(lipgloss.DoubleBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(1, 2).
		Width(modalWidth)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary")).
		MarginBottom(1)

	labelStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(14)

	valueStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textPrimary"))

	focusValueStyle := lipgloss.NewStyle().
		Foreground(paletteColor("primary")).
		Bold(true)

	mutedStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Italic(true)

	errStyle := lipgloss.NewStyle().
		Foreground(paletteColor("error")).
		Italic(true)

	fieldRow := func(label, value, placeholder string, focused bool) string {
		marker := "  "
		vStyle := valueStyle
		if focused {
			marker = "> "
			vStyle = focusValueStyle
		}
		shown := value
		if shown == "" {
			shown = mutedStyle.Render(placeholder)
		} else {
			shown = vStyle.Render(shown)
		}
		return marker + labelStyle.Render(label) + shown
	}

	var content strings.Builder
	content.WriteString(titleStyle.Render("new collection"))
	content.WriteString("\n\n")

	content.WriteString(fieldRow("name:", m.newCollection.name, "(required)", m.newCollection.focus == collDialogFocusName))
	content.WriteString("\n")
	content.WriteString(fieldRow("description:", m.newCollection.description, "(optional)", m.newCollection.focus == collDialogFocusDescription))
	content.WriteString("\n")
	content.WriteString(fieldRow("search:", m.newCollection.search, "(filter sessions / automations)", m.newCollection.focus == collDialogFocusSearch))
	content.WriteString("\n")

	// Picker tabs row (gh#541): sits between the search field and the list;
	// space or enter toggles sessions <-> automations.
	tabsMarker := "  "
	tabsStyle := valueStyle
	if m.newCollection.focus == collDialogFocusTabs {
		tabsMarker = "> "
		tabsStyle = focusValueStyle
	}
	tabLine := "[sessions] | automations"
	if m.newCollection.tab == collDialogTabAutomations {
		tabLine = "sessions | [automations]"
	}
	content.WriteString(tabsMarker + labelStyle.Render("tabs:") + tabsStyle.Render(tabLine))
	content.WriteString("\n")
	if m.newCollection.jobsErr != "" {
		content.WriteString(errStyle.Render("automations error: " + m.newCollection.jobsErr))
		content.WriteString("\n")
	}
	content.WriteString("\n")

	if m.newCollection.tab == collDialogTabAutomations {
		content.WriteString(labelStyle.Render("automations:"))
	} else {
		content.WriteString(labelStyle.Render("sessions:"))
	}
	content.WriteString("\n")

	type dialogPickerRow struct {
		label    string
		selected bool
	}
	var rows []dialogPickerRow
	if m.newCollection.tab == collDialogTabAutomations {
		for _, j := range m.pickerJobs() {
			label := strings.ToLower(j.Name)
			if label == "" {
				label = strings.ToLower(j.ID)
			}
			rows = append(rows, dialogPickerRow{label: label, selected: m.newCollection.selectedAutomations[j.ID]})
		}
	} else {
		for _, s := range m.pickerSessions() {
			rows = append(rows, dialogPickerRow{label: strings.ToLower(s.DisplayTitle()), selected: m.newCollection.selected[s.ID]})
		}
	}

	if len(rows) == 0 {
		empty := "  no sessions"
		if m.newCollection.tab == collDialogTabAutomations {
			empty = "  no automations"
		}
		content.WriteString(mutedStyle.Render(empty))
		content.WriteString("\n")
	} else {
		m.clampPickerCursor()
		// Cap the visible window at 8 rows, scrolling around the cursor.
		const pickerWindow = 8
		start := 0
		if m.newCollection.pickerCursor >= pickerWindow {
			start = m.newCollection.pickerCursor - pickerWindow + 1
		}
		end := min(start+pickerWindow, len(rows))
		for i := start; i < end; i++ {
			row := rows[i]
			box := "[ ]"
			if row.selected {
				box = "[x]"
			}
			marker := "  "
			if m.newCollection.focus == collDialogFocusPicker && i == m.newCollection.pickerCursor {
				marker = "> "
			}
			line := marker + box + " " + types.TruncateString(row.label, max(modalWidth-12, 12))
			if marker == "> " {
				content.WriteString(focusValueStyle.Render(line))
			} else {
				content.WriteString(valueStyle.Render(line))
			}
			content.WriteString("\n")
		}
	}

	selectedCount := len(m.newCollection.selected) + len(m.newCollection.selectedAutomations)
	content.WriteString("\n")
	content.WriteString(mutedStyle.Render(fmt.Sprintf("%d selected", selectedCount)))
	content.WriteString("\n")

	if m.newCollection.errMsg != "" {
		content.WriteString(errStyle.Render(m.newCollection.errMsg))
		content.WriteString("\n")
	}

	submitMarker := "  "
	submitStyle := valueStyle
	if m.newCollection.focus == collDialogFocusSubmit {
		submitMarker = "> "
		submitStyle = focusValueStyle
	}
	content.WriteString(submitMarker + submitStyle.Render("create collection"))
	content.WriteString("\n\n")

	footerStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Italic(true)
	content.WriteString(footerStyle.Render("tab: next field | space: select | space/enter on tabs: switch source | enter: next field (create on picker or submit) | esc: cancel"))

	return modalStyle.Render(content.String())
}
