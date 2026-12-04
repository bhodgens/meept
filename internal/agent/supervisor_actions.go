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

// supervisorOneHop DELEGATES to the existing handleRefusal policy by
// synthesizing the supervisor-sourced RefusalError. handleRefusal owns the
// override pin, the persistent hop counter (maxRefusalFallbackHops), the
// stream epoch bump, and the escalation event — this executor never
// duplicates any of them. The published payload gains the additive
// supervisor_category key (C-RS5); non-supervisor escalations are
// untouched. false/error => degrade to disclose + Warn (fail-open), no hop
// consumed, no event.
func (l *AgentLoop) supervisorOneHop(_ context.Context, v SupervisorVerdict, _ string, reply string) string {
	applier := l.refusalOverrideApplier
	if applier == nil {
		// Orchestrator Notes: applier-nil => degrade, fail-open.
		l.logger.Warn("supervisor one_hop degraded to disclose: no override applier wired",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}

	synthesized := &llm.RefusalError{
		ProviderID:   "supervisor",
		ModelID:      "",
		Source:       "supervisor_judge",
		FinishReason: string(v.Category),
		// NO Usage field: the judge call's usage is the hook's accounting,
		// never double-counted through the delegation.
	}
	handled, err := l.handleRefusal(synthesized)
	if !handled || err != nil {
		l.logger.Warn("supervisor one_hop degraded to disclose: handleRefusal declined",
			"agent_id", l.agentID,
			"category", string(v.Category),
		)
		return l.supervisorDisclose(reply, v.Category)
	}
	// The delegation owns the ENTIRE escalation surface: hop counter,
	// epoch, override pin, and the single agent.model_escalated event
	// (loop_refusal.go handleRefusal). No supervisor-side publish, no
	// second event — the gate pins exactly one event per delegation,
	// and handleRefusal's payload already carries the frozen key set
	// {agent_id, from_model, to_model, reason, fix_loops} plus the
	// additive supervisor_category key for supervisor-sourced refusals.
	// Loop-level observability line through the LOOP's logger (handleRefusal
	// logs via slog.Default, which bypasses the loop logger in tests):
	// category/source tags only — never user or reply text.
	l.logger.Info("supervisor one_hop delegated to refusal fallback",
		"agent_id", l.agentID,
		"category", string(v.Category),
		"source", "supervisor_judge",
	)
	return reply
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
	client := llm.NewClient(&llm.ModelConfig{
		BaseURL:    mc.BaseURL,
		ProviderID: mc.ProviderID,
		ModelID:    mc.ModelID,
	})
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
			client := llm.NewClient(&llm.ModelConfig{
				BaseURL:    mc.BaseURL,
				ProviderID: mc.ProviderID,
				ModelID:    mc.ModelID,
			})
			resp, err := client.Chat(ctx, messages)
			if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
				return "", false
			}
			return resp.Content, true
		}
		resp, err := chatter.Chat(ctx, messages)
		if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
			return "", false
		}
		return resp.Content, true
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
	client := llm.NewClient(&llm.ModelConfig{
		BaseURL:    mc.BaseURL,
		ProviderID: mc.ProviderID,
		ModelID:    mc.ModelID,
	})
	timeout := time.Duration(l.supervisorConfigTimeout()) * time.Millisecond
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
