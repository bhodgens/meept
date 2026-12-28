package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// memoryToolNames is the set of tool names that interact with the memory system.
// When recall mode is "disabled", these tools are gated and return an error.
var memoryToolNames = map[string]bool{
	"memory_store":               true,
	"memory_search":              true,
	"memory_get_context":         true,
	"memory_get_version":         true,
	"memory_get_version_history": true,
}

// executeToolCalls executes tool calls using the executor, gated by the
// repeat-identical-error breaker (tool-boundary-hardening leaf 02): a call
// whose (tool, canonical-args-hash) pair is already dead is REFUSED WITHOUT
// executing — the breaker's honest summary lands in the tool-result slot
// instead. Every executed failure is observed post-execution; when a key
// exhausts, the NEXT identical call hits the refusal gate, and the refusal
// terminalizes the turn in reasoningCycle.
func (l *AgentLoop) executeToolCalls(ctx context.Context, toolCalls []llm.ToolCall) []*ExecutionResult {
	results := make([]*ExecutionResult, len(toolCalls))
	if len(toolCalls) == 0 {
		return results
	}

	// Budget + stall clock credit (2026-12-02): every announced batch
	// advances the worker's tool-call count (runaway guard) and re-arms
	// the tool-stage stall clock (a long sweep that keeps completing
	// batches is progress, not a hang). No-op for unregistered workers.
	if l.watchdog != nil {
		if wid := workerIDFromContext(ctx); wid != "" {
			l.watchdog.NoteToolBatch(wid, len(toolCalls))
		}
	}

	// Leaf 01 (llm-hop-tracing): the hop's trace scope. The trace comes
	// from the turn's ctx (minted at the handler seam); each call mints
	// its OWN span (span identity is per-call). ArgumentsKeys/Bytes are
	// shape-only: sorted key NAMES of the arguments JSON plus its raw
	// length -- never values.
	turnTraceID := TraceIDFromContext(ctx)

	hashes := make([]string, len(toolCalls))
	toExecute := make([]llm.ToolCall, 0, len(toolCalls))
	executeIdx := make([]int, 0, len(toolCalls))
	for i, tc := range toolCalls {
		var args map[string]any
		// Best-effort parse (mirrors the toolBreaker block below):
		// unparseable args hash deterministically as nil.
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			args = nil
		}
		hashes[i] = repeatErrorArgsHash(args)
		if l.repeatErr != nil && !l.repeatErr.Allow(tc.Function.Name, hashes[i]) {
			refusal := l.repeatErr.Refusal(tc.Function.Name, hashes[i])
			l.logger.Warn("repeat-error breaker refused identical call without execution",
				"tool", tc.Function.Name,
			)
			results[i] = &ExecutionResult{
				ToolCallID: tc.ID,
				Success:    false,
				// Not a breakable repeat-failure: the refusal is the
				// breaker's OWN output, not a new tool failure to observe.
				IsBreakableRepeat: false,
				Error:             refusal + " [refused without execution: this identical input already failed the maximum number of times]",
			}
			continue
		}
		// BeforeToolCall hooks (decision-model leaf 03): run the registry's
		// before-tool-call hooks per call. On Block, the call is denied
		// WITHOUT execution. Two deny flavors:
		//   - HardError (security/taint denies): a FAILED execution result —
		//     its canonical Error field is set (like every other failure
		//     shape) and the Result map keeps the structured
		//     error/reason/tool keys. Denies are budget-FREE by design:
		//     they never enter executeIdx, so l.repeatErr.Observe never
		//     sees them — matching the post-failure contract below
		//     ("Deterministic pre-execution denies ... must not burn the
		//     budget"). Re-invoking with confirmed=true must not bypass a
		//     security refusal.
		//   - Soft block (decision gate): the phase-1 ConfirmationResponse
		//     shape (requires_confirmation=true) mirroring ConfirmationResponse
		//     in internal/tools/builtin/confirmation.go — the existing confirm
		//     flow (re-invoke with confirmed=true) picks it up. The hook
		//     itself only DECIDES allow-vs-ask; it never executes anything.
		if l.hookRegistry != nil {
			if block := l.hookRegistry.RunBeforeToolCalls(ctx, tc); block.Block {
				l.logger.Info("tool call denied by before-tool-call hook",
					"tool", tc.Function.Name,
					"reason", block.Reason,
					"hard_error", block.HardError,
				)
				denied := &ExecutionResult{
					ToolCallID: tc.ID,
					// HardError = failure (real error semantics);
					// soft deny = success=false-free confirmation
					// handshake (Success true, not IsBreakableRepeat —
					// a policy ask is not a doomed input).
					Success: !block.HardError,
				}
				if block.HardError {
					denied.Error = "blocked by security policy: " + block.Reason
					denied.Result = map[string]any{
						"error":  "blocked by security policy",
						"reason": block.Reason,
						"tool":   tc.Function.Name,
					}
				} else {
					// Phase-1 confirmation shape: mirrors builtin.
					// ConfirmationResponse so the model re-invokes with
					// confirmed=true on approval. Not IsBreakableRepeat —
					// a policy ask is not a doomed input.
					denied.Result = map[string]any{
						"requires_confirmation": true,
						"action":                tc.Function.Name,
						"reversible":            false,
						"summary":               block.Reason,
						"confirm_arg":           "confirmed",
					}
					denied.IsBreakableRepeat = false
				}
				results[i] = denied
				continue
			}
		}
		toExecute = append(toExecute, tc)
		executeIdx = append(executeIdx, i)
	}

	if len(toExecute) > 0 {
		execResults := l.executeToolCallsUngated(ctx, toExecute)
		for j, execResult := range execResults {
			results[executeIdx[j]] = execResult
		}
	}

	// Leaf 01 (llm-hop-tracing): one tool_execution_end event per call,
	// stamped with the turn's trace, a fresh per-call span, and the
	// shape-only argument fingerprint (sorted key names + raw byte length;
	// never values). Emitted for EVERY terminal result -- executed, denied,
	// breaker-refused -- so consumers see exactly one end per announced
	// call. Nil emitter (tests, headless loops) is a no-op.
	if l.eventEmitter != nil {
		for i, tc := range toolCalls {
			r := results[i]
			if r == nil {
				continue
			}
			hop := toolHopTrace(turnTraceID, tc.Function.Arguments)
			endData := ToolExecutionEndData{
				ToolCallID:  tc.ID,
				ToolName:    tc.Function.Name,
				Success:     r.Success,
				Error:       r.Error,
				Cached:      r.Cached,
				BlockReason: blockReasonForToolResult(r),
			}
			stampToolHopTrace(&endData, hop)
			l.eventEmitter.Emit(ctx, AgentEventToolExecutionEnd, endData)
		}
	}

	// Post-failure observation: only executed calls whose failure came from
	// the tool itself (IsBreakableRepeat) feed the breaker. Deterministic
	// pre-execution denies — "permission denied", "unknown tool",
	// "security not configured", memory-tool gates — are policy outcomes,
	// not evidence the input is doomed, and must not burn the budget (a
	// guard-only harness otherwise trips breaker terminalization at
	// iteration 4, preempting the no-progress ladder's own budget).
	if l.repeatErr != nil {
		for _, i := range executeIdx {
			r := results[i]
			if r == nil || r.Success || !r.IsBreakableRepeat {
				continue
			}
			l.repeatErr.Observe(toolCalls[i].Function.Name, hashes[i], r.Error)
		}
	}

	return results
}

