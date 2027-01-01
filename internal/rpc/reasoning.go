package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/strictjson"
)

// tierDescriptions maps each effort tier to a short human-readable label.
// These are returned by reasoning.list_tiers so UI clients can render
// dropdowns without hardcoding the descriptions.
var tierDescriptions = map[string]string{
	"none":   "disabled",
	"low":    "light thinking",
	"medium": "balanced",
	"high":   "deeper thinking",
	"xhigh":  "extensive thinking",
	"max":    "maximum thinking budget",
}

// orderedTiers is the canonical display order for tiers.
var orderedTiers = []string{"none", "low", "medium", "high", "xhigh", "max"}

// ReasoningHandler provides RPC methods for reasoning configuration.
// It reads/writes the daemon's loaded *config.Config for global budgets and
// the agent registry for per-agent reasoning settings. Persistence uses the
// atomic-write pattern (write .tmp then rename).
type ReasoningHandler struct {
	registry *agent.AgentRegistry
	cfg      *config.Config
	cfgPath  string // path to meept.json5 (for budgets persistence)
	// modelsCfg is the live *config.ModelsConfig pointer. It is captured at
	// boot and swapped by SetModelsConfig after a models-config hot reload
	// (issue #605), so reads must go through ModelsConfig() under modelsMu.
	modelsCfg  *config.ModelsConfig
	modelsMu   sync.RWMutex
	modelsPath string // path to models.json5 (for model default persistence)
	// groups is the daemon-wired GroupsHandler twin sharing this
	// handler's *config.Config and meept.json5 path (RG-8/R2-2): the
	// budget save marshals + persists under the groups handler's mu /
	// cfgSaveMu ordering so its write is serialized against every
	// groups mutation landing on the same file. Nil-safe: unit-test
	// constructions leave it nil and handleSetBudgets falls back to the
	// package-level configSaveMu.
	groups *GroupsHandler
}

// configSaveMu serializes config file writes when no GroupsHandler twin
// exists (unit tests / direct construction with no concurrent counterpart
// — see ReasoningHandler.handleSetBudgets). The daemon path never touches
// it: there the groups handler's cfgSaveMu owns the ordering.
var configSaveMu sync.Mutex

// NewReasoningHandler creates a new handler.
//
// Any of registry, cfg, modelsCfg may be nil; the corresponding RPC methods
// return a "not available" error rather than panicking. This lets the daemon
// register the handler unconditionally and let individual methods degrade
// gracefully when their backing store isn't wired.
func NewReasoningHandler(
	registry *agent.AgentRegistry,
	cfg *config.Config,
	cfgPath string,
	modelsCfg *config.ModelsConfig,
	modelsPath string,
) *ReasoningHandler {
	return &ReasoningHandler{
		registry:   registry,
		cfg:        cfg,
		cfgPath:    cfgPath,
		modelsCfg:  modelsCfg,
		modelsPath: modelsPath,
	}
}

// SetModelsConfig swaps the models config pointer the handler reads after a
// models-config hot reload (issue #605): ReloadModelsConfig replaces
// components.ModelsConfig with a freshly loaded object, so the handler must
// follow the new pointer instead of reading the boot-time copy. Nil receiver
// or nil config is a no-op (setter nil-guard rule).
func (h *ReasoningHandler) SetModelsConfig(cfg *config.ModelsConfig) {
	if h == nil || cfg == nil {
		return
	}
	h.modelsMu.Lock()
	h.modelsCfg = cfg
	h.modelsMu.Unlock()
}

// ModelsConfig returns the models config pointer the handler currently reads
// (nil when never wired). Guarded read view; nil receiver yields nil.
func (h *ReasoningHandler) ModelsConfig() *config.ModelsConfig {
	if h == nil {
		return nil
	}
	h.modelsMu.RLock()
	defer h.modelsMu.RUnlock()
	return h.modelsCfg
}

