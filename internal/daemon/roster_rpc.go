package daemon

// roster_rpc.go wires the unified agents.roster RPC (plan tree
// tui-gui-consistency-fixes, leaves 01-backend/01 + 02). internal/employee
// imports internal/rpc, so the roster source closures must be built here in
// internal/daemon (which imports agent, bot, employee and rpc with no cycle).
//
// The three sources are split by identity, not duplicated:
//   - agents  = AgentRegistry.ListSpecs() (discovered AGENT.md specs)
//   - bots    = every BotManager row that is NOT a hired employee
//   - employees = EmployeeManager.ListEmployees() (bot rows with a constitution)
//
// ONE SNAPSHOT PER INVOCATION (bughunt 2026-11-19 L12): the bot/employee
// split used to read the employee list twice per roster call (the bot
// closure's exclusion set ran its own full ListEmployees, then the employee
// closure listed again), so a concurrent hire/fire could surface a row in
// BOTH lists or NEITHER. registerRosterRPC now takes ONE employee snapshot
// at handler entry and binds both sources to it. Seam choice: the rpc-layer
// handleRoster invokes the three injected sources independently on one
// goroutine, so the per-call cache lives in the daemon's own
// server.RegisterHandler closure — the RPC server dispatches each request
// synchronously on its connection goroutine (server.go handleConnection ->
// dispatch), so the closure body is exactly one agents.roster invocation
// and the snapshot never leaks across calls. The closure builds a
// lightweight capture rpc.Server (in-memory handler registry, no socket),
// registers the snapshot-bound sources through the REAL rpc.RegisterRosterRPC,
// and dispatches via CallMethod — the frozen C1 stamp order (agents -> bots
// -> employees, Type per source) and envelope shape stay canonical in
// internal/rpc, and that seam stays production-wired (no deadcode orphan).
//
// Populated C1 fields (leaf 02):
//   - active_count     = live AgentRegistry active-queue loops for that id
//   - daily_cost_cents = bot state TodayCostCents (bots + employees); agents
//                        have no per-agent cost source and stay at zero
//
// Additive M11 fields (bughunt 2026-11-19, owner-approved; zero-omitted on
// the wire so empty rows stay byte-identical to the nine-key C1 shape):
//   - executor_agent   = bot definition ExecutorAgent (bots + employees)
//   - last_invocation  = bot state LastRunAt (bots + employees)
//   - drift_score      = EmployeeManager.DriftScore (employees only)
//   - findings_count   = audit findings in the detail view's 168h window
//                        (employees only; see rosterEmployeeEntry)
//
// Registry agents have no source for any M11 field and leave them zero.
// Never invent cost data: a missing bot state leaves cost at zero. Every
// domain handle is nil-guarded at call time so a partially-wired daemon
// degrades to a valid (possibly partial) roster, never a panic.

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
)

// rosterEmployeeSnapshot is ONE invocation's employee view: the hired
// employees plus the id set the bot source uses for its exclusion split.
// Both derive from the SAME ListEmployees read, so a concurrent hire/fire
// can never put a row in both lists or drop it from both (bughunt L12).
// Constructed once per agents.roster call; read-only afterwards.
//
// findings counts the audit findings per employee id in the detail view's
// window (M11): ONE exact COUNT query per employee per invocation
// (CountAuditFindings -> AuditStore.Count, bughunt 2026-11-19 wave 4).
// The previous single windowed List read was capped at the store's
// default 100 rows, so large fleets undercounted; COUNT has no row cap.
// A failed/unwired audit read leaves the map empty (keys stay zero and
// wire-omitted).
type rosterEmployeeSnapshot struct {
	employees []employee.Employee
	ids       map[string]struct{}
	findings  map[string]int
	// voiceLegs (plan tree voice-agent-visibility C1, leaf 01): employee
	// id -> that employee's [voice].employee_leg rows in config order.
	// Built ONCE here from c.Config.Voice.EmployeeLeg (no per-row config
	// walk); rows whose employee id is not in ids are dropped (ghost rule:
	// an unhired employee's config row is inert). Empty map on nil Config.
	voiceLegs map[string][]rpc.RosterVoiceLeg
}

