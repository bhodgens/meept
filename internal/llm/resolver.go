package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CapabilityError is returned when no model satisfies a skill's requirements.
type CapabilityError struct {
	SkillName string
	Requires  []string
}

func (e *CapabilityError) Error() string {
	return fmt.Sprintf("no model satisfies capability requirements %v for skill %q", e.Requires, e.SkillName)
}

// ErrAllModelsQuotaBlocked is returned by ResolveForAlias and
// RotateToNextModel when every candidate model in the alias is currently
// quota-blocked. Callers should treat it as a retry-later condition (the
// alias unblocks when the earliest quota reset elapses), not a config error.
var ErrAllModelsQuotaBlocked = errors.New("all models in alias are quota-blocked")

// ErrAllEndpointsBlocked is returned by ResolveForAlias when every
// candidate model in the alias is blocked by an endpoint-level timeout
// cooldown or by an armed alias-level explicit-timeout block (tree 02 leaf
// 04, DECISIONS.md D10). It is DISTINCT from ErrAllModelsQuotaBlocked (the
// two failure classes have different horizons and different clearing
// rules) — check with errors.Is, never string matching.
var ErrAllEndpointsBlocked = errors.New("all models in alias are endpoint-blocked")

// SkillRequirements defines the capability requirements for a skill.
type SkillRequirements struct {
	Name     string
	Requires []string
}

// Resolver resolves model selection based on capability matching.
type Resolver struct {
	config        *ProvidersConfig
	defaultModel  *ModelConfig
	smallModel    *ModelConfig
	decisionModel *ModelConfig
	allModels     []*ModelConfig
	aliases       map[string]*AliasEntry
	health        map[string]*AliasHealth
	pricingSyncer *PricingSyncer
	routingLogger *RoutingLogger
	// mu guards every field below (models.go:428 locking convention: ONE
	// lock for Resolver + AliasHealth state). RWMutex so the read-only
	// shadow lane (shadow.go, Contract C6: "takes r.mu.RLock only") can run
	// concurrently with other readers; every writer keeps Lock()/Unlock()
	// with identical semantics. Never hold across I/O.
	mu     sync.RWMutex
	logger *slog.Logger
	// swapOriginalBaseURLs carries the ORIGINAL (pre-rewrite) dial target of
	// every resolver model config the llama-swap rewrite has touched
	// (bughunt 2026-11-30 RG1-H1), keyed providerID + "\x00" + ModelID -
	// the stable routed identity, unaffected by the rewrite itself (which
	// moves BaseURL only). Recorded at FIRST rewrite; never pruned (a stale
	// entry is inert: its identity simply stops matching any model config).
	// Per-RESOLVER state, not package-global: the daemon owns exactly one
	// resolver, and a fresh resolver (new boot in tests) starts with no
	// memory, so cross-instance bleed is impossible by construction.
	// Guarded by swapBaseMu alongside the map it protects (never held
	// across I/O).
	swapOriginalBaseURLs map[string]string
	// quotaCfg holds quota-aware retry settings. Nil disables quota blocking.
	quotaCfg *QuotaWaitConfig
	// endpointBlocks is the resolver's scoped failure block memory
	// (Contract C5, sovereign-router-parity leaf 06). Values are block
	// deadlines; the key is EITHER a legacy D10 endpoint key
	// (`EndpointKey(cfg)` = host|credential, still armed by the
	// throttle/5xx path below — D10 behavior preserved, never migrated)
	// OR a scoped block key "scope\x00target" produced by
	// poolScopeBlockKey (ScopeAccount→providerID, ScopePool→poolID,
	// ScopeModel→modelID; the NUL separator cannot collide with the
	// legacy "|"). It deliberately lives on the RESOLVER, not on
	// AliasHealth (audit B3): shared fate is cross-alias. Guarded by the
	// single Resolver .mu regime like every other field; zero deadline or
	// one in the past means unblocked.
	endpointBlocks map[string]time.Time
	// now is the injected clock (SHARED-CONVENTIONS §5) used by the
	// endpoint/alias-block paths for lazy expiry checks. Nil = time.Now.
	now func() time.Time

	// selectionFilters is the pre-dispatch filter chain (Contract C1,
	// sovereign-router-parity leaf 01), written ONCE in NewResolver via
	// registerSelectionFilters and never mutated again — runSelectionFilters
	// is called both with and without r.mu held (alias vs skill path), so
	// the chain itself must be immutable after construction and the filters
	// must not touch shared resolver state. Registration order is the
	// FROZEN contract: posture (R3) > quality (R1) > admission (R2).
	selectionFilters []Filter

	// unratedPolicy is the finding-K unrated-model policy (leaf 11,
	// llm.unrated_policy): stored as an atomic so the chain filter and the
	// rotation hooks can read it lock-free — runSelectionFilters runs both
	// WITH (alias path) and WITHOUT (skill path) r.mu held, so a plain
	// field written by the daemon setter would be a data race. Zero value
	// = UnratedPolicyWarn = the inert default (byte-identical pre-leaf
	// outcomes, warn-once logging only). Wired once at daemon
	// construction via SetUnratedPolicy.
	unratedPolicy atomic.Int32

	// postureScanner is the C4 data-posture secret scanner (leaf 05,
	// narrow structural seam over *security.SecretScanner — the direct
	// import is a cycle: internal/security -> internal/preferences ->
	// internal/tools -> internal/llm). Nil (default) = the posture gate
	// fail-opens: every turn is treated as non-sensitive, routing is
	// byte-identical to pre-leaf. Wired once at daemon construction via
	// SetPostureScanner; guarded by mu (read on the hot resolve path).
	postureScanner SecretScanner

	// resolvePostureCtx is the resolve-time prompt seam (leaf 05): the
	// daemon-installed closure supplying the outbound prompt text for the
	// position-1 posture gate on the alias path. Nil (default) = no text =
	// gate fail-open. Wired once via SetResolvePostureContext; guarded by
	// mu. The closure itself must be lock-free.
	resolvePostureCtx ResolvePostureContext

	// sessionEndpoints maps sessionID -> EndpointKey(cfg) of the endpoint
	// that last served that session successfully (session-affinity tree
	// leaf 04, master Contract 4). It deliberately lives ON THE RESOLVER
	// next to endpointBlocks: the same mutex guards both, and the
	// resolve-time healthy-candidate gate needs isQuotaBlocked /
	// isEndpointBlocked, which are r.mu-locked helpers.
	//
	// In-memory only, never persisted; LRU-bounded at
	// stickySessionEndpointCap sessions. A success overwrites on every
	// call (Contract 4); quota blocks, endpoint cooldowns, and refusal
	// policy take precedence over the preference at resolve time.
	//
	// Consumers: RememberSessionEndpoint (writer, one reporting seam —
	// ProviderManager.reportSessionEndpoint, provider_manager.go),
	// PreferredEndpoint
	// (resolve-time reader), SessionEndpoints (leaf-06 teardown
	// coordinator's point-in-time snapshot).
	sessionEndpoints map[string]string
	// sessionEndpointLRU holds session IDs in use-recency order: front =
	// least recently used (evicted first at cap). It is the ONLY ordering
	// record for the sticky map — membership is located by identity scan
	// (slices.Index, trivial at the ≤1024 cap). A parallel index map was
	// removed after its cached indexes went stale across splices (a
	// re-remember then skipped removal, appended a duplicate ID, and the
	// next eviction deleted a LIVE session's preference). Guarded by mu
	// (both fields together).
	sessionEndpointLRU []string
}

// stickySessionEndpointCap bounds the per-session endpoint preference map
// (master Contract 4: cap 1024 sessions). Exposed as a var, not a const,
// ONLY for the eviction test to exercise the LRU path without allocating
// 1024 sessions; production code must never reassign it.
var stickySessionEndpointCap = 1024

// NewResolver creates a new model resolver.
func NewResolver(cfg *ProvidersConfig, logger *slog.Logger) *Resolver {
	if logger == nil {
		logger = slog.Default()
	}

	r := &Resolver{
		config:           cfg,
		allModels:        GetAllModels(cfg),
		aliases:          make(map[string]*AliasEntry),
		health:           make(map[string]*AliasHealth),
		endpointBlocks:   make(map[string]time.Time),
		sessionEndpoints: make(map[string]string),
		logger:           logger,
	}

	// Install the pre-dispatch selection chain (Contract C1, leaf 01).
	// Order is FROZEN — see registerSelectionFilters in selection.go.
	r.registerSelectionFilters()

	// Resolve default and small models
	if cfg.Model != "" {
		r.defaultModel = ResolveModelRef(cfg.Model, cfg)
	}
	if cfg.SmallModel != "" {
		r.smallModel = ResolveModelRef(cfg.SmallModel, cfg)
	}
	// Decision model slot (decision-model tree leaf 01): resolved only when
	// explicitly configured. Empty slot = nil = every decision-model feature
	// stays disabled (never falls back to small_model or the default model).
	if cfg.DecisionModel != "" {
		r.decisionModel = ResolveModelRef(cfg.DecisionModel, cfg)
		if r.decisionModel == nil {
			r.logger.Warn("decision_model ref does not resolve to a configured model; decision-model features disabled",
				"ref", cfg.DecisionModel)
		}
	}

	// Load model aliases
	for aliasName, aliasEntry := range cfg.ModelAliases {
		models := make([]*ModelConfig, 0, len(aliasEntry.Models))
		for _, modelRef := range aliasEntry.Models {
			mc := ResolveModelRef(modelRef, cfg)
			if mc != nil {
				models = append(models, mc)
			}
		}
		if len(models) > 0 {
			timeout := time.Duration(aliasEntry.Timeout) * time.Second
			// explicitTimeout distinguishes a config-declared timeout:
			// from the substituted default. Alias-level blocks (D10) arm
			// ONLY when the config declared one.
			explicitTimeout := aliasEntry.Timeout > 0
			if timeout == 0 {
				timeout = 30 * time.Second // Default timeout
			}
			maxFails := aliasEntry.MaxFails
			if maxFails == 0 {
				maxFails = 3 // Default max fails
			}
			entry := &AliasEntry{
				Models:                 models,
				Timeout:                timeout,
				MaxFails:               maxFails,
				DefaultModel:           aliasEntry.DefaultModel,
				BalancedStickyRequests: aliasEntry.BalancedStickyRequests,
				PriceGroup:             aliasEntry.PriceGroup,
			}
			// Stamp explicit-config-ness onto every member model so the
			// failure path can consult the identity-bearing config itself.
			for _, m := range entry.Models {
				m.ConfiguredTimeout = explicitTimeout
			}
			if explicitTimeout {
				// Arming is done per-alias-health in getOrCreateHealth;
				// record it here on the alias entry's members and rely on
				// the health-level flag below.
				entry.timeoutArmed = true
			}
			r.aliases[aliasName] = entry
		}
	}

	r.stampExplicit(cfg)

	return r
}

// stampExplicit stamps the explicit-config markers (issue #599) onto every
// ModelConfig the resolver owns, using the ProvidersConfig.ExplicitModels
// map (populated from the user models.json5 overlay). A nil map means the
// config was constructed directly — every non-zero value counts as explicit,
// preserving the pre-#599 reading for callers/tests that build configs in
// code.
//
// Callers must hold r.mu or be inside single-threaded construction
// (NewResolver / Reload).
func (r *Resolver) stampExplicit(cfg *ProvidersConfig) {
	if cfg == nil {
		return
	}
	marks := cfg.ExplicitModels
	apply := func(m *ModelConfig) {
		if m == nil {
			return
		}
		var ex ModelExplicit
		if marks == nil {
			ex = ModelExplicit{
				ContextLimit: m.ContextLimit != 0,
				MaxOutput:    m.MaxTokens != 0,
				InputCost:    m.CostPerMillionInput != 0,
				OutputCost:   m.CostPerMillionOutput != 0,
				Capabilities: len(m.Capabilities) > 0,
			}
		} else if e, ok := marks[m.CatalogRef]; ok {
			ex = e
		}
		if m.ContextLimit == 0 {
			ex.ContextLimit = false
		}
		if m.MaxTokens == 0 {
			ex.MaxOutput = false
		}
		if m.CostPerMillionInput == 0 && m.CostPerMillionOutput == 0 {
			ex.InputCost, ex.OutputCost = false, false
		}
		if len(m.Capabilities) == 0 {
			ex.Capabilities = false
		}
		m.ContextLimitExplicit = ex.ContextLimit
		m.MaxOutputExplicit = ex.MaxOutput
		m.PricingExplicit = ex.InputCost || ex.OutputCost
		m.CapabilitiesExplicit = ex.Capabilities
	}
	for _, m := range r.allModels {
		apply(m)
	}
	for _, alias := range r.aliases {
		for _, m := range alias.Models {
			apply(m)
		}
	}
	apply(r.defaultModel)
	apply(r.smallModel)
	apply(r.decisionModel)
}

// Reload rebuilds the resolver's model tables (allModels, aliases, default/
// small/decision slots) from a freshly loaded ProvidersConfig while keeping
// the resolver OBJECT identity stable — every consumer that captured the
// *Resolver at boot (auxiliary clients, decision client, context discovery,
// providers manager sticky hooks) observes the new model/alias set with no
// restart (issue #598 models.json5 hot reload).
//
// Preserved across reload: health/block state for alias names that still
// exist (removed aliases drop their health), endpoint cooldowns (keyed by
// host+credential, still meaningful), session-endpoint preferences, routing
// logger, pricing syncer, quota config, unrated policy, posture scanner, and
// the selection filter chain. Never call while holding r.mu.
func (r *Resolver) Reload(cfg *ProvidersConfig) error {
	if r == nil {
		return fmt.Errorf("resolver: reload on nil resolver")
	}
	if cfg == nil {
		return fmt.Errorf("resolver: reload with nil config")
	}
	fresh := NewResolver(cfg, r.logger)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.config = fresh.config
	r.defaultModel = fresh.defaultModel
	r.smallModel = fresh.smallModel
	r.decisionModel = fresh.decisionModel
	r.allModels = fresh.allModels
	r.aliases = fresh.aliases
	// Drop health for aliases that disappeared; keep the rest (rotation
	// position / failures remain meaningful across a models.json5 edit).
	for name := range r.health {
		if _, ok := r.aliases[name]; !ok {
			delete(r.health, name)
		}
	}
	return nil
}

// SetRoutingLogger attaches a routing decision logger. Pass nil to disable
// (the setter is a no-op on nil to honor the CLAUDE.md typed-nil setter rule).
func (r *Resolver) SetRoutingLogger(rl *RoutingLogger) {
	if rl != nil {
		r.routingLogger = rl
	}
}

