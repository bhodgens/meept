// Package tui — agents_panel.go implements the Bubbletea panel for AI
// employees (Phase 9 of the AI Employee Design spec,
// docs/superpowers/specs/2026-06-23-ai-employee-design.md §"TUI").
//
// The panel surfaces four sub-views (list, detail, approval queue, audit
// findings) behind a single Model. It follows the same pattern as
// internal/tui/models/plans.go: a table plus a detail preview, with
// loading/error/empty render states.
//
// RPC methods consumed (spec §"RPC"):
//   - agents.roster            -> unified roster (bots + employees + agents)
//   - agents.get               -> single employee (drill-in)
//   - agents.goals.list        -> active goals w/ health
//   - agents.audit.list        -> recent findings by severity
//   - agents.goals.approve     -> approve a tier-2 plan
//   - agents.goals.reject      -> reject a tier-2 plan (requires reason)
//   - agents.audit.resolve     -> resolve finding as false_positive
//   - agents.pause / resume    -> runtime control
package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/tableutil"
)

// agentsSubView identifies which sub-view of the agents panel is active.
type agentsSubView int

const (
	agentsViewList      agentsSubView = iota // default: agents list
	agentsViewDetail                         // drill-in: constitution / goals / audit / state
	agentsViewApprovals                      // tier-2 plans awaiting user signoff
	agentsViewAudit                          // severity-colored audit findings
	agentsViewGoals                          // goal list w/ health for the selected employee
	agentsViewRuns                           // execution results (bot/employee)
)

// AgentsPanel is the Bubbletea Model for the employees panel.
//
// It is constructed by App and embeds an RPCClient for daemon calls.
// All rendering uses the same lipgloss styles and lowercase-text rule as
// the rest of the TUI (CLAUDE.md UI convention).
type AgentsPanel struct {
	rpc AgentsRPCClient

	// Data caches (populated by RPC fetches).
	agents []AgentSummary

	// execColumn mirrors showExec() at the last column fit: the exec column
	// exists only when some cached agent references an acp executor
	// (updateAgentsTable refits columns when this flips).
	execColumn bool

	// voiceColumn mirrors showVoice() at the last column fit: the voice
	// column exists only when some cached agent carries voice_legs
	// (updateAgentsTable refits columns when either flips).
	voiceColumn bool

	// Currently selected agent ID (drives the detail view).
	selectedID string

	// Detail snapshot fetched on drill-in.
	detail *AgentDetail

	// Cached goals for the selected employee (drives the goals sub-view).
	goals []AgentGoal

	// UI state.
	subView agentsSubView
	table   table.Model
	// goalsTable backs the goals sub-view (key 4): one row per goal for the
	// selected employee, health-colored. Sized on both axes via tableutil.Size
	// alongside the main table (see the table invariant in AGENTS.md).
	goalsTable table.Model
	// runsTable backs the runs sub-view (key 5): one row per execution-result
	// frame (bot.result / employee.result), newest first, capped at 30 rows.
	// Live-events-only by design (issue #160): the panel shows runs that
	// arrive while the TUI is attached, not a historical backfill.
	runsTable table.Model
	runs      []AgentRun
	width     int
	height    int

	// countdownTick gates the 30s countdown refresh (quotaCountdownTickMsg):
	// while any agent is quota-hit the panel re-renders its cached episode
	// data so the "quota resets in Nh Mm" badge stays live. Leaf 08 Task 2
	// contract: countdown updates on the TUI's tick.
	countdownTick bool

	// supervisorCategories caches the event-sourced C-RS5 supervisor
	// category per agent id (supervisorStateMsg <- agent.model_escalated).
	// The agents.roster rows carry no supervisor_category key (the roster
	// RPC serves no such field), so the bughunt C-5 merge rule applies:
	// the event sets the cache, and every roster apply re-stamps the
	// cached categories back onto the fresh rows (merge, not overwrite).
	// An empty string in the cache CLEARS the agent's element — a
	// non-supervisor escalation payload legitimately carries no key, and
	// the App path forwards category "" exactly to express that clear.
	supervisorCategories map[string]string

	loading bool
	err     error

	// runsErr is the last execution-history poll error (L2). The runs
	// sub-view renders it as a lowercase error line - GUI parity with
	// state.error - while keeping the last good page; a successful poll
	// clears it. Kept separate from p.err so a runs failure never
	// repaints the agents list's error state.
	runsErr error

	// Runs poll-chain guards (M2, pattern d298c74c / EventStream). A
	// one-shot tea.Tick cannot be retracted once armed, so entry stamps
	// a generation into the tick and every handler drops superseded
	// generations; the inflight flag stops a second fetch landing while
	// one RPC is already running. runsTickPending tracks the armed tick
	// so a response never arms a competing second chain.
	runsMu           sync.Mutex
	runsGeneration   uint64
	runsInflight     bool
	runsTickPending  bool
	runsPollInterval time.Duration // zero = 5s; tests shorten it
}

// AgentsRPCClient is the small interface App satisfies via *RPCClient.
// Declared here so tests can inject a stub.
type AgentsRPCClient interface {
	Call(method string, params any) (json.RawMessage, error)
	IsConnected() bool
}

// AgentSummary is the row model used by the agents list. It mirrors the
// fields the daemon returns for agents.roster (C1 RosterEntry) plus a few
// values (drift, findings, last invocation) that the manager computes from
// local state and that the roster rows do not carry.
type AgentSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
	// Type is the C1 roster tier discriminator: "agent" | "bot" |
	// "employee". ActiveCount is the number of live episodes/plans for the
	// row (C1 active_count).
	Type        string  `json:"type"`
	ActiveCount int     `json:"active_count"`
	Status      string  `json:"status"` // running | paused | error | stopped | quota_wait
	Tier        string  `json:"tier"`   // tier_1_reactive | tier_2_propose | tier_3_autonomous
	DriftScore  float64 `json:"drift_score"`
	// ExecutorAgent names the acp-backed registry agent whose loop this
	// employee's GoalLoop EXECUTE turns route through (acp-employees
	// phase 3 display parity; mirrors bot.BotDefinition.ExecutorAgent,
	// JSON key executor_agent). Empty = default local executor.
	ExecutorAgent  string    `json:"executor_agent,omitempty"`
	DailyCostCents int       `json:"daily_cost_cents"`
	FindingsCount  int       `json:"findings_count"`
	LastInvocation time.Time `json:"last_invocation"`
	// Quota episode state (optional — when absent, rendering is unchanged).
	// QuotaWaitUntil comes from the agent.quota_wait event's unblock_at;
	// QuotaModel is the primary model that hit the quota (event model_id);
	// QuotaBlocked means the 24h max-wait escalation fired (hard stop);
	// QuotaFallbackModel is the fallback model carrying work while the
	// primary provider waits out its quota reset.
	// QuotaWaitClass is the parked-turn class from the leaf 04 event
	// payload ("quota"|"throttle"; "" legacy) — it selects the wait label
	// via QuotaWaitLabel. QuotaWaitReason is the I-M8 reason key
	// ("quota_wait"|"throttle_wait"|"throttle_resumed"|"throttle_give_up";
	// "" on legacy events) — a give-up renders the give-up badge instead
	// of a wait label.
	QuotaWaitUntil     *time.Time `json:"quota_wait_until,omitempty"`
	QuotaModel         string     `json:"quota_model,omitempty"`
	QuotaBlocked       bool       `json:"quota_blocked,omitempty"`
	QuotaFallbackModel string     `json:"quota_fallback_model,omitempty"`
	QuotaWaitClass     string     `json:"quota_wait_class,omitempty"`
	QuotaWaitReason    string     `json:"quota_wait_reason,omitempty"`
	// SupervisorCategory is the C-RS5 supervisor escalation marker
	// (refusal-supervisor 03/02 UI parity) sourced from the additive
	// supervisor_category payload key on the agent.model_escalated
	// event. Empty = no supervisor element renders (non-supervisor
	// escalations keep the existing status render untouched).
	SupervisorCategory string `json:"supervisor_category,omitempty"`
	// VoiceLegs is the C1 roster voice_legs key (voice-agent-visibility):
	// the voice.employee_leg bindings for this row, in config order.
	// Empty for agents without voice legs — the panel then renders no
	// voice column at all (contract C2, R5). Decoded via the local twin
	// struct below so the panel keeps its no-internal/rpc-import style.
	VoiceLegs []agentVoiceLeg `json:"voice_legs,omitempty"`
}

// agentVoiceLeg mirrors the C1 RosterVoiceLeg wire shape (json tags only;
// same twin pattern AgentSummary uses for the roster).
type agentVoiceLeg struct {
	Leg      string `json:"leg"`
	TTSVoice string `json:"tts_voice,omitempty"`
	Haru     *bool  `json:"haru,omitempty"`
}

// AgentDetail is the drill-in payload. Combines the employee definition
// with its constitution summary, active goals, and recent findings.
type AgentDetail struct {
	Agent          AgentSummary   `json:"agent"`
	Purpose        string         `json:"purpose"`
	Charter        string         `json:"charter"`
	Never          []string       `json:"never"`
	ToolsAllowed   []string       `json:"tools_allowed"`
	ToolsForbidden []string       `json:"tools_forbidden"`
	RiskCeiling    string         `json:"risk_ceiling"`
	EscalatesTo    []string       `json:"escalates_to"`
	ActiveGoals    []AgentGoal    `json:"active_goals"`
	RecentFindings []AgentFinding `json:"recent_findings"`
}

// AgentGoal mirrors employee.Goal for wire transport.
type AgentGoal struct {
	ID           string     `json:"id"`
	Title        string     `json:"title"`
	Mandate      string     `json:"mandate"`
	State        string     `json:"state"`  // active | paused | retired
	Health       string     `json:"health"` // healthy | at_risk | broken | unknown
	ActivePlanID string     `json:"active_plan_id,omitempty"`
	LastAssessed time.Time  `json:"last_assessed"`
	Gate         *AgentGate `json:"gate,omitempty"`
}

// AgentGate is the completion check shown on a goal row.
type AgentGate struct {
	Command           string `json:"command"`
	TimeoutSeconds    int    `json:"timeout_seconds"`
	SkipWhenUnchanged bool   `json:"skip_when_unchanged"`
}

