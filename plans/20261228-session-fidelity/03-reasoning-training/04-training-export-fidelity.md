# Training Export Fidelity - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-C4: shadow capture/store/export carry reasoning, structured tool calls, toolset hash (schema v2).
- **Dependencies:** 02, 03 REVIEWED
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** C
- **Audit references:** R3, R5, R7

## Goal

Make `meept shadow export` (jsonl/dpo/openai/alpaca) and the shadow store carry the full trajectory: per-message reasoning, structured tool calls (id/name/arguments/result/seq), and the toolset hash that resolves to the captured schema blob. Legacy v1 records still export.

## Context

- Shadow models/store/capture/exporter currently keep only role+content, flatten tool calls to text, and store no reasoning or schemas:
  - internal/shadow/models.go:58-61, store_sqlite.go:92-108, manager.go:259-292,642-686, exporter.go:20-24,181-191,237-244.
- Reasoning and iteration rows now exist in session messages (leaf 01/02) and toolset hash on llm_calls (leaf 03).

## Verified Anchors

- internal/shadow/exporter.go:20-24 formats, :181-191 jsonl row, :237-244 dpo row.
- internal/shadow/store_sqlite.go:92-108 messages_json/student_content schema.
- internal/shadow/manager.go:259-292 capture; :642-686 tool flatten.
- internal/shadow/models.go:58-61 message record.
- internal/gatecapture/export_dpo.go:12-24 (consumer compatibility).
- internal/eval/judge.go StepsFromMessages (consumer compatibility).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- shadow schema_version = 2 message JSON: {role, content, reasoning?, tool_calls?: [{tool_call_id,name,arguments,result,seq}], toolset_hash?}; export metadata includes toolset_hash.
- Export formats preserve reasoning + structured tool_calls; consumers tolerate missing fields.

### What This Leaf Consumes
- C-C1 reasoning, C-C2 iteration rows (tool calls per assistant row), C-C3 toolset_hash.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Extend shadow models + store to v2 message shape (reasoning, tool_calls array, toolset_hash) with v1 read compatibility | Modify: internal/shadow/models.go, store_sqlite.go | `go test ./internal/shadow/ -run 'TestGateShadowV2' -count=1` | new fields absent | pass | Given v2 message JSON; Then round-trips; Given v1 rows; Then read/export succeeds with empty new fields |
| T2 | Capture path populates reasoning, structured tool calls (from iteration rows / live records), toolset_hash (from call record) | Modify: internal/shadow/manager.go, middleware.go (if capture carries them) | `go test ./internal/shadow/ -run 'TestGateShadowCapture' -count=1` | capture still flattens/omits | pass | Given a chat turn with iterations + reasoning + toolset hash; When captured; Then stored record has full fields |
| T3 | Exporter writes reasoning + structured tool_calls + toolset_hash in jsonl and dpo (and openai/alpaca where applicable); docs updated | Modify: internal/shadow/exporter.go (+ docs/features.md or shadow docs section) | `go test ./internal/shadow/ -run 'TestGateShadowV2' -count=1` | export row missing fields | pass | Given v2 record; When each format exports; Then reasoning and tool_calls present and parsing succeeds |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/shadow/... ./internal/gatecapture/... ./internal/eval/... -count=1` green
- [ ] `make docs-check` green after doc updates

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-C4 exact; v1/v2 compatibility proven
- [ ] Consumers (gatecapture, eval judge) unaffected (tests green)
- [ ] Docs updated for export shape

Output: APPROVED or gaps.

## Notes

Do not alter existing top-level keys; additions are additive and omitempty-equivalent.