// SetQuotaConfig attaches quota-aware retry settings. Pass nil to disable
// quota blocking; a zero-value QuotaWaitConfig also means DISABLED (callers
// that want enabled-with-defaults must populate the fields — see
// ConfigFromSchema). No-op on a nil receiver to honor the typed-nil setter
// rule (AGENTS.md).
func (r *Resolver) SetQuotaConfig(cfg *QuotaWaitConfig) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg == nil {
		r.quotaCfg = nil
		return
	}
	c := *cfg // copy value: caller's struct is not aliased
	r.quotaCfg = &c
}

// quotaEnabled reports whether quota blocking is active. Callers must hold
// Resolver.mu.
func (r *Resolver) quotaEnabled() bool {
	return r.quotaCfg != nil && r.quotaCfg.Enabled
}

// SetUnratedPolicy installs the finding-K unrated-model policy (daemon
// wiring of llm.unrated_policy, leaf 11). Stored on the resolver's
// atomic so the selection chain and the alias rotation hooks read it
// lock-free; warn (the zero value) needs no call at all — an unwired
// resolver is byte-identical to the pre-leaf behavior.
func (r *Resolver) SetUnratedPolicy(p UnratedPolicy) {
	if r == nil {
		return
	}
	r.unratedPolicy.Store(int32(p))
}

// unratedPolicyValue reads the installed policy (nil receiver = warn).
func (r *Resolver) unratedPolicyValue() UnratedPolicy {
	if r == nil {
		return UnratedPolicyWarn
	}
	return UnratedPolicy(r.unratedPolicy.Load())
}

// unratedPass returns the index of the FIRST candidate at/after startIdx
// (wrapping) that the resolver's unrated policy lets serve this request,
// or startIdx itself when EVERY candidate is gated — the last-resort rule
// (finding K: exclude/floor can never starve a request; serving a
// policy-blocked unrated model beats refusing a turn the pre-leaf chain
// would have served). startIdx is a valid, block-filtered index chosen by
// the caller. A negative startIdx passes through unchanged.
//
// Runs ONLY the unrated-policy judgment (not the whole chain), mirroring
// posturePass's narrow-filter discipline: later filters' semantics can
// never silently change this rotation. The warn policy (default) is a
// pure no-op: startIdx comes back untouched. r.mu held by the alias
// callers; the judgment itself is lock-free.
func (r *Resolver) unratedPass(alias *AliasEntry, aliasName string, fc *FilterCtx, startIdx int) int {
	if startIdx < 0 || alias == nil || len(alias.Models) == 0 {
		return startIdx
	}
	policy := r.unratedPolicyValue()
	floor := unratedFloorFor(fc)
	if policy == UnratedPolicyWarn || floor <= 0 {
		return startIdx // inert: byte-identical cursor
	}
	n := len(alias.Models)
	for i := range n {
		idx := (startIdx + i) % n
		m := alias.Models[idx]
		if m == nil {
			continue
		}
		if UnratedPasses(policy, m.Quality, floor) {
			if idx != startIdx {
				r.logger.Info("Rotated past unrated model per llm.unrated_policy",
					"alias", aliasName,
					"from_index", startIdx,
					"to_index", idx,
					"unrated_policy", policy.String(),
				)
			}
			return idx
		}
	}
	// Every candidate unrated: serve startIdx with a warn — never a
	// starvation (the chain hook treats this as Allow-with-logging).
	warnUnratedLastResort(alias.Models[startIdx%n], policy, floor)
	return startIdx
}

// DefaultModel returns the default model configuration.
func (r *Resolver) DefaultModel() *ModelConfig {
	return r.defaultModel
}

// RewriteProviderBaseURL rewrites the baseURL of every registered model
// belonging to providerID (bughunt 2026-11-30 H13, llama-swap mode): the
// llama-swap proxy spawns the provider's model and serves it on the proxy
// port, so the resolver's model configs - what the client pool, the alias
// rotation and the dispatch feeds actually dial - must point at the proxy
// base. Returns the number of model configs rewritten. Unroutable providers
// never reach this (the caller filters with llamaswap.Routable). Routed
// identity (ProviderID/CatalogRef) is untouched; only BaseURL moves.
func (r *Resolver) RewriteProviderBaseURL(providerID, newBaseURL string) int {
	if r == nil || providerID == "" || newBaseURL == "" {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	rewrite := func(mc *ModelConfig) {
		if mc == nil || mc.ProviderID != providerID {
			return
		}
		mc.BaseURL = newBaseURL
		n++
	}
	rewrite(r.defaultModel)
	rewrite(r.smallModel)
	rewrite(r.decisionModel)
	for _, mc := range r.allModels {
		rewrite(mc)
	}
	for _, entry := range r.aliases {
		for _, mc := range entry.Models {
			rewrite(mc)
		}
	}
	return n
}

// SmallModel returns the small/fast model configuration.
func (r *Resolver) SmallModel() *ModelConfig {
	return r.smallModel
}

// DecisionModel returns the dedicated decision-model configuration, or nil
// when no decision_model slot is configured (features disabled).
func (r *Resolver) DecisionModel() *ModelConfig {
	if r == nil || r.decisionModel == nil {
		return nil
	}
	return r.decisionModel
}

// DecisionModelName returns "provider/model-id" for the configured decision
// model, or "" when unset/nil (decision-model features disabled).
func (r *Resolver) DecisionModelName() string {
	if r == nil || r.decisionModel == nil {
		return ""
	}
	return r.decisionModel.ProviderID + "/" + r.decisionModel.ModelID
}

// ImageModel returns the configured image-generation model, if any.
func (r *Resolver) ImageModel() *ModelConfig {
	if r == nil || r.config == nil || r.config.ImageModel == "" {
		return nil
	}
	return r.resolveGenerationRef(r.config.ImageModel, CapImageGen)
}

// VideoModel returns the configured video-generation model, if any.
func (r *Resolver) VideoModel() *ModelConfig {
	if r == nil || r.config == nil || r.config.VideoModel == "" {
		return nil
	}
	return r.resolveGenerationRef(r.config.VideoModel, CapVideoGen)
}

// ResolveGeneration resolves a model ref or alias for image/video generation.
// Empty ref uses the image_model / video_model slot, then the cheapest model
// with the matching capability.
func (r *Resolver) ResolveGeneration(ref, kind string) (*ModelConfig, error) {
	if r == nil {
		return nil, fmt.Errorf("model resolver is not configured")
	}
	capName := CapImageGen
	if kind == "video" {
		capName = CapVideoGen
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		if kind == "video" {
			if mc := r.VideoModel(); mc != nil {
				return mc, nil
			}
		} else if mc := r.ImageModel(); mc != nil {
			return mc, nil
		}
		if cheapest := r.FindCheapest([]string{capName}); cheapest != nil {
			return cheapest, nil
		}
		return nil, fmt.Errorf("no model with capability %q; set %s_model in models.json5", capName, kind)
	}
	mc := r.resolveGenerationRef(ref, capName)
	if mc == nil {
		return nil, fmt.Errorf("unknown generation model %q (want provider/id or alias with capability %s)", ref, capName)
	}
	return mc, nil
}

func (r *Resolver) resolveGenerationRef(ref, capName string) *ModelConfig {
	if models, ok := r.GetAllModelsForAlias(ref); ok {
		for _, mc := range models {
			if mc != nil && mc.HasCapability(capName) {
				return mc
			}
		}
	}
	if mc := ResolveModelRef(ref, r.config); mc != nil && mc.HasCapability(capName) {
		return mc
	}
	return nil
}

// AllModels returns all available model configurations.
func (r *Resolver) AllModels() []*ModelConfig {
	return r.allModels
}

// ResolveForSkill selects the appropriate model for a skill.
// If skill is nil or has no requirements, returns the current or default model.
// Otherwise, finds the cheapest model that satisfies the requirements.
func (r *Resolver) ResolveForSkill(skill *SkillRequirements, currentModel *ModelConfig) (*ModelConfig, error) {
	effectiveCurrent := currentModel
	if effectiveCurrent == nil {
		effectiveCurrent = r.defaultModel
	}

	// No skill or no requirements -> use current model
	if skill == nil || len(skill.Requires) == 0 {
		if effectiveCurrent != nil {
			return effectiveCurrent, nil
		}
		// Fallback: return first available model
		if len(r.allModels) > 0 {
			return r.allModels[0], nil
		}
		return nil, &CapabilityError{SkillName: "(none)", Requires: nil}
	}

	required := skill.Requires

	// Quality dimension (Contract C2, sovereign-router-parity leaf 01).
	// The current/default model's capability short-circuit below is the
	// PRE-leaf behavior and stays: a caller whose current model already
	// serves the required capabilities never escalates, exactly as
	// before — the quality dimension only governs which candidate wins
	// when the escalation path runs. With the default model now
	// quality-gated too, a measured-and-sub-floor default would turn
	// every turn into a refusal; the escalation path (which owns the
	// floor, T6/T7) must run first whenever the configured models carry
	// measured quality, so the "good enough" check consults quality.
	class := firstQualityClass(required)
	if effectiveCurrent != nil && effectiveCurrent.HasCapabilities(required) {
		if class == "" || effectiveCurrent.Quality.IsZero() ||
			effectiveCurrent.Quality.QualityFor(class) >= QualityFloorFor(5, string(class)) {
			r.logger.Debug("Current model satisfies requirements",
				"model", effectiveCurrent.ModelID,
				"requires", required,
			)
			return effectiveCurrent, nil
		}
		// The current model is measured and scores below the floor:
		// fall through to the quality-aware escalation instead of
		// short-circuiting (a pinned cheap model must not shield a
		// sub-floor score).
	}

	// Find cheapest model that satisfies requirements
	var candidates []*ModelConfig
	for _, m := range r.allModels {
		if m.HasCapabilities(required) {
			candidates = append(candidates, m)
		}
	}

	if len(candidates) == 0 {
		return nil, &CapabilityError{
			SkillName: skill.Name,
			Requires:  required,
		}
	}

	// Quality dimension (Contract C2, sovereign-router-parity leaf 01):
	// the class is the first requirement that maps onto one of the five
	// measured classes. Models that declare NO quality block carry the
	// zero Quality — the feature is opt-in and must be byte-identical to
	// the pre-leaf pure-cost order when nothing is measured (T4 inertness
	// gate), so the entire floor+sort block below is skipped for an
	// unmeasured candidate set.
	if class != "" {
		anyMeasured := false
		for _, m := range candidates {
			if !m.Quality.IsZero() {
				anyMeasured = true
				break
			}
		}
		if anyMeasured {
			// Floor evaluation difficulty. The per-turn difficulty
			// channel (DeriveDifficulty, Contract C11) arrives with
			// leaf 07; ResolveForSkill has no difficulty-bearing caller
			// today, so the gate scenario's difficulty (5 — the frozen
			// table's hardest tier) is the documented default until
			// leaf 07 threads the real per-turn value through. With
			// difficulty 5 the floor for any measured class is 4: an
			// operator who measured a model declares it fit to be
			// gated, and a score below 4 is below the hardest tier's
			// bar. Difficulty 0 would make the floor permanently inert
			// (floor 0 passes every score), which would make T3's
			// floor contract unreachable — the plan's T7 pins the
			// refusal, not the inertness, on this path.
			difficulty := 5
			floor := QualityFloorFor(difficulty, string(class))
			best := 0
			measured := 0
			// Unrated policy (leaf 11, finding K): with the warn default
			// an unrated model joins `passing` exactly as pre-leaf
			// (byte-identical). Under floor/exclude it is held back as a
			// LAST-RESORT pool: if no measured model clears the bar, the
			// unrated pool serves (with a warn) rather than the block
			// turning into a refusal the pre-leaf path never produced —
			// exclude must never starve a request.
			policy := r.unratedPolicyValue()
			passing := candidates[:0:0]
			var unratedPool []*ModelConfig
			for _, m := range candidates {
				if m.Quality.IsZero() {
					if policy == UnratedPolicyWarn {
						warnUnratedServing(m, policy, floor)
						passing = append(passing, m)
					} else {
						unratedPool = append(unratedPool, m)
					}
					continue
				}
				measured++
				score := m.Quality.QualityFor(class)
				if score > best {
					best = score
				}
				if score >= floor {
					passing = append(passing, m)
				}
			}
			if len(passing) == 0 && len(unratedPool) > 0 {
				for _, m := range unratedPool {
					warnUnratedLastResort(m, policy, floor)
				}
				passing = append(passing, unratedPool...)
			}
			if measured > 0 && len(passing) == 0 {
				return nil, &QualityFloorError{
					Capability: string(class),
					Difficulty: difficulty,
					Floor:      floor,
					Best:       best,
					Candidates: len(candidates),
				}
			}
			candidates = passing
		}
	}

	// Sort with THE shared comparator (frozen contract: cost, then higher
	// quality, then lower latency — gateway.py:746-759 shape). Quality is
	// consulted only through the comparator's quality term, so an
	// all-zero set reduces to pure cost order. Latency is 0 for every
	// model in v1 (ModelConfig has no latency field; registry.json
	// latency_p50_ms is the named future source — do not invent a config
	// key here).
	if class != "" {
		sort.SliceStable(candidates, func(i, j int) bool {
			return byCostThenQuality(candidates[i], candidates[j], class, 0, 0)
		})
	} else {
		// No requirement maps to a quality class: keep the exact legacy
		// cost-only order (byte-identical flag-off).
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].TotalCost() < candidates[j].TotalCost()
		})
	}

	selected := candidates[0]
	r.logger.Info("Escalated to model for skill",
		"model", selected.ModelID,
		"provider", selected.ProviderID,
		"skill", skill.Name,
		"requires", required,
	)

	// Persist the routing decision for later mining (Phase 4 student-learns-routing).
	// Errors are best-effort: routing data is observability/training fodder, not
	// a correctness signal, so we swallow rather than fail the request.
	if r.routingLogger != nil {
		candidatesJSON := r.candidatesJSON(candidates)
		if class != "" {
			// Quality-aware escalation records each candidate's measured
			// score alongside its id so routing mining can correlate
			// picks with quality (T6: "the routing log names it").
			type scoredCandidate struct {
				Ref     string `json:"ref"`
				Quality int    `json:"quality"`
			}
			scored := make([]scoredCandidate, len(candidates))
			for i, c := range candidates {
				scored[i] = scoredCandidate{
					Ref:     c.ProviderID + "/" + c.ModelID,
					Quality: c.Quality.QualityFor(class),
				}
			}
			if b, err := json.Marshal(scored); err == nil {
				candidatesJSON = string(b)
			}
		}
		decision := RoutingDecision{
			ChosenModelID:    selected.ModelID,
			ChosenProviderID: selected.ProviderID,
			Reason:           "capability_escalation",
			Skill:            skill.Name,
			CandidatesJSON:   candidatesJSON,
		}
		_ = r.routingLogger.Record(context.Background(), decision)
	}

	return selected, nil
}