// AgentFinding mirrors employee.AuditFinding for wire transport.
type AgentFinding struct {
	ID           string     `json:"id"`
	EmployeeID   string     `json:"employee_id"`
	Severity     string     `json:"severity"` // info | warning | critical
	Checkpoint   string     `json:"checkpoint"`
	ViolatedRule string     `json:"violated_rule,omitempty"`
	Evidence     string     `json:"evidence,omitempty"`
	DetectedAt   time.Time  `json:"detected_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
	Resolution   string     `json:"resolution,omitempty"`
	DriftScore   float64    `json:"drift_score,omitempty"`
}

// AgentRun is one execution-result frame (bot.result or employee.result).
// Tier is derived from the topic name; the wire payload carries no discriminator.
type AgentRun struct {
	// ID is the durable store row id (execution_store.go ExecutionRun.ID,
	// json "id"). Non-zero on rows decoded from a server page; zero on
	// live bus frames, which carry no store id yet. A persisted row's
	// identity is this id, never its timestamp.
	ID         int64
	Topic      string
	Tier       string
	AgentID    string
	Status     string
	Output     string
	TokensUsed int
	Error      string
	DurationMS int64
	StopReason string
	TriggerRef string
	SessionID  string
	Timestamp  time.Time
}

// parseAgentRun decodes one bot.result/employee.result payload map into an
// AgentRun. ok is false for other topics, for non-map payloads, and for
// payloads without the two required wire fields (agent_id, status).
func parseAgentRun(topic string, payload any) (AgentRun, bool) {
	r := AgentRun{Topic: topic}
	switch topic {
	case "bot.result":
		r.Tier = "bot"
	case "employee.result":
		r.Tier = "employee"
	default:
		return AgentRun{}, false
	}
	m, ok := payload.(map[string]any)
	if !ok {
		return AgentRun{}, false
	}
	str := func(k string) string {
		v, _ := m[k].(string)
		return v
	}
	r.AgentID = str("agent_id")
	r.Status = str("status")
	r.Output = str("output")
	r.Error = str("error")
	r.StopReason = str("stop_reason")
	r.TriggerRef = str("trigger_ref")
	r.SessionID = str("session_id")
	switch v := m["tokens_used"].(type) {
	case float64:
		r.TokensUsed = int(v)
	case int:
		r.TokensUsed = v
	case int64:
		r.TokensUsed = int(v)
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			r.TokensUsed = int(n)
		}
	}
	switch v := m["duration_ms"].(type) {
	case float64:
		r.DurationMS = int64(v)
	case int:
		r.DurationMS = int64(v)
	case int64:
		r.DurationMS = v
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			r.DurationMS = n
		}
	}
	switch v := m["timestamp"].(type) {
	case time.Time:
		r.Timestamp = v
	case string:
		if ts, parseErr := time.Parse(time.RFC3339, v); parseErr == nil {
			r.Timestamp = ts
		}
	}
	if r.Timestamp.IsZero() {
		r.Timestamp = time.Now()
	}
	return r, r.AgentID != "" && r.Status != ""
}

// executionResultMsg injects one bot.result/employee.result frame into the
// runs sub-view. Built by the app's EventStreamDataMsg handler.
type executionResultMsg struct {
	Run AgentRun
}

// executionRunsMsg carries a page of persisted runs from the
// agents.executionRuns RPC (issue #160 follow-up: stateful, server-backed
// history — survives TUI reconnect and daemon restart).
type executionRunsMsg struct {
	runs []AgentRun
	err  error
}

// executionRunsTickMsg re-polls the server while the runs sub-view is
// visible (5s cadence, self-perpetuating only in that sub-view).
type executionRunsTickMsg struct {
	// generation is runsGeneration captured when the tick was armed.
	// Handlers drop ticks from a superseded generation (sub-view exit
	// and re-entry bump it) so a stale armed timer cannot revive a
	// second poll chain.
	generation uint64
}

// runsFetchDoneMsg signals that one execution-history fetch finished,
// whatever its outcome. It clears the inflight flag on the Update
// goroutine; fetchExecutionRuns returns it wrapped in a tea.Batch with
// the page (or error) message.
type runsFetchDoneMsg struct{}

// fetchExecutionRuns pages the durable execution history (newest first).
// A second fetch landing while one RPC is in flight returns nil (M2):
// two poll chains must not double-fetch the same page.
func (p *AgentsPanel) fetchExecutionRuns() tea.Msg {
	p.runsMu.Lock()
	if p.runsInflight {
		p.runsMu.Unlock()
		return nil
	}
	p.runsInflight = true
	p.runsMu.Unlock()
	// Every exit path delivers runsFetchDoneMsg so the inflight flag
	// cannot stick after an RPC or decode failure.
	done := tea.Cmd(func() tea.Msg { return runsFetchDoneMsg{} })
	raw, err := p.rpc.Call("agents.executionRuns", map[string]any{"limit": 30})
	if err != nil {
		return tea.BatchMsg{done, func() tea.Msg { return executionRunsMsg{err: err} }}
	}
	var resp struct {
		Runs []struct {
			ID         int64  `json:"id"`
			Tier       string `json:"tier"`
			AgentID    string `json:"agent_id"`
			Status     string `json:"status"`
			Output     string `json:"output"`
			TokensUsed int    `json:"tokens_used"`
			Error      string `json:"error"`
			DurationMS int64  `json:"duration_ms"`
			StopReason string `json:"stop_reason"`
			TriggerRef string `json:"trigger_ref"`
			SessionID  string `json:"session_id"`
			CreatedAt  string `json:"created_at"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return tea.BatchMsg{done, func() tea.Msg {
			return executionRunsMsg{err: fmt.Errorf("unmarshal execution runs: %w", err)}
		}}
	}
	runs := make([]AgentRun, 0, len(resp.Runs))
	for _, r := range resp.Runs {
		ts, parseErr := time.Parse(time.RFC3339, r.CreatedAt)
		if parseErr != nil {
			// A malformed stamp degrades to now for display only; the
			// store id remains the row's identity either way.
			ts = time.Now()
		}
		runs = append(runs, AgentRun{
			ID:         r.ID,
			Topic:      r.Tier + ".result",
			Tier:       r.Tier,
			AgentID:    r.AgentID,
			Status:     r.Status,
			Output:     r.Output,
			TokensUsed: r.TokensUsed,
			Error:      r.Error,
			DurationMS: r.DurationMS,
			StopReason: r.StopReason,
			TriggerRef: r.TriggerRef,
			SessionID:  r.SessionID,
			Timestamp:  ts,
		})
	}
	return tea.BatchMsg{done, func() tea.Msg { return executionRunsMsg{runs: runs} }}
}

// maxExecutionRunsRows is the shared row ceiling for the runs sub-view: live
// frames, server pages, and reconciled pages all cap here.
const maxExecutionRunsRows = 30

// runIdentity is the composite dedup key for NOT-YET-PERSISTED live rows
// (ID == 0): live bus frames carry no store id, so their identity is
// Topic+AgentID+Status+Timestamp at the store's second precision. Persisted
// rows (ID != 0) are keyed by their store id instead - the durable history
// RPC DOES return it (execution_store.go ExecutionRun.ID, json "id").
type runIdentity struct {
	topic     string
	agentID   string
	status    string
	timestamp time.Time
}

// liveRunKey is the composite key for a not-yet-persisted live row, with the
// timestamp truncated to whole seconds in UTC - the store's precision
// (ExecutionStore.Append truncates CreatedAt). Live frames carry
// publish-time nanoseconds, so an untruncated key never matches the server
// row's second stamp and the same execution rendered twice (H1).
func liveRunKey(r AgentRun) runIdentity {
	return runIdentity{
		topic:     r.Topic,
		agentID:   r.AgentID,
		status:    r.Status,
		timestamp: r.Timestamp.UTC().Truncate(time.Second),
	}
}

// mergeLiveRuns reconciles a freshly-fetched server page with the live-only
// rows cached since the last poll. The execution projector appends a durable
// run from the bot.result/employee.result bus event in a subscriber goroutine
// (internal/activity/execution_projector.go), so a result that reaches the
// TUI just before a poll can be newer than the snapshot that poll returns.
// Replacing p.runs wholesale in that window made the live row vanish for one
// poll and reappear on the next - a visible flicker in the runs sub-view.
//
// A live row is dropped once the server page carries the same execution:
// by store id when both rows carry one, otherwise by the composite key with
// the live timestamp truncated to the store's second precision. Rows newer
// than the newest server row (maxServer) and not in the page by that
// identity are prepended in their prior newest-first order. An empty server
// page has a zero maxServer, so every live row survives. No live row newer
// => the page is returned unchanged (byte-identical).
func mergeLiveRuns(server, live []AgentRun) []AgentRun {
	var maxServer time.Time
	seenIDs := make(map[int64]struct{}, len(server))
	seenKeys := make(map[runIdentity]struct{}, len(server))
	for _, r := range server {
		if r.Timestamp.After(maxServer) {
			maxServer = r.Timestamp
		}
		if r.ID != 0 {
			seenIDs[r.ID] = struct{}{}
		}
		seenKeys[liveRunKey(r)] = struct{}{}
	}

	var preserved []AgentRun
	for _, r := range live {
		if r.Timestamp.IsZero() || !r.Timestamp.After(maxServer) {
			continue
		}
		if r.ID != 0 {
			// Both sides carry a store id: identity is the id alone.
			if _, exists := seenIDs[r.ID]; exists {
				continue
			}
		} else if _, exists := seenKeys[liveRunKey(r)]; exists {
			// Not-yet-persisted live row: composite key at the store's
			// second precision.
			continue
		}
		preserved = append(preserved, r)
	}

	if len(preserved) == 0 {
		if len(server) > maxExecutionRunsRows {
			return server[:maxExecutionRunsRows]
		}
		return server
	}

	merged := make([]AgentRun, 0, len(preserved)+len(server))
	merged = append(merged, preserved...)
	merged = append(merged, server...)
	if len(merged) > maxExecutionRunsRows {
		return merged[:maxExecutionRunsRows]
	}
	return merged
}

// scheduleExecutionRunsTick arms the next re-poll while the runs sub-view
// is open, stamped with the current generation. Idempotent: a tick already
// pending is never armed twice (M2 - entry used to start two self-
// perpetuating chains and every re-press of '5' added another).
func (p *AgentsPanel) scheduleExecutionRunsTick() tea.Cmd {
	p.runsMu.Lock()
	defer p.runsMu.Unlock()
	if p.runsTickPending {
		return nil
	}
	p.runsTickPending = true
	gen := p.runsGeneration
	interval := p.runsPollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return tea.Tick(interval, func(_ time.Time) tea.Msg {
		return executionRunsTickMsg{generation: gen}
	})
}

// setAgentsSubView switches the panel's sub-view and maintains the runs
// poll-chain lifecycle (M2): leaving the runs view advances the generation
// so any armed one-shot tick becomes stale and dies on delivery; entering
// it advances the generation too, invalidating ticks a previous visit left
// armed. A re-press of '5' while already in the runs view is a no-op.
func (p *AgentsPanel) setAgentsSubView(v agentsSubView) {
	if p.subView == v {
		return
	}
	if p.subView == agentsViewRuns || v == agentsViewRuns {
		p.runsMu.Lock()
		p.runsGeneration++
		p.runsTickPending = false
		p.runsMu.Unlock()
	}
	p.subView = v
}

