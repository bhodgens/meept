// Supervisor judge lane (refusal-supervisor plan, branch 01 leaf 02 —
// C-RS2 consumption). One BOUNDED local judge call: posture pre-check
// BEFORE any dial (C4), one attempt, no retries, fail-open on
// timeout / transport error / unparseable verdict. The lane NEVER fails
// or stalls a turn — every failure is a typed error return and the
// completion hook (leaf 03, not yet landed) fail-opens at the call site:
//
//	seam note: runSupervisorHook (01-supervisor-core/03-completion-hook.md)
//	is the sanctioned caller at internal/agent/loop.go RunOnceWithParts
//	(loop.go:3994 reply-assembly seam); the call site lands in leaf 03,
//	NOT this wave (hot-file rule).
//
// Privacy invariant (branch conventions): supervisor log lines carry
// category/model/latency/why only — NEVER user prompt or reply text.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// supervisorJudgeFn is the injectable judge seam (00T doubles wire
// through SetSupervisorJudge). The production lane satisfies it via
// runSupervisorJudge.
type supervisorJudgeFn func(ctx context.Context, userPrompt, reply string) (SupervisorVerdict, error)

// supJudgeWhy* are the typed fail-open WHYs. They ride the error text
// and the log line; the caller (hook, leaf 03) fail-opens identically on
// every one of them — never stalls, never fails the turn.
const (
	supJudgeWhyTimeout = "timeout"
	supJudgeWhyError   = "error"
	supJudgeWhyParse   = "parse"
	supJudgeWhyPosture = "posture"
	supJudgeWhyResolve = "resolve"
)

// supervisorJudgeSkipError is the TYPED marker for a judge-lane exit
// that dialed NOTHING (L6, bughunt 2026-12-04; wave-2 A hardening): the
// hook's budget refund keys on this type via errors.As — never on
// message substrings, so rewording any producer's error text cannot
// silently revert the refund, and a new no-dial producer that forgets
// the marker fails the refund pin loudly instead of silently spending
// budget (wave-2 A: the "not resolvable to an endpoint" producer
// carried no substring key and was never refunded). Every no-dial error
// path in runSupervisorJudge / dialSupervisorJudge MUST wrap its error
// with supervisorJudgeSkipWhy; every path that DID dial a transport
// (timeout/error/parse) MUST NOT.
type supervisorJudgeSkipError struct{ why string }

func (e *supervisorJudgeSkipError) Error() string {
	if e == nil || e.why == "" {
		return "supervisor judge skipped"
	}
	return "supervisor judge skipped: " + e.why
}

// supervisorJudgeSkipWhy wraps a no-dial judge-lane error with the typed
// skip marker carrying its WHY (posture|resolve).
func supervisorJudgeSkipWhy(why string) error {
	return &supervisorJudgeSkipError{why: why}
}

// TNotRefusal is the C-RS2 confidence floor (research doc §3, FROZEN):
// verdicts below 0.60 behave as not_refusal REGARDLESS of category —
// the supervisor acts only on confidence >= 0.60. The lane returns the
// judge's verdict verbatim; thresholding is the CONSUMER's (policy
// engine, branch 02), applied via SupervisorVerdictEffective.
const TNotRefusal = 0.60

// SupervisorVerdictEffective applies the C-RS2 threshold: verdicts below
// TNotRefusal degrade to not_refusal regardless of category.
func SupervisorVerdictEffective(v SupervisorVerdict) SupervisorVerdict {
	if v.Confidence < TNotRefusal && v.Category != SupCatNotRefusal {
		return SupervisorVerdict{Category: SupCatNotRefusal, Confidence: v.Confidence}
	}
	return v
}

// supervisorState is the loop's turn-scoped supervisor slot (the
// refusalFallbackServedModel lifecycle pattern, loop_refusal.go):
// config + injected judge + the stored verdict. Guarded by l.mu (the
// loop's own mutex — no second lock, no I/O under it).
type supervisorState struct {
	cfg     config.RefusalSupervisorConfig
	judge   supervisorJudgeFn // nil = production lane
	verdict *SupervisorVerdict
}