// ResolveRef resolves a "provider/model-id" reference.
func (r *Resolver) ResolveRef(ref string) *ModelConfig {
	mc := ResolveModelRef(ref, r.config)
	if mc == nil {
		return nil
	}
	// Persist the routing decision for later mining (G9 wiring: explicit
	// resolution path). Best-effort: swallow errors so routing observability
	// never breaks serving.
	if r.routingLogger != nil {
		_ = r.routingLogger.Record(context.Background(), RoutingDecision{
			ChosenModelID:    mc.ModelID,
			ChosenProviderID: mc.ProviderID,
			Reason:           "explicit",
		})
	}
	return mc
}

// ResolveEscalationRef resolves an escalation target — an alias name or a
// "provider/model" ref — to a model ref string usable as a loop model ref.
// Implements agent.ModelResolver. Named ResolveEscalationRef, not ResolveRef,
// because *Resolver already defines ResolveRef(ref string) *ModelConfig
// above (audit B2: a same-name/different-signature method would not compile).
// Alias resolution INHERITS alias rotation, cooldowns, and quota blocks: a
// fully quota-blocked escalation alias surfaces ErrAllModelsQuotaBlocked and
// the loop's existing quota handling takes over (SHARED-CONVENTIONS §2 — no
// second handling path).
func (r *Resolver) ResolveEscalationRef(ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("empty escalation ref")
	}

	// Alias branch: delegate to the existing alias lookup (rotation,
	// cooldown, quota semantics all inherited). callerKey is "" — escalation
	// is a fresh resolution, not a sticky-caller request. ResolveForAlias
	// takes r.mu internally; no lock is held across the call.
	if r.HasAlias(ref) {
		mc, err := r.ResolveForAlias(ref, "")
		if err != nil {
			return "", err
		}
		if mc == nil {
			return "", fmt.Errorf("alias %q resolved to no model", ref)
		}
		// Record the escalation decision for later mining (leaf 04 Task 3),
		// same best-effort shape as the direct branch below. Alias is
		// carried so escalations are queryable uniformly regardless of
		// target form (D3: alias targets are the primary style).
		if r.routingLogger != nil {
			// Log-and-continue, never swallow silently (SHARED-CONVENTIONS
			// §2 forbids `_ = f()`); observability must not fail serving.
			if recErr := r.routingLogger.Record(context.Background(), RoutingDecision{
				ChosenModelID:    mc.ModelID,
				ChosenProviderID: mc.ProviderID,
				Alias:            ref,
				Reason:           "escalation",
			}); recErr != nil {
				slog.Warn("escalation routing-log record failed", "alias", ref, "error", recErr)
			}
		}
		return mc.ProviderID + "/" + mc.ModelID, nil
	}

	// Direct-ref branch: mirror ResolveRef's lookup via ResolveModelRef, but
	// surface unknown refs as errors instead of nil (escalation must fail
	// loudly so DecideEscalation degrades to the legacy path).
	mc := ResolveModelRef(ref, r.config)
	if mc == nil {
		return "", fmt.Errorf("escalation ref not found: %s", ref)
	}

	// Persist the routing decision for later mining. Best-effort: swallow
	// errors so routing observability never breaks serving. Mirrors the
	// capability_escalation recording shape above (resolver.go:269).
	if r.routingLogger != nil {
		// Log-and-continue, never swallow silently (SHARED-CONVENTIONS
		// §2 forbids `_ = f()`); observability must not fail serving.
		if recErr := r.routingLogger.Record(context.Background(), RoutingDecision{
			ChosenModelID:    mc.ModelID,
			ChosenProviderID: mc.ProviderID,
			Reason:           "escalation",
		}); recErr != nil {
			slog.Warn("escalation routing-log record failed", "ref", ref, "error", recErr)
		}
	}

	return mc.ProviderID + "/" + mc.ModelID, nil
}

// FindByCapabilities finds all models with the specified capabilities.
func (r *Resolver) FindByCapabilities(caps []string) []*ModelConfig {
	var results []*ModelConfig
	for _, m := range r.allModels {
		if m.HasCapabilities(caps) {
			results = append(results, m)
		}
	}
	return results
}

// FindCheapest finds the cheapest model with the specified capabilities.
// Quality-aware (leaf 01): the shared comparator orders by (cost, higher
// quality, lower latency); an all-unmeasured set reduces to the exact
// legacy pure-cost order, byte-identical to the pre-leaf behavior.
func (r *Resolver) FindCheapest(caps []string) *ModelConfig {
	models := r.FindByCapabilities(caps)
	if len(models) == 0 {
		return nil
	}

	if class := firstQualityClass(caps); class != "" {
		sort.SliceStable(models, func(i, j int) bool {
			return byCostThenQuality(models[i], models[j], class, 0, 0)
		})
	} else {
		sort.Slice(models, func(i, j int) bool {
			return models[i].TotalCost() < models[j].TotalCost()
		})
	}

	return models[0]
}

// FindByProvider returns all models from a specific provider.
func (r *Resolver) FindByProvider(providerID string) []*ModelConfig {
	var results []*ModelConfig
	for _, m := range r.allModels {
		if m.ProviderID == providerID {
			results = append(results, m)
		}
	}
	return results
}

// ResolveForAlias resolves an alias to a specific model, handling rotation.
// It returns the currently active model for the given alias.
// When callerKey is non-empty and BalancedStickyRequests is true, the caller
// is pinned to a single model within the alias.
func (r *Resolver) ResolveForAlias(aliasName string, sessionID string) (*ModelConfig, error) {
	return r.ResolveForAliasDifficulty(aliasName, sessionID, 0)
}

// ResolveForAliasDifficulty is ResolveForAlias with the per-turn routing
// difficulty (Contract C11, sovereign-router-parity leaf 07). The parameter
// is the narrowest request-scoped channel: model resolution happens BEFORE
// any chat call exists, so a ChatOption physically cannot reach the
// resolver here — leaf 05's resolve-time seam precedent (SetResolvePostureContext)
// would add shared resolver state for a value the caller already holds.
// difficulty 0 (= DeriveDifficulty inert value: unclassified turn, no
// Intent signal) keeps R7 fully inert — byte-identical to ResolveForAlias.
func (r *Resolver) ResolveForAliasDifficulty(aliasName string, sessionID string, difficulty int) (*ModelConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	alias, ok := r.aliases[aliasName]
	if !ok {
		return nil, fmt.Errorf("alias not found: %s", aliasName)
	}

	health := r.getOrCreateHealth(aliasName)
	now := time.Now()

	// Sticky requests: resolve before alias-level rotation so a caller pinned
	// to a failed model releases its pin and re-pins to a healthy model,
	// while callers pinned to unaffected models keep their pins.
	if alias.BalancedStickyRequests && sessionID != "" {
		chosen := r.resolveStickyCaller(alias, aliasName, health, sessionID, now, difficulty)
		if chosen == nil {
			return nil, fmt.Errorf("all models in alias %q exhausted", aliasName)
		}
		// The sticky early return must NOT bypass the C1 selection chain
		// or the C4 posture hard boundary. The non-sticky path below
		// applies both; a pinned model selected without them would let a
		// sensitive prompt reach a non-cleared model. Mirror that gate:
		// find the pinned winner's index, re-pin past non-cleared
		// candidates, then run the full chain on the final pick.
		promptText := r.posturePromptForResolve(sessionID)
		pfc := &FilterCtx{
			SessionID:  sessionID,
			PromptText: promptText,
			Difficulty: difficulty,
			Now:        r.clock(),
		}
		sensitive, _ := r.postureSensitive(promptText)
		chosenIdx := -1
		for i, m := range alias.Models {
			if m == chosen {
				chosenIdx = i
				break
			}
		}
		if sensitive {
			pfc.Sensitive = true
			if chosenIdx < 0 {
				return nil, fmt.Errorf("alias %q: sticky model not in alias (posture)", aliasName)
			}
			if idx := r.posturePass(alias, aliasName, pfc, chosenIdx); idx < 0 {
				return nil, fmt.Errorf("alias %q: every model is non-cleared for sensitive data (posture)", aliasName)
			} else if idx != chosenIdx {
				// Re-pin to the cleared model so the next sticky round
				// keeps the same compliant destination.
				if pin, ok := health.StickyPins[sessionID]; ok {
					pin.Index = idx
					health.StickyPins[sessionID] = pin
				}
				chosenIdx = idx
			}
		}
		if chosenIdx >= 0 {
			chosen = alias.Models[chosenIdx]
		}
		// Unrated-policy rotation (leaf 11, finding K): mirror of the
		// posture re-rotation above. Under llm.unrated_policy floor/
		// exclude the chain hook below refuses ONLY on VerdictFloor, so
		// an unrated Skip needs an explicit re-rotation to take effect
		// here. Warn (default) and unclassified difficulty are no-ops —
		// the chosen index is returned untouched (byte-identical sticky
		// behavior; the chain-side seam still emits the once-per-model
		// Info when an unrated winner serves).
		if chosenIdx >= 0 {
			if idx := r.unratedPass(alias, aliasName, pfc, chosenIdx); idx != chosenIdx {
				if pin, ok := health.StickyPins[sessionID]; ok {
					pin.Index = idx
					health.StickyPins[sessionID] = pin
				}
				chosenIdx = idx
				chosen = alias.Models[chosenIdx]
			}
		}
		if v, _ := r.runSelectionFilters(&Candidate{
			Model:     chosen,
			Alias:     aliasName,
			EstInput:  0,
			EstOutput: 0,
		}, pfc); v == VerdictFloor {
			return nil, fmt.Errorf("all models in alias %q refused by the selection chain", aliasName)
		}
		return chosen, nil
	}

	reverted := false

	// Default-model reversion: armed by RecordAliasFailure when default_model
	// is configured, the rotation snaps back to the default model once the
	// reversion deadline passes instead of continuing round-robin from the
	// fallback position. RevertAt survives the cooldown reset below (which
	// zeroes CooldownUntil when advancing), so it cannot be skipped.
	if alias.DefaultModel != "" && !health.RevertAt.IsZero() && now.After(health.RevertAt) {
		if defaultIdx := r.aliasIndexOfRef(alias.DefaultModel, alias); defaultIdx >= 0 && health.CurrentIndex != defaultIdx {
			health.CurrentIndex = defaultIdx
			reverted = true
		}
		health.RevertAt = time.Time{}
		health.ConsecutiveFails = 0
		health.CooldownUntil = time.Time{}
	}

	// Alias-level cooldown: the current model failed recently, so advance the
	// rotation once to the next candidate and reset the failure state for it.
	// A single AliasHealth tracks one cooldown for the alias as a whole, so
	// the candidate inherits a cleared cooldown when it becomes current.
	if health.inCooldown(now) {
		nextIdx := (health.CurrentIndex + 1) % len(alias.Models)
		if nextIdx != health.CurrentIndex {
			// The model being left is the failed one; release any sticky
			// pins on it so those callers re-pin on their next resolve.
			if left := alias.Models[health.CurrentIndex]; health.failedModelMatches(alias, health.CurrentIndex) {
				health.releasePinsForModel(alias, left.ProviderID, left.ModelID)
			}
			health.CurrentIndex = nextIdx
			health.ConsecutiveFails = 0
			health.CooldownUntil = time.Time{}
		}
	}

	// Check quota blocks on the current model. A blocked current model
	// rotates to the next unblocked candidate; when every candidate is
	// blocked, fail with ErrAllModelsQuotaBlocked instead of returning a
	// blocked model (Bug A read health.entryBlocks directly and missed
	// credential-level blocks; Bug B parked on a blocked model).
	if r.quotaEnabled() {
		if r.isQuotaBlocked(health, alias.Models[health.CurrentIndex]) {
			nextIdx := (health.CurrentIndex + 1) % len(alias.Models)
			rotated := false
			for range len(alias.Models) {
				candidate := alias.Models[nextIdx]
				if !r.isQuotaBlocked(health, candidate) {
					health.CurrentIndex = nextIdx
					rotated = true
					break
				}
				nextIdx = (nextIdx + 1) % len(alias.Models)
			}
			if !rotated {
				return nil, fmt.Errorf("%w: alias %q (all %d model(s) quota-blocked)",
					ErrAllModelsQuotaBlocked, aliasName, len(alias.Models))
			}
			r.logger.Info("Rotated away from quota-blocked current model",
				"alias", aliasName,
				"new_index", health.CurrentIndex,
			)
		}
	}

	// Endpoint-level timeout cooldowns (tree 02 leaf 04, DECISIONS.md
	// D10): a throttled/timed-out model's whole base endpoint is blocked —
	// including across aliases, because endpointBlocks lives on the
	// Resolver (audit B3) — and an armed alias-level explicit-timeout
	// block excludes every member. Endpoint-blocked candidates are skipped
	// exactly like quota-blocked ones; when nothing unblocked remains the
	// DISTINCT ErrAllEndpointsBlocked is returned. NOTE precedence: quota
	// blocks outrank endpoint blocks, so a candidate that is BOTH is
	// reported as quota-blocked above.
	if r.isEndpointBlocked(health, alias.Models[health.CurrentIndex]) ||
		r.hasScopeBlocks() {
		nextIdx := (health.CurrentIndex + 1) % len(alias.Models)
		rotated := false
		for range len(alias.Models) {
			candidate := alias.Models[nextIdx]
			if !r.isEndpointBlocked(health, candidate) && !r.isScopedBlock(health, candidate) {
				health.CurrentIndex = nextIdx
				rotated = true
				break
			}
			nextIdx = (nextIdx + 1) % len(alias.Models)
		}
		if !rotated {
			// Report by scope: a candidate blocked at POOL scope answers
			// with the DISTINCT pool sentinel; otherwise the D10 endpoint
			// family stands. Precedence (quota > endpoint > pool) is
			// preserved — quota errors above already returned.
			return nil, fmt.Errorf("%w: alias %q (all %d model(s) blocked)",
				r.allBlockedSentinel(alias, health), aliasName, len(alias.Models))
		}
		r.logger.Info("Rotated away from endpoint-blocked current model",
			"alias", aliasName,
			"new_index", health.CurrentIndex,
		)
	}

	// Alias resolution order: default reversion / alias cooldown / quota
	// blocks / endpoint blocks run above (block precedence UNCHANGED).
	// BELOW here, after every filter, the winner is re-validated and only
	// then is the session's sticky endpoint preference consulted — a
	// remembered key belonging to a HEALTHY candidate of THIS alias is
	// served first by moving the REQUEST-LOCAL selection
	// (selectedIdx) to that candidate's index; an unknown or BLOCKED
	// key (quota-blocked, endpoint-cooldown-blocked, or caught by the
	// armed alias-level timeout block) degrades to the winner chosen
	// above. A preference can never rescue a blocked winner: the health
	// filters already ran on the rotation cursor, so an all-blocked
	// alias errors out before the hook runs, and the hook's chosen index
	// is re-validated against BOTH filters. This is a READ-side
	// preference: the shared rotation cursor (health.CurrentIndex) is
	// NEVER repositioned by stickiness, so resolution remains
	// request-scoped (WithResolvedModel) and the next resolve for any
	// other session (or with no scope) is byte-identical to pre-leaf-04.
	//
	// Block precedence preserved exactly (Contract 4 / review checklist):
	// quota blocks > endpoint blocks > alias blocks > stickiness.
	selectedIdx := health.CurrentIndex
	if sessionID != "" {
		// NOTE: r.mu is already held here — read the map through the
		// locked helper, never through PreferredEndpoint (self-deadlock;
		// the selflock analyzer class).
		if preferredKey, ok := preferredEndpointLocked(r, sessionID); ok {
			for idx, candidate := range alias.Models {
				if EndpointKey(candidate) != preferredKey {
					continue
				}
				// The remembered endpoint belongs to a candidate of THIS
				// alias. Serve it FIRST only when it is healthy under the
				// SAME filters that gated the rotation winner above (not
				// quota-blocked, not endpoint-cooldown-blocked, not caught
				// by the armed alias-level timeout block — all three via
				// the same isQuotaBlocked / isEndpointBlocked predicates).
				blocked := (r.quotaEnabled() && r.isQuotaBlocked(health, candidate)) ||
					r.isEndpointBlocked(health, candidate)
				if !blocked {
					if idx != selectedIdx {
						r.logger.Debug("Sticky session endpoint preference moving candidate to front",
							"alias", aliasName,
							"session_id", sessionID,
							"endpoint_key", preferredKey,
							"provider", candidate.ProviderID,
							"model", candidate.ModelID,
							"prev_index", selectedIdx,
							"new_index", idx,
						)
						// Request-local reorder ONLY: the shared rotation
						// cursor stays where the health filters left it,
						// so unscoped/other-session callers see the
						// pre-hook rotation order.
						selectedIdx = idx
					}
				}
				// Either way the scan ends at the FIRST alias candidate
				// carrying the key: models sharing an endpoint are
				// interchangeable from the stickiness contract's point of
				// view (EndpointKey is the identity), so the first match
				// is deterministic and preserves rotation-order stability.
				break
			}
			// No alias candidate carries the key: preference stale for
			// this alias (key belongs to a different alias only, or the
			// config changed) — the winner chosen above stands unchanged.
		}
	}

	// Return the active model — but only if it survived BOTH filters. The
	// quota pass and endpoint pass each rotate using their own predicate,
	// so sequential passes can hand the cursor back and forth: with
	// models=[A,B], A quota-blocked-only and B endpoint-blocked-only, the
	// quota pass rotates A→B and the endpoint pass rotates B→A, returning
	// the quota-blocked A (bughunt round-2 auditor 3, finding 1). Re-
	// validate the selection and keep rotating past doubly-blocked models.
	if (r.quotaEnabled() && r.isQuotaBlocked(health, alias.Models[selectedIdx])) ||
		r.isEndpointBlocked(health, alias.Models[selectedIdx]) ||
		r.isScopedBlock(health, alias.Models[selectedIdx]) {
		n := len(alias.Models)
		finalIdx := -1
		for i := range n {
			idx := (selectedIdx + i) % n
			blocked := r.isEndpointBlocked(health, alias.Models[idx]) ||
				r.isScopedBlock(health, alias.Models[idx]) ||
				(r.quotaEnabled() && r.isQuotaBlocked(health, alias.Models[idx]))
			if !blocked {
				finalIdx = idx
				break
			}
		}
		if finalIdx < 0 {
			// Every candidate carries some block: report by precedence —
			// quota wins (documented ordering: quota > endpoint > alias).
			return nil, fmt.Errorf("%w: alias %q (all %d model(s) blocked)",
				ErrAllModelsQuotaBlocked, aliasName, n)
		}
		if finalIdx != selectedIdx {
			r.logger.Info("Rotated to jointly-unblocked candidate",
				"alias", aliasName,
				"new_index", finalIdx,
			)
			selectedIdx = finalIdx
			// Re-validation can only fire when selectedIdx is still the
			// cursor (a sticky-reordered index passed the same filters
			// in the hook and is never blocked), so following the cursor
			// here preserves the original rotation semantics without
			// ever letting stickiness reposition it.
			health.CurrentIndex = finalIdx
		}
	}

	// Return the active model
	if selectedIdx < len(alias.Models) {
		// Selection chain hook (Contract C1, sovereign-router-parity leaf
		// 01, T11): the chain runs AFTER the model is chosen and BEFORE
		// return, so later filter leaves (05 posture, 02 admission) compose
		// without re-editing the rotation. r.mu is held here — the chain
		// must not lock (it doesn't; see runSelectionFilters). A
		// terminal VerdictFloor refuses the turn (typed error per the
		// owning leaf's contract); no registered filter returns it today.
		//
		// POSTURE PROMPT SCANNING (leaf 05, Contract C4 — resolve-time
		// seam, documented deviation from the leaf's chatWithFailoverRaw
		// proposal): the prompt text rides FilterCtx.PromptText so the
		// position-1 postureFilter can scan it (only user+system text;
		// tool text is already scanned at the tool boundary). BUT the
		// chain runs on the already-chosen winner and returns Skip without
		// re-rotation — a SKIP here would serve a public_only model with a
		// sensitive turn. The compliance rule is a hard boundary (master
		// C1), so the posture-only pass below RE-ROTATES the cursor past
		// non-cleared candidates BEFORE the winner is finalized; the hook
		// then double-checks the final pick through the full chain. With
		// no prompt text, no scanner wired, or a non-sensitive turn this
		// is exactly one bool check — byte-identical to pre-leaf.
		promptText := r.posturePromptForResolve(sessionID)
		pfc := &FilterCtx{
			SessionID:  sessionID,
			PromptText: promptText,
			Difficulty: difficulty,
			Now:        r.clock(),
		}
		if sensitive, _ := r.postureSensitive(promptText); sensitive {
			pfc.Sensitive = true
			if idx := r.posturePass(alias, aliasName, pfc, selectedIdx); idx < 0 {
				// Every candidate is non-cleared: refuse the turn — a
				// sensitive prompt has no legal destination (never a
				// best-effort leak). Mirror the all-blocked error shape.
				return nil, fmt.Errorf("alias %q: every model is non-cleared for sensitive data (posture)", aliasName)
			} else if idx != selectedIdx {
				r.logger.Info("Rotated past non-cleared model for sensitive turn",
					"alias", aliasName,
					"from_index", selectedIdx,
					"to_index", idx,
				)
				selectedIdx = idx
			}
		}
		chosen := alias.Models[selectedIdx]
		// Unrated-policy rotation (leaf 11, finding K): same mirror rule
		// as the sticky hook above — the chain hook only refuses on
		// VerdictFloor, so re-rotate the cursor past an unrated winner
		// when llm.unrated_policy gates it. Warn default / unclassified
		// difficulty: no-op, exact pre-leaf cursor.
		if idx := r.unratedPass(alias, aliasName, pfc, selectedIdx); idx != selectedIdx {
			selectedIdx = idx
			chosen = alias.Models[selectedIdx]
		}
		if v, _ := r.runSelectionFilters(&Candidate{
			Model:     chosen,
			Alias:     aliasName,
			EstInput:  0,
			EstOutput: 0,
		}, pfc); v == VerdictFloor {
			return nil, fmt.Errorf("all models in alias %q refused by the selection chain", aliasName)
		}
		// Persist the routing decision for later mining (Phase 4 student-learns-routing).
		// Best-effort: swallow errors so routing observability never breaks serving.
		if r.routingLogger != nil {
			reason := "round_robin"
			if reverted {
				reason = "default_reversion"
			}
			decision := RoutingDecision{
				ChosenModelID:    chosen.ModelID,
				ChosenProviderID: chosen.ProviderID,
				Alias:            aliasName,
				Reason:           reason,
			}
			_ = r.routingLogger.Record(context.Background(), decision)
		}
		return chosen, nil
	}

	return nil, fmt.Errorf("all models in alias %q exhausted", aliasName)
}

