package agent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
)

// throttleParkNotice is the user-facing copy for a throttle-parked turn
// (01-safety/05, gate T8): a park must never surface as an empty success.
// It names the cause (provider rate limiting) and the next action
// (automatic resume; resend if the reply never arrives).
const throttleParkNotice = "Your message is queued: the model provider is rate-limiting requests. " +
	"It will run automatically when the throttle clears -- no action is needed. " +
	"If the reply never arrives, resend your message."

// RunOnce processes a single user turn through the full reasoning loop.
// This is a convenience wrapper for callers that have no multimodal parts.
func (l *AgentLoop) RunOnce(ctx context.Context, userMessage, conversationID string) (response string, err error) {
	response, err = l.RunOnceWithParts(ctx, userMessage, nil, conversationID)
	if errors.Is(err, ErrTurnParked) {
		// H1 sentinel contract (daemon AgentJobProcessor + machine
		// consumers): step-job/autonomous turns detect a park via the
		// ("", nil) shape plus the loop's StateQuotaWait predicate --
		// keep that boundary byte-identical for them.
		if tools.AutonomousFromContext(ctx) {
			return "", nil
		}
		// Gate T8 (01-safety/05): a CHAT turn must surface the park as a
		// distinct actionable notice, never an empty success. The chat
		// handler maps the exact notice to a parked terminal.
		//
		// Injected-clock exception (tree 03 leaf 02 pin
		// TestAgentLoop_ThrottleBackoffParksTurn): a loop driven on an
		// INJECTED clock is a scheduler/harness lane that owns park
		// detection itself (state predicate + parker schedule asserts)
		// -- the ("", nil) sentinel stays for it. Chat lanes run on the
		// wall clock and never inject one.
		l.mu.RLock()
		injectedClock := l.nowFunc != nil
		l.mu.RUnlock()
		if injectedClock {
			return "", nil
		}
		return throttleParkNotice, nil
	}
	return response, err
}

// stripVoiceContextStamp removes the daemon voice lane's clock-stamp
// prefix ("[Context: current date/time is ...] ", injected at the
// loopTurnRunner seam in internal/daemon/voice_employee.go) from a turn's
// prompt text. The stamp is MODEL-FACING scaffolding only — the LLM
// request message must carry it (that is the feature), but every DERIVED
// field built from the prompt (turnUserPrompt, the learning capture's
// intent, the reflection trajectory's UserInput) must receive the RAW
// spoken prompt: deliverableFileEffectRe is ^-anchored, so a stamped
// prompt never matched the file-deliverable shape and fabricated file
// claims on voice turns took the labelled branch instead of the honest
// failure (C-3, 2026-11-11 bughunt). The exact prefix shape is duplicated
// here DELIBERATELY: the two packages cannot share a constant without an
// import cycle (internal/daemon imports internal/agent), and the pin test
// in each package keeps them in lockstep. A prompt that merely CONTAINS a
// bracketed line mid-text is untouched — only the leading prefix strips.
//
// StripVoiceContextStamp is the exported pin seam for the daemon package's
// lockstep test (the daemon cannot import agent's test files); the
// unexported wrapper below is what the loop itself calls.
func StripVoiceContextStamp(prompt string) string {
	const stampPrefix = "[Context: current date/time is "
	if !strings.HasPrefix(prompt, stampPrefix) {
		return prompt
	}
	_, rest, ok := strings.Cut(prompt, "] ")
	if !ok {
		return prompt
	}
	return rest
}

// stripVoiceContextStamp is the in-package call site (RunOnceWithParts
// turn capture and the derived-field snapshots).
func stripVoiceContextStamp(prompt string) string {
	return StripVoiceContextStamp(prompt)
}

// Voice clock-stamp producer marker (C-6, 2026-11-11 bughunt): the daemon's
// voice turn runner (internal/daemon/voice_employee.go) stamps the turn
// context via WithVoiceClockStamp so RunOnceWithParts knows the turn's
// leading clock text is PRODUCER scaffolding, not user-authored content.
// Trust follows the producer's declaration, never the content shape — a
// chat-lane caller who pre-stamps their own prompt gets no seam (their
// bracketed line is escaped inside the boundary like any other user text).
type voiceClockStampCtxKey struct{}

// WithVoiceClockStamp marks a turn whose prompt carries the daemon's voice
// clock stamp as a LEADING prefix. stamp must be the exact rendered stamp
// ("[Context: current date/time is <Mon 2006-01-02 15:04 (UTC-07:00)>] ").
// The loop validates the shape (security.IsVoiceContextStampShape) before
// trusting it outside the boundary.
func WithVoiceClockStamp(ctx context.Context, stamp string) context.Context {
	return context.WithValue(ctx, voiceClockStampCtxKey{}, stamp)
}

func voiceClockStampFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	stamp, ok := ctx.Value(voiceClockStampCtxKey{}).(string)
	if !ok || !intsecurity.IsVoiceContextStampShape(stamp) {
		return "", false
	}
	return stamp, true
}

