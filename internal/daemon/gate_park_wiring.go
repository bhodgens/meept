// gate_park_wiring.go wires the checkpointed gate parker (hitl-notifications
// leaf 02, contract C5) into the daemon:
//
//   - ONE dedicated TurnParker scoped ParkKindGate over the SHARED
//     parks.db ParkStore (kind-scoped rows, same table) -- no second park
//     path, no second persistence mechanism;
//   - gate PARKS ride the plan.submitting bus event: when a plan enters
//     pending_approval (the human gate), the gate checkpoint persists
//     with the plan id as GateID;
//   - gate RESUMES ride TWO pinned choke points: the plan.approved bus
//     event (every plan approval surface -- RPC plan.approve, HTTP
//     PlanService.Approve, CLI plans approve, manager auto-approve --
//     funnels through PlanManager.ApprovePlan, which publishes it) and
//     the agents.goals.approve RPC path (Manager.ApprovePlan -> the same
//     plan.approved event covers tier-2 goal plans, since the employee
//     PlanDisposer delegates to the same PlanManager);
//   - gate RELEASES ride the plan terminal-decision events (M-12 / C-K3):
//     plan.rejected / plan.cancelled (both published by PlanManager with
//     plan_id) discard the parked gate WITHOUT resuming it, so no gate
//     row outlives its plan's terminal decision;
//   - the TurnParker's Start re-arm (components.Start, after goal-loop
//     registration) re-arms gate rows parked before a restart, so a
//     late approval still resumes (T3).
package daemon