// RememberSessionEndpoint records the endpoint (host + credential
// fingerprint, EndpointKey) that just served sessionID successfully.
// CONTRACT (master.md Contract 4, leaf 04): overwrites on EVERY success;
// no-op when sessionID == "". The single reporting seam lives in the agent
// loop's chatWithFailoverRaw success path (internal/agent/loop.go — search
// "leaf 04 reporting seam" there): it is the one choke point that sees both
// the session scope (WithTaskScope sessionID) and the serving EndpointKey
// (it holds the resolved *ModelConfig). Never call it from client-level
// success paths — one seam, not two.
//
// Storage: in-memory LRU map capped at stickySessionEndpointCap (1024)
// sessions, guarded by the Resolver mutex, never persisted; the
// least-recently-used session is evicted at cap. The endpoint key is only
// kept when it currently belongs to a HEALTHY candidate of SOME alias (not
// quota-blocked, not endpoint-blocked, not caught by an armed alias-level
// block) — an unknown or currently-blocked endpoint key is dropped rather
// than remembered as a preference (Contract 4's precedence rule).
func (r *Resolver) RememberSessionEndpoint(sessionID, endpointKey string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	// Healthy-candidate gate: scan the aliases this key belongs to. The
	// SAME EndpointKey can serve multiple aliases (medium / thinkhard share
	// a host+credential); if ANY of them currently serves it healthy, the
	// preference is legitimate — the resolve-time gate re-checks against
	// the alias being resolved, which is the authoritative one.
	for aliasName, alias := range r.aliases {
		health := r.getOrCreateHealth(aliasName)
		if r.rememberSessionEndpointIfHealthy(alias, health, endpointKey) {
			r.rememberSessionEndpointLocked(sessionID, endpointKey)
			r.logger.Debug("Remembered session endpoint preference",
				"session_id", sessionID,
				"endpoint_key", endpointKey,
			)
			return
		}
	}
	// Unknown or fully-blocked endpoint key: drop rather than remember —
	// stickiness must never resurrect a preference for an endpoint that
	// cannot currently serve any candidate.
	r.logger.Debug("Session endpoint preference not remembered (no healthy candidate carries the key)",
		"session_id", sessionID,
		"endpoint_key", endpointKey,
	)
}

// PreferredEndpoint returns the remembered endpoint key for sessionID, if
// any. Consulted BEFORE candidate ordering during alias resolution; the
// resolve-time gate (stickyEndpointHook) re-validates health against the
// alias actually being resolved, so a stale preference degrades to normal
// ordering rather than pinning to a blocked endpoint.
func (r *Resolver) PreferredEndpoint(sessionID string) (string, bool) {
	if r == nil || sessionID == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return preferredEndpointLocked(r, sessionID)
}

// preferredEndpointLocked is the map read shared by PreferredEndpoint and
// the in-resolve hook (which already holds r.mu and must not re-lock).
func preferredEndpointLocked(r *Resolver, sessionID string) (string, bool) {
	keyA, ok := r.sessionEndpoints[sessionID]
	return keyA, ok
}

// rememberSessionEndpointIfHealthy reports whether keyA belongs to a
// candidate of alias that would be served by normal ordering right now —
// i.e. the candidate exists AND is neither quota-blocked, endpoint-blocked,
// nor caught by an armed alias-level block (leaf 06 teardown consumers must
// never receive keys stickiness itself would refuse to serve). Used by the
// RememberSessionEndpoint LRU path; the resolve-time hook performs the same
// checks independently. Callers must hold r.mu.
func (r *Resolver) rememberSessionEndpointIfHealthy(alias *AliasEntry, health *AliasHealth, keyA string) bool {
	for _, m := range alias.Models {
		if EndpointKey(m) != keyA {
			continue
		}
		if r.quotaEnabled() && r.isQuotaBlocked(health, m) {
			return false
		}
		if r.isEndpointBlocked(health, m) {
			return false
		}
		return true
	}
	return false
}

// rememberSessionEndpointLocked records a successful chat completion:
// sessionID mapped to the serving endpoint key, LRU order refreshed,
// evicting the least-recently-used session when the map is at capacity
// (stickySessionEndpointCap). Overwrites refresh recency (Contract 4).
// sessionID=="" must never reach this path (guarded by RememberSessionEndpoint;
// a defensive no-op here as well). endpointKey=="" clears any stale entry —
// an unknown serving endpoint must never masquerade as a preference.
// LRU bookkeeping is the slice alone: the session's slot is found by
// identity scan and spliced out before re-append, so no cached index can
// go stale across a splice (the bug class the removed order map had).
// Callers must hold r.mu.
func (r *Resolver) rememberSessionEndpointLocked(sessionID, endpointKey string) {
	if r.sessionEndpoints == nil {
		r.sessionEndpoints = make(map[string]string, stickySessionEndpointCap)
	}
	// Remove any existing LRU slot for this session by identity scan —
	// the slice is the single source of recency truth, so there is no
	// index to go stale and no duplicate-append window.
	if idx := slices.Index(r.sessionEndpointLRU, sessionID); idx >= 0 {
		r.sessionEndpointLRU = append(r.sessionEndpointLRU[:idx], r.sessionEndpointLRU[idx+1:]...)
	}
	if endpointKey == "" {
		delete(r.sessionEndpoints, sessionID)
		return
	}
	r.sessionEndpoints[sessionID] = endpointKey
	r.sessionEndpointLRU = append(r.sessionEndpointLRU, sessionID)
	if len(r.sessionEndpointLRU) > stickySessionEndpointCap {
		oldest := r.sessionEndpointLRU[0]
		r.sessionEndpointLRU = r.sessionEndpointLRU[1:]
		delete(r.sessionEndpoints, oldest)
		r.logger.Debug("Evicted session endpoint preference (LRU cap)",
			"sessions_stored", len(r.sessionEndpoints),
		)
	}
}

// SessionEndpoints returns a mutex-safe SNAPSHOT of the session → endpoint
// map for the leaf-06 teardown coordinator (master Contract 6: "add a narrow
// resolver accessor if needed, e.g. SessionEndpoints() map[string]string
// snapshot, mutex-safe copy"). Callers get a copy; mutating it never touches
// resolver state. The map is a point-in-time view — teardown reference
// counting must tolerate concurrent successes adding entries. A nil receiver
// returns nil (typed-nil setter rule, AGENTS.md).
func (r *Resolver) SessionEndpoints() map[string]string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.sessionEndpoints))
	maps.Copy(out, r.sessionEndpoints)
	return out
}

