package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/llm"
)

// attachLLMBudget creates a RetryBudget sized to maxAttempts and attaches it
// to the context via WithRetryBudget. This ensures nested operations (tool
// calls, sub-requests) that consume via RunWithRetry share the same budget
// as the LLM call path. If a budget is already attached, the existing one is
// preserved.
func attachLLMBudget(ctx context.Context, maxAttempts int) context.Context {
	if GetRetryBudget(ctx) != nil {
		return ctx // budget already attached by caller
	}
	return WithRetryBudget(ctx, NewRetryBudget(maxAttempts))
}

// chatWithFailover wraps LLM Chat calls with model rotation and backoff for rate limit handling.
// When a rate limit error occurs:
// 1. If there are more models in the alias, rotate to the next model and retry immediately.
// 2. If all models exhausted or only one model, apply exponential backoff and retry same model.
// 3. After max attempts, return the error.
func (l *AgentLoop) chatWithFailover(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	return l.chatWithFailoverRaw(ctx, messages, nil, opts...)
}

// WithTaskScope option is prepended in chatWithFailoverRaw from these two
// fields, so stamping them routes the session scope through every LLM
// dispatch the loop makes — including the llama-swap dispatch registry
// (llama-swap-runtime 03-verification/01), whose session→endpoint binding
// keys on exactly this scope.
func (l *AgentLoop) PushTurnScope(taskID, sessionID string) func() {
	l.mu.Lock()
	prevTask := l.currentTaskID
	prevSession := l.turnAccountingSessionID
	l.currentTaskID = taskID
	l.turnAccountingSessionID = sessionID
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		l.currentTaskID = prevTask
		l.turnAccountingSessionID = prevSession
		l.mu.Unlock()
	}
}

