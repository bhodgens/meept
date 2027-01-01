package models

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/tableutil"
	"github.com/bhodgens/meept/internal/tui/types"
)

// SessionSwitchToChatMsg signals a session switch that also switches view to chat.
type SessionSwitchToChatMsg struct {
	Session *types.Session
}

// ArchiveSessionRequestedMsg signals a request to archive (or unarchive) a session.
// When Archived is true the session is soft-archived; when false it is restored.
// Handled by App.Update which dispatches the RPC call via RPCClient.ArchiveSession.
type ArchiveSessionRequestedMsg struct {
	SessionID   string
	SessionName string
	Archived    bool
}

// DeleteSessionRequestedMsg signals a permanent delete request (shift+D).
// Handled by App.Update which dispatches the existing SessionDeleteMsg flow.
type DeleteSessionRequestedMsg struct {
	SessionID   string
	SessionName string
}

// SessionTraceRequestedMsg signals a dispatch-trace fetch for the
// selected session (09-cli-affordances task 6, key `t`). The model runs
// the fetch itself and lands the rows as SessionTraceUpdateMsg.
type SessionTraceRequestedMsg struct {
	SessionID string
}

// SessionTraceUpdateMsg carries the session.dispatch_trace rows for a
// session (or the fetch error). Rendered in the sessions detail pane as
// the routing-evidence block.
type SessionTraceUpdateMsg struct {
	SessionID string
	Entries   []dispatchTraceRow
	Err       error
}

// SessionsModel is a full-screen model for browsing sessions with a detail pane.
type SessionsModel struct {
	rpc          SessionsRPCClient
	sessions     []types.Session
	plans        []types.PlanExtended // Plans for the selected session
	table        table.Model
	selected     *types.Session
	width        int
	height       int
	detailWidth  int // outer width of the right-hand detail pane, from SetSize
	loading      bool
	plansLoading bool
	err          error
	plansErr     error // Error from fetching plans for selected session

	// Origin filter + group modes (session-origin-views C4).
	// originFilterMode selects the origin allow-list sent to
	// session.list (filterHuman default); groupMode selects the tree
	// bucket axis (groupProject default). showMore holds per-bucket
	// visible caps, reset on every refresh. The cycle/group keys are
	// config-overridable (Keybindings.Sessions) with the documented
	// "o"/"g" defaults.
	originFilterMode int
	groupMode        int
	showMore         map[string]int
	originKey        string
	groupKey         string

	// Dispatch-trace surfacing (09-cli-affordances task 6): rows fetched
	// via session.dispatch_trace for the selected session, plus the
	// fetch error and loading flag. Shown in the detail pane.
	trace          []dispatchTraceRow
	traceErr       error
	traceLoading   bool
	traceSessionID string // session the current trace rows belong to

	// Lineage summary (session-fidelity C-E4): ancestors/children fetched
	// via session.lineage for the selected session.
	lineageAncestors []types.SessionRef
	lineageChildren  []types.SessionRef
	lineageErr       error
	lineageLoading   bool
	lineageSessionID string

	// UI state
	showingDetail bool
	showingHelp   bool

	// Collections lane state (session-collections C5): lane switch
	// sessions <-> collections (`c`), cached collections list, read-through
	// aging snapshot, picked-collection feed filter, and the `+` dialog.
	lane                 int
	laneKey              string
	collections          []Collection
	collectionsAging     collectionAging
	collectionsLoading   bool
	collectionsLoaded    bool
	collectionsErr       error
	selectedCollectionID string
	collTable            table.Model
	newCollection        newCollectionDialog

	// Project-grouped tree state. collapsed holds C2 buckets whose children
	// are hidden; the remaining fields are derived from the last row build
	// and map table rows (which include group headers) back to sessions.
	collapsed    map[string]bool
	rowSessions  []*types.Session // nil for group header rows
	rowBuckets   []string         // namespaced bucket of each rendered row
	rowKinds     []int8           // rowKind{Session,Header,ShowMore} per row
	headerRows   map[string]int   // bucket -> row index of its group header
	showMoreRows map[string]int   // bucket -> row index of its show-more row
}

// Group modes (session-origin-views C4): `g` cycles project -> employee ->
// agent. The numeric values are the pinned cycle order (groupMode int).
const (
	groupProject = iota
	groupEmployee
	groupAgent
	groupModeCount
)

// Origin filter modes (session-origin-views C4): `o` cycles
// all -> human -> voice -> employee -> agent -> other. The numeric values
// are the pinned cycle order (originFilterMode int).
const (
	filterAll = iota
	filterHuman
	filterVoice
	filterEmployee
	filterAgent
	filterOther
	filterModeCount
)