// ForgetSessionEndpoint drops the sticky preference for one session
// (session-affinity integration fix: the PM failure path calls this when
// the remembered endpoint actually FAILED, so the next resolve cannot
// re-pull the dead endpoint to the front and ping-pong on it — rotation
// must make progress first; the memory re-arms on the next success via
// RememberSessionEndpoint, which also heals teardown refcounting). No-op
// on a nil receiver or empty session; an unknown session is already
// forgotten. Calls the LOCKED helper directly: the public path's
// healthy-candidate gate would reject an empty key (no candidate carries
// it) and fall through to "not remembered" without ever clearing. The
// helper's empty-key branch splices the session's LRU slot out by
// identity scan — a second hand-rolled removal here would diverge from
// that logic.
func (r *Resolver) ForgetSessionEndpoint(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rememberSessionEndpointLocked(sessionID, "")
}

// ForgetSessionEndpointIf is the compare-and-forget twin: it drops the
// session's sticky preference ONLY when the remembered endpoint key
// equals endpointKey. The PM failure path uses it so a failed attempt
// against a DIFFERENT provider cannot wipe the preference for the
// endpoint that actually served the session (an unconditional forget on
// every failure erased healthy preferences whenever any rotated-to
// provider died). Reports whether a preference was dropped. No-op on a
// nil receiver, empty session, or empty endpointKey (an empty key is
// never remembered, so it can never match).
func (r *Resolver) ForgetSessionEndpointIf(sessionID, endpointKey string) bool {
	if r == nil || sessionID == "" || endpointKey == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if got, ok := r.sessionEndpoints[sessionID]; !ok || got != endpointKey {
		return false
	}
	r.rememberSessionEndpointLocked(sessionID, "")
	return true
}

// inCooldown reports whether the alias-level cooldown is active at now.
// Callers must hold Resolver.mu.
func (h *AliasHealth) inCooldown(now time.Time) bool {
	return !h.CooldownUntil.IsZero() && now.Before(h.CooldownUntil)
}

// failedModelMatches reports whether the model at alias.Models[idx] is the
// one identified by the health's failed-model identity. Callers must hold
// Resolver.mu.
func (h *AliasHealth) failedModelMatches(alias *AliasEntry, idx int) bool {
	if h.FailedProviderID == "" && h.FailedModelID == "" {
		return false
	}
	if idx >= len(alias.Models) {
		return false
	}
	m := alias.Models[idx]
	return m.ProviderID == h.FailedProviderID && m.ModelID == h.FailedModelID
}

// releasePinsForModel drops every sticky pin whose model matches the given
// provider/model identity. Called when that model fails or rotates out so
// pinned callers re-pin to a healthy model on their next resolve. Callers
// must hold Resolver.mu.
func (h *AliasHealth) releasePinsForModel(alias *AliasEntry, providerID, modelID string) {
	if providerID == "" && modelID == "" {
		return
	}
	for caller, pin := range h.StickyPins {
		// Pins store rotation indexes; resolve identity via the alias at
		// release time. Entries pointing past the list are stale and dropped.
		if pin.Index >= 0 && pin.Index < len(alias.Models) {
			m := alias.Models[pin.Index]
			if m.ProviderID == providerID && m.ModelID == modelID {
				delete(h.StickyPins, caller)
			}
		} else {
			delete(h.StickyPins, caller)
		}
	}
}

// resolveStickyCaller serves one ResolveForAlias call for a sticky alias.
// It must be called with r.mu held. The caller either keeps an existing pin
// (when the pinned model is healthy AND the turn's difficulty has not risen
// past the level the pin was created for), or is (re-)pinned to the next
// healthy rotation position. Always returns a model.
//
// difficulty is the per-turn classified level (Contract C11; 0 =
// unclassified = R7 inert). The release check runs INSIDE the sticky stage
// — below quota/endpoint/alias blocks, never above the frozen precedence.
func (r *Resolver) resolveStickyCaller(alias *AliasEntry, aliasName string, health *AliasHealth, callerKey string, now time.Time, difficulty int) *ModelConfig {
	// difficultyReleased marks that THIS resolve released the caller's
	// existing pin because the classified level rose above the pin's
	// (R7) — the re-pin below then carries the sticky_difficulty_increase
	// reason instead of sticky_request_new. One flag, one consumer.
	difficultyReleased := false
	if health.StickyPins == nil {
		health.StickyPins = make(map[string]StickyPin)
	}

	// Quota-aware pin selection: a pinned model whose credential is
	// quota-blocked must not be served (same semantics as the rotation
	// path below). Release the pin so the caller lands on an unblocked
	// candidate; when every candidate is blocked, the least-expired one
	// is returned so the caller's request surfaces the quota error
	// instead of deadlocking the resolve.
	r.releaseQuotaBlockedPin(alias, health)

	if pin, ok := health.StickyPins[callerKey]; ok {
		pinnedIdx := pin.Index
		switch {
		case pinnedIdx >= len(alias.Models):
			// Stale pin beyond the configured model list (config changed).
			delete(health.StickyPins, callerKey)
		case r.isEndpointBlocked(health, alias.Models[pinnedIdx]):
			// D10 shared fate: the pinned model's endpoint sits in a
			// timeout cooldown — release the pin so the caller re-pins
			// to a candidate on a live endpoint (bughunt round-1,
			// auditor 2 finding 4; sticky aliases previously bypassed
			// endpoint blocks entirely).
			delete(health.StickyPins, callerKey)
		case difficulty > pin.Difficulty:
			// R7 (Contract C8, leaf 07): the caller's classified
			// difficulty rose STRICTLY above the level the pin was
			// created for. Release so the re-pin block below lands the
			// caller on the rotation head — the cheap model pinned for
			// an easy turn must not serve a hard one. Same-or-lower
			// difficulty (and 0, unclassified) keeps the pin: only an
			// increase releases. reason "sticky_difficulty_increase"
			// rides the re-pin block's return.
			delete(health.StickyPins, callerKey)
			difficultyReleased = true
		case !health.inCooldown(now) || !health.failedModelMatches(alias, pinnedIdx):
			// The pinned model is still usable: either the alias is healthy
			// or the active cooldown belongs to a different model.
			return r.recordStickyDecision(alias, aliasName, pinnedIdx, ReasonStickyRequest)
		default:
			// Pinned model failed; release the pin so the caller re-pins to
			// a healthy model below.
			delete(health.StickyPins, callerKey)
		}
	}

	// (Re-)assign a pin — the ONE pin writer (T6: the quota/stale/endpoint/
	// failed AND the R7 difficulty release all land here, so the
	// one-full-lap caps apply to every release path identically).
	// Start at the rotation position; if that position is
	// the model currently failing, advance once so the new pin lands on a
	// healthy candidate.
	nextIdx := health.CurrentIndex % len(alias.Models)
	if health.inCooldown(now) && health.failedModelMatches(alias, nextIdx) {
		nextIdx = (nextIdx + 1) % len(alias.Models)
	}
	// Skip quota-blocked candidates, mirroring the rotation path. If every
	// candidate is blocked, nextIdx cycles back to its start value and we
	// pin there anyway (resolve cannot return an error here).
	if r.quotaEnabled() {
		startIdx := nextIdx
		for range len(alias.Models) {
			if !r.isQuotaBlocked(health, alias.Models[nextIdx]) {
				break
			}
			nextIdx = (nextIdx + 1) % len(alias.Models)
		}
		if nextIdx == startIdx && r.isQuotaBlocked(health, alias.Models[nextIdx]) {
			r.logger.Warn("All alias models quota-blocked; serving rotation-head candidate anyway",
				"alias", aliasName,
				"model", alias.Models[nextIdx].ModelID,
			)
		}
	}
	// Skip endpoint-blocked candidates with the same one-full-lap cap
	// (bughunt round-1 sticky-caller gap): a blocked candidate never
	// wins a NEW pin while an unblocked member exists.
	if r.hasEndpointBlocks() {
		startIdx := nextIdx
		for range len(alias.Models) {
			if !r.isEndpointBlocked(health, alias.Models[nextIdx]) {
				break
			}
			nextIdx = (nextIdx + 1) % len(alias.Models)
		}
		if nextIdx == startIdx && r.isEndpointBlocked(health, alias.Models[nextIdx]) {
			r.logger.Warn("All alias models endpoint-blocked; serving rotation-head candidate anyway",
				"alias", aliasName,
				"model", alias.Models[nextIdx].ModelID,
			)
		}
	}
	// The new pin records the difficulty it was created FOR (Contract C8):
	// a later resolve releases it only when the caller's difficulty rises
	// strictly above THIS value. 0 (unclassified) can never be released by
	// the difficulty predicate — inert by construction.
	health.StickyPins[callerKey] = StickyPin{
		Index:      nextIdx,
		Difficulty: difficulty,
		CreatedAt:  now,
	}
	health.CurrentIndex = (nextIdx + 1) % len(alias.Models)
	// A released-by-difficulty caller re-pins with the R7 reason; every
	// other fresh pin keeps the legacy vocabulary.
	reason := ReasonStickyRequestNew
	if difficultyReleased {
		reason = ReasonStickyDifficultyIncrease
	}
	return r.recordStickyDecision(alias, aliasName, nextIdx, reason)
}

// hasEndpointBlocks reports whether the resolver currently holds any live
// endpoint-level timeout block. Callers must hold Resolver.mu. Cheap gate so
// the sticky re-pin path skips the per-candidate scan on resolvers that
// never armed a block.
func (r *Resolver) hasEndpointBlocks() bool {
	now := r.clock()
	for _, until := range r.endpointBlocks {
		if now.Before(until) {
			return true
		}
	}
	return false
}

// releaseQuotaBlockedPin drops every sticky pin whose pinned model is
// currently quota-blocked so the pinned callers re-pin to an unblocked
// candidate. Callers must hold Resolver.mu.
func (r *Resolver) releaseQuotaBlockedPin(alias *AliasEntry, health *AliasHealth) {
	if !r.quotaEnabled() || len(alias.Models) == 0 {
		return
	}
	for caller, pin := range health.StickyPins {
		if pin.Index >= 0 && pin.Index < len(alias.Models) && r.isQuotaBlocked(health, alias.Models[pin.Index]) {
			delete(health.StickyPins, caller)
		}
	}
}

// recordStickyDecision returns alias.Models[idx] and logs the routing
// decision. Callers must hold Resolver.mu.
func (r *Resolver) recordStickyDecision(alias *AliasEntry, aliasName string, idx int, reason string) *ModelConfig {
	chosen := alias.Models[idx]
	if r.routingLogger != nil {
		_ = r.routingLogger.Record(context.Background(), RoutingDecision{
			ChosenModelID:    chosen.ModelID,
			ChosenProviderID: chosen.ProviderID,
			Alias:            aliasName,
			Reason:           reason,
		})
	}
	return chosen
}

// aliasIndexOfRef returns the index of the model identified by ref within
// alias.Models, or -1 when the ref is unknown or not part of the alias.
func (r *Resolver) aliasIndexOfRef(ref string, alias *AliasEntry) int {
	mc := ResolveModelRef(ref, r.config)
	if mc == nil {
		return -1
	}
	for i, m := range alias.Models {
		if m.ProviderID == mc.ProviderID && m.ModelID == mc.ModelID {
			return i
		}
	}
	return -1
}