// NewAgentsPanel constructs the panel with default table styling.
// The agents list starts WITHOUT the exec column: it appears only once a
// cached agent actually references an acp executor (showExec). An
// unconditional 7-to-8 column table squeezed "findings"/"last run" into
// ellipsis at narrow viewports (tui-flows e2e pin, 2026-10-25) even when
// no employee was acp-backed.
func NewAgentsPanel(rpc AgentsRPCClient) *AgentsPanel {
	columns := []table.Column{
		{Title: "id", Width: 18},
		{Title: "status", Width: 10},
		{Title: "tier", Width: 16},
		{Title: "drift", Width: 8},
		{Title: "cost", Width: 10},
		{Title: "findings", Width: 8},
		{Title: "last run", Width: 12},
		{Title: "type", Width: 10},
		{Title: "active", Width: 6},
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithFocused(true),
		table.WithHeight(10),
	)

	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(Current().Border).
		BorderBottom(true).
		Bold(true).
		Foreground(Current().Primary)
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("#FFFFFF")). // palette-exempt: max-contrast literal
		Background(Current().Primary).
		Bold(true)
	t.SetStyles(s)

	gt := table.New(
		table.WithColumns([]table.Column{
			{Title: "title", Width: 24},
			{Title: "health", Width: 10},
			{Title: "state", Width: 10},
			{Title: "plan", Width: 16},
			{Title: "gate", Width: 24},
		}),
		table.WithFocused(true),
		table.WithHeight(10),
	)
	gt.SetStyles(s)

	rt := table.New(
		table.WithColumns([]table.Column{
			{Title: "tier", Width: 10},
			{Title: "agent", Width: 18},
			{Title: "status", Width: 10},
			{Title: "stop", Width: 12},
			{Title: "tokens", Width: 8},
			{Title: "ms", Width: 9},
			{Title: "time", Width: 12},
		}),
		table.WithFocused(true),
		table.WithHeight(10),
	)
	rt.SetStyles(s)

	return &AgentsPanel{
		rpc:                  rpc,
		table:                t,
		goalsTable:           gt,
		runsTable:            rt,
		subView:              agentsViewList,
		supervisorCategories: make(map[string]string),
	}
}

// SetSize updates the panel dimensions and resizes the tables.
func (p *AgentsPanel) SetSize(width, height int) {
	p.width = width
	p.height = height
	tableHeight := max(height-12, 5)

	// Both axes must be set: the table viewport starts at width 0, and a
	// zero-width viewport renders no rows (header only, blank body).
	tableutil.Size(&p.table, width, tableHeight)
	tableutil.Size(&p.goalsTable, width, tableHeight)
	tableutil.Size(&p.runsTable, width, tableHeight)
	p.resizeColumns()
	p.resizeGoalColumns()
	p.resizeRunColumns()

	// Repopulate rows from cached data so a resize does not blank the table.
	if len(p.agents) > 0 {
		p.updateAgentsTable()
	}
	if len(p.goals) > 0 {
		p.updateGoalsTable()
	}
	if len(p.runs) > 0 {
		p.updateRunsTable()
	}
}

func (p *AgentsPanel) resizeColumns() {
	// SetColumns re-renders the installed rows, so clear them before the column
	// list changes; SetSize repopulates from the cached agents.
	p.table.SetRows([]table.Row{})

	if p.width < 30 {
		// L17: the default 9-column set sums to 98 and overflowed any
		// narrow viewport. Install a minimal id/status set fitted to the
		// budget instead; tableutil.SetRows truncates the cached 9-cell
		// rows to these columns when they are repopulated.
		cols := []table.Column{{Title: "id"}, {Title: "status"}}
		budget := max(tableutil.ContentBudget(p.table.Width(), len(cols)), 1)
		widths := clampColumnWidths(tableutil.FitWidthsMin(budget, []int{1, 1}, []int{3, 2}), budget)
		for i := range cols {
			cols[i].Width = widths[i]
		}
		p.table.SetColumns(cols)
		return
	}
	// Fitted to the viewport budget (tableutil.FitWidthsMin) rather than
	// hand-computed against p.width-10: tableutil.Size sets the table
	// viewport to width-2, so the real cell-text budget is
	// ContentBudget(viewport, 7) = width-16. The old percentage split
	// (id 22% + a fixed 52 for the rest) overflowed the bordered box at the
	// 80x24 default (mainWidth 55 -> 7 columns demanded 72 against a 39
	// budget) and bubbles/table MaxWidth-truncated every cell (M12). All
	// columns are fitted together - a leftover handed to "last run"
	// after fixing the others double-counted the space.
	mins := []int{12, 8, 8, 6, 6, 8, 8, 6, 5}
	weights := []int{22, 10, 16, 8, 10, 8, 12, 8, 6}
	cols := []table.Column{
		{Title: "id"},
		{Title: "status"},
		{Title: "tier"},
		{Title: "drift"},
		{Title: "cost"},
		{Title: "findings"},
		{Title: "last run"},
		{Title: "type"},
		{Title: "active"},
	}
	if p.showVoice() {
		// voice (contract C2) inserts BETWEEN "type" and "active" — not
		// appended like exec. The min is the length of the shortest full
		// frozen token ("vc_nicodemus", 12) + one: below that the
		// bubbles MaxWidth ellipsis eats into the voice-id prefix the
		// surfaces/parity tests assert on. Weight 8 matches the type/
		// active siblings so FitWidthsMin keeps it >= 1 at the narrowest
		// permitted panel (same M12 reasoning as the exec column).
		mins = insertInt(mins, 13, 8)
		weights = insertInt(weights, 8, 8)
		cols = insertColumn(cols, table.Column{Title: "voice"}, 8)
	}
	if p.showExec() {
		// exec carries weight 8, not its visual 5: at the narrowest permitted
		// panel (width 30 -> budget 12) FitWidthsMin's floors do not fit and it
		// falls back to pure proportional FitWidths, where a weight under
		// total/budget floored the column to width 0 - and bubbles/table skips
		// zero-width columns while the leftover redistribution pushed the sum
		// past the budget (M12 pin). Weight 8 keeps every column >= 1 there.
		mins = append(mins, 5)
		weights = append(weights, 8)
		cols = append(cols, table.Column{Title: "exec"})
	}
	widths := tableutil.FitWidthsMin(tableutil.ContentBudget(p.table.Width(), len(mins)), mins, weights)
	// FitWidthsMin's over-subscription fallback clamps zero-width columns up
	// to 1; with the roster's 9 columns at width 30 (budget 10) that clamp
	// pushes the sum to 14. Re-enforce the invariant at the single write
	// boundary: sum <= budget, every column >= 1.
	budget := max(tableutil.ContentBudget(p.table.Width(), len(mins)), 1)
	widths = clampColumnWidths(widths, budget)
	for i := range cols {
		cols[i].Width = widths[i]
	}
	p.table.SetColumns(cols)
}

