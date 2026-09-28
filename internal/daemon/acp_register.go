package daemon

import (
	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

// applyACPFromConfig constructs the ACP manager when [acp] enabled=true.
// Disabled (the DefaultConfig path) returns (nil, nil) with no log line:
// ACP is opt-in and a disabled manager is a valid construction result, not
// an error — callers nil-check the manager.
func applyACPFromConfig(cfg config.ACPConfig) (*acp.Manager, error) {
	if !cfg.Enabled {
		return nil, nil //nolint:nilnil // disabled ACP is an intentional "not present" contract, not an error
	}
	return acp.NewManagerFromFiles(cfg)
}

// RegisterACPTools registers the acp_agent builtin when the manager is live.
// No-op for a nil registry, nil manager, or disabled manager.
func RegisterACPTools(reg *tools.Registry, mgr *acp.Manager) {
	if mgr == nil || !mgr.Enabled() || reg == nil {
		return
	}
	reg.Register(builtin.NewACPAgentTool(mgr))
}