// SetGroupsHandler wires the daemon's GroupsHandler twin (RG-8/R2-2):
// the handler sharing this handler's *config.Config and meept.json5
// path, so handleSetBudgets can marshal + persist under the same mu ->
// cfgSaveMu ordering every groups mutation uses. Typed-nil safe: a nil
// handler leaves the package-level configSaveMu fallback in place.
func (h *ReasoningHandler) SetGroupsHandler(gh *GroupsHandler) {
	if h == nil || gh == nil {
		return
	}
	h.groups = gh
}

// RegisterReasoningMethods registers reasoning.* RPC methods on the server.
// Call this once during daemon startup after the registry and config are
// populated.
func (h *ReasoningHandler) RegisterReasoningMethods(server *Server) {
	server.RegisterHandler("reasoning.list_tiers", h.handleListTiers)
	server.RegisterHandler("reasoning.get", h.handleGet)
	server.RegisterHandler("reasoning.set", h.handleSet)
	server.RegisterHandler("reasoning.get_budgets", h.handleGetBudgets)
	server.RegisterHandler("reasoning.set_budgets", h.handleSetBudgets)
	server.RegisterHandler("reasoning.get_model_default", h.handleGetModelDefault)
	server.RegisterHandler("reasoning.set_model_default", h.handleSetModelDefault)
	server.RegisterHandler("reasoning.session_set", h.handleSessionSet)
	server.RegisterHandler("reasoning.session_clear", h.handleSessionClear)
	server.RegisterHandler("reasoning.list_agents", h.handleListAgents)
}

// reasoningTier is one entry of the reasoning.list_tiers result.
type reasoningTier struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	DefaultBudget int    `json:"default_budget"`
}

// reasoningTiersResult is the reasoning.list_tiers response payload.
type reasoningTiersResult struct {
	Tiers []reasoningTier `json:"tiers"`
}

// handleListTiers returns the list of recognized effort tiers with their
// descriptions and default token budgets.
//
// Params: {} (ignored).
// Result: {"tiers": [{name, description, default_budget}]}.
func (h *ReasoningHandler) handleListTiers(_ context.Context, _ json.RawMessage) (any, error) {
	defaults := llm.DefaultBudgetTable()
	tiers := make([]reasoningTier, 0, len(orderedTiers))
	for _, name := range orderedTiers {
		tiers = append(tiers, reasoningTier{
			Name:          name,
			Description:   tierDescriptions[name],
			DefaultBudget: defaults[name],
		})
	}
	return reasoningTiersResult{Tiers: tiers}, nil
}

// reasoningGetResult is the response shape for reasoning.get.
type reasoningGetResult struct {
	AgentID         string                    `json:"agent_id"`
	HasReasoning    bool                      `json:"has_reasoning"`
	Config          *llm.AgentReasoningConfig `json:"config,omitempty"`
	EffectiveEffort string                    `json:"effective_effort"`
}

// handleGet returns the per-agent reasoning config for a single agent.
//
// Params: {"agent_id": string}. When agent_id is empty, returns the config
// for the dispatcher agent.
// Result: reasoningGetResult.
func (h *ReasoningHandler) handleGet(_ context.Context, params json.RawMessage) (any, error) {
	if h.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}
	var req struct {
		AgentID string `json:"agent_id"`
	}
	if len(params) > 0 {
		if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
			return nil, fmt.Errorf("invalid params: %w", err)
		}
	}
	agentID := req.AgentID
	if agentID == "" {
		agentID = config.AgentIDDispatcher
	}

	spec, ok := h.registry.GetSpec(agentID)
	if !ok {
		return nil, fmt.Errorf("agent not found: %s", agentID)
	}

	result := reasoningGetResult{
		AgentID: agentID,
	}
	if spec.Constraints.Reasoning != nil {
		result.HasReasoning = true
		result.Config = spec.Constraints.Reasoning
		result.EffectiveEffort = spec.Constraints.Reasoning.Effort
	}

	// If a loop is already instantiated, surface its mutable currentEffort
	// as the effective tier — this reflects any self-modulation that has
	// occurred since startup.
	if loop, err := h.registry.Get(agentID); err == nil && loop != nil {
		if effort := loop.CurrentReasoningEffort(); effort != "" {
			result.EffectiveEffort = effort
		}
	}
	return result, nil
}

