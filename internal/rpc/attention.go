package rpc

// attention.go — the operator-question feed (overwatch-tab contract
// OW-C2, plan tree 20261218-overwatch-tab leaf 02): RPC attention.list
// with params {"project_id": "..."} ("" = all) returning
//
//	{"items": [ <OW-C2 item>, ... ]}
//
// Every item is synthesized from EXISTING state — no new tables, no new
// columns, no LLM call for the question/why text (plain sentences
// assembled from the source record fields). Six pinned sources:
//
//	1. task_approval  <- tasks WHERE state='awaiting_approval';
//	   resolve -> task.approve (reject option -> task.reject, params
//	   match internal/rpc/task_approval.go handler shapes).
//	2. reopen         <- steps in state 'rejected' with no successful
//	   revision (internal/task/step.go AreAllCompleted /
//	   PromoteReadySteps rule); resolve -> goal.reopen (foundation C4
//	   params {goal_id, task_id, reason}).
//	3. blocked        <- pending tasks with a pending step whose dep is
//	   terminally unsatisfied (failed, or rejected w/o successful
//	   revision) — read-only item, resolve null; option B names
//	   task.cancel (registered via the task bus proxy).
//	4. gate_approval  <- parked human-approval gates (internal/gate
//	   Type "approval" parks through the gate checkpoint parker,
//	   ParkKindGate / owner gate); enumerated from the park store via
//	   the injected seam; resolve -> agents.goals.approve_gate.
//	5. budget         <- live per-task cost vs the configured per-task
//	   cost cap from the in-memory Budget tracker (llm.
//	   TaskCostSnapshot). NON-DURABLE SOURCE (documented): taskCosts is
//	   in-memory only — it resets on daemon restart and
//	   CleanupStaleEntries evicts quiet entries; staleness is stated
//	   in the item's why text. resolve -> task.cancel (the stop option;
//	   "continue" clears only by raising the cap = out of scope).
//	6. changes        <- staged pending file changes (the pending-changes
//	   registry, the same rows POST /api/v1/pending-changes/{id}/accept
//	   and changes.accept resolve). SESSION-scoped source bridged into
//	   the GOAL/PROJECT-scoped feed through the session's own binding
//	   (session.project_id / session.goal_id, read in ONE bulk pass by
//	   the ListSessionScopes seam, then ONE aggregate change read — see
//	   changesAttentionItems). Resolve -> changes.accept: the FIFTH
//	   item-level resolve verb, and the sanctioned widening of OW-C2's pinned
//	   verb set (task.approve|task.reject|agents.goals.approve_gate|
//	   goal.reopen) — see the verb-set note below.
//
// VERB SET (widened 2026-12-20, issue #287). OW-C2 pinned four item-level
// resolve verbs. `changes` adds a fifth: changes.accept (params {"id": ...},
// the shape internal/daemon/changes_rpc.go registers, which dispatches the
// shared builtin.ResolveTool.AcceptChange path the HTTP accept route uses).
// The overwatch leaf-07 close-out addendum's rule — an option with no
// backend rpc stays disabled with a tooltip — is thereby LIFTED FOR THIS
// KIND: every changes option dispatches a real registered method
// (A -> changes.accept item-level, B -> changes.reject at OPTION level, the
// same additive options[].resolve slot leaf 07 introduced for
// task_approval's reject). No existing kind's shape or ordering changes.
//
// ONE COUNT PATH (master.md + leaf 01 handoff): the durable task-store
// half of the feed is openAttentionItems below; countOpenAttentionItems
// (project.missions asks) is its len() projection, so asks == the
// attention[] items for a goal by construction, and project.missions
// result.attention and attention.list are fed by the SAME assembly.
// attention.list additionally folds the LIVE/NON-TASK-STORE sources
// (gate/budget) and the session-scoped `changes` source, which are not
// task-store rows and therefore never counted in asks — project.missions
// carries the task-store half only, so the asks ==
// len(attention-for-goal) invariant holds on that payload. A `changes`
// item is therefore counted by attention.list and NOT by asks: the
// project.missions ask badge is narrower than the queue.
//
// LAYERING: same rule as project_missions.go — the goal halves arrive
// through the injected GetGoal seam; the park-store, budget, and
// pending-changes reads arrive as closures the daemon wiring fills
// (internal/rpc keeps its imports at project/task/plan/metrics level —
// internal/tools/builtin is NOT importable here, hence the plain
// AttentionPendingChange seam type).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/task"
)

// Attention kinds (frozen OW-C2 enum).
const (
	AttentionKindGateApproval = "gate_approval"
	AttentionKindTaskApproval = "task_approval"
	AttentionKindBudget       = "budget"
	// AttentionKindBudgetCap is the eighth kind (issue #290): a goal
	// whose spent total crossed its persisted per-goal USD cap
	// (employee_goals.budget_cap_usd).
	AttentionKindBudgetCap = "budget_cap"
	AttentionKindReopen    = "reopen"
	AttentionKindBlocked   = "blocked"
	// AttentionKindChanges is the sixth kind (issue #287): staged pending
	// file changes, session-scoped at the source and project-attributed
	// through the session's own binding.
	AttentionKindChanges = "changes"
	// AttentionKindToolConfirm is the seventh kind (issue #304): parked
	// NeedsConfirm tool calls (the mid-turn HITL confirm sink),
	// session-scoped at the source like `changes`, resolved through
	// tool_calls.confirm (approve/reject).
	AttentionKindToolConfirm = "tool_confirm"
)

