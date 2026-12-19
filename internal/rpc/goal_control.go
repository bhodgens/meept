package rpc

// goal_control.go — the C3 control half of the mission-control-foundation
// goal API (leaf 04, plans/20261218-mission-control-foundation/
// 04-goal-control-rpc.md): the goal.pause / goal.resume / goal.cancel RPC
// handlers driving the employee GoalState machine.
//
// LAYERING / IMPORT CYCLE: internal/employee imports internal/rpc
// (employee/handler_auth.go), so internal/rpc may NOT import the concrete
// employee domain types. Same posture as roster.go: the state machine is
// injected as neutral seams (GoalControlDeps) and the daemon wiring
// (internal/daemon imports both packages) supplies the real closures over
// employee.GoalStore — Get, and UpdateWithTransition, the fenced CAS write
// that enforces the goalTransitions legal edges (goal.go:104-112) and
// returns employee.ErrGoalTransition unchanged for illegal ones, so this
// handler adds no second fence of its own.
//
// GRACEFUL SEMANTICS: pause = stop the NEXT round; in-flight work finishes.
// The handler performs ONLY the durable state-machine write (plus best-
// effort audit/log) — it never cancels turns, never touches the GoalLoop's
// running goroutine, never calls any interrupt path. The GoalLoop pause/
// park machinery already reads the durable "paused" row to stop advancing.
//
// C3 JSON (frozen; the keys are the future client's contract):
//
//	params: {"goal_id": "...", "reason": "..."}   // reason required on cancel
//	result: {"ok": true, "goal": <GoalJSON>}      // error result on illegal transition
//
// An illegal transition or unknown goal surfaces as a JSON-RPC error
// envelope (the server turns a handler error into {"error":{code,message}})
// with the durable row unchanged — the fenced write guarantees "changes
// nothing".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
)

// ErrGoalControlNotConfigured is returned when the daemon booted without
// the employee GoalStore (employee subsystem disabled): the method answers
// with a clean RPC error instead of a nil-deref, same posture as the
// employee package's errNotConfigured.
var ErrGoalControlNotConfigured = errors.New("goal control: employee goal store not configured")

// GoalAuditor is the audit lane: *auditlog.Store satisfies it (Emit maps
// through Append onto the hash chain, same lane as the groups handler's
// emitAudit in groups.go). Nil audit degrades to slog only — the state
// transition itself is already durable in employee_goals.
type GoalAuditor interface {
	Emit(rec auditlog.Record) error
}

// GoalControlDeps holds the injected employee-goal seams. goalJSON is the
// wire renderer: the daemon supplies a closure that loads the persisted
// goal and returns the existing agents.goals.get JSON object shape, so the
// C3 "goal" field byte-matches the frozen Goal representation without
// internal/rpc importing internal/employee.
type GoalControlDeps struct {
	// Pause active -> paused (legal edge; paused -> paused is a same-state
	// field update and passes the fence). Writes reason durably.
	Pause func(ctx context.Context, goalID, reason string) error
	// Resume paused -> active (the pause-reversal; NOT the human-gated
	// unblock — blocked -> active must fail here per goalTransitions).
	Resume func(ctx context.Context, goalID, reason string) error
	// Cancel active|paused -> retired, persisting reason durably.
	Cancel func(ctx context.Context, goalID, reason string) error
	// GoalJSON renders the persisted goal's wire object (keys "id",
	// "state", ...). May be nil; the handler then reports the id only.
	GoalJSON func(ctx context.Context, goalID string) (map[string]any, error)
	// Audit is the optional hash-chain audit sink (nil = slog only).
	Audit GoalAuditor
	// AuditEmployeeID resolves a goal's owning employee id for the audit
	// record's employee_id field (auditlog.Record requires it contextually;
	// best-effort — empty is acceptable, the goal_id rides in payload).
	AuditEmployeeID func(ctx context.Context, goalID string) string
}

// GoalControlHandler serves goal.pause / goal.resume / goal.cancel.
type GoalControlHandler struct {
	deps   GoalControlDeps
	logger *slog.Logger
	// auditEmit is the resolved Emit func (nil when deps.Audit is nil),
	// hoisted at construction so the handler body never type-asserts.
	auditEmit func(ctx context.Context, action, goalID, reason string, err error)
}

// NewGoalControlHandler builds the handler. All deps may be nil: an
// unwired seam answers with a clean "not configured" RPC error (the
// methods stay registered so clients never see method-not-found on a
// partially-wired daemon — roster.go / intake_status.go posture).
func NewGoalControlHandler(deps GoalControlDeps) *GoalControlHandler {
	h := &GoalControlHandler{deps: deps, logger: slog.Default()}
	if deps.Audit != nil {
		sink := deps.Audit
		h.auditEmit = func(ctx context.Context, action, goalID, reason string, err error) {
			var empID string
			if deps.AuditEmployeeID != nil {
				empID = deps.AuditEmployeeID(ctx, goalID)
			}
			rec := auditlog.Record{
				Type:       "goal_control_action",
				EmployeeID: empID,
				At:         time.Now().UTC(),
				Payload: map[string]any{
					"action":  action,
					"goal_id": goalID,
					"reason":  reason,
					"applied": err == nil,
					"caller":  describeGoalCaller(ctx),
				},
			}
			if e := sink.Emit(rec); e != nil {
				// Best-effort: the durable transition (or its rejection)
				// already happened; a failed audit append is logged, and
				// never mutates the RPC answer.
				h.logger.Warn("goal control: audit append failed", "error", e, "action", action, "goal_id", goalID)
			}
		}
	}
	return h
}

