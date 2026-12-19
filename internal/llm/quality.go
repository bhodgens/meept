package llm

// Quality dimension (Contract C2, sovereign-router-parity leaf 01).
//
// Governing rule inherited from the Sovereign Router design: "leaderboards
// nominate, our own probes score." Quality scores come from MEASUREMENT
// only — the config records provenance (quality_source /
// quality_verified_at) — never from vendor documentation. The shipped
// config/models.json5 seeds NO model (plan Q1 ruling): an absent quality
// block unmarshals to the zero Quality, and every selection path that
// consults this dimension falls back to its pre-leaf pure-cost order
// byte-identically. The feature is opt-in by construction.

import (
	"log/slog"
	"math"
	"sync"
)

// UnratedPolicy decides how a model with an all-zero Quality block
// ("unrated": never measured) participates in selection when a
// difficulty-derived quality floor actually binds (floor > 0). Finding K:
// zero Quality previously passed silently, so complexity-aware routing
// fell through to plain cost/health ordering on exactly the turns the
// floor exists to police.
//
// Config surface: llm.unrated_policy (review-hardening tree, leaf 11).
// The default is UnratedPolicyWarn: behavior is byte-identical to the
// pre-leaf outcome (the unrated model serves), with one slog.Info per
// model — the silent degradation becomes an observed one, never a new
// gate. floor and exclude are opt-in and only bind on quality-critical
// lanes (floor > 0); no policy ever hard-fails selection (the exclude
// last-resort rule below).
type UnratedPolicy int

const (
	// UnratedPolicyWarn serves an unrated model on a floored lane and
	// logs once per model. Zero-value default.
	UnratedPolicyWarn UnratedPolicy = iota
	// UnratedPolicyFloor treats an unrated model as the lowest quality
	// tier: it cannot satisfy a difficulty-derived QualityFloorFor bar
	// above zero (it is skipped, like a measured model scoring below
	// the floor).
	UnratedPolicyFloor
	// UnratedPolicyExclude drops unrated models from candidate sets —
	// UNLESS dropping them would starve the request: when every
	// remaining candidate is unrated, the first one serves with a warn
	// (never a hard-fail; selection must always land somewhere).
	UnratedPolicyExclude
)

// ParseUnratedPolicy maps a config string to the enum. Unknown or empty
// values fall back to the warn default (never a fail-closed surprise for
// a typo); the bool is false when the input was non-empty and unrecognized
// so callers can warn about the typo.
func ParseUnratedPolicy(s string) (UnratedPolicy, bool) {
	switch s {
	case "", "warn":
		return UnratedPolicyWarn, true
	case "floor":
		return UnratedPolicyFloor, true
	case "exclude":
		return UnratedPolicyExclude, true
	default:
		return UnratedPolicyWarn, false
	}
}

// String renders the policy back to its config vocabulary.
func (p UnratedPolicy) String() string {
	switch p {
	case UnratedPolicyFloor:
		return "floor"
	case UnratedPolicyExclude:
		return "exclude"
	default:
		return "warn"
	}
}

// IsUnrated reports whether a model is unrated for routing purposes: a
// nil model counts as unrated (no measured block can exist), otherwise it
// is exactly Quality.IsZero — the "dimension not measured" state
// (quality.go IsZero doc).
func IsUnrated(m *ModelConfig) bool {
	return m == nil || m.Quality.IsZero()
}

// UnratedPasses is the frozen gate semantic (G-RTS F9, leaf 11): may a
// model of this quality participate on a lane whose difficulty-derived
// floor is floor?
//
//	rated model (any non-zero Quality) -> always true: this policy
//	    governs UNRATED models only; sub-floor measured scores are the
//	    qualityFilter's own business (position 2, verbatim unchanged).
//	floor <= 0 (unclassified difficulty / non-quality class) -> always
//	    true: the lane is not quality-critical, the dimension is inert
//	    (C2 inertness rule survives the feature).
//	unrated + floor > 0:
//	    warn    -> true  (today's outcome pinned: serve, logged once)
//	    floor   -> false (cannot satisfy a non-zero bar)
//	    exclude -> false (dropped; the last-resort rule lives at the
//	              call site, not in this predicate)
func UnratedPasses(policy UnratedPolicy, q Quality, floor int) bool {
	if floor <= 0 || !q.IsZero() {
		return true
	}
	return policy == UnratedPolicyWarn
}