// handleSet updates an agent's reasoning config in-memory and (when the
// agent is instantiated) propagates it to the running loop.
//
//	Params: {
//	  "agent_id": string,
//	  "effort": string (optional),
//	  "allow_self_modulation": bool (optional),
//	  "min_effort": string (optional),
//	  "max_effort": string (optional),
//	  "budget_tokens": int (optional),
//	  "force": bool (optional)
//	}
//
// Persistence to AGENT.md is handled by the existing config_service SaveAgent
// path. This RPC only updates the in-memory spec; callers wanting disk
// persistence should follow up with the HTTP /api/v1/config/agents/{id} POST
// endpoint.
//
// Result: {"ok": true, "effective_effort": string}.
func (h *ReasoningHandler) handleSet(_ context.Context, params json.RawMessage) (any, error) {
	if h.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}
	var req struct {
		AgentID             string `json:"agent_id"`
		Effort              string `json:"effort"`
		AllowSelfModulation *bool  `json:"allow_self_modulation,omitempty"`
		MinEffort           string `json:"min_effort"`
		MaxEffort           string `json:"max_effort"`
		BudgetTokens        *int   `json:"budget_tokens,omitempty"`
		Force               *bool  `json:"force,omitempty"`
	}
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.AgentID == "" {
		return nil, fmt.Errorf("agent_id is required")
	}
	// Validate effort tier before mutating state.
	if req.Effort != "" && !llm.IsValidEffort(req.Effort) {
		return nil, fmt.Errorf("invalid effort tier: %q", req.Effort)
	}
	if req.MinEffort != "" && !llm.IsValidEffort(req.MinEffort) {
		return nil, fmt.Errorf("invalid min_effort: %q", req.MinEffort)
	}
	if req.MaxEffort != "" && !llm.IsValidEffort(req.MaxEffort) {
		return nil, fmt.Errorf("invalid max_effort: %q", req.MaxEffort)
	}

	spec, ok := h.registry.GetSpec(req.AgentID)
	if !ok {
		return nil, fmt.Errorf("agent not found: %s", req.AgentID)
	}

	// Build or update the reasoning config on the spec. We snapshot the
	// spec pointer under the registry's lock by mutating in place —
	// AgentRegistry.GetSpec returns the same pointer that ListSpecs
	// iterates, so this is consistent with how other callers (e.g. CLI
	// config set) mutate specs.
	rc := spec.Constraints.Reasoning
	if rc == nil {
		rc = &llm.AgentReasoningConfig{}
		spec.Constraints.Reasoning = rc
	}
	if req.Effort != "" {
		rc.Effort = req.Effort
	}
	if req.AllowSelfModulation != nil {
		rc.AllowSelfModulation = *req.AllowSelfModulation
	}
	if req.MinEffort != "" {
		rc.MinEffort = req.MinEffort
	}
	if req.MaxEffort != "" {
		rc.MaxEffort = req.MaxEffort
	}
	if req.BudgetTokens != nil {
		v := *req.BudgetTokens
		rc.BudgetTokens = &v
	}
	if req.Force != nil {
		rc.Force = *req.Force
	}

	// Propagate to the running loop if one exists. SetReasoningOverride is
	// not appropriate here — this is a config change, not a per-request
	// override. Instead we reconstruct via WithAgentReasoning on the next
	// loop creation. For an already-instantiated loop, the
	// agentReasoning field is immutable; the runtime tier can still shift
	// via SetReasoningForNextTurn, but the bounds cannot. This matches the
	// spec §4.4 design: loop restart picks up new bounds.

	return reasoningSetResult{
		OK:              true,
		EffectiveEffort: rc.Effort,
	}, nil
}