// chatWithFailoverRaw is the shared implementation for failover with optional
// streaming. onDelta may be nil (non-streaming).
func (l *AgentLoop) chatWithFailoverRaw(ctx context.Context, messages []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	// Backoff utility (Phase 3 of exponential-backoff plan). Previously this
	// function used hand-rolled currentBackoff arithmetic; it now defers to
	// the shared Backoff type so retry behavior is consistent across the
	// codebase and covered by backoff_test.go.
	//
	// LLMBackoffConfig() honors any config-driven override installed by the
	// daemon via SetDefaultBackoffOverride (from config.Agent.Retry.Backoff).
	// config.Agent.Retry.DefaultBudget is consumed as MaxAttempts in the
	// override; no separate per-loop setter is needed.
	llmCfg := LLMBackoffConfig()
	maxAttempts := llmCfg.MaxAttempts
	llmBackoff := NewBackoff(llmCfg)
	ctx = attachLLMBudget(ctx, maxAttempts)

	// Prepend WithTaskScope option if scope is set. H2 (bughunt 2026-09-08):
	// the ACCOUNTING session id comes from the dedicated per-turn field
	// (set by RunOnceWithParts for interactive turns, RunWithTask for task
	// turns) so conversation-scoped token attribution keeps working.
	// currentSessionID is deliberately NOT consulted here: it is a
	// session-identity field (task path only) whose value must not leak into
	// accounting nor vice versa (AUDIT FIX H11 — park records must never
	// carry conv-* ids for interactive turns).
	l.mu.RLock()
	taskID := l.currentTaskID
	sessionID := l.turnAccountingSessionID
	agentID := l.agentID
	loopSessionID := l.sessionID
	l.mu.RUnlock()
	if taskID != "" || sessionID != "" {
		opts = append([]llm.ChatOption{llm.WithTaskScope(taskID, sessionID)}, opts...)
	}
	// Stamp the calling agent's identity for per-agent token accounting
	// (metrics.db llm_calls). Empty agentID is a no-op inside the option.
	if agentID != "" {
		opts = append([]llm.ChatOption{llm.WithAgentScope(agentID)}, opts...)
	}
	// Full call scope (session-fidelity C-D1): carries canonical session id
	// plus goal/agent identity on the request context, where the client's
	// ctx-scope merge and record-time canonicalization pick it up.
	scope := l.turnCallScope(ctx, taskID, sessionID, l.taskGoalID(taskID), agentID, loopSessionID)
	if scope != (llm.CallScope{}) {
		ctx = llm.WithCallScope(ctx, scope)
	}

	// Domain-aware adapter routing: if a LoRA adapter router is wired
	// and the classified domain has a trained adapter, thread its path
	// through to the LLM client via WithAdapter. Providers without
	// adapter support ignore it. This closes the dormant-wiring gap
	// where the router was constructed and propagated to clone loops
	// but never consulted at inference time.
	if l.adapterRouter != nil && len(messages) > 0 {
		if lastUser := lastUserMessageText(messages); lastUser != "" {
			domain := learning.ClassifyDomain(lastUser, "")
			if adapter := l.adapterRouter.SelectAdapter(domain); adapter != nil && adapter.Path != "" {
				opts = append(opts, llm.WithAdapter(adapter.Path))
			}
		}
	}

	// D11 slot priority (tree 04 leaf 03): chat turns of an
	// interactive-marked loop acquire model slots on the interactive
	// lane. Default loops (verifier children, registry specialists,
	// goal loops) never append the option — priority-less callers keep
	// the gate's background ordering byte-identical to the prior
	// channel semaphore.
	if l.interactiveTurns {
		opts = append(opts, llm.WithPriority(true))
	}

	// Leaf 01 (llm-hop-tracing): thread the turn's trace onto every LLM
	// call. The trace arrives request-scoped on the turn's ctx
	// (WithTraceContext, set by the handler at the mint seam); it travels
	// as a ChatOption -- never a loop field (the loop object is shared by
	// concurrent turns). Empty trace = no option (records keep "" trace
	// but still mint per-call spans).
	if traceID := TraceIDFromContext(ctx); traceID != "" {
		opts = append(opts, llm.WithTraceID(traceID))
	}

	attempt := 0
	// overflowRetried gates F-A1's trim-and-retry-once: an overflow retry
	// has been spent this call, and a second overflow fails honestly.
	overflowRetried := false
	// contextTooSmallRetried gates the leaf-06 one-shot compaction retry
	// for an admission ContextTooSmallError verdict: exactly ONE
	// trim-and-retry is spent this call, then the verdict surfaces.
	contextTooSmallRetried := false
	// saturatedRetried gates the chain-stability saturation path: a
	// small-request overflow from a busy local endpoint backs off and
	// retries the same payload up to maxSaturatedOverflowRetries times.
	saturatedRetried := 0
	// servedModel tracks the model the current attempt is served by, for
	// accurate failure attribution in RecordAliasFailure (issue #30).
	var servedModel *llm.ModelConfig

	for {
		attempt++

		// Resolve model for this attempt
		if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
			modelConfig, err := l.resolver.ResolveForAliasDifficulty(l.modelRef, l.sessionID, l.consumeTurnDifficulty(ctx))
			if err != nil {
				// Endpoint-blocked parking (tree 02 leaf 04 D10 + tree
				// 03 leaf 02 D9 composition): every alias candidate sits
				// in an endpoint-level timeout cooldown (armed only by
				// throttle-class failures — RecordAliasFailure gates on
				// the FailureThrottle verdict — so this branch fires on
				// the transport-timeout path). The turn PARKS on the
				// existing throttle machinery until the block expires
				// instead of hot-retrying (ErrAllEndpointsBlocked used
				// to burn the backoff budget and error the turn): one
				// lazy-clear prober reconnects while the other agents'
				// turns wait parked. The parked schedule honors the
				// block deadline via parkEndpointBlockedTurn.
				if errors.Is(err, llm.ErrAllEndpointsBlocked) {
					l.logger.Warn("All alias candidates endpoint-blocked: parking turn until endpoint cooldown clears",
						"alias", l.modelRef,
						"attempt", attempt,
					)
					if parked, giveUp := l.parkEndpointBlockedTurn(ctx, l.modelRef, servedModel); parked || giveUp != nil {
						if giveUp != nil {
							return nil, giveUp
						}
						// Parked: scheduled for resume by the TurnParker.
						return nil, ErrTurnParked
					}
					// No parker wired: fall through to the original
					// backoff/pass-through below (tree-02 behavior).
				}
				l.logger.Warn("Alias resolution failed",
					"alias", l.modelRef,
					"attempt", attempt,
					"error", err,
				)
				// If all models in alias exhausted, apply backoff via shared utility.
				if attempt < maxAttempts {
					delay, ok := llmBackoff.NextDelay()
					if !ok {
						return nil, fmt.Errorf("max retry attempts (%d) reached for alias exhaustion: %w", maxAttempts, err)
					}
					l.logger.Info("Waiting before retry due to exhausted alias",
						"backoff", delay,
						"attempt", attempt,
					)
					if l.retryMetrics != nil {
						l.retryMetrics.RecordRetry("llm", err, delay)
					}
					select {
					case <-time.After(delay):
						continue
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return nil, err
			}
			servedModel = modelConfig
			// Issue #316: keep the loop's resolved-identity record fresh
			// across failover rotations so currentModelInfo reports the
			// model actually being served, not a stale alias member.
			l.setLastResolvedModel(modelConfig)
			// An armed one-shot user override wins over the alias here too.
			// reasoningCycle applies the override via SwitchModel BEFORE this
			// rotation loop runs; the unconditional SwitchModel below used to
			// clobber it one millisecond later (observed live 2026-09-14:
			// "Applied model override ... to=LFM2.5" at .083, bare
			// "Switched model agnes" at .084, and the ledger showed agnes for
			// a turn the user directed at the local model). The request still
			// carries llm.WithModelOverride (ranked above the alias channel),
			// but a concrete shared client also needs its retargeting left
			// alone, because OTHER loops share it and their own alias passes
			// race this one.
			if l.pendingModelOverrideConfig != nil {
				// A user/one-shot override is armed and survives until the
				// first LLM call consumes it (GetModelOverride() was already
				// cleared by reasoningCycle's application step above, so the
				// staged config is the reliable signal here).
				servedModel = l.pendingModelOverrideConfig
			} else if l.llmClient != nil {
				l.modelMu.Lock()
				if err := l.llmClient.SwitchModel(modelConfig); err != nil {
					l.modelMu.Unlock()
					l.logger.Warn("Failed to switch model during retry",
						"agent_id", l.agentID,
						"error", err,
					)
					// Continue anyway - model switch failure shouldn't block retry
				} else {
					l.modelMu.Unlock()
				}
			}
		}

		// Carry the resolver's per-attempt selection WITH this request
		// (request-scoped option, never shared state): ProviderManager routes
		// the attempt to the resolved provider first and the serving Client
		// uses the resolved model on the wire and in the metrics.db ledger.
		// Without this, a resolved alias was recorded and then ignored for any
		// chatter with no single config to switch (ProviderManager), so the
		// call silently went to the manager's default model. A fresh slice per
		// attempt keeps the rotation loop from aliasing earlier attempts.
		//
		// PRECEDENCE: the USER directive (staged by reasoningCycle into
		// pendingModelOverrideConfig) is stamped FIRST, and the alias
		// selection (WithResolvedModel) is appended after. Order in the
		// slice does NOT decide the winner — the two travel in separate
		// chatOptions channels and llm.requestModelOverride ranks the
		// user-directive channel above the alias channel explicitly. The
		// append order only documents intent; the decider is the Resolver
		// + the ranked merge in requestModelOverride.
		userOverrideSnap := func() *llm.ModelConfig {
			l.mu.RLock()
			defer l.mu.RUnlock()
			return l.pendingModelOverrideConfig
		}()
		overrideCount := 0
		if userOverrideSnap != nil {
			overrideCount = 1
		}
		attemptOpts := opts
		if servedModel != nil || userOverrideSnap != nil {
			attemptOpts = make([]llm.ChatOption, 0, len(opts)+overrideCount+1)
			attemptOpts = append(attemptOpts, opts...)
			if userOverrideSnap != nil {
				attemptOpts = append(attemptOpts, llm.WithModelOverride(userOverrideSnap))
			}
			if servedModel != nil {
				attemptOpts = append(attemptOpts, llm.WithResolvedModel(servedModel))
			}
		}
		// One-shot user override: consumed by this cycle's FIRST LLM call.
		// Persistent overrides keep the staged config until explicitly
		// cleared, mirroring the modelOverride lifecycle.
		if userOverrideSnap != nil && !l.IsModelOverridePersistent() {
			l.mu.Lock()
			l.pendingModelOverrideConfig = nil
			l.mu.Unlock()
		}

		// Make the LLM call — streaming if onDelta is set and supported
		var response *llm.Response
		var err error
		if onDelta != nil {
			if sc, ok := llm.AsStreamingChatter(l.llm); ok {
				// Wrap the delta callback with TTSR rule checking.
				// Each chunk is checked against loaded TT-SR rules before
				// being passed to the caller's callback. If a rule triggers
				// an abort (interrupt=true), ChatWithDeltaCallback returns
				// a *llm.StreamAbortedError.
				thisAttempt := attempt
				wrappedOnDelta := func(delta string) error {
					// Check TTSR rules if enabled (text scope for streaming text).
					// Stream chunks are all within a single reasoning iteration,
					// so we use turn 1 for repeat-policy tracking.
					const streamingTurnNum = 1
					if l.ttsrManager != nil {
						if matched := l.ttsrManager.CheckDelta("text", delta, streamingTurnNum); len(matched) > 0 {
							rule := matched[0]
							l.logger.Warn("TTSR rule triggered mid-stream, aborting",
								"rule", rule.Name,
								"scope", rule.Scope,
							)
							// Mark this rule as injected so "once" repeat doesn't re-trigger
							l.ttsrManager.MarkInjected(rule.Name, streamingTurnNum)
							return &llm.StreamAbortedError{
								RuleName: rule.Name,
								RuleBody: rule.Content,
								Reason:   fmt.Sprintf("pattern %q matched in delta", rule.Condition),
							}
						}
					}
					// H14c attempt ledger: stamp THIS attempt's loop-local
					// rotation index for the streaming wrapper (reasoningCycle
					// reads it under every delta and retracts the dead
					// attempt's streamed first-sentence prefix when the index
					// changes — a fresh attempt re-sends the whole answer).
					l.voiceDeltaAttempt.Store(int64(thisAttempt))
					return onDelta(delta)
				}
				response, err = sc.ChatWithDeltaCallback(ctx, messages, wrappedOnDelta, attemptOpts...)
			} else {
				l.logger.Debug("streaming requested but chatter does not support it; falling back to non-streaming")
				response, err = l.llm.Chat(ctx, messages, attemptOpts...)
			}
		} else {
			response, err = l.llm.Chat(ctx, messages, attemptOpts...)
		}
		if err == nil {
			// Non-streaming path: check full response against TTSR rules.
			// If a rule triggers, treat it as a mid-stream abort and
			// return a StreamAbortedError so the caller can retry.
			if onDelta == nil && l.ttsrManager != nil && response != nil && response.Content != "" {
				if matched := l.ttsrManager.CheckDelta("text", response.Content, 1); len(matched) > 0 {
					rule := matched[0]
					l.logger.Warn("TTSR rule triggered on full response, will retry",
						"rule", rule.Name,
						"scope", rule.Scope,
					)
					l.ttsrManager.MarkInjected(rule.Name, 1)
					return nil, &llm.StreamAbortedError{
						RuleName: rule.Name,
						RuleBody: rule.Content,
						Reason:   fmt.Sprintf("pattern %q matched in full response", rule.Condition),
					}
				}
			}

			// Success - record it and return. Identity-gated (bughunt
			// 2026-09-10 L5): servedModel is provably non-nil here — every
			// path reaching this line resolved successfully this iteration
			// (assignment at :4942 under the same alias guard), so pass it
			// and let the resolver gate the clear on the failing identity.
			// The alias-wide fallback only applies when identity is unknown.
			if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
				l.resolver.RecordAliasSuccessModel(l.modelRef, servedModel)
			}
			// A successful call means the provider's quota window recovered:
			// end any active quota episode (idempotent no-op when none).
			// Without this, an episode that outlived the outage would keep
			// escalating and never emit quota_cleared.
			if l.quotaTracker != nil && servedModel != nil {
				l.quotaTracker.Clear(l.agentID, servedModel.ProviderID)
			}
			return response, nil
		}

		// F-A1: a typed ContextOverflowError means the provider rejected
		// THIS request for exceeding the model's context window. Retrying
		// the same payload is hopeless (the 2026-09-18 e2e burned 10
		// llama.cpp HTTP-500s per turn on hopeless retries) — instead
		// compact context AGGRESSIVELY via the existing context firewall
		// and retry ONCE. A second overflow surfaces as an honest error.
		//
		// Chain-stability phase-2 exception (2026-09-20, replay-21): a
		// SMALL request can also draw this verdict from a saturated local
		// endpoint — llama-server answers HTTP 500 "Context size has been
		// exceeded" when CONCURRENT sibling requests fill the server-side
		// KV cache, even though this request fits the context window with
		// room to spare (~2.5k estimated tokens vs a 32768 limit in
		// replay-21). Compaction cannot shrink such a request (nothing to
		// drop), so the old path failed the turn immediately on a
		// TRANSIENT condition. When the request is small relative to the
		// model's limit, treat the overflow as saturation: back off and
		// retry the SAME payload instead of failing.
		var overflowErr *llm.ContextOverflowError
		if errors.As(err, &overflowErr) && !overflowRetried && l.requestIsSmallVersusLimit(messages, servedModel) {
			if saturatedRetried >= maxSaturatedOverflowRetries {
				l.logger.Error("Saturated-endpoint overflow persists after retries; failing the call honestly",
					"provider", overflowErr.ProviderID,
					"model", overflowErr.ModelID,
					"attempt", attempt,
				)
				return nil, fmt.Errorf("context overflow (saturated endpoint) persisted after retries: %w", err)
			}
			saturatedRetried++
			delay, ok := llmBackoff.NextDelay()
			if !ok {
				return nil, fmt.Errorf("context overflow (saturated endpoint) retry budget exhausted: %w", err)
			}
			l.logger.Warn("Context overflow on a small request: treating as endpoint saturation, backing off before retry",
				"provider", overflowErr.ProviderID,
				"model", overflowErr.ModelID,
				"saturated_retry", saturatedRetried,
				"backoff", delay,
			)
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if errors.As(err, &overflowErr) {
			if overflowRetried {
				l.logger.Error("Context overflow persists after aggressive compaction; failing the call honestly",
					"provider", overflowErr.ProviderID,
					"model", overflowErr.ModelID,
					"attempt", attempt,
				)
				return nil, fmt.Errorf("context overflow persisted after compaction: %w", err)
			}
			overflowRetried = true
			compacted, trimmed := l.compactForOverflow(ctx, messages)
			if !trimmed {
				l.logger.Error("Context overflow but compaction could not shrink the request; failing honestly",
					"provider", overflowErr.ProviderID,
					"model", overflowErr.ModelID,
				)
				return nil, fmt.Errorf("context overflow and compaction exhausted: %w", err)
			}
			l.logger.Warn("Context overflow: compacted context, retrying once",
				"provider", overflowErr.ProviderID,
				"model", overflowErr.ModelID,
				"messages_before", len(messages),
				"messages_after", len(compacted),
			)
			messages = compacted
			continue
		}

		// D4/D8 (tree 03 leaf 02): a ThrottleBackoffError is provider
		// load-shedding, not alias ill-health. NO RecordAliasFailure and NO
		// rotation (rotation is for dead models, not throttled live ones —
		// D4 rationale, mirrored in the reasoningCycle branch above): the
		// turn PARKS on the BackoffPlan schedule via parkThrottledTurn, or
		// the D8 give-up error surfaces when the wait exceeds MaxWait. With
		// no parker wired (nil), the tree-02 pass-through is kept verbatim.
		if throttleBackoffErr, ok := errors.AsType[*llm.ThrottleBackoffError](err); ok {
			if parked, giveUp := l.parkThrottledTurn(ctx, throttleBackoffErr); parked || giveUp != nil {
				if giveUp != nil {
					return nil, giveUp
				}
				// Parked: the turn is scheduled for resume by the
				// TurnParker; nothing flows to the loop's caller.
				return nil, ErrTurnParked
			}
			l.logger.Warn("Provider throttled: returning park-capable error without rotation",
				"provider", throttleBackoffErr.ProviderID,
				"model", throttleBackoffErr.ModelID,
				"retry_at", throttleBackoffErr.RetryAt,
				"attempt", throttleBackoffErr.Attempt,
			)
			return nil, err
		}

		// Check if it's a rate limit error
		if rateLimitErr, ok := errors.AsType[*llm.RateLimitError](err); ok {
			l.logger.Warn("Rate limit hit, handling with backoff",
				"provider", rateLimitErr.ProviderID,
				"model", rateLimitErr.ModelID,
				"retry_after", rateLimitErr.RetryAfter,
				"attempt", attempt,
			)

			// Record failure for this alias
			if l.modelRef != "" && l.resolver != nil {
				l.resolver.RecordAliasFailure(l.modelRef, err, servedModel)
			}

			// Check if we can rotate to another model
			if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
				// Try to rotate to next model
				_, rotateErr := l.resolver.RotateToNextModel(l.modelRef)
				if rotateErr == nil {
					// Bound the rotation retry: consume the backoff
					// budget before each rotated retry. Rotation succeeds
					// whenever a second model exists, so WITHOUT this
					// check a sustained 429 ping-pongs between healthy
					// models forever — the attempt>=maxAttempts guard
					// below is only reachable when rotation FAILS.
					// (Isolated repro: 43k+ rotations in 50s.)
					if _, ok := llmBackoff.NextDelay(); !ok {
						l.logger.Warn("Rate limit retry budget exhausted across rotation",
							"alias", l.modelRef,
							"attempts", attempt,
						)
						return nil, fmt.Errorf("max retry attempts (%d) reached for rate limit: %w", maxAttempts, err)
					}
					l.logger.Info("Rotated to next model after rate limit",
						"alias", l.modelRef,
						"attempt", attempt,
					)
					// Retry immediately with the new model
					continue
				}
				l.logger.Warn("Failed to rotate model, applying backoff",
					"error", rotateErr,
				)
			}

			// No more models to rotate to, apply backoff
			if attempt >= maxAttempts {
				return nil, fmt.Errorf("max retry attempts (%d) reached for rate limit: %w", maxAttempts, err)
			}

			// Use Retry-After header if available, otherwise use Backoff utility.
			// Backoff.Sleep advances the attempt counter; we still cap via
			// LLMBackoffConfig().MaxAttempts above (attempt < maxAttempts guard).
			var waitTime time.Duration
			if rateLimitErr.RetryAfter > 0 && rateLimitErr.RetryAfter <= 30*time.Second {
				waitTime = rateLimitErr.RetryAfter
				// Advance backoff attempt counter so subsequent retries grow.
				if _, ok := llmBackoff.NextDelay(); !ok {
					return nil, fmt.Errorf("max retry attempts (%d) reached for rate limit: %w", maxAttempts, err)
				}
			} else {
				delay, ok := llmBackoff.NextDelay()
				if !ok {
					return nil, fmt.Errorf("max retry attempts (%d) reached for rate limit: %w", maxAttempts, err)
				}
				waitTime = delay
			}

			l.logger.Info("Waiting before retry due to rate limit",
				"backoff", waitTime,
				"attempt", attempt,
			)

			if l.retryMetrics != nil {
				l.retryMetrics.RecordRetry("llm", err, waitTime)
			}

			select {
			case <-time.After(waitTime):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		// Handle quota errors: track the episode, mark the Resolver block,
		// and ATTEMPT rotation to the next healthy alias candidate before
		// surfacing anything. Quota is not an alias health failure — NO
		// RecordAliasFailure (quota-reset-resilience master contract 4) —
		// but a quota'd candidate must not fail the turn while the alias has
		// other members: the BlockQuotaEntry/BlockQuotaCredential marks above
		// make RotateToNextModel skip THIS model, and the loop-top
		// re-resolve + SwitchModel land the retry on the next candidate
		// (agnes 429 → local → ollama). The quota waiter (resolver_direct.go)
		// already applied wait+retry, so by here the quota window has passed
		// without recovery for THIS model. Only when every candidate is
		// blocked (or no alias is configured) does the original error return
		// — the caller (ChatHandler) then parks the turn for auto-resume at
		// the reset time.
		if quotaErr, ok := errors.AsType[*llm.QuotaResetError](err); ok {
			unblockAt := quotaErr.ResetAt
			if unblockAt.IsZero() && quotaErr.RetryAfter > 0 {
				unblockAt = time.Now().Add(quotaErr.RetryAfter)
			}
			if l.quotaTracker != nil {
				l.quotaTracker.Enter(l.agentID, quotaErr.ProviderID, quotaErr.ModelID, unblockAt, l.currentTaskID)
			}
			// Mark the alias's block so rotation skips the quota'd candidate.
			if l.resolver != nil && l.modelRef != "" && l.resolver.HasAlias(l.modelRef) {
				wait := quotaErr.RetryAfter
				if wait <= 0 && !unblockAt.IsZero() {
					wait = time.Until(unblockAt)
				}
				if wait > 0 {
					l.resolver.BlockQuotaEntry(l.modelRef, quotaErr.ProviderID, quotaErr.ModelID, unblockAt)
					l.resolver.BlockQuotaCredential(l.modelRef, llm.QuotaCredentialKey(quotaErr.ProviderID, servedModel), unblockAt)
				}
			}
			l.logger.Warn("Quota exceeded, episode tracked",
				"provider", quotaErr.ProviderID,
				"model", quotaErr.ModelID,
				"retry_after", quotaErr.RetryAfter,
			)

			// Rotate to the next healthy candidate and retry. Bounded by the
			// shared backoff budget — the same guard as the RateLimitError
			// branch above; without it a fully-blocked alias would spin.
			if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
				if _, rotateErr := l.resolver.RotateToNextModel(l.modelRef); rotateErr == nil {
					if _, ok := llmBackoff.NextDelay(); !ok {
						l.logger.Warn("Quota rotation retry budget exhausted",
							"alias", l.modelRef,
							"attempts", attempt,
						)
						return nil, fmt.Errorf("max retry attempts (%d) reached for quota limit: %w", maxAttempts, err)
					}
					l.logger.Info("Rotated to next model after quota limit",
						"alias", l.modelRef,
						"attempt", attempt,
					)
					continue
				}
				// Rotation failed: every candidate is quota-blocked (or the
				// alias has no other member). Surface the original error for
				// caller-side parking.
			}
			return nil, err
		}

		// Loop refusal fallback (refusal-fallback tree 03): a typed model
		// refusal is the safety layer declining, NOT an alias health
		// failure — it must NEVER reach the generic RecordAliasFailure /
		// RotateToNextModel branch below. One-hop policy: re-dispatch the
		// same turn to the configured refusal model (persistent override
		// pin, request-scoped llm.WithModelOverride consumes it); the
		// fallback refusing too surfaces the original error. Guarded by the
		// shared backoff budget like every other continue-branch so a
		// misconfigured loop cannot spin.
		if refusalErr, ok := errors.AsType[*llm.RefusalError](err); ok {
			if retry, rerr := l.handleRefusal(refusalErr); retry {
				if _, ok := llmBackoff.NextDelay(); !ok {
					l.logger.Warn("Refusal fallback retry budget exhausted",
						"alias", l.modelRef,
						"attempts", attempt,
					)
					return nil, fmt.Errorf("max retry attempts (%d) reached after refusal fallback: %w", maxAttempts, err)
				}
				l.logger.Info("Retrying turn on refusal fallback model",
					"alias", l.modelRef,
					"attempt", attempt,
					"fallback", l.GetModelOverride(),
				)
				continue
			} else if rerr != nil {
				// Feature off / one-hop give-up: surface the ORIGINAL
				// refusal unchanged.
				return nil, rerr
			}
			return nil, err
		}

		// Admission verdict (sovereign-router-parity leaf 02, Contract
		// C3): a ContextTooSmallError is a REQUEST-size verdict, not
		// alias ill-health — the same body would overflow any
		// smaller-context candidate, so RecordAliasFailure here would
		// cooldown-damage healthy members and rotation could never fix
		// it (every candidate fails the same frozen rule; the
		// ProviderManager gate already refused each one pre-dispatch).
		// NonRetryable: surface verbatim so the caller decides (shrink
		// the request or pick a bigger-context model), mirroring the
		// tier-floor branch below.
		// Leaf 06 (graceful errors): ONE compaction/trim-and-retry
		// attempt runs BEFORE surfacing — the same repair shape the
		// ContextOverflowError branch uses (F-A1). A still-too-small
		// request after the single retry (or a no-firewall test rig)
		// surfaces the original verdict unchanged.
		if llm.IsContextTooSmall(err) {
			if admissionErr, ok := llm.AsContextTooSmall(err); ok {
				l.logger.Warn("request does not fit the model context — surfacing without rotation",
					"provider", admissionErr.ProviderID,
					"model", admissionErr.ModelID,
					"est_input", admissionErr.EstInput,
					"reserve", admissionErr.Reserve,
					"context_limit", admissionErr.ContextLimit,
				)
			}
			if contextTooSmallRetried {
				return nil, err
			}
			contextTooSmallRetried = true
			compacted, trimmed := l.compactForOverflow(ctx, messages)
			if !trimmed {
				return nil, err
			}
			l.logger.Warn("Context too small: compacted context, retrying once",
				"messages_before", len(messages),
				"messages_after", len(compacted),
			)
			messages = compacted
			continue
		}

		// Tier-floor verdict (llm-serving-tiers, errors_tier.go): a
		// *TierFloorError is a CLASSIFIED terminal error (NonRetryable,
		// ErrAllModelsQuotaBlocked family) — the tier policy refused the
		// NEXT rotation hop because it would exceed the configured
		// degradation depth. It must NEVER fall into the generic
		// RecordAliasFailure+RotateToNextModel branch below: that would
		// cooldown-damage healthy members for a policy verdict and
		// amplify the degraded-tier spray the floor exists to bound.
		// No rotation retry: surface the typed error verbatim so the
		// caller decides (relax the tier policy or accept the failure).
		if llm.IsTierFloorError(err) {
			if floorErr, ok := llm.AsTierFloorError(err); ok {
				l.logger.Warn("tier degradation floor reached — surfacing without rotation",
					"provider", floorErr.ProviderID,
					"model", floorErr.ModelID,
					"depth", floorErr.Depth,
					"limit", floorErr.Limit,
					"capability", floorErr.Capability,
				)
			}
			return nil, err
		}

		// Non-rate-limit error: record alias health, then ATTEMPT rotation to
		// the next alias candidate before surfacing the failure. A dead
		// endpoint (connection refused, 5xx) on one member must not fail the
		// turn while healthier members remain — the mid-alias hop of the
		// quota chain (agnes 429 → local down → ollama) lands here. Bounded
		// by the shared backoff budget like every other rotation branch;
		// when rotation is impossible (no alias, single candidate, all
		// quota-blocked) the error returns immediately as before.
		if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
			l.resolver.RecordAliasFailure(l.modelRef, err, servedModel)
			if _, rotateErr := l.resolver.RotateToNextModel(l.modelRef); rotateErr == nil {
				// Endpoint-wait overhaul: the rotation targets a peer
				// that may sit in the SAME timeout-armed endpoint
				// cooldown (endpoint blocks share fate across alias
				// members). Resolve the target BEFORE spending the
				// turn's remaining budget dialing it: when everything
				// is endpoint-blocked, park the turn on the throttle
				// machinery — one lazy-clear prober reconnects while
				// this agent waits parked instead of spraying spurious
				// reconnects. Healthy peers resolve normally and the
				// rotation proceeds unchanged.
				if _, resolveErr := l.resolver.ResolveForAlias(l.modelRef, l.sessionID); errors.Is(resolveErr, llm.ErrAllEndpointsBlocked) {
					l.logger.Warn("All alias candidates endpoint-blocked after timeout: parking turn",
						"alias", l.modelRef,
						"error", err,
					)
					if parked, giveUp := l.parkEndpointBlockedTurn(ctx, l.modelRef, servedModel); parked || giveUp != nil {
						if giveUp != nil {
							return nil, giveUp
						}
						// Parked: scheduled for resume by the TurnParker.
						return nil, ErrTurnParked
					}
					// No parker wired or park refused: keep the
					// historical pass-through below.
				}
				if _, ok := llmBackoff.NextDelay(); !ok {
					l.logger.Warn("Error rotation retry budget exhausted",
						"alias", l.modelRef,
						"attempts", attempt,
					)
					return nil, fmt.Errorf("max retry attempts (%d) reached after rotation: %w", maxAttempts, err)
				}
				l.logger.Info("Rotated to next model after error",
					"alias", l.modelRef,
					"attempt", attempt,
					"error", err,
				)
				continue
			}
		}
		// Timeout-attribute guard (endpoint-wait overhaul): a transport
		// timeout is FailureThrottle-class inside RecordAliasFailure, so a
		// timeout that reaches the surface with the endpoint still blocked
		// means no healthy alias lane remained — a peer prober owns the
		// reconnect window; surface it directly instead of the generic
		// retry-budget error (caller decides; no hot-retry into the
		// blocked endpoint).
		if isTransportTimeout(err) && l.resolver != nil && l.resolver.EndpointBlocked(servedModel) {
			l.logger.Warn("Transport timeout with endpoint cooldown live — surfacing without further retries",
				"alias", l.modelRef,
				"error", err,
			)
			return nil, err
		}
		return nil, err
	}
}