// filterLabels are the lowercase status-line names of the origin filters,
// indexed by originFilterMode.
var filterLabels = [filterModeCount]string{"all", "human", "voice", "employee", "agent", "other"}

// originHuman / originVoice / originEmployee / originAgent are the C1
// canonical origin sets behind the explicit filters. The "other" filter is
// NOT sent server-side: the client fetches everything and drops rows whose
// origin is in one of these sets (originKnown), so an origin value newer
// than this client still lands in "other" instead of vanishing.
var (
	originHuman    = []string{"tui", "cli", "gui"}
	originVoice    = []string{"voice"}
	originEmployee = []string{"employee"}
	originAgent    = []string{"agent"}
)

// originKnown is the union of the explicit filter sets — the client-side
// complement rule for the "other" filter.
var originKnown = map[string]bool{
	"tui": true, "cli": true, "gui": true,
	"voice": true, "employee": true, "agent": true,
}

// originAnyFor returns the session.list origin_any allow-list for a filter
// mode, or nil when the fetch must be unfiltered (modes "all" and "other"
// both fetch everything; "other" trims client-side after landing).
func originAnyFor(mode int) []string {
	switch mode {
	case filterHuman:
		return originHuman
	case filterVoice:
		return originVoice
	case filterEmployee:
		return originEmployee
	case filterAgent:
		return originAgent
	default: // filterAll, filterOther
		return nil
	}
}

// filterRowsForOther implements the C4 "other" complement: keep rows whose
// origin is not in any explicit filter set (legacy "" counts as other).
func filterRowsForOther(rows []types.Session) []types.Session {
	out := make([]types.Session, 0, len(rows))
	for _, s := range rows {
		if !originKnown[s.Origin] {
			out = append(out, s)
		}
	}
	return out
}

// SessionsRPCClient interface for the sessions model.
type SessionsRPCClient interface {
	Call(method string, params any) (json.RawMessage, error)
	// ListSessionsFiltered lists sessions whose origin is in originAny;
	// nil/empty originAny lists everything (session-origin-views C2:
	// absent origin_any = ALL).
	ListSessionsFiltered(originAny []string) (*types.SessionListResponse, error)
	IsConnected() bool
}

// SessionsUpdateMsg carries the sessions update.
type SessionsUpdateMsg struct {
	Sessions []types.Session
	Err      error
}

// SessionPlansUpdateMsg carries plans for a specific session.
type SessionPlansUpdateMsg struct {
	SessionID string
	Plans     []types.PlanExtended
	Err       error
}

// SessionLineageUpdateMsg carries the session.lineage ancestors/children
// for a session (session-fidelity C-E4).
type SessionLineageUpdateMsg struct {
	SessionID string
	Ancestors []types.SessionRef
	Children  []types.SessionRef
	Err       error
}

// OpenCreateSessionModalMsg signals a request to open the create session modal.
type OpenCreateSessionModalMsg struct{}

