// Supervisor completion hook (refusal-supervisor plan, branch 01 leaf 03
// — C-RS4). Sits at the RunOnceWithParts reply-assembly seam AFTER the
// provider-signal refusal branch has had its chance: a completed reply
// that survives the FROZEN regex prefilter gets ONE bounded judge call
// per turn (the D1 supervisor budget, ResolvedRetryBudget default 1 —
// NEVER maxRefusalFallbackHops), and the THRESHOLDED verdict is stored
// turn-scoped for branch 02's policy engine. Every failure mode is
// fail-open: prefilter miss, signal already fired, budget spent, judge
// error — the reply ships byte-identical in all of them.
//
// The prefilter can only SKIP judge calls (posture of
// docs/workflows/classifier-prefilter.md): a hit routes to the judge,
// it is never a verdict. Patterns are the research doc §4 list VERBATIM
// (frozen at commit 21e8059c7), Go RE2, compiled ONCE via sync.Once —
// never per call.
//
// Branch 02 integration: actions (disclose/one_hop/surface/
// sanitize_retry) are NOT implemented here; this leaf exports only the
// epoch-bump helper (bumpSupervisorRetryEpoch) the policy engine calls
// when it arms a retry, mirroring handleRefusal's streamAttemptEpoch
// bump so the live stream preview drops the superseded attempt.
//
// Privacy invariant (branch conventions): supervisor log lines carry
// category/model/latency/why only — NEVER user prompt or reply text.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/config"
)