// AttentionOption is one answer choice (frozen key/label pair shape).
// Resolve is the leaf-07 option-level wiring (additive, omitted when the
// option has no backend rpc): where an option names an action a registered
// RPC serves — today only task_approval's reject -> task.reject — the pane
// can dispatch THAT option instead of leaving it disabled. The item-level
// resolve stays verbatim for backward shape tolerance. Rationale is the
// issue-#288 pro/con fold-in (additive, omitempty): a one-line why for the
// option; ” on options with nothing to weigh (older clients that pin the
// option key set ignore it; the frozen OW-C2 gate files pin key/label only).
type AttentionOption struct {
	Key       string            `json:"key"`
	Label     string            `json:"label"`
	Rationale string            `json:"rationale,omitempty"`
	Resolve   *AttentionResolve `json:"resolve,omitempty"`
}

// AttentionRecommendation is the derived best option (nullable).
type AttentionRecommendation struct {
	Key       string `json:"key"`
	Rationale string `json:"rationale"`
}

// AttentionEvidence references a source record (kind gate|bench|journal|
// verdict). The sources carry ids, not bench/journal rows: verdict refs
// name the rejected step (its review verdict is the ask), gate refs name
// the parked goal, and the budget ask references its task ledger scope.
type AttentionEvidence struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// AttentionResolve is the passthrough envelope the client executes
// verbatim (leaf 06): an already-registered RPC + its params.
type AttentionResolve struct {
	RPC    string         `json:"rpc"`
	Params map[string]any `json:"params"`
}

// AttentionItem is one OW-C2 feed element. Keys are frozen verbatim;
// every key is always emitted (options/evidence arrays never null;
// recommendation/resolve may be null; step_id/task_id empty strings when
// the subject carries no such link — the Dart model parses them as
// strings).
type AttentionItem struct {
	ID             string                   `json:"id"`
	Kind           string                   `json:"kind"`
	ProjectID      string                   `json:"project_id"`
	GoalID         string                   `json:"goal_id"`
	PlanID         string                   `json:"plan_id"`
	TaskID         string                   `json:"task_id"`
	StepID         string                   `json:"step_id"`
	Question       string                   `json:"question"`
	Why            string                   `json:"why"`
	Options        []AttentionOption        `json:"options"`
	Recommendation *AttentionRecommendation `json:"recommendation"`
	Evidence       []AttentionEvidence      `json:"evidence"`
	CreatedAt      string                   `json:"created_at"`
	AgeSecs        int64                    `json:"age_secs"`
	Resolve        *AttentionResolve        `json:"resolve"`
}

// ParkedGate is one parked approval-gate row (gate_park.go parker,
// ParkKindGate): kind "goal"/"plan", the gate id (goal/plan id), and
// when the gate was raised. The daemon fills the seam over the park
// store; rpc stays park-type-agnostic besides this struct.
type ParkedGate struct {
	GateKind    string
	GateID      string
	RequestedAt time.Time
}

// AttentionPendingChange is one staged file change as the attention feed
// consumes it (the `changes` source). Deliberately a plain seam struct:
// internal/rpc cannot import internal/tools/builtin (the registry's package)
// without an import cycle, so the daemon maps builtin.PendingChange into this
// shape. Diff travels so the item's why text can state the change size; it is
// never emitted in the item (the feed carries no file bodies).
type AttentionPendingChange struct {
	ID        string
	SessionID string
	FilePath  string
	Diff      string
	CreatedAt time.Time
}

// AttentionSessionScope is one session's project attribution — the bridge
// between the feed's GOAL/PROJECT scope and the change source's SESSION scope
// (session.project_id / session.goal_id). The daemon maps
// session.ProjectScope into this shape.
type AttentionSessionScope struct {
	SessionID string
	ProjectID string
	GoalID    string
}

// AttentionDeps wires the feed's sources. TasksDB/PlansDB are the same
// handles project.missions uses; the goal/park/budget/session/change seams are
// injected closures (nil degrades its kind to absent, never an error).
type AttentionDeps struct {
	// TasksDB / PlansDB are the store handles (task.Store.DB() /
	// plan.SQLiteStore.DB()). TasksDB nil => the call answers a clear
	// error; PlansDB nil => no project attribution ("" buckets).
	TasksDB func() *sql.DB
	PlansDB func() *sql.DB
	// GetGoal resolves a goal id to the frozen C3 goal block (same seam
	// as ProjectMissionsDeps.GetGoal): used for the goal subject text
	// on gate_approval items. (nil, nil) = no such goal.
	GetGoal func(ctx context.Context, goalID string) (*GoalGraphNode, error)
	// ListParkedGates enumerates parked approval gates (goal-kind rows
	// produce gate_approval items; other kinds are ignored — plan
	// approval parks already surface as awaiting_approval tasks).
	// nil => kind absent from the feed.
	ListParkedGates func(ctx context.Context) ([]ParkedGate, error)
	// TaskCosts returns the live per-task USD cost map + configured
	// per-task cost cap (0 = no cap => kind absent). NON-DURABLE: the
	// in-memory Budget snapshot, staleness stated in the item why text.
	// nil => kind absent.
	TaskCosts func(ctx context.Context) (costs map[string]float64, perTaskCostCap float64)
	// ListSessionScopes resolves the session->project/goal attribution for
	// every session bound to projectID ("" = every session bound to some
	// project), in ONE bulk read. This is the scope bridge for the
	// session-scoped `changes` source: a change carries a session id, never
	// a project, so the feed needs the binding before it can place the item.
	// Either this or ListPendingChanges nil => kind absent.
	ListSessionScopes func(ctx context.Context, projectID string) ([]AttentionSessionScope, error)
	// ListPendingChanges is the AGGREGATE pending-change read: every staged
	// change for a SET of session ids in ONE pass. The feed calls it ONCE per
	// attention.list call, never once per session (an N-query feed is what
	// issue #287 exists to avoid). Empty/nil ids = every pending change.
	ListPendingChanges func(ctx context.Context, sessionIDs []string) ([]AttentionPendingChange, error)
	// ListPendingToolCalls is the #304 aggregate read over the confirm
	// sink: every parked NeedsConfirm tool call for a SET of session ids
	// in ONE pass (same shape rule as ListPendingChanges). Empty/nil ids
	// = every parked call. nil => the tool_confirm kind is absent.
	ListPendingToolCalls func(ctx context.Context, sessionIDs []string) ([]AttentionPendingToolCall, error)

	// GoalBudgetCaps returns the goal ids with a set per-goal USD cap and
	// the cap for each, in ONE bulk read (issue #290; the seam
	// internal/rpc cannot express against internal/employee directly —
	// the layering rule). Empty/nil map = no capped goals. nil => the
	// budget_cap kind is absent.
	GoalBudgetCaps func(ctx context.Context) (map[string]float64, error)

	// GoalSpend is the #290 aggregate spend read: each goal id's spent
	// USD total (the goal's llm_calls fold — the same C2 rows the rollup
	// folds), ONE pass, never one query per goal. nil => kind absent.
	GoalSpend func(ctx context.Context) ([]GoalSpendEntry, error)
}

