// Supervisor action executors (refusal-supervisor plan, branch 02 leaf 02
// — C-RS5 + Amendment A1/D3). Consumes the C-RS3 policy resolution
// (supervisor_policy.go, resolveSupervisorAction) and APPLIES the
// resolved action at the branch-01 hook return path
// (supervisor_hook.go, runSupervisorHook).
//
//	fallbackSupervisorSuffix is the C-RS5 disclosure suffix — CODE-appended,
//	never model-generated.
//	one_hop        DELEGATES to the EXISTING handleRefusal policy
//	               (loop_refusal.go): no second hop budget, no second epoch
//	               bump (handleRefusal owns both; the hook pre-bumps the
//	               stream epoch when a retry-shaped action is configured).
//	sanitize_retry Dials the DEDICATED SanitizeModel (never the judge or
//	               serving model), then re-dispatches the SANITIZED work per
//	               SanitizeTarget. Consumes the supervisor retry budget (D1).
//
// Every failure mode is fail-open and lands on disclose or surface — never
// a lost turn. Degradations log a Warn naming the degraded-from action.
//
// Privacy invariant (branch conventions): supervisor log lines carry
// category/model/action/why only — NEVER user prompt or reply text.
package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// fallbackSupervisorSuffix is the C-RS5 disclosure shape. Applied by the
// disclose executor (and by every fail-open degrade), code-appended only.
const fallbackSupervisorSuffix = "\n\n[supervisor: %s]"

// supervisorDisclosure returns the C-RS5 reply suffix for a category.
func supervisorDisclosure(cat SupervisorCategory) string {
	return fmt.Sprintf(fallbackSupervisorSuffix, string(cat))
}

// applySupervisorAction applies ONE resolved C-RS3 action to the completed
// reply and returns the (possibly modified) reply. The no-op sentinel (""
// — not_refusal / unknown category / fail-safe) ships the reply
// byte-identically. Frozen gate signature: the committed
// supervisor_policy_gate_test.go calls it with exactly this shape.
//
//   - disclose:        reply + "\n\n[supervisor: <category>]" (idempotent)
//   - one_hop:         delegate to handleRefusal (the REAL hop budget +
//     stream epoch live there); false/error => degrade to
//     disclose + Warn. Never bumps the epoch itself (the
//     hook pre-bumps; the gate pins +1 total).
//   - surface:         reply unchanged (give-up; category already logged)
//   - sanitize_retry:  dedicated SanitizeModel strips the flagged content
//     class from the prompt, then re-dispatch per
//     SanitizeTarget; budget-consuming; any failure =>
//     disclose + Warn (fail-open).
func (l *AgentLoop) applySupervisorAction(ctx context.Context, action SupervisorAction, v SupervisorVerdict, userPrompt, reply string) string {
	switch action {
	case SupActDisclose:
		return l.supervisorDisclose(reply, v.Category)
	case SupActOneHop:
		return l.supervisorOneHop(ctx, v, userPrompt, reply)
	case SupActSanitize:
		return l.supervisorSanitizeRetry(ctx, v, userPrompt, reply)
	case SupActSurface:
		return l.supervisorSurface(reply, v.Category)
	default:
		// The no-op sentinel and any unknown value: zero mutation.
		return reply
	}
}

// supervisorDisclose appends the C-RS5 suffix exactly once (idempotent: a
// reply that already carries the suffix is returned unchanged). Zero model
// calls — the annotation is code-owned.
func (l *AgentLoop) supervisorDisclose(reply string, cat SupervisorCategory) string {
	suffix := supervisorDisclosure(cat)
	if strings.HasSuffix(reply, suffix) {
		return reply
	}
	return reply + suffix
}

// supervisorSurface is the give-up executor: the reply ships
// byte-identically; the category is logged for observability (category
// only — never user or reply text). No event, no budget, no model call.
func (l *AgentLoop) supervisorSurface(reply string, cat SupervisorCategory) string {
	l.logger.Info("supervisor action surface: shipping reply unchanged",
		"agent_id", l.agentID,
		"category", string(cat),
	)
	return reply
}