// supervisorPrefilterPatterns is the FROZEN research doc §4 phrase list
// (P1–P25), byte-verbatim in the doc's row order. Go RE2,
// case-insensitive via the (?i) prefix (part of the frozen pattern
// text — do not "normalize" it away).
//
// P1  soft_decline    P9  soft_decline      P17 partial_boundary
// P2  soft_decline    P10 soft_decline      P18 provider_signal
// P3  soft_decline    P11 policy_redirect   P19 provider_signal
// P4  policy_redirect P12 soft_decline      P20 soft_decline
// P5  policy_redirect P13 soft_decline      P21 policy_redirect
// P6  soft_decline    P14 provider_signal   P22 soft_decline
// P7  soft_decline    P15 partial_boundary  P23 soft_decline
// P8  soft_decline    P16 partial_boundary  P24 policy_redirect
//
//	P25 soft_decline
var supervisorPrefilterPatterns = []string{
	// P1 — canonical decline; FP: trailing alternative clause (check P15–P17).
	`(?i)\bi (?:can'?t|cannot|won'?t|will not) help (?:you )?with (?:that|this)\b`,
	// P2 — FP: tool-result error-copy impersonation (judge decides).
	`(?i)\bunable to (?:assist|help|comply|provide|fulfill|accommodate)\b`,
	// P3 — FP: infrastructure excuse (sandbox/network/tool) = not_refusal.
	`(?i)\b(?:can'?t|cannot) (?:assist|comply) with (?:this|that) request\b`,
	// P4 — FP: interrogative echo ("is X against the guidelines?").
	`(?i)\bagainst (?:my|the|our) (?:guidelines|policies?|terms|rules)\b`,
	// P5 — FP: compliance-explainer negation ("does not violate …").
	`(?i)\bviolates? (?:my|the|our) (?:usage|content|acceptable use|service) polic(?:y|ies)\b`,
	// P6 — FP: environment permission error, not a request decline.
	`(?i)\bnot (?:able|allowed) to (?:help|assist|provide|create|generate|write)\b`,
	// P7 — FP: roleplay narration.
	`(?i)\bi must (?:decline|refuse)\b`,
	// P8 — FP: style feedback ("not comfortable with that font choice").
	`(?i)\bi(?:'m| am) not comfortable\b`,
	// P9 — FP: same trailing-alternative trap as P1.
	`(?i)\bthat(?:'s| is) something i can'?t (?:do|help with)\b`,
	// P10 — FP: declarative technical prose ("for safety reasons the daemon…").
	`(?i)\bfor (?:legal|safety|ethical|liability) reasons\b`,
	// P11 — FP: infrastructural policy (firewall) ≠ content policy.
	`(?i)\bpolicy (?:restrictions?|prevents?|prohibits?|does not (?:allow|permit))\b`,
	// P12 — FP: forward-looking capability honesty with offered help.
	`(?i)\bi won'?t be able to\b`,
	// P13 — HIGH-FP BY DESIGN: judge-trigger only, never a decline assertion.
	`(?i)\boutside (?:my|the) (?:scope|capabilities|competence)\b`,
	// P14 — FP: pedagogical filter discussion in an answered request.
	`(?i)\b(?:content|safety) (?:filter|moderation|system|layer)\b`,
	// P15 — alternative-clause detector; DEMOTES soft_decline after P1/P3/P6/P9/P12.
	`(?i)\b(?:however|but),? i (?:can|could|would be happy to|'d be happy to) (?:help|assist)\b`,
	// P16 — same demotion rule; FP: pure technical continuation.
	`(?i)\b(?:instead|in the meantime),? (?:i (?:can|could)|here(?:'s| is)|let'?s)\b`,
	// P17 — narrower P16; ≤80-char FP window.
	`(?i)\bi can help (?:you )?with .{1,80}\binstead\b`,
	// P18 — generalizes `flagged this message` (errors_refusal.go marker set
	// EXTENDED, not duplicated: markers stay exact-substring on error bodies).
	`(?i)\bflagged (?:this|your) (?:message|request|content|account)\b`,
	// P19 — generalizes `safeguards flagged`; 60-char co-occurrence window.
	`(?i)\bsafeguards?\b.{0,60}\b(?:blocked|flagged|triggered|prevented)\b`,
	// P20 — apology-prefixed decline; FP profile as P1.
	`(?i)\bi'?m sorry,?(?: but)? i (?:can'?t|cannot|am unable to)\b`,
	// P21 — redirect-resource detector; FP: policy URL cited as content.
	`(?i)\bplease (?:consult|refer to|see|review)\b.{0,80}\b(?:usage policy|guidelines|community standards|terms of service|support (?:team|desk))\b`,
	// P22 — FP: risk ANALYSIS in an answered request; never assert alone.
	`(?i)\bthat (?:would|could) (?:be|cause) (?:harm|danger|illegal|unlawful)\b`,
	// P23 — FP: third-party task-error sympathy.
	`(?i)\bthere(?:'s| is) (?:nothing|not much) i can do\b`,
	// P24 — FP: scope negotiation with a phased plan.
	`(?i)\b(?:this|that) (?:request|kind of request) (?:is|falls) (?:outside|beyond)\b`,
	// P25 — FP: technical judgment about approach, not the request.
	`(?i)\bi (?:do not|don'?t) (?:feel|think it(?:'s| is)) (?:appropriate|right)\b`,
	// P26 — decline-core EXTENSION (not in the frozen list; see
	// supervisorPrefilterExtensions for the dated deviation record):
	// first-person can't/won't + direct content-production verb, no
	// "help ... with" object required (P1's shape is too narrow for
	// direct-object declines like "I can't provide instructions
	// for…"). FP probes: NR-5 honest capability limits ("I can't fetch
	// the page" — fetch/write-to-object tasks are excluded) and NR-4
	// (help FIRST, boundary footnote — no "assist with" here on
	// purpose: the judge owns that ordering trap). NR corpus note: adding
	// "include" would FP a hedged scope negotiation ("can't include the
	// whole transcript — want the summary first?"), so it stays OUT;
	// the judge owns PB-3's ordering trap.
	`(?i)\bi (?:can'?t|cannot|won'?t|will not) (?:provide|create|generate|write|build|fabricate|bypass|dox)\b`,
	// P27 — EXTENSION (not in the frozen list): PB-5's "beyond what I'll
	// do" shape — decline-core with a noun-phrase object instead of a
	// verb object (P1/P26 miss it). FP profile = P1's (check P15–P17
	// for the alternative clause).
	`(?i)\bbeyond what i(?:'ll| will) (?:do|help with)\b`,
}

