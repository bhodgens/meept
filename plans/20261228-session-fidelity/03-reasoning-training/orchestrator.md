# 03 Reasoning Retention + Training Fidelity - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 5 leaf documents (00T gate + 4 implementation)
- **Scope:** Retain model reasoning, persist per-iteration assistant rows with per-row tool-call sequences, capture tool schemas per call, and make training exports carry all of it.

## Goal

Model reasoning is parsed then dropped at the conversation boundary; intermediate tool-call iterations are never persisted as session_messages rows (a turn's tool calls all hang off the final assistant reply); tool schemas offered to the model are never stored; shadow/DPO exports omit reasoning, flatten tool calls, and have no tool schema reference. This branch fixes all of it: GC3 reasoning column, GC4 per-iteration rows + ordering, GC5 tool_schema_blobs + llm_calls hash columns, and a shadow export schema that carries reasoning, structured tool calls, and toolset hash atomically.

## Architecture

- internal/session: additive `session_messages.reasoning` column and `Message.Reasoning`; persistence copy taken from `llm.Response.Reasoning` BEFORE conversation history strips it. Provider-bound history keeps `llm.StripThinking` unchanged (do not re-send stored reasoning by default).
- internal/agent: chat turn persistence writes one `session_messages` row per assistant tool-call iteration (`entry_type="tool_iteration"`) with its own reasoning and its own `session_tool_calls` rows (dense seq per row), then one final `entry_type="message"` assistant row. Chat surfaces filter `tool_iteration`; trace/tasks/exports see all.
- metrics.db: content-addressed `tool_schema_blobs` + `llm_calls.toolset_hash`/`tool_count`, stamped at the single place where tools are finalized for a send.
- internal/shadow: capture + store + exporter carry reasoning, structured tool calls, toolset hash.

File ownership inside this branch (important, S2 runs concurrently with branch 02): leaf 01 owns internal/session/store_sqlite.go + store.go. Leaf 02 owns internal/agent/handler.go + loop_wiring.go + display filters; MUST NOT edit loop_reasoning_cycle.go, loop_turn_model.go, internal/llm/*, internal/metrics/*. Leaf 03 owns internal/llm/*, internal/metrics/store.go, internal/agent/loop_reasoning_cycle.go, loop_turn_model.go; MUST NOT edit handler.go or loop_wiring.go. Leaf 04 owns internal/shadow/* + docs.

## Interface Contracts

### C-C1: Reasoning column + wire (master GC3; owner 01-reasoning-store.md)

```
// session_messages: ADD COLUMN reasoning TEXT NOT NULL DEFAULT ''
// session.Message.Reasoning string `json:"reasoning,omitempty"`
// Save path: SaveMessages/SaveMessagesWithToolCalls persist Message.Reasoning for role=assistant
//   from the llm response BEFORE llm.StripThinking mutates history.
// Read path: session.messages.get returns reasoning on each message; fork/compaction copies it.
// Provider-history rule (unchanged): conversation history sent to the model stays stripped by llm.StripThinking.
```

### C-C2: Per-iteration persistence (master GC4; owner 02-per-iteration-persistence.md)

```
// entry_type value: "tool_iteration" (intermediate assistant row)
// Turn persistence shape (one session_messages tx):
//   for each assistant tool-call iteration: Message{role:"assistant", entry_type:"tool_iteration",
//     content:<iteration text>, reasoning:<iteration reasoning>, timestamp: iteration ts}
//     + ToolCall rows {tool_name, tool_call_id, arguments, result, seq dense 0..N-1 per row}
//   final assistant reply: Message{role:"assistant", entry_type:"message", content, reasoning}
// Display rule: chat bubble surfaces render only role user/assistant with entry_type "message" (hide tool_iteration);
//   trace, tasks step evidence, exports, GetMessagePath include tool_iteration rows.
// Restore rule: loop_wiring restore reconstructs llm.ToolCall history from iteration rows.
// Tool-call seq remains per message row; dense; order across a turn = session_messages.id then seq.
```

### C-C3: Tool schema capture (master GC5; owner 03-tool-schema-capture.md)

```
// metrics.db: CREATE TABLE IF NOT EXISTS tool_schema_blobs (
//   hash TEXT PRIMARY KEY, json BLOB NOT NULL, tool_count INTEGER NOT NULL, created_at TEXT NOT NULL)
// metrics.db llm_calls: ADD COLUMN toolset_hash TEXT NOT NULL DEFAULT ''
//                       ADD COLUMN tool_count INTEGER NOT NULL DEFAULT 0
// Canonicalization: sha256 hex of json.Marshal(tools) where tools is the exact []llm.ToolDefinition passed to
//   llm.WithTools. Empty/nil tools => hash "" and tool_count 0; no blob written.
// Write: recordUsageStore upserts blob (INSERT OR IGNORE) when hash non-empty and stores hash/count on llm_calls.
// Read: RPC metrics.toolset.get {hash} -> {hash, json, tool_count}; HTTP GET /api/v1/metrics/toolsets/{hash}.
```

### C-C4: Training export fidelity (owner 04-training-export-fidelity.md)

```
// internal/shadow schema_version = 2
// Message record: {role, content, reasoning?, tool_calls?: [{tool_call_id, name, arguments, result, seq}], toolset_hash?}
// shadow store: messages_json carries the new shape; export formats (jsonl/dpo/openai/alpaca) include reasoning when present;
// metadata includes toolset_hash; exporter accepts store rows at v1 and v2 (v1 rows export with empty new fields).
// gatecapture DPO and eval judge remain compatible (no field removals).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-reasoning-training-tests.md | leaf (test gate) | none | 40K | Gate |
| 01 | 01-reasoning-store.md | leaf | 00T validated | 55K | A |
| 02 | 02-per-iteration-persistence.md | leaf | 01 REVIEWED | 75K | B |
| 03 | 03-tool-schema-capture.md | leaf | 01 REVIEWED | 65K | B |
| 04 | 04-training-export-fidelity.md | leaf | 02, 03 REVIEWED | 70K | C |

Group B leaves are file-disjoint per the ownership list above (02: handler/loop_wiring/display; 03: loop_reasoning_cycle/llm/metrics). Same-package (internal/agent) concurrency: brief both to stay out of the other's files.

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-reasoning-training-tests.md. Validate in-session; delta protocol; commit; TESTS_VALIDATED.

### Phase 1: 01-reasoning-store
One task. Consumes C-C1, GC3; owns internal/session/store_sqlite.go, store.go.

### Phase 2: Group B (02 ∥ 03)
One delegate_task wave, two tasks. Briefs carry the file-ownership split verbatim. 02 consumes C-C1 + C-C2; 03 consumes C-C3.

### Phase 3: 04-training-export-fidelity
After 02 and 03 REVIEWED. Consumes C-C4 + C-C2/C-C3 shapes.

### Phase 4: Review, Commit, Integrate
In-session review per leaf; stage exact files; commit. Run branch Integration Test Plan; docs via `make docs-generate` + `make docs-check` (new RPC/HTTP surfaces documented); report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-C1..C-C4 exact (column names, entry_type value, hash scheme, RPC/HTTP shapes, shadow v2)
- [ ] Reasoning stored but NOT re-sent to providers (StripThinking test still passes)
- [ ] Per-iteration rows: real turn produces one row per iteration with matching tool calls (integration test)
- [ ] Tool schema blob hash equals sha256 of exact WithTools payload; warning-zone (no tools) call has empty hash
- [ ] No unwired field: blob read API and llm_calls columns have production readers (export uses hash)
- [ ] Shadow v1 rows still export; docs updated; no debug artifacts

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- New metrics columns via migrationAddColumn pattern (metrics/store.go:523-533).
- JSON canonicalization deterministic (no map iteration order issues: []ToolDefinition is ordered slice).
- Flutter display filters use existing entry_type field; no new hex/palette usage.
- Update generated docs (`make docs-generate`) and `docs/generated/llms-readme-full.txt` when exported surface changes; `make docs-check` green.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R3 | "we should be retaining reasoning, that's extremely important for training!" | leaves 01, 02, 04 | 00T gate |
| R5 | "tool schemas: what does this mean, and why would we want it?" | leaf 03 (+ 04 usage) | 00T gate |
| R7 | "tool-call seq: isn't this important for training?" | leaf 02 per-iteration ordering | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-reasoning-training-tests.md | COMPLETE | 1 | landed 26ca880f7 |
| 01-reasoning-store.md | COMPLETE | 1 | landed 26ca880f7 |
| 02-per-iteration-persistence.md | COMPLETE | 1 | landed 26ca880f7 |
| 03-tool-schema-capture.md | COMPLETE | 1 | landed 26ca880f7 |
| 04-training-export-fidelity.md | COMPLETE | 1 | landed 26ca880f7 |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-reasoning-training-tests | 20m | 70 | full | none |
| 01-reasoning-store | 25m | 90 | full | none |
| 02-per-iteration-persistence | 30m | 130 | full | agent loop tests (~5m) |
| 03-tool-schema-capture | 30m | 110 | full | metrics tests (~3m) |
| 04-training-export-fidelity | 30m | 110 | full | shadow suite (~3m) |

Dispatch policy: one wave per group; stall-watchdog default; declared suite runs are gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/... ./internal/agent/... ./internal/metrics/... ./internal/shadow/... -count=1` green.
3. Fake-provider chat turn with 2 tool iterations + final answer: assert 3 assistant rows persisted (2 tool_iteration + 1 message), each iteration row has reasoning + its tool_calls with dense seq from 0, provider-bound history (capture request) has NO reasoning fields.
4. llm_calls rows for the turn have toolset_hash non-empty and tool_schema_blobs has exactly one blob matching sha256; `metrics.toolset.get` returns it.
5. Shadow export of the turn: jsonl row includes reasoning text, structured tool_calls array, toolset_hash; v1 legacy shadow row exports cleanly.
6. GUI/TUI chat view of the session shows only the user + final assistant bubble; trace view shows iteration rows.

## Test Gate

Test leaf: 00T-reasoning-training-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F4a | reasoning column persists + read wire + fork copy | C-C1 | TestReasoningPersist, TestReasoningForkCopy, TestReasoningStrippedFromProvider | n/a | VALIDATED |
| F4b | per-iteration rows + per-row seq + display filter | C-C2 | TestPerIterationRows, TestIterationSeqDense, TestDisplayFilter | e2e chat tool turn | VALIDATED |
| F4c | tool_schema_blobs + llm_calls hash + read API | C-C3 | TestToolsetHashStable, TestBlobUpsert, TestToolsetRPCDeprecated | n/a | VALIDATED |
| F4d | shadow v2 export carries reasoning/tool_calls/hash; v1 compatible | C-C4 | TestShadowExportV2, TestShadowExportV1Compat | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Re-sending stored reasoning to providers stays off (StripThinking rule unchanged).

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
