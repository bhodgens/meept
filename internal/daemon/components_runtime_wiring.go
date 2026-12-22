package daemon

// Components shard: runtime/sandbox wiring helpers and agent model-binding
// resolution, extracted from components.go (issue #251 line-budget ratchet,
// TestComponentsSplitRatchet). Pure helpers over config/llm/agent types;
// no Components state.

import (
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/runtime"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

// buildRuntimeConfig maps [runtime] config into the runtime package's Config,
// normalizing env-policy defaults and warning loudly when the legacy
// inherit mode is selected: full environment inheritance forwards every
// daemon-process variable (including secrets) into agent-run shells.
func buildRuntimeConfig(rc config.RuntimeConfig, logger *slog.Logger) runtime.Config {
	config.NormalizeRuntimeDefaults(&rc)
	if rc.EnvPolicy.Mode == string(runtime.EnvModeInherit) {
		logger.Warn("runtime.env_mode=inherit disables child-environment allowlist; "+
			"daemon environment variables (including secrets) will be passed to agent-run shells",
			"env_mode", "inherit",
		)
	}
	return runtime.Config{
		DefaultBackend: rc.DefaultBackend,
		Docker: runtime.DockerConfig{
			Image:       rc.Docker.Image,
			VolumeBinds: rc.Docker.VolumeBinds,
			Timeout:     time.Duration(rc.Docker.TimeoutSeconds) * time.Second,
		},
		EnvPolicy: runtime.EnvPolicyConfig{
			Mode:      runtime.EnvMode(rc.EnvPolicy.Mode),
			Allowlist: rc.EnvPolicy.Allowlist,
			DenyGlobs: rc.EnvPolicy.DenyGlobs,
		},
		Sandbox: runtime.ResolverConfig{
			Order:          runtime.SandboxOrder(rc.Sandbox.Order),
			RequireSandbox: rc.Sandbox.RequireSandbox,
		},
		Bwrap: runtime.BwrapConfig{
			BinaryPath: rc.Bwrap.BinaryPath,
			ExtraArgs:  rc.Bwrap.ExtraArgs,
			TmpfsDirs:  rc.Bwrap.TmpfsDirs,
		},
		Seatbelt: runtime.SeatbeltConfig{
			Enabled:          rc.Seatbelt.Enabled,
			DenyRead:         rc.Seatbelt.DenyRead,
			AllowWrite:       rc.Seatbelt.AllowWrite,
			DenyWrite:        rc.Seatbelt.DenyWrite,
			BlockProcessInfo: rc.Seatbelt.BlockProcessInfo,
			DenyExec:         rc.Seatbelt.DenyExec,
		},
	}
}

// runtimeWire carries the outcome of sandbox-aware backend resolution from
// startup (where ContainerManager is built) to tool registration (where
// ShellExecuteTool is constructed). Both happen inside initializeComponents;
// the wire exists so each stage keeps its own local scope.
type runtimeWire struct {
	resolved   runtime.ExecutionBackend // non-nil => wire this backend directly
	resolveErr error                    // non-nil => resolution failed; refuse when require is set
	require    bool                     // true when resolveErr wraps runtime.ErrSandboxRequired under require_sandbox
	enabled    bool                     // mirrors [runtime].enabled at resolution time
}

// runtimeWireSandboxLater holds the deferred wiring decision for the shell
// tool; nil means [runtime] was disabled entirely (posture unchanged).
var runtimeWireSandboxLater *runtimeWire

// wireShellToolSandbox applies a resolution outcome to a shell tool:
//   - resolved backend present  => wired via SetRuntimeManager-equivalent
//     direct backend injection (tool executes through it);
//   - require + resolve error   => REFUSING backend installed (fail closed);
//   - enabled=false             => no-op, preserving the pre-leaf posture.
//
// Split out from startup so tests can drive every branch without building a
// full component set.
func wireShellToolSandbox(shellTool *builtin.ShellExecuteTool, resolveErr error, runtimeEnabled bool, logger *slog.Logger) {
	if !runtimeEnabled {
		return
	}
	if resolveErr != nil {
		shellTool.SetRefusingBackend(resolveErr)
		logger.Error("shell tool will REFUSE execution: no qualifying sandbox backend available",
			"error", resolveErr)
	}
}

// agentModelBindingFor resolves an agent id to the (model config, alias) pair
// the AgentHealthAdapter needs to ask the resolver's quota/endpoint health.
//
// It exists as a named helper (not an inline closure) so the adapter wiring
// is testable without booting the daemon, and it mirrors the registry's
// model selection -- modelRefForAgent's precedence: an explicit spec.Model
// wins, else the agent's own same-named alias, else the default model ref.
//
// ALIAS RESOLUTION IS THE POINT (bughunt wave M1). An alias is a bare name
// ("coder"), NOT a "provider/model" ref, so resolver.ResolveRef(alias) ->
// llm.ResolveModelRef returns nil for it (providers.go requires a "/" split)
// and the pre-fix closure returned (binding{}, false) for every agent whose
// AGENT.md declares no `model:` -- which is every shipped agent. The alias
// branch of AgentHealthAdapter was therefore unreachable in production and
// no routing.warning was ever emitted.
//
// The alias branch reads the alias's CURRENT member through the resolver's
// READ-ONLY accessors, never through ResolveForAlias: this lookup runs on
// every TacticalScheduler.selectAgent decision, and ResolveForAlias MUTATES
// alias health (it advances the rotation cursor and clears the
// cooldown/failure counters on every call), so using it as a probe would
// heal the very park it exists to detect.
//
// A failure to resolve is NOT "not parked": it surfaces as
// (binding{}, false), which the adapter reads conservatively as "route
// normally" -- the pre-existing semantic for an unresolvable model.
func agentModelBindingFor(resolver *llm.Resolver, registry *agent.AgentRegistry, modelsCfg *config.ModelsConfig, agentID string) (agent.AgentModelBinding, bool) {
	if resolver == nil {
		return agent.AgentModelBinding{}, false
	}

	ref := ""
	if registry != nil {
		if spec, ok := registry.GetSpec(agentID); ok {
			ref = spec.Model
		}
	}

	if ref == "" && agentID != "" && resolver.HasAlias(agentID) {
		// No explicit model on the spec: the registry's modelRefForAgent lets
		// the agent ride a same-named alias.
		mc, ok := aliasCurrentModel(resolver, agentID)
		if !ok {
			return agent.AgentModelBinding{}, false
		}
		return agent.AgentModelBinding{Config: mc, Alias: agentID}, true
	}

	if ref == "" && modelsCfg != nil {
		ref = modelsCfg.Model // default model ref fallback
	}
	if ref == "" {
		return agent.AgentModelBinding{}, false
	}

	// An explicit spec.Model may be a "provider/model" ref OR name an alias;
	// try the ref form first and fall through to the alias form when it does
	// not resolve (an alias-named Model is still a bare name to ResolveRef).
	if mc := resolver.ResolveRef(ref); mc != nil {
		alias := ""
		if resolver.HasAlias(ref) {
			alias = ref
		}
		return agent.AgentModelBinding{Config: mc, Alias: alias}, true
	}
	if resolver.HasAlias(ref) {
		if mc, ok := aliasCurrentModel(resolver, ref); ok {
			return agent.AgentModelBinding{Config: mc, Alias: ref}, true
		}
	}
	return agent.AgentModelBinding{}, false
}

// aliasCurrentModel returns the model an alias currently points at, WITHOUT
// touching resolver health state (GetAllModelsForAlias hands back a copy and
// GetAliasHealth only reads the rotation cursor).
//
// The returned model is the alias's current cursor entry, NOT a
// health-screened pick, and that is deliberate: this is a health PROBE. The
// caller asks "is the model this agent would serve under cooldown/quota?", so
// the reported model must be the current entry even when THAT one is blocked.
// ResolveForAlias would instead rotate past it (and mutate the cursor) on
// every call.
//
// ok is false when the alias is unknown or has no resolvable members.
func aliasCurrentModel(resolver *llm.Resolver, alias string) (*llm.ModelConfig, bool) {
	models, ok := resolver.GetAllModelsForAlias(alias)
	if !ok || len(models) == 0 {
		return nil, false
	}
	idx := 0
	if cur, _, _, ok := resolver.GetAliasHealth(alias); ok && cur >= 0 && cur < len(models) {
		idx = cur
	}
	mc := models[idx]
	if mc == nil {
		return nil, false
	}
	return mc, true
}