// reasoningSetResult is the reasoning.set response payload.
type reasoningSetResult struct {
	OK              bool   `json:"ok"`
	EffectiveEffort string `json:"effective_effort"`
}

// reasoningBudgetsResult is the reasoning.get_budgets response payload.
type reasoningBudgetsResult struct {
	Budgets map[string]int `json:"budgets"`
	Source  string         `json:"source"`
}

// reasoningSetBudgetsResult is the reasoning.set_budgets response payload.
type reasoningSetBudgetsResult struct {
	OK      bool           `json:"ok"`
	Budgets map[string]int `json:"budgets"`
}

// handleGetBudgets returns the current global tier→budget mapping.
//
// Params: {} (ignored).
// Result: {"budgets": {low, medium, high, xhigh, max}, "source": "config"|"default"}.
func (h *ReasoningHandler) handleGetBudgets(_ context.Context, _ json.RawMessage) (any, error) {
	if h.cfg != nil && len(h.cfg.Reasoning.Budgets) > 0 {
		return reasoningBudgetsResult{
			Budgets: h.cfg.Reasoning.Budgets,
			Source:  "config",
		}, nil
	}
	return reasoningBudgetsResult{
		Budgets: llm.DefaultBudgetTable(),
		Source:  "default",
	}, nil
}

// handleSetBudgets updates the global tier→budget mapping and persists it
// to the meept.json5 config file.
//
// handleSetBudgets mutates the reasoning budget map and persists the
// config.
//
// RG-8/R2-2 save discipline: the budget map lives on the SAME live
// *config.Config the groups handler mutates and marshals, so this path
// previously raced it twice — its marshal could observe a groups slice
// mid-copy-then-swap (the tear class M8 cites), and its unordered write
// could land after a newer groups save (stale-file shape). The migrated
// shape mirrors the M8 contract: mutate + marshal under the groups
// handler's mu, claim cfgSaveMu while still holding mu (RG-3 ordering),
// write outside both. handler is nil only in tests that never persist.
//
// Params: {"low": int, "medium": int, "high": int, "xhigh": int, "max": int}.
// At least one tier must be present. Zero values clear that tier from the
// map (falls through to default).
//
// Result: {"ok": true, "budgets": <updated map>}.
func (h *ReasoningHandler) handleSetBudgets(_ context.Context, params json.RawMessage) (any, error) {
	if h.cfg == nil {
		return nil, fmt.Errorf("config not available")
	}
	if h.cfgPath == "" {
		return nil, fmt.Errorf("config path not configured")
	}
	var req map[string]int
	// req is a map (dynamic tier keys validated below), so strictjson.Decode
	// runs the Lenient path for this target; unknown-key rejection does not
	// apply to map targets by design.
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if len(req) == 0 {
		return nil, fmt.Errorf("at least one tier budget is required")
	}
	// Validate keys.
	for k := range req {
		if !llm.IsValidEffort(k) || k == "none" || k == "" {
			return nil, fmt.Errorf("invalid tier %q (expected low/medium/high/xhigh/max)", k)
		}
	}

	// The daemon wires this handler and its GroupsHandler twin with the
	// same *config.Config and the same meept.json5 path (daemon.go), so
	// the budget mutation and its persist ride the groups handler's
	// lock ordering. A nil groups handler (unit-test construction) has
	// no concurrent-writer counterpart; fall back to the package-level
	// save lock, which still serializes the write against concurrent
	// budget saves. The mutation class is the M8/RG-3 family: marshal
	// under the table lock, ordered write outside it — never
	// saveConfigAtomic's marshal-and-write with no lock at all.
	//
	// I/O happens inside this function but outside any lock it does not
	// itself hold: cfgSaveMu is the documented config-save serialization
	// (mutexio sink-table exemption documented at the sink call).
	save := func(marshal func() ([]byte, error)) error {
		data, err := marshal()
		if err != nil {
			return fmt.Errorf("marshal config: %w", err)
		}
		if h.groups != nil {
			return h.groups.SaveConfigUnderHandlerMu(data)
		}
		configSaveMu.Lock()
		defer configSaveMu.Unlock()
		return atomicWrite(h.cfgPath, data) //nolint:mutexio // configSaveMu serializes this exact write class (RG-8)
	}

	// Mutate under config pointer. The ReasoningGlobalConfig.Budgets map
	// may be nil if it was never initialized.
	if h.groups != nil {
		h.groups.mu.Lock()
		if h.cfg.Reasoning.Budgets == nil {
			h.cfg.Reasoning.Budgets = make(map[string]int)
		}
		for tier, budget := range req {
			if budget > 0 {
				h.cfg.Reasoning.Budgets[tier] = budget
			} else {
				delete(h.cfg.Reasoning.Budgets, tier)
			}
		}
		err := save(func() ([]byte, error) { return marshalConfigJSON(h.cfg) })
		h.groups.mu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("failed to persist config: %w", err)
		}
	} else {
		if h.cfg.Reasoning.Budgets == nil {
			h.cfg.Reasoning.Budgets = make(map[string]int)
		}
		for tier, budget := range req {
			if budget > 0 {
				h.cfg.Reasoning.Budgets[tier] = budget
			} else {
				delete(h.cfg.Reasoning.Budgets, tier)
			}
		}
		if err := save(func() ([]byte, error) { return marshalConfigJSON(h.cfg) }); err != nil {
			return nil, fmt.Errorf("failed to persist config: %w", err)
		}
	}

	return reasoningSetBudgetsResult{
		OK:      true,
		Budgets: h.cfg.Reasoning.Budgets,
	}, nil
}