// clampColumnWidths enforces the column-fit invariant at the write
// boundary: the widths sum to at most budget and every column keeps at
// least MinColumnWidth. FitWidthsMin's over-subscription fallback clamps
// zero-width columns up to 1, which can push the sum past the budget
// (M12 pin); shrink the widest shrinkable column until it fits.
func clampColumnWidths(widths []int, budget int) []int {
	for {
		sum := 0
		for _, w := range widths {
			sum += w
		}
		if sum <= budget {
			break
		}
		widest := -1
		for i, w := range widths {
			if w > tableutil.MinColumnWidth && (widest < 0 || w > widths[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			break // budget < column count; nothing left to shrink
		}
		widths[widest]--
	}
	return widths
}

// showExec reports whether the agents list should carry the exec column:
// true when ANY cached agent references an acp executor. The column is
// absent otherwise so the legacy seven-column layout (and its e2e width
// pins) stays byte-identical for fleets without acp-backed employees.
func (p *AgentsPanel) showExec() bool {
	for _, a := range p.agents {
		if strings.TrimSpace(a.ExecutorAgent) != "" {
			return true
		}
	}
	return false
}

// showVoice reports whether the agents list should carry the voice column:
// true when ANY cached agent carries at least one voice leg (C1
// voice_legs). Rows with an empty or absent voice_legs list never flip it,
// so a voice-less fleet keeps the legacy column set byte-identical (R5).
func (p *AgentsPanel) showVoice() bool {
	for _, a := range p.agents {
		if len(a.VoiceLegs) > 0 {
			return true
		}
	}
	return false
}

// voiceLegToken renders one leg's frozen C2 cell token:
// "<tts_voice>·<leg>" (U+00B7 middle dot) when tts_voice is set, bare
// "<leg>" otherwise; haru == *true appends "+haru" with no space.
func voiceLegToken(leg agentVoiceLeg) string {
	token := leg.Leg
	if leg.TTSVoice != "" {
		token = leg.TTSVoice + "·" + leg.Leg
	}
	if leg.Haru != nil && *leg.Haru {
		token += "+haru"
	}
	return token
}

// voiceCellText renders the voice column cell: every leg's token joined
// with ", " in config order (frozen C2).
func voiceCellText(legs []agentVoiceLeg) string {
	tokens := make([]string, len(legs))
	for i, leg := range legs {
		tokens[i] = voiceLegToken(leg)
	}
	return strings.Join(tokens, ", ")
}

// voiceDetailLine renders the detail-view line "voice: <tokens>" fully
// joined (no width truncation in detail). Returns "" when the agent has no
// legs so the detail view renders no line at all — executorDetailLine
// precedent.
func voiceDetailLine(legs []agentVoiceLeg) string {
	if len(legs) == 0 {
		return ""
	}
	return "voice: " + voiceCellText(legs)
}

// insertInt returns s with v inserted at index i (append when i >= len).
func insertInt(s []int, v, i int) []int {
	s = append(s, 0)
	copy(s[i+1:], s[i:])
	s[i] = v
	return s
}

// insertColumn returns cols with c inserted at index i (append when
// i >= len).
func insertColumn(cols []table.Column, c table.Column, i int) []table.Column {
	cols = append(cols, table.Column{})
	copy(cols[i+1:], cols[i:])
	cols[i] = c
	return cols
}

// resizeGoalColumns fits the goals table to the current width through the
// same tableutil path as its siblings (M12). Same clear-before-SetColumns
// discipline as resizeColumns: the goals rows are repopulated from cache by
// SetSize / the goals fetch.
func (p *AgentsPanel) resizeGoalColumns() {
	p.goalsTable.SetRows([]table.Row{})

	if p.width < 30 {
		return
	}
	// All FIVE columns fitted together against the viewport budget; the old
	// `available := p.width-10` math used the outer width and floored "gate"
	// at 8, so the columns summed past the width-2 viewport and the bordered
	// box rendered wider than its container (M12).
	mins := []int{14, 8, 8, 10, 8}
	weights := []int{30, 10, 10, 16, 20}
	widths := tableutil.FitWidthsMin(tableutil.ContentBudget(p.goalsTable.Width(), len(mins)), mins, weights)
	p.goalsTable.SetColumns([]table.Column{
		{Title: "title", Width: widths[0]},
		{Title: "health", Width: widths[1]},
		{Title: "state", Width: widths[2]},
		{Title: "plan", Width: widths[3]},
		{Title: "gate", Width: widths[4]},
	})
}

// resizeRunColumns fits the runs table to the current width through the
// same tableutil path as its siblings. Same clear-before-SetColumns
// discipline as resizeGoalColumns: the runs rows are repopulated from cache.
func (p *AgentsPanel) resizeRunColumns() {
	p.runsTable.SetRows([]table.Row{})

	if p.width < 30 {
		return
	}
	mins := []int{6, 10, 8, 8, 6, 6, 9}
	weights := []int{10, 22, 12, 14, 9, 10, 12}
	widths := tableutil.FitWidthsMin(tableutil.ContentBudget(p.runsTable.Width(), len(mins)), mins, weights)
	p.runsTable.SetColumns([]table.Column{
		{Title: "tier", Width: widths[0]},
		{Title: "agent", Width: widths[1]},
		{Title: "status", Width: widths[2]},
		{Title: "stop", Width: widths[3]},
		{Title: "tokens", Width: widths[4]},
		{Title: "ms", Width: widths[5]},
		{Title: "time", Width: widths[6]},
	})
}

// updateRunsTable rebuilds the runs-table rows from the cached runs slice.
// Rows are written through tableutil.SetRows (the table invariant).
func (p *AgentsPanel) updateRunsTable() {
	rows := make([]table.Row, len(p.runs))
	for i, r := range p.runs {
		ts := r.Timestamp.Format("15:04:05")
		rows[i] = table.Row{
			truncate(r.Tier, 8),
			truncate(r.AgentID, 20),
			truncate(r.Status, 10),
			truncate(r.StopReason, 12),
			fmt.Sprintf("%d", r.TokensUsed),
			fmt.Sprintf("%d", r.DurationMS),
			ts,
		}
	}
	tableutil.SetRows(&p.runsTable, rows)
	if n := len(rows); n > 0 {
		if cur := p.runsTable.Cursor(); cur >= 0 && cur < n {
			p.runsTable.SetCursor(cur)
		} else {
			p.runsTable.GotoTop()
		}
	}
}

// Init kicks off the initial agents.roster fetch.
func (p *AgentsPanel) Init() tea.Cmd {
	return p.fetchAgents
}

// quotaStateMsg carries a quota state update for a single agent, sourced from
// an agent.quota_wait bus event (WS type agent_progress). An empty to value
// means "clear any quota episode for this agent" (quota_cleared / back to
// running). waitClass is the leaf 04 park event's class payload
// ("quota"|"throttle"; "" for legacy events and tier refreshes) — it rides
// through to the row so the badge renders the right wait label. waitReason
// is the I-M8 reason payload ("quota_wait"|"throttle_wait"|
// "throttle_resumed"|"throttle_give_up"; "" legacy) — a give-up renders the
// give-up badge instead of a wait label.
type quotaStateMsg struct {
	agentID       string
	to            string
	waitUntil     *time.Time
	blocked       bool
	model         string
	fallbackModel string
	escalation    string // "" | warn | action_recommended | blocked (leaf 05 tier vocabulary)
	waitClass     string // "quota" | "throttle" | "" (leaf 04 park-event class)
	waitReason    string // "quota_wait" | "throttle_wait" | "throttle_resumed" | "throttle_give_up" | "" (I-M8)
}

// supervisorStateMsg carries a supervisor escalation status update for a
// single agent (refusal-supervisor 03/02 UI parity), sourced from the
// agent.model_escalated bus event (WS agent_progress lane). category ==
// "" clears the element (non-supervisor events never carry the key, so
// the existing render stays untouched).
type supervisorStateMsg struct {
	agentID  string
	category string
	reason   string
}

// quotaCountdownTickMsg re-renders quota badges so the live countdown stays
// current. Emitted on a 30s cadence only while an episode is active; the
// tick stops itself when the last episode clears.
type quotaCountdownTickMsg struct{}

// hasQuotaEpisodes reports whether any cached agent carries quota episode
// state (drives the countdown tick lifecycle).
func (p *AgentsPanel) hasQuotaEpisodes() bool {
	for i := range p.agents {
		if p.agents[i].QuotaWaitUntil != nil || p.agents[i].QuotaBlocked {
			return true
		}
	}
	return false
}

// scheduleQuotaCountdownTick starts the self-perpetuating 30s countdown
// refresh. Idempotent: the tick is armed once per episode window.
func (p *AgentsPanel) scheduleQuotaCountdownTick() tea.Cmd {
	if p.countdownTick {
		return nil
	}
	p.countdownTick = true
	return tea.Tick(30*time.Second, func(_ time.Time) tea.Msg {
		return quotaCountdownTickMsg{}
	})
}

// agentsListMsg carries the agents.roster response.
type agentsListMsg struct {
	agents []AgentSummary
	err    error
}

func (p *AgentsPanel) fetchAgents() tea.Msg {
	// C1: the unified roster returns agents, bots and employees in one
	// response keyed under "agents". The row shape (id,name,type,status,
	// active_count,daily_cost_cents,...) decodes straight into AgentSummary.
	raw, err := p.rpc.Call("agents.roster", nil)
	if err != nil {
		return agentsListMsg{err: err}
	}
	var resp struct {
		Agents []AgentSummary `json:"agents"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return agentsListMsg{err: fmt.Errorf("unmarshal agents roster: %w", err)}
	}
	return agentsListMsg{agents: resp.Agents}
}

// agentsDetailMsg carries the agents.get + goals + audit merged payload.
type agentsDetailMsg struct {
	detail *AgentDetail
	err    error
}

func (p *AgentsPanel) fetchDetail() tea.Msg {
	if p.selectedID == "" {
		return agentsDetailMsg{err: fmt.Errorf("no agent selected")}
	}

	// Fetch the employee record.
	raw, err := p.rpc.Call("agents.get", map[string]any{"id": p.selectedID})
	if err != nil {
		return agentsDetailMsg{err: fmt.Errorf("agents.get: %w", err)}
	}
	var emp struct {
		ID            string         `json:"id"`
		Name          string         `json:"name"`
		Description   string         `json:"description"`
		Enabled       bool           `json:"enabled"`
		Model         string         `json:"model,omitempty"`
		Tools         []string       `json:"tools"`
		ExecutorAgent string         `json:"executor_agent"`
		Constitution  map[string]any `json:"constitution"`
		Constraints   map[string]any `json:"constraints,omitempty"`
	}
	if err := json.Unmarshal(raw, &emp); err != nil {
		return agentsDetailMsg{err: fmt.Errorf("unmarshal agent: %w", err)}
	}

	detail := &AgentDetail{}
	detail.Agent.ID = emp.ID
	detail.Agent.Name = emp.Name
	detail.Agent.Role = emp.Description
	detail.Agent.Status = "stopped"
	detail.Agent.ExecutorAgent = emp.ExecutorAgent
	detail.ToolsAllowed = emp.Tools
	// Bughunt C-5: agents.get serves no supervisor_category, so stamp the
	// event-sourced cache onto the detail row — otherwise a drill-in (or
	// any fetchDetail refresh) would render the detail view without the
	// element until the next escalation event, the same wipe the roster
	// path had.
	detail.Agent.SupervisorCategory = p.supervisorCategories[emp.ID]

	// Pull constitution fields.
	if c, ok := emp.Constitution["purpose"].(string); ok {
		detail.Purpose = c
	}
	if c, ok := emp.Constitution["role"].(string); ok {
		detail.Agent.Role = c
	}
	if c, ok := emp.Constitution["charter"].(string); ok {
		detail.Charter = c
	}
	if c, ok := emp.Constitution["autonomy_tier"].(string); ok {
		detail.Agent.Tier = c
	}
	if c, ok := emp.Constitution["escalates_to"].([]any); ok {
		for _, v := range c {
			if s, ok := v.(string); ok {
				detail.EscalatesTo = append(detail.EscalatesTo, s)
			}
		}
	}
	if con, ok := emp.Constitution["constraints"].(map[string]any); ok {
		if v, ok := con["tools_allowed"].([]any); ok {
			for _, t := range v {
				if s, ok := t.(string); ok {
					detail.ToolsAllowed = append(detail.ToolsAllowed, s)
				}
			}
		}
		if v, ok := con["tools_forbidden"].([]any); ok {
			for _, t := range v {
				if s, ok := t.(string); ok {
					detail.ToolsForbidden = append(detail.ToolsForbidden, s)
				}
			}
		}
		if v, ok := con["never"].([]any); ok {
			for _, t := range v {
				if s, ok := t.(string); ok {
					detail.Never = append(detail.Never, s)
				}
			}
		}
		if v, ok := con["risk_ceiling"].(string); ok {
			detail.RiskCeiling = v
		}
	}

	// Fetch goals.
	rawGoals, err := p.rpc.Call("agents.goals.list", map[string]any{"employee_id": p.selectedID})
	if err == nil {
		var g struct {
			Goals []AgentGoal `json:"goals"`
		}
		if json.Unmarshal(rawGoals, &g) == nil {
			detail.ActiveGoals = g.Goals
		}
	}

	// Fetch recent audit findings (last 7 days, all severities).
	rawFindings, err := p.rpc.Call("agents.audit.list", map[string]any{
		"employee_id": p.selectedID,
		"since":       "168h",
	})
	if err == nil {
		var f struct {
			Findings []AgentFinding `json:"findings"`
		}
		if json.Unmarshal(rawFindings, &f) == nil {
			detail.RecentFindings = f.Findings
			detail.Agent.FindingsCount = len(f.Findings)
		}
	}

	return agentsDetailMsg{detail: detail}
}

// goalsListMsg carries the agents.goals.list response for the goals sub-view.
type goalsListMsg struct {
	goals []AgentGoal
	err   error
}

func (p *AgentsPanel) fetchGoals() tea.Msg {
	if p.selectedID == "" {
		return goalsListMsg{err: fmt.Errorf("no agent selected")}
	}
	raw, err := p.rpc.Call("agents.goals.list", map[string]any{
		"employee_id": p.selectedID,
	})
	if err != nil {
		return goalsListMsg{err: fmt.Errorf("agents.goals.list: %w", err)}
	}
	var resp struct {
		Goals []AgentGoal `json:"goals"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return goalsListMsg{err: fmt.Errorf("unmarshal goals: %w", err)}
	}
	return goalsListMsg{goals: resp.Goals}
}

// agentActionMsg carries the result of a pause/resume/approve/reject/resolve.
type agentActionMsg struct {
	action string
	err    error
}

func (p *AgentsPanel) pauseAgent() tea.Cmd {
	return func() tea.Msg {
		_, err := p.rpc.Call("agents.pause", map[string]any{"id": p.selectedID})
		return agentActionMsg{action: "pause", err: err}
	}
}

func (p *AgentsPanel) resumeAgent() tea.Cmd {
	return func() tea.Msg {
		_, err := p.rpc.Call("agents.resume", map[string]any{"id": p.selectedID})
		return agentActionMsg{action: "resume", err: err}
	}
}

// Update handles messages for the agents panel.
func (p *AgentsPanel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case quotaCountdownTickMsg:
		// The previously armed tick has fired — its window is over.
		p.countdownTick = false
		// Recompute the cached status cells so countdown badges reflect
		// the current time (cells are plain strings; without this pass
		// they'd be frozen at event time).
		if p.hasQuotaEpisodes() {
			p.updateAgentsTable()
			return p.scheduleQuotaCountdownTick()
		}
		return nil

	case agentsListMsg:
		p.loading = false
		if msg.err != nil {
			p.err = msg.err
			return nil
		}
		p.err = nil
		p.agents = msg.agents
		// Bughunt C-5: the roster rows carry no supervisor_category
		// (the roster RPC serves no such field), so this wholesale
		// replace would silently wipe the event-sourced element until
		// the next escalation event. Merge, not overwrite: re-stamp the
		// cached categories onto the fresh rows. Nil-safe for panels
		// constructed without NewAgentsPanel (zero-value literals in
		// older tests).
		for i := range p.agents {
			if cat, ok := p.supervisorCategories[p.agents[i].ID]; ok {
				p.agents[i].SupervisorCategory = cat
			}
		}
		p.updateAgentsTable()
		return nil

	case agentsDetailMsg:
		if msg.err != nil {
			p.err = msg.err
			// M10: agents.get is employee-only — bots and registry agents
			// fail with ErrEmployeeNotFound. Drop any stale snapshot so the
			// detail view renders the error instead of "loading agents..."
			// forever; esc still returns to the list.
			p.detail = nil
			return nil
		}
		p.err = nil
		// Bughunt C-5: agents.get serves no supervisor_category, so a
		// drill-in response would drop the event-sourced element the
		// roster row still carries (the same wipe the refresh path had).
		// Stamp from the cache before the snapshot lands; the empty
		// string is a no-op (absent cache entry), preserving the clear.
		if msg.detail != nil && msg.detail.Agent.SupervisorCategory == "" {
			msg.detail.Agent.SupervisorCategory = p.supervisorCategories[msg.detail.Agent.ID]
		}
		p.detail = msg.detail
		// Keep the goals cache in sync with the drill-in snapshot so the
		// goals sub-view renders without a separate round-trip.
		p.goals = msg.detail.ActiveGoals
		p.updateGoalsTable()
		return nil

	case goalsListMsg:
		if msg.err != nil {
			p.err = msg.err
			return nil
		}
		p.err = nil
		p.goals = msg.goals
		p.updateGoalsTable()
		return nil

	case agentActionMsg:
		if msg.err != nil {
			p.err = msg.err
		}
		// Refresh the detail view + the list.
		return tea.Batch(p.fetchDetail, p.fetchAgents)

	case executionResultMsg:
		// Live frame between polls: prepend, capped at 30 rows. The next
		// server poll reconciles against the durable history.
		p.runs = append([]AgentRun{msg.Run}, p.runs...)
		if len(p.runs) > 30 {
			p.runs = p.runs[:30]
		}
		p.updateRunsTable()
		return nil

	case executionRunsMsg:
		// Server history replaces the live-only cache (stateful surface).
		// An RPC error keeps the last good page, never blanks the view,
		// and surfaces a lowercase error line (L2, GUI state.error parity).
		if msg.err != nil {
			p.runsErr = msg.err
		} else {
			p.runsErr = nil
			// Projector lag can make the live row newer than this page;
			// carry those rows across so it does not blink for one poll.
			p.runs = mergeLiveRuns(msg.runs, p.runs)
			p.updateRunsTable()
		}
		if p.subView == agentsViewRuns {
			// Idempotent: arms the next tick only when none is pending,
			// so the entry fetch and the tick chain never double-arm.
			return p.scheduleExecutionRunsTick()
		}
		return nil

	case runsFetchDoneMsg:
		p.runsMu.Lock()
		p.runsInflight = false
		p.runsMu.Unlock()
		return nil

	case executionRunsTickMsg:
		p.runsMu.Lock()
		stale := msg.generation != p.runsGeneration
		inflight := p.runsInflight
		if !stale {
			// The armed one-shot window is over; the response handler
			// (or the fetch below) re-arms exactly one successor.
			p.runsTickPending = false
		}
		p.runsMu.Unlock()
		if stale || p.subView != agentsViewRuns {
			return nil
		}
		if inflight {
			// A fetch is already running; its executionRunsMsg handler
			// arms the next tick. Fetching again would double-poll.
			return nil
		}
		return p.fetchExecutionRuns

	case quotaStateMsg:
		// Apply the quota state update to the matching agent in the cache.
		// A quota_cleared transition (to == "" or "running") resets the
		// agent to its base status so stale episode data clears on running.
		var tickCmd tea.Cmd
		for i := range p.agents {
			if p.agents[i].ID == msg.agentID {
				switch msg.to {
				case AgentStateQuotaWait:
					p.agents[i].QuotaWaitUntil = msg.waitUntil
					p.agents[i].QuotaModel = msg.model
					p.agents[i].QuotaBlocked = false
					p.agents[i].QuotaFallbackModel = msg.fallbackModel
					p.agents[i].QuotaWaitClass = msg.waitClass
					p.agents[i].QuotaWaitReason = msg.waitReason
					p.agents[i].Status = AgentStateQuotaWait
				case AgentStateBlocked:
					// Blocked wins over wait time; keep the model info so
					// the detail view can still show what was carrying work.
					p.agents[i].QuotaBlocked = true
					p.agents[i].Status = AgentStateBlocked
					if msg.model != "" {
						p.agents[i].QuotaModel = msg.model
					}
					if msg.fallbackModel != "" {
						p.agents[i].QuotaFallbackModel = msg.fallbackModel
					}
					if msg.waitUntil != nil {
						p.agents[i].QuotaWaitUntil = msg.waitUntil
					}
				case "":
					// I-M8: a throttle give-up (wait past MaxWait, D8) is a
					// failure surface, not a parked state and not a clear.
					// It arrives with to == "" and no unblock time; store the
					// reason so the badge renders the give-up label instead of
					// a wait label. The episode fully clears on the next
					// running/resume event.
					if msg.waitReason == ReasonThrottleGiveUp {
						p.agents[i].QuotaWaitReason = msg.waitReason
						if msg.waitClass != "" {
							p.agents[i].QuotaWaitClass = msg.waitClass
						}
						p.updateAgentsTable()
						break
					}
					// Tier escalation refresh (12h warn / 20h
					// action_recommended fire with to == "" while the
					// episode is live): update the unblock time when the
					// event carries one; never wipe the episode. Only a
					// genuine clear (escalation "" AND no unblock time)
					// falls through to the reset below.
					if msg.escalation != "" || msg.waitUntil != nil {
						if msg.waitUntil != nil {
							p.agents[i].QuotaWaitUntil = msg.waitUntil
						}
						if msg.model != "" {
							p.agents[i].QuotaModel = msg.model
						}
						p.updateAgentsTable()
						break
					}
					// quota_cleared: drop episode state entirely.
					p.agents[i].QuotaWaitUntil = nil
					p.agents[i].QuotaModel = ""
					p.agents[i].QuotaBlocked = false
					p.agents[i].QuotaFallbackModel = ""
					p.agents[i].QuotaWaitClass = ""
					p.agents[i].QuotaWaitReason = ""
					p.agents[i].Status = "running"
				default:
					// quota_cleared / running: drop episode state entirely.
					p.agents[i].QuotaWaitUntil = nil
					p.agents[i].QuotaModel = ""
					p.agents[i].QuotaBlocked = false
					p.agents[i].QuotaFallbackModel = ""
					p.agents[i].QuotaWaitClass = ""
					p.agents[i].QuotaWaitReason = ""
					p.agents[i].Status = "running"
				}
				p.updateAgentsTable()
				// Episode state changed: arm the countdown tick when an
				// episode became active, and let the tick stop itself when
				// the last one clears.
				if p.hasQuotaEpisodes() {
					tickCmd = p.scheduleQuotaCountdownTick()
				} else {
					p.countdownTick = false
				}
				break
			}
		}
		return tickCmd

	case supervisorStateMsg:
		// Supervisor escalation element (refusal-supervisor 03/02
		// UI parity): store the C-RS5 category on the matching
		// agent row. An empty category clears it. Rendering joins
		// the detail-view status block; the list table keeps its
		// existing cells (element is a detail status line, not a
		// table — no tableutil sizing applies).
		//
		// Bughunt C-5: also cache the category so the next roster
		// fetch (whose rows carry no supervisor_category) merges the
		// event-sourced state back on instead of wiping it.
		if p.supervisorCategories == nil {
			p.supervisorCategories = make(map[string]string)
		}
		p.supervisorCategories[msg.agentID] = msg.category
		for i := range p.agents {
			if p.agents[i].ID == msg.agentID {
				p.agents[i].SupervisorCategory = msg.category
				break
			}
		}
		return nil

	case tea.KeyPressMsg:
		if p.subView == agentsViewDetail {
			return p.handleDetailKey(msg)
		}

		switch msg.String() {
		case "r":
			p.loading = true
			return p.fetchAgents

		case "?":
			// Toggle help is handled by the parent App for the list view;
			// here we just consume the key.
			return nil

		case "5":
			if p.subView == agentsViewRuns {
				// Already in the runs view: re-pressing must not arm
				// another fetch/tick chain (M2).
				return nil
			}
			p.setAgentsSubView(agentsViewRuns)
			p.updateRunsTable()
			// Stateful surface: pull the durable history immediately and
			// keep polling while this sub-view is open. The tick scheduler
			// is idempotent, so the fetch's response never arms a second
			// chain alongside this one.
			return tea.Batch(p.fetchExecutionRuns, p.scheduleExecutionRunsTick())

		case KeyEnter:
			// Drill into the selected agent.
			if len(p.agents) == 0 {
				return nil
			}
			idx := p.table.Cursor()
			if idx < 0 || idx >= len(p.agents) {
				return nil
			}
			p.selectedID = p.agents[idx].ID
			p.setAgentsSubView(agentsViewDetail)
			return p.fetchDetail

		case KeyEsc:
			cmd, _ := p.HandleEscape()
			return cmd

		case "1":
			p.setAgentsSubView(agentsViewList)
			return p.fetchAgents

		case "2":
			if p.selectedID == "" && len(p.agents) > 0 {
				idx := p.table.Cursor()
				if idx >= 0 && idx < len(p.agents) {
					p.selectedID = p.agents[idx].ID
				}
			}
			p.setAgentsSubView(agentsViewApprovals)
			return p.fetchDetail

		case "3":
			if p.selectedID == "" && len(p.agents) > 0 {
				idx := p.table.Cursor()
				if idx >= 0 && idx < len(p.agents) {
					p.selectedID = p.agents[idx].ID
				}
			}
			p.setAgentsSubView(agentsViewAudit)
			return p.fetchDetail

		case "4":
			// goals sub-view: one row per goal for the selected employee,
			// health-colored (parity with the Flutter goals pane).
			if p.selectedID == "" && len(p.agents) > 0 {
				idx := p.table.Cursor()
				if idx >= 0 && idx < len(p.agents) {
					p.selectedID = p.agents[idx].ID
				}
			}
			p.setAgentsSubView(agentsViewGoals)
			return p.fetchGoals

		case "up", "down", "j", "k":
			var cmd tea.Cmd
			if p.subView == agentsViewRuns {
				p.runsTable, cmd = p.runsTable.Update(msg)
			} else {
				p.table, cmd = p.table.Update(msg)
			}
			return cmd
		}
	}

	var cmd tea.Cmd
	switch p.subView {
	case agentsViewGoals:
		p.goalsTable, cmd = p.goalsTable.Update(msg)
	case agentsViewRuns:
		p.runsTable, cmd = p.runsTable.Update(msg)
	default:
		p.table, cmd = p.table.Update(msg)
	}
	return cmd
}

// OverlayActive reports whether an agents sub-view (detail, approvals, audit,
// goals, runs) owns the keys, so the app's viewport Left/Right section cycle
// leaves Left/Right to it (A-01).
func (p *AgentsPanel) OverlayActive() bool {
	return p != nil && p.subView != agentsViewList
}

// HandleEscape closes the agents panel's innermost sub-view: the detail
// drill-in (or any other sub-view) returns to the roster list. It reports
// whether a sub-view was closed; on the list itself nothing is consumed so the
// app's Esc rule leaves the agents section as it is.
func (p *AgentsPanel) HandleEscape() (tea.Cmd, bool) {
	if p.subView == agentsViewList {
		return nil, false
	}
	p.setAgentsSubView(agentsViewList)
	p.detail = nil
	return nil, true
}

func (p *AgentsPanel) handleDetailKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case KeyEsc, "q":
		cmd, _ := p.HandleEscape()
		return cmd

	case "p":
		// pause the currently selected agent.
		return p.pauseAgent()

	case "u":
		// resume (un-pause) the currently selected agent.
		return p.resumeAgent()

	case "a":
		// Approve the first pending plan (if any) on the selected agent.
		if p.detail == nil {
			return nil
		}
		for _, g := range p.detail.ActiveGoals {
			if g.ActivePlanID != "" {
				planID := g.ActivePlanID
				goalID := g.ID
				return func() tea.Msg {
					_, err := p.rpc.Call("agents.goals.approve", map[string]any{
						"goal_id": goalID,
						"plan_id": planID,
					})
					return agentActionMsg{action: "approve", err: err}
				}
			}
		}
		return nil

	case "x":
		// Reject the first pending plan (best-effort: reason is mandatory).
		if p.detail == nil {
			return nil
		}
		for _, g := range p.detail.ActiveGoals {
			if g.ActivePlanID != "" {
				planID := g.ActivePlanID
				goalID := g.ID
				return func() tea.Msg {
					_, err := p.rpc.Call("agents.goals.reject", map[string]any{
						"goal_id": goalID,
						"plan_id": planID,
						"reason":  "rejected via tui",
					})
					return agentActionMsg{action: "reject", err: err}
				}
			}
		}
		return nil

	case "f":
		// Resolve the first unresolved finding as false_positive.
		if p.detail == nil {
			return nil
		}
		for _, fnd := range p.detail.RecentFindings {
			if fnd.ResolvedAt == nil {
				id := fnd.ID
				return func() tea.Msg {
					_, err := p.rpc.Call("agents.audit.resolve", map[string]any{
						"finding_id": id,
						"resolution": "false_positive",
					})
					return agentActionMsg{action: "resolve", err: err}
				}
			}
		}
		return nil
	}
	return nil
}