// AttentionPendingToolCall is one parked NeedsConfirm tool call as the
// attention feed consumes it (the `tool_confirm` source, issue #304).
// Plain seam struct, same layering rule as AttentionPendingChange:
// internal/rpc cannot import internal/agent.
type AttentionPendingToolCall struct {
	ID        string
	SessionID string
	AgentID   string
	ToolName  string
	Action    string
	Risk      string
	ArgsJSON  string
	CreatedAt time.Time
}

// AttentionHandler serves attention.list over the same OW-C1 join used
// for scoping (project.missions' collectGoals), so a scoped call sees
// exactly that project's goals' asks.
type AttentionHandler struct {
	deps     AttentionDeps
	joinDeps ProjectMissionsDeps
	// budgetTripped is the #290 per-goal cap trip state: goal ids whose
	// crossing episode has been published. Guarded by budgetTrippedMu
	// (attention.list can be called concurrently). A goal leaves the set
	// when spend falls back under its cap (re-arm) — see
	// budgetCapAttentionItems.
	budgetTrippedMu sync.Mutex
	budgetTripped   map[string]struct{}
}

// NewAttentionHandler builds the handler from the injected seams.
func NewAttentionHandler(deps AttentionDeps) *AttentionHandler {
	joinDeps := ProjectMissionsDeps{
		PlansDB: deps.PlansDB,
		TasksDB: deps.TasksDB,
	}
	return &AttentionHandler{
		deps:          deps,
		joinDeps:      joinDeps,
		budgetTripped: map[string]struct{}{},
	}
}

// RegisterAttentionMethods registers attention.list on server. Nil-safe.
func (h *AttentionHandler) RegisterAttentionMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("attention.list", h.handleAttentionList)
}

// RegisterAttentionRPC is the daemon-side registration seam (mirrors
// RegisterProjectMissionsRPC).
func RegisterAttentionRPC(server *Server, deps AttentionDeps) {
	if server == nil {
		return
	}
	NewAttentionHandler(deps).RegisterAttentionMethods(server)
}

