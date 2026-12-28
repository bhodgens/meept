# Per-Iteration Persistence - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-C2: persist one assistant row per tool-call iteration with its reasoning and per-row tool calls; hide iteration rows from chat bubbles; restore history from them.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 75K
- **Budget:** wall 30m | tool calls 130 | thinking full
- **Concurrency Group:** B
- **Audit references:** R3, R7

## Goal

Stop collapsing a turn's tool-call iterations onto the final assistant reply. Persist each assistant iteration as its own session_messages row (`entry_type="tool_iteration"`) carrying its reasoning, with its tool calls attached via session_tool_calls.message_id and dense seq 0..N-1; persist the final reply as entry_type="message". Make chat surfaces filter tool_iteration rows while trace/export see them, and make loop restore reconstruct tool-call history from them.

## Context

- Current bug: `persistExchangeWithTurn` (handler.go:2042-2125) saves only user + final assistant row and attaches ALL turn tool calls (turnToolCalls :2205-2245 assigns Seq: len(tcs)) to that one row via SaveMessagesWithToolCalls.
- `SaveMessagesWithToolCalls(sessionID, msgs []Message, calls map[msgIndex][]ToolCall)` already supports per-message call maps (session store :1397-1497) - no store schema change needed here (branch sibling leaf 01 owns store files; do NOT edit store_sqlite.go/store.go).
- Restore path: internal/agent/loop_wiring.go:269-302 reconstructs llm.ToolCalls onto assistant messages.

## Verified Anchors

- internal/agent/handler.go:2042-2142 persistExchangeWithTurn; :2205-2245 turnToolCalls; :2110 SaveMessagesWithToolCalls.
- internal/agent/loop_wiring.go:269-302 restore.
- internal/session/store.go:47-53 MessageToolCall; internal/session/store_sqlite.go:1397-1497 (read-only reference).
- GUI chat rendering: ui/flutter_ui/lib/features/home/ session/chat widgets; TUI chat view in internal/tui/.
- Trace/tasks readers: session.messages.get consumers; drawer trace tab.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- entry_type "tool_iteration" rows; final "message" row; per-row seq dense.
- Display filter helper (Go and Dart) keyed on entry_type != "tool_iteration" for chat surfaces.

### What This Leaf Consumes
- C-C1 Message.Reasoning; GC4.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Rewrite persistExchangeWithTurn to build per-iteration rows from the turn's iteration records (text, reasoning, timestamp, tool calls) in order, then final message; map calls to row indexes; one SaveMessagesWithToolCalls tx | Modify: internal/agent/handler.go | `go test ./internal/agent/ -run 'TestGateIteration' -count=1` | single-row collapse / missing rows | pass | Given turn with 2 iterations + final; Then 3 assistant rows (tool_iteration, tool_iteration, message), tool_calls per row seq 0..N-1, reasoning per row |
| T2 | Update loop restore to rebuild llm.ToolCall history from tool_iteration rows (assistant tool_calls -> tool result pairs) so resumed sessions replay correctly | Modify: internal/agent/loop_wiring.go | `go test ./internal/agent/ -run 'TestGateRestore|TestGateIteration' -count=1` | restore drops iterations | pass | Given persisted iteration rows; When restore runs; Then assistant tool_calls + tool results are reconstructed in order |
| T3 | Chat-surface filtering: session message reads default to chat view excluding tool_iteration (RPC param include_iterations bool default false on session.messages.get? keep wire: return all rows with entry_type; GUI/TUI chat renderer filters); ensure trace/tasks/exports include rows | Modify: internal/tui/** chat renderer, ui/flutter_ui/lib/features/home/** chat widgets (+ tests) | `go test ./internal/tui/... -count=1` && flutter test targeted files | iteration rows appear as duplicate bubbles | pass | Given session with iterations; When chat view renders; Then only user+final assistant bubbles show; trace tab shows iterations |
| T4 | Compaction/fork visibility: ensure iteration rows flow through GetMessagePath/compaction reparent unchanged; add filter only at render layers | Modify: internal/agent/handler.go tests only if needed; no store edits | `go test ./internal/agent/ -run 'TestGateIteration' -count=1` | iterations dropped from path | pass | Given compaction; Then iteration rows retained in tree; fork copies them |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] git diff proves store_sqlite.go, store.go, loop_reasoning_cycle.go, loop_turn_model.go, internal/llm/*, internal/metrics/* untouched
- [ ] `go test ./internal/agent/... -count=1` green; flutter analyze clean on touched files

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-C2 exact (entry_type value, dense per-row seq, ordering)
- [ ] Chat surfaces show one assistant bubble per turn; trace shows iterations
- [ ] Restore path proven by test
- [ ] No edits outside owned files

Output: APPROVED or gaps.

## Notes

Use the turn's live iteration records if already tracked in memory; otherwise reconstruct from the Conversation's assistant messages after the last user message. Timestamp each iteration with its response time (pass through; if absent use now).