// reasoningModelDefaultResult is the reasoning.get_model_default response
// payload. DefaultReasoning is always present (null until the schema
// carries the field).
type reasoningModelDefaultResult struct {
	ModelID          string `json:"model_id"`
	DefaultReasoning any    `json:"default_reasoning"`
}

// reasoningSetModelDefaultResult is the reasoning.set_model_default response
// payload.
type reasoningSetModelDefaultResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// reasoningSessionResult is the reasoning.session_set / session_clear response
// payload.
type reasoningSessionResult struct {
	OK        bool   `json:"ok"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id"`
}

// handleGetModelDefault returns the default reasoning config for a model.
//
// Params: {"model_id": string}. model_id is the "provider/model" ref used
// in models.json5.
// Result: {"model_id": string, "default_reasoning": {effort, budget_tokens}|null}.
func (h *ReasoningHandler) handleGetModelDefault(_ context.Context, params json.RawMessage) (any, error) {
	modelsCfg := h.ModelsConfig()
	if modelsCfg == nil {
		return nil, fmt.Errorf("models config not available")
	}
	var req struct {
		ModelID string `json:"model_id"`
	}
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ModelID == "" {
		return nil, fmt.Errorf("model_id is required")
	}

	// Split "provider/model-id" and look up the model entry.
	providerID, modelID := splitModelRef(req.ModelID)
	provider, ok := modelsCfg.Providers[providerID]
	if !ok {
		return nil, fmt.Errorf("provider not found: %s", providerID)
	}
	if _, ok := provider.Models[modelID]; !ok {
		return nil, fmt.Errorf("model not found: %s", req.ModelID)
	}

	// config.Model does not carry DefaultReasoning today (the runtime
	// llm.ModelConfig does). Return null until the schema migration is
	// complete.
	return reasoningModelDefaultResult{
		ModelID:          req.ModelID,
		DefaultReasoning: nil,
	}, nil
}