// handleAttentionList answers attention.list {"project_id": "..."}
// ("" = all projects).
func (h *AttentionHandler) handleAttentionList(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		ProjectID string `json:"project_id"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, fmt.Errorf("attention.list: bad params: %w", err)
		}
	}
	tasksDB := dbOrNil(h.deps.TasksDB)
	if tasksDB == nil {
		return nil, fmt.Errorf("attention.list: task store not configured")
	}

	items := []AttentionItem{}

	// Goal set + project attribution: the OW-C1 join (plans.project_id
	// -> plans.goal_id + plans.task_id -> tasks.goal_id). All-scope
	// sees every plan-reachable goal; a scoped call only its own.
	goalOrder, goalProject := h.scopeGoals(ctx, params.ProjectID)

	// plan_id attribution: first plan per goal (cheap one pass; the
	// gate pins plan_id presence, the join already orders plans by
	// created_at). task->goal map serves the budget source too.
	planByGoal, taskGoal, err := h.readLinkMaps(ctx, tasksDB, goalProject)
	if err != nil {
		return nil, err
	}

	for _, goalID := range goalOrder {
		goalItems, err := openAttentionItems(ctx, tasksDB, goalID, goalProject[goalID], planByGoal[goalID])
		if err != nil {
			return nil, err
		}
		items = append(items, goalItems...)
	}

	// Source 4 — gate_approval (live park-store state, not a task-store
	// row: never counted in project.missions asks, see the header).
	if h.deps.ListParkedGates != nil {
		parked, err := h.deps.ListParkedGates(ctx)
		if err != nil {
			return nil, fmt.Errorf("attention.list: parked gates: %w", err)
		}
		for _, g := range parked {
			if g.GateKind != "goal" {
				continue
			}
			proj, inScope := goalProject[g.GateID]
			if !inScope {
				// Parked goal the join never reached: Unassigned in
				// the all-scope call, excluded from a scoped call.
				if params.ProjectID != "" {
					continue
				}
				proj = ""
			}
			if params.ProjectID != "" && proj != params.ProjectID {
				continue
			}
			item := AttentionItem{
				ID:        attentionID(AttentionKindGateApproval, g.GateID),
				Kind:      AttentionKindGateApproval,
				ProjectID: proj,
				GoalID:    g.GateID,
				Question:  fmt.Sprintf("Approve the parked approval gate for goal %s?", g.GateID),
				Why:       "The goal loop parked its turn on a human-approval gate (internal/gate approval type: the gate never shells out; only an operator releases it).",
				Options: []AttentionOption{
					// #288 pro/con fold-in (additive omitempty): approve
					// releases the parked goal; decline is the documented
					// no-op-with-reason posture (unchanged label).
					{
						Key:       "A",
						Label:     "approve the gate",
						Rationale: "releases the parked goal now; the gate never shells out, so the decision is purely yours",
					},
					// No paired reject RPC exists for parked gates
					// (agents.goals.approve_gate is the only drain
					// route), so B is a documented no-op-with-
					// reason: the goal stays parked.
					{
						Key:       "B",
						Label:     "decline (no server-side gate reject; the goal stays parked)",
						Rationale: "leaves the gate parked; the goal makes no progress until it is approved",
					},
				},
				Evidence:  []AttentionEvidence{{Kind: "gate", Ref: g.GateID}},
				CreatedAt: formatAttentionTime(g.RequestedAt),
				AgeSecs:   attentionAgeSecs(g.RequestedAt),
				Resolve:   &AttentionResolve{RPC: "agents.goals.approve_gate", Params: map[string]any{"goal_id": g.GateID}},
			}
			if h.deps.GetGoal != nil {
				if goal, err := h.deps.GetGoal(ctx, g.GateID); err == nil && goal != nil && goal.Objective != "" {
					item.Question = fmt.Sprintf("Approve the parked approval gate for goal %q?", goal.Objective)
					item.Why = fmt.Sprintf("Goal %s (%s) parked its turn on a human-approval gate; approval releases it, and an approval gate never shells out.", g.GateID, goal.State)
				}
			}
			items = append(items, item)
		}
	}

	// Source 8 — budget_cap (#290): a goal whose spent total crossed its
	// persisted per-goal USD cap. Runs BEFORE the per-task budget source
	// so kinds 1-7 keep their append positions; it renders an item whose
	// resolve raises the cap (re-arm) or continues the goal. The trip is
	// idempotent through the handler's per-goal armed set: one publish
	// per crossing episode, re-armed when spend drops back under the cap
	// (a raise through agents.goals.set_budget_cap or goal.budget_continue).
	if h.deps.GoalBudgetCaps != nil && h.deps.GoalSpend != nil {
		caps, err := h.deps.GoalBudgetCaps(ctx)
		if err != nil {
			return nil, fmt.Errorf("attention.list: goal budget caps: %w", err)
		}
		spend, err := h.deps.GoalSpend(ctx)
		if err != nil {
			return nil, fmt.Errorf("attention.list: goal spend: %w", err)
		}
		// Scoped call: only this project's capped goals (the same
		// attribution the other kinds use — the OW-C1 join's
		// goal->project map; an unknown goal stays in the "" bucket for
		// the all-scope call and is excluded from a scoped one).
		if params.ProjectID != "" {
			scoped := make(map[string]float64, len(caps))
			for gid := range caps {
				if goalProject[gid] == params.ProjectID {
					scoped[gid] = caps[gid]
				}
			}
			caps = scoped
		}
		h.budgetTrippedMu.Lock()
		capItems := budgetCapAttentionItems(caps, spend, planByGoal, goalProject, h.budgetTripped)
		h.budgetTrippedMu.Unlock()
		items = append(items, capItems...)
	}

	// Source 5 — budget (live in-memory state, NON-DURABLE: resets on
	// daemon restart, stale entries evicted — stated in the why text).
	if h.deps.TaskCosts != nil {
		costs, perTaskCap := h.deps.TaskCosts(ctx)
		if perTaskCap > 0 {
			for _, goalID := range goalOrder {
				for taskID, cost := range costs {
					if taskGoal[taskID] != goalID || cost < perTaskCap {
						continue
					}
					items = append(items, AttentionItem{
						ID:        attentionID(AttentionKindBudget, taskID),
						Kind:      AttentionKindBudget,
						ProjectID: goalProject[goalID],
						GoalID:    goalID,
						PlanID:    planByGoal[goalID],
						TaskID:    taskID,
						Question:  fmt.Sprintf("Task %s is over its cost cap — keep it running?", taskID),
						Why:       fmt.Sprintf("Live in-memory budget snapshot: $%.4f spent vs the $%.4f per-task cap. The snapshot is advisory — it resets on daemon restart and evicts idle tasks — so treat it as pressure, not a ledger. Continuing only clears the ask by raising the cap (out of scope here).", cost, perTaskCap),
						Options: []AttentionOption{
							// #288 pro/con fold-in: one-line rationale per
							// option, derived from the live snapshot the why
							// text already names (continue keeps spending up
							// to the cap; stop freezes it). Additive omitempty
							// keys — older clients never see them change.
							//
							// Issue #292: option A carries its own resolve —
							// goal.budget_continue IS a registered RPC, so
							// the continue button dispatches the cap-raise
							// (2x the current cap, past the spent amount)
							// and resumes the budget-stopped goal.
							{
								Key:       "A",
								Label:     "continue",
								Rationale: "keeps the task running; future calls stay allowed until the (unchanged) cap stops it again",
								Resolve: &AttentionResolve{
									RPC: "goal.budget_continue",
									Params: map[string]any{
										"goal_id":     goalID,
										"task_id":     taskID,
										"new_cap_usd": perTaskCap * 2,
										"reason":      "operator continue from the overwatch attention feed",
									},
								},
							},
							{
								Key:       "B",
								Label:     "stop task",
								Rationale: "cancels the task now; spend freezes at the amount already recorded",
							},
						},
						Recommendation: &AttentionRecommendation{Key: "B", Rationale: "the task already crossed its configured cost cap"},
						// Evidence: the ask has no persisted record id
						// (in-memory source); the task ledger scope
						// is the ref.
						Evidence:  []AttentionEvidence{{Kind: "journal", Ref: taskID}},
						CreatedAt: formatAttentionTime(time.Now().UTC()),
						AgeSecs:   0,
						Resolve:   &AttentionResolve{RPC: "task.cancel", Params: map[string]any{"task_id": taskID}},
					})
				}
			}
		}
	}

	// Source 6 — changes (staged file changes, session-scoped at the
	// source and project-attributed through the session binding). Runs
	// last so every existing kind keeps its position in the feed.
	changeItems, err := h.changesAttentionItems(ctx, params.ProjectID, planByGoal)
	if err != nil {
		return nil, err
	}
	items = append(items, changeItems...)

	// Source 7 — tool_confirm (#304): parked NeedsConfirm tool calls
	// (the mid-turn HITL confirm sink). Session-scoped at the source
	// exactly like `changes`; runs after it so the kind order stays
	// append-stable for older clients.
	confirmItems, err := h.toolConfirmAttentionItems(ctx, params.ProjectID, planByGoal)
	if err != nil {
		return nil, err
	}
	items = append(items, confirmItems...)

	return map[string]any{"items": items}, nil
}

// toolConfirmAttentionItems is source 7 (issue #304): the `tool_confirm`
// kind. Same two-aggregate-read shape as the changes source:
// ListSessionScopes for the session->project/goal bridge, then
// ListPendingToolCalls as ONE pass over the confirm sink. Each item
// resolves through tool_calls.confirm (item-level = approve; option B =
// reject at option level) — both are registered RPCs
// (internal/daemon/confirm_rpc.go).
func (h *AttentionHandler) toolConfirmAttentionItems(ctx context.Context, projectID string, planByGoal map[string]string) ([]AttentionItem, error) {
	if h.deps.ListSessionScopes == nil || h.deps.ListPendingToolCalls == nil {
		return nil, nil
	}

	scopes, err := h.deps.ListSessionScopes(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("attention.list: session scopes: %w", err)
	}
	scopeBySession := make(map[string]AttentionSessionScope, len(scopes))
	sessionIDs := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		scopeBySession[sc.SessionID] = sc
		sessionIDs = append(sessionIDs, sc.SessionID)
	}
	if len(sessionIDs) == 0 {
		return nil, nil
	}

	parked, err := h.deps.ListPendingToolCalls(ctx, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("attention.list: pending tool calls: %w", err)
	}
	if len(parked) == 0 {
		return nil, nil
	}

	items := []AttentionItem{}
	for _, p := range parked {
		sc, inScope := scopeBySession[p.SessionID]
		if !inScope {
			continue
		}
		if projectID != "" && sc.ProjectID != projectID {
			continue
		}
		if p.ID == "" {
			continue
		}
		goalID := sc.GoalID
		planID := ""
		if goalID != "" {
			planID = planByGoal[goalID]
		}
		subject := p.ToolName
		if subject == "" {
			subject = p.ID
		}
		createdAt := p.CreatedAt
		items = append(items, AttentionItem{
			ID:        attentionToolConfirmID(p.SessionID, p.ID),
			Kind:      AttentionKindToolConfirm,
			ProjectID: sc.ProjectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    "",
			StepID:    "",
			Question:  fmt.Sprintf("Approve the parked %s call from session %s?", subject, p.SessionID),
			Why: fmt.Sprintf("Session %s (agent %s) called %s (action %s, risk %s, args %s); the call needs operator confirmation before it runs. Approving executes it through the normal dispatch path; rejecting drops it — the agent's turn already ended with the confirmation id %s.",
				p.SessionID, p.AgentID, p.ToolName, p.Action, p.Risk, p.ArgsJSON, p.ID),
			Options: []AttentionOption{
				{Key: "A", Label: "approve call"},
				{
					Key:   "B",
					Label: "reject call",
					Resolve: &AttentionResolve{
						RPC:    "tool_calls.confirm",
						Params: map[string]any{"id": p.ID, "approve": false},
					},
				},
			},
			Recommendation: &AttentionRecommendation{
				Key:       "A",
				Rationale: "the parked call is the agent's staged messaging action; approving executes it once, rejecting leaves nothing sent",
			},
			Evidence:  []AttentionEvidence{{Kind: "change", Ref: p.ID}},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
			// Item-level resolve: tool_calls.confirm approve — the
			// SIXTH item-level resolve verb (the sanctioned widening
			// of OW-C2's pinned verb set for this kind, mirroring the
			// changes.accept widening for `changes`).
			Resolve: &AttentionResolve{
				RPC:    "tool_calls.confirm",
				Params: map[string]any{"id": p.ID, "approve": true},
			},
		})
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items, nil
}

// attentionToolConfirmID is the deterministic id for a tool_confirm item:
// the OW-C2 att:<kind>:<subject> form with the session-qualified subject
// (a confirmation id alone is not unique across the all-scope feed).
func attentionToolConfirmID(sessionID, confID string) string {
	return attentionID(AttentionKindToolConfirm, sessionID+":"+confID)
}

// changesAttentionItems is source 6: the `changes` kind. Two reads, both
// aggregate, neither scaled by the number of sessions:
//
//  1. ListSessionScopes(projectID) — ONE bulk session->project/goal read.
//     Scoped calls get that project's sessions; the all-scope call ("" )
//     gets every session bound to SOME project, which is exactly the
//     all-scope rule: an unbound session's change cannot be attributed and
//     is left out rather than dumped in the Unassigned bucket (a file change
//     with no project is not a project ask).
//  2. ListPendingChanges(ids) — ONE aggregate pending-change read over that
//     id set. Deliberately not `changes.list {session_id}` per session: the
//     N+1 shape is what made this source impossible before issue #287.
//
// A change's goal comes from the session binding (session.goal_id); plan_id
// then comes from the same first-plan-per-goal map the other kinds use.
// task_id is empty — a staged write belongs to a session, not to a task, and
// OW-C2 requires the key to be present as a string either way.
func (h *AttentionHandler) changesAttentionItems(ctx context.Context, projectID string, planByGoal map[string]string) ([]AttentionItem, error) {
	if h.deps.ListSessionScopes == nil || h.deps.ListPendingChanges == nil {
		return nil, nil
	}

	scopes, err := h.deps.ListSessionScopes(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("attention.list: session scopes: %w", err)
	}
	scopeBySession := make(map[string]AttentionSessionScope, len(scopes))
	sessionIDs := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		if sc.SessionID == "" {
			continue
		}
		scopeBySession[sc.SessionID] = sc
		sessionIDs = append(sessionIDs, sc.SessionID)
	}
	if len(sessionIDs) == 0 {
		// No session is bound into this scope: answer without touching
		// the change registry at all.
		return nil, nil
	}

	changes, err := h.deps.ListPendingChanges(ctx, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("attention.list: pending changes: %w", err)
	}
	if len(changes) == 0 {
		return nil, nil
	}

	// Deterministic order: oldest first, id as the tie-break. The registry
	// already returns a stable order, but the seam is an injected closure —
	// sorting here keeps item order fixed for any implementation, which the
	// idempotency guarantee depends on.
	ordered := make([]AttentionPendingChange, len(changes))
	copy(ordered, changes)
	sort.SliceStable(ordered, func(i, j int) bool {
		if !ordered[i].CreatedAt.Equal(ordered[j].CreatedAt) {
			return ordered[i].CreatedAt.Before(ordered[j].CreatedAt)
		}
		return ordered[i].ID < ordered[j].ID
	})

	items := []AttentionItem{}
	for _, c := range ordered {
		sc, inScope := scopeBySession[c.SessionID]
		if !inScope {
			continue
		}
		// Belt and braces: ListSessionScopes already filtered, but the
		// seam is injected and a scoped call must never leak another
		// project's file changes.
		if projectID != "" && sc.ProjectID != projectID {
			continue
		}
		if c.ID == "" {
			continue
		}

		goalID := sc.GoalID
		planID := ""
		if goalID != "" {
			planID = planByGoal[goalID]
		}

		added, removed := countDiffLines(c.Diff)
		subject := c.FilePath
		if subject == "" {
			subject = c.ID
		}
		createdAt := c.CreatedAt
		items = append(items, AttentionItem{
			ID:        attentionChangeID(c.SessionID, c.ID),
			Kind:      AttentionKindChanges,
			ProjectID: sc.ProjectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    "",
			Question:  fmt.Sprintf("Accept the staged change to %s?", subject),
			Why: fmt.Sprintf("Session %s staged a write to %s (%d added, %d removed lines). Accepting applies it through the shared accept path (fence re-check, drift check, write, journal record); rejecting leaves the file untouched. The change expires on its own if left alone.",
				c.SessionID, subject, added, removed),
			Options: []AttentionOption{
				{Key: "A", Label: "accept change"},
				{
					Key:   "B",
					Label: "reject change",
					// Option-level resolve (leaf-07 slot): changes.reject
					// is a registered RPC (internal/daemon/changes_rpc.go)
					// whose params are the same {id} shape as accept.
					Resolve: &AttentionResolve{
						RPC:    "changes.reject",
						Params: map[string]any{"id": c.ID},
					},
				},
			},
			Recommendation: &AttentionRecommendation{
				Key:       "A",
				Rationale: "the staged change is the agent's proposed write; accepting is the decision the user is being asked for, and it is journalled so it can be reverted",
			},
			Evidence:  []AttentionEvidence{{Kind: "change", Ref: c.ID}},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
			// Item-level resolve: changes.accept with the {id} params the
			// registered handler binds — the same accept path the HTTP
			// route POST /api/v1/pending-changes/{id}/accept calls.
			Resolve: &AttentionResolve{RPC: "changes.accept", Params: map[string]any{"id": c.ID}},
		})
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items, nil
}

// countDiffLines counts the added/removed lines of a unified diff preview
// (the +/- body lines the builtin diff generator emits; the ---/+++ headers
// are skipped). Unparseable/absent diffs degrade to 0/0 — the why text then
// states a size of zero rather than failing the feed.
func countDiffLines(diff string) (added, removed int) {
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

// attentionChangeID is the deterministic id for a change item: the OW-C2
// att:<kind>:<subject> form with the session qualified subject, because a
// change id alone is not unique across the feed's all-scope view and the id
// must stay stable (and idempotent) for a given staged change.
func attentionChangeID(sessionID, changeID string) string {
	return attentionID(AttentionKindChanges, sessionID+":"+changeID)
}

// scopeGoals runs the OW-C1 join for the feed's goal set: goal ids in
// first-seen order with their project attribution ("" = Unassigned).
// plansDB missing => the feed runs unscoped over every task-store goal.
func (h *AttentionHandler) scopeGoals(ctx context.Context, projectID string) ([]string, map[string]string) {
	plansDB := dbOrNil(h.deps.PlansDB)
	if plansDB == nil {
		// No plan store: fall back to every goal the task table knows,
		// all attributed to the "" bucket (scoping degrades, the feed
		// stays answerable).
		goals := []string{}
		proj := map[string]string{}
		if tasksDB := dbOrNil(h.deps.TasksDB); tasksDB != nil {
			rows, err := tasksDB.QueryContext(ctx, `SELECT DISTINCT goal_id FROM tasks WHERE goal_id IS NOT NULL AND goal_id <> '' ORDER BY goal_id`)
			if err == nil {
				defer rows.Close()
				for rows.Next() {
					var gid string
					if err := rows.Scan(&gid); err == nil {
						if _, seen := proj[gid]; !seen {
							goals = append(goals, gid)
							proj[gid] = ""
						}
					}
				}
			}
		}
		return goals, proj
	}
	missions := NewProjectMissionsHandler(h.joinDeps)
	order, proj, err := missions.collectGoals(ctx, plansDB, projectID)
	if err != nil {
		return []string{}, map[string]string{}
	}
	return order, proj
}

// readLinkMaps does one cheap pass for the feed's attribution: first
// plan id per goal (plans ordered by created_at, same posture as the
// OW-C1 join) and the task->goal map (budget source needs goal
// attribution for ids that only exist in the live cost snapshot).
func (h *AttentionHandler) readLinkMaps(ctx context.Context, tasksDB *sql.DB, goalProject map[string]string) (map[string]string, map[string]string, error) {
	planByGoal := map[string]string{}
	if plansDB := dbOrNil(h.deps.PlansDB); plansDB != nil {
		rows, err := plansDB.QueryContext(ctx, `SELECT goal_id, id FROM plans WHERE goal_id IS NOT NULL AND goal_id <> '' ORDER BY created_at ASC, id ASC`)
		if err != nil {
			return nil, nil, fmt.Errorf("attention.list: plan links: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var goalID, planID sql.NullString
			if err := rows.Scan(&goalID, &planID); err != nil {
				return nil, nil, fmt.Errorf("attention.list: scan plan link: %w", err)
			}
			if goalID.String != "" && planID.String != "" {
				if _, seen := planByGoal[goalID.String]; !seen {
					planByGoal[goalID.String] = planID.String
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, nil, fmt.Errorf("attention.list: plan link rows: %w", err)
		}
		rows.Close()
	}

	taskGoal := map[string]string{}
	trows, err := tasksDB.QueryContext(ctx, `SELECT id, goal_id FROM tasks`)
	if err != nil {
		return nil, nil, fmt.Errorf("attention.list: task goal map: %w", err)
	}
	defer trows.Close()
	for trows.Next() {
		var taskID string
		var goalID sql.NullString
		if err := trows.Scan(&taskID, &goalID); err != nil {
			return nil, nil, fmt.Errorf("attention.list: scan task goal map: %w", err)
		}
		taskGoal[taskID] = goalID.String
	}
	if err := trows.Err(); err != nil {
		return nil, nil, fmt.Errorf("attention.list: task goal map rows: %w", err)
	}
	return planByGoal, taskGoal, nil
}

// openAttentionItems is THE assembly (leaf 01 handoff "one count path"):
// the three durable task-store attention sources for one goal, returned
// as items. countOpenAttentionItems (project.missions asks) is its len()
// projection and project.missions result.attention is fed from the same
// call, so asks == len(attention-for-goal) by construction. Source
// rules, over existing rows only (no new tables/columns):
//
//   - task_approval: tasks WHERE state='awaiting_approval' (task.go:20)
//   - reopen:        steps in state 'rejected' with no successful
//     revision (the same resolution rule as internal/task/step.go's
//     AreAllCompleted / PromoteReadySteps: a successfully-terminal
//     revision step naming the original as its LAST depends_on entry
//     resolves the rejection)
//   - blocked:       tasks in state 'pending' with a pending step whose
//     dependency is terminally unsatisfied (failed, or rejected without
//     a successful revision)
func openAttentionItems(ctx context.Context, tasksDB *sql.DB, goalID, projectID, planID string) ([]AttentionItem, error) {
	trows, err := tasksDB.QueryContext(ctx,
		`SELECT id, name, state, updated_at FROM tasks WHERE goal_id = ?`, goalID)
	if err != nil {
		return nil, fmt.Errorf("attention: tasks for %s: %w", goalID, err)
	}
	defer trows.Close()
	type taskInfo struct {
		name   string
		state  string
		updtAt string
	}
	tasks := map[string]taskInfo{}
	taskOrder := []string{}
	for trows.Next() {
		var (
			id, state string
			name      sql.NullString
			updtAt    sql.NullString
		)
		if err := trows.Scan(&id, &name, &state, &updtAt); err != nil {
			return nil, fmt.Errorf("attention: scan task: %w", err)
		}
		if _, seen := tasks[id]; !seen {
			taskOrder = append(taskOrder, id)
		}
		tasks[id] = taskInfo{name: name.String, state: state, updtAt: updtAt.String}
	}
	if err := trows.Err(); err != nil {
		return nil, fmt.Errorf("attention: task rows: %w", err)
	}
	trows.Close()

	srows, err := tasksDB.QueryContext(ctx,
		`SELECT s.task_id, s.id, s.state, s.depends_on, s.review_reason, s.updated_at
		 FROM task_steps s JOIN tasks t ON t.id = s.task_id
		 WHERE t.goal_id = ?
		 ORDER BY s.task_id ASC, s.sequence ASC`, goalID)
	if err != nil {
		return nil, fmt.Errorf("attention: steps for %s: %w", goalID, err)
	}
	defer srows.Close()
	type stepInfo struct {
		taskID       string
		state        string
		dependsOn    []string
		reviewReason string
		updtAt       string
	}
	steps := map[string]stepInfo{}
	stepOrder := []string{}
	for srows.Next() {
		var (
			stepID    string
			st        stepInfo
			dependsOn sql.NullString
			reason    sql.NullString
			updtAt    sql.NullString
		)
		if err := srows.Scan(&st.taskID, &stepID, &st.state, &dependsOn, &reason, &updtAt); err != nil {
			return nil, fmt.Errorf("attention: scan step: %w", err)
		}
		st.reviewReason = reason.String
		st.updtAt = updtAt.String
		if dependsOn.Valid && dependsOn.String != "" {
			if err := json.Unmarshal([]byte(dependsOn.String), &st.dependsOn); err != nil {
				return nil, fmt.Errorf("attention: step depends_on: %w", err)
			}
		}
		if _, seen := steps[stepID]; !seen {
			stepOrder = append(stepOrder, stepID)
		}
		steps[stepID] = st
	}
	if err := srows.Err(); err != nil {
		return nil, fmt.Errorf("attention: step rows: %w", err)
	}
	srows.Close()

	// Rejections resolved by a successful revision (step.go rule; same
	// inference as goal_graph's readSteps revision_of).
	resolvedRejected := map[string]bool{}
	for _, sid := range stepOrder {
		s := steps[sid]
		if task.StepState(s.state).IsSuccessfullyTerminal() &&
			task.IsRevisionStep(sid) && len(s.dependsOn) > 0 {
			resolvedRejected[s.dependsOn[len(s.dependsOn)-1]] = true
		}
	}

	items := []AttentionItem{}

	// Source 1 — task_approval.
	for _, tid := range taskOrder {
		t := tasks[tid]
		if t.state != string(task.StateAwaitingApproval) {
			continue
		}
		subject := t.name
		if subject == "" {
			subject = tid
		}
		createdAt := parseAttentionTime(t.updtAt)
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindTaskApproval, tid),
			Kind:      AttentionKindTaskApproval,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    tid,
			Question:  fmt.Sprintf("Approve the plan for task %q?", subject),
			Why:       fmt.Sprintf("Task %s is parked in state awaiting_approval; it executes only after an approval, and stays parked otherwise.", tid),
			Options: []AttentionOption{
				{Key: "A", Label: "approve"},
				{
					Key:   "B",
					Label: "reject",
					// Leaf-07 option-level wiring: task.reject IS a
					// registered rpc (task_approval.go), so the
					// paired B option dispatches it instead of
					// rendering disabled; the item-level resolve
					// stays task.approve (backward shape).
					Resolve: &AttentionResolve{
						RPC:    "task.reject",
						Params: map[string]any{"task_id": tid},
					},
				},
			},
			Evidence:  []AttentionEvidence{},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
			// resolve names the approve action (the params load
			// into task.approve's request shape); option B is
			// task.reject with {task_id, reason}.
			Resolve: &AttentionResolve{RPC: "task.approve", Params: map[string]any{"task_id": tid}},
		})
	}

	// Source 2 — reopen (unresolved rejected steps).
	for _, sid := range stepOrder {
		s := steps[sid]
		if s.state != string(task.StepRejected) || resolvedRejected[sid] {
			continue
		}
		createdAt := parseAttentionTime(s.updtAt)
		why := fmt.Sprintf("Step %s was rejected and no successful revision has replaced it, so its task cannot complete without a rework.", sid)
		if s.reviewReason != "" {
			why = fmt.Sprintf("Step %s was rejected (%s) and no successful revision has replaced it.", sid, s.reviewReason)
		}
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindReopen, sid),
			Kind:      AttentionKindReopen,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    s.taskID,
			StepID:    sid,
			Question:  fmt.Sprintf("Reopen task %s to revise rejected step %s?", s.taskID, sid),
			Why:       why,
			Options: []AttentionOption{
				{Key: "A", Label: "reopen for revision"},
				{Key: "B", Label: "leave closed"},
			},
			Recommendation: &AttentionRecommendation{Key: "A", Rationale: "an unresolved rejection blocks the task's completion — accepting reopens it with one revision step carrying the reviewer reason"},
			Evidence:       []AttentionEvidence{{Kind: "verdict", Ref: sid}},
			CreatedAt:      formatAttentionTime(createdAt),
			AgeSecs:        attentionAgeSecs(createdAt),
			// Foundation C4 shape: goal.reopen requires
			// {goal_id, task_id, reason}; the reason is the
			// rejection feedback, verbatim when stored.
			Resolve: &AttentionResolve{RPC: "goal.reopen", Params: map[string]any{
				"goal_id": goalID,
				"task_id": s.taskID,
				"reason":  attentionReopenReason(s.reviewReason, sid),
			}},
		})
	}

	// Source 3 — blocked (pending tasks with terminally-unsatisfied deps).
	blockedTask := map[string]bool{}
	for _, sid := range stepOrder {
		s := steps[sid]
		if s.state != string(task.StepPending) {
			continue
		}
		t, ok := tasks[s.taskID]
		if !ok || t.state != string(task.StatePending) || blockedTask[s.taskID] {
			continue
		}
		var blocker string
		for _, dep := range s.dependsOn {
			ds, known := steps[dep]
			if !known {
				continue
			}
			dState := task.StepState(ds.state)
			if dState == task.StepFailed ||
				(dState == task.StepRejected && !resolvedRejected[dep]) {
				blockedTask[s.taskID] = true
				blocker = dep
				break
			}
		}
		if !blockedTask[s.taskID] {
			continue
		}
		subject := t.name
		if subject == "" {
			subject = s.taskID
		}
		createdAt := parseAttentionTime(t.updtAt)
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindBlocked, s.taskID),
			Kind:      AttentionKindBlocked,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    s.taskID,
			Question:  fmt.Sprintf("Task %q is blocked on a dead dependency — acknowledge or cancel it?", subject),
			Why:       fmt.Sprintf("Task %s is pending but step %s depends on %s, which failed terminally and no revision resolves it; nothing will promote this task.", s.taskID, sid, blocker),
			Options: []AttentionOption{
				{Key: "A", Label: "acknowledge"},
				{Key: "B", Label: "cancel task"},
			},
			// Read-only item (OW-C2): acknowledge is client-local
			// and cancel rides option B's task.cancel name; no
			// single server action to pin, so resolve is null.
			Resolve:   nil,
			Evidence:  []AttentionEvidence{{Kind: "verdict", Ref: blocker}},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
		})
	}
	return items, nil
}

func attentionID(kind, subjectID string) string {
	return "att:" + kind + ":" + subjectID
}

// attentionReopenReason keeps goal.reopen's required reason non-empty
// (the handler refuses a blank one): the stored rejection feedback when
// present, else a deterministic stand-in naming the step.
func attentionReopenReason(reviewReason, stepID string) string {
	if reviewReason != "" {
		return reviewReason
	}
	return "attention feed: rejected step " + stepID + " has no successful revision"
}

// parseAttentionTime reads a stored RFC3339 timestamp; unparseable/empty
// values degrade to the zero time (age falls back to 0, created_at to
// the raw string via formatAttentionTime's zero check).
func parseAttentionTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	return time.Time{}
}

func formatAttentionTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func attentionAgeSecs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	age := int64(time.Now().UTC().Sub(t.UTC()).Seconds())
	if age < 0 {
		return 0
	}
	return age
}

// dbOrNil resolves an injected DB getter.
func dbOrNil(get func() *sql.DB) *sql.DB {
	if get == nil {
		return nil
	}
	return get()
}