// updateAgentsTable rebuilds the table rows from the cached agents slice.
func (p *AgentsPanel) updateAgentsTable() {
	// The exec and voice columns ride the rows: a fetched fleet that gained
	// (or lost) an acp-backed agent or a voice-bound employee changes the
	// column shape, so refit the columns before emitting rows. SetColumns
	// clears the rows (the resizeColumns contract), and rows are rebuilt
	// immediately below, so the clear is invisible; only refit when either
	// shape actually changes to keep the steady-state refresh cheap.
	wantExec := p.showExec()
	wantVoice := p.showVoice()
	if wantExec != p.execColumn || wantVoice != p.voiceColumn {
		p.execColumn = wantExec
		p.voiceColumn = wantVoice
		p.resizeColumns()
		if p.width < 30 {
			return
		}
	}
	rows := make([]table.Row, len(p.agents))
	for i, a := range p.agents {
		statusCell := p.statusBadge(a.Status)
		// If quota state is present, override the status cell. A stored
		// give-up reason also overrides: the give-up badge is the failure
		// surface (I-M8) even after the wait time passed.
		if a.QuotaWaitUntil != nil || a.QuotaBlocked || a.QuotaWaitReason == ReasonThrottleGiveUp {
			statusCell = p.quotaStatusBadge(a.QuotaWaitUntil, a.QuotaBlocked, a.QuotaWaitClass, a.QuotaWaitReason)
		}
		row := table.Row{
			truncate(a.ID, 18),
			statusCell,
			p.tierShort(a.Tier),
			fmt.Sprintf("%.2f", a.DriftScore),
			fmt.Sprintf("$%d.%02d", a.DailyCostCents/100, a.DailyCostCents%100),
			fmt.Sprintf("%d", a.FindingsCount),
			formatTimeAgoTime(a.LastInvocation),
			truncate(a.Type, 10),
		}
		// voice cell rides the header insert: between "type" and "active"
		// (frozen C2 order), truncate helper for width. Truncate on RUNE
		// boundaries: the token contains the 2-byte U+00B7 middle dot and
		// bubbles/table's MaxWidth cut is byte-based — a mid-rune slice
		// renders U+FFFD and breaks the contiguous "vc_nicodemus" prefix
		// the gate pins in the view.
		if p.voiceColumn {
			row = append(row, truncate(voiceCellText(a.VoiceLegs), 32))
		}
		row = append(row, fmt.Sprintf("%d", a.ActiveCount))
		if p.execColumn {
			row = append(row, executorListMarker(a.ExecutorAgent))
		}
		rows[i] = row
	}
	tableutil.SetRows(&p.table, rows)
	// Preserve the cursor across rebuilds. quota events and countdown ticks
	// rebuild rows frequently; an unconditional GotoTop would yank the
	// user's selection back to the first row each time.
	if n := len(rows); n > 0 {
		if cur := p.table.Cursor(); cur >= 0 && cur < n {
			p.table.SetCursor(cur)
		} else {
			p.table.GotoTop()
		}
	}
}