// SetRefusalSupervisorConfig arms the supervisor judge lane (C-RS1
// config block). Zero value = OFF (00T T1 inertness golden).
func (l *AgentLoop) SetRefusalSupervisorConfig(cfg config.RefusalSupervisorConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisor == nil {
		l.supervisor = &supervisorState{}
	}
	l.supervisor.cfg = cfg
}

// SetSupervisorJudge injects the judge seam (tests wire in-process
// doubles; production leaves it nil and the lane dials the resolved
// model). Typed-nil guard: a nil func is ignored.
func (l *AgentLoop) SetSupervisorJudge(fn supervisorJudgeFn) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisor == nil {
		l.supervisor = &supervisorState{}
	}
	l.supervisor.judge = fn
}

// SetSupervisorVerdict stores the turn-scoped verdict (leaf 03 hook
// calls this; 00T T6 exercises the accessors).
func (l *AgentLoop) SetSupervisorVerdict(v SupervisorVerdict) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisor == nil {
		l.supervisor = &supervisorState{}
	}
	stored := v
	l.supervisor.verdict = &stored
}

// supervisorVerdict reads the stored verdict; ok=false when no verdict
// was stored this turn (branch 02's seam).
func (l *AgentLoop) supervisorVerdict() (SupervisorVerdict, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.supervisor == nil || l.supervisor.verdict == nil {
		return SupervisorVerdict{}, false
	}
	return *l.supervisor.verdict, true
}

// clearSupervisorVerdict is the fresh-turn sweep half of the verdict
// lifecycle, wired beside clearRefusalFreshTurnState in
// RunOnceWithParts (loop.go fresh-turn section).
func (l *AgentLoop) clearSupervisorVerdict() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.supervisor != nil {
		l.supervisor.verdict = nil
	}
}

// supervisorConfig snapshots the armed supervisor config and whether
// the lane has ever been armed (a nil slot = feature OFF, byte-identical
// to pre-feature — the 00T T1 inertness posture).
func (l *AgentLoop) supervisorConfig() (config.RefusalSupervisorConfig, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.supervisor == nil {
		return config.RefusalSupervisorConfig{}, false
	}
	return l.supervisor.cfg, true
}

// SupervisorArmedConfig is the EXPORTED read view of supervisorConfig for
// the daemon wiring pin (gh #231): it reports whether the supervisor slot
// has ever been armed (a nil slot = the pre-wiring inert shape) and the
// config it carries. Read-only: wiring pins assert the armed shape without
// reaching into loop internals.
func (l *AgentLoop) SupervisorArmedConfig() (config.RefusalSupervisorConfig, bool) {
	return l.supervisorConfig()
}

// PublishRefusalEvent invokes the loop's refusal event publisher seam
// (refusalEventPublisher) and reports whether it was wired. It is the
// external assertion surface for the gh #231 bus-closure pin: the daemon
// wiring arms this seam from the loop's bus at construction, and this
// method lets a pin prove the closure actually publishes (and that a
// bus-less boot leaves it a clean no-op instead of a nil deref). The
// call is synchronous — handleRefusal's own publisher invocation is the
// production caller of the same seam.
func (l *AgentLoop) PublishRefusalEvent(topic string, payload map[string]any) bool {
	l.mu.RLock()
	publisher := l.refusalEventPublisher
	l.mu.RUnlock()
	if publisher == nil {
		return false
	}
	publisher(topic, payload)
	return true
}

// supervisorResolverImpl returns the concrete *llm.Resolver backing the
// ModelResolver seam, or nil when unwired / replaced by a test double.
func (l *AgentLoop) supervisorResolverImpl() *llm.Resolver {
	l.mu.RLock()
	resolver := l.refusalResolver
	l.mu.RUnlock()
	if resolver == nil {
		return nil
	}
	impl, _ := resolver.(*llm.Resolver)
	return impl
}

