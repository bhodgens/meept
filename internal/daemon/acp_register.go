package daemon

import (
	"log/slog"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

// applyACPFromConfig constructs the ACP manager when [acp] enabled=true.
// Disabled (the DefaultConfig path) returns (nil, nil) with no log line:
// ACP is opt-in and a disabled manager is a valid construction result, not
// an error — callers nil-check the manager.
//
// dec is the permission lane's decision seam (acp-permission-decision leaf
// 03, Contract C). It is applied ONLY when cfg.PermissionMode == "decision";
// permissive/deny managers stay byte-identical with no decider attached. A
// nil dec in decision mode is legal at this layer — the manager keeps no
// client and sessions fail closed with no_decisioner (pinned in
// internal/acp). This function stays log-free by contract (the zero-log
// disabled path is pinned by acp_wiring_test.go); the caller emits the
// single "acp permission decision lane armed" line.
//
// msgBus (variadic so leaf 01/02-era 2-arg callers stay valid; production
// passes it) arms the human relay seam (acp-human-permission-relay leaf 03,
// Contract C): mode "human", or mode "decision" with
// decision_escalate_to_human, builds the registry + bus notifier via
// SetPermissionRelay. Without a bus the relay stays unwired and every lane
// fails closed exactly like the pre-leaf-03 build (pinned by
// TestApplyACPFromConfig_HumanModeNilBusFailsClosed).
func applyACPFromConfig(cfg config.ACPConfig, dec acp.Decisioner, msgBus ...*bus.MessageBus) (*acp.Manager, error) {
	if !cfg.Enabled {
		return nil, nil //nolint:nilnil // disabled ACP is an intentional "not present" contract, not an error
	}
	mgr, err := acp.NewManagerFromFiles(cfg)
	if err != nil {
		return nil, err
	}
	// The decision seam is injected when EITHER consumer needs it: the
	// permission-decision lane (permission_mode "decision") or the
	// tighten-only resolve rank (resolve_rank, audit M5 Phase 2b-rank —
	// the rank runs in human mode, so gating injection on the decision
	// lane alone would leave it nil there).
	if (cfg.PermissionMode == "decision" || cfg.ResolveRank) && dec != nil {
		mgr.SetDecisionClient(dec)
	}
	var busRef *bus.MessageBus
	if len(msgBus) > 0 {
		busRef = msgBus[0]
	}
	// Turn-state publisher (inter-agent-coordination leaf 04-01, C8):
	// every ACP session the manager lazily creates publishes its
	// running/idle edges on agent.turn.state through the bus. With a nil
	// bus the hook still installs and emissions are silent no-ops
	// (agent.publishTurnState nil-guard) — the pre-leaf-04 build's
	// observable behavior.
	mgr.SetOnSessionCreated(installTurnStatePublisher(busRef))
	if busRef != nil &&
		(cfg.PermissionMode == "human" ||
			(cfg.PermissionMode == "decision" && cfg.DecisionEscalateToHuman)) {
		mgr.SetPermissionRelay(acp.NewRelay(), &acpBusNotifier{bus: busRef, logger: nil})
	}
	return mgr, nil
}

// RegisterACPTools registers the acp_agent builtin when the manager is live.
// No-op for a nil registry, nil manager, or disabled manager.
//
// Since the tool-provider seam (docs/plans/20261031-tool-provider-seam/
// 03-migrate.md T3) the tool arrives through the "acp" provider: this
// guard IS the default-off contract - with [acp] enabled=false (the
// default) the manager is nil/disabled, the provider factory stays
// unbound, and toolprov.RegisterAll fails closed on the nil Provider
// with zero tools registered. No subprocess path arms differently than
// under the former direct Register call.
func RegisterACPTools(reg *tools.Registry, mgr *acp.Manager) {
	if mgr == nil || !mgr.Enabled() || reg == nil {
		return
	}
	// [tool_providers] config filter (04-config.md T2); nil hook = no
	// filtering (tests, non-daemon binaries).
	if providerConfigFilter != nil && !providerConfigFilter("acp") {
		slog.Debug("acp provider disabled by [tool_providers]; skipping registration")
		return
	}
	builtin.SetACPProvider(mgr, nil)
	if _, err := toolprov.RegisterAll(reg, []string{"acp"}); err != nil {
		slog.Error("acp tool registration failed", "error", err)
	}
}