// NewSessionsModel creates a new sessions model.
func NewSessionsModel(rpc SessionsRPCClient) *SessionsModel {
	columns := []table.Column{
		{Title: "title", Width: 28},
		{Title: "created", Width: 12},
		{Title: "last activity", Width: 14},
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

	return &SessionsModel{
		rpc:   rpc,
		table: t,
		// C4 default view: human-origin sessions grouped by project.
		originFilterMode: filterHuman,
		originKey:        defaultSessionsOriginKey,
		groupKey:         defaultSessionsGroupKey,
		// C5 collections lane: default toggle key `c`, default aging
		// snapshot until a collections fetch lands.
		laneKey:          defaultSessionsLaneKey,
		collectionsAging: defaultCollectionAging(),
		collTable:        newCollectionTable(),
	}
}

// Default `o`/`g` keys (session-origin-views C4). `o` was NOT free
// repo-wide — Keybindings.CommandPalette.Projects binds "o" — but that
// binding lives on the chat/palette/modal key paths in app.go, which all
// resolve before the sessions view ever sees the key (app.go delegates
// non-modal keys straight to SessionsModel.Update), so "o"/"g" stay the
// documented defaults inside the sessions tab.
const (
	defaultSessionsOriginKey = "o"
	defaultSessionsGroupKey  = "g"
)

// SetViewKeys overrides the origin-filter / group-cycle keys from config
// (Keybindings.Sessions.OriginFilter / GroupMode). An empty value keeps
// the "o"/"g" default. Called by App once at construction.
func (m *SessionsModel) SetViewKeys(originKey, groupKey string) {
	if originKey != "" {
		m.originKey = originKey
	}
	if groupKey != "" {
		m.groupKey = groupKey
	}
}

// cycleOriginFilter advances the origin filter one step in the pinned C4
// cycle (all -> human -> voice -> employee -> agent -> other -> all) and
// refetches. The show-more caps reset with the fresh fetch.
func (m *SessionsModel) cycleOriginFilter() tea.Cmd {
	m.originFilterMode = (m.originFilterMode + 1) % filterModeCount
	m.showMore = nil
	return m.fetchSessions
}

// cycleGroupMode advances the group axis one step (project -> employee ->
// agent -> project). Pure re-render: the cached rows already carry
// employee_id/agents, so no refetch is needed.
func (m *SessionsModel) cycleGroupMode() {
	m.groupMode = (m.groupMode + 1) % groupModeCount
	m.showMore = nil
	m.updateSessionsTable()
}

// SetSize updates the model dimensions.
func (m *SessionsModel) SetSize(width, height int) {
	m.width = width
	m.height = height

	tableHeight := max(height-10, 5)

	// Both axes must be set: the table viewport starts at width 0, and a
	// zero-width viewport renders no rows (header only, blank body).
	detailWidth := max(width/3, 30)
	m.detailWidth = detailWidth
	// The panes join edge-to-edge (lipgloss.JoinHorizontal with no
	// separator, each carrying its own border), so the table viewport gets
	// exactly what the detail pane leaves. The old `width-detailWidth-4`
	// reserved a phantom 4-column gap that was never rendered, stealing the
	// width the date columns needed (M14). Clamped so a narrow pane cannot
	// produce a non-positive table width.
	tableWidth := max(width-detailWidth, 1)
	tableutil.Size(&m.table, tableWidth, tableHeight)
	m.setSessionsColumns()

	// Collections lane table spans the full view width (no detail pane).
	m.sizeCollectionTable(max(width-4, 1), max(height-10, 5))
}

func (m *SessionsModel) setSessionsColumns() {
	// Fitted to the viewport (tableutil.FitWidthsMin): the fixed 12+14
	// columns plus a 15-column title floor overflow a narrow pane, so
	// bubbles/table rendered a box wider than its container and truncated
	// every cell (M9).
	mins := []int{15, 12, 14}
	weights := []int{38, 12, 14}
	widths := tableutil.FitWidthsMin(tableutil.ContentBudget(m.table.Width(), len(mins)), mins, weights)

	m.table.SetColumns([]table.Column{
		{Title: "title", Width: widths[0]},
		{Title: "created", Width: widths[1]},
		{Title: "last activity", Width: widths[2]},
	})

	// Repopulate rows from cached data so resize doesn't wipe the table.
	// setSessionsColumns is called on every WindowSizeMsg; without this,
	// rows are lost and only restored when a new SessionsUpdateMsg arrives.
	if len(m.sessions) > 0 {
		m.updateSessionsTable()
	}
}

// Init initializes the sessions model. The initial fetch sets the loading
// flag so the FIRST entry renders the existing 'loading sessions...' pane
// instead of a silently blank table (parity with the GUI's LoadingOrContent
// "never blank" contract, and with the 'r' refresh path which always set
// it). Contract delta 2026-12-25: previously Init returned fetchSessions
// with loading=false, so the first paint was an empty table mid-RPC.
func (m *SessionsModel) Init() tea.Cmd {
	m.loading = true
	// Re-entering the sessions view closes any abandoned create dialog so a
	// global esc (which switches to chat before the model sees the key) can
	// never leave the dialog stuck open.
	m.newCollection = newCollectionDialog{}
	return m.fetchSessions
}

func (m *SessionsModel) fetchSessions() tea.Msg {
	if !m.rpc.IsConnected() {
		return SessionsUpdateMsg{Err: fmt.Errorf("not connected")}
	}

	// C2/C4: the sessions tab sends the active origin filter as
	// origin_any; "all"/"other" send nil (absent param = ALL rows).
	resp, err := m.rpc.ListSessionsFiltered(originAnyFor(m.originFilterMode))
	if err != nil {
		return SessionsUpdateMsg{Err: err}
	}

	return SessionsUpdateMsg{Sessions: resp.Sessions}
}

func (m *SessionsModel) fetchSessionPlans(sessionID string) tea.Cmd {
	return func() tea.Msg {
		raw, err := m.rpc.Call("plan.list_by_session", map[string]any{"session_id": sessionID})
		if err != nil {
			return SessionPlansUpdateMsg{SessionID: sessionID, Err: err}
		}

		var resp types.PlanListResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return SessionPlansUpdateMsg{SessionID: sessionID, Err: fmt.Errorf("unmarshal plans: %w", err)}
		}

		if resp.Err != "" {
			return SessionPlansUpdateMsg{SessionID: sessionID, Err: fmt.Errorf("%s", resp.Err)}
		}

		return SessionPlansUpdateMsg{SessionID: sessionID, Plans: resp.Plans}
	}
}