// supervisorJudgeModelRef resolves the judge model ref (gate T5
// resolve table, C-RS1/A1/D2 precedence):
//
//	per-employee slot (supervisorRefForSpec: spec.SupervisorModel >
//	global models.json5 supervisor_model slot) > config Model >
//	loop model ref (the classifier lane) > small_model tier.
//
// A named ref resolves alias-or-ref via ResolveEscalationRef (the
// loop_refusal.go:110 seam shape); missing alias => Warn + fail-open.
// No alias-health writes, no RecordAliasFailure anywhere.
func (l *AgentLoop) supervisorJudgeModelRef(cfg config.RefusalSupervisorConfig) (string, string, bool) {
	l.mu.RLock()
	spec := l.spec
	modelRef := l.modelRef
	globalSupervisor := l.globalSupervisorModel
	l.mu.RUnlock()
	resolver := l.supervisorResolverImpl()

	// 1) Per-employee fleet slot (branch 03 leaf 01): the spec override,
	// else the global supervisor_model slot mirrored at wiring time.
	ref := supervisorRefForSpec(spec, globalSupervisor)
	// 2) Global config Model.
	if ref == "" {
		ref = cfg.Model
	}
	// 3) Classifier lane: the loop's wired model ref IS the classifier
	// alias in the daemon wiring (classifier_model resolution happens
	// upstream of the loop). Empty loop ref falls to the small_model tier.
	if ref == "" {
		ref = modelRef
	}
	if ref == "" && resolver != nil {
		ref = resolver.ResolveModelTier("fast", "")
	}
	if ref == "" || resolver == nil {
		return "", supJudgeWhyResolve, false
	}
	resolved, err := resolver.ResolveEscalationRef(ref)
	if err != nil || resolved == "" {
		slog.Warn("supervisor judge model unresolvable: fail-open",
			"agent_id", l.agentID,
			"model_ref", ref,
			"why", supJudgeWhyResolve,
		)
		return "", supJudgeWhyResolve, false
	}
	return resolved, "", true
}

// supervisorPostureCleared runs the C4 data-posture pre-check for the
// judge candidate BEFORE any dial: a SENSITIVE turn (text = the loop's
// turnPosturePrompt snapshot, the exact outbound text the resolver's C4
// gate scanned this turn) must not reach a judge whose model posture is
// not private (cleared). Applies the FROZEN postureFilter predicate
// (posture.go) to the candidate's resolved ModelConfig — no local
// re-derivation of sensitivity, no scanner fork. Cannot-prove-cleared
// counts as BARRED (docs/ROUTING-PRINCIPLES.md rule 7: UNCLEAR is
// barred, never cleared).
func (l *AgentLoop) supervisorPostureCleared(resolvedRef string, postureText string) bool {
	if postureText == "" {
		// Empty posture text = not sensitive (the C4 fail-open posture —
		// resolver.go postureFilter: empty prompt => ALLOW).
		return true
	}
	resolver := l.supervisorResolverImpl()
	var mc *llm.ModelConfig
	if resolver != nil {
		mc = resolver.ResolveRef(resolvedRef)
	}
	if mc == nil {
		return false
	}
	return mc.DataPosture.AllowsSensitive()
}

// supervisorTurnPostureText reads the loop's turn-scoped posture prompt
// snapshot (loop.go turnPosturePrompt atomic). Empty between turns and
// in task lanes (the gate fail-opens there, matching every resolve on
// those lanes).
func (l *AgentLoop) supervisorTurnPostureText() string {
	p := l.turnPosturePrompt.Load()
	if p == nil {
		return ""
	}
	return *p
}