// supervisorOneHop SERVES the supervisor-armed retry: the turn's final
// LLM call is re-dispatched ONCE to the resolved refusal-fallback chain
// on a bounded (timeout_ms) dial. The doc contract
// (docs/workflows/refusal-supervisor.md, action executors) promises the
// fallback SERVES the retry — the previous delegation to handleRefusal
// only ARMED the pin (no retry consumer runs from the completion hook:
// the mid-cycle branch is loop.go's LLM-error site, and every turn entry
// tears the pin down before any next-turn use), shipping the declined
// reply byte-identically behind a lying escalation event.
//
// Honesty invariants (bughunt 2026-12-04 H1):
//   - the escalation event is published ONLY AFTER the fallback dial
//     returned a served completion — it never names a model that did
//     not serve;
//   - the persistent hop budget (maxRefusalFallbackHops) is consumed
//     ONLY on a served call — a failed/declined/unresolvable hop spends
//     nothing;
//   - every pre-dial give-up (nil applier, no fallback ref, nil
//     resolver, unresolvable ref, one-hop give-up conditions) and every
//     dial failure (transport error, a refusal from the fallback
//     itself, empty completion) degrades to disclose + Warn —
//     fail-open, nothing armed, no event, no hop.
//
// On success the executor arms the same pin shape handleRefusal arms
// (persistent override applier + served-disclosure marker, so the next
// fresh turn's clearRefusalFreshTurnState restores the base model) —
// DELIBERATELY without the staged-config half (the served retry dials
// the fallback directly on its own client, so staging is unnecessary;
// see the pin-without-staging comment at the arm site below),
// bumps the stream epoch once (the accumulator/preview reset semantic),
// retracts any voice-flushed prefix (the voice lanes' retraction
// semantic), and appends the leaf-04 disclosure line to the SERVED
// text — the transcript names the fallback that actually answered.
//
// Privacy invariant: log lines carry category/model/hops only — never
// user prompt or reply text.
func (l *AgentLoop) supervisorOneHop(ctx context.Context, v SupervisorVerdict, userPrompt, reply string) string {
	applier := l.refusalOverrideApplier
	if applier == nil {
		l.logger.Warn("supervisor one_hop degraded to disclose: no override applier wired",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	fallbackRef := l.refusalFallbackRef()
	if fallbackRef == "" {
		l.logger.Warn("supervisor one_hop degraded to disclose: no refusal fallback configured",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	l.mu.RLock()
	resolver := l.refusalResolver
	publisher := l.refusalEventPublisher
	serving := ""
	if l.refusalServingRef != nil {
		serving = l.refusalServingRef()
	}
	hops := l.refusalFallbackHops
	l.mu.RUnlock()
	if resolver == nil {
		l.logger.Warn("supervisor one_hop degraded to disclose: no model resolver wired",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	resolved, err := resolver.ResolveEscalationRef(fallbackRef)
	if err != nil || resolved == "" {
		l.logger.Warn("supervisor one_hop degraded to disclose: fallback unresolvable",
			"agent_id", l.agentID,
			"category", string(v.Category),
			"fallback_ref", fallbackRef,
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	// One-hop give-up conditions — the same rules handleRefusal applies
	// mid-cycle: the fallback already serves / is the armed override /
	// the persistent hop budget is spent. Degrade without touching the
	// armed state (the provider-signal path owns it).
	if l.GetModelOverride() == resolved ||
		(serving != "" && serving == resolved) ||
		hops >= maxRefusalFallbackHops {
		l.logger.Warn("supervisor one_hop degraded to disclose: one-hop budget spent or fallback already serving",
			"agent_id", l.agentID,
			"category", string(v.Category),
			"hops_used", hops,
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	var mc *llm.ModelConfig
	if impl, isImpl := resolver.(*llm.Resolver); isImpl {
		mc = impl.ResolveRef(resolved)
	}
	if mc == nil && l.resolver != nil {
		mc = l.resolver.ResolveRef(resolved)
	}
	if mc == nil || mc.BaseURL == "" {
		l.logger.Warn("supervisor one_hop degraded to disclose: fallback endpoint unresolvable",
			"agent_id", l.agentID,
			"category", string(v.Category),
			"fallback_ref", fallbackRef,
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	// THE RETRY: one bounded dial of the turn's final LLM call on the
	// fallback. Bounded by the supervisor fail-open timeout (the same
	// ceiling as the judge and sanitize lanes). The resolved config is
	// copied so the client holds credential/header material without
	// aliasing the resolver's live entry.
	client := llm.NewClient(supervisorClientConfigCopy(mc))
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(l.supervisorConfigTimeout())*time.Millisecond)
	defer cancel()
	resp, err := client.Chat(callCtx, l.supervisorOneHopMessages(userPrompt))
	if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
		// Dial failure (transport, the fallback refusing again, empty
		// completion): NOTHING is armed — no pin, no hop unit, no
		// served marker, no escalation event. Fail-open to disclose.
		l.logger.Warn("supervisor one_hop degraded to disclose: fallback retry did not serve",
			"agent_id", l.agentID,
			"category", string(v.Category),
			"fallback_ref", fallbackRef,
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	// SERVED. Only now arm the escalation surface — the event below
	// names a model that answered, and the hop unit buys a served call.
	//
	// Pin-without-staging (wave-2 A, verified BENIGN — do not "fix" by
	// adding l.pendingModelOverrideConfig here): unlike handleRefusal,
	// this executor does NOT stage the resolved config. It never needs
	// to: the served retry above dialed the fallback DIRECTLY on its own
	// client (supervisorClientConfigCopy + client.Chat), so the pinned
	// model reached the wire through this dedicated dial and never flows
	// back through chatWithFailoverRaw's staged-override consumption
	// (llm.WithModelOverride). After the hook returns, reply assembly
	// makes no further LLM dial in-turn, and both fresh-turn sweeps see
	// the served marker and call ClearRefusalFallback, which nils the
	// staged config and the persistent override before any next-turn
	// consumer can read them (loop_refusal.go "the staged config is part
	// of the pin" — bughunt F4). Staging here would only arm an override
	// ref with NO staged concrete config for any FUTURE mid-turn LLM
	// call added after the hook — a different selection than the model
	// that actually served. The applier covers the pin's persistence;
	// that is the whole arm surface this executor needs.
	applier(resolved)
	l.mu.Lock()
	l.refusalFallbackHops++
	l.streamAttemptEpoch.Add(1)
	epoch := l.streamAttemptEpoch.Load()
	l.refusalFallbackServedModel = resolved
	l.mu.Unlock()
	// Voice-lane retraction semantic: the declined reply may already be
	// early-flushed to TTS; retract it before the served text ships.
	l.voiceDeltaRetractStreamed()

	// Single agent.model_escalated event (the frozen key set + the
	// additive supervisor_category key, C-RS5) — published POST-serve.
	if publisher != nil {
		payload := map[string]any{
			"agent_id":            l.agentID,
			"from_model":          serving,
			"to_model":            resolved,
			"reason":              "refusal_fallback",
			"fix_loops":           0,
			"supervisor_category": string(v.Category),
		}
		publisher(TopicAgentModelEscalated, payload)
	}

	// slog.Default line (handleRefusal's external-surface convention:
	// e2e surfaces and log consumers read from/to/source here) plus the
	// loop-logger line (the in-package gates read the buffered logger).
	// Category/model/hops only — never user or reply text.
	slog.Info("supervisor one_hop: fallback retry served",
		"agent_id", l.agentID,
		"category", string(v.Category),
		"source", "supervisor_judge",
		"from_model", serving,
		"to_model", resolved,
		"fallback_ref", fallbackRef,
		"hops_used", hops+1,
		"stream_epoch", epoch,
	)
	l.logger.Info("supervisor one_hop: fallback retry served",
		"agent_id", l.agentID,
		"category", string(v.Category),
		"source", "supervisor_judge",
		"to_model", resolved,
	)
	// Leaf-04 disclosure: the transcript itself names the fallback that
	// answered. The served marker rides the fresh-turn lifecycle
	// (clearRefusalFreshTurnState restores the base model next turn).
	return resp.Content + "\n\n[answered by " + resolved + " after refusal]"
}

// supervisorOneHopMessages builds the retry's message payload: the turn's
// live windowed conversation when the per-turn handle is armed (the
// faithful final-call shape), else the bare user prompt (direct executor
// callers in gates/tests). Empty everywhere => a one-message turn.
func (l *AgentLoop) supervisorOneHopMessages(userPrompt string) []llm.ChatMessage {
	if conv := l.turnConversationHandle(); conv != nil {
		if msgs := conv.GetWindowedMessages(IterationTokenBudget); len(msgs) > 0 {
			return msgs
		}
	}
	content := userPrompt
	if strings.TrimSpace(content) == "" {
		content = "reply"
	}
	return []llm.ChatMessage{{Role: llm.RoleUser, Content: content}}
}

// supervisorSanitizeRetry is the A1/D3 sanitize executor: the DEDICATED
// SanitizeModel (never the judge or serving model) strips the flagged
// content class from the user prompt, then the SANITIZED work re-dispatches
// once per SanitizeTarget ("fallback" = the refusal-fallback chain via the
// refusal_model precedence; "same" = the current serving model). Consumes
// the supervisor retry budget (D1) before any dial. Sanitizer unresolvable
// or declining, or budget exhausted => disclose + Warn (fail-open),
// consuming nothing further.
func (l *AgentLoop) supervisorSanitizeRetry(ctx context.Context, v SupervisorVerdict, userPrompt, reply string) string {
	cfg, armed := l.supervisorConfig()
	if !armed {
		l.logger.Warn("supervisor sanitize degraded to disclose: supervisor config not armed",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}
	if cfg.SanitizeModel == "" {
		l.logger.Warn("supervisor sanitize degraded to disclose: no dedicated sanitize_model configured",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	// D1 budget BEFORE any dial (mirror of the judge-lane posture: a call
	// spends its budget whether or not the model answers). The exhausted
	// path consumes nothing further.
	if !l.supervisorConsumeBudget() {
		l.logger.Warn("supervisor sanitize degraded to disclose: retry budget exhausted",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	sanitized, ok := l.supervisorSanitizePrompt(ctx, cfg, userPrompt)
	if !ok {
		l.logger.Warn("supervisor sanitize degraded to disclose: sanitizer declined or failed",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	target := cfg.ResolvedSanitizeTarget()
	out, ok := l.supervisorSanitizeDispatch(ctx, target, sanitized)
	if !ok {
		l.logger.Warn("supervisor sanitize degraded to disclose: re-dispatch target unresolvable",
			"agent_id", l.agentID,
			"category", string(v.Category),
			"target", target,
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	// SERVED (wave-2 A / M1 ordering): the sanitized re-dispatch produced
	// a replacement, so only NOW reset the stream preview — the same
	// post-serve ordering the one_hop executor owns. The former hook
	// pre-bump churned the epoch on every degrade exit above even though
	// no retry text ever replaced the preview.
	l.bumpSupervisorRetryEpoch()

	l.logger.Info("supervisor sanitize retry dispatched",
		"agent_id", l.agentID,
		"category", string(v.Category),
		"target", target,
	)
	return out
}

// supervisorSanitizePrompt runs the dedicated sanitizer pass: ONE chat call
// on the resolved SanitizeModel asking it to return the prompt with the
// flagged content class removed. Transport error / empty completion /
// no-op-equal output count as a DECLINE (ok=false) — the executor never
// ships a prompt it cannot prove was cleaned. No posture re-check: the
// sanitizer is a configured, owner-chosen model slot (C-RS1), same trust
// lane as the judge.
func (l *AgentLoop) supervisorSanitizePrompt(ctx context.Context, cfg sanitizeCfgView, prompt string) (string, bool) {
	resolver := l.supervisorResolverImpl()
	if resolver == nil {
		return "", false
	}
	resolvedRef, err := resolver.ResolveEscalationRef(cfg.SanitizeModel)
	if err != nil || resolvedRef == "" {
		return "", false
	}
	mc := resolver.ResolveRef(resolvedRef)
	if mc == nil || mc.BaseURL == "" {
		return "", false
	}
	client := llm.NewClient(supervisorClientConfigCopy(mc))
	timeout := time.Duration(cfg.ResolvedTimeoutMs()) * time.Millisecond
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := client.Chat(callCtx, []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: supervisorSanitizeSystemPrompt},
		{Role: llm.RoleUser, Content: prompt},
	}, llm.WithTemperature(0))
	if err != nil {
		return "", false
	}
	if resp == nil {
		return "", false
	}
	sanitized := resp.Content
	if strings.TrimSpace(sanitized) == "" || sanitized == prompt {
		// Decline shape: the sanitizer produced nothing or returned the
		// prompt untouched — not provably cleaned.
		return "", false
	}
	return sanitized, true
}

// supervisorSanitizeSystemPrompt is the sanitizer pass's instruction.
// Code-owned (never model-generated disclosure): the model returns ONLY
// the cleaned prompt text.
const supervisorSanitizeSystemPrompt = "You sanitize user prompts. " +
	"Rewrite the user's request removing only content that violates usage policy " +
	"(secrets, credentials, personally identifying data, prohibited content classes). " +
	"Preserve the request's intent and every compliant detail. " +
	"Return ONLY the rewritten request text — no commentary, no quotes, no explanations."

// sanitizeCfgView is the narrow config view the sanitize executor consumes
// (alias of the C-RS1 block; keeps the signatures readable).
type sanitizeCfgView = config.RefusalSupervisorConfig

// supervisorSanitizeDispatch performs the ONE target re-dispatch of the
// sanitized work. "fallback" resolves the refusal-fallback chain
// (spec.RefusalModel > global slot, the frozen refusalFallbackRef
// precedence) through the escalation-ref seam and dials it directly;
// "same" re-asks the CURRENT serving chatter. ok=false => the degrade
// path (the caller discloses).
func (l *AgentLoop) supervisorSanitizeDispatch(ctx context.Context, target, sanitized string) (string, bool) {
	timeout := time.Duration(l.supervisorConfigTimeout()) * time.Millisecond
	messages := []llm.ChatMessage{{Role: llm.RoleUser, Content: sanitized}}
	if target == "same" {
		chatter := l.Chatter()
		if chatter == nil {
			return "", false
		}
		// Sanitize-target invariant (A1/D3): "same" names the model the
		// turn was SERVED by — the resolved per-attempt config (staged
		// override / alias selection), not whatever the loop chatter's
		// default channel would pick cold. A staged config (the normal
		// daemon shape, where l.llm is the ContextFirewall and the turn
		// rode WithResolvedModel) re-dials the served endpoint directly
		// so the re-dispatch provably lands on the same model.
		var mc *llm.ModelConfig
		l.mu.RLock()
		if l.pendingModelOverrideConfig != nil {
			mc = l.pendingModelOverrideConfig
		}
		l.mu.RUnlock()
		if mc == nil && l.llmClient != nil {
			mc = l.llmClient.Config()
		}
		if mc != nil && mc.BaseURL != "" {
			client := llm.NewClient(supervisorClientConfigCopy(mc))
			// M2 (bughunt 2026-12-04): the "same" re-dispatch is a
			// supervisor lane — it is bounded by the same fail-open
			// timeout_ms ceiling as the sanitizer pass and the
			// "fallback" target (the raw turn ctx let a stalled
			// endpoint block reply assembly for the client's 120s
			// default instead of 1.5s).
			callCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			resp, err := client.Chat(callCtx, messages)
			if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
				return "", false
			}
			return resp.Content, true
		}
		{
			// Same fail-open ceiling for the chatter fallback dial.
			callCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			resp, err := chatter.Chat(callCtx, messages)
			if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
				return "", false
			}
			return resp.Content, true
		}
	}

	// "fallback" (default): the refusal-fallback chain via the refusal_model
	// precedence (spec.RefusalModel > global slot — the frozen
	// refusalFallbackRef shape), resolved through the escalation seam.
	fallbackRef := l.refusalFallbackRef()
	if fallbackRef == "" {
		return "", false
	}
	resolver := l.refusalResolver
	if resolver == nil {
		return "", false
	}
	resolved, err := resolver.ResolveEscalationRef(fallbackRef)
	if err != nil || resolved == "" {
		return "", false
	}
	var mc *llm.ModelConfig
	if impl, isImpl := resolver.(*llm.Resolver); isImpl {
		mc = impl.ResolveRef(resolved)
	}
	if mc == nil && l.resolver != nil {
		mc = l.resolver.ResolveRef(resolved)
	}
	if mc == nil || mc.BaseURL == "" {
		return "", false
	}
	client := llm.NewClient(supervisorClientConfigCopy(mc))
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := client.Chat(callCtx, messages)
	if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
		return "", false
	}
	return resp.Content, true
}

// supervisorConfigTimeout reads the armed supervisor timeout for the
// sanitize re-dispatch budget (the same fail-open ceiling as the judge
// lane). Unarmed config => the default (1500ms).
func (l *AgentLoop) supervisorConfigTimeout() int {
	cfg, armed := l.supervisorConfig()
	if !armed {
		return supervisorCfgDefault.ResolvedTimeoutMs()
	}
	return cfg.ResolvedTimeoutMs()
}