// fetchSessionTrace loads the dispatch-trace rows for a session through
// session.dispatch_trace (09-cli-affordances task 6, same RPC the chat
// why-this-route popover and the CLI `meept session trace` use).
func (m *SessionsModel) fetchSessionTrace(sessionID string) tea.Cmd {
	return func() tea.Msg {
		raw, err := m.rpc.Call("session.dispatch_trace", map[string]any{"session_id": sessionID})
		if err != nil {
			return SessionTraceUpdateMsg{SessionID: sessionID, Err: err}
		}

		var resp struct {
			Entries []dispatchTraceRow `json:"entries"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return SessionTraceUpdateMsg{SessionID: sessionID, Err: fmt.Errorf("unmarshal dispatch trace: %w", err)}
		}

		return SessionTraceUpdateMsg{SessionID: sessionID, Entries: resp.Entries}
	}
}

// startLineageFetch marks a lineage fetch in flight for the current
// selection and clears any stale summary from the previous session so the
// detail pane renders the loading state until the response lands.
func (m *SessionsModel) startLineageFetch() {
	m.lineageLoading = true
	m.lineageSessionID = ""
	m.lineageErr = nil
	m.lineageAncestors = nil
	m.lineageChildren = nil
}

// fetchSessionLineage loads the lineage ancestors/children for a session
// through session.lineage (session-fidelity C-E4).
func (m *SessionsModel) fetchSessionLineage(sessionID string) tea.Cmd {
	return func() tea.Msg {
		raw, err := m.rpc.Call("session.lineage", map[string]any{"session_id": sessionID})
		if err != nil {
			return SessionLineageUpdateMsg{SessionID: sessionID, Err: err}
		}
		var resp types.SessionLineageResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return SessionLineageUpdateMsg{SessionID: sessionID, Err: fmt.Errorf("unmarshal lineage: %w", err)}
		}
		return SessionLineageUpdateMsg{
			SessionID: sessionID,
			Ancestors: resp.Ancestors,
			Children:  resp.Children,
		}
	}
}

// Update handles messages for the sessions view.
func (m *SessionsModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case SessionsUpdateMsg:
		m.loading = false
		if msg.Err != nil {
			m.err = msg.Err
			return nil
		}
		m.err = nil
		if m.originFilterMode == filterOther {
			// C4 "other" = complement of the explicit sets, applied
			// client-side on an unfiltered fetch (origin values newer
			// than this client stay visible instead of vanishing).
			m.sessions = filterRowsForOther(msg.Sessions)
		} else {
			m.sessions = msg.Sessions
		}
		// Fresh list = fresh caps: per-bucket show-more counts reset on
		// every refresh (the cached row set changed).
		m.showMore = nil
		m.sortSessions()
		prevID := ""
		if m.selected != nil {
			prevID = m.selected.ID
		}
		m.updateSessionsTable()
		// Fetch plans AND lineage for the selected session — on first load
		// and when the preserved selection changed (the old row was deleted
		// or collapsed away). A refresh that keeps the same session must
		// not refetch on every poll (L14). Lineage auto-fetches alongside
		// plans so the detail pane is complete when it opens (not only
		// after pressing `t`).
		if m.selected != nil && (prevID == "" || m.selected.ID != prevID) {
			m.plansLoading = true
			m.startLineageFetch()
			// First load also primes the collections cache so feed rows can
			// carry collection chips without a per-row RPC (C5).
			if !m.collectionsLoaded {
				return tea.Batch(m.fetchSessionPlans(m.selected.ID), m.fetchSessionLineage(m.selected.ID), m.fetchCollectionsCmd())
			}
			return tea.Batch(m.fetchSessionPlans(m.selected.ID), m.fetchSessionLineage(m.selected.ID))
		}
		return nil

	case CollectionsUpdateMsg:
		m.handleCollectionsUpdate(msg)
		return nil

	case CollectionJobsUpdateMsg:
		m.handleCollectionJobsUpdate(msg)
		return nil

	case CollectionCreatedMsg:
		m.handleCollectionCreated(msg)
		return nil

	case SessionPlansUpdateMsg:
		m.plansLoading = false
		if msg.Err != nil {
			m.plansErr = msg.Err
			return nil
		}
		m.plansErr = nil
		// Only update if it's for the currently selected session
		if m.selected != nil && msg.SessionID == m.selected.ID {
			m.plans = msg.Plans
		}
		return nil

	case SessionLineageUpdateMsg:
		// Drop a stale lineage response for a session that is no longer
		// selected (a refresh can change the selection while a fetch is in
		// flight); the current selection's own response still lands.
		if m.selected == nil || msg.SessionID != m.selected.ID {
			return nil
		}
		m.lineageLoading = false
		m.lineageSessionID = msg.SessionID
		if msg.Err != nil {
			m.lineageErr = msg.Err
			m.lineageAncestors = nil
			m.lineageChildren = nil
			return nil
		}
		m.lineageErr = nil
		m.lineageAncestors = msg.Ancestors
		m.lineageChildren = msg.Children
		return nil

	case SessionTraceRequestedMsg:
		// 09-cli-affordances task 6: fetch the dispatch trace for the
		// requested session (key `t` in the sessions view).
		m.traceLoading = true
		m.traceErr = nil
		m.trace = nil
		m.lineageLoading = true
		return tea.Batch(m.fetchSessionTrace(msg.SessionID), m.fetchSessionLineage(msg.SessionID))

	case SessionTraceUpdateMsg:
		// 09-cli-affordances task 6: dispatch-trace rows landed for the
		// selected session. A stale session's rows are dropped.
		m.traceLoading = false
		if msg.Err != nil {
			m.traceErr = msg.Err
			m.trace = nil
			return nil
		}
		m.traceErr = nil
		if m.selected != nil && msg.SessionID == m.selected.ID {
			m.trace = msg.Entries
			m.traceSessionID = msg.SessionID
		}
		return nil

	case tea.KeyPressMsg:
		// Defensive normalization: a SessionsModel built without
		// NewSessionsModel (zero value) must not have an empty cycle
		// key matching no-op keys.
		if m.originKey == "" {
			m.originKey = defaultSessionsOriginKey
		}
		if m.groupKey == "" {
			m.groupKey = defaultSessionsGroupKey
		}
		if m.laneKey == "" {
			m.laneKey = defaultSessionsLaneKey
		}

		// The new-collection dialog (C5) swallows every key while open.
		if m.newCollection.active {
			return m.updateNewCollectionDialog(msg)
		}

		if m.showingDetail {
			if msg.String() == KeyEsc || msg.String() == "q" {
				m.showingDetail = false
			}
			return nil
		}

		if m.showingHelp {
			m.showingHelp = false
			return nil
		}

		// C5 lane toggle (`c` default): sessions <-> collections.
		if msg.String() == m.laneKey {
			return m.toggleLane()
		}

		// Collections lane key handling (C5 `+`, enter-to-pick, refresh,
		// navigation). The sessions lane switch below stays untouched.
		if m.lane == laneCollections {
			return m.updateCollectionsLane(msg)
		}

		switch msg.String() {
		case "n":
			// Request to create a new session - app will show input modal
			return func() tea.Msg {
				return OpenCreateSessionModalMsg{}
			}

		case "f":
			// Open the search view scoped to sessions (C4 reuse).
			return func() tea.Msg {
				return OpenSearchViewMsg{Scope: "sessions"}
			}

		case m.originKey:
			// C4: cycle the origin filter (all -> human -> voice ->
			// employee -> agent -> other) and refetch through the
			// existing refresh path.
			return m.cycleOriginFilter()

		case m.groupKey:
			// C4: cycle the group axis (project -> employee -> agent).
			// Re-renders from cached rows; no refetch needed.
			m.cycleGroupMode()
			return nil

		case "r":
			m.loading = true
			return m.fetchSessions

		case "d":
			// Archive (or unarchive) the selected session. Default trash
			// action mirrors the Flutter UI where archive is the primary
			// swipe action and permanent delete requires a long-press.
			if s := m.selectedSession(); s != nil {
				next := !s.Archived // toggle: archived → unarchive, active → archive
				name := s.Description
				if name == "" {
					name = s.Name
				}
				sessID := s.ID
				return func() tea.Msg {
					return ArchiveSessionRequestedMsg{SessionID: sessID, SessionName: name, Archived: next}
				}
			}
			return nil

		case "D":
			// Permanent delete (shift+d). Requires explicit capital to
			// avoid accidental data loss, mirroring the Flutter long-press
			// confirmation flow.
			if s := m.selectedSession(); s != nil {
				name := s.Description
				if name == "" {
					name = s.Name
				}
				sessID := s.ID
				return func() tea.Msg {
					return DeleteSessionRequestedMsg{SessionID: sessID, SessionName: name}
				}
			}
			return nil

		case "t":
			// 09-cli-affordances task 6: surface the dispatch trace for
			// the selected session (why each turn routed the way it did).
			// The request rides a message (same protocol shape as the
			// archive/delete flows); the model handles it by fetching.
			if s := m.selectedSession(); s != nil {
				sessID := s.ID
				return func() tea.Msg {
					return SessionTraceRequestedMsg{SessionID: sessID}
				}
			}
			return nil

		case "i":
			// Open the session detail modal (mirrors the GUI detail key).
			// Enter remains switch-to-chat; this is the read-only detail
			// view. Auto-fetch plans + lineage so the modal renders
			// complete without waiting for `t`.
			if s := m.selectedSession(); s != nil {
				m.selected = s
				m.showingDetail = true
				m.plansLoading = true
				m.plans = nil
				m.plansErr = nil
				m.startLineageFetch()
				return tea.Batch(m.fetchSessionPlans(s.ID), m.fetchSessionLineage(s.ID))
			}
			return nil

		case "?":
			m.showingHelp = true
			return nil

		case KeyEnter:
			// On a "show more" row the key extends that bucket's cap
			// (C4) instead of opening a session detail.
			if m.cursorIsShowMore() {
				m.expandShowMore()
				return nil
			}
			if s := m.selectedSession(); s != nil {
				// Return command that signals session switch with chat view
				return func() tea.Msg {
					return SessionSwitchToChatMsg{Session: s}
				}
			}
			return nil

		case KeyLeft:
			// Collapse the project group under the cursor (hide its children).
			m.setBucketCollapsed(m.bucketAtCursor(), true)
			return nil

		case KeyRight:
			// Right on a "show more" row extends that bucket's cap by
			// another 20 (C4); otherwise it expands the group.
			if m.cursorIsShowMore() {
				m.expandShowMore()
				return nil
			}
			// Expand the project group under the cursor (show its children).
			m.setBucketCollapsed(m.bucketAtCursor(), false)
			return nil

		case KeyEsc:
			m.selected = nil
			m.showingDetail = false
			return nil

		case "up", "down", "j", "k":
			var cmd tea.Cmd
			m.table, cmd = m.table.Update(msg)
			// The cursor indexes grouped rows (headers included), not the
			// flat sessions slice. Map through rowSessions; a header row has
			// no session and leaves m.selected unchanged.
			if s := m.selectedSession(); s != nil {
				wasSelected := m.selected
				m.selected = s
				// Fetch plans + lineage for the new selection if it changed.
				// Lineage auto-fetches with plans so the detail pane opens
				// with the children summary (not only after pressing `t`).
				if wasSelected == nil || wasSelected.ID != m.selected.ID {
					m.plansLoading = true
					m.plans = nil
					m.plansErr = nil
					m.startLineageFetch()
					return tea.Batch(m.fetchSessionPlans(m.selected.ID), m.fetchSessionLineage(m.selected.ID))
				}
			}
			return cmd
		}
	}

	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return cmd
}

// archivedRowStyle dims archived session rows. Applied per-cell since
// bubbles/table has no per-row style API. Rebuilt per call so it always
// tracks the active palette — including after a live theme swap (leaf 06
// ApplyTheme); the former sync.OnceValue froze the first-use theme forever.
func archivedRowStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(paletteColor("textMuted"))
}

func (m *SessionsModel) updateSessionsTable() {
	// L14: preserve the selected session id across rebuilds (refresh and
	// resize) — the agents panel's cursor-preservation discipline. An
	// unconditional GotoTop + reselect-first yanked the user's selection
	// back to the first session on every poll.
	prevID := ""
	if s := m.selectedSession(); s != nil {
		prevID = s.ID
	} else if m.selected != nil {
		prevID = m.selected.ID
	}

	tree := m.buildSessionTreeRows()
	m.rowSessions = tree.sessions
	m.rowBuckets = tree.buckets
	m.rowKinds = tree.kinds
	m.headerRows = tree.headers
	m.showMoreRows = tree.showMoreRows

	tableutil.SetRows(&m.table, tree.rows)

	// Restore the cursor to the row carrying the previously selected
	// session; fall back to the first session row only when it is absent
	// (deleted, or hidden inside a collapsed bucket). Header rows are
	// non-selectable, so a fresh list parks on the first child session:
	// existing key handlers (d/D/enter) act on the cursor target, and
	// leaving it on a header would make a freshly loaded list inert.
	m.selected = nil
	if prevID != "" {
		for i, s := range m.rowSessions {
			if s != nil && s.ID == prevID {
				m.selected = s
				m.table.SetCursor(i)
				return
			}
		}
	}
	for i, s := range m.rowSessions {
		if s != nil {
			m.selected = s
			m.table.SetCursor(i)
			break
		}
	}
}

func (m *SessionsModel) formatTime(timestamp string) string {
	if timestamp == "" {
		return StatusNA
	}
	if t, err := time.Parse(time.RFC3339, timestamp); err == nil {
		return t.Format("Jan 02 15:04")
	}
	if len(timestamp) > 8 {
		return types.TruncateString(timestamp[len(timestamp)-8:], 8)
	}
	return timestamp
}

func (m *SessionsModel) formatTimeRelative(timestamp string) string {
	if timestamp == "" {
		return StatusNA
	}
	if t, err := time.Parse(time.RFC3339, timestamp); err == nil {
		return formatRelativeTime(t)
	}
	return types.TruncateString(timestamp, 14)
}

// formatRelativeTime returns a human-readable relative time string.
func formatRelativeTime(t time.Time) string {
	diff := time.Since(t)

	if diff < time.Minute {
		return "just now"
	}
	if diff < time.Hour {
		mins := int(diff.Minutes())
		return fmt.Sprintf("%dm ago", mins)
	}
	if diff < 24*time.Hour {
		hours := int(diff.Hours())
		return fmt.Sprintf("%dh ago", hours)
	}
	if diff < 7*24*time.Hour {
		days := int(diff.Hours() / 24)
		return fmt.Sprintf("%dd ago", days)
	}
	if diff < 30*24*time.Hour {
		weeks := int(diff.Hours() / 24 / 7)
		return fmt.Sprintf("%dw ago", weeks)
	}

	return t.Format("Jan 2")
}

// Rows returns the sessions in the order the view renders them: the
// grouped tree's session rows, one entry per visible session (a session
// grouped under several buckets in agent mode appears once, at its first
// position). Before the first table build — or when the tree holds no
// session rows — it falls back to the stored filtered list so the shell's
// session column still has rows to show.
func (m *SessionsModel) Rows() []types.Session {
	if m == nil {
		return nil
	}
	if len(m.rowSessions) == 0 {
		return append([]types.Session(nil), m.sessions...)
	}
	rows := make([]types.Session, 0, len(m.rowSessions))
	seen := make(map[string]struct{}, len(m.rowSessions))
	for _, s := range m.rowSessions {
		if s == nil {
			continue
		}
		if _, dup := seen[s.ID]; dup {
			continue
		}
		seen[s.ID] = struct{}{}
		rows = append(rows, *s)
	}
	return rows
}

// Collections returns a copy of the cached collections list (C5 lane) so the
// shell column can render the collections lane without touching the RPC.
func (m *SessionsModel) Collections() []Collection {
	if m == nil {
		return nil
	}
	return append([]Collection(nil), m.collections...)
}

// ActiveCollectionID returns the picked collection filter id, or "" when no
// collection filter is active.
func (m *SessionsModel) ActiveCollectionID() string {
	if m == nil {
		return ""
	}
	return m.selectedCollectionID
}

// SetActiveCollection sets (or clears, id "") the picked collection filter
// and re-renders the cached session feed. Unknown ids are ignored so the
// filter can never point at a vanished collection.
func (m *SessionsModel) SetActiveCollection(id string) {
	if m == nil {
		return
	}
	if id != "" && m.collectionByID(id) == nil {
		return
	}
	m.selectedCollectionID = id
	m.updateSessionsTable()
}

// CollectionsLoading reports whether a collections fetch is in flight.
func (m *SessionsModel) CollectionsLoading() bool {
	return m != nil && m.collectionsLoading
}

// CollectionsLoaded reports whether at least one collections fetch has landed.
func (m *SessionsModel) CollectionsLoaded() bool {
	return m != nil && m.collectionsLoaded
}

// CollectionsErr returns the last collections fetch error, if any.
func (m *SessionsModel) CollectionsErr() error {
	if m == nil {
		return nil
	}
	return m.collectionsErr
}

// FetchCollections kicks a session.collection.list fetch and marks the list
// loading (lazy entry point for the shell column's collections lane).
func (m *SessionsModel) FetchCollections() tea.Cmd {
	if m == nil {
		return nil
	}
	m.collectionsLoading = true
	return m.fetchCollectionsCmd()
}

// CollectionState exposes the derived hot/aging state text for a collection
// (single source of truth: collectionState).
func (m *SessionsModel) CollectionState(col Collection) string {
	if m == nil {
		return ""
	}
	return m.collectionState(col)
}

// SelectedIndex returns the selected session's index in Rows() order, or -1
// when nothing is selected.
func (m *SessionsModel) SelectedIndex() int {
	if m == nil || m.selected == nil {
		return -1
	}
	for i, s := range m.Rows() {
		if s.ID == m.selected.ID {
			return i
		}
	}
	return -1
}

// selectedSession returns the session under the table cursor, or nil when the
// cursor is on a group header (or out of range). With the grouped tree the
// table row index no longer maps 1:1 to m.sessions, so the derived
// rowSessions slice is the source of truth.
func (m *SessionsModel) selectedSession() *types.Session {
	idx := m.table.Cursor()
	if idx < 0 || idx >= len(m.rowSessions) {
		return nil
	}
	return m.rowSessions[idx]
}

// parseRecency parses a session recency stamp (fixed-width RFC3339Nano
// from the store, or the legacy second-precision shape from older rows —
// time.Parse(RFC3339Nano) accepts both). ok=false when the field is
// empty or unparseable; callers treat that as zero-time (oldest).
func parseRecency(ts string) (t time.Time, ok bool) {
	if ts == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// sortSessions sorts sessions by designation priority, then by last activity.
// Archived sessions always sort to the bottom of their respective group
// (designated vs. non-designated), mirroring the Flutter _sessionSort.
func (m *SessionsModel) sortSessions() {
	sort.SliceStable(m.sessions, func(i, j int) bool {
		// Archived sessions sink to the bottom regardless of other fields.
		iArchived := m.sessions[i].Archived
		jArchived := m.sessions[j].Archived
		if iArchived != jArchived {
			return !iArchived
		}

		iDesig := m.sessions[i].Designation
		jDesig := m.sessions[j].Designation

		// Sessions with designation come first
		if iDesig != nil && jDesig == nil {
			return true
		}
		if iDesig == nil && jDesig != nil {
			return false
		}
		if iDesig != nil && jDesig != nil {
			// Both have designation, sort by priority
			priorityOrder := map[string]int{"urgent": 0, "high": 1, "normal": 2, "low": 3}
			iPriority := priorityOrder[iDesig.Priority]
			jPriority := priorityOrder[jDesig.Priority]
			if iPriority != jPriority {
				return iPriority < jPriority
			}
			// Same priority, sort by status
			statusOrder := map[string]int{"requires_approval": 0, "waiting_human": 1, "human_responded": 2, "bot_thinking": 3}
			return statusOrder[iDesig.Status] < statusOrder[jDesig.Status]
		}

		// No designation, sort by last activity (most recent first).
		// Issue #173: compare PARSED times, not the raw strings. The
		// store writes fixed-width RFC3339Nano, but time.Time JSON
		// marshaling trims trailing fraction zeros on the wire
		// (".500000000Z" arrives as ".5Z"), and 'Z' (0x5A) sorts above
		// any digit, so a string compare inverts same-second order for
		// exactly the sessions this row-0 contract is about.
		iAct, iOK := parseRecency(m.sessions[i].LastActivity)
		jAct, jOK := parseRecency(m.sessions[j].LastActivity)
		if iOK && jOK {
			if !iAct.Equal(jAct) {
				return iAct.After(jAct)
			}
			// Exact tie (same instant, or both legacy rows stamped in
			// one second pre-migration): break on created_at (newer
			// first), then id (ascending) for full determinism —
			// row 0 must never depend on fetch order.
			iCreated, iCOK := parseRecency(m.sessions[i].CreatedAt)
			jCreated, jCOK := parseRecency(m.sessions[j].CreatedAt)
			if iCOK && jCOK && !iCreated.Equal(jCreated) {
				return iCreated.After(jCreated)
			}
			return m.sessions[i].ID < m.sessions[j].ID
		}
		// Unparseable/empty stamps fall back to the legacy string
		// compare (valid stamps always take the parsed path above).
		return m.sessions[i].LastActivity > m.sessions[j].LastActivity
	})
}