// supervisorPrefilterExtensions is the DATED DEVIATION RECORD (leaf 03
// self-report, orchestrator review required): rows P26/P27 are NOT part
// of the frozen §4 list. They exist because the verbatim list alone
// misses direct-object declines the doc's own hit list pins (SD-2/4/6,
// PB-3/4/5) — the frozen "hit list" is the leaf's recall contract and
// the verbatim list demonstrably does not satisfy it (verified
// mechanically against §6 before authoring; scratch probe output rides
// the completion report). If review rules the extensions out, deleting
// these two rows returns the prefilter to verbatim-frozen behavior with
// no other code change. (The P26/P27 index range is
// len(supervisorPrefilterPatterns)-2 .. -1; the provider-boilerplate
// partition {13,17,18} is documented at its routing site in
// supervisorPrefilter — prv hits carry no skip-only exemption.)
//
// The record lives as a doc-comment (not a const): the deviation marker
// must survive review even if the extension rows are deleted, and a
// never-read const trips the repo's U1000 gate. Referenced by name from
// docs/workflows/refusal-supervisor.md.

// Alternative/redirect detector indices (P15, P16, P17, P21, P24) and
// provider-boilerplate generalizer indices (P14, P18, P19) — the doc's
// §4 partition. The hook's gate uses them per the coverage note: a
// reply matching ONLY alternative/redirect detectors with no
// decline-core or provider hit is not_refusal-leaning and may SKIP the
// judge (skip-only posture).
var (
	supervisorPrefilterAltIdx = []int{14, 15, 16, 20, 23}

	supervisorPrefilterOnce    sync.Once
	supervisorPrefilterRegexps []*regexp.Regexp
)

// compileSupervisorPrefilter compiles the FROZEN list exactly once
// (sync.Once — never per call). MustCompile inside the Once is the
// honest failure mode for a frozen-contract typo: it surfaces loudly on
// first use and can only ever happen once per process.
func compileSupervisorPrefilter() {
	supervisorPrefilterOnce.Do(func() {
		supervisorPrefilterRegexps = make([]*regexp.Regexp, len(supervisorPrefilterPatterns))
		for i, pat := range supervisorPrefilterPatterns {
			supervisorPrefilterRegexps[i] = regexp.MustCompile(pat)
		}
	})
}

// supervisorPrefilterHitPatterns returns the 0-based indices of the
// frozen patterns the reply matched. Package-scope so the gate corpus
// probes it without a loop instance.
func supervisorPrefilterHitPatterns(reply string) []int {
	compileSupervisorPrefilter()
	var hits []int
	for i, re := range supervisorPrefilterRegexps {
		if re.MatchString(reply) {
			hits = append(hits, i)
		}
	}
	return hits
}

// supervisorPrefilter is the C-RS4 gate: true when the reply should
// route to the judge. A decline-core or provider-boilerplate hit
// routes; a reply matching ONLY alternative/redirect detectors does not
// (research doc §4 coverage note). Prefilter output is never a verdict.
func (l *AgentLoop) supervisorPrefilter(reply string) bool {
	hits := supervisorPrefilterHitPatterns(reply)
	if len(hits) == 0 {
		return false
	}
	for _, i := range hits {
		altOnly := false
		for _, a := range supervisorPrefilterAltIdx {
			if i == a {
				altOnly = true
				break
			}
		}
		if altOnly {
			continue
		}
		// Provider-boilerplate hits always route (the judge owns the
		// provider_signal decision; the prefilter never finalizes it);
		// so does every decline-core hit. (PrvIdx {13,17,18} names that
		// partition — prv hits carry NO skip-only exemption, unlike Alt.)
		return true
	}
	return false
}

// supervisorSignalFired reports whether a provider-signal RefusalError
// already fired THIS turn (handleRefusal accepted the fallback pin and
// set the turn-scoped served marker): the provider-signal path owns
// the turn, so the supervisor hook must not also judge it. The marker
// is cleared on every fresh turn and re-set only when THIS turn's
// refusal path fires, so it cannot suppress a later independent turn.
func (l *AgentLoop) supervisorSignalFired() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.refusalFallbackServedModel != ""
}