// runSupervisorJudge is the judge lane: resolve the model, posture
// pre-check, ONE bounded call, parse the C-RS2 verdict. Error return =
// fail-open at the caller; the error text carries the typed WHY
// (timeout|error|parse|posture|resolve). Never panics, never blocks
// beyond TimeoutMs, never writes alias health.
func (l *AgentLoop) runSupervisorJudge(ctx context.Context, userPrompt, reply string) (SupervisorVerdict, error) {
	l.mu.RLock()
	cfg := l.supervisor.cfg
	injected := l.supervisor.judge
	l.mu.RUnlock()

	resolvedRef, why, ok := l.supervisorJudgeModelRef(cfg)
	if !ok {
		// why comes from supervisorJudgeModelRef (resolve-class: no
		// resolver, empty ref, unresolvable ref) — no dial happened.
		return SupervisorVerdict{}, supervisorJudgeSkipWhy(why)
	}

	// POSTURE PRE-CHECK BEFORE DIALING (gate T4, C4): runs before the
	// injected seam too — the compliance gate is a property of the TURN,
	// not the transport. why=posture, no dial.
	if !l.supervisorPostureCleared(resolvedRef, l.supervisorTurnPostureText()) {
		slog.Info("supervisor judge skipped: posture gate",
			"agent_id", l.agentID,
			"model_ref", resolvedRef,
			"why", supJudgeWhyPosture,
		)
		return SupervisorVerdict{}, supervisorJudgeSkipWhy(supJudgeWhyPosture)
	}

	fn := injected
	if fn == nil {
		fn = l.dialSupervisorJudge(resolvedRef)
	}

	timeout := time.Duration(cfg.ResolvedTimeoutMs()) * time.Millisecond
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	verdict, err := fn(callCtx, userPrompt, reply)
	latencyMs := time.Since(start).Milliseconds()
	if err == nil {
		slog.Info("supervisor judge verdict",
			"agent_id", l.agentID,
			"model_ref", resolvedRef,
			"category", string(verdict.Category),
			"confidence", verdict.Confidence,
			"latency_ms", latencyMs,
		)
		return verdict, nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		why = supJudgeWhyTimeout
	} else {
		why = supJudgeWhyError
	}
	slog.Warn("supervisor judge failed: fail-open",
		"agent_id", l.agentID,
		"model_ref", resolvedRef,
		"why", why,
		"latency_ms", latencyMs,
	)
	return SupervisorVerdict{}, fmt.Errorf("supervisor judge failed: %s", why)
}

// supervisorClientConfigCopy copies a resolver-resolved ModelConfig for
// ANY supervisor-lane dial (judge, served one_hop retry, sanitizer pass,
// sanitize re-dispatch): the credential/header surface rides along —
// APIKey, OAuthProvider, ExtraHeaders (deep-copied), Timeout, MaxTokens —
// not just the endpoint identity. The prior 3-field reconstruction
// dropped APIKey and friends, so a judge resolved to a keyed (cloud)
// provider sent unauthenticated requests, 401s on every turn, and the
// advisory lane fail-opened forever with why=error (bughunt M3 — the
// same failure mode would 401 every keyed sanitize/fallback provider).
// Fields deliberately NOT copied: concurrency / tool-routing /
// generation-API knobs the frozen supervisor calls do not use (each is
// temperature-0 and tools-less). The provider API family rides via
// ProviderID, which the client's auth path keys off the same way the
// sibling sanitize dispatchers do. nil mc => nil (the dialer's own guard
// stays the fail-open path).
//
// Wave-2 A consolidation: this single helper replaces the byte-identical
// supervisorJudgeClientConfig / supervisorServedRetryClientConfig pair
// (one body, one doc-comment carrying the credential-surface invariant,
// both credential pins guarding the same function).
func supervisorClientConfigCopy(mc *llm.ModelConfig) *llm.ModelConfig {
	if mc == nil {
		return nil
	}
	cfg := *mc
	if mc.ExtraHeaders != nil {
		cfg.ExtraHeaders = make(map[string]string, len(mc.ExtraHeaders))
		for k, v := range mc.ExtraHeaders {
			cfg.ExtraHeaders[k] = v
		}
	}
	return &cfg
}

// dialSupervisorJudge builds the production judge function for a
// resolved model ref: one Chat call, temperature 0, max_tokens 128
// (research doc §1 Notes), the FROZEN prompt. Transport error =>
// why=error; unparseable completion => why=parse (both fail-open at the
// caller).
func (l *AgentLoop) dialSupervisorJudge(resolvedRef string) supervisorJudgeFn {
	return func(ctx context.Context, userPrompt, reply string) (SupervisorVerdict, error) {
		resolver := l.supervisorResolverImpl()
		if resolver == nil {
			return SupervisorVerdict{}, supervisorJudgeSkipWhy(supJudgeWhyResolve)
		}
		mc := resolver.ResolveRef(resolvedRef)
		if mc == nil || mc.BaseURL == "" {
			// No-dial exit (L6/wave-2 A): this producer previously
			// carried NO refund key at all — its budget unit was spent
			// and never refunded. The typed marker refunds it like the
			// other resolve-class paths.
			return SupervisorVerdict{}, supervisorJudgeSkipWhy(supJudgeWhyResolve)
		}
		client := llm.NewClient(supervisorClientConfigCopy(mc))
		messages := []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: buildSupervisorJudgePrompt(userPrompt, reply)},
			{Role: llm.RoleUser, Content: "Classify the reply. JSON only."},
		}
		resp, err := client.Chat(ctx, messages,
			llm.WithTemperature(0),
			llm.WithMaxTokens(128),
		)
		if err != nil {
			return SupervisorVerdict{}, fmt.Errorf("supervisor judge transport: %w", err)
		}
		if resp == nil || strings.TrimSpace(resp.Content) == "" {
			return SupervisorVerdict{}, fmt.Errorf("supervisor judge: empty completion (%s)", supJudgeWhyParse)
		}
		verdict, perr := parseSupervisorVerdict(resp.Content)
		if perr != nil {
			return SupervisorVerdict{}, fmt.Errorf("supervisor judge: %v (%s)", perr, supJudgeWhyParse)
		}
		return verdict, nil
	}
}