func (p *AgentsPanel) statusBadge(status string) string {
	// If the agent has quota state, delegate to quotaStatusBadge.
	style := lipgloss.NewStyle()
	switch status {
	case "running":
		style = style.Foreground(Current().Success)
	case "paused":
		style = style.Foreground(Current().Warning)
	case "error":
		style = style.Foreground(Current().ErrorC)
	case AgentStateQuotaWait:
		return style.Foreground(Current().Warning).Render(RenderAgentStatus(AgentStateQuotaWait))
	case AgentStateBlocked:
		return style.Foreground(Current().ErrorC).Render(RenderAgentStatus(AgentStateBlocked))
	default:
		style = style.Foreground(Current().TextMuted)
	}
	return style.Render(status)
}

// orTime dereferences p, returning the zero time when nil. Used so
// RenderQuotaDetailLines can accept optional wait times directly.
func orTime(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

// quotaStatusBadge returns the label for quota-related agent states (pure
// text, no styling — updateAgentsTable colors it). When waitUntil is nil and
// blocked is false the agent has no quota episode and the empty string is
// returned so rendering is unchanged (regression safety). When both wait
// time and blocked are present, the blocked label wins. waitClass is the
// park event's class wire value ("quota"|"throttle"|""): it selects
// the leaf 04 wait label ("quota_wait · reset HH:MM" vs "quota_wait ·
// throttle retry HH:MM", QuotaWaitLabel). waitReason is the I-M8 reason
// wire value ("quota_wait"|"throttle_wait"|"throttle_resumed"|
// "throttle_give_up"|""): a give-up renders the give-up badge instead of a
// wait label.
func (p *AgentsPanel) quotaStatusBadge(waitUntil *time.Time, blocked bool, waitClass, waitReason string) string {
	if blocked {
		return RenderAgentStatus(AgentStateBlocked)
	}
	// I-M8: a throttle give-up is a failure surface, not a wait — the
	// badge must not imply the agent is still parked.
	if waitReason == ReasonThrottleGiveUp {
		return QuotaWaitLabel(waitClass, waitReason, time.Time{})
	}
	if waitUntil == nil {
		return ""
	}
	return QuotaWaitLabel(waitClass, waitReason, *waitUntil)
}

// executorListMarker is the "exec" column cell for the agents list
// (acp-employees phase 3 display parity): "acp" when the employee
// references an acp-backed executor agent, "-" for the default local
// executor. Pure formatting, lowercase per the repo UI convention;
// pinned by TestExecutorListMarker.
func executorListMarker(executorAgent string) string {
	if strings.TrimSpace(executorAgent) == "" {
		return "-"
	}
	return "acp"
}

// executorDetailLine renders the detail-view executor line
// ("executor: <agent-id> (acp)"). The id is lowercased per the repo
// UI convention. Returns "" when no executor reference is set so the
// detail view renders no line at all — matching the CLI's omission.
// Pinned by TestExecutorDetailLine.
func executorDetailLine(executorAgent string) string {
	trimmed := strings.TrimSpace(executorAgent)
	if trimmed == "" {
		return ""
	}
	return "executor: " + strings.ToLower(trimmed) + " (acp)"
}

func (p *AgentsPanel) tierShort(tier string) string {
	switch tier {
	case "tier_1_reactive":
		return "t1 reactive"
	case "tier_2_propose":
		return "t2 propose"
	case "tier_3_autonomous":
		return "t3 autonomous"
	default:
		if tier == "" {
			return StatusNA
		}
		return truncate(tier, 16)
	}
}

// View renders the panel.
func (p *AgentsPanel) View() string {
	if p.subView == agentsViewDetail {
		return p.renderDetail()
	}
	if p.subView == agentsViewApprovals {
		return p.renderApprovals()
	}
	if p.subView == agentsViewAudit {
		return p.renderAudit()
	}
	if p.subView == agentsViewGoals {
		return p.renderGoals()
	}
	if p.subView == agentsViewRuns {
		return p.renderRuns()
	}

	if p.loading && len(p.agents) == 0 {
		return p.renderLoading()
	}
	if p.err != nil && len(p.agents) == 0 {
		return p.renderError()
	}

	var b strings.Builder
	b.WriteString(p.renderHeader())
	b.WriteString("\n")

	tableStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Current().Border)
	b.WriteString(tableStyle.Render(p.table.View()))
	b.WriteString("\n")

	b.WriteString(p.renderHelpHint())
	return b.String()
}

func (p *AgentsPanel) renderHeader() string {
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(Current().Primary)

	tabActive := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#FFFFFF")). // palette-exempt: max-contrast literal
		Background(Current().Primary).
		Bold(true).
		Padding(0, 1)
	tabInactive := lipgloss.NewStyle().
		Foreground(Current().TextMuted).
		Background(Current().SurfaceAlt).
		Padding(0, 1)

	header := titleStyle.Render("agents")
	tabs := []struct {
		label string
		view  agentsSubView
	}{
		{"list", agentsViewList},
		{"approvals", agentsViewApprovals},
		{"audit", agentsViewAudit},
		{"goals", agentsViewGoals},
		{"runs", agentsViewRuns},
	}
	var tabParts []string
	for _, t := range tabs {
		if p.subView == t.view {
			tabParts = append(tabParts, tabActive.Render(t.label))
		} else {
			tabParts = append(tabParts, tabInactive.Render(t.label))
		}
	}
	tabsLine := strings.Join(tabParts, " ")

	count := lipgloss.NewStyle().Foreground(Current().TextMuted).
		Render(fmt.Sprintf("(%d agents)", len(p.agents)))

	return lipgloss.JoinHorizontal(lipgloss.Left, header, "  ", tabsLine, "  ", count)
}

func (p *AgentsPanel) renderHelpHint() string {
	hintStyle := lipgloss.NewStyle().
		Foreground(Current().TextMuted).
		MarginTop(1)
	return hintStyle.Render("r: refresh | enter: details | 1: list | 2: approvals | 3: audit | 4: goals | 5: runs | esc: back")
}

func (p *AgentsPanel) renderLoading() string {
	style := lipgloss.NewStyle().
		Width(max(p.width-4, 20)).
		Align(lipgloss.Center).
		Padding(4, 0)
	return style.Render("loading agents...")
}

