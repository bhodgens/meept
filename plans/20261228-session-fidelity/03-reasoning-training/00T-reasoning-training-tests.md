# 00T Reasoning + Training Fidelity Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 03 features F4a-F4d.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R3, R5, R7

## Goal

Author RED tests for reasoning persistence, per-iteration assistant rows with dense per-row tool-call seq, tool schema blob capture, and shadow export v2 fidelity.

## Context

- Targets: internal/session/store_sqlite.go, store.go; internal/agent/handler.go, loop_wiring.go, loop_reasoning_cycle.go; internal/metrics/store.go; internal/shadow/{models,store_sqlite,manager,exporter}.go.

## Verified Anchors

- internal/agent/conversation.go:497,507,605 (StripThinking on add/restore); internal/llm/reasoning_strip.go:37-46.
- internal/llm/models.go:734-755 (ResponseMessage.ReasoningContent/Reasoning/ReasoningText), :196-210 Response.Reasoning.
- internal/agent/loop_reasoning_cycle.go:177-193 (tools built), :615 WithTools, :1082-1093 reasoning snapshot.
- internal/agent/handler.go:2042-2125 persistExchangeWithTurn; :2205-2245 turnToolCalls; :2110 SaveMessagesWithToolCalls.
- internal/session/store_sqlite.go:300-311 session_tool_calls UNIQUE(message_id,seq); :1397-1497 SaveMessagesWithToolCalls.
- internal/metrics/store.go:270-295 llm_calls schema; :523-533 additive column pattern; :956-1017 RecordLLMCall.
- internal/shadow/exporter.go:20-24,181-191,237-244; store_sqlite.go:92-108; manager.go:259-292,642-686.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-C1..C-C4 shapes in ../orchestrator.md.

### What This Leaf Consumes
C-C1..C-C4.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Reasoning column/wire/fork/strip tests | Create: internal/session/reasoning_gate_test.go | `go test ./internal/session/ -run 'TestGateReasoning' -count=1` | column/field undefined | pass | Given Message.Reasoning set; When saved+read; Then value round-trips; fork copies; llm.StripThinking still strips for provider |
| T2 | Per-iteration persistence tests | Create: internal/agent/persistence_gate_test.go (adapt package name) | `go test ./internal/agent/ -run 'TestGateIteration' -count=1` | single-row collapse | pass | Given a turn with 2 tool iterations + final; When persisted; Then 3 assistant rows with entry_type tool_iteration/tool_iteration/message; tool_calls attach per row, seq 0..N-1 dense |
| T3 | Tool schema blob tests | Create: internal/metrics/toolset_gate_test.go | `go test ./internal/metrics/ -run 'TestGateToolset' -count=1` | table/columns missing | pass | Given tools slice; Then hash deterministic sha256(json.Marshal), blob upsert idempotent, llm_calls carries hash+count |
| T4 | Shadow v2 export tests | Create: internal/shadow/export_gate_test.go | `go test ./internal/shadow/ -run 'TestGateShadowV2' -count=1` | v2 fields missing | pass | Given captured turn with reasoning/tool calls/hash; When exported; Then jsonl/dpo rows contain them; v1 stored rows export without error |

## Self-Verification Checklist

- [ ] Gate tests written and RED output captured
- [ ] No source modified; no existing tests weakened

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] F4a-F4d covered 1:1 with exact field names/signatures
- [ ] Tests assert provider history stays stripped

Output: APPROVED or gaps.

## Notes

For the persistence test, reuse the existing fake messageSaver / chat handler test seams; do not spin a daemon.
