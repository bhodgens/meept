package daemon

// delegate_rpc.go wires the delegate.status RPC surface (DSH-9d, audit
// item 5 operator half) onto the live C1 DelegateManager. Pattern:
// registerVoiceLocalRPC / registerIntakeStatusRPC — a nil-safe registration
// helper called from the daemon's RPC registration section; a daemon with
// no delegate wiring still answers (the handler's disabled envelope),
// never "method not found". Report-only: the surface exposes no write
// primitive — child control stays with the model-facing subagent_* tools.

import (
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/rpc"
)

// registerDelegateStatusRPC registers delegate.status on the RPC server.
// Nil-safe at every layer.
func registerDelegateStatusRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	var seam rpc.DelegateChildrenSeam
	if c != nil && c.DelegateManager != nil {
		dm := c.DelegateManager
		var progress func(string) (int, bool)
		if c.Watchdog != nil {
			wd := c.Watchdog
			progress = func(convID string) (int, bool) {
				n, _, ok := wd.WorkerProgress(convID)
				return n, ok
			}
		}
		seam.Children = func() []rpc.DelegateChildRow {
			return delegateChildRows(dm.AllChildren(), progress)
		}
	}

	handler := rpc.NewDelegateChildrenHandler(seam)
	handler.RegisterDelegateStatusMethods(server)
	if seam.Children != nil {
		logger.Info("delegate.status RPC handler registered")
	} else {
		logger.Info("delegate.status RPC handler registered (delegate registry not wired: empty reports)")
	}
}

// delegateChildRows projects child records onto the wire rows (sanitized:
// result presence only, error text bounded; no seed, no prompt, no result
// payload). toolCalls (may be nil) reads the watchdog's live executed-call
// count for a child's conversation (2026-12-02 stall watchdog
// observability): the orchestrator audits budget burn on RUNNING children,
// which is where a runaway loop is still stoppable.
func delegateChildRows(records []agent.ChildRecord, toolCalls func(conversationID string) (int, bool)) []rpc.DelegateChildRow {
	rows := make([]rpc.DelegateChildRow, 0, len(records))
	for _, rec := range records {
		mode := rec.Mode
		if mode == "" {
			mode = "spawn"
		}
		createdAt := ""
		if !rec.CreatedAt.IsZero() {
			createdAt = rec.CreatedAt.Format(time.RFC3339)
		}
		row := rpc.NewDelegateChildRow(
			rec.ChildID, rec.AgentID, rec.ParentSessionID,
			mode, string(rec.State), rec.Model, rec.Provider,
			createdAt, rec.Result != "", rec.Err,
		)
		row.StopReason = string(rec.StopReason)
		if rec.Budget != nil {
			row.BudgetWallMinutes = rec.Budget.WallMinutes
		}
		if toolCalls != nil {
			if n, ok := toolCalls(rec.ConversationID); ok {
				row.ToolCalls = n
			}
		}
		rows = append(rows, row)
	}
	return rows
}