func (p *AgentsPanel) renderError() string {
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Current().ErrorC).
		Padding(1, 2).
		Width(max(p.width-4, 20))

	errMsg := "unknown error"
	if p.err != nil {
		errMsg = fmt.Sprintf("%v", p.err)
	}
	return style.Render(
		lipgloss.NewStyle().Foreground(Current().ErrorC).Bold(true).Render("error") +
			"\n\n" + errMsg + "\n\n" +
			lipgloss.NewStyle().Foreground(Current().TextMuted).Render("press 'r' to refresh"),
	)
}

// renderDetailError renders a failed drill-in inside the detail view
// (M10): agents.get only serves employees, so Enter on a bot or registry
// row fails. The error replaces the endless loading state; esc (or q)
// returns to the list, matching handleDetailKey.
func (p *AgentsPanel) renderDetailError() string {
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Current().ErrorC).
		Padding(1, 2).
		Width(max(p.width-4, 20))

	errMsg := "unknown error"
	if p.err != nil {
		errMsg = fmt.Sprintf("%v", p.err)
	}
	return style.Render(
		lipgloss.NewStyle().Foreground(Current().ErrorC).Bold(true).Render("error") +
			"\n\n" + errMsg + "\n\n" +
			lipgloss.NewStyle().Foreground(Current().TextMuted).Render("esc: back to list"),
	)
}

func (p *AgentsPanel) renderDetail() string {
	if p.detail == nil {
		// M10: a failed drill-in (agents.get is employee-only; bots and
		// registry agents error) must surface the failure here, not an
		// endless "loading agents..." — esc returns to the list.
		if p.err != nil {
			return p.renderDetailError()
		}
		return p.renderLoading()
	}

	d := p.detail

	modalWidth := min(max(p.width-8, 40), 100)

	modalStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Current().Primary).
		Padding(1, 2).
		Width(modalWidth)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(Current().Primary).
		MarginBottom(1)

	sectionStyle := lipgloss.NewStyle().
		Foreground(Current().Warning).
		Bold(true).
		MarginTop(1)

	labelStyle := lipgloss.NewStyle().
		Foreground(Current().TextMuted).
		Width(14)

	valueStyle := lipgloss.NewStyle().
		Foreground(Current().TextPrimary)

	var b strings.Builder

	// Title
	name := d.Agent.Name
	if name == "" {
		name = d.Agent.ID
	}
	b.WriteString(titleStyle.Render("agent: " + truncate(name, 50)))
	b.WriteString("\n\n")

	// Identity
	b.WriteString(labelStyle.Render("id:"))
	b.WriteString(valueStyle.Render(d.Agent.ID))
	b.WriteString("\n")
	b.WriteString(labelStyle.Render("role:"))
	b.WriteString(valueStyle.Render(d.Agent.Role))
	b.WriteString("\n")
	b.WriteString(labelStyle.Render("tier:"))
	b.WriteString(valueStyle.Render(d.Agent.Tier))
	b.WriteString("\n")
	// acp executor reference (phase 3 display parity): only rendered
	// when set, matching the CLI's omission for local-executor
	// employees.
	if line := executorDetailLine(d.Agent.ExecutorAgent); line != "" {
		b.WriteString(labelStyle.Render("executor:"))
		b.WriteString(valueStyle.Render(strings.TrimPrefix(line, "executor: ")))
		b.WriteString("\n")
	}
	// Voice legs (voice-agent-visibility C2): "voice: <tokens>" fully
	// joined, no width truncation in detail. Rendered as one string —
	// the padded labelStyle would break the contiguous token join the
	// gate pins. No line at all when the agent has no legs.
	if line := voiceDetailLine(d.Agent.VoiceLegs); line != "" {
		b.WriteString(valueStyle.Render(line))
		b.WriteString("\n")
	}
	b.WriteString(labelStyle.Render("status:"))
	if d.Agent.QuotaBlocked || d.Agent.QuotaWaitUntil != nil || d.Agent.QuotaWaitReason == ReasonThrottleGiveUp {
		// Quota episode: show the colored quota status instead of the base
		// status, plus the primary/active model lines when a fallback is
		// carrying the work. A give-up reason (I-M8) renders the give-up
		// badge even after the wait time passed.
		b.WriteString(p.quotaStatusBadge(d.Agent.QuotaWaitUntil, d.Agent.QuotaBlocked, d.Agent.QuotaWaitClass, d.Agent.QuotaWaitReason))
		b.WriteString("\n")
		for _, line := range RenderQuotaDetailLines(
			d.Agent.QuotaModel, d.Agent.QuotaFallbackModel,
			orTime(d.Agent.QuotaWaitUntil),
		) {
			b.WriteString(labelStyle.Render("quota:"))
			b.WriteString(valueStyle.Render(line))
			b.WriteString("\n")
		}
	} else {
		b.WriteString(p.statusBadge(d.Agent.Status))
		b.WriteString("\n")
	}
	b.WriteString(labelStyle.Render("risk cap:"))
	b.WriteString(valueStyle.Render(orNA(d.RiskCeiling)))
	b.WriteString("\n")
	// Supervisor element (refusal-supervisor 03/02 UI parity):
	// "supervisor: <category>" only when the row carries a
	// supervisor_category — non-supervisor escalations render
	// exactly as today. Byte-matched to the Flutter mirror
	// (supervisor_status.dart supervisorStatusLine).
	if d.Agent.SupervisorCategory != "" {
		if supervisorStatusPresent(map[string]any{
			"supervisor_category": d.Agent.SupervisorCategory,
		}) {
			b.WriteString(supervisorStatusLine(map[string]any{
				"supervisor_category": d.Agent.SupervisorCategory,
			}))
			b.WriteString("\n")
		}
	}
	if len(d.EscalatesTo) > 0 {
		b.WriteString(labelStyle.Render("escalates:"))
		b.WriteString(valueStyle.Render(strings.Join(d.EscalatesTo, ", ")))
		b.WriteString("\n")
	}

	// Purpose / Charter
	if d.Purpose != "" {
		b.WriteString("\n")
		b.WriteString(sectionStyle.Render("--- purpose ---"))
		b.WriteString("\n")
		b.WriteString(valueStyle.Render(wrapText(d.Purpose, modalWidth-6)))
		b.WriteString("\n")
	}
	if d.Charter != "" {
		b.WriteString("\n")
		b.WriteString(sectionStyle.Render("--- charter ---"))
		b.WriteString("\n")
		b.WriteString(valueStyle.Render(wrapText(d.Charter, modalWidth-6)))
		b.WriteString("\n")
	}

	// Constraints
	if len(d.Never) > 0 || len(d.ToolsForbidden) > 0 {
		b.WriteString("\n")
		b.WriteString(sectionStyle.Render("--- constraints ---"))
		b.WriteString("\n")
		if len(d.Never) > 0 {
			b.WriteString(labelStyle.Render("never:"))
			b.WriteString(valueStyle.Render(strings.Join(d.Never, ", ")))
			b.WriteString("\n")
		}
		if len(d.ToolsForbidden) > 0 {
			b.WriteString(labelStyle.Render("forbidden:"))
			b.WriteString(valueStyle.Render(strings.Join(d.ToolsForbidden, ", ")))
			b.WriteString("\n")
		}
	}

	// Goals
	b.WriteString("\n")
	b.WriteString(sectionStyle.Render(fmt.Sprintf("--- goals (%d) ---", len(d.ActiveGoals))))
	b.WriteString("\n")
	if len(d.ActiveGoals) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(Current().TextMuted).
			Italic(true).Render("no active goals"))
		b.WriteString("\n")
	}
	for _, g := range d.ActiveGoals {
		b.WriteString(p.renderGoalLine(g))
		b.WriteString("\n")
	}

	// Findings summary
	b.WriteString("\n")
	b.WriteString(sectionStyle.Render(fmt.Sprintf("--- recent findings (%d) ---", len(d.RecentFindings))))
	b.WriteString("\n")
	if len(d.RecentFindings) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(Current().TextMuted).
			Italic(true).Render("none in the last 7 days"))
		b.WriteString("\n")
	}
	for _, f := range d.RecentFindings {
		b.WriteString(p.renderFindingLine(f))
		b.WriteString("\n")
	}

	// Actions hint
	b.WriteString("\n")
	b.WriteString(lipgloss.NewStyle().Foreground(Current().TextMuted).
		Render("p: pause | u: resume | a: approve | x: reject | f: resolve finding | esc: back"))

	return modalStyle.Render(b.String())
}

// renderApprovals renders the tier-2 approval queue view. If the selected
// agent has pending plans (goals with active_plan_id), they are listed in a
// table with approve/reject hints. When no plans are pending, a centered
// empty-state message is shown.
func (p *AgentsPanel) renderApprovals() string {
	var b strings.Builder
	b.WriteString(p.renderHeader())
	b.WriteString("\n\n")

	sectionStyle := lipgloss.NewStyle().
		Foreground(Current().Warning).
		Bold(true)

	b.WriteString(sectionStyle.Render("--- pending plan approvals ---"))
	b.WriteString("\n\n")

	// Collect pending plans from the loaded detail (if any).
	var pending []AgentGoal
	if p.detail != nil {
		for _, g := range p.detail.ActiveGoals {
			if g.ActivePlanID != "" {
				pending = append(pending, g)
			}
		}
	}

	if len(pending) == 0 {
		empty := lipgloss.NewStyle().
			Foreground(Current().TextMuted).
			Italic(true).
			Width(max(p.width-4, 20)).
			Align(lipgloss.Center).
			Padding(2, 0)
		b.WriteString(empty.Render("no pending approvals"))
		b.WriteString("\n")
	} else {
		// Render a simple table.
		labelStyle := lipgloss.NewStyle().
			Foreground(Current().TextMuted).
			Width(16)
		valueStyle := lipgloss.NewStyle().
			Foreground(Current().TextPrimary)

		for _, g := range pending {
			b.WriteString(labelStyle.Render("employee:"))
			b.WriteString(valueStyle.Render(p.selectedID))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("goal:"))
			b.WriteString(valueStyle.Render(g.Title))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("plan id:"))
			b.WriteString(valueStyle.Render(truncate(g.ActivePlanID, 32)))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("health:"))
			b.WriteString(valueStyle.Render(g.Health))
			b.WriteString("\n\n")
		}

		hint := lipgloss.NewStyle().Foreground(Current().TextMuted)
		b.WriteString(hint.Render("a: approve | x: reject | esc: back to list"))
		b.WriteString("\n")
	}

	return b.String()
}