// describeGoalCaller renders a non-credential caller attribution for the
// audit payload — the PeerIdentity/CallerIdentity posture of
// describeCaller (groups.go), simplified for the goal seam.
func describeGoalCaller(ctx context.Context) string {
	parts := []string{}
	if peer, ok := PeerIdentityFromContext(ctx); ok {
		parts = append(parts, fmt.Sprintf("peer(pid=%d,daemon_descendant=%t)", peer.PID, peer.SpawnedByDaemon))
	} else {
		parts = append(parts, "no-socket-peer")
	}
	if idn, ok := CallerIdentityFromContext(ctx); ok {
		parts = append(parts, "user="+idn.UserID)
	}
	return strings.Join(parts, " ")
}

// RegisterGoalControlMethods registers the three C3 control methods on
// server. Nil server -> no-op (every registration site's convention).
func (h *GoalControlHandler) RegisterGoalControlMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("goal.pause", h.handlePause)
	server.RegisterHandler("goal.resume", h.handleResume)
	server.RegisterHandler("goal.cancel", h.handleCancel)
}

// goalControlRequest is the frozen C3 params object.
type goalControlRequest struct {
	GoalID string `json:"goal_id"`
	Reason string `json:"reason"`
}

// parse decodes the params. Malformed JSON and a missing goal_id are
// parameter errors (the server maps them to JSON-RPC -32602; the illegal-
// transition errors are -32603 with a non-empty message, which is exactly
// what the C3 gate pins accept).
func parseGoalControlRequest(method string, raw json.RawMessage) (goalControlRequest, error) {
	var req goalControlRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return req, fmt.Errorf("invalid params: %s: %w", method, err)
		}
	}
	if strings.TrimSpace(req.GoalID) == "" {
		return req, fmt.Errorf("invalid params: %s: goal_id is required", method)
	}
	return req, nil
}

// handle drives one accepted control action: seam -> audit -> C3 result.
func (h *GoalControlHandler) handle(ctx context.Context, method, action string,
	seam func(context.Context, string, string) error, req goalControlRequest, requireReason bool,
) (any, error) {
	if h == nil || seam == nil {
		return nil, fmt.Errorf("%w: %s", ErrGoalControlNotConfigured, method)
	}
	if requireReason && strings.TrimSpace(req.Reason) == "" {
		return nil, fmt.Errorf("invalid params: %s: reason is required", method)
	}

	if err := seam(ctx, req.GoalID, req.Reason); err != nil {
		// Illegal transition / unknown goal: nothing durable changed (the
		// fenced write guarantees it). Re-log the rejection for the audit
		// trail, then surface the error — the server turns it into the
		// JSON-RPC error envelope with the message verbatim.
		h.emitAudit(ctx, action, req.GoalID, req.Reason, err)
		h.logger.InfoContext(ctx, "goal control rejected",
			"method", method, "goal_id", req.GoalID, "reason", req.Reason, "error", err)
		return nil, fmt.Errorf("%s: %w", method, err)
	}

	h.emitAudit(ctx, action, req.GoalID, req.Reason, nil)
	h.logger.InfoContext(ctx, "goal control applied",
		"method", method, "goal_id", req.GoalID, "reason", req.Reason)

	goalObj, err := h.renderGoal(ctx, req.GoalID)
	if err != nil {
		// The transition is durable; only its echo failed. Report the
		// post-write read failure honestly rather than claiming ok.
		return nil, fmt.Errorf("%s: transition applied but goal re-read failed: %w", method, err)
	}
	return map[string]any{"ok": true, "goal": goalObj}, nil
}

// emitAudit runs the audit lane when configured.
func (h *GoalControlHandler) emitAudit(ctx context.Context, action, goalID, reason string, err error) {
	if h.auditEmit != nil {
		h.auditEmit(ctx, action, goalID, reason, err)
	}
}

// renderGoal loads the C3 "goal" object via the injected renderer. A nil
// renderer or a failed read degrades to the minimal {id, state-unknown}
// echo, never to an error — the seam already decided the transition.
func (h *GoalControlHandler) renderGoal(ctx context.Context, goalID string) (map[string]any, error) {
	if h.deps.GoalJSON == nil {
		return map[string]any{"id": goalID, "state": ""}, nil
	}
	obj, err := h.deps.GoalJSON(ctx, goalID)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		obj = map[string]any{}
	}
	if _, ok := obj["id"]; !ok {
		obj["id"] = goalID
	}
	return obj, nil
}

// handlePause answers goal.pause: graceful pause (stop the NEXT round).
func (h *GoalControlHandler) handlePause(ctx context.Context, raw json.RawMessage) (any, error) {
	req, err := parseGoalControlRequest("goal.pause", raw)
	if err != nil {
		return nil, err
	}
	return h.handle(ctx, "goal.pause", "pause", h.deps.Pause, req, false)
}

// handleResume answers goal.resume: pause-reversal only. blocked -> active
// stays illegal here (the human-gated unblock is the goal_update path); the
// fenced seam rejects it with ErrGoalTransition.
func (h *GoalControlHandler) handleResume(ctx context.Context, raw json.RawMessage) (any, error) {
	req, err := parseGoalControlRequest("goal.resume", raw)
	if err != nil {
		return nil, err
	}
	return h.handle(ctx, "goal.resume", "resume", h.deps.Resume, req, false)
}

// handleCancel answers goal.cancel: active|paused -> retired with a
// required, durably recorded reason.
func (h *GoalControlHandler) handleCancel(ctx context.Context, raw json.RawMessage) (any, error) {
	req, err := parseGoalControlRequest("goal.cancel", raw)
	if err != nil {
		return nil, err
	}
	return h.handle(ctx, "goal.cancel", "cancel", h.deps.Cancel, req, true)
}
