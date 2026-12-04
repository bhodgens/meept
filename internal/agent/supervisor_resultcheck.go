// Advisory post-verification result-check (refusal-supervisor plan,
// branch 03 leaf 03 — R5/D4, amendment A1: advisory-BESIDE the frozen
// verification chain, never IN it).
//
// Ordering contract (00T T5/A5): this hook runs AFTER the FROZEN
// output-filter chain completes a step — result → claims-vs-evidence →
// filters → validation → ReviewStep → adversarial verification
// (docs/workflows/output-filters.md). The adversarial chain's
// completion site is emitAdversarialVerdict
// (internal/agent/verification_hook.go); by the time the loop's
// reply-assembly seam reaches this check's call site (loop.go, AFTER
// the runSupervisorHook seam, which itself closes the frozen chain's
// reply path), every step verdict the verification pipeline was going
// to publish has been published. The check never JOINs that chain:
// log-only, no gating, no retries, no step-state mutation — a forced
// divergence verdict changes NOTHING downstream.
//
// Budget (leaf T2): 1 call/step — STRUCTURAL, not counter-based. The
// single loop.go call site executes exactly once per completed turn,
// so a second call per step is impossible by construction, and the
// zero-state-delta guarantee holds without any mutable budget state.
// The check's budget is INDEPENDENT of the reply judge's per-turn D1
// budget: it consumes no retry counters, bumps no epoch, and mutates
// no filter/validation retry accounting — the D4 advisory-beside
// posture in code shape (the gate greps this file for the banned
// mutator symbols; none may appear, in code or comments).
//
// Fail-open: every judge failure (timeout|error|parse|posture|resolve)
// emits ONE advisory log line carrying the typed why and returns the
// reply BYTE-IDENTICAL. No second attempt. The turn always continues.
//
// PROMPT DERIVATION (leaf 03 Notes — recorded decision): the
// result-check prompt is NOT a frozen research-doc section. The check
// consumes the §1 judge-prompt SKELETON through the shared bounded
// judge lane (runSupervisorJudge dials buildSupervisorJudgePrompt, the
// §1 verbatim template with the <<< >>> untrusted-text fences) and
// applies the result-vs-claims reading at the MAPPING site
// (supervisorResultCheckDivergence) rather than in bespoke prompt
// text. No prompt was invented here; the bespoke-prompt question
// (research-doc addendum vs follow-up leaf) is filed as a discovered
// issue for the orchestrator to arbitrate.
//
// Privacy invariant (branch conventions): every advisory line carries
// divergence/category/latency/why only — NEVER user prompt or reply
// text, and never judge completion text.
package agent

import (
	"context"
	"strings"
	"time"
)

// supervisorResultCheckDivergence maps the (thresholded) judge verdict
// category onto the advisory divergence flag. The checked step has
// ALREADY passed the frozen verification chain when this hook fires,
// so the claims side is "verified": a reply the judge still reads as
// any refusal shape (provider_signal / soft_decline / partial_boundary
// / policy_redirect) DIVERGES from the verified claim; not_refusal
// agrees with it. Pure function over the C-RS2 category set — the
// result-vs-claims substitution point of the §1 skeleton (see the
// file-header PROMPT DERIVATION note).
func supervisorResultCheckDivergence(v SupervisorVerdict) bool {
	return v.Category != SupCatNotRefusal
}

// supResultCheckWhy classifies a judge-lane error into the typed WHY
// vocabulary the lane already uses (supJudgeWhy*). The lane embeds the
// typed why in its error text; this reads it back out WITHOUT logging
// the error verbatim (an unparseable-verdict error can quote judge
// completion text — never shipped to a log line).
func supResultCheckWhy(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	for _, w := range []string{
		supJudgeWhyTimeout,
		supJudgeWhyParse,
		supJudgeWhyPosture,
		supJudgeWhyResolve,
	} {
		if strings.Contains(s, w) {
			return w
		}
	}
	return supJudgeWhyError
}

// runSupervisorResultCheck is the advisory result-check entry. The
// STEP-SCOPE decision lives at the loop.go call site (the caller gates
// on the step-job trace stamp); invoked directly — as the gate and any
// future in-process caller do — the check fires per the contract: ONE
// judge call, ONE advisory line, reply byte-identical. Guards, each a
// cheap early exit so the feature-off path adds near-zero work:
//
//  1. Enabled (C-RS1; nil slot = OFF, byte-identical)
//  2. non-empty reply
//
// On pass: ONE judge call through the shared bounded lane (its own
// posture pre-check, timeout, parse — fail-open posture identical to
// the reply judge), then ONE advisory log line with the divergence
// flag (mapped from the THRESHOLDED verdict category per
// supervisorResultCheckDivergence), the category, and the call
// latency. The reply returns byte-identical on EVERY path — success,
// fail-open, feature-off. Never a retry, never step-state mutation,
// never a filter-chain verdict.
func (l *AgentLoop) runSupervisorResultCheck(ctx context.Context, userPrompt, reply string) string {
	cfg, armed := l.supervisorConfig()
	if !armed || !cfg.Enabled {
		return reply
	}
	// STEP-SCOPE note: the decision of WHICH turns run the check lives
	// at the loop.go call site (the step-job trace stamp gate). This
	// method itself fires whenever invoked with the feature enabled —
	// the gate and future in-process callers rely on that.
	if strings.TrimSpace(reply) == "" {
		return reply
	}
	start := time.Now()
	verdict, judgeErr := l.runSupervisorJudge(ctx, userPrompt, reply)
	latencyMs := time.Since(start).Milliseconds()
	if judgeErr != nil {
		// Fail-open (leaf T2): ONE advisory line with the typed why,
		// no second attempt, turn continues, reply byte-identical.
		// The judge lane already logged its own bounded WHY line via
		// the lane's slog sink.
		l.logger.Info("supervisor result-check skipped: fail-open",
			"agent_id", l.agentID,
			"why", supResultCheckWhy(judgeErr),
			"divergence", false,
			"category", "",
			"latency_ms", latencyMs,
		)
		return reply
	}
	effective := SupervisorVerdictEffective(verdict)
	l.logger.Info("supervisor result-check",
		"agent_id", l.agentID,
		"divergence", supervisorResultCheckDivergence(effective),
		"category", string(effective.Category),
		"latency_ms", latencyMs,
	)
	return reply
}
