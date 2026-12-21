package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// reasoningOnlyLabel marks text the model produced in its reasoning channel
// (mlx shape: the client promoted the chain-of-thought into Content) when a
// give-up path delivers it. The label keeps a chain-of-thought from reading as
// an ordinary answer while still honouring the "the text is never discarded"
// half of audit finding F78/F80.
const reasoningOnlyLabel = "[reasoning-only output — unverified, and the model never produced a visible answer:]"

// labelledReasoningOnly appends promoted reasoning-channel text to msg under
// reasoningOnlyLabel. Empty content leaves msg untouched, so every give-up path
// can call it unconditionally. Shared by the reasoning watchdog's terminate path
// and the max-iterations path so BOTH honour the same contract — the watchdog
// alone honoured it, and a promoted turn that exhausted its iteration budget
// lost the only text the model produced (wave-3 finding).
func labelledReasoningOnly(msg, promoted string) string {
	if strings.TrimSpace(promoted) == "" {
		return msg
	}
	return msg + "\n\n" + reasoningOnlyLabel + "\n" + strings.TrimSpace(promoted)
}

// safeTransition is a convenience wrapper around stateMachine.Transition that
// never fails — invalid transitions are logged but do not propagate, useful
// from hot paths where a failed transition is preferable to an early exit.
func (l *AgentLoop) safeTransition(to AgentState, reason string, metadata map[string]any) {
	if l.stateMachine != nil {
		if err := l.stateMachine.Transition(to, reason, metadata); err != nil {
			l.logger.Debug("agent state transition rejected", "to", to, "reason", reason, "error", err)
		}
	}
}

// SetStatePersister attaches a state persister for crash recovery (Phase 5).
// Nil-guarded per CLAUDE.md setter convention.
func (l *AgentLoop) SetStatePersister(p AgentStatePersister) {
	if p != nil {
		l.statePersister = p
	}
}

// persistCurrentState snapshots the current agent state and saves it via the
// attached persister. It is best-effort: nil-checks short-circuit, and errors
// are logged at Warn level without blocking the agent loop.
func (l *AgentLoop) persistCurrentState(reason string) {
	if l.statePersister == nil || l.stateMachine == nil {
		return
	}
	snap := l.GetStateSnapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := l.statePersister.Save(ctx, l.agentID, snap); err != nil {
		if l.logger != nil {
			l.logger.Warn("failed to persist agent state",
				"reason", reason,
				"agent_id", l.agentID,
				"error", err)
		}
	}
}

// GetState returns the current agent state.
func (l *AgentLoop) GetState() AgentState {
	if l.stateMachine == nil {
		return StateIdle
	}
	return l.stateMachine.CurrentState()
}

// GetStateHistory returns recent state transitions.
func (l *AgentLoop) GetStateHistory() []StateTransition {
	if l.stateMachine == nil {
		return nil
	}
	return l.stateMachine.History()
}

// IsAgentActive returns true if the agent is actively processing.
func (l *AgentLoop) IsAgentActive() bool {
	if l.stateMachine == nil {
		return false
	}
	return l.stateMachine.IsActive()
}

// GetStateSnapshot returns a full snapshot of agent state.
func (l *AgentLoop) GetStateSnapshot() AgentStateSnapshot {
	l.stateMu.Lock()
	defer l.stateMu.Unlock()

	snap := AgentStateSnapshot{
		CurrentState:   l.stateMachine.CurrentState().String(),
		IsTerminal:     l.stateMachine.IsTerminal(),
		IsActive:       l.stateMachine.IsActive(),
		ConversationID: l.sessionID,
		AgentID:        l.agentID,
		CurrentTurn:    int(l.turnCounter.Load()),
		History:        l.stateMachine.History(),
		Timestamp:      time.Now(),
	}
	return snap
}

// GetBudgetStatus returns the hierarchical budget status snapshot, or nil if
// the hierarchy is not initialized.
func (l *AgentLoop) GetBudgetStatus() *BudgetStatus {
	if l.budgetHierarchy == nil {
		return nil
	}
	status := l.budgetHierarchy.GetStatus()
	return &status
}

// AdvanceBudgetPhase transitions the budget hierarchy to a new phase,
// carrying over unused budget if the current phase allows it. Returns nil
// (no-op) if the hierarchy is not initialized.
//
// TODO: call from orchestrator_phases.go startNextPhase() when phase
// transitions occur, so the budget hierarchy tracks plan-driven phase changes.
func (l *AgentLoop) AdvanceBudgetPhase(newPhaseID string) error {
	if l.budgetHierarchy == nil {
		return nil
	}
	return l.budgetHierarchy.AdvancePhase(newPhaseID)
}