import (
	"context"
	"encoding/json"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

// wireGateParker constructs the gate TurnParker + GateParker on the
// components. The resume callback is nil at construction: resume is
// event-driven (ResumeByKey from the approval pump below), never
// time-driven, so Start's poller simply finds nothing due. A missing
// park store leaves the gate parker nil (checkpointing off, logged).
func (c *Components) wireGateParker() {
	if c == nil || c.Logger == nil {
		return
	}
	if c.ParkStore == nil {
		c.Logger.Info("gate checkpointing disabled: park store unavailable")
		return
	}
	parker := agent.NewGateTurnParker(
		c.Logger.With("component", "gate-turn-parker"),
		func(ctx context.Context, rec agent.ParkedTurnRecord) {
			// Resume path (approval via ResumeByKey): the approval side
			// (PlanManager.ApprovePlan) already advanced the plan; the
			// checkpoint's job here is the terminal log line plus the
			// user-facing notification (hitl-notifications leaf 03). A
			// re-park here would resurrect the gate after its approval.
			data, _, err := agent.DecodeGatePark(rec)
			if err != nil {
				c.Logger.Warn("gate park resumed with undecodable payload -- dropped",
					"session_id", rec.SessionID, "error", err)
				return
			}
			// User-facing surface: push through the existing notification
			// emitter. SessionID rides the event so the menubar tap
			// resolves the meept://session/<id> deep link (C6); the HTTP
			// push channel fans the same event out over /ws/notifications.
			// Copy is kind-aware (e25f2512 follow-up): plan rows keep the
			// original plan wording byte-identical; goal rows name the
			// goal gate instead of pretending a plan was approved.
			if c.NotificationEmitter != nil {
				title, body := gateNotificationCopy(data)
				c.NotificationEmitter.PublishNotification(
					data.SessionID, "gate", NotificationTypeInfo,
					title, body,
				)
			}
			// Audit HITL-1: goal-kind rows re-enter the owning loop's
			// completion replay (the goal-gate resume callback resolves
			// the loop by employee_id from the row's re-entry payload).
			// Plan rows keep the notify-only path above. The drain ctx
			// carries the invoke-mutex-held marker when this callback
			// rides the manager-routed ResumeGoalGateParked drain (see
			// goalGateDrainLockedKey); unmarked drains serialize inside
			// resumeGoalGateFromDrain itself.
			if data.GateKind == goalGateApprovalKind {
				c.resumeGoalGateFromDrain(ctx, data)
			}
			c.Logger.Info("gate checkpoint resumed",
				"gate_kind", data.GateKind,
				"gate_id", data.GateID,
				"session_id", data.SessionID,
			)
		},
	)
	parker.SetParkPersistence(c.ParkStore, agent.ParkKindGate)
	// C-K1 (tree 04 leaf 01): owner "gate" — ParkKindGate is already this
	// parker's exclusive kind, but the owner stamp keeps every row
	// self-describing and matches the migrate backfill (kind=gate -> 'gate').
	parker.SetPersistenceOwner(agent.ParkOwnerGate)
	c.GateParker = agent.NewGateParker(c.Logger.With("component", "gate-parker"), parker)
}

// pumpGateApprovals drains the plan.approved subscription and resumes
// the matching gate park. Mirrors the evolver approval bridge's pump
// shape: one subscriber, components-context lifetime, undecodable
// payloads logged and skipped.
func (c *Components) pumpGateApprovals(ctx context.Context, sub *bus.Subscriber) {
	for {
		select {
		case <-ctx.Done():
			c.msgBus.Unsubscribe(sub)
			return
		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			c.handleGateApproved(msg)
		}
	}
}

// handleGateApproved processes one plan.approved event: resume the gate
// park keyed to that plan. A missing park (plan approved without a
// checkpoint, e.g. auto-approve mode) is a no-op.
func (c *Components) handleGateApproved(msg *models.BusMessage) {
	if msg == nil || c.GateParker == nil {
		return
	}
	var payload struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.PlanID == "" {
		c.Logger.Warn("gate resume: undecodable plan.approved payload", "error", err)
		return
	}
	if c.GateParker.ResumeByKey(context.Background(), "plan", payload.PlanID) {
		c.Logger.Info("gate resumed on plan approval",
			"gate_kind", "plan",
			"gate_id", payload.PlanID,
		)
	}
}

// pumpGateSubmits drains the plan.submitting subscription and parks the
// gate checkpoint for every plan that enters pending_approval.
func (c *Components) pumpGateSubmits(ctx context.Context, sub *bus.Subscriber) {
	for {
		select {
		case <-ctx.Done():
			c.msgBus.Unsubscribe(sub)
			return
		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			c.handleGateSubmit(msg)
		}
	}
}

// handleGateSubmit processes one plan.submitting event: checkpoint the
// gate. The payload carries plan_id, title, and session_id (the
// plan manager publishes session_id for exactly this chat-scoping
// purpose); TurnReentry preserves the minimal re-entry set the resume
// path needs to attribute the resumed turn.
func (c *Components) handleGateSubmit(msg *models.BusMessage) {
	if msg == nil || c.GateParker == nil {
		return
	}
	var payload struct {
		PlanID    string `json:"plan_id"`
		Title     string `json:"title"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.PlanID == "" {
		c.Logger.Warn("gate park: undecodable plan.submitting payload", "error", err)
		return
	}
	// Session-less sink plans (evolver) carry session_id "" and are NOT
	// user gates: skip them so the park table never fills with
	// machine plans no human can approve through a chat surface.
	if payload.SessionID == "" {
		c.Logger.Debug("gate park skipped: session-less plan (sink/auto path)",
			"plan_id", payload.PlanID)
		return
	}
	if !c.GateParker.ParkGate(agent.GateParkData{
		GateKind:  "plan",
		GateID:    payload.PlanID,
		SessionID: payload.SessionID,
		TurnReentry: map[string]any{
			"plan_id": payload.PlanID,
			"title":   payload.Title,
		},
		RequestedAt: timeNowUTC(),
	}) {
		c.Logger.Warn("gate park refused",
			"gate_kind", "plan",
			"gate_id", payload.PlanID,
		)
	}
}

// handleGateRelease processes one plan.rejected / plan.cancelled event
// (M-12 / C-K3): discard the gate park keyed to that plan WITHOUT
// resuming it. Re-drive safety: an unknown or already-resumed gate id is
// a silent no-op (ReleaseByKey returns false). The event reason rides
// through so the lifecycle emission distinguishes rejection from
// cancellation.
func (c *Components) handleGateRelease(msg *models.BusMessage, reason string) {
	if msg == nil || c.GateParker == nil {
		return
	}
	var payload struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.PlanID == "" {
		c.Logger.Warn("gate release: undecodable plan terminal payload",
			"reason", reason, "error", err)
		return
	}
	released, err := c.GateParker.ReleaseByKey(payload.PlanID, reason)
	if err != nil {
		c.Logger.Warn("gate release failed",
			"gate_id", payload.PlanID, "reason", reason, "error", err)
		return
	}
	if released {
		c.Logger.Info("gate park released on plan terminal decision",
			"gate_id", payload.PlanID,
			"reason", reason,
		)
	}
}

// pumpGateReleases drains the plan.rejected / plan.cancelled
// subscriptions and releases the matching gate parks (M-12: no gate row
// outlives its plan's terminal decision).
func (c *Components) pumpGateReleases(ctx context.Context, subRejected, subCancelled *bus.Subscriber) {
	for {
		select {
		case <-ctx.Done():
			c.msgBus.Unsubscribe(subRejected)
			c.msgBus.Unsubscribe(subCancelled)
			return
		case msg, ok := <-subRejected.Channel:
			if !ok {
				return
			}
			c.handleGateRelease(msg, "rejected")
		case msg, ok := <-subCancelled.Channel:
			if !ok {
				return
			}
			c.handleGateRelease(msg, "cancelled")
		}
	}
}

// handleGoalStateRelease processes one kanban.event.goal.state
// StateEvent (A5-2, bughunt 2026-11-25): a goal parked at its approval
// gate (key goal|<goalID>, parked by the employee goal loop through the
// GateParker) must not outlive the goal leaving the active phase. When
// the goal transitions to paused / blocked / retired — any non-active
// To — the park row is DISCARDED without resuming (same release shape
// as plan.rejected), so a late agents.goals.approve_gate finds nothing
// and no-ops instead of re-running Reflect on a dead goal.
//
// The event source is the goal store's own opt-in publisher
// (SetKanbanEventPublishing, armed by the kanban wiring, default-on);
// same-state field updates and the resume edge (To=active) never
// release: active is the gate's live namespace, and an approval-driven
// resume rides the plan.approved / approve_gate paths.
func (c *Components) handleGoalStateRelease(msg *models.BusMessage) {
	if msg == nil || c.GateParker == nil {
		return
	}
	// Local decode of the frozen kanban.StateEvent wire shape — the
	// daemon must not import internal/kanban here just for the struct
	// (identity keys only; provenance is never read).
	var ev struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		From   string `json:"from"`
		To     string `json:"to"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(msg.Payload, &ev); err != nil {
		c.Logger.Warn("goal gate release: undecodable goal state payload", "error", err)
		return
	}
	if ev.Kind != "goal" || ev.ID == "" {
		return
	}
	if ev.To == "active" || ev.To == "" {
		// Back to active (resume) or an unlabelled update: the gate is
		// live again / nothing decided — keep the park.
		return
	}
	reason := ev.Reason
	if reason == "" {
		reason = "goal_" + ev.To
	}
	released, err := c.GateParker.ReleaseByKey(ev.ID, reason)
	if err != nil {
		c.Logger.Warn("goal gate release failed",
			"goal_id", ev.ID, "to", ev.To, "error", err)
		return
	}
	if released {
		c.Logger.Info("goal gate park released on goal leaving active",
			"goal_id", ev.ID,
			"to_state", ev.To,
			"reason", reason,
		)
	}
}

// pumpGoalState drains the goal-machine StateEvent subscription and
// releases goal gate parks on every non-active transition (A5-2).
func (c *Components) pumpGoalState(ctx context.Context, sub *bus.Subscriber) {
	for {
		select {
		case <-ctx.Done():
			c.msgBus.Unsubscribe(sub)
			return
		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			c.handleGoalStateRelease(msg)
		}
	}
}

// StartGateParkPump subscribes the gate park/resume pumps on the
// components lifecycle context and Starts the gate parker (its re-arm
// loads gate rows parked before this boot). Called from Components.Start
// after the goal-loop parker block: bus subscriptions need c.msgBus,
// the pumps need c.GateParker, and Start's re-arm needs the park store --
// all wired by then. Idempotent posture: nil bus or parker is a no-op.
func (c *Components) StartGateParkPump(ctx context.Context) {
	if c == nil || c.msgBus == nil || c.GateParker == nil {
		return
	}
	subApproved := c.msgBus.Subscribe("gate-resume-pump", "plan.approved")
	go func() { c.pumpGateApprovals(ctx, subApproved) }()
	subSubmit := c.msgBus.Subscribe("gate-park-pump", "plan.submitting")
	go func() { c.pumpGateSubmits(ctx, subSubmit) }()
	// M-12 / C-K3: a rejected or cancelled plan must not strand its gate
	// park. Both terminal plan events carry plan_id; the release pump
	// discards the row + queued record WITHOUT resuming.
	subRejected := c.msgBus.Subscribe("gate-release-pump", "plan.rejected")
	subCancelled := c.msgBus.Subscribe("gate-release-pump", "plan.cancelled")
	go func() { c.pumpGateReleases(ctx, subRejected, subCancelled) }()
	// A5-2 (bughunt 2026-11-25): a goal approval-gate park (goal|<goalID>)
	// must not outlive the goal leaving active — the goal-machine state
	// topic (published by the goal store's transition fence on pause /
	// block / retire) releases the row without resuming, so a late
	// approve_gate no-ops instead of re-running Reflect on a dead goal.
	subGoalState := c.msgBus.Subscribe("goal-gate-release-pump", "kanban.event.goal.state")
	go func() { c.pumpGoalState(ctx, subGoalState) }()
	// C-A2 (tree 20261110 leaf 02): opt-in queue park backend for the
	// gate parker — wired here (not in wireGateParker) because the job
	// queue only exists after NewComponents; flag off returns nil and
	// this is a no-op (byte-identical sqlite path). Before Start: the
	// re-arm + Arm hook fire inside Turns().Start below.
	if be := c.parkQueueBackend(agent.ParkKindGate, agent.ParkOwnerGate); be != nil {
		c.GateParker.Turns().SetBackend(be)
	}
	c.GateParker.Turns().Start(ctx)
	// Audit HITL-1: arm the goal-loop human-approval gate seams (park +
	// resume) over the SAME parker — the goal-kind branch of the checkpoint
	// surface. No-op when the employee manager is absent.
	c.StartGoalGateApprovalPump(ctx)
	c.Logger.Info("gate checkpoint pump wired",
		"park_topic", "plan.submitting",
		"resume_topic", "plan.approved",
		"release_topics", "plan.rejected,plan.cancelled,kanban.event.goal.state",
	)
}

// gateNotificationCopy renders the resume notification copy for a drained
// gate row (e25f2512 follow-up: the fan-out is kind-agnostic, the copy is
// not). Plan rows keep the original wording byte-identical; goal rows say
// the goal gate was approved (title/round ride TurnReentry when present).
func gateNotificationCopy(data agent.GateParkData) (title, body string) {
	if data.GateKind == goalGateApprovalKind {
		return "goal gate approved",
			"goal \"" + data.GateID + "\" gate approved -- turn resumed"
	}
	return "plan gate approved",
		"plan \"" + data.GateID + "\" approved -- turn resumed"
}

// timeNowUTC is the clock seam for park stamps (kept as a function so a
// future test can pin it without touching the wiring flow).
func timeNowUTC() time.Time { return time.Now().UTC() }

// stopGateParker halts the gate parker's poll loop; surviving rows stay
// in the park store and re-arm on the next Start.
func (c *Components) stopGateParker() {
	if c == nil || c.GateParker == nil {
		return
	}
	c.GateParker.Turns().Stop()
}