// compactForOverflow drains context through the existing context firewall's
// aggressive-compaction seam (F-A1). It returns the original slice when no
// firewall is wired (a stub chatter in tests) — callers must treat
// trimmed=false as "cannot shrink" and fail honestly rather than retry.

// maxSaturatedOverflowRetries caps the saturated-endpoint backoff retries
// for a small-request context overflow (chain-stability phase-2,
// 2026-09-20, replay-21): llama-server answers HTTP 500 "Context size has
// been exceeded" while CONCURRENT sibling requests fill its server-side KV
// cache even when the request itself fits the window with room to spare.
// Beyond this cap the condition is not transient and the error surfaces.
const maxSaturatedOverflowRetries = 3

// saturatedOverflowRatio is the smallness threshold: a request estimated at
// or below this fraction of the model's context limit cannot itself be the
// cause of an overflow verdict, so the verdict is endpoint saturation.
// Replay-21's failing request sat at ~8% of the limit (2.5k / 32768).
const saturatedOverflowRatio = 0.5

// saturatedOverflowMinTokens is the ABSOLUTE floor for the saturation
// classification: below this token count the request cannot be compacted
// (dropOldContext alone keeps ~5 messages), but there is also nothing a
// retry can wait out that a compaction retry would handle better — more
// importantly, an unparsable-tiny request that overflows signals a broken
// endpoint/limit config, not saturation. Backing off burns turn budget
// against a hopeless condition, so tiny requests skip the saturation path
// and take the historical F-A1 compaction-then-honest-failure route.
const saturatedOverflowMinTokens = 600