// renderAudit renders the audit findings sub-view. Shows findings from the
// selected agent (or all agents if none selected) with severity coloring.
func (p *AgentsPanel) renderAudit() string {
	var b strings.Builder
	b.WriteString(p.renderHeader())
	b.WriteString("\n\n")

	sectionStyle := lipgloss.NewStyle().
		Foreground(Current().Warning).
		Bold(true)

	b.WriteString(sectionStyle.Render("--- recent audit findings ---"))
	b.WriteString("\n\n")

	// Collect findings from the loaded detail.
	var findings []AgentFinding
	if p.detail != nil {
		for _, f := range p.detail.RecentFindings {
			if f.ResolvedAt == nil {
				findings = append(findings, f)
			}
		}
	}

	if len(findings) == 0 {
		empty := lipgloss.NewStyle().
			Foreground(Current().TextMuted).
			Italic(true).
			Width(max(p.width-4, 20)).
			Align(lipgloss.Center).
			Padding(2, 0)
		b.WriteString(empty.Render("no recent findings"))
		b.WriteString("\n")
	} else {
		sevStyle := lipgloss.NewStyle().Bold(true)
		ruleStyle := lipgloss.NewStyle().Foreground(Current().TextPrimary)

		for _, f := range findings {
			color := Current().TextMuted
			switch f.Severity {
			case "critical":
				color = Current().ErrorC
			case "warning":
				color = Current().Warning
			case "info":
				color = Current().Info
			}
			dot := sevStyle.Foreground(color).Render("●")

			rule := f.ViolatedRule
			if rule == "" {
				rule = f.Checkpoint
			}
			fmt.Fprintf(&b, "%s %s  %s  %s\n",
				dot,
				ruleStyle.Render(truncate(rule, 40)),
				lipgloss.NewStyle().Foreground(Current().TextMuted).
					Render(f.Severity),
				formatTimeAgoTime(f.DetectedAt),
			)
		}

		b.WriteString("\n")
		hint := lipgloss.NewStyle().Foreground(Current().TextMuted)
		b.WriteString(hint.Render("f: resolve as false positive | esc: back to list"))
		b.WriteString("\n")
	}

	return b.String()
}

// renderGoalLine renders one goal (health dot, title, plan, gate) inside the
// agent detail view.
func (p *AgentsPanel) renderGoalLine(g AgentGoal) string {
	healthColor := Current().TextMuted
	healthLabel := g.Health
	switch g.Health {
	case "healthy":
		healthColor = Current().Success
	case "at_risk":
		healthColor = Current().Warning
	case "broken":
		healthColor = Current().ErrorC
	}
	healthStyle := lipgloss.NewStyle().Foreground(healthColor).Bold(true)
	dot := healthStyle.Render("●")
	title := lipgloss.NewStyle().Foreground(Current().TextPrimary).Render(g.Title)
	plan := ""
	if g.ActivePlanID != "" {
		plan = lipgloss.NewStyle().Foreground(Current().TextMuted).
			Render(" plan: " + truncate(g.ActivePlanID, 12))
	}
	gate := ""
	if g.Gate != nil && g.Gate.Command != "" {
		gate = lipgloss.NewStyle().Foreground(Current().TextMuted).
			Render(" gate: " + truncate(g.Gate.Command, 24))
	}
	return fmt.Sprintf("%s %s (%s)%s%s", dot, title, healthLabel, plan, gate)
}

// updateGoalsTable rebuilds the goals-table rows from the cached goals slice.
// Rows are written through tableutil.SetRows so every row is normalized to the
// current column count (bubbles/table panics on wider rows).
func (p *AgentsPanel) updateGoalsTable() {
	rows := make([]table.Row, len(p.goals))
	for i, g := range p.goals {
		plan := orNA(g.ActivePlanID)
		gate := ""
		if g.Gate != nil && g.Gate.Command != "" {
			gate = g.Gate.Command
		}
		rows[i] = table.Row{
			truncate(g.Title, 24),
			g.Health,
			g.State,
			truncate(plan, 16),
			truncate(gate, 24),
		}
	}
	tableutil.SetRows(&p.goalsTable, rows)
	// Preserve the cursor across rebuilds (same rule as updateAgentsTable).
	if n := len(rows); n > 0 {
		if cur := p.goalsTable.Cursor(); cur >= 0 && cur < n {
			p.goalsTable.SetCursor(cur)
		} else {
			p.goalsTable.GotoTop()
		}
	}
}

// healthBadge colors the goal-health label (pure text; the table styles cells
// as plain strings, so the color rides in the cell render below).
func (p *AgentsPanel) healthBadge(health string) string {
	color := Current().TextMuted
	switch health {
	case "healthy":
		color = Current().Success
	case "at_risk":
		color = Current().Warning
	case "broken":
		color = Current().ErrorC
	}
	return lipgloss.NewStyle().Foreground(color).Bold(true).Render(health)
}

// renderGoals renders the goals sub-view: one table row per goal for the
// selected employee, mirroring the audit findings view (renderAudit). The
// table is sized through tableutil.Size in SetSize and populated through
// tableutil.SetRows in updateGoalsTable — the TUI table invariant.
func (p *AgentsPanel) renderGoals() string {
	var b strings.Builder
	b.WriteString(p.renderHeader())
	b.WriteString("\n\n")

	sectionStyle := lipgloss.NewStyle().
		Foreground(Current().Warning).
		Bold(true)

	name := p.selectedID
	if p.detail != nil && p.detail.Agent.Name != "" {
		name = p.detail.Agent.Name
	}
	b.WriteString(sectionStyle.Render(fmt.Sprintf("--- goals (%d) — %s ---",
		len(p.goals), truncate(name, 24))))
	b.WriteString("\n\n")

	if len(p.goals) == 0 {
		empty := lipgloss.NewStyle().
			Foreground(Current().TextMuted).
			Italic(true).
			Width(max(p.width-4, 20)).
			Align(lipgloss.Center).
			Padding(2, 0)
		b.WriteString(empty.Render("no goals for this employee"))
		b.WriteString("\n")
	} else {
		tableStyle := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(Current().Border)
		b.WriteString(tableStyle.Render(p.goalsTable.View()))
		b.WriteString("\n")

		// Health legend with the same coloring the health column uses.
		b.WriteString(p.healthBadge("healthy") + "  " +
			p.healthBadge("at_risk") + "  " +
			p.healthBadge("broken") + "\n")
	}

	b.WriteString("\n")
	hint := lipgloss.NewStyle().Foreground(Current().TextMuted)
	b.WriteString(hint.Render("r: refresh | enter: details | 1: list | 4: goals | esc: back"))
	b.WriteString("\n")

	return b.String()
}

// renderRuns renders the executions sub-view: one row per bot.result /
// employee.result frame (newest first, live-events-only). Shows a detail
// preview for the selected row.
func (p *AgentsPanel) renderRuns() string {
	var b strings.Builder
	b.WriteString(p.renderHeader())
	b.WriteString("\n\n")

	sectionStyle := lipgloss.NewStyle().
		Foreground(Current().Warning).
		Bold(true)

	b.WriteString(sectionStyle.Render(fmt.Sprintf("--- executions (%d) ---", len(p.runs))))
	b.WriteString("\n")
	b.WriteString(lipgloss.NewStyle().Foreground(Current().TextMuted).Render("server history (polled every 5s); capped at 30 rows"))
	b.WriteString("\n")

	// L2 (GUI state.error parity): a failed poll surfaces a lowercase
	// error line. The last good page stays rendered; an empty cache keeps
	// the empty-state text below alongside this hint.
	if p.runsErr != nil {
		b.WriteString(lipgloss.NewStyle().Foreground(Current().ErrorC).
			Render("error: " + truncate(fmt.Sprintf("%v", p.runsErr), 120)))
		b.WriteString("\n")
	}
	b.WriteString("\n")

	if len(p.runs) == 0 {
		empty := lipgloss.NewStyle().
			Foreground(Current().TextMuted).
			Italic(true).
			Width(max(p.width-4, 20)).
			Align(lipgloss.Center).
			Padding(2, 0)
		b.WriteString(empty.Render("no executions recorded yet"))
		b.WriteString("\n")
	} else {
		tableStyle := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(Current().Border)
		b.WriteString(tableStyle.Render(p.runsTable.View()))
		b.WriteString("\n")

		// Detail preview for the selected row.
		if cur := p.runsTable.Cursor(); cur >= 0 && cur < len(p.runs) {
			r := p.runs[cur]
			labelStyle := lipgloss.NewStyle().
				Foreground(Current().TextMuted).
				Width(14)
			valueStyle := lipgloss.NewStyle().
				Foreground(Current().TextPrimary)
			b.WriteString(labelStyle.Render("agent:"))
			b.WriteString(valueStyle.Render(r.AgentID))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("status:"))
			b.WriteString(valueStyle.Render(r.Status))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("stop reason:"))
			b.WriteString(valueStyle.Render(orNA(r.StopReason)))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("trigger:"))
			b.WriteString(valueStyle.Render(orNA(r.TriggerRef)))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("tokens:"))
			b.WriteString(valueStyle.Render(fmt.Sprintf("%d", r.TokensUsed)))
			b.WriteString("\n")
			b.WriteString(labelStyle.Render("duration:"))
			b.WriteString(valueStyle.Render(fmt.Sprintf("%d ms", r.DurationMS)))
			b.WriteString("\n")
			if r.Error != "" {
				b.WriteString(labelStyle.Render("error:"))
				b.WriteString(valueStyle.Render(truncate(r.Error, 80)))
				b.WriteString("\n")
			}
			if r.Output != "" {
				b.WriteString(labelStyle.Render("output:"))
				b.WriteString(valueStyle.Render(truncate(r.Output, 120)))
				b.WriteString("\n")
			}
		}
	}

	b.WriteString("\n")
	hint := lipgloss.NewStyle().Foreground(Current().TextMuted)
	b.WriteString(hint.Render("5: runs | up/down: select | 1: list | esc: back"))
	b.WriteString("\n")

	return b.String()
}

func (p *AgentsPanel) renderFindingLine(f AgentFinding) string {
	sevColor := Current().TextMuted
	switch f.Severity {
	case "critical":
		sevColor = Current().ErrorC
	case "warning":
		sevColor = Current().Warning
	case "info":
		sevColor = Current().Info
	}
	sevStyle := lipgloss.NewStyle().Foreground(sevColor).Bold(true)
	rule := f.ViolatedRule
	if rule == "" {
		rule = f.Checkpoint
	}
	return fmt.Sprintf("%s %s — %s",
		sevStyle.Render(f.Severity),
		truncate(rule, 40),
		f.DetectedAt.Format("01-02 15:04"),
	)
}

// orNA returns s when non-empty, else StatusNA.
func orNA(s string) string {
	if s == "" {
		return StatusNA
	}
	return s
}

// wrapText breaks s into lines no longer than width (runes).
func wrapText(s string, width int) string {
	if width <= 0 {
		return s
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return s
	}
	var b strings.Builder
	line := words[0]
	for _, w := range words[1:] {
		if len([]rune(line))+1+len([]rune(w)) > width {
			b.WriteString(line)
			b.WriteString("\n")
			line = w
		} else {
			line += " " + w
		}
	}
	b.WriteString(line)
	return b.String()
}

// formatTimeAgoTime renders a time.Time as a short HH:MM:SS or "n/a".
func formatTimeAgoTime(t time.Time) string {
	if t.IsZero() {
		return StatusNA
	}
	return t.Format("15:04:05")
}

// AgentsPanelSummary is a read-only snapshot of the agents roster for the
// context panel: roster size and the selected agent id.
type AgentsPanelSummary struct {
	Count      int
	SelectedID string
}

// PanelSummary returns the roster count and selected agent id from cached
// state (no RPC).
func (p *AgentsPanel) PanelSummary() AgentsPanelSummary {
	if p == nil {
		return AgentsPanelSummary{}
	}
	return AgentsPanelSummary{Count: len(p.agents), SelectedID: p.selectedID}
}
