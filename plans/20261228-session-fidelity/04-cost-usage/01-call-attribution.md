# Call Attribution - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-D1: context CallScope + scope every production LLM call; canonical session id.
- **Dependencies:** 00T validated
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** A
- **Audit references:** R4

## Goal

Every LLM call recorded in metrics.db llm_calls must carry session_id (canonical session-* id), task_id, goal_id, and agent_id. Scope travels with context so auxiliary callers (memory consolidation/distill/bridges, title generation, compression, vision) are attributed too.

## Context

- Existing scoping: internal/llm/client.go:2014-2025 WithTaskScope/WithAgentScope set chatOptions; :1801-1814 resolves attribution; agent loop stamps scope at loop_failover.go:71-89 and loop_scope.go:17-30.
- Live data: 71% agent_id empty, 72% session_id empty, 100% task_id/goal_id empty; auxiliary callers call Chat(ctx, msgs) unscoped (memory/consolidation.go:853, consolidation_compact.go:114, distill.go:760, bridges.go:105).
- Do NOT edit internal/metrics/store.go (leaf 03 owns it); LLMCallRecord already has SessionID/TaskID/GoalID/AgentID fields - set them through existing options/scope.

## Verified Anchors

- internal/llm/client.go:1801-1814,2014-2025,3041,3058-3066.
- internal/agent/loop_failover.go:71-89; loop_scope.go:17-30; handler.go:2062-2099 (turn accounting session).
- internal/agent/delegate.go (child scopes), internal/agent/tactical.go (task scope context).
- internal/memory/consolidation.go:853, consolidation_compact.go:114, distill.go:760, bridges.go:105.
- internal/services/title_gen.go or internal/session/title gen call path; internal/llm/context_compressor.go (compression calls).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- internal/llm/scope.go: CallScope{SessionID,TaskID,GoalID,AgentID}; WithCallScope(ctx,...); CallScopeFromContext(ctx).
- Precedence: explicit call-option scope > ctx scope > empty.

### What This Leaf Consumes
- C-D1; master GC6.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add internal/llm/scope.go + wire precedence into client attribution so ctx scope fills missing fields; canonicalize session id (strip conv- by resolving via session store lookup callback when available; never record conv-*) | Modify: internal/llm/scope.go (new), internal/llm/client.go | `go test ./internal/llm/ -run 'TestGateScope' -count=1` | helpers missing / conv-* recorded | pass | Given ctx scope; Then call record carries fields; explicit option wins; conv-* resolved to session id or left empty if unresolvable |
| T2 | Stamp scope in agent turn paths: user turns, task-scoped steps, delegate children, voice/employee turns pass full CallScope (session id, task id, goal id, agent id) | Modify: internal/agent/loop_failover.go, loop_scope.go, handler.go, delegate.go, internal/daemon/voice_employee.go, employee_chat_session.go | `go test ./internal/agent/ -run 'TestGateScope|TestGateAuxScope' -count=1` | fields empty | pass | Given a turn with task+goal; Then llm_calls rows have all four ids |
| T3 | Fix auxiliary callers to pass ctx scope (memory consolidation/distill/bridges, title generation, compression, vision) | Modify: internal/memory/consolidation.go, consolidation_compact.go, distill.go, bridges.go; title/compression caller sites | `go test ./internal/memory/ ./internal/agent/ -run 'TestGateAuxScope' -count=1` | rows unscoped | pass | Given memory job running under a session ctx; Then llm_calls rows attributed |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] grep audit: every production Chat( call site passes a ctx with scope or documents why none exists (auxiliary list exhausted)
- [ ] `go build ./... && go vet ./...` clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-D1 exact; explicit > ctx precedence tested
- [ ] Canonical session id rule enforced (no conv-* in llm_calls)
- [ ] Auxiliary call sites all covered; no edits to internal/metrics/store.go

Output: APPROVED or gaps.

## Notes

If a conv-id resolution needs the session store, pass a resolver func via daemon wiring into the llm client config (do not import session package from llm).