// unratedFloorFor resolves the bar an unrated model faces in one
// FilterCtx. The chain's Capability is the authoritative class (the
// qualityFilter already gates on it); when the caller supplied no
// capability — the live alias paths carry none — the policy must not
// silently skip the check on every class, so the floor is taken at its
// WORST across the five measured classes (max floor). Difficulty 0 or a
// known capability outside the five classes yields 0 = inert, exactly
// like QualityFloorFor itself.
func unratedFloorFor(fc *FilterCtx) int {
	if fc == nil || fc.Difficulty <= 0 {
		return 0
	}
	if fc.Capability != "" {
		return QualityFloorFor(fc.Difficulty, fc.Capability)
	}
	f := 0
	for _, class := range []QualityClass{QualityChat, QualityCode, QualityReasoning, QualityTooling, QualityLongContext} {
		if v := QualityFloorFor(fc.Difficulty, string(class)); v > f {
			f = v
		}
	}
	return f
}

// unratedWarnOnce dedups the warn policy's "unrated model serving a
// quality-critical turn" Info to once per model for the lifetime of the
// process. sync.Map rather than a mutex-guarded map: runSelectionFilters
// runs both WITH (alias path) and WITHOUT (skill path) r.mu held, so any
// lock this touched would self-deadlock one side (posture.go lesson); the
// key space is the configured model set, so it is naturally bounded.
// Package-level (like stickySessionEndpointCap-style shared conventions):
// a process serves one logical fleet; a second Resolver must not mint a
// fresh silence.
var unratedWarnOnce sync.Map // key: providerID+"\x00"+ModelID

func warnUnratedServing(m *ModelConfig, policy UnratedPolicy, floor int) {
	if m == nil || policy != UnratedPolicyWarn || floor <= 0 {
		return
	}
	key := m.ProviderID + "\x00" + m.ModelID
	if _, loaded := unratedWarnOnce.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	slog.Info("unrated model serving a quality-critical turn (llm.unrated_policy=warn; set floor or exclude to gate it)",
		"provider", m.ProviderID,
		"model", m.ModelID,
		"quality_floor", floor,
	)
}

// warnUnratedLastResort is the exclude/floor starvation guard's log: the
// policy would have dropped this unrated model but the candidate set
// would be empty without it, so it serves with a warning — the leaf-11
// rule "exclude ... UNLESS it is the only viable option (then serve +
// warn, never hard-fail selection)".
func warnUnratedLastResort(m *ModelConfig, policy UnratedPolicy, floor int) {
	if m == nil {
		return
	}
	slog.Warn("unrated model served as last resort despite llm.unrated_policy gating (never starving a request)",
		"provider", m.ProviderID,
		"model", m.ModelID,
		"unrated_policy", policy.String(),
		"quality_floor", floor,
	)
}

// QualityClass names one measured quality dimension. The five classes are
// the frozen C2 vocabulary and match the Sovereign Router registry's
// quality shape.
type QualityClass string

const (
	QualityChat        QualityClass = "chat"
	QualityCode        QualityClass = "code"
	QualityReasoning   QualityClass = "reasoning"
	QualityTooling     QualityClass = "tooling"
	QualityLongContext QualityClass = "long-context"
)

// Quality carries the five measured scores (0-5), one per class. The JSON
// tags are the config surface inside a models.json5 per-model "quality"
// block; the zero value is the shipped default (no model declares quality,
// so the dimension is inert).
type Quality struct {
	Chat        int `json:"chat"`
	Code        int `json:"code"`
	Reasoning   int `json:"reasoning"`
	Tooling     int `json:"tooling"`
	LongContext int `json:"long-context"`
}

// QualityFor returns the measured score for class. Unknown class -> 0
// (an unmeasured or unrecognized class can never pass a non-zero floor).
func (q Quality) QualityFor(c QualityClass) int {
	switch c {
	case QualityChat:
		return q.Chat
	case QualityCode:
		return q.Code
	case QualityReasoning:
		return q.Reasoning
	case QualityTooling:
		return q.Tooling
	case QualityLongContext:
		return q.LongContext
	default:
		return 0
	}
}

// IsZero reports whether no class carries a score. Every selection path
// treats an all-zero Quality as "dimension not measured": the floor never
// binds and the comparator's quality term vanishes (flag-off
// byte-identical, Contract C2 inertness rule).
func (q Quality) IsZero() bool {
	return q == Quality{}
}

