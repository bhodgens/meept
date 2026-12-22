package daemon

// confirm_rpc.go — issue #304: the operator's half of the mid-turn HITL
// confirm sink. The executor parks NeedsConfirm tool calls in the agent
// ConfirmPendingRegistry (internal/agent/executor_confirm.go); this file
// registers tool_calls.confirm so the operator answers them from the
// attention feed:
//
//	params: {"id": "<confirmation id>", "approve": true|false}
//	approve -> removes the parked row, then executes the staged call
//	           through the executor's NORMAL dispatch (registry.Get +
//	           tool Execute — every downstream gate the tool usually
//	           runs stays armed; the security verdict that parked it is
//	           NOT re-run: the operator's approval IS that gate's
//	  	   resolution) and returns the result envelope.
//	reject  -> removes the parked row with "rejected by operator".
//
// Registered beside registerAttentionRPC (the daemon RPC wiring seam,
// daemon.go). Nil-safe: no registry or no executor degrades to a clean
// "not configured" RPC error, never method-not-found.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/session"
)

// confirmExecutor is the dispatch seam the approve path needs: the loop
// or executor that can run the approved call. *agent.AgentLoop satisfies
// it (loop.ExecuteApproved — the production shape); tests may satisfy it
// with a bare executor wrapper.
type confirmExecutor interface {
	ExecuteApproved(ctx context.Context, row agent.PendingToolCall) *agent.ExecutionResult
}

// confirmExecutorSource resolves the executor that executes an approved
// parked call: the loop the session's turn ran on (manager cache), else
// the daemon template loop. Never creates a loop — a session with no
// cached loop answers the template (a parked row whose turn loop was
// evicted still executes through a live executor carrying the same
// registry).
type confirmExecutorSource func(sessionID string) confirmExecutor

// registerConfirmRPC registers tool_calls.confirm on the RPC server over
// the daemon's confirm-pending registry and executor source. Nil-safe.
func registerConfirmRPC(server *rpc.Server, registry *agent.ConfirmPendingRegistry, source confirmExecutorSource, logger *slog.Logger) {
	if server == nil || registry == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	server.RegisterHandler("tool_calls.confirm", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ID      string `json:"id"`
			Approve bool   `json:"approve"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w", err)
		}
		if req.ID == "" {
			return nil, fmt.Errorf("id is required")
		}

		row, ok := registry.Get(req.ID)
		if !ok {
			return nil, fmt.Errorf("unknown confirmation id: %s", req.ID)
		}

		// Drop the row BEFORE executing: a concurrent second confirm on
		// the same id must find nothing (the staged call runs at most
		// once — the approve path is the single re-entry point, and it
		// is entered exactly once per id by construction).
		registry.Remove(req.ID)

		if !req.Approve {
			logger.Info("Tool call rejected by operator",
				"agent", row.AgentID,
				"tool", row.ToolName,
				"confirmation_id", req.ID,
			)
			return map[string]any{
				"id":      req.ID,
				"tool":    row.ToolName,
				"status":  "rejected",
				"message": "rejected by operator",
			}, nil
		}

		var dispatch confirmExecutor
		if source != nil {
			dispatch = source(row.SessionID)
		}
		if dispatch == nil {
			return nil, fmt.Errorf("tool_calls.confirm: executor not available")
		}
		result := dispatch.ExecuteApproved(context.Background(), *row)
		logger.Info("Tool call approved by operator",
			"agent", row.AgentID,
			"tool", row.ToolName,
			"confirmation_id", req.ID,
			"success", result.Success,
		)
		return map[string]any{
			"id":     req.ID,
			"tool":   row.ToolName,
			"status": "executed",
			// The full result envelope the normal dispatch path
			// produced (tool_call_id, success, result/error).
			"result": result,
		}, nil
	})
	logger.Info("tool_calls.confirm RPC handler registered")
}

// wireConfirmSink constructs the shared confirm-pending registry, arms it
// on the template loop AND the loop manager (cached loops + every future
// GetOrCreateWired build via the template mirror), and registers
// tool_calls.confirm. Everything is nil-guarded: an unwired loop surface
// degrades to no sink (executors keep the legacy hard-deny) and no RPC —
// never a boot failure.
func wireConfirmSink(c *Components, server *rpc.Server, logger *slog.Logger) {
	if c == nil || c.AgentLoop == nil || server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	registry := agent.NewConfirmPendingRegistry()

	// Arm the executor-side working-dir resolver: an approved call
	// re-binds the original turn's session working dir (the repo-wide
	// ResolveWorkingDir precedence over the session store — never the
	// daemon CWD, per AGENTS.md).
	if sess := c.SessionStore; sess != nil {
		c.AgentLoop.ExecutorSetWorkingDirResolver(func(sessionID string) string {
			row := sess.Get(sessionID)
			if row == nil {
				return ""
			}
			dir, _ := session.ResolveWorkingDir(row)
			return dir
		})
	}

	c.AgentLoop.SetConfirmSink(registry)
	if c.AgentLoopManager != nil {
		c.AgentLoopManager.SetConfirmSink(registry)
	}

	source := func(sessionID string) confirmExecutor {
		if c.AgentLoopManager != nil && sessionID != "" {
			if loop, ok := c.AgentLoopManager.GetSessionLoop(sessionID); ok && loop != nil {
				return loop
			}
		}
		return c.AgentLoop
	}
	registerConfirmRPC(server, registry, source, logger)
	c.ConfirmPending = registry
}