// executeToolCallsUngated executes tool calls using the executor.
// Memory tools are gated when recall mode is "disabled".
func (l *AgentLoop) executeToolCallsUngated(ctx context.Context, toolCalls []llm.ToolCall) []*ExecutionResult {
	// Inject the loop's working directory into the context so tools that
	// need per-session project info (e.g. project_info) can read it without
	// shared mutable state on the tool registry.
	ctx = tools.ContextWithWorkingDir(ctx, l.GetWorkingDir())

	// Session attribution (DSH-6): the loop's own session id rides the
	// tool context so tools that register state under a parent session
	// (delegate_task's C1 Spawn) key children to the REAL caller session
	// instead of a blank parent. l.sessionID is the loop-identity field;
	// an empty value stores nothing and the reader behaves exactly as
	// before this injection — empty stays the no-session posture.
	ctx = tools.ContextWithSessionID(ctx, l.SessionID())
	ctx = tools.ContextWithAgentID(ctx, l.agentID)

	// C6 unattended posture (leaf 03-unattended-perms/01): a scheduler-
	// delivered turn's declared permission posture rides the tool context
	// so leaf 02's executor gate can read it at dispatch. An interactive
	// turn carries the zero posture, ContextWithUnattendedPosture stores
	// nothing, and every tool behaves exactly as before (D2).
	//
	// C-01 (bughunt 2026-12-27): a posture ALREADY on ctx is this
	// execution's own declaration and WINS over the loop latch. The
	// step-job processor stamps it per Process call (the task-scoped loop
	// is shared by concurrent step jobs of one task, so a latch armed or
	// cleared by a sibling is never authoritative), and a delegate child
	// inherits its parent's posture through the same value chain. The
	// latch stays the FALLBACK for the handler/dispatch lanes, which arm
	// it one-shot per turn (handler.go / dispatcher.go
	// SetUnattendedPosture).
	if _, ok := tools.UnattendedPostureFromContext(ctx); !ok {
		ctx = tools.ContextWithUnattendedPosture(ctx, l.GetUnattendedPosture())
	}

	// A6-6 (bughunt 2026-11-25): the per-turn plan-mode responder armed by
	// wireResponseSetters rides the tool context so the shared
	// exit_plan_mode instance answers through THIS loop's router even when
	// concurrent loops mutate its legacy fields. Unarmed (legacy callers)
	// = no stamp = the field fallback, byte-identical.
	ctx = tools.ContextWithTurnResponder(ctx, l.turnResponderSnapshot())

	// Parent-conversation carrier (DSH-1 fork-seed): the loop's LIVE
	// conversation rides the tool context so delegate_task's fork spawn can
	// seed a full-context child from the REAL parent transcript at the
	// spawn boundary (tools.ContextWithConversation). Read-only usage — the
	// delegate manager slices a copy (completedTurnPrefix); a context
	// without this injection (legacy callers) degrades to a fresh brief.
	// The carrier is armed per-turn by RunOnceWithParts (setTurnConversation)
	// next to the working-directory injection; without it (legacy callers)
	// this reads nil and stores nothing.
	ctx = tools.ContextWithConversation(ctx, l.turnConversationHandle())

	// Memory-scope identity (leaf 03-agent-recall-wiring T3): the memory
	// tools stamp writes and filter reads with the SAME resolved B1 tuple
	// this loop recalls under. Absent from contexts without this injection
	// (legacy callers) = scope-blind, byte-identical.
	ctx = tools.ContextWithScopeIdentity(ctx, l.memoryScopeCtxIdentity())

	// Autonomous-execution marker: job-driven headless runs (step jobs)
	// cannot be followed by an interactive resolve/accept turn, so staging
	// tools bypass the preview workflow on this context (e2e run 8:
	// file_write staged instead of writing, the step completed, and the
	// file never existed on disk).
	if l.autonomous {
		ctx = tools.ContextWithAutonomous(ctx)
	}

	if l.executor == nil {
		// No executor configured - return errors for all tool calls
		results := make([]*ExecutionResult, len(toolCalls))
		for i, tc := range toolCalls {
			results[i] = &ExecutionResult{
				ToolCallID: tc.ID,
				Success:    false,
				Error:      "tool execution not configured",
			}
		}
		return results
	}

	// Propagate the current conversation/session ID so bus progress and
	// tool-evidence events carry it for WS filter routing and for the
	// daemon's per-conversation toolEvidenceCollector (claim-vs-evidence
	// gate, e2e run 9 brx2FG). Read under the loop mutex (H2 hardening:
	// the field is written on the task path and by WithSessionID on other
	// goroutines). currentSessionID is empty on INTERACTIVE turns by
	// design — conv-* ids must not leak into session-scoped WS routing
	// (AUDIT FIX H11) — but turnAccountingSessionID carries the step
	// conversation id on BOTH paths (set by RunOnceWithParts for
	// interactive turns AND RunWithTask for task runs), so prefer it and
	// fall back only when empty. Without this, step-job evidence events
	// shipped with an empty conversation_id and the collector rejected
	// them — the validation gate starved even with real tool executions.
	l.mu.RLock()
	accountingSession := l.turnAccountingSessionID
	if accountingSession == "" {
		accountingSession = l.currentSessionID
	}
	l.mu.RUnlock()
	l.executor.SetConversationID(accountingSession)

	if l.config.Memory.RecallMode != RecallModeDisabled {
		results := l.executor.ExecuteAll(ctx, toolCalls)
		// Tool-retry breaker observation for the default recall path.
		// The breaker block below only runs under RecallModeDisabled;
		// without this, every default-config daemon (recall auto) skips
		// veto observation entirely and the tool-retry breaker is
		// production-dormant (found enabling breakers-04: the e2e daemon
		// racked up 10 identical failures with zero veto logs).
		l.observeToolBreaker(toolCalls, results)
		return results
	}

	// RecallModeDisabled: gate memory tools but preserve result ordering.
	toExecute := make([]llm.ToolCall, 0, len(toolCalls))
	executeIdx := make([]int, 0, len(toolCalls))
	results := make([]*ExecutionResult, len(toolCalls))

	for i, tc := range toolCalls {
		if memoryToolNames[tc.Function.Name] {
			l.logger.Debug("blocked memory tool call: recall mode disabled",
				"tool", tc.Function.Name,
			)
			results[i] = &ExecutionResult{
				ToolCallID: tc.ID,
				Success:    false,
				Error:      fmt.Sprintf("memory tool %q blocked: recall mode is disabled", tc.Function.Name),
			}
		} else {
			toExecute = append(toExecute, tc)
			executeIdx = append(executeIdx, i)
		}
	}

	if len(toExecute) > 0 {
		execResults := l.executor.ExecuteAll(ctx, toExecute)
		for j, execResult := range execResults {
			results[executeIdx[j]] = execResult
		}
	}

	// Tool-retry breaker (harness-eval leaf 05): observe every outcome and
	// inject a system note when a call is vetoed after repeated identical
	// failures. The model sees the note; execution already happened, so the
	// veto steers the next iteration instead of erasing results.
	l.observeToolBreaker(toolCalls, results)

	return results
}

// observeToolBreaker feeds every completed tool result into the tool-retry
// breaker and annotates vetoed results. Shared by both recall-mode paths in
// executeToolCallsUngated (the default path returns early after ExecuteAll,
// so the tail block alone would leave the breaker dormant in production).
func (l *AgentLoop) observeToolBreaker(toolCalls []llm.ToolCall, results []*ExecutionResult) {
	if l.toolBreaker == nil {
		return
	}
	for i, tc := range toolCalls {
		r := results[i]
		if r == nil {
			continue
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			// Best-effort parse: veto observation proceeds with nil
			// args when the tool arguments are not valid JSON.
			args = nil
		}
		if veto := l.toolBreaker.Observe(tc.Function.Name, args, !r.Success); veto {
			r.Error = strings.TrimSpace(r.Error + " [tool-retry breaker: this call has failed identically " +
				"5+ consecutive times and is vetoed; change the arguments or abandon this approach]")
			l.logger.Warn("tool retry breaker vetoed call", "tool", tc.Function.Name)
		}
	}
}