// QualityFloorFor maps a classified difficulty (1..5) to the minimum
// acceptable score for a capability. FROZEN table (master Contract C2,
// quoted verbatim — do not paraphrase):
//
//	difficulty <= 0  -> 0      // unclassified: feature inert
//	difficulty 1..2  -> 1
//	difficulty 3     -> 2
//	difficulty 4     -> 3
//	difficulty 5     -> 4
//	capability not in the five classes -> 0
func QualityFloorFor(difficulty int, capability string) int {
	if _, ok := qualityClassForCapability(capability); !ok {
		return 0
	}
	switch {
	case difficulty <= 0:
		return 0
	case difficulty <= 2:
		return 1
	case difficulty == 3:
		return 2
	case difficulty == 4:
		return 3
	default:
		return 4
	}
}

// qualityClassForCapability maps a capability string to its quality class.
// Only the exact five class names map; everything else ("completion",
// "tool_use", "vision", …) has no measured dimension. Unexported: the
// vocabulary is frozen and later leaves (02/05/09) consume it through the
// chain, not by re-deriving it.
func qualityClassForCapability(capability string) (QualityClass, bool) {
	switch QualityClass(capability) {
	case QualityChat, QualityCode, QualityReasoning, QualityTooling, QualityLongContext:
		return QualityClass(capability), true
	default:
		return "", false
	}
}

// firstQualityClass returns the first capability in caps that maps to a
// quality class, or "" when none does (floor 0 = inert).
func firstQualityClass(caps []string) QualityClass {
	for _, c := range caps {
		if class, ok := qualityClassForCapability(c); ok {
			return class
		}
	}
	return ""
}

// costEpsilon bounds float cost equality (repo pitfall 26: never compare
// float64 with bare !=). Costs are human-authored $/M decimals; only
// float-representation noise lives inside the band.
const costEpsilon = 1e-9

// byCostThenQuality is THE shared selection comparator (frozen contract,
// gateway.py:746-759 shape): estimated turn cost ascending, then higher
// quality first, then lower latency first. FindCheapest and the
// ResolveForSkill escalation sort both call it — no duplicated sort logic.
//
// Cost is the per-turn estimate EstInput*in + EstOutput*out (the
// gateway.py:746 estimate_cost shape), NOT TotalCost() — TotalCost is a
// $/M-token rate whose plain comparison would rank a local zero-$ model
// over a cheap paid one even when the paid model's per-turn cost is
// lower, and would leave the quality term unreachable whenever rate sums
// differ (T2's cheap rate 2 vs dear rate 10). A zero estimate (no caller
// estimate available) ranks as free: quality then breaks the tie, which
// is the measured-scores-beat-unknown-cost posture the plan pins.
//
// latency is 0 for every model in v1: ModelConfig has no per-model latency
// field yet, and leaf 01 must not invent a latency config key. The
// registry.json latency_p50_ms column of the Sovereign Router registry is
// the named future source; until it lands the third term compares 0 == 0
// and never orders. With all-zero quality the quality term vanishes and
// the order reduces to the legacy TotalCost() ascending order (exact
// cost ties were already unordered under sort.Slice).
func byCostThenQuality(a, b *ModelConfig, class QualityClass, estIn, estOut int) bool {
	ca := turnCostEstimate(a, estIn, estOut)
	cb := turnCostEstimate(b, estIn, estOut)
	if math.Abs(ca-cb) > costEpsilon {
		return ca < cb
	}
	// No caller estimate (estIn/estOut both 0): the per-turn estimate is
	// 0 for every model and carries no ordering information, so fall back
	// to the $/M rate sum — the exact pre-leaf TotalCost() order — before
	// consulting quality. This keeps live-priced configurations
	// (SetPricingSyncer) ordering by price when quality is tied, and an
	// unmeasured set ordering exactly as before the leaf.
	if estIn == 0 && estOut == 0 {
		ta, tb := a.TotalCost(), b.TotalCost()
		if math.Abs(ta-tb) > costEpsilon {
			return ta < tb
		}
	}
	qa, qb := a.Quality.QualityFor(class), b.Quality.QualityFor(class)
	if qa != qb {
		return qa > qb // higher quality first
	}
	// Latency tiebreak: 0 == 0 for every model in v1 — never reorders.
	return false
}

// turnCostEstimate prices one estimated turn: per-million rates applied to
// the estimated token counts (gateway.py estimate_cost without the cached
// term — meept's ModelConfig has no cached-input rate in v1).
func turnCostEstimate(m *ModelConfig, estIn, estOut int) float64 {
	return (float64(estIn)*m.CostPerMillionInput + float64(estOut)*m.CostPerMillionOutput) / 1_000_000.0
}