// requestIsSmallVersusLimit reports whether the request is small enough —
// relative to the model's context limit — that a provider "context size
// exceeded" verdict must be endpoint saturation rather than a true size
// overflow. The limit comes from the served model config first, then the
// loop's context firewall; with neither, the fallback limit applies. A
// request below saturatedOverflowMinTokens (tiny) is NOT classified as
// saturation: there is nothing transient to wait out and the historical
// F-A1 compaction-then-honest-failure path handles it.
func (l *AgentLoop) requestIsSmallVersusLimit(messages []llm.ChatMessage, servedModel *llm.ModelConfig) bool {
	limit := 0
	if servedModel != nil {
		limit = servedModel.ContextLimit
	}
	if limit == 0 && l.contextFirewall != nil {
		if mc := l.contextFirewall.Config(); mc != nil {
			limit = mc.ContextLimit
		}
	}
	if limit <= 0 {
		limit = llm.FallbackContextLimit
	}
	if limit <= 0 {
		return false
	}
	estimated := llm.EstimateChatTokens(messages)
	return estimated >= saturatedOverflowMinTokens && estimated <= int(float64(limit)*saturatedOverflowRatio)
}

func (l *AgentLoop) compactForOverflow(ctx context.Context, messages []llm.ChatMessage) ([]llm.ChatMessage, bool) {
	if l.contextFirewall == nil {
		return messages, false
	}
	return l.contextFirewall.CompactForOverflow(ctx, messages)
}
