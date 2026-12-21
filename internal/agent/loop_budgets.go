package agent

import (
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// effectiveResultBudget computes the per-result token budget for one tool
// result: the decayed dynamic budget, lifted to the tool's declared floor
// (tools.ResultSizer) when the tool declares one and the registry lookup
// succeeds, capped at ToolResultMaxTokens so a declaration can never exceed
// the global ceiling. A nil tool (or a tool that does not implement
// ResultSizer) leaves the dynamic budget untouched.
//
// Cap placement note: ToolResultMaxTokens lives here in internal/agent; the
// tools package MUST NOT import agent (import cycle), so GetMaxResultTokens
// returns the RAW declared value and this helper does the capping.
func effectiveResultBudget(dynamic int, tool tools.Tool) int {
	if tool == nil {
		return dynamic
	}
	floor := tools.GetMaxResultTokens(tool)
	if floor > dynamic {
		return min(floor, ToolResultMaxTokens)
	}
	return dynamic
}

// toolForName resolves a tool by name through the registry, tolerating a nil
// registry (returns nil). It exists at file scope because reasoningCycle
// declares a local `tools []llm.ToolDefinition` that shadows the tools
// package name.
func toolForName(registry ToolRegistry, name string) tools.Tool {
	if registry == nil || name == "" {
		return nil
	}
	return registry.Get(name)
}

// resultBudgetFor combines toolForName + effectiveResultBudget: the
// per-result budget for the tool at position i (dynamic budget lifted to the
// declared floor, capped at the ceiling). Also at file scope for the same
// package-shadowing reason.
func resultBudgetFor(registry ToolRegistry, dynamic int, name string) int {
	return effectiveResultBudget(dynamic, toolForName(registry, name))
}

// Token budget constants for context management
const (
	// IterationTokenBudget is the maximum tokens to send per LLM iteration
	// This prevents context explosion across multiple iterations
	IterationTokenBudget = 30000

	// ToolResultMaxTokens is the maximum tokens per tool result
	// Large tool outputs are compressed to fit this limit
	ToolResultMaxTokens = 3000

	// DefaultConversationTokenBudget is a legacy reference constant retained
	// for the context-allocator documentation that names it. It is NOT used
	// as an implicit default: conversationTokenBudget() returns 0 (unlimited)
	// when no explicit cap is configured, so an unconfigured turn is never
	// aborted at an invented ceiling. Kept exported for compatibility only.
	DefaultConversationTokenBudget = 50000

	// ConversationBudgetWarningRatio is the fraction of the conversation
	// budget at which the agent starts wrapping up (skips new tool calls).
	ConversationBudgetWarningRatio = 0.80
)

// conversationTokenBudget returns the effective conversation token budget, or
// 0 when no cap is configured (unlimited). Budgets are opt-in: a zero/absent
// limit means "unlimited", never an implicit default cap. Callers MUST treat a
// non-positive return as "enforcement disabled" and skip the hard stop and
// warning zone — otherwise an unconfigured turn would be aborted at an
// invented ceiling. A positive MaxConversationTokens (set explicitly by an
// agent/employee constraint) is the only source of an enforced cap.
func (l *AgentLoop) conversationTokenBudget() int {
	if l.config.MaxConversationTokens > 0 {
		return l.config.MaxConversationTokens
	}
	return 0
}

// maxDuplicateSearchRollbacks caps duplicate-search rollbacks per turn
// (D-H1, bughunt 2026-09-04): past this many free re-samples the duplicate
// falls through to normal tool execution so the cycle/no-progress guards can
// terminate the turn instead of the rollback spinning the loop forever.
const maxDuplicateSearchRollbacks = 3

// flushDeferredToolResults closes out an aborted tool-call iteration: every
// tool call the assistant message announced must receive a tool-role reply
// before the next provider call, and any deferred guard nudges are appended
// after those results (never interleaved between calls and results).
// Call it immediately before returning early from the tool-execution block
// (cycle-detector abort, veto termination). results may be nil when execution
// never started.
func flushDeferredToolResults(conv *Conversation, toolCalls []llm.ToolCall, results []*ExecutionResult, pendingNudges int) {
	answered := make(map[string]bool, len(results))
	for _, r := range results {
		answered[r.ToolCallID] = true
	}
	for _, tc := range toolCalls {
		if answered[tc.ID] {
			continue // real result already recorded
		}
		conv.AddToolResult(tc.ID, "[aborted: the loop stopped before this call ran]")
	}
	for range pendingNudges {
		conv.AddUserMessage("[system: no measurable progress; change approach.]")
	}
}

// maxNudgesPerClassPerTurn caps corrective nudges per nudge class per turn
// (F-A3, 2026-09-18 e2e): 27 'Unbacked file side-effect claims' + 17 'No
// measurable progress' nudges were appended to context on ONE step, and the
// ladder itself fed the context overflow. After 2 nudges of the same class,
// the loop stops nudging and terminalizes the step with an honest failure.
const maxNudgesPerClassPerTurn = 2

// Nudge classes (per-turn budget keys). Every corrective message that would
// be appended to the conversation as a user-role system nudge belongs to
// exactly one class.
const (
	nudgeClassUnbackedClaims  = "unbacked_file_side_effect_claims"
	nudgeClassNoProgress      = "no_measurable_progress"
	nudgeClassAnnouncedAction = "announced_but_unexecuted_action"
)

// consumeNudgeBudget reports whether a nudge of the given class may still be
// appended this turn, recording it when allowed (F-A3). The first
// maxNudgesPerClassPerTurn nudges of a class append; past that the caller
// must stop nudging and terminalize the step with an honest failure. Budget
// resets per turn in resetTurnGuards. Guarded by l.mu.
func (l *AgentLoop) consumeNudgeBudget(class string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.nudgeClassCounts[class] >= maxNudgesPerClassPerTurn {
		return false
	}
	l.nudgeClassCounts[class]++
	return true
}

// nudgeBudgetExhausted reports whether the per-turn budget for the class is
// spent WITHOUT consuming anything (read-only probe for terminalization
// paths). Guarded by l.mu.
func (l *AgentLoop) nudgeBudgetExhausted(class string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.nudgeClassCounts[class] >= maxNudgesPerClassPerTurn
}

// resetTurnGuards clears all per-turn guard state at the START of a turn
// (D-H3, bughunt 2026-09-04): the AgentLoop persists across turns, so guard
// state from turn N must not veto or nudge turn N+1's first tool calls.
// Every pointer is nil-guarded; the streak-breach flag is cleared under mu
// like its writer in reasoningCycle.
// E2E run 3 (2026-09-10): cycleDetector and convergenceDetector were missing
// here — their histories persisted across turns on the session-persistent
// chat loop, and T2's quickplan handoff aborted with "Convergence detected
// ... count=3" at iteration=1 because two stale entries from earlier turns
// pre-filled the window. Detection is a within-turn semantic; both reset.
//
// L2 (bughunt 2026-11-24): the optional conversationID scopes the
// convergence hygiene. The detector's window is keyed per conversation
// because one task-scoped loop serves its step jobs CONCURRENTLY, each
// under its own step-<task>-<step> key (usability pin, 2026-11-24). The
// whole-map Reset ran at every turn start and silently wiped SIBLING
// conversations' live windows — a step starting while another step's
// window was live killed that step's no-progress detection, undoing the
// keying. Turn entries now pass their conversation id, so a turn clears
// ONLY its own key's stale window; sibling windows stay live. Called with
// no conversation (tests, or any entry that genuinely has no turn id), the
// conservative whole-map posture — the original e2e-run-3 behavior —
// applies. All other guard state is conversation-agnostic and resets
// exactly as before.
//
// repeatErr (repeat_error_breaker.go) is DELIBERATELY NOT reset here: its
// memory is per logical WORK SCOPE, not per turn. The abort→escalation→
// replan cycle (orchestrator.handlePlanRequest → strategic.ReplanFailedTask
// → planSinglePhase / the step-job path re-entering
// registry.GetForTask(agentID, taskID)) reuses the SAME loop instance across
// replan attempts while every turn boundary calls this reset — if the breaker
// were cleared here, each fresh replan generation would repeat the doomed
// identical call forever (the 2026-09-18 e2e's 45-call failure mode). Only a
// NEW loop instance (new session/task scope) starts with a clean breaker.
func (l *AgentLoop) resetTurnGuards(conversationID ...string) {
	turnConversationID := ""
	if len(conversationID) > 0 {
		turnConversationID = conversationID[0]
	}
	if l.noProgress != nil {
		l.noProgress.Reset()
	}
	if l.searchRollbk != nil {
		l.searchRollbk.Reset()
	}
	if l.reasonWatch != nil {
		l.reasonWatch.Reset()
	}
	if l.cycleDetector != nil {
		l.cycleDetector.Reset()
	}
	if l.convergenceDetector != nil {
		l.convergenceDetector.ResetConversation(turnConversationID)
	}
	// Refusal lifecycle (scopes-3 finding B): resetTurnGuards runs at the
	// TOP of every turn generation — fresh or resumed — while
	// clearRefusalFreshTurnState (later in RunOnceWithParts) runs AFTER the
	// fresh-turn override sweep and can consume the pin of the turn that
	// just ended. Clearing the pin here is the resume-safe half: a resumed
	// generation must serve the base alias even though its fresh-turn budget
	// reset is suppressed (the persistent hop counter rides through). Without
	// this the first handleRefusal of a test/loop without the escalation
	// sweep wired would see the previous generation's still-armed override
	// and short-circuit as "already serving".
	if l.refusalFallbackServedModel != "" {
		l.ClearRefusalFallback()
	}
	l.mu.Lock()
	l.reasonWatchStreakBreach = false
	l.reasonWatchRescued = false
	l.reasonWatchRescueNext = false
	// Anti-hallucination contract: a fresh turn starts with an empty
	// tool-emission ledger.
	l.turnToolCalls = nil
	// F-A3: a fresh turn starts with an empty per-class nudge budget.
	l.nudgeClassCounts = make(map[string]int)
	// Reply-guard rewrite retry: one per turn, fresh budget each turn.
	l.guardRetried = false
	// Terminating-tool lane rewrite retry: same per-turn budget
	// semantics as guardRetried (one rewrite per turn).
	l.terminateGuardRetried = false
	// Chain-stability phase-2: the per-turn prompt snapshot clears with
	// the rest of the guard state (turnPosturePrompt with it — leaf 05:
	// a stale prompt must never gate a later turn's model choice).
	l.turnUserPrompt = ""
	l.clearTurnPosturePrompt()
	// Append-only turn snapshot (C3): turn-START clear — a resumed or
	// follow-up generation must never inherit a prior turn's frozen
	// render. clearTurnSnapshot is nil-safe (it only resets the three
	// fields above) and also clears the sticky legacy fallback flag.
	l.turnPromptSnapshot = nil
	l.turnPromptHash = ""
	l.turnLegacyMode = false
	// Masking cadence counter (C4, leaf 03-02): turn-scoped, reset with
	// the rest of the guard state.
	l.turnStepCount = 0
	l.turnMaskedFences = nil
	l.mu.Unlock()
}

// setTurnPosturePrompt / clearTurnPosturePrompt publish the per-turn
// posture snapshot (leaf 05). The atomic pointer keeps the resolver's
// posture closure lock-free — the resolver reads it while holding its own
// mutex on re-entry paths, so an l.mu-guarded plain field would
// self-deadlock (see the field contract).
func (l *AgentLoop) setTurnPosturePrompt(prompt string) {
	l.turnPosturePrompt.Store(&prompt)
}

func (l *AgentLoop) clearTurnPosturePrompt() {
	l.turnPosturePrompt.Store(nil)
}

// TurnPosturePrompt returns the current turn's raw prompt snapshot (the
// seam the posture closure reads; exported for tests and diagnostics).
func (l *AgentLoop) TurnPosturePrompt() string {
	if p := l.turnPosturePrompt.Load(); p != nil {
		return *p
	}
	return ""
}
