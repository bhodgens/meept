package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// HandleMessage processes a single message without conversation context.
func (l *AgentLoop) HandleMessage(ctx context.Context, message string) (string, error) {
	return l.RunOnce(ctx, message, generateConversationID())
}

// RunWithTask processes a task through the agent loop with memory context injection.
func (l *AgentLoop) RunWithTask(ctx context.Context, t *task.Task) (string, error) {
	if l.llm == nil {
		return "", ErrNoLLMClient
	}
	// In-flight marker (see RunOnceWithParts): scoped-loop caches defer
	// closing a stale loop while a turn executes on it.
	l.isActive.Store(true)
	defer l.isActive.Store(false)
	// C5/leaf 11: same turn-terminal compress.saved publish as
	// RunOnceWithParts (the task path calls reasoningCycle directly and
	// never passes through it; delta tracking makes double-fires impossible).
	defer l.publishCompressSaved()

	// Use first linked session or task ID as conversation ID
	conversationID := t.ID
	if len(t.LinkedSessions) > 0 {
		conversationID = t.LinkedSessions[0]
	}

	// Get or create conversation
	conv := l.conversations.Get(conversationID)

	// Build context parts from memory (conditional based on recall mode)
	var contextParts []memoryRecallItem
	if l.shouldAutoInject() {
		// Context assembler (leaf 03): the enabled seam routes injection
		// through tier-budgeted recall; nil/typed-nil seam = today's path
		// byte-for-byte. Seam items carry no stable metadata, so they enter
		// as volatile (the historical default).
		if parts := l.memoryContextViaSeam(ctx, t.ContextQuery); parts != nil {
			contextParts = make([]memoryRecallItem, len(parts))
			for i, p := range parts {
				contextParts[i] = memoryRecallItem{text: p}
			}
		} else {
			contextParts = l.buildMemoryContext(ctx, t)
		}
	}

	// Stable/volatile split (leaf 03 C6): items whose "stable" metadata is
	// truthy join the cacheable "Memory (standing)" section (its own
	// conservative 25% budget); volatile items keep the whole-item
	// MaxMemoryContextTokens fence budget, unchanged.
	var stableItems, volatileItems []memoryRecallItem
	for _, item := range contextParts {
		if item.stable {
			stableItems = append(stableItems, item)
		} else {
			volatileItems = append(volatileItems, item)
		}
	}

	// Recall telemetry (leaf 04 T2): stage the injected-item snapshot on
	// the conversation BEFORE the turn renders, so the turn.terminal
	// capture can write one recall_outcomes.jsonl row per item. Identifiable
	// items only (empty id = seam/legacy path, no row). Runs even when the
	// assembly produced nothing so a previous turn's staged rows cannot
	// leak into this turn's outcome.
	if conv := l.conversations.Get(conversationID); conv != nil {
		conv.SetRecallOutcomeSnapshot(recallSnapshotFromItems(contextParts))
	}

	// Set memory context on conversation and freeze snapshot for prefix caching
	if len(contextParts) > 0 {
		// Apply the token budget to the STRUCTURED items before joining:
		// whole lowest-ranked items are dropped (relevance order preserved)
		// instead of cutting the joined string mid-item (leaf L05). Items
		// are rendered as "- " bullets to match prompt assembly. The
		// assembler seam already budgeted per tier, so on that path the
		// final cap re-check still uses the static MaxMemoryContextTokens
		// as the conservative backstop (leaf 03: seam budgets are always
		// <= the static share the allocator derives).
		//
		// Budget split (leaf 03 T2): the VOLATILE set keeps the whole-item
		// MaxMemoryContextTokens budget (semantics unchanged); the stable
		// set is capped at its own conservative 25% bound (500 tokens),
		// whole-item, marker appended on drop — stable is untouched by
		// volatile-budget drops and vice versa.
		stableBudget := MaxMemoryContextTokens / 4
		stableBulleted := make([]string, 0, len(stableItems))
		for _, item := range stableItems {
			stableBulleted = append(stableBulleted, "- "+item.text)
		}
		stableBudgeted := EnforceMemoryItemBudget(stableBulleted, stableBudget)
		if len(stableBudgeted) != len(stableBulleted) {
			l.logger.Debug("Standing memory truncated due to token budget",
				"original_items", len(stableBulleted),
				"kept_items", len(stableBudgeted)-1, // minus marker
				"budget_tokens", stableBudget,
			)
		}
		var stableContext strings.Builder
		for _, part := range stableBudgeted {
			stableContext.WriteString(part + "\n")
		}
		conv.SetStandingMemoryContext(stableContext.String())

		bulleted := make([]string, len(volatileItems))
		for i, item := range volatileItems {
			bulleted[i] = "- " + item.text
		}
		budgeted := EnforceMemoryItemBudget(bulleted, MaxMemoryContextTokens)
		if len(budgeted) != len(bulleted) {
			l.logger.Debug("Memory context truncated due to token budget",
				"original_items", len(bulleted),
				"kept_items", len(budgeted)-1, // minus marker
				"budget_tokens", MaxMemoryContextTokens,
			)
		}

		// Join the budgeted items into a single string
		var fullContext strings.Builder
		for _, part := range budgeted {
			fullContext.WriteString(part + "\n")
		}

		// Set the memory context on the conversation
		conv.SetMemoryContext(fullContext.String())

		// Freeze the memory snapshot for prefix caching efficiency (only when caching enabled)
		if l.config.Memory.SnapshotCachingEnabled {
			if err := conv.FreezeMemorySnapshot(ctx); err != nil {
				l.logger.Warn("Failed to freeze memory snapshot", "error", err)
			} else {
				l.logger.Debug("Memory snapshot frozen for prefix caching", "conversation", conversationID)
			}
		}
	}

	// Discover relevant skills for this task (based on name and description)
	taskInput := t.Name
	if t.Description != "" {
		taskInput += " " + t.Description
	}
	discovered := l.discoverRelevantSkills(ctx, taskInput, l.skillDiscoveryThreshold())
	if len(discovered) > 0 {
		l.logger.Info("Discovered skills for task",
			"task", t.ID,
			"count", len(discovered),
			"top_skill", discovered[0].Entry.Name,
		)
	}

	// Build system prompt with memory and skill context
	// Episode-start skill-ranking signal (branch 04 leaf 02): the task
	// name+description is this episode's ranking text, recorded once here
	// so the injector freezes the listing order for the whole episode.
	if inj := l.ContextInjector(); inj != nil {
		inj.SetEpisodeTask(taskInput)
	}
	systemPrompt := l.buildSystemPromptWithContextAndSkills(ctx, conv, discovered)
	conv.SetSystemPrompt(systemPrompt)

	// Add anchor message for step context preservation during summarization.
	// This ensures important task execution context survives context pruning.
	if conv != nil {
		conv.AddAnchorMessage(llm.RoleSystem, "[step-context] Current task execution context - preserve during summarization")
	}

	// Build user message from task (boundary-wrapped for prompt injection defense)
	userMessage := l.buildTaskMessage(t)
	if l.securityOrch != nil {
		userMessage = l.securityOrch.WrapUserInput(userMessage)
	}
	conv.AddUserMessage(userMessage)

	// Truncate if needed
	conv.Truncate()

	// Log agent execution start with model context
	modelID, providerID := l.currentModelInfo()
	l.logger.Info("START agent executing task",
		"agent_id", l.agentID,
		"task_id", t.ID,
		"model", modelID,
		"provider", providerID,
	)

	// Extract and apply model override from task metadata if present.
	// The dispatcher stores user-specified model reassignment directives
	// in task metadata when a model override is detected.
	if len(t.Metadata) > 0 {
		if modelRef := l.extractModelOverrideFromMetadata(t.Metadata); modelRef != "" {
			l.SetModelOverride(modelRef)
			l.logger.Info("Model override extracted from task metadata",
				"task_id", t.ID,
				"model_ref", modelRef,
			)
		}
	}

	// Set budget scope tracking for this task. H2 (bughunt 2026-09-08): the
	// accounting consumer (chatWithFailoverRaw) reads ONLY the dedicated
	// turnAccountingSessionID field, so the task path populates it alongside
	// the session-identity field. RunOnceWithParts does the same for
	// interactive turns; currentSessionID remains the session-identity
	// source for designation/title-refresh readers only.
	l.mu.Lock()
	l.currentTaskID = t.ID
	l.currentSessionID = conversationID
	l.turnAccountingSessionID = conversationID
	l.mu.Unlock()

	// D-H3 (latent hardening, bughunt 2026-09-08): task runs must not
	// inherit guard state from the preceding interactive/skill turn.
	// L2: scoped to this task run's conversation — the step-job lane runs
	// concurrent steps under distinct step-<task>-<step> keys on this same
	// loop, and the whole-map reset used to wipe a sibling's live window.
	l.resetTurnGuards(conversationID)
	defer func() {
		// Cleanup budget tracking entries for completed task
		l.mu.Lock()
		taskID := l.currentTaskID
		sessionID := l.currentSessionID
		l.currentTaskID = ""
		l.currentSessionID = ""
		l.turnAccountingSessionID = ""
		l.mu.Unlock()

		if l.llmClient != nil && l.llmClient.Budget() != nil {
			budget := l.llmClient.Budget()
			budget.RemoveTaskCost(context.Background(), taskID)
			budget.RemoveSessionCost(context.Background(), sessionID)
		}
		// Plan 4.2: Clear session designation on task completion
		l.clearSessionDesignation()
	}()

	// Plan 4.2: Set designation to bot_thinking at start of processing
	l.updateSessionDesignation(session.DesignationBotThinking, "Processing...", "normal")
	// Run reasoning cycle
	taskIterations := 0 // Track iterations for metrics
	startTime := time.Now()

	// Start long-running task notification goroutine (after 30s)
	if l.notificationPublisher != nil {
		l.wg.Go(func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
				// Check if task is still running
				select {
				case <-ctx.Done():
					return
				default:
					l.notificationPublisher.PublishTaskNotification(t.ID, l.agentID, "warning",
						"Long Running Task", "Task has been processing for over 30 seconds...")
				}
			}
		})
	}

	response, err := l.reasoningCycle(ctx, conv, conversationID)
	if err != nil {
		l.logger.Error("Task reasoning cycle failed",
			"task", t.ID,
			"agent_id", l.agentID,
			"model", modelID,
			"error", err,
		)
		// The loop's terminal guards (cycle, convergence, max-iterations,
		// token budget) return a user-language wrap-up in `response` alongside
		// their error — including the promoted reasoning-only text the
		// max-iterations path delivers labelled. Substituting the generic
		// sentence threw that away (wave-3 finding, group B item 3), so keep
		// the loop's own explanation when it produced one; every error path
		// that returns an empty response (LLM call failures, cancelled
		// context) still gets the generic sentence. Mirrors the chat path in
		// RunOnceWithParts.
		errorMsg := strings.TrimSpace(response)
		if errorMsg == "" {
			errorMsg = "I encountered an error during processing. Please try again."
		}
		conv.AddAssistantMessage(errorMsg)

		// Emit task failure notification
		if l.notificationPublisher != nil {
			l.notificationPublisher.PublishTaskNotification(t.ID, l.agentID, "error",
				"Task Failed", "Task processing encountered an error: "+err.Error())
		}

		// Record failed task metrics
		if l.taskCollector != nil {
			l.recordTaskMetrics(t, modelID, false, taskIterations, time.Since(startTime).Milliseconds(), 0, 0, response)
		}

		return errorMsg, err
	}

	// Estimate iterations from conversation length (approximation since reasoningCycle doesn't expose it directly)
	// For accurate iteration tracking, we'd need to modify reasoningCycle to return iteration count
	taskIterations = conv.Len() // Use conversation length as proxy

	// Refusal-fallback leaf 04 (user decision 2026-09-16, option b): a task
	// turn served via a refusal-fallback retry carries the same CODE-
	// generated disclosure as the chat path — step results surface it too,
	// keeping every reply surface consistent. Normal turns: "" appended,
	// byte-identical.
	response += l.refusalFallbackDisclosure()

	// Log task completion
	l.logger.Info("Agent completed task",
		"agent_id", l.agentID,
		"task_id", t.ID,
		"model", modelID,
		"duration_ms", time.Since(startTime).Milliseconds(),
	)

	// Emit task success notification
	if l.notificationPublisher != nil {
		l.notificationPublisher.PublishTaskNotification(t.ID, l.agentID, "success",
			"Task Completed", "Task completed successfully")
	}

	// Add final response to conversation
	conv.AddAssistantMessage(response)

	// Record memory of this task execution
	if l.memvid != nil {
		l.recordTaskExecution(ctx, t, response)
	}

	// Record task metrics on successful completion
	if l.taskCollector != nil {
		l.recordTaskMetrics(t, modelID, true, taskIterations, time.Since(startTime).Milliseconds(), 0, 0, response)
	}

	return response, nil
}

// extractModelOverrideFromMetadata extracts a model override reference from
// task metadata set by the dispatcher's model reassignment parser.
func (l *AgentLoop) extractModelOverrideFromMetadata(metadata json.RawMessage) string {
	if len(metadata) == 0 {
		return ""
	}
	var meta map[string]any
	if err := json.Unmarshal(metadata, &meta); err != nil {
		l.logger.Debug("Failed to parse task metadata for model override", "error", err)
		return ""
	}
	ref, ok := meta["model_override"].(string)
	if !ok || ref == "" {
		return ""
	}
	return ref
}