// handleSetModelDefault updates the default reasoning config for a model.
//
// Params: {"model_id": string, "effort": string, "budget_tokens": int (optional)}.
// effort="none" or empty clears the default.
//
// Result: {"ok": true}.
//
// Note: config.Model does not yet carry a DefaultReasoning field (the
// runtime llm.ModelConfig does). Until the on-disk schema migration in
// spec §3.3 is complete, this method returns a not-implemented error.
// Callers should use the agent-level reasoning.set RPC to configure
// per-agent defaults today.
func (h *ReasoningHandler) handleSetModelDefault(_ context.Context, params json.RawMessage) (any, error) {
	modelsCfg := h.ModelsConfig()
	if modelsCfg == nil {
		return nil, fmt.Errorf("models config not available")
	}
	var req struct {
		ModelID      string `json:"model_id"`
		Effort       string `json:"effort"`
		BudgetTokens *int   `json:"budget_tokens,omitempty"`
	}
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ModelID == "" {
		return nil, fmt.Errorf("model_id is required")
	}
	if req.Effort != "" && !llm.IsValidEffort(req.Effort) {
		return nil, fmt.Errorf("invalid effort tier: %q", req.Effort)
	}

	// Look up the model entry so we can return a clear error for typos.
	providerID, modelID := splitModelRef(req.ModelID)
	provider, ok := modelsCfg.Providers[providerID]
	if !ok {
		return nil, fmt.Errorf("provider not found: %s", providerID)
	}
	if _, ok := provider.Models[modelID]; !ok {
		return nil, fmt.Errorf("model not found: %s/%s", providerID, modelID)
	}

	// Schema migration pending (spec §3.3 on-disk default_reasoning field
	// for config.Model). The runtime llm.ModelConfig carries the field;
	// the on-disk config.ModelsConfig does not. Until migration is
	// complete, return a clear not-implemented message so callers know
	// the change didn't persist.
	return reasoningSetModelDefaultResult{
		OK:    false,
		Error: "model default persistence requires schema migration; use reasoning.set per-agent instead",
	}, nil
}

// splitModelRef splits a "provider/model-id" ref into its components.
// Returns empty strings on malformed input.
func splitModelRef(ref string) (providerID, modelID string) {
	for i, r := range ref {
		if r == '/' {
			return ref[:i], ref[i+1:]
		}
	}
	return "", ""
}

// handleSessionSet sets a per-session reasoning override on the agent loop
// currently handling that session. Translates the HTTP session-scoped request
// into a SetReasoningOverride call on the target AgentLoop.
//
//	Params: {
//	  "session_id": string,         // conversation ID (required)
//	  "agent_id":   string,         // target agent (optional; see note)
//	  "effort":         string,     // optional tier
//	  "budget_tokens":  int,        // optional token budget override
//	  "force":          bool,       // optional capability bypass
//	}
//
// Resolution of agent_id → loop:
//  1. When `agent_id` is supplied, use registry.Get(agent_id) directly.
//  2. TODO: When agent_id is absent, look up the loop currently servicing
//     session_id via the AgentRegistry's conversation→loop map. Today no
//     such map exists (the registry tracks conversation→queue only), so
//     the MVP requires `agent_id` in the body. See plan P3-C.
//
// Result: {"ok": true, "session_id": string, "agent_id": string}.
// Error: "session not found" when the target loop can't be resolved.
func (h *ReasoningHandler) handleSessionSet(_ context.Context, params json.RawMessage) (any, error) {
	if h.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}
	var req struct {
		SessionID    string `json:"session_id"`
		AgentID      string `json:"agent_id"`
		Effort       string `json:"effort"`
		BudgetTokens *int   `json:"budget_tokens,omitempty"`
		Force        *bool  `json:"force,omitempty"`
	}
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if req.Effort != "" && !llm.IsValidEffort(req.Effort) {
		return nil, fmt.Errorf("invalid effort tier: %q", req.Effort)
	}

	// TODO(P3-C): look up loop via conversation→loop mapping when it lands.
	// Until then the caller must supply agent_id.
	if req.AgentID == "" {
		return nil, fmt.Errorf("session %q has no bound agent loop (agent_id required)", req.SessionID)
	}

	loop, err := h.registry.Get(req.AgentID)
	if err != nil {
		return nil, fmt.Errorf("agent not found: %s", req.AgentID)
	}
	if loop == nil {
		return nil, fmt.Errorf("agent loop is nil: %s", req.AgentID)
	}

	rc := &llm.ReasoningConfig{
		Effort:       req.Effort,
		BudgetTokens: req.BudgetTokens,
		Force:        req.Force != nil && *req.Force,
	}
	loop.SetReasoningOverride(rc)

	return reasoningSessionResult{
		OK:        true,
		SessionID: req.SessionID,
		AgentID:   req.AgentID,
	}, nil
}