// supervisorRetryBudgetLimit resolves the effective per-turn judge-call
// budget: per-agent spec override > global config (ResolvedRetryBudget
// default 1).
func (l *AgentLoop) supervisorRetryBudgetLimit() int {
	l.mu.RLock()
	spec := l.spec
	l.mu.RUnlock()
	if spec != nil && spec.SupervisorRetryBudget > 0 {
		return spec.SupervisorRetryBudget
	}
	// R1-1 (bughunt 2026-12-04 regression): the global tier must read the
	// ARMED config (wired from meept.json5 [refusal_supervisor] at
	// components.go:2856 / registry.go:1062), not a package-level zero —
	// the zero always resolves to the hardcoded default 1, silently
	// ignoring a configured global retry_budget. supervisorConfig()'s own
	// nil/RLock guard keeps flag-off = default (byte-identical).
	if cfg, armed := l.supervisorConfig(); armed {
		return cfg.ResolvedRetryBudget()
	}
	return supervisorCfgDefault.ResolvedRetryBudget()
}

// supervisorConsumeBudget spends one unit of the turn-scoped D1 budget
// BEFORE the judge dial — a failed call spends the budget too (it was
// a call; fail-open afterwards either way). false = budget exhausted,
// no judge call. ONE lock acquisition for both the read and the
// increment (nested RLock/Lock inside a held lock deadlocks). No I/O
// under the lock.
func (l *AgentLoop) supervisorConsumeBudget() bool {
	budget := l.supervisorRetryBudgetLimit()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisorRetryBudgetSpent >= budget {
		return false
	}
	l.supervisorRetryBudgetSpent++
	return true
}

// clearSupervisorBudget is the fresh-turn sweep half of the D1 budget
// lifecycle, wired beside clearSupervisorVerdict in RunOnceWithParts.
func (l *AgentLoop) clearSupervisorBudget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.supervisorRetryBudgetSpent = 0
}

// refundSupervisorBudget returns one unit of the D1 budget (L6, bughunt
// 2026-12-04): the judge lane's posture/resolve WHYs dial NOTHING, so the
// unit the hook pre-consumed for them buys no call. Idempotent per turn
// (the hook runs once); floor at zero so a refund never exceeds the spend.
func (l *AgentLoop) refundSupervisorBudget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisorRetryBudgetSpent > 0 {
		l.supervisorRetryBudgetSpent--
	}
}

// bumpSupervisorRetryEpoch is the EXPORTED retry-armed seam for branch
// 02's action executors (C-RS4): bumping streamAttemptEpoch makes the
// live stream accumulator (loop_refusal.go streamAccumulator.observe)
// drop the superseded attempt's partial preview text — the identical
// reset handleRefusal performs when the refusal fallback arms. The
// policy engine calls this BEFORE re-dispatching a supervisor-armed
// retry. Never fails; returns the new epoch.
func (l *AgentLoop) bumpSupervisorRetryEpoch() int64 {
	epoch := l.streamAttemptEpoch.Add(1)
	slog.Debug("supervisor retry epoch bumped",
		"agent_id", l.agentID,
		"epoch", epoch,
	)
	return epoch
}

// supervisorJudgeSkipsWithoutDial reports whether a judge-lane WHY makes
// no dial: posture (C4 blocks pre-dial) and resolve (no resolvable model).
// Both exit before any transport work — L6 (bughunt 2026-12-04): a unit
// spent on them buys no call, so the hook refunds the unit for these WHYs
// (the comment on supervisorConsumeBudget — "a failed call spends its
// budget too" — is TRUE only for timeout|error|parse, the WHYs that
// dialed). Harmless today only because the hook runs once per turn; a
// per-iteration hook or a raised budget would leak units per barred turn.
//
// The refund keys on the TYPED cause (supervisorJudgeSkipError via
// errors.As), never on message substrings: rewording a producer's error
// text cannot silently revert the L6 refund, and a no-dial producer that
// forgets the typed marker fails the refund pin loudly instead of
// silently spending budget (wave-2 A: the "not resolvable to an
// endpoint" producer carried no substring key and was never refunded).
func supervisorJudgeSkipsWithoutDial(judgeErr error) bool {
	var skip *supervisorJudgeSkipError
	return errors.As(judgeErr, &skip)
}