// handleErrorBasedOnState dispatches error handling based on the current agent
// state (Phase 4 of agent state machine formalization plan). It returns the
// error the caller should surface (possibly wrapped or transformed), or nil if
// the error was fully absorbed by a recovery action.
//
// State semantics:
//   - StateThinking: LLM call failed — delegate to model failover logic.
//     The caller already attempts failover in chatWithFailover; this only
//     logs the state-tagged context so downstream consumers can correlate.
//   - StateToolExecuting: tool failure — check retryability.
//   - StateBlocked: awaiting approval or rate-limit lift — do NOT retry.
//   - StateBudgetExhausted / StateMaxIterations: terminal — wrap up.
//   - default: pass-through.
func (l *AgentLoop) handleErrorBasedOnState(err error) error {
	if err == nil || l.stateMachine == nil {
		return err
	}
	state := l.stateMachine.CurrentState()
	switch state {
	case StateThinking:
		// LLM failure — tagged in history already; let caller's failover handle it.
		l.logger.Debug("error during thinking state",
			"error", err.Error(), "state", state.String())
		return err
	case StateToolExecuting:
		// Tool failures are generally surfaced verbatim; the loop's tool-call
		// dispatcher decides whether to feed the error back to the LLM.
		l.logger.Debug("error during tool execution",
			"error", err.Error(), "state", state.String())
		return err
	case StateBlocked:
		// Awaiting external action (approval / rate-limit). Never auto-retry.
		l.logger.Debug("error while blocked — surfacing without retry",
			"error", err.Error(), "state", state.String())
		return err
	case StateBudgetExhausted, StateMaxIterations:
		// Terminal resource limits — graceful wrap-up. Caller returns to user.
		l.logger.Debug("terminal state error — wrapping up",
			"error", err.Error(), "state", state.String())
		return fmt.Errorf("%s: %w", state.String(), err)
	default:
		return err
	}
}

// notifyUserBlocked publishes a notification that the agent is blocked and
// cannot proceed without user action (approval, rate-limit lift, etc.). It is
// a best-effort signal — no notification infrastructure wired is a no-op.
func (l *AgentLoop) notifyUserBlocked(err error) {
	l.logger.Warn("agent blocked — surfacing to user",
		"error", err.Error())
	if l.notificationPublisher != nil {
		l.notificationPublisher.PublishTaskNotification(
			"", l.agentID, "warning", "Agent Blocked",
			"The agent is blocked and requires user action to continue: "+err.Error())
	}
}

// attemptStateRecovery is the fallback recovery path invoked after
// handleErrorBasedOnState returns a non-nil error. It consults the current
// state-machine state and attempts one recovery action (Phase 4 §4.2 of the
// agent state machine plan):
//
//   - StateError: reset to StateIdle so the next user turn starts fresh.
//     Returns fallback (the original error) so the CALLER still learns the
//     turn failed — recovery is state-machine hygiene, not success.
//   - StateBlocked: notify the user and return ErrAgentBlocked wrapping the
//     original error. The caller surfaces this to the user; no auto-retry.
//   - StateToolWaiting: a tool result timed out — transition back to
//     ProcessingResult so the state machine is un-stuck (next turn can
//     execute tools again), but return the original error: THIS turn still
//     failed, and the sole call site (reasoningCycle's LLM-failure return)
//     is a direct `return ""` — no loop iteration follows to synthesize a
//     tool-error result, so returning nil here reported no-op turns as
//     successes.
//   - default: nothing to recover; return err unchanged.
//
// It is safe to call when stateMachine is nil (returns err).
func (l *AgentLoop) attemptStateRecovery(err error) error {
	if err == nil || l.stateMachine == nil {
		return err
	}

	// Budget exhaustion must propagate to the caller so the handler can
	// surface a user-visible message. Absorbing it here would leave the
	// user staring at a blank reply with no explanation.
	if _, ok := errors.AsType[*llm.BudgetExceededError](err); ok {
		// Still reset the state machine so the next turn starts clean.
		if l.stateMachine.CurrentState() == StateError {
			if tErr := l.stateMachine.Transition(StateIdle, "budget_recovery_reset", map[string]any{
				"prior_error": err.Error(),
			}); tErr != nil {
				l.logger.Debug("budget recovery state reset failed (non-fatal)", "error", tErr)
			}
		}
		return err
	}

	state := l.stateMachine.CurrentState()
	switch state {
	case StateError:
		l.logger.Info("recovering from error state — resetting to idle",
			"error", err.Error())
		if tErr := l.stateMachine.Transition(StateIdle, "recovery_reset", map[string]any{
			"prior_error": err.Error(),
		}); tErr != nil {
			// Transition rejected — surface the original error.
			l.logger.Debug("recovery_reset transition rejected",
				"error", tErr.Error())
			return err
		}
		// State is clean for the next turn, but THIS turn failed: callers
		// (job workers, step executors) must not see ("", nil) — that made
		// no-op turns count as successes.
		return err
	case StateBlocked:
		l.notifyUserBlocked(err)
		// %w preserves the original cause so callers can errors.Is/As
		// through the ErrAgentBlocked sentinel; the ": " separator keeps
		// the user-facing message shape identical.
		return fmt.Errorf("%w: %w", ErrAgentBlocked, err)
	case StateToolWaiting:
		l.logger.Info("recovering from tool_waiting — returning to processing_result",
			"error", err.Error())
		if tErr := l.stateMachine.Transition(StateProcessingResult, "tool_timeout", map[string]any{
			"prior_error": err.Error(),
		}); tErr != nil {
			l.logger.Debug("tool_timeout transition rejected",
				"error", tErr.Error())
			return err
		}
		// State is un-stuck for the next turn, but THIS turn failed: the
		// sole call site is a direct return from reasoningCycle — no loop
		// iteration follows to absorb this error — so returning nil here
		// reported failed turns as ("", nil) successes.
		return err
	default:
		return err
	}
}