// candidatesJSON serializes the candidate model list as a JSON array of
// "provider/model-id" strings, for the routing decision log. Errors are
// swallowed because json.Marshal on a []string cannot fail in practice.
func (r *Resolver) candidatesJSON(candidates []*ModelConfig) string {
	ids := make([]string, len(candidates))
	for i, c := range candidates {
		ids[i] = c.ProviderID + "/" + c.ModelID
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// PeekAliasForWarm reports aliasName's serving candidate WITHOUT any of
// the side effects ResolveForAlias carries (no rotation, no sticky pin
// writes, no routing-decision log, no cooldown/block re-evaluation
// writes): the context-warm seam (C4, plan
// 20261113-filler-clips-and-context-warm) needs to know which
// provider/model would serve the imminent turn — to stamp
// WithResolvedModel for the warm — but a warm must never perturb the
// alias state the real turn will read.
//
// It applies the SAME read-side filters ResolveForAlias applies
// (alias-level cooldown order, quota blocks, endpoint blocks, the
// re-validation pass, and the session's sticky-endpoint preference, in
// that precedence) in a fully request-local form. ok=false when the
// alias is unknown, empty, or every candidate is blocked — the warm is
// then a skip, never a guess. sessionID may be "" (no stickiness
// preference applied). Read-only: safe under r.mu.
//
// prompt is the warm prefix text (system+user; callers pass
// PosturePromptText). Before every successful return the candidate is
// checked with the same read-only posture filter
// ResolveForAliasDifficulty uses (posturePass). A sensitive prompt
// whose candidate is not cleared returns ok=false so the warm skips —
// the peek does not walk to another model and does not write
// StickyPins, health, blocks, or the ledger. An empty prompt is not
// sensitive and stays byte-identical to a peek that never saw a prompt.
func (r *Resolver) PeekAliasForWarm(aliasName, sessionID, prompt string) (*ModelConfig, bool) {
	if r == nil || aliasName == "" {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	alias, ok := r.aliases[aliasName]
	if !ok || len(alias.Models) == 0 {
		return nil, false
	}
	// Peek MUST be read-only: getOrCreateHealth inserts an AliasHealth row
	// for a cold alias, which is a side effect the warm path is forbidden
	// from making. A read miss uses a zero-value health (no blocks, no
	// pins, no cooldown), matching a never-observed alias exactly.
	var zeroHealth AliasHealth
	health := &zeroHealth
	if existing, ok := r.health[aliasName]; ok {
		health = existing
	}
	now := time.Now()

	// Balanced-sticky aliases pin the caller to one candidate for the
	// session's lifetime; the warm must target the pinned model, not the
	// rotation head. Read-only mirror of resolveStickyCaller's verdict
	// (never writes pins, never records a sticky decision).
	if alias.BalancedStickyRequests && sessionID != "" {
		if pin, ok := health.StickyPins[sessionID]; ok {
			pinnedIdx := pin.Index
			n := len(alias.Models)
			if pinnedIdx >= 0 && pinnedIdx < n {
				pinned := alias.Models[pinnedIdx]
				blocked := (r.quotaEnabled() && r.isQuotaBlocked(health, pinned)) ||
					r.isEndpointBlocked(health, pinned) ||
					(health.inCooldown(now) && health.failedModelMatches(alias, pinnedIdx))
				if !blocked {
					return r.peekClearedCopy(alias, aliasName, sessionID, prompt, pinnedIdx)
				}
			}
		}
		// No usable pin: mirror the rotation-head path below; the real
		// turn would RE-PIN there, but a warm that targets the head is
		// still the turn's target before the re-pin write.
		selectedIdx2 := health.CurrentIndex % len(alias.Models)
		if health.inCooldown(now) && health.failedModelMatches(alias, selectedIdx2) {
			selectedIdx2 = (selectedIdx2 + 1) % len(alias.Models)
		}
		// Pick the first unblocked candidate starting there.
		chosen := -1
		for i := range len(alias.Models) {
			idx := (selectedIdx2 + i) % len(alias.Models)
			candidate := alias.Models[idx]
			blocked := (r.quotaEnabled() && r.isQuotaBlocked(health, candidate)) ||
				r.isEndpointBlocked(health, candidate)
			if !blocked {
				chosen = idx
				break
			}
		}
		if chosen < 0 {
			return nil, false
		}
		return r.peekClearedCopy(alias, aliasName, sessionID, prompt, chosen)
	}

	selectedIdx := health.CurrentIndex
	if health.inCooldown(now) {
		nextIdx := (selectedIdx + 1) % len(alias.Models)
		if nextIdx != selectedIdx {
			selectedIdx = nextIdx
		}
	}
	if r.quotaEnabled() {
		if r.isQuotaBlocked(health, alias.Models[selectedIdx]) {
			nextIdx := (selectedIdx + 1) % len(alias.Models)
			rotated := false
			for range len(alias.Models) {
				candidate := alias.Models[nextIdx]
				if !r.isQuotaBlocked(health, candidate) {
					selectedIdx = nextIdx
					rotated = true
					break
				}
				nextIdx = (nextIdx + 1) % len(alias.Models)
			}
			if !rotated {
				return nil, false
			}
		}
	}
	if r.isEndpointBlocked(health, alias.Models[selectedIdx]) {
		nextIdx := (selectedIdx + 1) % len(alias.Models)
		rotated := false
		for range len(alias.Models) {
			candidate := alias.Models[nextIdx]
			if !r.isEndpointBlocked(health, candidate) {
				selectedIdx = nextIdx
				rotated = true
				break
			}
			nextIdx = (nextIdx + 1) % len(alias.Models)
		}
		if !rotated {
			return nil, false
		}
	}
	if sessionID != "" {
		if preferredKey, ok := preferredEndpointLocked(r, sessionID); ok {
			for idx, candidate := range alias.Models {
				if EndpointKey(candidate) != preferredKey {
					continue
				}
				blocked := (r.quotaEnabled() && r.isQuotaBlocked(health, candidate)) ||
					r.isEndpointBlocked(health, candidate)
				if !blocked {
					selectedIdx = idx
				}
				break
			}
		}
	}
	// Re-validation (same semantics as ResolveForAlias): when the
	// selection carries a block, rotate to the first jointly-unblocked
	// candidate.
	if (r.quotaEnabled() && r.isQuotaBlocked(health, alias.Models[selectedIdx])) ||
		r.isEndpointBlocked(health, alias.Models[selectedIdx]) {
		n := len(alias.Models)
		found := -1
		for i := range n {
			idx := (selectedIdx + i) % n
			blocked := r.isEndpointBlocked(health, alias.Models[idx]) ||
				(r.quotaEnabled() && r.isQuotaBlocked(health, alias.Models[idx]))
			if !blocked {
				found = idx
				break
			}
		}
		if found < 0 {
			return nil, false
		}
		selectedIdx = found
	}
	return r.peekClearedCopy(alias, aliasName, sessionID, prompt, selectedIdx)
}

// peekClearedCopy copies alias.Models[idx] when that candidate is cleared
// for prompt under the same read-only posture filter
// ResolveForAliasDifficulty uses (posturePass). A sensitive prompt whose
// candidate is not cleared returns ok=false so the warm skips: no walk to
// another model, no StickyPins / health / block / ledger writes. An empty
// prompt is not sensitive — the copy is the pre-filter peek. Caller holds r.mu.
func (r *Resolver) peekClearedCopy(alias *AliasEntry, aliasName, sessionID, prompt string, idx int) (*ModelConfig, bool) {
	if alias == nil || idx < 0 || idx >= len(alias.Models) || alias.Models[idx] == nil {
		return nil, false
	}
	if prompt != "" {
		if sensitive, _ := r.postureSensitive(prompt); sensitive {
			fc := &FilterCtx{
				SessionID:  sessionID,
				PromptText: prompt,
				Sensitive:  true,
				Now:        r.clock(),
			}
			// posturePass returns idx only when THIS candidate is cleared.
			// A later cleared index is not a warm target: returning it
			// would plant the prefix on a different endpoint than the
			// pin, and adopting it would require the pin write the warm
			// path is forbidden to make.
			if r.posturePass(alias, aliasName, fc, idx) != idx {
				return nil, false
			}
		}
	}
	cp := *alias.Models[idx]
	return &cp, true
}

// VerdictForFailure maps a failure into the leaf-01 policy vocabulary,
// adding the transport seam audit M4 requires: status-bearing errors go
// through Classify; transport timeouts (context deadline, net.Error
// timeout) reach this path WITHOUT an HTTP status/body and would otherwise
// never fire endpoint cooldowns — inverting D10's purpose. A wrapped
// FailureQuota verdict (QuotaResetError) unwraps through so the quota
// class is preserved; anything else is FailureNone (alias cooldown still
// applies, but no endpoint block).
//
// Sticky-rotation correction (session-affinity leaf 07, GAP A): the
// unwrapped status now comes from ANY *APIError in the wrap chain, not
// just a top-level one. The streaming client's short-retry exhaustion
// wraps the 503 APIError in a ClientError ("streaming failed after N
// attempts"); with the top-level-only check that failure classified
// FailureNone, armed NO endpoint block, and the resolve-time sticky hook
// re-pulled the dead endpoint to the front on every resolve — the alias
// cursor rotated to the healthy member but the next attempt went to the
// corpse again (observed end-to-end by the session-affinity rotation
// proof: A and B alternating new_index 1/0 while B served zero requests).
// Status-bearing 5xx is FailureServerError under Classify, which the
// endpoint-cooldown arm below treats like the throttle class for block
// purposes — a dead endpoint's whole base URL must lose stickiness until
// the block expires (cleared lazily by expiry + a later success, the
// same single pattern as every other block map).
func VerdictForFailure(err error) PolicyVerdict {
	if err == nil {
		return PolicyVerdict{Class: FailureNone}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return PolicyVerdict{Class: FailureThrottle, Reason: "transport_timeout"}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return PolicyVerdict{Class: FailureThrottle, Reason: "transport_timeout"}
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return Classify(apiErr.StatusCode, nil, []byte(apiErr.Detail), time.Now())
	}
	return PolicyVerdict{Class: FailureNone}
}

// RecordAliasFailure records a failure for cooldown tracking. failedModel
// identifies the model that failed; pass nil when unknown (the failure is
// then attributed to no specific model and no sticky pins are released by
// identity). Callers should pass the ModelConfig the failed request was
// served by.
//
// Failure-class routing (tree 02 leaf 04, DECISIONS.md D10): a
// FailureThrottle verdict (bare 429, transport timeout) ALSO blocks the
// failed model's whole base ENDPOINT — cross-alias, keyed by host +
// credential (EndpointKey) — for the alias timeout base (or the 30s
// default). FailureQuota never reaches this function (quota blocks are
// recorded by the agent loop); other classes only advance the alias
// cooldown as before.
//
// Quota guard (quota-reset-resilience master contract 4, bughunt
// 2026-09-04): a *QuotaResetError is NEVER an alias failure. The loop's
// quota branch is guarded, but analyzer/classifier call sites passed raw
// Chat errors through — and a QuotaResetError unwraps to a 429 APIError,
// whose Classify verdict is FailureThrottle, so quota advanced the alias
// cooldown AND armed endpoint blocks. Enforced here so every current and
// future call site is safe.
func (r *Resolver) RecordAliasFailure(aliasName string, err error, failedModel *ModelConfig) {
	if IsQuotaResetError(err) {
		r.logger.Warn("Quota error not recorded as alias failure (contract 4)",
			"alias", aliasName,
			"provider", func() string {
				if failedModel != nil {
					return failedModel.ProviderID
				}
				return ""
			}(),
		)
		return
	}
	// Request-fault guard (Contract C5, fix leaf R2): a 400/413/422 is
	// ClassifyFailure's ScopeRequest — the CALLER's fault, "never counts
	// against the provider at any scope". The unconditional cooldown
	// advance + TimeoutStreak below used to arm the alias-level timeout
	// block after max_fails consecutive request faults, so a strict server
	// rejecting an unknown-field probe parked the whole turn on
	// ErrAllEndpointsBlocked (the TestAKVProbeFallback RED signature).
	// Request faults never enter alias health; the turn's own retry logic
	// owns them.
	if status, _ := failureStatusExcerpt(err); status == 400 || status == 413 || status == 422 {
		r.logger.Warn("Request fault not recorded as alias failure (contract C5)",
			"alias", aliasName,
			"provider", func() string {
				if failedModel != nil {
					return failedModel.ProviderID
				}
				return ""
			}(),
			"status", status,
		)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	health := r.getOrCreateHealth(aliasName)
	health.ConsecutiveFails++
	health.LastFailure = time.Now()

	// Record WHICH model failed. Sticky pins are released by model identity
	// at resolve time, so interleaved resolves for other models between the
	// failure and this call cannot misattribute it (issue #30).
	// Calculate cooldown with exponential backoff: timeout * 2^(fails-1)
	// Cap at 2^10 = 1024x to avoid integer overflow and astronomically large backoffs.
	alias := r.aliases[aliasName]
	if alias == nil {
		return
	}
	// Consistent-member tracking for the alias-level explicit timeout
	// (leaf Task 3): the streak only grows while the SAME member fails;
	// a different member resets it (identity check mirroring issue #30).
	// The comparison uses the PREVIOUS failure's identity, so it must run
	// before failedModel overwrites it below. An all-empty previous
	// identity means no known failure yet — the first failure can never
	// be "consistent" with itself.
	sameMember := failedModel != nil &&
		(health.FailedProviderID != "" || health.FailedModelID != "") &&
		failedModel.ProviderID == health.FailedProviderID &&
		failedModel.ModelID == health.FailedModelID
	if failedModel != nil {
		if sameMember {
			health.TimeoutStreak++
		} else {
			health.TimeoutStreak = 1
		}
		health.FailedProviderID = failedModel.ProviderID
		health.FailedModelID = failedModel.ModelID
		health.releasePinsForModel(alias, failedModel.ProviderID, failedModel.ModelID)
	} else {
		health.TimeoutStreak = 0
	}
	shift := min(health.ConsecutiveFails-1, 10)
	backoffFactor := 1 << uint(shift)
	cooldownDuration := alias.Timeout * time.Duration(backoffFactor)
	health.CooldownUntil = time.Now().Add(cooldownDuration)
	if health.TimeoutArmed && failedModel != nil && health.TimeoutStreak >= alias.MaxFails {
		// A consistent failure burst arms a block; each subsequent armed
		// block DOUBLES the duration, capped at 4x the alias's own base
		// (documented — there is no provider Options.Timeout to use as
		// the ceiling; leaf Contract 3).
		health.TimeoutBlocks++
		// Cap the shift OPERAND (not just the multiplier): at
		// TimeoutBlocks==64, 1<<63 wraps negative, min picks it, and the
		// negative blockDuration puts TimeoutBlockUntil in the past —
		// permanently disabling the block for the rest of the streak
		// (bughunt round-2 auditor 3, finding 3). Same pattern as the
		// cooldown backoff shift cap above.
		shift := min(health.TimeoutBlocks-1, 2) // 1<<2 = 4x = the multiplier cap
		multiplier := min(1<<uint(shift), 4)
		blockDuration := min(alias.Timeout*time.Duration(multiplier), 4*alias.Timeout)
		health.TimeoutBlockUntil = r.clock().Add(blockDuration)
	}

	// Endpoint-level cooldown on throttle/timeout/server-error (D10
	// primary path + GAP A sticky correction). Transport timeouts, bare
	// 429s, and — since the GAP A fix — any wrap-chain 5xx land here;
	// quota-shaped verdicts are excluded — quota has its own block maps
	// and must never short-circuit into timeout cooldowns (D4/D7).
	//
	// The 5xx arm is what makes sticky rotation follow health: a plain
	// 5xx used to arm nothing, so the resolve-time sticky hook
	// (preferredEndpointLocked) kept re-pulling the dead remembered
	// endpoint to the front and the turn ping-ponged on it (GAP A).
	// FailureServerError is Classify's verdict for any 5xx — the same
	// bounded-retry-then-move-on semantics the throttle class gets.
	//
	// Scope-aware arming (Contract C5, leaf 06): the record path
	// consults the frozen ClassifyFailure table so the block SHAPE
	// matches the failure shape. A 400/413/422 (request fault) arms
	// NOTHING — not even the alias cooldown would be deserved, but the
	// alias cooldown advance stays for legacy call sites; the scoped
	// maps stay untouched. A 401/402/403 (account dead) arms the
	// ACCOUNT — sibling models on the same provider are skipped too. A
	// pool-phrase 429 arms the POOL. Everything else (model-scope
	// congestion, 404, transient) arms the MODEL key. The legacy
	// host|credential endpoint key above stays armed by the
	// throttle/5xx verdict exactly as before (D10 preserved). The body
	// excerpt fed to ClassifyFailure is pattern-matched inside the
	// classifier and discarded — never stored, never logged.
	if v := VerdictForFailure(err); failedModel != nil &&
		(v.Class == FailureThrottle || v.Class == FailureServerError) {
		if r.endpointBlocks == nil {
			r.endpointBlocks = make(map[string]time.Time)
		}
		key := EndpointKey(failedModel)
		r.endpointBlocks[key] = r.clock().Add(alias.Timeout)
		r.logger.Warn("Endpoint cooldown armed",
			"alias", aliasName,
			"provider", failedModel.ProviderID,
			"model", failedModel.ModelID,
			"endpoint_key", key,
			"until", r.endpointBlocks[key].Format(time.RFC3339),
		)
	}
	if failedModel != nil {
		r.armScopedFailureBlock(aliasName, failedModel, err)
	}

	// Arm default-model reversion: after the cooldown window ends, the next
	// ResolveForAlias call snaps the rotation back to default_model instead
	// of leaving it parked on the fallback. Re-armed on every failure so the
	// deadline always tracks the latest (possibly extended) cooldown.
	if alias.DefaultModel != "" {
		health.RevertAt = health.CooldownUntil
	}

	r.logger.Warn("Recorded alias failure",
		"alias", aliasName,
		"consecutive_fails", health.ConsecutiveFails,
		"cooldown_until", health.CooldownUntil.Format(time.RFC3339),
		"error", err,
	)
}

// armScopedFailureBlock consults the frozen ClassifyFailure table
// (Contract C5, leaf 06) and arms the scoped block the failure shape
// deserves: a 401/402/403 blocks the ACCOUNT (providerID), a pool-phrase
// 429 blocks the POOL (declared poolID — empty = opt-in gate, stays
// model-scoped), a 404/429/5xx/transport blocks the MODEL (modelID), and
// a 400/413/422 request fault arms NOTHING. Cooldown bases are the frozen
// FailureCooldown table (pools.py:222), capped at 4h. Callers must hold
// Resolver.mu. The body excerpt is pattern-matched inside the classifier
// and discarded — it never reaches a struct field, a log, or a DB row.
func (r *Resolver) armScopedFailureBlock(aliasName string, failedModel *ModelConfig, err error) {
	status, body := failureStatusExcerpt(err)
	cls, scope, target := ClassifyFailure(failedModel.ProviderID, failedModel.ModelID, poolIDForConfig(failedModel), status, body)
	if scope == ScopeRequest {
		// The caller's fault: no block at any scope, no cooldown.
		return
	}
	if scope == ScopeModel {
		// meept's alias cooldown (RecordAliasFailure's unconditional
		// CooldownUntil advance, above) IS the model-scope block — it
		// has carried model-shaped failures since before scopes
		// existed, and its 30s default is the frozen transient base.
		// Arming a second model-scope key here would make the D10
		// key (armed only for throttle/5xx) de-facto cover every
		// class, breaking existing pins (the shadow FAIL on
		// TestCooldownCursorStaysOnHealthyMember). Model-scope
		// classification stays expressed through the alias cooldown;
		// the scoped key arms only for NEW scopes (pool, account).
		return
	}
	until := r.clock().Add(FailureCooldown(cls))
	if r.endpointBlocks == nil {
		r.endpointBlocks = make(map[string]time.Time)
	}
	r.endpointBlocks[poolScopeBlockKey(scope, target)] = until
	r.logger.Warn("Scoped failure block armed",
		"alias", aliasName,
		"provider", failedModel.ProviderID,
		"model", failedModel.ModelID,
		"class", string(cls),
		"scope", string(scope),
		"target", target,
		"until", until.Format(time.RFC3339),
	)
}

// failureStatusExcerpt extracts the HTTP status and a bounded body excerpt
// from an error's wrap chain for ClassifyFailure. The excerpt is capped at
// 512 bytes — a signal phrase lives in the head of an error body — and is
// discarded by the classifier after matching.
func failureStatusExcerpt(err error) (int, string) {
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		body := apiErr.Detail
		if len(body) > 512 {
			body = body[:512]
		}
		return apiErr.StatusCode, body
	}
	return 0, ""
}

// RecordAliasSuccess records an alias-wide success, resetting the failure
// counter and cooldown, and lazily deleting EXPIRED quota block entries for
// this alias (both the per-entry and per-credential maps) plus EXPIRED
// endpoint-level timeout blocks (tree 02 leaf 04 — same single
// lazy-clearing pattern; no second mechanism) to bound map growth.
// Unexpired blocks are left in place — a success on one model says nothing
// about another model's (or credential pool's) quota window.
//
// Callers that know WHICH model served the successful request must prefer
// RecordAliasSuccessModel (bughunt 2026-09-08 item 14): this alias-wide
// form releases an armed alias-level timeout block and resets the
// consecutive-failure streak without model identity, so a straggler success
// on model A can release a block that only model B's failures earned.
// It remains the correct entry point for callers that genuinely cannot
// attribute the success to a model. As of the 2026-09-10 wave there are no
// such callers left in the tree (loop.go's success path now passes
// servedModel); the alias-wide form is retained as the documented fallback
// and for future callers without identity.
func (r *Resolver) RecordAliasSuccess(aliasName string) {
	r.recordAliasSuccessInner(aliasName, nil)
}

// RecordAliasSuccessModel records a success ATTRIBUTED to a specific model
// and clears only what that model's own failure state earned (bughunt
// 2026-09-08 item 14, identity parity with RecordAliasFailure / issue #30).
// Invariants preserved (AGENTS.md quota-resilience section):
//   - lazy clear still requires expiry+success: only block entries whose
//     deadline has passed are deleted, and only when the serving model
//     reports success — an unexpired block is never lifted by any success;
//   - quota never reaches RecordAliasFailure (that guard is upstream and
//     unchanged here);
//   - ErrAllModelsQuotaBlocked / ErrAllEndpointsBlocked are untouched.
//
// The consecutive-failure streak, alias cooldown, and armed alias-level
// timeout block are cleared only when model matches the identity that most
// recently failed (FailedProviderID/FailedModelID). A success from a
// DIFFERENT model must not erase another model's earned cooldown/block.
// A nil model, or an unknown identity when no failure is recorded,
// degrades to the alias-wide clear (nothing to misattribute).
//
// The expired quota/endpoint block sweeps are run unconditionally regardless
// of identity: they only ever delete EXPIRED entries, so they never release
// an active block early — they exist to bound map growth and must not depend
// on which model happened to succeed.
func (r *Resolver) RecordAliasSuccessModel(aliasName string, model *ModelConfig) {
	r.recordAliasSuccessInner(aliasName, model)
}

// recordAliasSuccessInner is the shared implementation: model==nil is the
// alias-wide clear (legacy callers without identity), model!=nil is the
// identity-gated clear. Callers must hold no expectations about r.mu —
// it is taken here.
func (r *Resolver) recordAliasSuccessInner(aliasName string, model *ModelConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()

	health := r.getOrCreateHealth(aliasName)

	// Identity gate (issue #30 parity): reset the streak and release the
	// earned cooldown / armed alias-level timeout block ONLY when the
	// succeeding model matches the identity that most recently failed.
	// model==nil keeps the alias-wide clear for callers without identity.
	if model == nil ||
		(health.FailedProviderID == "" && health.FailedModelID == "") ||
		(model.ProviderID == health.FailedProviderID && model.ModelID == health.FailedModelID) {
		health.ConsecutiveFails = 0
		health.CooldownUntil = time.Time{} // Reset cooldown
		// A success ends any consistent-failure streak and releases an armed
		// alias-level explicit-timeout block (tree 02 leaf 04).
		health.TimeoutStreak = 0
		health.TimeoutBlocks = 0
		health.TimeoutBlockUntil = time.Time{}
	}

	now := r.clock()
	for key, blockedUntil := range health.entryBlocks {
		if now.After(blockedUntil) {
			delete(health.entryBlocks, key)
		}
	}
	for key, blockedUntil := range health.credentialBlock {
		if now.After(blockedUntil) {
			delete(health.credentialBlock, key)
		}
	}
	r.sweepExpiredEndpointBlocks()
}

// getOrCreateHealth returns the health tracking for an alias, creating it if needed.
func (r *Resolver) getOrCreateHealth(aliasName string) *AliasHealth {
	health, ok := r.health[aliasName]
	if !ok {
		health = &AliasHealth{
			CurrentIndex:     0,
			ConsecutiveFails: 0,
			entryBlocks:      make(map[string]time.Time),
			credentialBlock:  make(map[string]time.Time),
		}
		// Alias-level explicit-timeout blocks arm ONLY when the alias
		// config declared timeout: (D10 opt-in rule, leaf Task 3).
		if alias := r.aliases[aliasName]; alias != nil {
			health.TimeoutArmed = alias.timeoutArmed
		}
		r.health[aliasName] = health
	}
	return health
}

// HasAlias checks if an alias exists.
func (r *Resolver) HasAlias(aliasName string) bool {
	_, ok := r.aliases[aliasName]
	return ok
}

// ResolveModelTier resolves a model tier name to a concrete model ID.
// Known tiers:
//   - "fast": resolves to the configured small/fast model (SmallModel).
//   - "default": resolves to the default model.
//
// If the tier is empty, unknown, or the tier's model is not configured,
// the fallback model ID is returned. If fallback is also empty, an empty
// string is returned (caller should use its own default).
func (r *Resolver) ResolveModelTier(tier string, fallback string) string {
	switch tier {
	case "fast":
		if r.smallModel != nil {
			return r.smallModel.ProviderID + "/" + r.smallModel.ModelID
		}
	case "default":
		if r.defaultModel != nil {
			return r.defaultModel.ProviderID + "/" + r.defaultModel.ModelID
		}
	}
	return fallback
}

// HasHealthyModels reports whether an alias has at least one model that can
// serve a request right now. A model is considered healthy if:
//   - It is the currently active model AND not in cooldown, OR
//   - It is a non-current model (always available for rotation, per the
//     ResolveForAlias rotation semantics)
//
// Because non-current models are always considered available, this function
// HasHealthyModels checks if the alias has at least one model that is not
// in cooldown and not quota-blocked.
func (r *Resolver) HasHealthyModels(aliasName string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	alias, ok := r.aliases[aliasName]
	if !ok {
		return false
	}
	if len(alias.Models) == 0 {
		return false
	}

	health := r.getOrCreateHealth(aliasName)

	// If there is more than one model, a non-current model is always available
	// for rotation — short-circuit.
	if len(alias.Models) > 1 {
		// But check if ALL models are quota-blocked
		if r.quotaEnabled() {
			for _, m := range alias.Models {
				if !r.isQuotaBlocked(health, m) {
					return true
				}
			}
			return false
		}
		return true
	}

	// Single-model alias: healthy only if not in cooldown and not quota-blocked.
	now := time.Now()
	if !health.CooldownUntil.IsZero() && now.Before(health.CooldownUntil) {
		return false
	}
	if r.quotaEnabled() && len(alias.Models) > 0 {
		return !r.isQuotaBlocked(health, alias.Models[health.CurrentIndex])
	}
	return true
}

// RotateToNextModel forces rotation to the next model in an alias and resets failure counters.
// Returns the new model config after rotation.
//
// Lock discipline: the entire rotation runs under the single Resolver.mu
// regime, so cursor mutation is atomic — no torn reads between the index
// check and the write (stress-verified by
// TestResolver_RotateToNextModel_ConcurrentStress under -race).
//
// Concurrent-session design limitation: the rotation cursor
// (AliasHealth.CurrentIndex) is PER-ALIAS, not per-session or per-caller.
// Two concurrent sessions resolving the same alias share one cursor, so a
// rotation issued by session A moves the next resolve for every other
// un-pinned session on that alias. This is accepted, documented behavior —
// rotation is best-effort failover, and callers must treat the returned
// model as "a healthy candidate now", not "a stable model across calls".
// Callers that need a stable model use sticky pins
// (BalancedStickyRequests + a callerKey to ResolveForAlias), which pin
// per-caller and are released by model identity on rotation.
func (r *Resolver) RotateToNextModel(aliasName string) (*ModelConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	alias, ok := r.aliases[aliasName]
	if !ok {
		return nil, fmt.Errorf("alias not found: %s", aliasName)
	}

	if len(alias.Models) == 0 {
		return nil, fmt.Errorf("alias %q has no models", aliasName)
	}

	health := r.getOrCreateHealth(aliasName)

	// Release sticky pins on the model being rotated out so pinned callers
	// re-pin to a healthy model on their next resolve. A forced rotation
	// leaves this model regardless of failure state, so release by identity
	// unconditionally.
	if out := alias.Models[health.CurrentIndex]; out != nil {
		health.releasePinsForModel(alias, out.ProviderID, out.ModelID)
	}

	// Rotate to the next model, skipping quota-blocked candidates. When
	// every candidate is blocked, restore the original index and fail with
	// ErrAllModelsQuotaBlocked (leaf 03 Task 2 semantics).
	prevIdx := health.CurrentIndex
	nextIdx := (health.CurrentIndex + 1) % len(alias.Models)
	rotated := false
	for range len(alias.Models) {
		if !r.isQuotaBlocked(health, alias.Models[nextIdx]) {
			rotated = true
			break
		}
		nextIdx = (nextIdx + 1) % len(alias.Models)
	}
	if !rotated {
		health.CurrentIndex = prevIdx
		return nil, fmt.Errorf("%w: alias %q (all %d model(s) quota-blocked)",
			ErrAllModelsQuotaBlocked, aliasName, len(alias.Models))
	}

	health.CurrentIndex = nextIdx
	health.ConsecutiveFails = 0
	health.CooldownUntil = time.Time{}
	health.LastFailure = time.Time{}

	newModel := alias.Models[health.CurrentIndex]

	r.logger.Info("Manually rotated to next model in alias",
		"alias", aliasName,
		"new_model", newModel.ModelID,
		"new_index", health.CurrentIndex,
	)

	return newModel, nil
}

// GetAliasHealth returns the current health status for an alias.
func (r *Resolver) GetAliasHealth(aliasName string) (currentIndex int, consecutiveFails int, cooldownUntil time.Time, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	health, ok := r.health[aliasName]
	if !ok {
		return 0, 0, time.Time{}, false
	}
	return health.CurrentIndex, health.ConsecutiveFails, health.CooldownUntil, true
}

// EndpointBlockUntil reports the CURRENT endpoint-level block deadline for
// the endpoint identified by cfg (EndpointKey: base-URL host + credential),
// for the agent loop's timeout-parking path (tree 03): a turn that failed on
// a timeout-class error against this endpoint parks until the block expires.
// The read applies the same lazy-expiry rule as resolution (isEndpointBlocked):
// an expired block reports zero — the endpoint is prober-eligible again and
// the caller must not park on a stale deadline. Callers should verify
// liveness with EndpointBlocked before parking; a zero result never blocks
// anything. A nil cfg reports zero.
func (r *Resolver) EndpointBlockUntil(cfg *ModelConfig) time.Time {
	if r == nil || cfg == nil {
		return time.Time{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	until, ok := r.endpointBlocks[EndpointKey(cfg)]
	if !ok || !r.clock().Before(until) {
		return time.Time{}
	}
	return until
}

// EndpointBlocked reports whether the endpoint identified by cfg (EndpointKey
// identity) is currently under a timeout cooldown (D10). It is the liveness
// check paired with EndpointBlockUntil: park only when BOTH report the
// block.
func (r *Resolver) EndpointBlocked(cfg *ModelConfig) bool {
	return !r.EndpointBlockUntil(cfg).IsZero()
}

// GetAllModelsForAlias returns all models configured for an alias.
func (r *Resolver) GetAllModelsForAlias(aliasName string) ([]*ModelConfig, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	alias, ok := r.aliases[aliasName]
	if !ok {
		return nil, false
	}
	// Return a copy to prevent modification
	models := make([]*ModelConfig, len(alias.Models))
	copy(models, alias.Models)
	return models, true
}

// SetPricingSyncer sets the pricing syncer for live cost enrichment on resolved models.
func (r *Resolver) SetPricingSyncer(ps *PricingSyncer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pricingSyncer = ps
	if ps == nil {
		return
	}

	// Enrich all models with live pricing
	enrich := func(m *ModelConfig) {
		if m == nil {
			return
		}
		key := m.ProviderID + "/" + m.ModelID
		if price := ps.GetPrice(key); price != nil {
			m.CostPerMillionInput = price.InputCost
			m.CostPerMillionOutput = price.OutputCost
		}
	}

	for _, m := range r.allModels {
		enrich(m)
	}
	for _, alias := range r.aliases {
		for _, m := range alias.Models {
			enrich(m)
		}
	}
	enrich(r.defaultModel)
	enrich(r.smallModel)
	enrich(r.decisionModel)
}

// SetContextLimits applies discovered context lengths to the resolver's
// model pointer sets under r.mu (audit R3 — there is no separate mutable
// registry: r.allModels, alias members, defaultModel and smallModel are
// the pointers per-call modelConfigFrom copies and ResolveForAlias hand
// out, so mutating them is what makes the runtime ContextLimit consumer —
// context_firewall.go's budget math on ModelConfig.ContextLimit — observe
// fresh values).
//
// Precedence (issue #599 frozen rule; allow_context_override default-on
// since issue #604):
//  1. an EXPLICIT models.json5 context_limit ALWAYS wins — never replaced,
//     in either override mode. On ModelConfig, ContextLimitExplicit is
//     stamped from ProvidersConfig.ExplicitModels (the user overlay);
//  2. a discovered value fills a blank (0) config value, and beats any
//     static built-in catalog default (catalog is last resort);
//  3. a NON-BLANK non-explicit value (a bundled config/models.json5 default)
//     yields to discovered metadata when override is true — the shipped
//     config defaults set allow_context_override=true (issue #604), so
//     discovered beats built-in defaults out of the box; explicit false
//     pins bundled defaults while still letting discovery fill blanks.
func (r *Resolver) SetContextLimits(discovered map[string]int, override bool, logger *slog.Logger) {
	if len(discovered) == 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	metas := make(map[string]ModelMetadata, len(discovered))
	for k, v := range discovered {
		provider, model, ok := splitModelKey(k)
		if !ok {
			continue
		}
		metas[k] = ModelMetadata{Provider: provider, Model: model, ContextLimit: v, Source: "discovered"}
	}
	r.ApplyModelMetadata(metas, override, logger)
}

// splitModelKey splits a "provider/model" registry key at the FIRST slash
// (model ids may themselves contain "/" — e.g. openrouter vendor ids).
func splitModelKey(key string) (provider, model string, ok bool) {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ApplyModelMetadata merges discovered-model metadata (issue #599) into the
// resolver's model pointer sets under r.mu. Context follows the frozen
// precedence documented on SetContextLimits. The other fields are backfilled
// only when the config value is blank and never when explicitly set:
//
//	max_output:    blank/absent (0) -> metadata MaxOutput; non-explicit
//	               non-zero yields under override.
//	pricing:       both costs zero -> metadata costs; non-explicit non-zero
//	               yields under override.
//	capabilities:  empty map -> metadata capabilities; non-explicit non-empty
//	               yields under override.
//
// A metadata row with a zero field never overwrites anything.
func (r *Resolver) ApplyModelMetadata(metas map[string]ModelMetadata, override bool, logger *slog.Logger) {
	if len(metas) == 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	apply := func(m *ModelConfig) {
		if m == nil {
			return
		}
		key := m.ProviderID + "/" + m.ModelID
		meta, ok := metas[key]
		if !ok {
			// Fall back to the CatalogRef ("provider/mapKey") — ModelID may
			// be the display Name while metadata keys use the model id.
			meta, ok = metas[m.CatalogRef]
			if !ok {
				return
			}
		}
		// Context (frozen precedence, see SetContextLimits).
		if meta.ContextLimit > 0 && meta.ContextLimit != m.ContextLimit {
			switch {
			case m.ContextLimit == 0:
				// Blank config: discovered fills it (beats catalog default).
				logger.Info("context window updated", "provider", m.ProviderID, "model", m.ModelID,
					"from", m.ContextLimit, "to", meta.ContextLimit, "source", meta.Source)
				m.ContextLimit = meta.ContextLimit
			case m.ContextLimitExplicit:
				// Explicit models.json5 value ALWAYS wins.
			case override:
				logger.Info("context window updated", "provider", m.ProviderID, "model", m.ModelID,
					"from", m.ContextLimit, "to", meta.ContextLimit, "source", meta.Source, "override", true)
				m.ContextLimit = meta.ContextLimit
			}
		}
		// max_output backfill.
		if meta.MaxOutput > 0 && meta.MaxOutput != m.MaxTokens {
			switch {
			case m.MaxTokens == 0 || (!m.MaxOutputExplicit && override):
				m.MaxTokens = meta.MaxOutput
			}
		}
		// pricing backfill.
		if (meta.InputCost > 0 || meta.OutputCost > 0) && !m.PricingExplicit {
			if m.CostPerMillionInput == 0 && m.CostPerMillionOutput == 0 || override {
				if meta.InputCost > 0 {
					m.CostPerMillionInput = meta.InputCost
				}
				if meta.OutputCost > 0 {
					m.CostPerMillionOutput = meta.OutputCost
				}
			}
		}
		// capabilities backfill.
		if len(meta.Capabilities) > 0 && !m.CapabilitiesExplicit {
			if len(m.Capabilities) == 0 || override {
				if m.Capabilities == nil {
					m.Capabilities = make(map[string]bool, len(meta.Capabilities))
				}
				for _, c := range meta.Capabilities {
					m.Capabilities[c] = true
				}
			}
		}
	}

	for _, m := range r.allModels {
		apply(m)
	}
	for _, alias := range r.aliases {
		for _, m := range alias.Models {
			apply(m)
		}
	}
	apply(r.defaultModel)
	apply(r.smallModel)
	apply(r.decisionModel)
}

// quotaEntryKey returns a unique key for a provider/model pair.
func quotaEntryKey(providerID, modelID string) string {
	return providerID + "|" + modelID
}

// isQuotaBlocked checks if a model is currently quota-blocked.
// Callers must hold Resolver.mu.
func (r *Resolver) isQuotaBlocked(health *AliasHealth, m *ModelConfig) bool {
	if health == nil || m == nil {
		return false
	}
	entryKey := quotaEntryKey(m.ProviderID, m.ModelID)
	blockedUntil, hasEntry := health.entryBlocks[entryKey]
	if hasEntry && time.Now().Before(blockedUntil) {
		return true
	}
	// Check credential-level block
	credKey := QuotaCredentialKey(m.ProviderID, m)
	if blockedUntil, ok := health.credentialBlock[credKey]; ok && time.Now().Before(blockedUntil) {
		return true
	}
	return false
}

// isEndpointBlocked reports whether a model is excluded by an endpoint-level
// timeout cooldown (Resolver-wide endpointBlocks map, keyed by
// EndpointKey) or by an armed alias-level explicit-timeout block (tree 02
// leaf 04, DECISIONS.md D10). Blocks are consulted LAZILY: an expired entry
// simply no longer matches (and is swept by the next RecordAliasSuccess,
// mirroring the quota-block clearing pattern — there is no second clearing
// mechanism). Callers must hold Resolver.mu.
func (r *Resolver) isEndpointBlocked(health *AliasHealth, m *ModelConfig) bool {
	if m == nil {
		return false
	}
	now := r.clock()
	if health != nil && health.TimeoutArmed && now.Before(health.TimeoutBlockUntil) {
		// The alias-level explicit-timeout block covers every member.
		return true
	}
	if until, ok := r.endpointBlocks[EndpointKey(m)]; ok && now.Before(until) {
		// Legacy D10 endpoint key (host|credential): the throttle/5xx
		// cooldowns keep arming this shape unchanged (leaf 06 coexistence
		// rule — existing keys keep working, never migrated).
		return true
	}
	return r.isScopeBlocked(now,
		poolScopeBlockKey(ScopeAccount, m.ProviderID),
		poolScopeBlockKey(ScopePool, poolIDForConfig(m)),
		poolScopeBlockKey(ScopeModel, m.ModelID),
	)
}

// isScopeBlocked reports whether any of the given scoped keys is under a
// live block. Callers must hold Resolver.mu.
func (r *Resolver) isScopeBlocked(now time.Time, keys ...string) bool {
	for _, key := range keys {
		if key == "" {
			continue
		}
		if until, ok := r.endpointBlocks[key]; ok && now.Before(until) {
			return true
		}
	}
	return false
}

// isScopedBlock is the per-candidate resolve-path gate: a model is
// skipped when its account (providerID), its declared pool, or its own
// modelID carries a live scoped block. The legacy host|credential check
// stays in isEndpointBlocked. Callers must hold Resolver.mu.
func (r *Resolver) isScopedBlock(health *AliasHealth, m *ModelConfig) bool {
	if m == nil {
		return false
	}
	return r.isScopeBlocked(r.clock(),
		poolScopeBlockKey(ScopeAccount, m.ProviderID),
		poolScopeBlockKey(ScopePool, poolIDForConfig(m)),
		poolScopeBlockKey(ScopeModel, m.ModelID),
	)
}

// hasScopeBlocks cheap-gates the rotation scan: true when ANY scoped
// (non-legacy) key holds a live block. Legacy host|credential keys are
// not consulted here — isEndpointBlocked owns them. Callers must hold
// Resolver.mu.
func (r *Resolver) hasScopeBlocks() bool {
	now := r.clock()
	for key, until := range r.endpointBlocks {
		if !now.Before(until) {
			continue
		}
		if _, _, ok := splitScopeBlockKey(key); ok {
			return true
		}
	}
	return false
}

// splitScopeBlockKey is the inverse of poolScopeBlockKey: it reports
// whether a block-map key is a scoped key (not a legacy host|credential
// key) and returns its scope/target.
func splitScopeBlockKey(key string) (FailureScope, string, bool) {
	before, after, ok := strings.Cut(key, "\x00")
	if !ok {
		return "", "", false
	}
	return FailureScope(before), after, true
}

// allBlockedSentinel picks the all-blocked error by scope: when every
// candidate's ONLY live block is its POOL key, the DISTINCT
// ErrAllPoolsBlocked is returned (leaf 06 T6); the D10 endpoint family
// stands otherwise. Quota has already returned above, so the quota
// sentinel cannot be owed here. Callers must hold Resolver.mu.
func (r *Resolver) allBlockedSentinel(alias *AliasEntry, health *AliasHealth) error {
	now := r.clock()
	for _, candidate := range alias.Models {
		if !r.isEndpointBlocked(health, candidate) {
			return ErrAllEndpointsBlocked
		}
		legacy := r.endpointBlocks[EndpointKey(candidate)]
		if legacy.IsZero() || now.Before(legacy) {
			return ErrAllEndpointsBlocked
		}
		// Legacy key expired; only scoped keys can be blocking this
		// candidate. Account- or model-scope blocks report through the
		// endpoint family (same horizon family); a pool block owns the
		// distinct pool sentinel.
		for _, key := range []string{
			poolScopeBlockKey(ScopeAccount, candidate.ProviderID),
			poolScopeBlockKey(ScopePool, poolIDForConfig(candidate)),
			poolScopeBlockKey(ScopeModel, candidate.ModelID),
		} {
			if until, ok := r.endpointBlocks[key]; ok && now.Before(until) {
				if scope, _, _ := splitScopeBlockKey(key); scope == ScopePool {
					return ErrAllPoolsBlocked
				}
				return ErrAllEndpointsBlocked
			}
		}
	}
	return ErrAllEndpointsBlocked
}

// poolScopeBlockKey builds the (scope, target) block-memory key. The NUL
// separator cannot collide with the legacy `host|credential` key shape
// (URL hosts cannot carry NUL).
func poolScopeBlockKey(scope FailureScope, target string) string {
	if target == "" {
		return ""
	}
	return string(scope) + "\x00" + target
}

// poolIDForConfig resolves a model's declared pool at read time. v1 keeps
// ONE pool per provider (master Q4); the ModelDef.Pool field is reserved
// for a future two-providers-one-pool config, so the declared value, when
// present, must already be mirrored onto the serving ModelConfig (same
// construction seam as every other mapped field). Empty = pool-less: the
// opt-in gate — a pool-phrase 429 stays model-scoped for this model.
func poolIDForConfig(m *ModelConfig) string {
	return m.Pool
}

// sweepExpiredEndpointBlocks lazily deletes EXPIRED endpoint-block entries
// to bound map growth, mirroring RecordAliasSuccess's quota-block sweep.
// Callers must hold Resolver.mu.
func (r *Resolver) sweepExpiredEndpointBlocks() {
	now := r.clock()
	for key, blockedUntil := range r.endpointBlocks {
		if now.After(blockedUntil) {
			delete(r.endpointBlocks, key)
		}
	}
}

// clock returns the injected time source (SHARED-CONVENTIONS §5); nil
// field means the wall clock.
func (r *Resolver) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// BlockQuotaEntry records a quota block for a provider/model pair.
func (r *Resolver) BlockQuotaEntry(aliasName, providerID, modelID string, unblockAt time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	health := r.getOrCreateHealth(aliasName)
	health.entryBlocks[quotaEntryKey(providerID, modelID)] = unblockAt
}

// BlockQuotaCredential records a quota block for a credential key.
func (r *Resolver) BlockQuotaCredential(aliasName, credentialKey string, unblockAt time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	health := r.getOrCreateHealth(aliasName)
	health.credentialBlock[credentialKey] = unblockAt
}

// ClearQuotaBlocks clears all quota blocks for an alias.
func (r *Resolver) ClearQuotaBlocks(aliasName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	health := r.getOrCreateHealth(aliasName)
	health.entryBlocks = make(map[string]time.Time)
	health.credentialBlock = make(map[string]time.Time)
}

// QuotaBlockedUntil returns the earliest unblock time for a credential key across all aliases.
func (r *Resolver) QuotaBlockedUntil(credentialKey string) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()

	earliest := time.Time{}
	for _, health := range r.health {
		if blockedUntil, ok := health.credentialBlock[credentialKey]; ok {
			if earliest.IsZero() || blockedUntil.Before(earliest) {
				earliest = blockedUntil
			}
		}
	}
	return earliest
}

// ActiveQuotaBlocks returns all active quota block statuses.
func (r *Resolver) ActiveQuotaBlocks() []QuotaBlockStatus {
	r.mu.Lock()
	defer r.mu.Unlock()

	var blocks []QuotaBlockStatus
	for aliasName, health := range r.health {
		for entryKey, blockedUntil := range health.entryBlocks {
			if time.Now().Before(blockedUntil) {
				parts := strings.SplitN(entryKey, "|", 2)
				if len(parts) == 2 {
					blocks = append(blocks, QuotaBlockStatus{
						AliasName:  aliasName,
						ProviderID: parts[0],
						ModelID:    parts[1],
						ResetAt:    blockedUntil,
						Remaining:  time.Until(blockedUntil),
					})
				}
			}
		}
		for credKey, blockedUntil := range health.credentialBlock {
			if time.Now().Before(blockedUntil) {
				blocks = append(blocks, QuotaBlockStatus{
					AliasName:     aliasName,
					CredentialKey: credKey,
					ResetAt:       blockedUntil,
					Remaining:     time.Until(blockedUntil),
				})
			}
		}
	}
	return blocks
}