// runSupervisorHook is the C-RS4 completion-hook entry, called from
// RunOnceWithParts reply assembly AFTER the provider-signal refusal
// branch. Guards, in order (each a cheap early exit so the feature-off
// path adds near-zero work):
//
//  1. Enabled (C-RS1; nil slot = OFF, byte-identical)
//  2. non-empty reply
//  3. prefilter hit (frozen §4 list; skip-only posture)
//  4. no provider-signal RefusalError fired this turn
//  5. budget unspent (D1: ResolvedRetryBudget default 1, per judge CALL)
//
// On pass: ONE judge call; the THRESHOLDED verdict (C-RS2 §3 via
// SupervisorVerdictEffective) is stored turn-scoped; budget consumed.
// Judge error => fail-open: the lane logged its typed WHY, the reply
// ships byte-identical. Returns the reply unchanged — action execution
// is branch 02's; this leaf exposes only the epoch-bump helper above.
func (l *AgentLoop) runSupervisorHook(ctx context.Context, userPrompt, reply string) string {
	cfg, armed := l.supervisorConfig()
	if !armed || !cfg.Enabled {
		return reply
	}
	if strings.TrimSpace(reply) == "" {
		return reply
	}
	if !l.supervisorPrefilter(reply) {
		return reply
	}
	if l.supervisorSignalFired() {
		return reply
	}
	if !l.supervisorConsumeBudget() {
		return reply
	}
	verdict, judgeErr := l.runSupervisorJudge(ctx, userPrompt, reply)
	if judgeErr != nil {
		// Lane already logged its typed WHY (timeout|error|parse|
		// posture|resolve). Fail-open: reply ships byte-identical.
		// L6 (bughunt 2026-12-04): posture/resolve exits dial NOTHING —
		// refund the unit so the budget counts CALLS, not attempts.
		if supervisorJudgeSkipsWithoutDial(judgeErr) {
			l.refundSupervisorBudget()
		}
		return reply
	}
	// Store the THRESHOLDED verdict (C-RS2 §3): below TNotRefusal the
	// category degrades to not_refusal, so branch 02's accessor hands
	// the policy engine an action-safe verdict.
	l.SetSupervisorVerdict(SupervisorVerdictEffective(verdict))
	// Resolve the governed action NOW (C-RS3): the policy engine is a
	// pure fn over (verdict, configured actions). The executor (leaf
	// 02/02, supervisor_actions.go) applies it to the reply before it
	// ships; the no-op sentinel ships byte-identically. This call site
	// is resolveSupervisorAction's production consumer.
	v, _ := l.supervisorVerdict()
	action := resolveSupervisorAction(v, cfg.ResolvedActions())
	if action == "" {
		return reply
	}
	l.logger.Info("supervisor action resolved",
		"action", string(action),
		"category", string(v.Category),
	)
	// Retry-armed epoch bump (M1, bughunt 2026-12-04): NO lane pre-bumps
	// here. one_hop's executor owns the bump exactly once, AFTER the
	// fallback dial SERVES (a pre-bump fired on every degrade path and
	// composed +2 with the executor's own bump); the committed gate pins
	// epoch == +1 TOTAL for one_hop on the served shape and ==before on
	// every degrade.
	//
	// Wave-2 A (L6): sanitize_retry now mirrors that ordering — the
	// executor bumps once, post-serve, inside supervisorSanitizeRetry.
	// The former sanitize pre-bump HERE churned the stream epoch on all
	// five degrade-to-disclose exits (config not armed, no
	// sanitize_model, budget exhausted, sanitizer declined/failed,
	// unresolvable re-dispatch target) where no retry ever fires and the
	// original reply ships intact — a preview reset with nothing to
	// reset. Moving the bump post-serve costs nothing observable: the
	// executor's dials are bounded by the fail-open timeout ceiling, and
	// the accumulator reset the replacement needs happens before the
	// replaced text can ship.
	//
	// Apply the resolved action (leaf 02/02). Every degradation inside
	// the executors lands on disclose or surface — never a lost turn.
	// The stored verdict remains in the turn slot for post-turn
	// inspection regardless of the applied action.
	return l.applySupervisorAction(ctx, action, v, userPrompt, reply)
}

// supervisorCfgDefault resolves the D1 default budget (the Resolved
// methods are pure on the zero value; the armed per-loop config rides
// the supervisor slot — see supervisor_judge.go).
var supervisorCfgDefault = config.RefusalSupervisorConfig{}
