package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/session/archive"
)

// registerSessionRolloverRPC wires the `session.rollover` RPC (session-fidelity
// C-H3) onto the archive Manager built at boot. Registered even when the
// manager is nil so clients get a clean "not configured" error instead of
// method-not-found (nil-safe registration pattern used by attention/goal RPC).
func registerSessionRolloverRPC(server *rpc.Server, c *Components, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	rpc.RegisterSessionRolloverHandler(server, func(ctx context.Context, opts archive.RolloverOptions) (*archive.RolloverReport, error) {
		if c == nil || c.SessionArchive == nil {
			return nil, fmt.Errorf("session aging archive manager is not configured")
		}
		return c.SessionArchive.Rollover(ctx, opts)
	})
	logger.Info("session.rollover RPC handler registered")
}