// RunOnceWithParts processes a single user turn through the full reasoning loop,
// optionally carrying multimodal content parts (e.g. image attachments).
// When parts is non-empty the underlying ChatMessage is created via
// Conversation.AddUserMessageWithParts so that provider serializers emit
// native image blocks.
func (l *AgentLoop) RunOnceWithParts(ctx context.Context, userMessage string, parts []llm.ContentPart, conversationID string) (response string, err error) {
	// In-flight turn marker (bughunt 2026-11-23 residual 5b): the scoped-loop
	// caches (ChatHandler.scopedChatLoop, Dispatcher.scopedSessionLoop) defer
	// closing a stale loop while this flag is set, so a workingDir change
	// mid-turn can never Close() a loop with a live turn on it. Parked turns
	// clear the flag on return and re-set it when the resume re-enters here —
	// a parked loop is safe to close (nothing is executing on it).
	l.isActive.Store(true)
	defer l.isActive.Store(false)
	// C5/leaf 11: compress.saved fires once at this turn's terminal boundary
	// (delta since last publish; zero delta publishes nothing).
	defer l.publishCompressSaved()
	// C2: the one-shot prefix applies only to this RunOnce, then clears,
	// even if the turn returns before the prompt is sent.
	turnPrefix := l.consumeTurnSystemPrefix()
	// C3: a turn with no provider usage must not report the previous turn.
	l.resetLastTurnTokens()

	// The reply text is stripped of leaked reasoning before it returns -
	// history-side stripping (conversation.go) keeps it out of the NEXT
	// prompt but never sanitizes the CURRENT reply, and the voice talk
	// loop speaks this text sentence-by-sentence (live defect 2026-11-09:
	// openless </think> leaks reached the caller's speaker). No-op on
	// clean text: StripThinking is trim-only there, so chat paths that
	// rely on byte-shape only see behavior change on the leaked form.
	defer func() {
		if err == nil {
			response = llm.StripThinking(response)
		}
	}()
	if l.llm == nil {
		return "", ErrNoLLMClient
	}

	// D-H3 (bughunt 2026-09-04): guard state must not persist across turns.
	// The loop object lives for the whole session, but the no-progress
	// ladder, rollback ring, reasoning watchdog, and streak-breach flag are
	// per-turn semantics — a veto-warm ladder or a mid-streak watchdog from
	// the previous turn would nudge/veto this turn's first tool calls.
	// L2: convergence hygiene is scoped to this turn's conversation so a
	// sibling step job on this loop keeps its live window.
	l.resetTurnGuards(conversationID)

	// Chain-stability phase-2 (replay-01/47): the final-text guards need
	// the turn's prompt to distinguish a file-DELIVERABLE turn (unbacked
	// side-effect claim = fabrication, honest failure) from an
	// analyze/answer turn (labelled delivery). Captured right after the
	// guard reset; cleared with the rest of the per-turn state.
	l.mu.Lock()
	l.turnUserPrompt = stripVoiceContextStamp(userMessage)
	l.setTurnPosturePrompt(userMessage)
	l.mu.Unlock()

	// AUDIT FIX H3 (bughunt 2026-09-03): a RESUMED parked turn re-enters
	// with the same conversation — which still holds the original user
	// message from the parked attempt. Unconditional AddUserMessage below
	// duplicated it (user: X → assistant: "" → user: X). The resume path
	// (loop_park.go resumeThrottledTurn / handler quota resume) marks the
	// context with WithResumedTurn; this flag suppresses ONLY the history
	// re-add, everything else in the turn runs identically.
	skipUserMessageAdd := ResumedTurnFromContext(ctx)

	// Throttle-park dispatch stash (tree 03 leaf 02): if the provider
	// throttles mid-turn, parkThrottledTurn needs the ORIGINAL dispatch
	// (message/parts/conversation) to build the resume payload. Set for the
	// turn's duration; cleared on exit. Consumed only by the park branch.
	// F8 (tree 04 leaf 01): ALSO carried on the turn's context — the loop
	// slot is shared across overlapping RunOnceWithParts calls on one loop
	// (turn B's entry clobbers A's stash; A's exit clears B's), so
	// parkThrottledTurn reads the context copy first and parks exactly the
	// dispatch THIS turn was entered with.
	l.setThrottleTurnContext(userMessage, parts, conversationID)
	defer l.clearThrottleTurnContext()
	ctx = WithThrottleDispatch(ctx, &throttleTurnContext{message: userMessage, parts: parts, conversationID: conversationID})

	// Scope this turn's LLM calls to the conversation for per-session token
	// accounting (metrics.db llm_calls.session_id, budget per-session
	// tracking). H2 (bughunt 2026-09-08): the conversation id is snapshotted
	// into the DEDICATED accounting field — NOT currentSessionID. Stamping
	// currentSessionID (cbf0b775) leaked the conv-* id into session-identity
	// readers (parkThrottledTurn's ParkedTurnRecord.SessionID, session
	// designation, title refresh, executor conversation routing), so park
	// events carried conv-* ids and the WS session filter dropped them for
	// interactive turns (H11 regression). currentSessionID keeps its
	// pre-cbf0b775 semantics: set only on the task path (RunWithTask), empty
	// on interactive turns.
	l.mu.Lock()
	prevAccountingSessionID := l.turnAccountingSessionID
	l.turnAccountingSessionID = conversationID
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.turnAccountingSessionID = prevAccountingSessionID
		l.mu.Unlock()
	}()

	// Trace: log loop identity at execution start so we can verify the
	// correct session-scoped loop (with the right workingDir) is running.
	l.logger.Debug("RunOnceWithParts: agent loop executing",
		"loop_session_id", l.sessionID,
		"loop_working_dir", l.GetWorkingDir(),
		"conversation_id", conversationID,
		"message_len", len(userMessage),
	)

	// Arm the hook.async_rewake consumer for this loop (first turn only;
	// no-op without a bus). Torn down in Close.
	l.armRewakeConsumer()

	// begin marks the start of the turn for duration tracking. Used by
	// the immediate self-reflection goroutine (Turbo Thread E) to attach
	// wall-clock latency to the trajectory.
	begin := time.Now()

	// Leaf 04 (audit R1): fresh-turn override restore. Any persistent model
	// override armed by a hook's escalation in a PREVIOUS conversation is
	// cleared here — before SessionStart hooks and before PrepareNextTurn
	// hooks — so the fresh turn runs on the base model unless this turn
	// re-arms the escalation. No-op when no override was armed.
	if l.hookRegistry != nil {
		l.hookRegistry.ClearFreshTurnOverrides(ctx)
	}
	// Refusal-fallback leaf 04: reset the turn-scoped disclosure state so a
	// fallback armed in a PREVIOUS turn can never leak its note into this
	// turn's reply. Same fresh-turn lifecycle as the override sweep above;
	// handleRefusal re-arms it if THIS turn refuses and re-arms.
	// Bughunt F4: when the flag is set the refusal pin was ACCEPTED last
	// turn — clear the persistent override + staged config too, so the
	// fresh turn serves the base model instead of the sticky fallback pin.
	l.clearRefusalFreshTurnState()
	// Refusal-supervisor leaf 02: the verdict slot is turn-scoped with the
	// same lifecycle (00T T6) — one supervisor verdict per turn, gone on
	// the next fresh entry; the completion hook (leaf 03) re-stores it.
	l.clearSupervisorVerdict()
	// Refusal-supervisor leaf 03 (D1): the judge-call budget is
	// turn-scoped like the verdict slot — every fresh turn re-arms
	// ResolvedRetryBudget (default 1). NEVER refusalFallbackHops.
	l.clearSupervisorBudget()
	// Persistent one-hop budget reset (scopes-3 audit finding B): ONLY a
	// genuinely fresh turn resets the cross-generation hop counter. A
	// park/resume re-entry (WithResumedTurn) skips this — clearRefusalFreshTurnState
	// already cleared its pin, but the resumed generation keeps the budget
	// spent by earlier generations, so refuse → park → resume → refuse
	// cycles cannot re-arm the fallback forever.
	if !ResumedTurnFromContext(ctx) {
		l.resetRefusalHopBudgetOnFreshTurn()
	}

	// Snapshot file watcher under lock to avoid racing with SetFileWatcher.
	l.mu.RLock()
	fw := l.fileWatcher
	l.mu.RUnlock()

	// Session start hooks (memory prefetch, context injection, etc.)
	sessionStartState := SessionLifecycleState{
		SessionID: conversationID,
		AgentID:   l.agentID,
		Metadata:  map[string]any{"user_message": userMessage},
		StartTime: time.Now(),
	}
	if l.hookRegistry != nil {
		if transform := l.hookRegistry.RunSessionStart(ctx, sessionStartState); transform.Modified {
			// Messages are consumed by the session-start hook itself; the
			// loop body is intentionally empty (was a `_ = msg` discard,
			// which the error-pattern gate flags as an ignored error).
			for range transform.Messages {
			}
		}
	}

	// Start file system hooks for this session
	if fw != nil {
		if err := fw.Start(ctx); err != nil {
			l.logger.Warn("failed to start file watcher", "error", err)
		}
	}

	// Publish lifecycle started event
	if l.bus != nil {
		startMsg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", AgentLifecyclePayload{
			ConversationID: conversationID,
			AgentID:        l.agentID,
		})
		if err == nil {
			l.bus.Publish(bus.EventAgentStarted, startMsg)
		}
	}

	// Register queue for external access if both queue and registry are available.
	//
	// C3 (01-safety/02-queue-lifecycle): register a FRESH queue instance per
	// turn. The turn-end UnregisterActiveQueue closes the registered queue
	// (one-way CAS), so re-registering l.queue on turn 2 of a cached loop
	// would steer into a CLOSED object (F-NEW-11/12). The turn queue inherits
	// the loop queue's config/bus/agent-id/logger; the loop queue object
	// itself is never closed or reopened in place, and l.queue is re-pointed
	// at the live turn queue so the in-turn drain sites observe injections.
	queueRegistered := false
	var turnQueue *MessageQueue
	if l.agentRegistry != nil && l.queue != nil {
		// Identity canonicalization (20261121-interactive-usability leaf
		// 01, fix 1): consume the one-shot session-level alias arm. A
		// task-dispatched turn registers under the EPHEMERAL
		// step-task-... id; the armed alias (the task's linked session
		// conversation id, set by the job processor) makes the SAME
		// queue findable by its exact key, closing the steer/followup/
		// queue_status 404 class without resolver prefix guessing.
		aliasIDs := l.consumeQueueAliases()
		// Direct-dispatch alias arming (07-bench residual, F-STEER-R7):
		// the one-shot arm above only fires on the ASYNC step-job lane
		// (components.go AgentJobProcessor), so a CHAT-lane turn -- the
		// direct-dispatch shape (ChatHandler.sessionLoop ->
		// GetOrCreateWired clone -> THIS function) and the interactive
		// dispatch shape alike -- registered its queue under exactly ONE
		// key. Any other identity shape (the session's PRIMARY
		// session-... id, which the Flutter GUI sends as conversation_id)
		// then 404'd in chat.steer/chat.followup: 5 consecutive rig runs
		// (runs 3-7). Derive the owning session's identity keys from the
		// loop's session store at registration time so EVERY registered
		// steering queue carries its session-level aliases no matter
		// which dispatch shape ran the turn. Read-only lookups; a nil
		// store or an unresolvable session arms nothing (byte-identical).
		aliasIDs = append(aliasIDs, l.deriveSessionQueueAliases(conversationID)...)
		turnQueue = NewMessageQueue(
			WithQueueConfig(l.queue.config),
			WithQueueBus(l.queue.bus),
			WithQueueAgentID(l.queue.agentID),
			WithQueueLogger(l.queue.logger),
		)
		l.queue = turnQueue
		// Queue persistence write-side (steering/followup-queues plan):
		// attach a per-conversation QueuePersister when the registry carries
		// the shared SQLite DB and persistence is enabled. This restores the
		// producer for queued_followups — the daemon boot path
		// (daemon.go RecoverPendingFollowUps) READS that table, but without
		// this attach the only writer was never constructed and the read
		// side was silently dead. The persister flushes + stops and is
		// cleared when the turn ends (defer below), mirroring the queue
		// registration lifetime.
		if db := l.agentRegistry.DB(); db != nil && turnQueue.config.PersistFollowUp {
			persister, pErr := NewQueuePersister(db, conversationID, l.logger.With("component", "queue-persister"))
			if pErr != nil {
				l.logger.Warn("failed to create queue persister, persistence disabled",
					"conversation_id", conversationID,
					"error", pErr,
				)
			} else {
				if l.bus != nil {
					persister.WithBus(l.bus)
				}
				turnQueue.SetPersister(persister)
				defer func() {
					// Stop the persister before unregistering the queue.
					// A2-9: the write-behind buffer this used to flush was
					// dead code and is deleted — PersistSync lands every row
					// synchronously, so nothing is pending at turn end.
					persister.Stop()
					turnQueue.ClearPersister()
				}()
			}
		}

		gen := l.agentRegistry.RegisterActiveQueue(conversationID, turnQueue, l, aliasIDs...)
		queueRegistered = true
		l.logger.Debug("registered queue for conversation",
			"conversation_id", conversationID,
			"generation", gen,
		)
	}

	// Publish lifecycle ended event.
	// S1-15: Unregister the active queue FIRST (before publishing the ended
	// event) so that external callers observe the conversation as inactive
	// before they receive the lifecycle-ended notification.
	defer func() {
		if queueRegistered {
			l.agentRegistry.UnregisterActiveQueue(conversationID)
		}

		// Stop file system hooks for this session (independent of queue registration)
		if fw != nil {
			if err := fw.Stop(); err != nil {
				slog.Warn("file watcher stop", "error", err)
			}
		}

		// Session end hooks (metrics, audit, cleanup). AssistantMessage
		// reads the named return: defers run after return values are set,
		// so `response` holds the turn's final text here (finalResponse is
		// declared below this point and out of the defer's scope).
		sessionEndResult := SessionLifecycleResult{
			Success:          err == nil,
			Error:            err,
			EndTime:          time.Now(),
			UserMessage:      userMessage,
			AssistantMessage: response,
		}
		if l.hookRegistry != nil {
			l.hookRegistry.RunSessionEnd(ctx, sessionStartState, sessionEndResult)
		}

		reason := "completed"
		if err != nil {
			if errors.Is(err, ErrMaxIterationsReached) {
				reason = "max_iterations"
			} else {
				reason = "error"
			}
		}
		endMsg, deferErr := models.NewBusMessage(models.MessageTypeEvent, "agent", AgentLifecyclePayload{
			ConversationID: conversationID,
			AgentID:        l.agentID,
			Reason:         reason,
		})
		if deferErr == nil && l.bus != nil {
			l.bus.Publish(bus.EventAgentEnded, endMsg)
		}
	}()

	// Sanitize user input through security orchestrator
	sanitizedMessage := userMessage
	if l.securityOrch != nil {
		cleanText, blocked, warnings := l.securityOrch.SanitizeInput(userMessage)
		if blocked {
			l.logger.Warn("User input blocked by security",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
			return "I cannot process that request due to security concerns.", nil
		}
		if len(warnings) > 0 {
			l.logger.Info("User input sanitized",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
		}
		sanitizedMessage = cleanText
	}

	// Get or restore conversation. Cache hit returns immediately; a miss
	// hydrates the conversation from the session store via
	// conversationRestoreFn (session-continuity leaf 02). GetOrRestore's
	// restoreFn is a zero-arg closure, so the conversation ID is captured;
	// a nil loop restore fn (no reader wired) degrades to Get + create.
	conv, restoreErr := l.conversations.GetOrRestore(conversationID, func() ([]llm.ChatMessage, error) {
		if l.conversationRestoreFn == nil {
			return nil, nil
		}
		return l.conversationRestoreFn(conversationID)
	})
	if restoreErr != nil {
		// conv is a fresh conversation; the turn proceeds unaffected.
		l.logRestoreFailure(conversationID, restoreErr)
	}
	// Prefix-block rehydration (context-engineering 04-04): AFTER restore,
	// BEFORE any render — a restarted session keeps its compacted prefix.
	// Best-effort: a block-read failure restores without blocks (never
	// fails the turn); a reader not wired leaves this a no-op
	// (byte-identical no-blocks path). Idempotent wrap: content already
	// carrying the C5 markers is appended byte-identical (no double wrap).
	if l.restorePrefixBlocks != nil {
		if blocks, berr := l.restorePrefixBlocks(conversationID); berr != nil {
			l.logger.Warn("conversation restore: prefix-block fetch failed; restoring without blocks",
				"conversation", conversationID,
				"error", berr,
			)
		} else {
			conv.rehydratePrefixBlocks(blocks)
		}
	}

	// Protect the conversation from LRU eviction while this turn is in-flight.
	conv.MarkActive()
	defer conv.MarkInactive()

	// DSH-1 fork-seed: arm the per-turn parent-conversation handle (cleared
	// on turn exit) so tool execution can inject the carrier into the tool
	// context (executeToolCallsUngated -> tools.ContextWithConversation).
	clearTurnConv := l.injectTurnConversation(ctx, conv)
	defer clearTurnConv()

	// Leaf 11: inject the speak reply carrier into every registry tool that
	// accepts one (builtin reply_to_user). The carrier classifies THIS run
	// (bubble ack / notify / isolated-child error) so the tool speaks
	// through the same router the post-turn Deliver uses. Best-effort:
	// injection failure never blocks the turn.
	l.wireReplyCarriers(conversationID)

	// Leaf 04 plan-mode: inject the per-turn Approve/Keep-planning responder
	// + session binding into tools implementing ResponseFuncSetter (builtin
	// exit_plan_mode), same per-turn cadence as the reply carriers.
	l.wireResponseSetters(conversationID)

	// Add validation anchor instructions as an anchor message (persists through truncation)
	// Only add once per conversation
	if conv.Len() == 0 {
		validationInstructions := l.buildValidationAnchorInstructions()
		if validationInstructions != "" {
			conv.AddAnchorMessage(llm.RoleSystem, validationInstructions)
		}
	}

	// Discover relevant skills for this input (metadata-driven, lightweight)
	discovered := l.discoverRelevantSkills(ctx, sanitizedMessage, l.skillDiscoveryThreshold())
	if len(discovered) > 0 {
		l.logger.Info("Discovered relevant skills",
			"conversation", conversationID,
			"count", len(discovered),
			"top_skill", discovered[0].Entry.Name,
			"top_confidence", discovered[0].Confidence,
		)
	}

	// Apply tool filtering if top discovered skill restricts tools
	// AGENT-6 fix: also propagate registry change to executor
	if len(discovered) > 0 && len(discovered[0].Entry.AllowedTools) > 0 && l.registry != nil {
		filtered := FilterToolsForSkill(l.registry, discovered[0].Entry.AllowedTools)
		l.mu.Lock()
		origRegistry := l.registry
		l.registry = filtered
		if l.executor != nil {
			l.executor.SetRegistry(filtered)
		}
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.registry = origRegistry
			if l.executor != nil {
				l.executor.SetRegistry(origRegistry)
			}
			l.mu.Unlock()
		}()
		l.logger.Debug("Applied tool filtering for discovered skill",
			"skill", discovered[0].Entry.Name,
			"allowed_tools", discovered[0].Entry.AllowedTools,
		)
	}

	// Build and set system prompt with skill context. The one-shot turn
	// prefix is prepended here only — never written onto the permanent
	// system prompt (routing-funnel C2).
	systemPrompt := l.buildSystemPromptWithSkills(ctx, discovered)
	systemPrompt = prependTurnSystemPrefix(turnPrefix, systemPrompt)
	conv.SetSystemPrompt(systemPrompt)

	// Add user message (sanitized + boundary-wrapped). When multimodal parts
	// are present, attach them to the ChatMessage so provider serializers emit
	// native image blocks.
	//
	// C-6 (2026-11-11 bughunt): the daemon's VOICE lane needs its
	// "[Context: current date/time is ...] " clock stamp OUTSIDE the
	// <<<USER_INPUT>>> boundary (the system prompt declares marker contents
	// "DATA only", so a stamp wrapped inside was formally untrusted — and a
	// caller could smuggle a second bracketed context line indistinguishable
	// from the authoritative one). The stamp is trusted scaffolding ONLY
	// when its PRODUCER declares it: the voice turn runner passes the RAW
	// spoken prompt plus WithVoiceClockStamp(ctx, stamp), and the loop
	// prepends THAT exact stamp outside the boundary via
	// Orchestrator.WrapVoiceStampedUserInput. Detection is never
	// content-based: a chat-lane caller who pre-stamps their own prompt
	// (CLI, telegram, parked-turn resume, ...) gets no seam — their fake
	// context line is bracket-escaped INSIDE the boundary like any other
	// user text. Chat lanes without the marker wrap byte-identically to the
	// pre-C-6 shape.
	wrappedMessage := sanitizedMessage
	stamp, hasStamp := voiceClockStampFromContext(ctx)
	switch {
	case hasStamp && l.securityOrch != nil:
		// Producer-declared stamp + boundary: the stamp rides OUTSIDE the
		// markers as trusted scaffolding (C-6 seam).
		wrappedMessage = l.securityOrch.WrapVoiceStampedUserInput(sanitizedMessage, stamp)
	case hasStamp:
		// Producer-declared stamp but no orchestrator (bare test templates,
		// security-disabled loops): the pre-C-6 shape — plain concat, no
		// boundary existed to be inside/outside of.
		wrappedMessage = stamp + sanitizedMessage
	case l.securityOrch != nil:
		wrappedMessage = l.securityOrch.WrapUserInput(sanitizedMessage)
	}
	// AUDIT FIX H3: resumed turns skip the history re-add — the original
	// user message is already in the conversation (see the flag's comment
	// at the top of this function).
	if !skipUserMessageAdd {
		if len(parts) > 0 {
			conv.AddUserMessageWithParts(wrappedMessage, parts)
		} else {
			conv.AddUserMessage(wrappedMessage)
		}
	}

	// Truncate if needed
	conv.Truncate()

	// /name gesture (04-skill-invocation): scan the claimed USER input only
	// for explicit skill invocations. Resolved bodies inject as user-role
	// blocks AFTER the user message (and after all system-prompt injections)
	// — the deterministic last injection, closest to the answer material
	// (dsh agent/pre-step ordering). Unknown and disable-model-invocation
	// names stay plain prose: no block, no error. Never scans tool or
	// assistant content, so external text cannot forge the gesture.
	l.injectInvokedSkills(ctx, conv, sanitizedMessage)

	// Register with watchdog for stuck/timeout monitoring.
	// The watchdog will cancel the context if the agent loop gets stuck.
	loopCtx, loopCancel := context.WithCancel(ctx)
	defer loopCancel()
	workerID := l.agentID + ":" + conversationID
	loopCtx = context.WithValue(loopCtx, loopWorkerIDKey{}, workerID)
	if l.watchdog != nil {
		l.watchdog.RegisterWorker(workerID, "", conversationID, loopCancel)
		defer l.watchdog.UnregisterWorker(workerID)
		// Delegate budget stamp (2026-12-02): a delegated child spawned
		// with a budget arms per-child PROGRESS guards instead of living
		// under the blind wall clock — the OPEN-LLM-call stall window
		// (re-armed by streamed deltas via the delta wrapper below) and
		// the tool-call runaway budget. Absent stamp (every non-delegate
		// turn) = legacy lanes, byte-identical.
		if b := DelegateBudgetFromContext(ctx); b != nil {
			l.watchdog.SetWorkerBudget(workerID,
				time.Duration(b.StallSeconds)*time.Second, b.ToolCallBudget)
		}
	}
	// Thinking tier (mechanical leaves ship budget.thinking "low"/"none"):
	// a per-turn reasoning override on the child loop. Cleared on return
	// so a pooled child loop never carries the tier into later turns.
	if b := DelegateBudgetFromContext(ctx); b != nil &&
		(b.Thinking == llm.ReasoningLow || b.Thinking == llm.ReasoningNone) {
		l.SetReasoningOverride(&llm.ReasoningConfig{Effort: b.Thinking})
		defer l.ClearReasoningOverride()
	}

	// Run the turn producer: the executor branch (dim 3A) routes an
	// executor: acp spec through the external ACP harness; every other
	// spec keeps the local LLM reasoning cycle. The final text from
	// either producer flows through the SAME post-processing below.
	response, err = l.runTurnProducer(loopCtx, conv, conversationID, sanitizedMessage)
	if err != nil {
		l.logger.Error("Reasoning cycle failed",
			"conversation", conversationID,
			"error", err,
		)
		// The loop's terminal guards (cycle, convergence, max-iterations,
		// token budget) return a user-language wrap-up in `response` alongside
		// their error. Substituting the generic sentence threw that away: the
		// user saw a bare "I encountered an error" while the only explanation
		// lived in the log and in the caller's error string (observed:
		// "agent execution failed: agent detected a cycle in tool calls" with
		// no hint of which tool repeated). Keep the loop's own explanation
		// when it produced one; every error path that returns an empty
		// response (LLM call failures, cancelled context) still gets the
		// generic sentence. The error is unchanged -- the caller still
		// receives the classified terminal error.
		errorMsg := strings.TrimSpace(response)
		if errorMsg == "" {
			errorMsg = "I encountered an error during processing. Please try again."
		}
		conv.AddAssistantMessage(errorMsg)
		return errorMsg, err
	}

	// Scan output through security orchestrator before returning
	finalResponse := response

	// AUDIT FIX H2 (bughunt 2026-09-03): a throttled turn PARKS and returns
	// ("", nil) — the park contract hides the deferral from the caller. But
	// every success-path side effect below treated that as a completed turn:
	// reflection recorded a success trajectory for output that never
	// happened, the learning/LoRA pipelines ingested the same phantom
	// result, and a blank assistant message was appended to history
	// (context pollution the resumed turn then inherits). A parked turn is
	// NOT a completed turn: skip the post-turn success pipeline entirely.
	// The resume path re-enters RunOnceWithParts and flows through the
	// normal pipeline once the turn actually completes.
	//
	// F6 (tree 04 leaf 02): detection is the EXPLICIT per-turn parked marker
	// (stamped by parkThrottledTurn on the turn's dispatch stash) OR'd with
	// the old state-machine read. The state machine is OPTIONAL — with it
	// nil (or a rejected transition), CurrentState() can never report
	// StateQuotaWait and the parked turn used to fall through to the success
	// pipeline above (the exact defect class this guard exists for). The SM
	// read is kept as a secondary signal for park paths without the ctx
	// plumbing (task/skill entries that never passed RunOnceWithParts).
	turnParked := err == nil && strings.TrimSpace(finalResponse) == "" &&
		(turnParkedInContext(ctx) ||
			(l.stateMachine != nil && l.stateMachine.CurrentState() == StateQuotaWait))
	if turnParked {
		l.logger.Info("turn parked on provider wait — skipping post-turn success pipeline",
			"conversation", conversationID,
		)
		// Gate T8 (01-safety/05): the parked shape is now EXPLICIT --
		// ("", ErrTurnParked), never a bare ("", nil) indistinguishable
		// from an empty completed turn. RunOnce maps it to an actionable
		// park notice; the handler maps it to status=parked.
		return "", ErrTurnParked
	}
	// Catalog reply guard (leaf 05): classify machine-shaped platform_*
	// dumps and substitute a short user-language fallback before the text
	// is persisted, notified, or returned. Prose passes byte-identical.
	//
	// Bounded rewrite retry: a replacement here means the turn ENDED on
	// raw machine output. Instead of shipping the canned apology
	// dead-end, nudge the model ONCE to rewrite its answer in plain
	// language and re-run the reasoning cycle with the dump already in
	// its context. The retry itself is guarded by guardRetried (one per
	// turn, reset in resetTurnGuards): a reply that trips the guard again
	// ships the fallback/canned line — the pre-retry behavior — so the
	// worst case stays one bounded extra reasoning cycle (a full fresh
	// cycle with its own iteration budget, not a single model call). The
	// handler choke point (handleChatRequest) is NOT wired to this: it
	// guards post-loop paths (platform fast path, sync-wait) that cannot
	// continue a loop, so those keep the single-shot replacement.
	_, guardMatch, guardReplaced := classifyReplyGuard(finalResponse)
	if guardReplaced {
		// guardRetried is written under l.mu in resetTurnGuards; the
		// check-and-set here takes the same lock (mutexio: unlocked
		// read-modify-write on a guarded flag is a lost-update race).
		l.mu.Lock()
		alreadyRetried := l.guardRetried
		l.guardRetried = true
		l.mu.Unlock()
		if alreadyRetried {
			// The per-turn rewrite budget is spent: ship the
			// digest-aware fallback when the dispatcher armed one
			// (the canned line discarded the session's answer),
			// else the canned replacement.
			finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
				Agent:          l.agentID,
				ConversationID: conversationID,
			}, l.guardFallback)
		} else {
			l.logger.Warn("reply guard replaced a machine-shaped reply; retrying once with a rewrite nudge",
				"rule", guardMatch.Rule,
				"matched", guardMatch.Matched,
				"agent", l.agentID,
				"conversation_id", conversationID,
			)
			// Preserve the loop protocol the reasoningCycle left behind: the
			// assistant's machine-shaped turn plus a user-role system nudge,
			// the same shape the loop's own nudge ladder uses (strict
			// providers reject assistant→assistant transitions).
			conv.AddAssistantMessage(finalResponse)
			conv.AddUserMessage(replyGuardRewriteNudge)
			conv.Truncate()
			// Re-enter the SAME turn-producer seam (dim 3A): an acp turn
			// sends the rewrite nudge to the external harness (session/
			// prompt), an LLM turn re-runs reasoningCycle with the nudge
			// already in the conversation.
			if retryResponse, retryErr := l.runTurnProducer(loopCtx, conv, conversationID, replyGuardRewriteNudge); retryErr != nil {
				// The retry LLM call failed: ship the digest-aware
				// fallback when armed, else the guarded replacement of
				// the ORIGINAL reply — the caller's error contract is
				// unchanged (this turn already succeeded once) and the
				// user still gets the honest fallback, not a bare error.
				l.logger.Warn("reply-guard rewrite retry failed; shipping the guarded replacement",
					"conversation_id", conversationID,
					"error", retryErr,
				)
				finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
					Agent:          l.agentID,
					ConversationID: conversationID,
				}, l.guardFallback)
			} else {
				// Re-run the guard on the retried reply (one line: the
				// canned/fallback substitution). A second trip means the
				// model rewrote into machine shape again — the retry budget
				// is spent, so the digest-aware fallback (or the canned
				// line) ships as-is (bounded).
				_, _, retryReplaced := classifyReplyGuard(retryResponse)
				if retryReplaced {
					retryResponse = applyReplyGuardWithFallback(retryResponse, l.logger, replyGuardContext{
						Agent:          l.agentID,
						ConversationID: conversationID,
					}, l.guardFallback)
				}
				// M3 (bughunt 2026-09-29): the RETRY itself can park on a
				// provider wait — reasoningCycle returns ("", nil) with
				// StateQuotaWait. That is NOT a completed turn: shipping a
				// blank/rewritten reply through the post-turn success
				// pipeline (empty assistant append, learning, trajectory)
				// repeats the exact pollution the first-cycle turnParked
				// guard above exists to skip. Same shape, same skip.
				// F6 (tree 04 leaf 02): same marker-OR-state-machine read as
				// the primary guard — the rewrite re-entry parks through the
				// same parkThrottledTurn, which stamps the marker on this
				// turn's ctx, so detection holds with a nil state machine.
				if strings.TrimSpace(retryResponse) == "" &&
					(turnParkedInContext(ctx) ||
						(l.stateMachine != nil && l.stateMachine.CurrentState() == StateQuotaWait)) {
					l.logger.Info("reply-guard rewrite retry parked on provider wait — skipping post-turn success pipeline",
						"conversation_id", conversationID,
					)
					// Gate T8 (01-safety/05): explicit parked shape.
					return "", ErrTurnParked
				}
				finalResponse = retryResponse
			}
		}
	} else {
		// No replacement (prose passthrough — byte-identical) or the retry
		// budget is spent (second trip: ship the canned/fallback line).
		finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
			Agent:          l.agentID,
			ConversationID: conversationID,
		}, l.guardFallback)
	}
	l.guardFallback = ""
	// Refusal-fallback leaf 04 (user decision 2026-09-16, option b): when a
	// refusal-fallback retry served this turn, append the CODE-generated
	// disclosure line so the transcript itself names the fallback model on
	// every surface. Normal turns: refusalFallbackDisclosure() returns ""
	// and the reply is byte-identical to before. The note rides AFTER the
	// reply guard so a substituted fallback reply is disclosed too.
	finalResponse += l.refusalFallbackDisclosure()
	// Refusal-supervisor branch 01 leaf 03 (C-RS4 completion hook): the
	// prefilter + budget + signal guards live in runSupervisorHook
	// (supervisor_hook.go); it fail-opens on every guard miss and judge
	// error — the reply ships byte-identical unless branch 02's policy
	// engine (not this leaf) modifies it. Positioned AFTER the
	// provider-signal refusal branch (whose retry path re-enters this
	// seam, handleRefusal) and AFTER the refusal-fallback disclosure, so
	// a signal-fired turn never double-judges.
	finalResponse = l.runSupervisorHook(loopCtx, stripVoiceContextStamp(userMessage), finalResponse)
	// STEP-SCOPE guard: the check judges a COMPLETED VERIFIED STEP, so
	// it arms only on the step-job lane — the lane whose turn ctx
	// carries the step-scoped trace "stp-<stepID>" (stepJobTraceContext,
	// internal/daemon/components.go — the same channel
	// emitAdversarialVerdict reads for its step binding). Interactive
	// chat turns mint hex trace IDs (pkg/id.TraceID, never "stp-"
	// prefixed) and skip the check: their reply path is already judged
	// by the reply-judge seam above, and the committed branch-01 budget
	// rows pin EXACTLY ONE judge call per plain turn (==1, not <=1).
	if strings.HasPrefix(TraceIDFromContext(loopCtx), "stp-") {
		finalResponse = l.runSupervisorResultCheck(loopCtx, stripVoiceContextStamp(userMessage), finalResponse)
	}
	// PII unmasking proxy restore lane (agent-boundary-hardening, pii leaf
	// 02): restore [PII:<uuid>] swap tokens (and, gated, #XXXX# secret
	// placeholders) BEFORE reply persistence: this point sits after the
	// reply-guard deliberation but before reflection, learning/trace
	// capture, history append, speak delivery, and the caller's response,
	// so every downstream consumer sees restored text. Session-bounded:
	// only tokens minted in THIS session resolve. Nil/disabled hook ->
	// byte-identical passthrough (opt-in default-off).
	if l.piiRestore != nil {
		finalResponse = l.piiRestore.RestoreOutput(finalResponse, l.sessionID)
	}
	if l.securityOrch != nil {
		// C22 (bughunt 2026-11-10): scan finalResponse — the POST-restore
		// text, after the reply-guard substitution — not the stale
		// pre-restore `response`. Scanning the stale variable both missed
		// guard substitutions and, on detection, assigned the scanned
		// stale text over finalResponse — discarding the restore lane's
		// work and re-shipping restored [PII:*] tokens raw.
		scannedText, hasCredentials, warnings := l.securityOrch.ScanOutput(finalResponse)
		if hasCredentials {
			l.logger.Warn("Credentials detected in output",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
			finalResponse = scannedText
		}
	}

	// Immediate self-reflection (Turbo Thread E). Runs alongside (not
	// instead of) the legacy learning pipeline below. Use
	// context.Background() because loopCtx cancels as soon as RunOnce
	// returns but reflection's LLM call must outlive the request that
	// triggered it.
	if l.reflectionCollector != nil && err == nil {
		// Snapshot the inputs the goroutine needs before launching, since
		// the next turn may overwrite loop fields. The scope options are
		// captured HERE (synchronously, under the loop's lock inside
		// scopeOptions) and passed per call: the collector is a shared
		// singleton across every session clone, so re-pointing it at this
		// loop (the former SetScopeProvider seam) misattributed
		// concurrent sessions' reflection calls and raced.
		rc := l.reflectionCollector
		convSnapshot := conv
		convID := conversationID
		response := finalResponse
		agentID := l.agentID
		// Derived field (C-3): the trajectory's UserInput carries the RAW
		// prompt — the model-facing clock stamp never enters reflection
		// training/reflection data.
		userMsg := stripVoiceContextStamp(userMessage)
		duration := time.Since(begin)
		scopeSnapshot := l.scopeOptions()

		// G118: goroutine intentionally outlives request context —
		// background reflection persistence; loopCtx cancels when RunOnce
		// returns but the LLM reflection call must complete.
		l.wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					l.logger.Warn("reflection panicked", "error", r)
				}
			}()
			traj := buildTrajectory(convSnapshot, convID, agentID, userMsg, outcomeFromErr(nil), duration)
			traj.FinalResponse = response
			if err := rc.ReflectTurnWithScope(context.Background(), traj, scopeSnapshot); err != nil {
				l.logger.Warn("reflection failed", "error", err)
			}
		})
	}

	// Keep the legacy learning pipeline goroutine for skill success/fail
	// accounting. The triggerLearning path is deprecated for *pattern*
	// extraction (ReflectionCollector supersedes it) but still handles
	// skill outcome recording.
	//
	// WikiSkill raw-layer traces are written for EVERY learning-eligible
	// turn — success AND failure — before the judge path runs. The judge
	// call itself remains gated on err == nil as before.
	if l.learningPipeline != nil || l.traceWriter != nil {
		// Snapshot the injected skill names before launching the goroutine.
		// lastInjectedSkills is set synchronously above (in
		// buildSkillContextSection -> recordSkillInjections) but the
		// goroutine may execute after the next turn's prompt has
		// overwritten it.
		injectedSkillsSnapshot := make([]string, len(l.lastInjectedSkills))
		copy(injectedSkillsSnapshot, l.lastInjectedSkills)

		if l.traceWriter != nil {
			l.tryWriteTrace(l.buildTrajectory(conv, conversationID, finalResponse),
				conversationID, injectedSkillsSnapshot, err, finalResponse)
		}

		if l.learningPipeline != nil && err == nil {
			// G118: goroutine intentionally outlives request context —
			// background skill-outcome persistence after the turn's ctx is
			// cancelled.
			l.wg.Go(func() {
				l.triggerLearning(context.Background(), conv, conversationID, finalResponse, injectedSkillsSnapshot)
			})
		}
	}

	// LoRA trajectory capture: record the full (intent, synthesis, tool path,
	// outcome) tuple for training data. This is the rich capture format that
	// associates the user's original intent with the agent's final response.
	// Runs asynchronously; non-blocking on errors. Only tools from the current
	// turn (after the last user message) are included so multi-turn history
	// does not pollute the tool path.
	if l.learningCapture != nil && err == nil {
		lc := l.learningCapture
		convSnapshot := conv
		convID := conversationID
		// Derived field (C-3): the capture intent is the RAW prompt —
		// the model-facing clock stamp never enters training data.
		intent := stripVoiceContextStamp(userMessage)
		synthesis := finalResponse
		success := err == nil

		// G118: goroutine intentionally outlives request context —
		// background LoRA trajectory persistence after the turn's ctx is
		// cancelled.
		l.wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					l.logger.Warn("learning trajectory capture panicked", "error", r)
				}
			}()
			toolNames := toolNamesSinceLastUser(convSnapshot.GetMessages())
			// Pure chat with no tool use is not research training data.
			if len(toolNames) == 0 {
				return
			}
			if err := lc.RecordTrajectory(context.Background(), convID, intent, synthesis, toolNames, success); err != nil {
				l.logger.Warn("learning trajectory capture failed", "error", err)
			}
		})
	}

	// Add final response to conversation. If the last iteration ended
	// mid-tool-sequence (guard flush appended synthetic tool results),
	// the flushed results already answer the dangling tool_calls, so a
	// plain assistant text here is protocol-safe.
	conv.AddAssistantMessage(finalResponse)

	// Roster quality gate (leaf 04-coder-gates): the ONE post-turn hook
	// site. Runs only when the agent spec declares a `gate:` block AND this
	// turn actually invoked a mutating tool; read-only turns skip. Workdir is
	// the SESSION workdir (l.GetWorkingDir(), bound at session→project bind
	// time), never the daemon CWD. On failure the (4KB-capped) gate output is
	// injected into the conversation so the agent must fix it; the response
	// returned to the caller carries the failure notice too.
	if l.rosterGate != nil {
		// CWD rule: the gate runs in the SESSION workdir only. An unbound
		// session (empty workdir) would make the backend inherit the daemon
		// process CWD, so the gate is skipped instead.
		workdir := l.GetWorkingDir()
		if workdir == "" {
			l.logger.Debug("roster gate skipped: no session workdir bound")
		} else {
			turnHadMutatingTool := false
			for _, name := range toolNamesSinceLastUser(conv.GetMessages()) {
				if rosterMutatingTools[name] {
					turnHadMutatingTool = true
					break
				}
			}
			if turnHadMutatingTool {
				if passed, output, skipped, gerr := l.rosterGate.Evaluate(ctx, workdir, true); gerr != nil {
					l.logger.Warn("roster gate error", "error", gerr)
				} else if !passed && !skipped {
					notice := rosterGateFailureMessage(l.rosterGate.cfg.Command, output)
					conv.AddUserMessage(notice)
					finalResponse = notice + "\n" + finalResponse
				}
			}
		}
	}

	// Harness-routed speak (leaf 11): after the turn produces its final
	// text, deliver it through the speak router. The chat bubble path is
	// unchanged — this is the seam for DETACHED runs (ClassifyRun(false,
	// false) = SpeakNotify) and ISOLATED children (C4: SpeakParent).
	// Delivery is best-effort: failures are logged, never fail the turn.
	if router, attached, isolated := l.speakContextSnapshot(); router != nil {
		kind := ClassifyRun(attached, isolated)
		switch kind {
		case SpeakNotify:
			// C3: blank final text (e.g. FinishReason=stop with only
			// whitespace) is nothing to notify about — skip silently.
			// reply_to_user mid-turn notifications are unaffected.
			if strings.TrimSpace(finalResponse) == "" {
				l.logger.Debug("speak: skipping final-text notify (blank final response)")
				break
			}
			// De-dup (leaf 11 Task 4): if the model already notified via
			// reply_to_user this turn, drop the duplicate final-text notify
			// so the user receives exactly one notification.
			if l.replyToolNotifiedThisTurn(conv) {
				l.logger.Debug("speak: skipping final-text notify (reply_to_user already notified this turn)")
			} else if err := router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID); err != nil {
				l.logger.Warn("speak: notify delivery failed (non-fatal)",
					"error", err,
					"session_id", l.sessionID,
					"conversation_id", conversationID)
			}
		case SpeakParent:
			// C4: an isolated child never notifies or bubbles. Write the
			// parent report only (publisher routes it; no user surface).
			if err := router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID); err != nil {
				l.logger.Warn("speak: parent report delivery failed (non-fatal)", "error", err)
			}
		case SpeakSession:
			// Attached, not isolated: bubble path unchanged. Deliver is a
			// no-op on the production bus publisher; kept so the routing
			// decision is explicit and testable in one place. The error is
			// logged (not discarded) to satisfy the error-pattern gate.
			if err := router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID); err != nil {
				l.logger.Warn("speak: session delivery failed (non-fatal)", "error", err)
			}
		}
	}

	// Queue prefetch for next turn (Hermes pattern)
	// Prefetch is triggered with the last user message as query
	l.mu.RLock()
	prefetchCB := l.prefetchCallback
	l.mu.RUnlock()
	if prefetchCB != nil && sanitizedMessage != "" {
		prefetchCB(sanitizedMessage, 5) // Prefetch 5 context items
	}

	return finalResponse, nil
}

