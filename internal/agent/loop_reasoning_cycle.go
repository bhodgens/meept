package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/shadow"
)

// reasoningCycle runs the main reasoning loop with tool execution.
func (l *AgentLoop) reasoningCycle(ctx context.Context, conv *Conversation, conversationID string) (string, error) {
	var totalTokens int
	var cachedTokens int
	var hadToolCalls bool
	var toolCallCount int
	convBudget := l.conversationBudgetViaSeam(ctx)
	if convBudget <= 0 {
		// Seam disabled or no discovered window: today's static path.
		convBudget = l.conversationTokenBudget()
	}
	inWarningZone := false

	// dynamic-tools (branch 03): arm the per-conversation tool-exposure plan
	// when the flag is on. The plan's active set = core always-full + the meta
	// pair + the predicted set (intent-map selection deferred to a follow-up).
	// The plan is stored PER CONVERSATION (episode, design §2.2) and shared
	// with the executor for the §6 row-4 guard. No-op when the flag is off:
	// no plan is armed, the active-set payload scoping never fires, and every
	// path is byte-identical to the legacy.
	if l.schemaModeSet && l.schemaModeCfg.DynamicToolExposure {
		plan := l.ensureExposurePlan(conversationID)
		if plan != nil {
			// bughunt agent-core F-3: the plan rides the TURN CONTEXT, not
			// a shared executor field, so interleaved conversations on one
			// session-long loop are each adjudicated against their own
			// episode's active set.
			ctx = WithExposurePlan(ctx, plan)
		}
	}

	// D-H1 (bughunt 2026-09-04): per-turn cap on duplicate-search rollbacks.
	// The rollback branch `continue`s WITHOUT incrementing the iteration
	// counter, so a model that keeps re-emitting the identical web_search
	// spins the loop forever (iteration decremented on every pass). Allow at
	// most maxDuplicateSearchRollbacks rollbacks per turn; on the next
	// duplicate the call falls through to normal execution where the
	// cycle/no-progress ladder vetoes it.
	searchRollbacks := 0

	// The last chain-of-thought the mlx client promoted into Content
	// (Response.ReasoningPromoted). The give-up paths deliver it LABELLED
	// rather than discarding the only text the model produced (audit finding
	// F78/F80, "the text is never discarded"): the reasoning watchdog's
	// terminate path reads the live response, and the max-iterations path
	// below the loop reads this snapshot.
	var lastPromotedReasoning string

	// Transition to thinking state at the start of the reasoning cycle.
	l.safeTransition(StateThinking, "reasoning_cycle_start", map[string]any{
		"conversation_id": conversationID,
	})

	// Append-only turn prompt (C3): the snapshot is cleared here too (turn
	// END), not just at turn START — a turn that ends mid-tool-loop (guard
	// terminalization, error, park) leaves no frozen render behind for the
	// next turn or a re-entrant cycle on the same loop.
	defer l.clearTurnSnapshot()

	// Frozen lane arming (C3): read the config once per cycle. Flag off =
	// byte-identical legacy path (every branch below keeps the legacy
	// render). turnLegacyMode may be armed mid-cycle by the overflow
	// guardrail (sticky for the rest of the turn).
	l.mu.RLock()
	appendOnlyEnabled := l.config.AppendOnlyPrompt.Enabled
	appendOnlyFallback := l.config.AppendOnlyPrompt.OverflowFallback
	l.mu.RUnlock()

	for iteration := 1; iteration <= l.config.MaxIterations; iteration++ {
		// C-G2 turn lease heartbeat: renew the ctx-carried durable turn
		// lease once per iteration. No lease in ctx (non-chat turns,
		// lease-less stores) returns nil immediately. A renewal failure
		// means the lease was lost to expiry + takeover; abort rather
		// than keep running against a holder that may have taken over.
		if err := renewTurnLeaseFromContext(ctx); err != nil {
			l.logger.Warn("turn lease renewal failed; aborting turn",
				"iteration", iteration,
				"conversation", conversationID,
				"error", err,
			)
			return "", fmt.Errorf("turn lease lost: %w", err)
		}
		// Reset per-iteration tracking
		hadToolCalls = false
		toolCallCount = 0
		// Voice final-reply gate (V1): start a FRESH delta buffer every
		// iteration so tool-planning text can never leak into the sink.
		l.voiceDeltaBeginIteration()

		select {
		case <-ctx.Done():
			return "", ErrContextCancelled
		default:
		}

		// Inject async-rewake signals (hook.async_rewake completions) as
		// system notes so the model wakes and reacts on this iteration.
		l.injectRewakes(conv, conversationID, iteration)

		// Check steering queue before LLM call
		if l.queue != nil {
			if steerMsgs := l.queue.DrainSteering(); len(steerMsgs) > 0 {
				for _, sm := range steerMsgs {
					conv.AddUserMessage(sm.Content)
					l.logger.Info("Steering message injected",
						"conversation", conversationID,
						"source", sm.Source,
						"iteration", iteration,
					)
				}
				l.publishSteeringInjected(conversationID, steerMsgs)
			}
		}

		// Check conversation token budget. A non-positive budget means no cap
		// is configured (budgets are opt-in) — never abort an unconfigured
		// turn at an invented ceiling. Only an explicit positive budget stops.
		if convBudget > 0 && totalTokens >= convBudget {
			l.logger.Warn("Conversation token budget exhausted",
				"total_tokens", totalTokens,
				"budget", convBudget,
				"conversation", conversationID,
			)
			l.safeTransition(StateBudgetExhausted, "budget_exhausted_conversation", map[string]any{
				"used":         totalTokens,
				"total":        convBudget,
				"conversation": conversationID,
			})
			return "I've used my full token budget for this request. Here is what I accomplished so far -- " +
				"please let me know if you'd like me to continue in a follow-up.", ErrConversationBudgetExhausted
		}

		// Check multi-turn budget tracker for wrap-up request
		if l.budgetTracker != nil && l.budgetTracker.IsWrapUpRequested() {
			current, maxTurns, used, total := l.budgetTracker.GetTurnInfo()
			l.logger.Info("Multi-turn budget exhausted, wrapping up",
				"current_turn", current,
				"max_turns", maxTurns,
				"used_tokens", used,
				"total_tokens", total,
				"conversation", conversationID,
			)
			l.safeTransition(StateBudgetExhausted, "budget_exhausted_turns", map[string]any{
				"used":         used,
				"total":        total,
				"conversation": conversationID,
			})
			return "I've completed the maximum number of turns allowed for this session. " +
				"Here's a summary of what was accomplished -- please start a new session if you need further assistance.", nil
		}

		// Warning zone: at 80% of budget, prepare to wrap up. Only meaningful
		// when a positive budget is configured; a zero budget is unlimited.
		if convBudget > 0 && !inWarningZone && float64(totalTokens) >= float64(convBudget)*ConversationBudgetWarningRatio {
			inWarningZone = true
			l.logger.Info("Approaching conversation token budget",
				"total_tokens", totalTokens,
				"budget", convBudget,
				"conversation", conversationID,
			)
		}

		l.logger.Debug("Agent loop iteration",
			"iteration", iteration,
			"max", l.config.MaxIterations,
			"conversation", conversationID,
		)

		// Publish progress: thinking
		l.publishProgress(conversationID, iteration, "thinking", "", totalTokens)

		// Update watchdog heartbeat
		if l.watchdog != nil {
			workerID := l.agentID + ":" + conversationID
			l.watchdog.UpdateHeartbeat(workerID, iteration, StageThinking)
		}

		// Get tool definitions
		var tools []llm.ToolDefinition
		if l.registry != nil {
			tools = l.registry.GetDefinitions()
		}
		// dynamic-tools (branch 03): when a per-conversation exposure plan is
		// armed, ship only the ACTIVE set's full-fidelity definitions (the token
		// saving). The active set = core always-full + the meta pair + promoted
		// tools; it is frozen for the episode and grows append-only on activation
		// (StabilizeToolPrefix keeps the appended prefix byte-identical, §4.3).
		// No plan (feature off) => no filtering, byte-identical legacy.
		if plan := l.exposurePlanFor(conversationID); plan != nil {
			active := plan.Active()
			if len(active) > 0 {
				tools = l.scopeDefinitionsToActive(tools, active)
			}
		}

		// Stabilize tool prefix ordering for cache hit optimization
		if len(tools) > 0 && conv != nil {
			tools = conv.StabilizeToolPrefix(tools)
			if conv.PrefixChanged() {
				l.logger.Debug("prefix cache invalidated", "hash", conv.GetCachePrefixHash())
			}
		}

		// Toolset provenance for shadow-training capture (C-C4): the exact
		// sha256 hash the call records for the toolset this iteration offers.
		iterationToolsetHash := ""
		if !inWarningZone && len(tools) > 0 {
			if h, n := llm.EffectiveToolsetProvenance([]llm.ChatOption{llm.WithTools(tools)}); n > 0 {
				iterationToolsetHash = h
			}
		}

		// Enforce token budget before LLM call to prevent context explosion.
		// Reserve space for tool definitions using accurate token counting.
		// Tool definitions are sent alongside messages but not counted by TruncateByTokens.
		var toolOverhead int
		if len(tools) > 0 {
			// Use actual token counting for tool definitions
			toolOverhead = llm.CountToolDefinitionsTokens(tools, nil) // nil = use heuristic
		} else {
			toolOverhead = 0
		}
		// Context assembler (leaf 03): allocator-derived iteration budget
		// (window-fraction, capped at the History share) when the seam is
		// enabled with a discovered window; 0 = the IterationTokenBudget
		// static, byte-identical to today.
		iterBudget := l.iterationBudgetViaSeam(ctx)
		if iterBudget <= 0 {
			iterBudget = IterationTokenBudget
		}
		effectiveBudget := max(iterBudget-toolOverhead,
			// minimum budget for messages
			2000)
		var messages []llm.ChatMessage

		// --- Append-only turn prompt (contract C3, loop_snapshot.go) ---
		// Mode switch around the legacy render. Frozen mode is armed when
		// the config flag is on AND the turn is still on the frozen lane:
		//   iteration 1: run the legacy render (below) then FREEZE the
		//     exact message list that goes out (freezeTurnPrompt).
		//   iterations 2..N: SKIP TruncateByTokens/GetWindowedMessages;
		//     use snapshot + appended messages only, with
		//     llm.WithFrozenPrompt(true) so the firewall never reduces.
		//   overflow before a frozen dispatch: fallback "rerender" (the
		//     default) arms turnLegacyMode — STICKY for the rest of the
		//     turn — and this iteration re-renders via the legacy path.
		// Flag off (or fallback already armed): today's path, byte-identical.
		l.mu.RLock()
		legacyArmed := l.turnLegacyMode
		l.mu.RUnlock()
		frozenMode := appendOnlyEnabled && !legacyArmed
		// Scored membership selection (contract C8, leaf 05-01): when
		// enabled it REPLACES the windowed membership on whichever path
		// renders this iteration — freeze-time under append-only,
		// GetWindowedMessages replacement under legacy mode. Same
		// SelectBlocks both paths. Flag off = nil = byte-identical.
		l.mu.RLock()
		selectionCfg := l.config.Selection
		l.mu.RUnlock()
		var selectionRun func(msgs []llm.ChatMessage, query string) []llm.ChatMessage
		if selectionCfg.Enabled {
			selectionRun = func(msgs []llm.ChatMessage, q string) []llm.ChatMessage {
				return l.runSelectionMembership(conv, msgs, selectionCfg, q)
			}
		}
		if frozenMode {
			if snap, _ := l.turnSnapshot(); snap != nil {
				// Iteration 2..N under append-only: the frozen prefix
				// stands; skip TruncateByTokens + GetWindowedMessages.
				messages = snap
				// Snapshot appends happen BELOW (assistant/tool-result
				// recording) so the next iteration sees them in the
				// snapshot.
			} else {
				// Iteration 1: legacy render, then freeze below.
				removed := conv.TruncateByTokens(effectiveBudget)
				if removed > 0 {
					l.logger.Debug("Truncated conversation for token budget",
						"removed", removed,
						"budget", effectiveBudget,
						"tool_overhead", toolOverhead,
						"conversation", conversationID,
					)
				}
				windowed := conv.GetWindowedMessages(effectiveBudget)
				if selectionRun != nil {
					messages = selectionRun(windowed, normalizeSelectionQuery(conv.LastUserMessage()))
				} else {
					messages = windowed
				}
			}
		} else {
			// Legacy path (flag off, or sticky rerender fallback armed).
			removed := conv.TruncateByTokens(effectiveBudget)
			if removed > 0 {
				l.logger.Debug("Truncated conversation for token budget",
					"removed", removed,
					"budget", effectiveBudget,
					"tool_overhead", toolOverhead,
					"conversation", conversationID,
				)
			}

			// Get messages for LLM with windowed context to prevent token explosion
			// This preserves system prompt, original user message, and recent context
			// Uses the same effective budget that accounts for tool definition overhead
			windowed := conv.GetWindowedMessages(effectiveBudget)
			if selectionRun != nil {
				messages = selectionRun(windowed, normalizeSelectionQuery(conv.LastUserMessage()))
			} else {
				messages = windowed
			}
		}

		// Break-even observation masking (contract C4, leaf 03-02): the
		// turn-scoped step counter gates the cadence (t mod K' == 0,
		// t > 0); on a cadence step the older-than-K tool observations
		// in THIS dispatch's view are masked per the break-even policy.
		// Under the frozen lane the snapshot standing behind `messages`
		// is re-frozen with the rewritten bytes (masked spans stay
		// masked — one deliberate prefix break, then stable bytes);
		// under the legacy path the rewrite applies to this iteration's
		// windowed view only. Flag-off (Enabled false) never calls
		// Decide — byte-identical.
		l.maybeMaskObservations(&messages, frozenMode)

		// Progressive trigger/apply/epoch tick (contract C6, leaf
		// 04-03): APEC Algorithm 3 order — apply-if-READY first
		// (TryCollect non-blocking, NEVER inside an LLM call), then the
		// tau_hard synchronous fallback, then the tau_soft segment
		// start. Runs BETWEEN iterations, before the dispatch; an apply
		// intentionally forces one prefix break at the NEXT iteration
		// (blocks append; tail shrinks from the front). Flag-off /
		// nil-lane: returns immediately, byte-identical.
		l.progressiveTickWithLease(ctx, conv, l.SessionID())

		// Prefill retry (2026-09-24 8B prose-answer investigation): the
		// unbacked-claims nudge stashes a prefill when the model declines
		// to act; the prefill is prepended as a partial assistant message
		// so the model CONTINUES a tool call instead of writing prose
		// again. Consumed once per nudge; gated LFM-family (the worked
		// exemplar + prefill pair is for models without trained tool-call
		// formats).
		if l.prefillStash != "" {
			messages = append(messages, llm.ChatMessage{
				Role:    llm.RoleAssistant,
				Content: l.prefillStash,
			})
			l.prefillStash = ""
		}

		// PrepareNextTurn hook pipeline (llm-resilience-forest leaf 02;
		// ARCH-AUDIT B1: pipeline was inert — zero production callers).
		//
		// SEAM DECISION: this is the single per-iteration point where (a) the
		// turn's messages are finalized (windowed above), while (b) the model
		// is still mutable — the alias-resolution and GetModelOverride blocks
		// below run AFTER this, so a hook's ModelOverride (routed through the
		// one-shot SetModelOverride seam) is consumed this same iteration.
		// It fires once per iteration, before the LLM call, matching the
		// RunSessionStart/RunSessionEnd nil-guard pattern (loop.go:2058/2123).
		// RunPrepareNextTurn returns no error; hook failures surface as
		// panics, which are recovered here so a broken hook cannot kill the
		// turn (zero-value modification on recovery).
		if l.hookRegistry != nil {
			l.mu.RLock()
			modelRefSnap := l.modelRef
			l.mu.RUnlock()
			turnState := TurnState{
				ConversationID: conversationID,
				Iteration:      iteration,
				Messages:       messages,
				ModelRef:       modelRefSnap,
				TotalTokens:    totalTokens,
			}
			mod := func() (mod TurnModification) {
				defer func() {
					if r := recover(); r != nil {
						l.logger.Error("prepare_next_turn hook panicked; continuing with zero-value modification",
							"panic", r,
							"conversation", conversationID,
							"iteration", iteration,
						)
					}
				}()
				return l.hookRegistry.RunPrepareNextTurn(ctx, turnState)
			}()
			l.applyTurnModification(mod)
		}

		// Apply hook ExtraMessages (if any) to THIS call: prepend the staged
		// pendingHookMessages ahead of the windowed conversation messages,
		// then clear the one-shot staging. Zero pending -> no allocation.
		l.mu.Lock()
		pending := l.pendingHookMessages
		l.pendingHookMessages = nil
		l.mu.Unlock()
		if len(pending) > 0 {
			// FROZEN LANE (leaf 02-append-only/03): with a standing
			// snapshot, hook messages APPEND at the snapshot tail — never
			// prepended mid-list (leaf 02-02's checklist rule). The PII
			// lane's appended-only slice (messages[len(snapshot):]) then
			// covers exactly these messages, so staged hook text still
			// gets the outbound security pass before dispatch.
			frozenHookTail := false
			if frozenMode {
				if _, hash := l.turnSnapshot(); hash != "" {
					frozenHookTail = true
				}
			}
			if frozenHookTail {
				messages = append(messages, pending...)
			} else {
				messages = append(pending, messages...)
			}
		}

		// Inject few-shot examples from shadow training (only on first iteration)
		if iteration == 1 && l.shadowMgr != nil && l.shadowMgr.IsEnabled() {
			messages = l.injectFewShotExamples(ctx, messages, conversationID)
		}

		// Transform-context hook pipeline (wiring-gap leaf 02): the
		// TransformContext registrations (secret-obfuscation, pii-restore)
		// had zero production callers, so the registered security
		// transforms never ran. Fire the pipeline once per reasoningCycle
		// iteration, after the turn's messages are finalized (windowed
		// above, hook messages and few-shot examples appended here) and
		// before the LLM call below. RunTransformContext short-circuits on
		// the first Modified=true hook, so composition to a fixpoint
		// requires repeated passes; cap 5 so a hook that always claims
		// Modified cannot spin the loop (pii_hook_order_test.go pattern).
		//
		// HISTORY NON-MUTATION: messages from conv.GetWindowedMessages are
		// cloned before the first pass. Transform hooks mutate message
		// elements in place (the obfuscation hook writes .Content); without
		// the clone those writes would land in conversation history and
		// placeholders would replace the originals in every later turn.
		// The transform lane shapes what the MODEL sees this iteration
		// only.
		//
		// FROZEN LANE DISCIPLINE (leaf 02-append-only/03-frozen-lanes):
		// under the frozen lane (append-only armed, snapshot standing —
		// iterations 2..N) the fixpoint loop is SKIPPED entirely. The
		// snapshot was fully transformed at freeze (iteration 1, pre-
		// freezeTurnPrompt); re-running would mutate already-frozen bytes
		// and break the byte-stability contract. Appended messages on
		// iterations 2..N are the model's own assistant/tool output — no
		// registered transform declares it must apply to model output
		// (security-transform sanitizes user-role content, which never
		// arrives mid-turn; secret-obfuscation and pii-restore are covered
		// by the PII lane's appended pass below), so the appended tail
		// needs no transform pass. Flag off / legacy fallback: today's
		// per-iteration path, byte-identical.
		skipTransformLane := false
		if frozenMode {
			if _, hash := l.turnSnapshot(); hash != "" {
				skipTransformLane = true
			}
		}
		if !skipTransformLane && l.hookRegistry != nil && len(messages) > 0 {
			messages = cloneMessagesForTransform(messages)
			for pass := range maxTransformFixpointPasses {
				tr := func() (tr ContextTransform) {
					defer func() {
						if r := recover(); r != nil {
							l.logger.Error("transform_context hook panicked; continuing with untransformed messages",
								"panic", r,
								"conversation", conversationID,
								"iteration", iteration,
								"pass", pass,
							)
						}
					}()
					return l.hookRegistry.RunTransformContext(ctx, messages, tools)
				}()
				if !tr.Modified {
					break
				}
				messages = tr.Messages
			}
		}

		// PII pre-LLM masking (agent-boundary-hardening BND-1; master
		// contract C1-C scenario 03(a)): when [security.pii] is enabled and
		// the restore lane is armed, replace detected PII in the CLONED
		// provider-bound message content with [PII:*] tokens minted into
		// THIS session's swap scope — the same-session RestoreOutput at the
		// ScanOutput choke point (loop.go, before reply persistence) then
		// un-masks the model's reply. Runs AFTER the transform lane (the
		// lane's writers own their outputs; masking last wins) and only on
		// the per-iteration clone: stored conversation history keeps the
		// raw text; nothing sessionless is ever minted. Nil/disabled hook
		// or empty loop session -> slice unchanged, byte-identical.
		//
		// SECURITY LANE — NEVER FULLY SKIPPED (leaf 02-append-only/03-
		// frozen-lanes): iteration 1's full pass ran pre-freeze and its
		// output is what the snapshot froze, so iterations 2..N do not
		// re-mask the frozen prefix. But appended messages (assistant/
		// tool-result tails recorded mid-turn) are new provider-bound text
		// that has never been masked, so the lane runs APPENDED-ONLY on
		// iterations 2..N: mask exactly messages[len(snapshot):] (under
		// the frozen path `messages` starts as a turnSnapshot() copy, so
		// anything past the snapshot length is this iteration's append),
		// then splice the masked tail back. The frozen prefix stands
		// byte-stable; the security guarantee never lapses.
		if hook := l.PiiRestoreHook(); hook != nil {
			appendedOnly := false
			var snapLen int
			if frozenMode {
				if snap, hash := l.turnSnapshot(); hash != "" {
					appendedOnly = true
					snapLen = len(snap)
					if snapLen > len(messages) {
						// Defensive: the outbound list can never be
						// shorter than the snapshot it extends (the
						// append sync only grows it). Clamp to no-op
						// rather than slice out of range.
						snapLen = len(messages)
					}
				}
			}
			if appendedOnly {
				if tail := messages[snapLen:]; len(tail) > 0 {
					maskedTail := hook.MaskOutboundScoped(cloneMessagesForTransform(tail), l.SessionID())
					copy(messages[snapLen:], maskedTail)
				}
			} else {
				messages = hook.MaskOutboundScoped(messages, l.SessionID())
			}
		}

		// Freeze point (C3): all render lanes have run (budget, window,
		// prefill stash, hook lane, few-shot, transforms, PII masking) and
		// vision pre-flight below only POPULATES descriptions on messages
		// this list already carries. Iteration 1 under append-only freezes
		// the exact bytes about to be dispatched; iterations 2..N validate
		// snapshot + appends against the model limit before the call.
		if frozenMode {
			if _, hash := l.turnSnapshot(); hash == "" {
				l.freezeTurnPrompt(messages)
				// Baseline for the append sync: the windowed render ALWAYS
				// ends at the conversation's last message, so the count of
				// conversation messages at freeze is the sync cursor — new
				// tail = recorded[cursor:] (assistant/tool/nudges only).
				l.setTurnSnapshotSyncLen(len(conv.GetMessages()))
			} else if err := l.validateSnapshotOverflow(messages); err != nil && appendOnlyFallback == "rerender" {
				// Would-be overflow: sticky fallback — the REST of the
				// turn re-renders via the legacy path (this iteration
				// included, via the mode switch at the render block).
				l.logger.Warn("append-only snapshot would overflow model context; falling back to legacy render for the rest of the turn",
					"error", err,
					"conversation", conversationID,
					"iteration", iteration,
					"fallback", "rerender",
				)
				l.mu.Lock()
				l.turnLegacyMode = true
				l.mu.Unlock()
				removed := conv.TruncateByTokens(effectiveBudget)
				if removed > 0 {
					l.logger.Debug("Truncated conversation for token budget",
						"removed", removed,
						"budget", effectiveBudget,
						"tool_overhead", toolOverhead,
						"conversation", conversationID,
					)
				}
				messages = conv.GetWindowedMessages(effectiveBudget)
			}
		}

		// Vision pre-flight: analyze undescribed images before the main turn.
		// The messages slice is modified in-place — ImageRef.Description fields
		// are populated so the main LLM turn uses the cached descriptions
		// instead of raw image bytes (saves tokens + enables vision on non-vision models).
		//
		// FROZEN LANE DISCIPLINE (leaf 02-append-only/03-frozen-lanes): the
		// iteration == 1 gate IS the frozen-mode skip — descriptions were
		// populated at freeze and ride inside the snapshot bytes; appended
		// messages on iterations 2..N are the model's own assistant/tool
		// output and never carry new user images mid-turn. The explicit
		// frozen-mode guard keeps the lane skipped even if the iteration
		// gate above is ever relaxed.
		runVisionLane := iteration == 1 && needsVisionPreflight(messages) && l.resolver != nil
		if frozenMode {
			if _, hash := l.turnSnapshot(); hash != "" {
				runVisionLane = false
			}
		}
		if runVisionLane {
			visionModels := l.resolver.FindByCapabilities([]string{llm.CapImages})
			if len(visionModels) > 0 {
				visionClient := llm.NewClient(visionModels[0], llm.WithUploadStore(l.uploadStore))
				// Close idle HTTP connections after the pre-flight call so
				// long-lived agent loops don't accumulate transports across
				// many image-bearing turns.
				defer visionClient.Close()
				if err := runVisionPreflight(ctx, messages, visionClient, l.uploadStore, l.logger); err != nil {
					l.logger.Warn("Vision pre-flight completed with errors", "error", err)
				}
			} else {
				l.logger.Warn("Image in message but no vision-capable model configured")
			}
		}

		// Build chat options with resolved inference parameters from agent
		// spec. The constraint options are appended AFTER this iteration's
		// alias resolution below (issue #316): the model-tier sampling gate
		// needs to see the config actually being served, and under
		// multi-provider wiring that config only exists after the resolver
		// picks a member.
		var chatOpts []llm.ChatOption
		// Append-only frozen dispatch (C3): iterations 2..N under the
		// frozen lane stamp the request so the context firewall skips
		// every reducer — the snapshot is already the size-checked,
		// lane-processed render. Iteration 1's freeze carries the same
		// stamp for symmetry (the firewall bypass is a no-op on a
		// just-rendered list; it keeps the option shape uniform).
		if frozenMode {
			chatOpts = append(chatOpts, llm.WithFrozenPrompt(true))
		}
		// In warning zone, don't send tools so the LLM produces a final text response.
		// toolsetChatOptions is the single send point for tool declarations: it
		// attaches WithTools (stamping the toolset provenance hash/count for
		// session-fidelity C-C3) only when tools are actually offered, so a
		// warning-zone/empty turn records hash "" / count 0 and stores no blob.
		if opts := l.toolsetChatOptions(tools, inWarningZone); len(opts) > 0 {
			chatOpts = append(chatOpts, opts...)
			// Executor turns must ACT, not narrate. With tools present and the
			// endpoint opted in (models.json5 tool_choice: "required"), ask for
			// a tool call instead of letting the model answer in prose.
			//
			// Measured 2026-09-13 on the local LFM2.5-8B endpoint: without this
			// a turn "completed" by narrating a finished extraction while
			// running zero tools; with it the same turn calls the tool 5/5.
			// Deliberately narrow - executor role only, never the
			// conversational/reviewer roles, because a forced call on a prose
			// turn produced spurious calls 5/5 in the same measurements.
			if l.spec != nil && l.spec.Role == RoleExecutor {
				chatOpts = append(chatOpts, llm.WithToolChoice(llm.ToolChoiceRequired))
				// LFM-family executor turns ALSO get a first-call prefill
				// (2026-09-24 probes: tool_choice=required honored only
				// 2/5 by the LFM2.5 pair — the model has no trained
				// tool-call format to constrain). The prefill starts the
				// tool call; the model completes it. Only iteration 1:
				// later iterations run the loop's own nudges/prefill
				// retry path.
				if iteration == 1 {
					if hint := l.prefillToolCallHint(); hint != "" {
						chatOpts = append(chatOpts, llm.WithAssistantPrefill(hint))
					}
				}
			}
		}
		if inWarningZone {
			// Inject wrap-up instruction so the LLM summarizes without further tool use
			messages = append(messages, llm.ChatMessage{
				Role:    llm.RoleUser,
				Content: "[system: you are approaching your token budget. provide a final summary of what you've accomplished and any remaining work, without making additional tool calls.]",
			})
		}

		// Resolve alias to get the current model and switch the LLM client
		// Snapshot llmClient under the lock once at the top of this block so
		// the nil check and SwitchModel call use the same pointer (S1-6).
		l.modelMu.Lock()
		llmClientSnap := l.llmClient
		l.modelMu.Unlock()

		if l.modelRef != "" && l.resolver != nil && l.resolver.HasAlias(l.modelRef) {
			modelConfig, err := l.resolver.ResolveForAliasDifficulty(l.modelRef, l.sessionID, l.consumeTurnDifficulty(ctx))
			if err == nil {
				// Issue #316: record the turn's resolved model so the
				// identity fallback (currentModelInfo) works when the
				// concrete client is nil under multi-provider wiring.
				l.setLastResolvedModel(modelConfig)
			}
			if err != nil {
				l.logger.Warn("Alias resolution failed, using default",
					"alias", l.modelRef,
					"error", err,
				)
			} else if sw, ok := modelSwitcherFor(llmClientSnap, l.llm); ok {
				// Switch the LLM client to the resolved model
				l.modelMu.Lock()
				oldModel := sw.Config().ModelID
				if err := sw.SwitchModel(modelConfig); err != nil {
					l.modelMu.Unlock()
					l.logger.Warn("Failed to switch model",
						"agent_id", l.agentID,
						"error", err,
					)
					return "", fmt.Errorf("switch model: %w", err)
				}
				l.modelMu.Unlock()
				l.logger.Info("Agent switched model",
					"agent_id", l.agentID,
					"from_model", oldModel,
					"to_model", modelConfig.ModelID,
					"alias", l.modelRef,
					"reason", "alias_resolution",
				)
			} else {
				// No single client config to retarget (e.g. the daemon wires a
				// ProviderManager, which owns many providers and has no one
				// model to switch). The resolution is NOT dropped: the request
				// carries it per-turn via llm.WithResolvedModel (stamped in
				// chatWithFailoverRaw), and the manager routes that call to the
				// resolved provider/model for this turn only. Reaching here
				// used to be a false "decision discarded" warning.
				l.logger.Debug("Alias resolved; request-scoped model selection will route this call",
					"agent_id", l.agentID,
					"alias", l.modelRef,
					"resolved_model", modelConfig.ModelID,
					"resolved_provider", modelConfig.ProviderID,
				)
			}
		}

		// Apply model override from user's reassignment directive (if set).
		// This takes precedence over alias resolution when a user explicitly
		// requests a specific model for this task/step.
		//
		// PRECEDENCE CONTRACT (explicit, tested): user directive > alias
		// resolution > default ordering. The override works with ANY
		// chatter:
		//   - concrete *llm.Client (or any modelSwitcher): retargeted via
		//     SwitchModel exactly as before, AND the resolved config is
		//     staged so the request ALSO carries llm.WithModelOverride —
		//     belt and suspenders, harmless when they agree.
		//   - ProviderManager (llmClientSnap == nil, the daemon wiring):
		//     the config is staged and carried per-request via
		//     llm.WithModelOverride in chatWithFailoverRaw. Pre-fix this
		//     branch was silently SKIPPED here and the one-shot override
		//     never cleared, so a user naming a model was ignored and the
		//     directive could fire on a LATER turn.
		// Because the directive rides in its own chatOptions channel
		// (WithModelOverride) that requestModelOverride ranks ABOVE the
		// alias channel (WithResolvedModel), the alias option appended
		// later by chatWithFailoverRaw can never demote the user's choice.
		if override := l.GetModelOverride(); override != "" && l.resolver != nil {
			if modelConfig := l.resolver.ResolveRef(override); modelConfig != nil {
				l.mu.Lock()
				l.pendingModelOverrideConfig = modelConfig
				l.mu.Unlock()
				if sw, ok := modelSwitcherFor(llmClientSnap, l.llm); ok {
					l.modelMu.Lock()
					oldModel := sw.Config().ModelID
					err := sw.SwitchModel(modelConfig)
					l.modelMu.Unlock()
					if err == nil {
						l.logger.Info("Applied model override from user directive",
							"agent_id", l.agentID,
							"from_model", oldModel,
							"to_model", modelConfig.ModelID,
							"override_ref", override,
						)
					} else {
						l.logger.Warn("Failed to apply model override, using current model",
							"override_ref", override,
							"error", err,
						)
					}
				} else {
					l.logger.Info("User model override staged for request-scoped delivery",
						"agent_id", l.agentID,
						"override_ref", override,
						"override_provider", modelConfig.ProviderID,
						"override_model", modelConfig.ModelID,
					)
				}
			} else {
				l.logger.Warn("Could not resolve model override reference, using current model",
					"override_ref", override,
				)
			}
			// Clear one-shot override after first application. Persistent overrides
			// (shadow hot-swap) remain until explicitly cleared via ClearModelOverride.
			if !l.IsModelOverridePersistent() {
				l.ClearModelOverride()
			}
		}

		// Agent-spec constraint overrides (temperature/top_p/penalties/
		// stops), built AFTER this iteration's alias resolution + override
		// application so the model-tier gate sees the config actually
		// being served (issue #316 revival precedence: declared model
		// value > agent constraint > model config default).
		chatOpts = append(chatOpts, l.resolveInferenceParams(l.currentModelConfig())...)

		// Resolve effective reasoning config and pass to LLM.
		// Precedence: override > per-turn self-modulated > agent default.
		// AUDIT FIX (D-H2, bughunt 2026-09-04): reasoningOverride is
		// written by Set/ClearReasoningOverride under l.mu (RPC thread:
		// internal/rpc/reasoning.go) — read it under RLock like the
		// sibling reasoningForNextTurn read below, or -race flags it when
		// an override changes mid-turn.
		var reasoningCfg *llm.ReasoningConfig
		l.mu.RLock()
		override := l.reasoningOverride
		reasoning := l.reasoningForNextTurn
		l.mu.RUnlock()
		if override != nil {
			reasoningCfg = override
		} else {
			if reasoning != "" {
				reasoningCfg = &llm.ReasoningConfig{Effort: reasoning}
			} else if l.agentReasoning != nil {
				reasoningCfg = l.agentReasoning.ToReasoningConfig(l.agentReasoning.Effort)
			}
		}
		if reasoningCfg != nil {
			chatOpts = append(chatOpts, llm.WithReasoning(reasoningCfg))
		}

		// Reasoning-watchdog rescue (H3, bughunt 2026-09-08): consume the
		// rescue flag AFTER the reasoning-config block and append
		// DisableThinking here. WithReasoning and DisableThinking both write
		// the single chatOptions.reasoning pointer — last apply wins — so
		// appending BEFORE WithReasoning (the old position) let a
		// reasoning-configured agent re-enable thinking and re-fail the
		// rescue every time. Consumed on use; a rescue that still yields a
		// reasoning-only reply terminates via the reasonWatchRescued latch.
		l.mu.Lock()
		rescueNext := l.reasonWatchRescueNext
		l.reasonWatchRescueNext = false
		l.mu.Unlock()
		if rescueNext {
			chatOpts = append(chatOpts, llm.DisableThinking())
		}

		// Stream assistant text deltas to subscribed clients while the
		// model generates. The callback accumulates the full text and
		// publishes throttled agent.progress events (stage "streaming")
		// carrying text_so_far; the GUI renders it as a live preview
		// until the final chat_message arrives.
		var streamAccumulated string
		// scopes-3 audit finding A: the accumulator resets on the first delta
		// of a NEW attempt (epoch bumped by handleRefusal when the fallback
		// retry is armed), so the refused attempt's partial tokens never
		// precede the fallback text in the published preview.
		streamAcc := newStreamAccumulator(l)
		// Snapshot the OPTIONAL voice sink per reasoning iteration. The
		// daemon arms it before RunOnce; a nil snapshot keeps the chat lane
		// byte-identical. The helper swallows panics so a dead sink can
		// never fail the LLM call (CT6).
		voiceDelta := l.voiceDeltaForwarder()
		// H14c streaming-attempt ledger: the last attempt index whose
		// deltas carried text into the sink. When the transport rotates
		// to a FRESH attempt (provider rotation, transient re-dial, B-03
		// resume), that attempt re-sends the whole answer from scratch —
		// every prefix the dead attempt already streamed is retracted
		// before the new attempt's deltas arrive, so the caller never
		// hears prefix + prefix + answer. chatWithFailoverRaw stamps its
		// loop-local attempt index into voiceDeltaAttempt before each
		// attempt's stream; single-attempt paths never move the index and
		// the retraction stays inert.
		lastAttempt := 0
		streamOnDelta := func(delta string) error {
			// Stall-clock re-arm: a received delta proves the OPEN LLM
			// call is still producing tokens, so a long streamed answer
			// is never mistaken for a provider stall (progress-based
			// watchdog, 2026-12-02). No-op for unregistered workers.
			if l.watchdog != nil {
				if wid := workerIDFromContext(ctx); wid != "" {
					l.watchdog.NoteLLMProgress(wid)
				}
			}
			// H14c attempt ledger: chatWithFailoverRaw stamps the attempt
			// index it delivered this delta on (deltaAttempt.Load, set by
			// its rotation loop before each attempt's stream). An index
			// change means the transport RESTARTED generation — the dead
			// attempt's streamed first-sentence prefix is retracted
			// before the fresh attempt's deltas arrive (its stream re-sends
			// the whole answer; without the retraction the caller hears
			// prefix + prefix + answer).
			if at := l.voiceDeltaAttempt.Load(); int(at) != lastAttempt {
				lastAttempt = int(at)
				l.voiceDeltaRetractStreamed()
			}
			streamAccumulated = streamAcc.observe(delta)
			l.publishStreamDelta(conversationID, iteration, &streamAccumulated)
			voiceDelta(delta)
			return nil
		}

		response, err := l.chatWithFailoverRaw(ctx, messages, streamOnDelta, chatOpts...)
		if errors.Is(err, ErrTurnParked) {
			// Parked turn (tree 03 leaf 02): chatWithFailoverRaw parks a
			// ThrottleBackoffError and returns ErrTurnParked — the turn ends
			// here with an empty reply and no error. The StateQuotaWait /
			// "throttle_wait" transition already fired inside
			// parkThrottledTurn; the TurnParker resumes the turn later.
			return "", nil
		}
		if err != nil {
			// Check for TTSR abort — retry with rule content injected.
			// On mid-stream rule match, the LLM output violated a guardrail.
			// We prepend the rule as a system reminder and retry.
			if abortErr, ok := errors.AsType[*llm.StreamAbortedError](err); ok {
				l.logger.Info("TTSR abort detected, retrying with rule injection",
					"iteration", iteration,
					"rule", abortErr.RuleName,
				)
				// Prepend rule as system reminder and retry the chat call
				// within the same reasoning iteration
				ruleReminder := fmt.Sprintf("[TT-SR RULE TRIGGERED: %s]\n%s", abortErr.RuleName, abortErr.RuleBody)
				messagesWithRule := append([]llm.ChatMessage{
					{Role: llm.RoleSystem, Content: ruleReminder},
				}, messages...)

				l.logger.Debug("Retrying after TTSR abort with rule injection",
					"iteration", iteration,
					"rule", abortErr.RuleName,
				)

				response, err = l.chatWithFailover(ctx, messagesWithRule, chatOpts...)
				if errors.Is(err, ErrTurnParked) {
					// Parked during the TTSR retry (tree 03 leaf 02) —
					// same parked semantics as the main call above.
					return "", nil
				}
				if err != nil {
					// Check if it's still a TTSR abort (rule triggered again)
					// This can happen if the retry also violates. We allow one
					// retry to absorb the rule; if it happens again, skip and continue.
					if errors.As(err, &abortErr) {
						l.logger.Warn("TTSR rule triggered again after injection, skipping retry",
							"rule", abortErr.RuleName,
							"iteration", iteration,
						)
						// Fall through to handle no-content response
						response, err = l.chatWithFailover(ctx, messages, chatOpts...)
						// AUDIT FIX H1 (bughunt 2026-09-03): chatWithFailover
						// returns ErrTurnParked after a successful throttle park.
						// The first TTSR retry (above) handles that; this third
						// call must too — without it a parked turn fell into the
						// empty-response error branch, so the caller saw a
						// failure AND the parker would later re-run the same
						// turn (double execution).
						if errors.Is(err, ErrTurnParked) {
							// Parked during the TTSR third call — same parked
							// semantics as the main call and first retry.
							return "", nil
						}
						if err != nil {
							l.logger.Error("LLM call failed after TTSR retry",
								"iteration", iteration,
								"error", err,
							)
							return "", fmt.Errorf("LLM call failed after TTSR retry: %w", err)
						}
						if response == nil || response.Content == "" {
							l.logger.Warn("LLM returned empty response after TTSR retry",
								"iteration", iteration,
							)
							return "", fmt.Errorf("LLM returned empty response after TTSR retry")
						}
					} else {
						l.logger.Error("LLM call failed",
							"iteration", iteration,
							"error", err,
						)
						return "", fmt.Errorf("LLM call failed: %w", err)
					}
				}
			} else {
				// D4/D8 (tree 03 leaf 02): a ThrottleBackoffError is
				// provider load-shedding, not a dead model — the agent
				// loop must NOT rotate, must NOT call RecordAliasFailure
				// (alias health tracks model failure, not throttling).
				// The turn PARKS on the BackoffPlan schedule via
				// parkThrottledTurn: on success the turn ends with an
				// empty reply and NO error (the caller sees a parked, not
				// failed, turn; the StateQuotaWait/"throttle_wait"
				// transition records the park). The D8 give-up error
				// surfaces when the wait exceeds MaxWait. With no parker
				// wired, the tree-02 pass-through is kept verbatim.
				if throttleBackoffErr, ok := errors.AsType[*llm.ThrottleBackoffError](err); ok {
					if parked, giveUp := l.parkThrottledTurn(ctx, throttleBackoffErr); parked || giveUp != nil {
						if giveUp != nil {
							return "", giveUp
						}
						// Parked: return an empty reply. The deferred
						// state handling downstream treats nil err as a
						// completed turn; the parked transition above
						// already carries the throttle_wait reason.
						return "", nil
					}
					l.logger.Warn("Provider throttled: returning park-capable error without rotation",
						"provider", throttleBackoffErr.ProviderID,
						"model", throttleBackoffErr.ModelID,
						"retry_at", throttleBackoffErr.RetryAt,
						"attempt", throttleBackoffErr.Attempt,
					)
					return "", err
				}

				// D8 give-up from an inner failover call (tree 03 leaf 02):
				// a ThrottleGiveUpError is terminal and non-retryable —
				// surface it verbatim WITHOUT the StateError/recovery path
				// (which would reset to Idle and absorb the error).
				if giveUpErr, ok := errors.AsType[*llm.ThrottleGiveUpError](err); ok {
					return "", giveUpErr
				}

				l.logger.Error("LLM call failed",
					"iteration", iteration,
					"error", err,
				)
				l.safeTransition(StateError, "llm_call_failed", map[string]any{
					"error":     err.Error(),
					"iteration": iteration,
				})
				l.persistCurrentState("llm_call_failed")
				handled := l.handleErrorBasedOnState(fmt.Errorf("LLM call failed: %w", err))
				if handled != nil {
					// Fallback: attempt one state-based recovery action
					// (e.g., reset Error→Idle, surface Blocked to user,
					// or revive ToolWaiting). Recovery absorbs the error
					// STATE-side (next turn starts clean), but the caller
					// must still learn this turn FAILED: returning ("", nil)
					// here made job workers mark no-op turns as success.
					return "", l.attemptStateRecovery(handled)
				}
				return "", nil
			}
		}
		// Clear per-turn reasoning after the LLM call consumes it.
		l.mu.Lock()
		l.reasoningForNextTurn = ""
		l.mu.Unlock()
		// Track token usage. C3/M1: ADD this response's provider
		// TotalTokens to the running turn total for LastTurnTokens, and
		// its per-field breakdown (Prompt/Completion/Total/Cached/
		// Reasoning/CacheCreation) to LastTurnUsage, so the per-turn
		// token gate sees the cumulative count on every tool call (not
		// the last call's snapshot) and the step-job envelope carries
		// the structured breakdown (issue #492). A zero Usage is absent
		// and is ignored. The response's CostUSD accumulates the same
		// way so a multi-call tool loop sums every call's cost for
		// LastTurnCostUSD.
		if response != nil {
			l.recordTurnProviderUsage(response.Usage)
			l.recordTurnCostUSD(response.CostUSD)
		}
		totalTokens += response.Usage.TotalTokens
		cachedTokens += response.Usage.CachedTokens

		// Emit after-provider-response event with cache data
		if l.eventEmitter != nil {
			// Tier signaling bridge (llm-serving-tiers leaf 01, Contract
			// C3): the ProviderManager stamps llm_tier /
			// llm_tier_degraded / llm_tier_depth into the response's
			// metadata when the tier gate is enabled + signal_degraded;
			// bridge the keys onto the per-step event surface so
			// agent_progress consumers can show "served by degraded
			// tier". A nil/disabled-gate response carries no metadata and
			// the fields ride zero-valued (feature-off posture unchanged).
			tier, tierDegraded, tierDepth := tierMetadataFromResponse(response)
			l.eventEmitter.EmitWithFields(ctx, AgentEvent{
				Type:           AgentEventAfterProviderResponse,
				ConversationID: conversationID,
				Iteration:      iteration,
				Data: AfterProviderResponseData{
					ModelID:         response.Model,
					ResponseTokens:  response.Usage.TotalTokens,
					CachedTokens:    response.Usage.CachedTokens,
					LLMTier:         tier,
					LLMTierDegraded: tierDegraded,
					LLMTierDepth:    tierDepth,
				},
			})
		}

		// Record budget usage for multi-turn tracking
		if l.budgetTracker != nil {
			l.budgetTracker.RecordUsage(response.Usage.TotalTokens)
		}

		// Record usage in hierarchical budget tracker (additive; runs in parallel).
		// "default" is the loop's single phase; per-phase routing IDs
		// (leaf 03) only apply when the hierarchy is driven by the
		// orchestrator's plan phases.
		if l.budgetHierarchy != nil {
			l.budgetHierarchy.RecordUsage(response.Usage.TotalTokens, "default")
		}

		// Publish token usage event
		tier, tierDegraded, tierDepth := tierMetadataFromResponse(response)
		l.publishTokenUsage(conversationID, totalTokens, tier, tierDegraded, tierDepth)

		// Snapshot a promoted chain-of-thought for the give-up paths. The
		// reply is about to be re-asked for visible output (the watchdog
		// nudge ladder and the reasoning-only nudge below both `continue`),
		// and this response is out of scope once the loop exits — without
		// the snapshot the max-iterations path has nothing to deliver.
		if response.ReasoningPromoted {
			lastPromotedReasoning = response.Content
		}

		// Reasoning retention (voice lane): when an OPT-IN reasoning sink
		// rides this turn's context, capture the response's separate-
		// channel reasoning. Runs on every successful /chat response so
		// the LAST iteration (the final reply) wins. No sink present =
		// no-op, byte-identical to the pre-retention behavior.
		if sink := reasoningSinkFromContext(ctx); sink != nil {
			sink.Capture(response.Reasoning)
		}

		// Per-iteration persistence seam (session-fidelity C-C2): remember
		// this response's separate-channel reasoning + response clock for the
		// assistant message about to be appended, so turn persistence can
		// stamp the iteration/final row. Tool-call responses record at the
		// AddAssistantMessageWithToolCalls site (after duplicate-search
		// rollback can pop earlier messages and shift the ordinal); non-tool
		// responses record here, where the single assistant append follows.
		if !response.HasToolCalls() {
			recordAssistantTurnMeta(conv, response)
		}

		// Case 1: LLM returned tool calls
		if response.HasToolCalls() {
			// Voice final-reply gate (V1): this iteration produced tool
			// calls, not the final reply. Discard its buffered chatter so
			// it can never reach the voice sink.
			l.voiceDeltaDiscard()
			hadToolCalls = true
			toolCallCount = len(response.ToolCalls)

			// Leaf 07 guard: duplicate web_search rollback. Pre-exec check —
			// if the exact same search args were already executed within the
			// rollback window, pop the last assistant+tool pair from the
			// in-memory conversation and re-sample the SAME iteration (the
			// iteration counter is NOT incremented; the for-loop's `continue`
			// with `iteration` unchanged achieves this). DESIGN CHOICE: we pop
			// from the in-memory Conversation via RemoveLast() rather than
			// marking a compaction entry because the duplicate pair has not
			// been persisted yet — persistence happens after turn completion,
			// so removing it here keeps the session-store parent chain intact
			// (nothing was ever written for this pair) and no orphaned tool
			// result is left dangling without its assistant message.
			if l.guards.DuplicateSearchRollback && len(response.ToolCalls) == 1 &&
				response.ToolCalls[0].Function.Name == "web_search" {
				argsHash := HashToolCall("web_search", response.ToolCalls[0].Function.Arguments)
				if l.searchRollbk.ShouldRollback(argsHash) {
					// D-H1 (bughunt 2026-09-04): cap rollbacks per turn. Without
					// the cap the `iteration--` + `continue` below re-samples the
					// same iteration forever when the model repeats the identical
					// search. Past the cap, fall through to normal execution —
					// the cycle detector / no-progress ladder veto the repetition.
					if searchRollbacks >= maxDuplicateSearchRollbacks {
						l.logger.Warn("Duplicate web_search rollback cap reached, executing normally",
							"conversation", conversationID,
							"iteration", iteration,
							"args_hash", argsHash[:8],
							"rollbacks", searchRollbacks,
						)
					} else {
						l.logger.Info("Duplicate web_search detected, rolling back for free re-sample",
							"conversation", conversationID,
							"iteration", iteration,
							"args_hash", argsHash[:8],
						)
						// Remove the just-added assistant tool-call message plus
						// any trailing tool results from the previous pair.
						for conv.LastMessage() != nil && conv.LastMessage().Role != llm.RoleUser {
							conv.RemoveLast()
						}
						// The for-loop's post statement would normally increment
						// the iteration counter on continue; decrement first so
						// the re-sample happens on the SAME iteration number
						// (rollback must not consume iteration budget).
						searchRollbacks++
						iteration--
						continue // re-sample, same iteration number
					}
				}
			}

			// Add assistant message with tool calls
			recordAssistantTurnMeta(conv, response)
			conv.AddAssistantMessageWithToolCalls(response.Content, response.ToolCalls)

			// Publish agent action event
			l.publishAction(conversationID, iteration, response.ToolCalls)

			// Capture tool-use interaction for shadow training
			if l.shadowMgr != nil && l.shadowMgr.IsEnabled() {
				modelID := ""
				if l.llmClient != nil {
					modelID = l.llmClient.Config().ModelID
				}
				routingPath := l.deriveRoutingPath()
				l.wg.Add(1)
				go func(convID string, msgs []llm.ChatMessage, resp *llm.Response, mid, route, toolsetHash string) { //nolint:gosec // G118: goroutine intentionally outlives request context — background shadow-training capture after the turn's ctx is cancelled
					defer l.wg.Done()
					defer func() {
						if r := recover(); r != nil {
							l.logger.Warn("shadow capture panicked", "error", r)
						}
					}()
					l.shadowMgr.CaptureToolInteraction(
						context.Background(),
						convID,
						msgs,
						resp,
						mid,
						route,
						shadow.WithCaptureToolsetHash(toolsetHash),
					)
				}(conversationID, messages, response, modelID, routingPath, iterationToolsetHash)
			}

			// Build tool names for progress
			var toolNames strings.Builder
			for i, tc := range response.ToolCalls {
				if i > 0 {
					toolNames.WriteString(", ")
				}
				toolNames.WriteString(tc.Function.Name)
			}

			// Anti-hallucination ledger: record which tools this turn
			// actually attempted, so the final-text return path can
			// contrast execution-action claims ("Created file X") against
			// real executions.
			l.mu.Lock()
			if l.turnToolCalls == nil {
				l.turnToolCalls = make(map[string]int)
			}
			for _, tc := range response.ToolCalls {
				l.turnToolCalls[tc.Function.Name]++
				// Selection edit/write classifier seam (context-engineering
				// leaf 05-01): the id -> name map feeds the latest-edit
				// protected-set tracking.
				RegisterSelectionToolCall(tc.ID, tc.Function.Name)
			}
			l.mu.Unlock()

			// Publish progress: executing tools
			l.publishProgress(conversationID, iteration, "executing", toolNames.String(), totalTokens)

			// Update watchdog heartbeat for executing stage
			if l.watchdog != nil {
				workerID := l.agentID + ":" + conversationID
				l.watchdog.UpdateHeartbeat(workerID, iteration, StageExecuting)
			}

			// Execute tools
			l.safeTransition(StateToolExecuting, "tool_calls_received", map[string]any{
				"tool_count": len(response.ToolCalls),
				"iteration":  iteration,
			})
			results := l.executeToolCalls(ctx, response.ToolCalls)

			// dynamic-tools (branch 03): a successful tool_view promotes the viewed
			// tool into the episode's active set (append-only), so the next LLM
			// call ships its full schema. The meta pair is always active, so a
			// model that lost the prediction set recovers via search->view (§2.3).
			for i, tc := range response.ToolCalls {
				if tc.Function.Name != "tool_view" {
					continue
				}
				if i < len(results) && results[i] != nil {
					l.activateViewedTool(conversationID, tc, results[i].Success)
				}
			}

			// Record file-modifying tool calls for verification tracking (Tree 01 Leaf 03).
			if l.verificationTracker != nil {
				for _, tc := range response.ToolCalls {
					filePath := extractFilePathFromToolCall(tc)
					l.verificationTracker.RecordToolCall(tc.Function.Name, filePath)
				}
			}

			// Plan 4.2: Check for permission denied errors and set requires_approval designation.
			// C1 defense (bughunt 2026-09-08): nil slots (defensive shape —
			// positional integrity is enforced by the executor) are skipped.
			for _, result := range results {
				if result == nil {
					continue
				}
				if !result.Success && strings.Contains(result.Error, "permission denied") {
					l.safeTransition(StateBlocked, "permission_denied", map[string]any{
						"tool":      result.ToolCallID,
						"iteration": iteration,
					})
					l.updateSessionDesignation(session.DesignationRequiresApproval, "Blocked: action requires approval", "high")
					// Plan 4.3: Send notification for approval request
					if l.notificationPublisher != nil {
						l.notificationPublisher.PublishTaskNotification("", l.agentID, "warning", "Action Requires Approval", "A tool call was blocked and requires your approval")
					}
					break
				}
			}
			// Leaf 07 guard: normalized no-progress ladder. Composes with
			// (does not replace) the byte-level cycle detector above.
			// NOTE: guard nudges DEFER user-message injection until AFTER
			// the tool-result loop below — inserting a user message between
			// the assistant tool_calls entry and its tool results produces
			// assistant(tool_calls)→user(nudge)→tool(result), which strict
			// providers (GLM/Qwen/OpenAI/Anthropic) reject with HTTP 400
			// (bughunt round-2 HIGH-1). Veto/abort paths must still flush
			// deferred nudges as synthetic tool results so no tool call
			// dangles (HIGH-2).
			pendingNudges := 0
			// pendingRepeat* carries a repeat-error-breaker refusal (if any)
			// out of this guard loop; the turn terminalizes AFTER the tool
			// results are recorded in the conversation (see below).
			pendingRepeatRefusal, pendingRepeatTool := "", ""
			for _, tc := range response.ToolCalls {
				// nudgeInFlight records that the no-progress ladder flagged
				// THIS call as a repeat at/over its warn threshold, i.e. the
				// corrective nudge has been earned (and is injected below,
				// after the tool results). The cycle abort is gated on it so
				// the nudge always gets its chance first: a run of identical
				// calls aborts only after the ladder has had a nudge delivered
				// and the model repeated the identical call again.
				nudgeInFlight := false
				// Leaf 07 guard: normalized no-progress ladder. Composes with
				// (does not replace) the byte-level cycle detector above.
				if l.noProgress != nil {
					switch l.noProgress.Track(tc.Function.Name, tc.Function.Arguments,
						l.guards.NoProgressWarnAt, l.guards.NoProgressVetoAt) {
					case GuardWarn:
						// F-A3: the nudge only lands if the per-turn
						// budget for this class has room. Past the cap
						// the nudge is dropped entirely (the ladder's
						// veto path still terminates the turn).
						if l.consumeNudgeBudget(nudgeClassNoProgress) {
							l.logger.Warn("No measurable progress on repeated calls, nudging",
								"tool", tc.Function.Name,
								"conversation", conversationID,
							)
							pendingNudges++
							nudgeInFlight = true
						} else {
							l.logger.Warn("No-progress nudge suppressed by per-turn class cap",
								"tool", tc.Function.Name,
								"conversation", conversationID,
							)
						}
					case GuardVeto:
						l.logger.Warn("No-progress veto",
							"tool", tc.Function.Name,
							"consecutive_vetoes", l.noProgress.ConsecutiveVetoes(),
							"conversation", conversationID,
						)
						if l.noProgress.ConsecutiveVetoes() >= l.guards.GracefulAfterVetoes {
							// Graceful termination with partial results.
							l.safeTransition(StateCompleted, "guards_graceful_termination", map[string]any{
								"iteration":    iteration,
								"reason":       "no_progress_vetoes",
								"conversation": conversationID,
							})
							flushDeferredToolResults(conv, response.ToolCalls, results, pendingNudges)
							return "I stopped because my recent actions were repeating without measurable progress. " +
								"Here is what I accomplished so far -- please provide more specific guidance if you'd like me to continue.", nil
						}
						// Inject veto nudge AFTER the tool results (see
						// NOTE); subject to the same F-A3 class cap.
						if l.consumeNudgeBudget(nudgeClassNoProgress) {
							pendingNudges++
							nudgeInFlight = true
						}
					}
				}

				// Leaf 07 guard: record completed web_search args for
				// duplicate-rollback detection (post-exec observation).
				if l.searchRollbk != nil && tc.Function.Name == "web_search" {
					l.searchRollbk.Observe(HashToolCall("web_search", tc.Function.Arguments))
				}

				cycleAbort, repeats := l.cycleDetector.recordCall(tc.Function.Name, tc.Function.Arguments)
				// Repeat-identical-error breaker (tool-boundary-hardening
				// leaf 02): a refusal result produced by executeToolCalls
				// means this identical input already exhausted its failure
				// budget. The breaker's terminalization takes precedence
				// over the cycle abort: the breaker is cross-generation
				// evidence the input is DOOMED, not merely repeated. The
				// return is deferred (pendingRepeat*) until after the tool
				// results are recorded in the conversation (HIGH-2: no
				// dangling tool_call_id), by breaking out of the guard loop
				// below. Any other calls in this batch already ran; their
				// results are still recorded.
				if repeatRefusal := repeatBreakerRefusal(tc, results); repeatRefusal != "" {
					l.logger.Warn("Repeat-error breaker exhausted, terminalizing turn",
						"iteration", iteration,
						"tool", tc.Function.Name,
						"conversation", conversationID,
					)
					pendingRepeatRefusal, pendingRepeatTool = repeatRefusal, tc.Function.Name
					break
				}
				// The nudge gets its chance first: with the ladder present,
				// abort only on a call the ladder has already flagged as a
				// repeat (its nudge for that call is flushed below, and any
				// earlier iteration of the same run has already delivered
				// one). Without the ladder there is nothing to yield to.
				if cycleAbort && (l.noProgress == nil || nudgeInFlight) {
					// Cycle detected - abort with an explanation, not a bare
					// guard error: the terminal error carries the tool name
					// and the repeat count and still wraps ErrCycleDetected,
					// so callers can classify it while the user and the next
					// agent can see WHY the turn stopped.
					l.logger.Warn("Cycle detected, aborting loop",
						"iteration", iteration,
						"tool", tc.Function.Name,
						"repeats", repeats,
					)
					// Flush synthetic tool results first: the assistant
					// tool_calls entry is already in the conversation, and
					// returning with unanswered calls poisons every later
					// provider call on this conversation (HIGH-2).
					flushDeferredToolResults(conv, response.ToolCalls, results, pendingNudges)
					exhaustMsg := fmt.Sprintf("I detected I was repeating the same action (%s) %d times in a row and stopped to avoid getting stuck. "+
						"Please provide more specific guidance or clarify what you'd like me to do.", tc.Function.Name, repeats)
					return exhaustMsg, cycleAbortError(tc.Function.Name, repeats)
				}
			}

			// Add tool results to conversation with adaptive compression.
			// As we consume more of the conversation budget, compress tool results more aggressively.
			dynamicToolBudget := ToolResultMaxTokens
			if convBudget > 0 && totalTokens > 0 {
				ratio := 1.0 - float64(totalTokens)/float64(convBudget)
				if ratio < 0 {
					ratio = 0
				}
				dynamicToolBudget = max(int(float64(ToolResultMaxTokens)*ratio),
					// minimum readable result size
					600)
			}
			// Per-result declared floor consultation (tool-result-budget leaf
			// 01): tools implementing tools.ResultSizer declare a minimum
			// token budget; the loop lifts the per-result budget to that
			// floor, capped at ToolResultMaxTokens. One budget value flows
			// to BOTH the compression pipeline and ToCompressedJSON so they
			// always agree.
			// Apply compression to tool results if enabled
			if l.compressionPipeline != nil {
				for i, result := range results {
					// Get tool name from the corresponding tool call
					var toolName string
					var output string
					if i < len(response.ToolCalls) {
						toolName = response.ToolCalls[i].Function.Name
					}
					// Per-result floor: the pipeline DESTRUCTIVELY rewrites
					// result.Result, so it must run at the same lifted
					// budget ToCompressedJSON will use — otherwise a
					// ResultSizer-declared tool's digest is LLM-compressed
					// to the decayed dynamic budget before the floor ever
					// applies (tool-result-budget leaf 01 review fix).
					pipelineBudget := dynamicToolBudget
					if i < len(response.ToolCalls) {
						pipelineBudget = resultBudgetFor(l.registry, dynamicToolBudget, toolName)
					}
					// Extract output from Result field (could be string or map)
					if s, ok := result.Result.(string); ok {
						output = s
					} else if m, ok := result.Result.(map[string]any); ok {
						if out, ok := m["output"].(string); ok {
							output = out
						}
					}
					if output != "" && len(output) > 500 {
						compressedResult, err := l.compressionPipeline.CompressToolResult(ctx, toolName, output, pipelineBudget)
						if err == nil {
							result.Result = compressedResult
						} else {
							l.logger.Debug("Compression pipeline failed, using fallback", "error", err)
						}
					}
				}
			}
			// Digest-at-entry (20261202-context-engineering leaf 03-03):
			// when [agent.tool_digest] is enabled, outputs over the token
			// threshold are digested BEFORE the legacy budget path and the
			// ORIGINAL goes to the spill service; the fence content below
			// becomes digest + recall pointer (pointer INSIDE the fence —
			// AddToolResult wraps unchanged). Flag-off (zero config, no
			// spill service) is byte-identical: this block is skipped.
			tdCfg := l.config.ToolDigest.Normalized()
			type digestOverride struct {
				toolCallID string
				content    string // digest + pointer, replaces output below
			}
			var digestOverrides map[string]digestOverride
			if tdCfg.Enabled && l.toolDigestSpill != nil && conversationID != "" {
				digestOverrides = make(map[string]digestOverride)
				for _, result := range results {
					if result == nil {
						continue
					}
					var raw string
					if s, ok := result.Result.(string); ok {
						raw = s
					} else if m, ok := result.Result.(map[string]any); ok {
						if out, ok := m["output"].(string); ok {
							raw = out
						}
					}
					if !ShouldDigestToolOutput(raw, tdCfg.ThresholdTokens) {
						continue
					}
					pointer, spillErr := l.toolDigestSpill.Spill(ctx, conversationID, raw)
					if spillErr != nil {
						// Spill is best-effort: a failed spill keeps the
						// legacy truncation path (never digest without a
						// recall affordance).
						l.logger.Warn("tool digest spill failed, keeping legacy truncation",
							"conversation", conversationID,
							"tool_call_id", result.ToolCallID,
							"error", spillErr)
						continue
					}
					digestOverrides[result.ToolCallID] = digestOverride{
						toolCallID: result.ToolCallID,
						content:    RenderDigestWithPointer(DigestToolOutput(raw), pointer),
					}
				}
			}

			// Add tool results to conversation with security boundary markers.
			// Each result corresponds positionally to response.ToolCalls[i].
			for i, result := range results {
				// C1 defense (bughunt 2026-09-08): a nil slot must not
				// panic the loop, but skipping it entirely would break
				// assistant-tool_calls/tool-result pairing (a dangling
				// tool_call_id gets HTTP-400-rejected by strict providers
				// on the next iteration). Synthesize a skipped-error
				// result for response.ToolCalls[i] by position instead.
				if result == nil {
					var orphanID string
					if i < len(response.ToolCalls) {
						orphanID = response.ToolCalls[i].ID
					} else {
						orphanID = fmt.Sprintf("unknown-tool-call-%d", i)
					}
					result = &ExecutionResult{
						ToolCallID: orphanID,
						Success:    false,
						Error:      "skipped: no execution result was produced for this tool call",
					}
				}
				// Per-result budget: the decayed dynamic budget lifted to the
				// tool's declared floor (registry lookup; nil/unknown tool ->
				// unchanged). resultBudgetFor is a file-scope helper because
				// the local `tools` slice in this function shadows the tools
				// package; the compression pipeline call above ALREADY runs
				// at the same lifted pipelineBudget, and this ToCompressedJSON
				// budget is computed identically, so both consumers always
				// agree (tool-result-budget leaf 01).
				var budget int
				if i < len(response.ToolCalls) {
					budget = resultBudgetFor(l.registry, dynamicToolBudget, response.ToolCalls[i].Function.Name)
				} else {
					budget = dynamicToolBudget
				}
				output := result.ToCompressedJSON(budget)
				toolName := "unknown"
				if i < len(response.ToolCalls) {
					toolName = response.ToolCalls[i].Function.Name
				}
				if l.securityOrch != nil {
					output = l.securityOrch.WrapToolOutput(toolName, output)
					// Propagate taint label into the tracker so downstream
					// policy checks (e.g., shell_exec sink) can detect tainted
					// data flowing through the conversation.
					if result.TaintLabel != "" {
						l.securityOrch.RecordToolTaint(result.ToolCallID, toolName, output, result.TaintLabel)
					}
				}
				// Digest-at-entry override (leaf 03-03): a digested result
				// renders digest + recall pointer as the fence content —
				// AddToolResult wraps it exactly like any other output, so
				// the fence bytes stay byte-identical in shape and the
				// pointer lives INSIDE the fence.
				if ov, ok := digestOverrides[result.ToolCallID]; ok {
					output = ov.content
				}
				conv.AddToolResult(result.ToolCallID, output)
				// Masking step counter (context-engineering 03-02): one step
				// per recorded observation, both lanes.
				l.bumpTurnStepCount()

				// Learning capture: record per-tool-call research trajectories
				// for LoRA training data. Non-blocking on errors; warn only.
				// Tool allowlist is enforced inside CaptureRecorder.Configure.
				if l.learningCapture != nil {
					userQuery := conv.LastUserMessage()
					if err := l.learningCapture.RecordResearch(ctx, conversationID, userQuery, toolName, output); err != nil {
						l.logger.Warn("learning capture failed", "error", err)
					}
				}
			}

			// Deliver deferred guard nudges AFTER the tool results so the
			// assistant(tool_calls)→tool(result) pairing is never broken by
			// an interleaved user message (bughunt round-2 HIGH-1).
			for range pendingNudges {
				conv.AddUserMessage("[system: no measurable progress; change approach.]")
			}

			// Append-only snapshot sync (C3): everything the conversation
			// recorded this iteration — the assistant tool_calls entry, the
			// tool results, any guard nudges — is appended at the snapshot
			// tail in the same order, so iteration N+1's frozen list is
			// exactly iteration N's list plus these messages (no re-render,
			// no re-window). No-op when frozen mode never armed this turn.
			if frozenMode {
				recorded := conv.GetMessages()
				if _, hash := l.turnSnapshot(); hash != "" && len(recorded) > 0 {
					prevLen := l.turnSnapshotSyncLen()
					if newTail := recorded[prevLen:]; len(newTail) > 0 {
						l.appendTurnMessages(newTail...)
						l.setTurnSnapshotSyncLen(len(recorded))
					}
				} else if hash != "" {
					l.setTurnSnapshotSyncLen(len(recorded))
				}
			}

			// Masking step counter (C4, leaf 03-02): the tool results
			// appended above are one masking STEP — increment at the
			// same place the appendTurnMessages sync runs so the
			// cadence (t mod K' == 0) counts observations, not
			// reasoning-only iterations.
			l.bumpTurnStepCount()

			// Repeat-error-breaker terminalization (tool-boundary-hardening
			// leaf 02): pendingRepeat* was set in the guard loop above when
			// the breaker refused a call whose identical-input failure
			// budget was spent. The refusal result is now recorded in the
			// conversation (no dangling tool_call_id, HIGH-2 by
			// construction); set the terminal state and end the turn with
			// the breaker's honest summary instead of another model round.
			if pendingRepeatRefusal != "" {
				l.safeTransition(StateError, "repeat_error_breaker_exhausted", map[string]any{
					"tool":      pendingRepeatTool,
					"iteration": iteration,
				})
				return pendingRepeatRefusal, repeatExhaustedError(pendingRepeatTool, pendingRepeatRefusal)
			}

			// Publish agent result event
			l.publishResult(conversationID, iteration, results)

			// Publish iteration completed event
			l.publishIteration(conversationID, iteration)
			l.publishTurnEndEvent(ctx, conversationID, iteration, hadToolCalls, toolCallCount, response.Usage.TotalTokens, response.Usage.CachedTokens, "tool_calls")

			// Transition to processing result after tool execution
			successCount := 0
			failCount := 0
			for _, r := range results {
				if r.Success {
					successCount++
				} else {
					failCount++
				}
			}
			l.safeTransition(StateProcessingResult, "tools_completed", map[string]any{
				"success_count": successCount,
				"failure_count": failCount,
				"iteration":     iteration,
			})

			// Check if any tool requested termination (no LLM follow-up needed)
			shouldTerminate := false
			for _, result := range results {
				if result.Terminate {
					shouldTerminate = true
					break
				}
			}
			if shouldTerminate {
				l.logger.Debug("Tool requested termination, skipping LLM follow-up",
					"conversation", conversationID,
					"iteration", iteration,
				)
				l.safeTransition(StateCompleted, "tool_requested_termination", map[string]any{"iteration": iteration})
				l.persistCurrentState("tool_requested_termination")
				// Terminating-tool reply guard: the raw tool dump this
				// lane returns bypasses the loop seam's reply guard
				// (RunOnceWithParts never sees it), so classify and —
				// on a trip — run the SAME bounded rewrite-nudge
				// retry right here (one bounded extra reasoning
				// cycle, not one model call). A terminating tool does
				// not re-enter the cycle on its own, so this seam owns
				// the one rewrite (applyTerminateReplyGuard; budget
				// terminateGuardRetried, reset per turn). A rewrite
				// that PARKS returns "" with the StateQuotaWait
				// transition already recorded — the parked-turn
				// contract (empty reply, nil error) propagates.
				return l.applyTerminateReplyGuard(ctx, conv, conversationID, l.buildTerminateResponse(results)), nil
			}

			// Continue loop for LLM to process tool results
			continue
		}

		// Leaf 07 guard: reasoning-only watchdog. Track consecutive turns
		// with reasoning tokens but no visible text and no tool calls.
		if l.reasonWatch != nil {
			// A promotion-marked response counts as NO visible text: the mlx
			// client promoted the whole chain-of-thought into Content so the
			// turn is not read as an empty response (finding F59), but that is
			// a last-resort answer, not model output. Counting it as text made
			// this watchdog unfireable, so a thinking-only model could ride to
			// completion with its raw reasoning as the user-visible answer —
			// no streak, no nudge, and no disable-thinking rescue ever firing
			// (audit finding F78/F80). The promoted text is not discarded: the
			// nudge ladder below re-asks the model for visible output, and the
			// give-up path returns the promoted text LABELLED when nothing
			// better ever arrives.
			l.reasonWatch.RecordTurn(
				strings.TrimSpace(response.Content) != "" && !response.ReasoningPromoted,
				response.HasToolCalls(),
				len(strings.Fields(response.Reasoning)), // approx tokens; cheap proxy
			)
			if l.reasonWatch.Breach(l.guards.ReasoningTokenCap, l.guards.ReasoningStreakTurns) {
				l.mu.Lock()
				breached := l.reasonWatchStreakBreach
				l.reasonWatchStreakBreach = true
				l.mu.Unlock()
				if breached {
					// Second breach: one disable-thinking rescue turn
					// before terminating. Reasoning-only replies are the
					// signature failure of thinking-mode local models
					// (LFM2.5 on mlx_lm): thinking is ON by default in
					// their templates, and the entire reply lands in
					// reasoning_content with nothing visible. Retrying
					// the same call re-fails; disabling thinking for the
					// next call forces visible output or a tool call.
					// If the rescue also breaches, terminate — the model
					// genuinely cannot answer.
					l.mu.Lock()
					rescued := l.reasonWatchRescued
					l.reasonWatchRescued = true
					// streakBreach stays true: a reasoning-only reply from
					// the rescue turn is an immediate breach of the new
					// streak, and rescued=true makes that terminate.
					l.mu.Unlock()
					if !rescued {
						l.logger.Warn("Reasoning-only streak breached twice, retrying with thinking disabled",
							"iteration", iteration,
							"conversation", conversationID,
						)
						conv.AddAssistantMessage("[reasoning-only turn]")
						conv.AddUserMessage("[system: you have produced thinking but no visible output twice. respond NOW with either your answer as visible text or a tool call. do not think silently.]")
						l.reasonWatchRescueNext = true
						continue
					}
					l.logger.Warn("Reasoning-only streak breached after disable-thinking rescue, terminating gracefully",
						"iteration", iteration,
						"conversation", conversationID,
					)
					l.safeTransition(StateCompleted, "guards_reasoning_watchdog_terminate", map[string]any{
						"iteration":    iteration,
						"conversation": conversationID,
					})
					msg := "I stopped after extended thinking without producing output. " +
						"Here is what I have so far -- please provide more specific guidance if you'd like me to continue."
					// The model DID produce text; it just never left its
					// reasoning channel (mlx shape: the client promoted the
					// chain-of-thought into Content). Deliver it LABELLED
					// rather than throwing away the only text the model made:
					// a legitimate answer is not discarded, and a
					// chain-of-thought is still never passed off as an ordinary
					// answer (audit finding F78/F80).
					if response.ReasoningPromoted {
						msg = labelledReasoningOnly(msg, response.Content)
					}
					return msg, nil
				}
				// First breach: inject nudge forcing a textual/tool response.
				l.logger.Warn("Reasoning-only streak breached, nudging for substantive response",
					"iteration", iteration,
					"streak", l.reasonWatch.Streak(),
					"conversation", conversationID,
				)
				conv.AddAssistantMessage("[reasoning-only turn]")
				conv.AddUserMessage("[system: you have been thinking without producing output. provide your answer as visible text or make a tool call now.]")
				continue
			}
			l.mu.Lock()
			l.reasonWatchStreakBreach = false
			l.mu.Unlock()
		}

		// Record response for convergence detection
		if l.convergenceDetector.recordResponseFor(conversationID, response.Content, false) {
			// Convergence detected - abort with helpful message
			l.logger.Warn("Convergence detected, aborting loop",
				"iteration", iteration,
			)
			exhaustMsg := "I noticed my responses were converging without making new progress. " +
				"Please provide more specific guidance or clarify what you'd like me to do."
			return exhaustMsg, ErrConvergenceDetected
		}

		// Hallucination detection: analyze LLM output for fabricated claims,
		// fabricated references, contradictions, and impossible responses.
		if l.hallucinationDetector != nil {
			var conversationHistory []string
			for _, msg := range messages {
				if msg.Role == llm.RoleAssistant || msg.Role == llm.RoleUser {
					conversationHistory = append(conversationHistory, msg.Content)
				}
			}
			hallResult := l.hallucinationDetector.Analyze(response.Content, conversationHistory)
			l.hallucinationDetector.RecordHistory(response.Content)
			if hallResult.ShouldRecover {
				l.logger.Warn("Hallucination detected, requesting self-correction",
					"iteration", iteration,
					"conversation", conversationID,
					"score", hallResult.Score,
					"indicators", len(hallResult.Indicators),
				)
				// Add the hallucinated response as assistant message, then inject
				// a correction prompt so the LLM can self-correct on next iteration.
				conv.AddAssistantMessage(response.Content)
				var indicatorDescs []string
				for _, ind := range hallResult.Indicators {
					indicatorDescs = append(indicatorDescs, fmt.Sprintf("- [%s] %s", ind.Type, ind.Description))
				}
				correctionPrompt := "[system: Your previous response contains potential inaccuracies that need correction:\n" +
					strings.Join(indicatorDescs, "\n") +
					"\n\nPlease verify your claims against available evidence and provide a corrected response. " +
					"If you referenced files or symbols, confirm they exist before asserting changes.]"
				conv.AddUserMessage(correctionPrompt)

				// Publish iteration completed event
				l.publishIteration(conversationID, iteration)
				l.publishTurnEndEvent(ctx, conversationID, iteration, hadToolCalls, toolCallCount, response.Usage.TotalTokens, response.Usage.CachedTokens, "hallucination_correction")
				continue
			}
		}

		// A FinishReason of "stop" is the model's terminal signal: the turn
		// must end in THIS iteration rather than looping on a content nudge.
		// Blank final text falls through to the final-text return path
		// (RunOnce's speak routing skips blank text, preserving the C3
		// no-notify contract). One carve-out: a blank response that carries
		// substantive reasoning is a reasoning-only turn — the exact pattern
		// the reasoning watchdog above exists to police — so it keeps the
		// nudge ladder instead of terminating (see
		// TestGuards_ReasoningWatchdog_Integration).
		//
		// A promotion-marked reply (mlx shape: Response.ReasoningPromoted, i.e.
		// the client moved the whole chain-of-thought into Content) is handled
		// as reasoning-only, not as text: `reasoningOnlyPromoted` below sends it
		// through the SAME nudge ladder as blank content. That is deliberate
		// twice over — the ladder is what gives the watchdog above its streak
		// (and its disable-thinking rescue is the only thing that ever unsticks
		// a model living in its reasoning channel), and the promoted text is
		// not model output, so it must not ride to completion as the answer.
		// It is not thrown away either: the watchdog's give-up path returns it
		// LABELLED as reasoning-only output when no visible answer ever arrives
		// (audit finding F78/F80).
		contentBlank := strings.TrimSpace(response.Content) == ""
		reasoningOnlyPromoted := !contentBlank && response.ReasoningPromoted && !response.HasToolCalls()
		// terminalBlankStop is defense-in-depth: since the empty-
		// completion hardening (internal/llm client.go), the client never
		// returns a blank completion as success — it retries in-budget and
		// surfaces ErrEmptyResponse (an alias failure → rotation) instead.
		// This branch now only fires for shapes the parser cannot see
		// (e.g. provider-specific fields mapped after parse).
		terminalBlankStop := contentBlank &&
			response.FinishReason == "stop" &&
			strings.TrimSpace(response.Reasoning) == ""
		if (contentBlank && !terminalBlankStop) || reasoningOnlyPromoted {
			l.logger.Warn("LLM returned no visible content, nudging for more information",
				"iteration", iteration,
				"conversation", conversationID,
				"reasoning_promoted", reasoningOnlyPromoted,
			)
			// Add a nudge message and continue the loop
			if reasoningOnlyPromoted {
				conv.AddAssistantMessage("[reasoning-only turn]")
				conv.AddUserMessage("[system: your reply arrived as thinking only, with no visible answer. respond NOW with your answer as visible text or a tool call. do not think silently.]")
			} else {
				conv.AddAssistantMessage("[empty response - waiting for content]")
				conv.AddUserMessage("[system: Your response was empty. Please provide a substantive answer or explanation. If you intended to use tools, include tool calls in your response.]")
			}
			continue
		}

		// Case 2: LLM returned text response (no tool calls) - check for follow-ups
		// Check follow-up queue before returning
		if l.queue != nil {
			if followMsgs := l.queue.DrainFollowUp(); len(followMsgs) > 0 {
				// Voice final-reply gate (H14c): this text iteration is a
				// FOLLOW-UP candidate, not the authoritative final reply.
				// Retract any mid-stream early flush it already aired so
				// its chatter never stays in the daemon's StreamSink.
				l.voiceDeltaDiscard()
				// CRITICAL: Add assistant response BEFORE follow-up
				// so the LLM sees "its answer -> follow-up question" as context
				conv.AddAssistantMessage(response.Content)

				for _, fm := range followMsgs {
					conv.AddUserMessage(fm.Content)
					l.logger.Info("Follow-up message injected",
						"conversation", conversationID,
						"source", fm.Source,
						"iteration", iteration,
					)
				}
				l.publishFollowUpInjected(conversationID, followMsgs)
				continue // Loop back for another LLM turn
			}
		}

		l.logger.Info("Agent loop complete",
			"iterations", iteration,
			"conversation", conversationID,
		)

		// Publish progress: complete
		l.publishProgress(conversationID, iteration, "complete", "", totalTokens)

		// Publish iteration completed event
		l.publishIteration(conversationID, iteration)
		l.publishTurnEndEvent(ctx, conversationID, iteration, hadToolCalls, toolCallCount, response.Usage.TotalTokens, response.Usage.CachedTokens, "end_turn")

		// Analyze response quality if response analyzer is configured
		if l.responseAnalyzer != nil && response.Content != "" {
			quality := l.responseAnalyzer.Analyze(response.Content, response.Usage.TotalTokens)
			if l.logger != nil {
				l.logger.Debug("Response quality analysis",
					"conversation", conversationID,
					"well_formed", quality.WellFormed,
					"is_lazy", quality.IsLazy,
					"has_code_blocks", quality.HasCodeBlocks,
					"token_count", quality.TokenCount,
				)
			}
			// quality var consumed above via structured log fields
		}

		// Capture interaction for shadow training
		if l.shadowMgr != nil && l.shadowMgr.IsEnabled() {
			modelID := ""
			if l.llmClient != nil {
				modelID = l.llmClient.Config().ModelID
			}
			routingPath := l.deriveRoutingPath()
			// Use context.Background() to match the CaptureToolInteraction call
			// above (line ~1951): the reasoningCycle context will be cancelled
			// when the loop returns, but shadow capture is best-effort and
			// should outlive the request (S1-9).
			l.wg.Add(1)
			go func(convID string, msgs []llm.ChatMessage, resp *llm.Response, mid, route, toolsetHash string) { //nolint:gosec // G118: goroutine intentionally outlives request context — background shadow-training capture after the turn's ctx is cancelled
				defer l.wg.Done()
				defer func() {
					if r := recover(); r != nil {
						l.logger.Warn("shadow capture panicked", "error", r)
					}
				}()
				l.shadowMgr.CaptureInteraction(context.Background(),
					convID,
					msgs,
					resp,
					mid,
					route,
					shadow.WithCaptureToolsetHash(toolsetHash),
				)
			}(conversationID, messages, response, modelID, routingPath, iterationToolsetHash)
		}

		l.safeTransition(StateGeneratingResponse, "generating_response", map[string]any{"iteration": iteration})

		// Anti-hallucination contract (e2e run 7 rkl3Th): the model's FINAL
		// text claims file side-effects but this turn emitted ZERO file-tool
		// calls — the quantized model narrated success it never produced
		// (the step "completed" with a fabricated report; hello.txt never
		// existed). Don't fail the turn: nudge ONCE with an explicit
		// tool-use instruction so the model either executes for real or
		// retracts. After the nudge, return the text (possibly annotated) —
		// repeated nudges against a model that cannot emit tool calls would
		// burn the iteration budget against a documented capability ceiling.
		// F-A3: "once" is now enforced structurally — the per-turn class
		// budget (maxNudgesPerClassPerTurn) caps this nudge; past the cap
		// the step terminalizes with an honest failure instead of feeding
		// more context to the ladder (27 same-class nudges observed on ONE
		// step in the 2026-09-18 e2e).
		if l.unbackedSideEffectClaims(response.Content) && !l.turnExecutedFileTools() {
			if iteration < l.config.MaxIterations && l.consumeNudgeBudget(nudgeClassUnbackedClaims) {
				l.logger.Warn("Unbacked file side-effect claims with zero tool executions, nudging for real tool use",
					"iteration", iteration,
					"conversation", conversationID,
				)
				conv.AddAssistantMessage(response.Content)
				conv.AddUserMessage("[system: Your response claims you created or modified files, but this turn executed no tools — those claims are unverified. Do NOT describe file operations: use the file_write tool to actually perform them, or state plainly that the work is not done. Reports must only cite evidence from real tool executions.]")
				// Prefill retry (2026-09-24 8B prose-answer investigation):
				// the nudge alone repeats against a model that does not
				// believe it can act (live probes: "the functionality to
				// create a file is not available in the provided tools";
				// tool_choice=required honored only 2/5). For LFM-family
				// models, the retried call CONTINUES from a half-written
				// tool call — measured 1/1: the prefill continuation
				// produced the complete, correct call. Consumed by the
				// messages build at the top of the loop.
				modelID, providerID := l.currentModelInfo()
				if isLFMFamilyModel(modelID, providerID) {
					if hint := l.prefillToolCallHint(); hint != "" {
						l.prefillStash = hint
					}
				}
				l.publishIteration(conversationID, iteration)
				continue
			}
			// No iteration budget left OR nudge class cap spent: do not
			// append another nudge. Chain-stability fix (phase-2 run,
			// 2026-09-20, replay-01/47): the exhausted budget used to FAIL
			// the step outright, so the user received a bare "nudge budget
			// exhausted" chain error and the model's actual analysis was
			// discarded — on turns (analyze/answer/report) whose
			// deliverable is the text itself, not a file side-effect. The
			// honest-failure form is reserved for turns whose PROMPT
			// demanded a file deliverable (the run-7 fabrication shape —
			// deliverableClaimGuard). Otherwise deliver the final text
			// LABELLED unverified: the claim-vs-reality gap is preserved,
			// the budget discipline holds (no more nudges), and the answer
			// reaches the user.
			if l.nudgeBudgetExhausted(nudgeClassUnbackedClaims) {
				if !l.deliverableClaimsFileEffect() {
					l.logger.Warn("Unbacked file side-effect claims persist after nudge cap; delivering labelled response (turn deliverable is not a file effect)",
						"conversation", conversationID)
					// C1 (bughunt 2026-12-04): this return kills a
					// non-authoritative generation WITHOUT running
					// voiceDeltaCommit, so any H14c early-flushed prefix
					// must be retracted here (exactly-once contract:
					// every kill path emits the control-edge retraction).
					l.voiceDeltaRetractIfStreamed()
					return "[unverified: no tools were executed this turn] " + response.Content, nil
				}
				l.logger.Warn("Unbacked file side-effect claims persist after nudge cap; terminalizing step with honest failure",
					"conversation", conversationID)
				return "", fmt.Errorf("%w: repeated unbacked claims; giving up this step", ErrNudgeBudgetExhausted)
			}
			// Leaf 02 (20261121-interactive-usability, P0-4a): the turn
			// reached its final iteration claiming file side-effects with
			// ZERO file-tool executions and no budget left to nudge. The
			// old behavior annotated the reply and let the step APPROVE on
			// narration alone (probe B, task-...0007: guard nudged, model
			// re-claimed, heuristic approved, zero files anywhere). When
			// the prompt's DELIVERABLE is the file effect, narration is
			// the run-7 fabrication shape: fail the step honestly — the
			// same posture the exhausted-budget branch above already
			// takes. Non-deliverable turns keep the labelled delivery
			// (their text IS the product).
			if l.deliverableClaimsFileEffect() {
				l.logger.Warn("Unbacked file side-effect claims with zero tool executions and no iteration budget; failing the step honestly",
					"conversation", conversationID)
				return "", fmt.Errorf("%w: claimed file changes without executing tools; giving up this step", ErrNudgeBudgetExhausted)
			}
			l.logger.Warn("Unbacked file side-effect claims with zero tool executions; no iteration budget to nudge, annotating response",
				"conversation", conversationID)
			// C1 (bughunt 2026-12-04): kill path bypassing
			// voiceDeltaCommit — retract the H14c aired prefix first
			// (see the budget-exhausted labelled return above).
			l.voiceDeltaRetractIfStreamed()
			return "[unverified: no tools were executed this turn] " + response.Content, nil
		}
		// Announced-action termination guard (routing-smoke rig,
		// 2026-09-18): the model ENDS the turn on a promise of future
		// work ("Let me examine the project structure.") with zero tool
		// executions this turn — the inverse of the run-7 fabrication.
		// The step then approved on that narration alone. Same remedy
		// as the run-7 guard: nudge ONCE so the model either performs
		// the announced action with real tools or answers from what it
		// actually has. Same budget discipline: no nudge without
		// iterations left; annotate instead of fabricating success.
		if l.terminatesOnAnnouncedAction(response.Content) && !l.turnExecutedAnyTools() {
			if iteration < l.config.MaxIterations && l.consumeNudgeBudget(nudgeClassAnnouncedAction) {
				l.logger.Warn("Turn ends on announced-but-unexecuted action with zero tool executions, nudging",
					"iteration", iteration,
					"conversation", conversationID,
				)
				conv.AddAssistantMessage(response.Content)
				conv.AddUserMessage("[system: Your response announces work you have not done (\"let me examine…\", \"I'll check…\") and this turn executed no tools. Do NOT end your turn on a promise: either perform the action with the available tools now, or answer the user's question directly from what you already know or already retrieved. A response that only promises future work is not a completed task.]")
				l.publishIteration(conversationID, iteration)
				continue
			}
			// F-A3: nudge class cap spent (and iterations remain) — stop
			// feeding the ladder and terminalize with an honest failure.
			if l.nudgeBudgetExhausted(nudgeClassAnnouncedAction) {
				l.logger.Warn("Announced-but-unexecuted action persists after nudge cap; terminalizing step with honest failure",
					"conversation", conversationID)
				return "", fmt.Errorf("%w: repeated announced-but-unexecuted actions; giving up this step", ErrNudgeBudgetExhausted)
			}
			l.logger.Warn("Turn ends on announced-but-unexecuted action; no iteration budget to nudge, annotating response",
				"conversation", conversationID)
			// C1 (bughunt 2026-12-04): kill path bypassing
			// voiceDeltaCommit — retract the H14c aired prefix first
			// (see the budget-exhausted labelled return above).
			l.voiceDeltaRetractIfStreamed()
			return "[incomplete: the turn ended on planned-but-unexecuted work] " + response.Content, nil
		}
		// Voice final-reply gate (V1/V2): this is the authoritative final
		// text (no tool calls, no follow-up). Commit THIS iteration's
		// buffered remainder deltas to the sink. The FIRST COMPLETE
		// SENTENCE already streamed mid-generation through the
		// forwarder's early flush (H14c): the talk loop registers the
		// first-sentence boundary while the model is still generating,
		// making the token-level retraction genuinely
		// mid-generation-capable. Tool-planning iterations were discarded
		// at their tool-call branch (their early-flush latch never fires —
		// the buffer resets before any terminator can flush); earlier
		// final-text candidates that were nudged re-enter the loop and
		// re-arm a fresh buffer. A machine-shaped reply RETRACTS its
		// streamed prefix (the adapter's clear/gen machinery retires the
		// aired audio) WITHOUT consuming the latch;
		// RunVoiceSpokenRewriteRetry re-arms and re-enters, so the
		// corrected reply commits its own clean text exactly once.
		l.voiceDeltaCommit(response.Content)

		// C3/M1: the terminal report is deliberately a no-op —
		// recordTurnProviderUsage has already accumulated the true sum
		// as each response arrived, so it is visible both to the gate
		// during tool execution and here at return. Calling the seam
		// keeps the terminal report point explicit without clobbering
		// the accumulated value on re-entrant cycles.
		l.recordTurnTotal(totalTokens)
		return response.Content, nil
	}

	// Max iterations reached
	l.logger.Warn("Max iterations reached",
		"max", l.config.MaxIterations,
		"conversation", conversationID,
	)

	l.safeTransition(StateMaxIterations, "max_iterations_reached", map[string]any{
		"max_iterations": l.config.MaxIterations,
		"conversation":   conversationID,
	})

	exhaustMsg := "I've reached the maximum number of reasoning steps for this turn. " +
		"Here is what I have so far -- please let me know if you'd like me to continue."
	// The "the text is never discarded" half of the promoted-reasoning
	// contract (audit finding F78/F80) has to hold on THIS give-up path too: a
	// turn that spent its whole iteration budget re-asking a thinking-only
	// model for visible output still carries the only text the model produced,
	// LABELLED, through the same helper the watchdog terminate path uses.
	// Without it the generic wrap-up sentence replaced the promoted
	// chain-of-thought (wave-3 finding).
	exhaustMsg = labelledReasoningOnly(exhaustMsg, lastPromotedReasoning)
	return exhaustMsg, ErrMaxIterationsReached
}