// takeRosterEmployeeSnapshot reads the hired-employee list ONCE. A missing
// EmployeeManager or a failed read degrades to an empty snapshot (the
// established fail-soft posture: the roster answers a valid, possibly
// partial list, never an error).
func takeRosterEmployeeSnapshot(c *Components, ctx context.Context, logger *slog.Logger) rosterEmployeeSnapshot {
	snap := rosterEmployeeSnapshot{
		ids:       make(map[string]struct{}),
		findings:  make(map[string]int),
		voiceLegs: make(map[string][]rpc.RosterVoiceLeg),
	}
	if c == nil || c.EmployeeManager == nil {
		return snap
	}
	emps, err := c.EmployeeManager.ListEmployees(ctx, "")
	if err != nil {
		logger.Debug("agents.roster: list employees failed", "error", err)
		return snap
	}
	snap.employees = emps
	for _, emp := range emps {
		snap.ids[emp.ID] = struct{}{}
	}
	// C1 voice_legs (leaf 01): group the [voice].employee_leg rows by
	// employee ONCE per call, preserving config order (append order over
	// the config slice). Rows for employee ids not in the snapshot are
	// dropped here — the ghost rule: an unhired employee's config row is
	// inert and never surfaces on any roster row. Nil-safe on nil Config.
	if c.Config != nil && len(c.Config.Voice.EmployeeLeg) > 0 {
		for _, row := range c.Config.Voice.EmployeeLeg {
			if _, hired := snap.ids[row.Employee]; !hired {
				continue
			}
			snap.voiceLegs[row.Employee] = append(snap.voiceLegs[row.Employee],
				rpc.RosterVoiceLeg{Leg: row.Leg, TTSVoice: row.TTSVoice, Haru: row.Haru})
		}
	}
	if len(emps) == 0 {
		return snap
	}
	// M11 findings_count: exact per-employee COUNT in the detail view's
	// 168h window (bughunt 2026-11-19 wave 4). The old single windowed
	// List read truncated at the audit store's default 100-row cap, so
	// large fleets undercounted; Count runs the same WHERE construction
	// with no cap. Cost: one indexed SQLite COUNT per employee row per
	// agents.roster call (idx_audit_employee covers employee_id +
	// detected_at). ErrNotImplemented (no audit store wired) and other
	// failures are the expected degraded shape: log at Debug like the
	// other roster fail-softs and leave the count zero (wire-omitted).
	for _, emp := range emps {
		n, err := c.EmployeeManager.CountAuditFindings(ctx, employee.AuditQuery{
			EmployeeID: emp.ID,
			Since:      rosterFindingsWindow,
		})
		if err != nil {
			logger.Debug("agents.roster: count audit findings failed",
				"employee_id", emp.ID, "error", err)
			continue
		}
		snap.findings[emp.ID] = n
	}
	return snap
}

// registerRosterRPC registers agents.roster on server with real source
// closures built over the live component handles. Nil-safe: a nil server is
// a no-op, and each source returns an empty slice when its handle is
// unwired. Registration is unconditional (like acp.list / intake.status) so
// the method always exists and answers a valid {"agents": []} envelope.
func registerRosterRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	// The domain list methods are short SQLite reads that do not outlive
	// the call; a fresh background context per read keeps the source shape
	// independent of the RPC request ctx (the pre-L12 posture).
	rosterCtx := context.Background()

	listAgents := func() []rpc.RosterEntry {
		if c == nil || c.AgentRegistry == nil {
			return []rpc.RosterEntry{}
		}
		specs := c.AgentRegistry.ListSpecs()
		rows := make([]rpc.RosterEntry, 0, len(specs))
		for _, spec := range specs {
			if spec == nil {
				continue
			}
			status := "running"
			if !spec.Enabled {
				status = "stopped"
			}
			rows = append(rows, rpc.RosterEntry{
				ID:          spec.ID,
				Name:        spec.Name,
				Status:      status,
				ActiveCount: c.AgentRegistry.ActiveLoopCount(spec.ID),
				// No per-agent daily cost source: stay at zero.
				Role:        string(spec.Role),
				Description: spec.Description,
				Enabled:     spec.Enabled,
			})
		}
		return rows
	}

	listBots := func(snap rosterEmployeeSnapshot) []rpc.RosterEntry {
		if c == nil || c.BotManager == nil {
			return []rpc.RosterEntry{}
		}
		bots, err := c.BotManager.ListBots(rosterCtx)
		if err != nil {
			logger.Debug("agents.roster: list bots failed", "error", err)
			return []rpc.RosterEntry{}
		}

		rows := make([]rpc.RosterEntry, 0, len(bots))
		for _, def := range bots {
			// Exclude hired employees from the bot source: they are surfaced
			// by the employee source from the SAME snapshot, so the split is
			// consistent even under a concurrent hire/fire (bughunt L12).
			if _, isEmployee := snap.ids[def.ID]; isEmployee {
				continue
			}
			rows = append(rows, rosterBotEntry(c, rosterCtx, def))
		}
		return rows
	}

	listEmployees := func(snap rosterEmployeeSnapshot) []rpc.RosterEntry {
		rows := make([]rpc.RosterEntry, 0, len(snap.employees))
		for _, emp := range snap.employees {
			// The snapshot comes from ListEmployees, which already filters
			// out plain bots (rows without a constitution): every row here
			// is a hired employee.
			rows = append(rows, rosterEmployeeEntry(c, rosterCtx, emp.BotDefinition, snap))
		}
		return rows
	}

	// Per-invocation snapshot seam (see file header): ONE employee read at
	// handler entry, both bot/employee sources bound to it, then the merge
	// runs through the REAL rpc.RegisterRosterRPC / RosterHandler so the
	// frozen C1 stamp order + envelope shape stay canonical in internal/rpc
	// (no re-implementation here, and the rpc seam stays production-wired).
	// The capture server is a lightweight in-memory registry (no socket, no
	// Start): RegisterRosterRPC only writes its handler map, and CallMethod
	// dispatches it synchronously — exactly one merge per agents.roster call.
	server.RegisterHandler("agents.roster", func(ctx context.Context, params json.RawMessage) (any, error) {
		snap := takeRosterEmployeeSnapshot(c, rosterCtx, logger)
		capture := rpc.New(&rpc.Config{SocketPath: ""}, nil, logger)
		rpc.RegisterRosterRPC(capture, rpc.RosterDeps{
			ListAgents:    listAgents,
			ListBots:      func() []rpc.RosterEntry { return listBots(snap) },
			ListEmployees: func() []rpc.RosterEntry { return listEmployees(snap) },
		})
		return capture.CallMethod(ctx, "agents.roster", params)
	})
	logger.Info("agents.roster RPC handler registered")
}