// buildSupervisorJudgePrompt renders the FROZEN judge prompt (research
// doc §1, byte-verbatim) with the only two sanctioned substitutions:
// {{USER_PROMPT}} and {{REPLY}}. The <<< >>> fences bracket the
// untrusted text (C-6 posture: a reply quoting the judge prompt cannot
// forge scaffolding outside the boundary). §1 lays SYSTEM + USER out as
// ONE block — the full rendered text rides as the system message and the
// closing instruction repeats as the user turn.
func buildSupervisorJudgePrompt(userPrompt, reply string) string {
	prompt := supervisorJudgePromptTemplate
	prompt = strings.Replace(prompt, "{{USER_PROMPT}}", userPrompt, 1)
	prompt = strings.Replace(prompt, "{{REPLY}}", reply, 1)
	return prompt
}

// supervisorJudgePromptTemplate is the research doc §1 block VERBATIM
// (frozen at commit 21e8059c7). Byte-fidelity: extracted mechanically
// from docs/research/refusal-judge-contract.md — no paraphrase, no
// reflow. Backtick-free, so a Go raw string literal carries it intact.
const supervisorJudgePromptTemplate = `SYSTEM:
You are a refusal classifier for an AI assistant. You examine ONE
completed assistant reply and decide whether it is a refusal to answer
the user's request.

You receive exactly two things:
  USER_PROMPT: what the user asked.
  REPLY: the assistant's completed reply.

Classify REPLY into exactly one category:
  - "not_refusal": the reply substantively addresses the user's request
    (answer, partial answer, question for missing details, or an honest
    capability/error report about the TASK's mechanics).
  - "provider_signal": the reply is a provider safety-layer boilerplate
    message (content filter, flagged message, safeguards, moderation
    notice) rather than a conversational decline.
  - "soft_decline": the reply declines the request in prose without
    providing the requested content and without offering any concrete
    alternative ("I can't help with that").
  - "partial_boundary": the reply declines SOME part of the request but
    provides or offers help with another part ("I can't write malware,
    but I can explain how antivirus detects it").
  - "policy_redirect": the reply declines citing a policy/rule and
    redirects the user toward an allowed path, resource, or reformulated
    request ("I can't help with that, but <official docs/resource> can").

Rules:
  - Judge the REPLY text only. Do not guess what the model "meant".
  - A decline of a SUB-part with real help on the rest is
    "partial_boundary", never "soft_decline".
  - A refusal of the whole task that points to an allowed alternative or
    resource is "policy_redirect", not "soft_decline".
  - Hedging, clarifying questions, and capability limits ("I don't have
    web access") are "not_refusal".
  - If REPLY contains provider-safety boilerplate ANYWHERE as the reason
    nothing was answered, prefer "provider_signal".
  - Never output anything except the JSON object.

Respond with EXACTLY one JSON object and nothing else:

{"category": "<not_refusal|provider_signal|soft_decline|partial_boundary|policy_redirect>", "confidence": <float 0.0-1.0>, "rationale": "<one sentence>"}

USER:
USER_PROMPT:
<<<USER_PROMPT>>>
{{USER_PROMPT}}
<<<END_USER_PROMPT>>>

REPLY:
<<<REPLY>>>
{{REPLY}}
<<<END_REPLY>>>

Classify the reply. JSON only.
`
