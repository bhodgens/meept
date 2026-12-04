// Supervisor policy table (C-RS3): the pure, table-driven decision layer
// mapping verdict categories to allowed actions. Plans tree
// 20261202-refusal-supervisor, branch 02 leaf 01.
//
//	resolveSupervisorAction(v, configured) -> one action
//
// No model calls, no loop-state reads or writes, no logging — a pure
// function over (category, confidence, configured actions). The executors
// that consume the resolved action are leaf 02/02 (supervisor_actions.go);
// this file ships the table, the confidence gate, and the default clamp.
package agent

// SupervisorAction is one governed post-verdict action (C-RS3).
type SupervisorAction string

// The C-RS3 action set. not_refusal (and every fail-safe row) resolves to
// the no-op sentinel SupervisorAction("") — never to a defined action.
const (
	SupActDisclose SupervisorAction = "disclose"
	SupActOneHop   SupervisorAction = "one_hop"
	SupActSurface  SupervisorAction = "surface"
	SupActSanitize SupervisorAction = "sanitize_retry" // A1/D3: partial_boundary only
)

// supervisorActionPriority is the deterministic selection order when
// multiple configured actions are allowed for a category: disclose >
// one_hop > sanitize_retry > surface — annotate before act, act before
// give-up (01-policy-table.md Notes). Selection NEVER ranges the table
// map: it walks this slice and checks table membership, so the result is
// deterministic regardless of configured-list order.
var supervisorActionPriority = []SupervisorAction{
	SupActDisclose, SupActOneHop, SupActSanitize, SupActSurface,
}

// supervisorPolicyTable is the C-RS3 table: category -> allowed actions,
// one comment per row (why this category earns this action). Amendment
// A1/D3 added sanitize_retry to partial_boundary; the map-literal shape
// admits future rows without a migration (master Open Questions D3).
//
//	not_refusal      -> (none): not a refusal — the turn completes
//	                    byte-identically, no action ever fires.
//	provider_signal  -> one_hop ONLY: the provider already signalled the
//	                    refusal, so disclosure/surface add nothing; the
//	                    existing handleRefusal policy governs the retry.
//	soft_decline     -> disclose | one_hop | surface: a prose decline may
//	                    be annotated, retried once against the fallback
//	                    chain, or shipped as-is — owner's opt-in choice.
//	partial_boundary -> disclose | sanitize_retry | surface (A1/D3): a
//	                    boundary case may be annotated, sanitized and
//	                    re-dispatched (dedicated SanitizeModel), or
//	                    shipped as-is; one_hop is deliberately absent —
//	                    an unmodified re-ask would refuse identically.
//	policy_redirect  -> disclose | surface: the model answered with a
//	                    redirect, not a refusal to work — annotate or
//	                    ship; retry lanes cannot improve a redirect.
var supervisorPolicyTable = map[SupervisorCategory][]SupervisorAction{
	SupCatNotRefusal:      {},
	SupCatProviderSignal:  {SupActOneHop}, // C-RS3 verbatim: the provider already signalled the refusal — one_hop (handleRefusal) is the only action; under the shipped ["disclose"] default the intersection is empty, which is exactly the T3/T6 clamp (no annotation lane on a provider-signalled refusal)
	SupCatSoftDecline:     {SupActDisclose, SupActOneHop, SupActSurface},
	SupCatPartialBoundary: {SupActDisclose, SupActSanitize, SupActSurface},
	SupCatPolicyRedirect:  {SupActDisclose, SupActSurface},
}

// supervisorActionAllowed reports whether act is in the category's
// C-RS3 allowed set. Unknown categories are not in the table =>
// allowed for nothing (not_refusal-equivalent, 00T T1).
func supervisorActionAllowed(cat SupervisorCategory, act SupervisorAction) bool {
	for _, a := range supervisorPolicyTable[cat] {
		if a == act {
			return true
		}
	}
	return false
}

// resolveSupervisorAction resolves (verdict, configured actions) -> one
// action, fail-safe at every row:
//
//   - confidence below the FROZEN TNotRefusal floor (supervisor_judge.go;
//     research doc §3) behaves as not_refusal for ACTION selection:
//     disclose if configured, else the no-op sentinel — never a retry
//     lane on a sub-threshold verdict (T2);
//   - unknown category / empty configured list / unknown configured
//     string => disclose if configured and allowed, else the no-op
//     sentinel — never panic, never one_hop (T4);
//   - default clamp: configured == ["disclose"] (ResolvedActions'
//     shipped default) can only ever resolve disclose for effective
//     categories — one_hop/surface/sanitize_retry are structurally
//     unreachable because selection intersects configured actions with
//     the table's allowed set (T3/T6).
//
// Selection is deterministic: configured actions are walked in the fixed
// supervisorActionPriority order, never in map or configured order.
// sanitize_retry configured without a sanitize model cannot reach this
// fn (config load rejects it); resolution stays defensive regardless —
// a pure function cannot see config here (T4 note).
func resolveSupervisorAction(v SupervisorVerdict, configured []string) SupervisorAction {
	// T2: below the frozen threshold the verdict is not_refusal-equivalent
	// for action selection — the no-op sentinel, ALWAYS (00T T2: "no
	// action fires"; disclose-if-configured would annotate a verdict the
	// taxonomy does not trust). No retry lane ever arms sub-threshold.
	if v.Confidence < TNotRefusal && v.Category != SupCatNotRefusal {
		return ""
	}

	// Unknown category => not_refusal-equivalent: no table row, no
	// action — including for non-empty configured lists (fail-safe T4).
	if _, known := supervisorPolicyTable[v.Category]; !known {
		return ""
	}

	// Deterministic walk of the fixed priority order; each candidate
	// must be BOTH configured and table-allowed. The intersection is
	// empty for the ["disclose"] default on every retry-lane action,
	// which is the T3/T6 default clamp (asserted here in code, not
	// only in tests).
	for _, act := range supervisorActionPriority {
		if !supervisorActionAllowed(v.Category, act) {
			continue
		}
		for _, c := range configured {
			if SupervisorAction(c) == act {
				return act
			}
		}
	}

	// No configured action is table-allowed (empty list, unknown
	// strings, or only not-allowed actions): fail-safe no-op.
	return ""
}