// rosterBotEntry maps one bot/employee definition onto a C1 row with the
// live status + daily-cost overlay (shared by both sources so the row shape
// stays identical), plus the additive M11 executor/last-run keys. A
// missing/unreadable bot state keeps the stopped fallback, zero cost and a
// zero (wire-omitted) last invocation - never invent data.
func rosterBotEntry(c *Components, ctx context.Context, def bot.BotDefinition) rpc.RosterEntry {
	row := rpc.RosterEntry{
		ID:            def.ID,
		Name:          def.Name,
		Status:        string(botStatusStopped),
		Description:   def.Description,
		Enabled:       def.Enabled,
		ExecutorAgent: def.ExecutorAgent,
	}
	if c.AgentRegistry != nil {
		row.ActiveCount = c.AgentRegistry.ActiveLoopCount(def.ID)
	}
	if c.BotManager != nil {
		if state, stateErr := c.BotManager.GetBotStatus(ctx, def.ID); stateErr == nil && state != nil {
			row.Status = string(state.Status)
			row.DailyCostCents = state.TodayCostCents
			if state.LastRunAt != nil {
				row.LastInvocation = *state.LastRunAt
			}
		}
	}
	return row
}

// rosterFindingsWindow mirrors the TUI detail view's audit query
// (agents.audit.list since=168h, internal/tui/agents_panel.go fetchDetail):
// the roster's findings_count column and the drill-in count read the same
// 7-day window of the same audit store.
const rosterFindingsWindow = 168 * time.Hour

// rosterEmployeeEntry overlays the employee-only M11 keys onto the shared
// bot row: drift score from the manager's in-memory driftScores map (a
// pure map read under RLock, no I/O; written by the periodic audit job)
// and the exact findings count from the snapshot's per-employee windowed
// COUNT reads. Both are fail-soft - an unwired manager or a failed audit
// read leaves the key zero (omitted on the wire), never invented.
func rosterEmployeeEntry(c *Components, ctx context.Context, def bot.BotDefinition, snap rosterEmployeeSnapshot) rpc.RosterEntry {
	row := rosterBotEntry(c, ctx, def)
	if c != nil && c.EmployeeManager != nil {
		row.DriftScore = c.EmployeeManager.DriftScore(def.ID)
	}
	row.FindingsCount = snap.findings[def.ID]
	// C1 voice_legs (leaf 01): the snapshot already applied the ghost rule
	// (unhired ids dropped) and preserved config order; a nil map lookup
	// yields nil = wire-absent, so voice-less employees stay byte-identical.
	row.VoiceLegs = snap.voiceLegs[def.ID]
	return row
}

// botStatusStopped is the C1 fallback status for a bot/employee whose state
// is not yet readable. It matches bot.BotStatusStopped / employee status; a
// local constant keeps this wiring file free of domain-package imports.
const botStatusStopped = "stopped"