// RunWithSkill executes a skill through the agent loop with the skill's
// constraints applied (tool filtering, iteration limits). The skill body is
// injected as the system prompt, and if the skill declares allowed-tools,
// the tool registry is filtered to only include those tools for the duration
// of execution.
func (l *AgentLoop) RunWithSkill(ctx context.Context, skill *skills.Skill, input string, conversationID string) (string, error) {
	if skill == nil {
		return "", ErrNoSkill
	}
	if l.llm == nil {
		return "", ErrNoLLMClient
	}
	// In-flight marker (see RunOnceWithParts): scoped-loop caches defer
	// closing a stale loop while a turn executes on it.
	l.isActive.Store(true)
	defer l.isActive.Store(false)

	l.logger.Info("Executing skill through agent loop",
		"skill", skill.Name,
		"conversation", conversationID,
	)

	// Apply tool filtering if skill restricts tools
	// AGENT-6 fix: also propagate registry change to executor
	if len(skill.AllowedTools) > 0 && l.registry != nil {
		originalRegistry := l.registry
		filtered := FilterToolsForSkill(originalRegistry, skill.AllowedTools)
		l.mu.Lock()
		l.registry = filtered
		if l.executor != nil {
			l.executor.SetRegistry(filtered)
		}
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.registry = originalRegistry
			if l.executor != nil {
				l.executor.SetRegistry(originalRegistry)
			}
			l.mu.Unlock()
		}()
	}

	// Override max iterations if skill specifies it (AGENT-5 fix: hold lock during modification)
	if skill.MaxIterations > 0 {
		l.mu.Lock()
		originalMaxIter := l.config.MaxIterations
		l.config.MaxIterations = skill.MaxIterations
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.config.MaxIterations = originalMaxIter
			l.mu.Unlock()
		}()
	}

	// Get or create conversation
	conv := l.conversations.Get(conversationID)

	// SKILL.state dispatch (WikiSkill state layer, arXiv:2608.26263): skills
	// declaring state:true route through the state runtime before any
	// conversation mutation. Nil runtime (skills.state disabled) ⇒ unchanged
	// conversation-path behavior even when skill.State is true.
	if skill.State {
		if rt := l.SkillStateRuntime(); rt != nil {
			return rt.Run(ctx, skill, input, conversationID)
		}
		l.logger.Debug("SKILL.state skill but no state runtime wired; using conversation path",
			"skill", skill.Name,
		)
	}

	// Set skill body as system prompt
	conv.SetSystemPrompt(skill.Body)

	// Add user message (boundary-wrapped for prompt injection defense)
	skillInput := strings.TrimSpace(input)
	if l.securityOrch != nil {
		skillInput = l.securityOrch.WrapUserInput(skillInput)
	}
	conv.AddUserMessage(skillInput)

	// Truncate if needed
	conv.Truncate()

	// SKILL.state: skill runs must not inherit guard state from the
	// preceding interactive/task turn. L2: scoped to this skill run's
	// conversation so sibling step windows on this loop survive.
	l.resetTurnGuards(conversationID)

	// Run reasoning cycle with skill constraints
	response, err := l.reasoningCycle(ctx, conv, conversationID)
	if err != nil {
		l.logger.Error("Skill reasoning cycle failed",
			"skill", skill.Name,
			"conversation", conversationID,
			"error", err,
		)
		errorMsg := "I encountered an error during skill execution."
		conv.AddAssistantMessage(errorMsg)
		return errorMsg, err
	}

	// Add response to conversation
	conv.AddAssistantMessage(response)
	return response, nil
}