// handleSessionClear clears a per-session reasoning override on the agent loop
// currently handling that session.
//
// Params: {"session_id": string, "agent_id": string (optional; same MVP
// constraint as session_set)}.
//
// Result: {"ok": true, "session_id": string, "agent_id": string}.
func (h *ReasoningHandler) handleSessionClear(_ context.Context, params json.RawMessage) (any, error) {
	if h.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}
	var req struct {
		SessionID string `json:"session_id"`
		AgentID   string `json:"agent_id"`
	}
	if _, err := strictjson.Decode(params, &req, strictjson.Policy("rpc.reasoning")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if req.AgentID == "" {
		return nil, fmt.Errorf("session %q has no bound agent loop (agent_id required)", req.SessionID)
	}

	loop, err := h.registry.Get(req.AgentID)
	if err != nil {
		return nil, fmt.Errorf("agent not found: %s", req.AgentID)
	}
	if loop == nil {
		return nil, fmt.Errorf("agent loop is nil: %s", req.AgentID)
	}

	loop.ClearReasoningOverride()

	return reasoningSessionResult{
		OK:        true,
		SessionID: req.SessionID,
		AgentID:   req.AgentID,
	}, nil
}

// handleListAgents returns reasoning configs for all registered agents.
func (h *ReasoningHandler) handleListAgents(_ context.Context, _ json.RawMessage) (any, error) {
	if h.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}
	specs := h.registry.ListSpecs()
	agents := make([]reasoningGetResult, 0, len(specs))
	for _, spec := range specs {
		result := reasoningGetResult{
			AgentID: spec.ID,
		}
		if spec.Constraints.Reasoning != nil {
			result.HasReasoning = true
			result.Config = spec.Constraints.Reasoning
			result.EffectiveEffort = spec.Constraints.Reasoning.Effort
		}
		if loop, err := h.registry.Get(spec.ID); err == nil && loop != nil {
			if effort := loop.CurrentReasoningEffort(); effort != "" {
				result.EffectiveEffort = effort
			}
		}
		agents = append(agents, result)
	}
	return agents, nil
}

// saveConfigAtomic marshals a *config.Config to path atomically (write
// .tmp, rename) under the package-level config-save lock. Kept for
// callers that carry NO table-mutation ordering (its former handleSetBudgets
// caller migrated to the groups handler's mu -> cfgSaveMu ordering in
// RG-8/R2-2 — the budget map lives on the same live config the groups
// handler mutates, so an un-locked marshal here could tear a concurrent
// copy-then-swap). Uses JSON (not JSON5) — the JSON5 loader accepts plain
// JSON, so the round-trip works.
//
//lint:ignore U1000 canonical atomic-save helper retained for future config-writing RPC paths; its only production caller migrated to SaveConfigUnderHandlerMu in RG-8
func saveConfigAtomic(path string, cfg *config.Config) error {
	if path == "" {
		return fmt.Errorf("empty config path")
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	configSaveMu.Lock()
	defer configSaveMu.Unlock()
	return atomicWrite(path, data) //nolint:mutexio // configSaveMu serializes this exact write class (RG-8 fallback: no table lock held)
}

// atomicWrite writes data to path via a temp file then rename. The temp
// file is created in the same directory to guarantee the rename is atomic
// on POSIX filesystems.
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".meept-cfg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	// Best-effort cleanup on any failure path.
	cleanup := func() { _ = os.Remove(tmpPath) }

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp file: %w", err)
	}
	// Restricted perms: config may contain API keys / tokens.
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return fmt.Errorf("rename temp file: %w", err)
	}
	return nil
}
