package llm

// MaskingPolicyConfig is contract C4 (plan 20261202-context-engineering,
// master.md "Break-even masking policy"): the pure economics half of digest
// masking. It carries no behavior of its own beyond Decide.
//
// Defaults do NOT live here — the zero-value config is inert-by-value and
// Decide reads whatever the struct carries. The CONFIG LAYER (leaf 03-02
// wiring) applies the defaults when mapping from internal/config:
//
//	KeepRecent            8      (K — how many recent turns stay unmasked)
//	CadenceMultiplier     2      (K' = multiplier*K — mask at t mod K' == 0)
//	CachePriceRatio       0.1    (c — cached-input price as a fraction of full)
//	BreakEven             true
//	MinSavingsFloorTokens 20000  (existing minSavings, context_compactor.go:817)
type MaskingPolicyConfig struct {
	Enabled               bool
	KeepRecent            int     // K, default 8
	CadenceMultiplier     int     // K' = multiplier*K, default 2 (mask at t mod K' == 0)
	CachePriceRatio       float64 // c, default 0.1
	BreakEven             bool    // default true
	MinSavingsFloorTokens int     // default 20000
}

// MaskDecision is the consumer-visible answer of Decide. Reason strings are
// frozen (logs/metrics key on them): "break_even_ok", "break_even_fail",
// "floor", "disabled". "cadence" is emitted by WIRING (leaf 03-02), never by
// Decide — cadence is a scheduling answer, not an economics answer.
type MaskDecision struct {
	ShouldMask bool
	Reason     string // "break_even_ok" | "break_even_fail" | "floor" | "disabled"
}

// Decide answers the ECONOMICS of masking the next candidate block. It is a
// pure function: no I/O, no clock, no randomness, no map iteration, and it
// returns a small struct by value (allocation-free). Cadence gating
// (t mod K' == 0) is applied by the caller, not here.
//
// Inputs: tokensRemoved is B (the tokens the mask would drop), suffixTokens
// is S (tokens after the first masked message — the cache prefix the mask
// would invalidate), remainingCalls is R (calls left in the budget window).
//
// Rule (Context-Has-a-Price Eq. 2): mask iff
//
//	R*c*B > (1-c)*S   AND   B >= MinSavingsFloorTokens
//
// The left side is the cached re-read cost paid R more times when masking
// shifts B tokens behind the suffix; the right side is the one-time cost of
// re-processing the invalidated suffix S at full price. Comparison carries a
// 1e-9 epsilon; equality (and near-equality within epsilon) is a FAIL — the
// mask must strictly beat the status quo.
//
// Decision order (frozen, mirrors the frozen Reason set):
//  1. !Enabled                -> {"false", "disabled"}
//  2. B < MinSavingsFloor     -> {"false", "floor"}     (savings too small to matter)
//  3. BreakEven && !(rule)    -> {"false", "break_even_fail"}
//  4. otherwise               -> {"true",  "break_even_ok"}
//     (BreakEven=false skips step 3; the mask still needs the floor.)
//
// OPERATING-POINT NOTE (by design, pinned in TestMaskingPolicyDecide):
// masked tokens B are always a SUBSET of the suffix S (masked blocks are
// OLDER than the cut), so B <= S always. At the default c=0.1 with R<=9 the
// rule R*c*B > (1-c)*S can NEVER hold (it needs B > 2.25*S, and at R=1 it
// needs B > 32.3*S — impossible). Break-even masking therefore fires only on
// expensive-cache or long-remaining endpoints (c >= 0.2 with R >= 8) or when
// BreakEven=false. Scenarios that assert a mask event must override
// cache_price_ratio or set break_even=false in the scenario row.
func (c *MaskingPolicyConfig) Decide(tokensRemoved, suffixTokens, remainingCalls int) MaskDecision {
	if !c.Enabled {
		return MaskDecision{ShouldMask: false, Reason: "disabled"}
	}
	if tokensRemoved < c.MinSavingsFloorTokens {
		return MaskDecision{ShouldMask: false, Reason: "floor"}
	}
	if c.BreakEven {
		const eps = 1e-9
		lhs := float64(remainingCalls) * c.CachePriceRatio * float64(tokensRemoved)
		rhs := (1 - c.CachePriceRatio) * float64(suffixTokens)
		if lhs-rhs <= eps {
			return MaskDecision{ShouldMask: false, Reason: "break_even_fail"}
		}
	}
	return MaskDecision{ShouldMask: true, Reason: "break_even_ok"}
}
