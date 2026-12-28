# Compaction Outcome Telemetry - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G4: compaction entry JSON telemetry fields + writers + read surface.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Concurrency Group:** D
- **Audit references:** R9

## Goal

Record per-compaction outcome details in the compaction entry JSON: attempt, fallback_used, tokens_before, tokens_after, summary_model, failures list, preserving summary and compressed_ids. Expose through GetCompactionEntries and session trace.

## Context

- Compaction entry: entry_type='compaction', content JSON {summary, compressed_ids} (store_sqlite.go:2834-2980, CompactionContent struct).
- Compaction fails/fallbacks in internal/llm/context_compressor.go and internal/compress pipeline; writers pass content at InsertCompaction call sites.

## Verified Anchors

- internal/session/store_sqlite.go:2834-2980 (InsertCompaction, CompactionContent, GetCompactionEntries); internal/session/session.go:1508-1511 compaction insert.
- internal/agent/context_compressor.go:187,225,360-361,460-520; internal/llm/context_compressor.go.
- Session trace surface: internal/tui trace / GUI trace tab / session.messages.get entry_type=compaction.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- CompactionContent JSON fields: summary, compressed_ids, attempt int, fallback_used bool, tokens_before int, tokens_after int, summary_model string, failures []string.
- Writers at compaction success and failure paths (failure attempts recorded too).
- Readers return fields; trace view shows them when present.

### What This Leaf Consumes
- C-G4; master GC1 (timestamps).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Extend CompactionContent struct + defaults + persistence/read (getters decode new fields; missing fields default zero) | Modify: internal/session/store_sqlite.go, store.go | `go test ./internal/session/ -run 'TestGateCompactionTelemetry' -count=1` | fields absent | pass | Given new JSON; Then round-trip; legacy JSON without fields decodes fine |
| T2 | Populate telemetry at compaction writers (success: attempt, tokens_before/after, summary_model, fallback_used; failures: failure list entries) in agent/llm compression path | Modify: internal/agent/context_compressor.go, internal/llm/context_compressor.go, compaction insert call sites | `go test ./internal/agent/ ./internal/session/ -run 'TestCompactionTelemetry' -count=1` | fields zero/missing | pass | Given compaction with 2 attempts + fallback; Then entry JSON shows attempt=2, fallback_used=true, failures non-empty, token counts set |
| T3 | Surface telemetry in trace readers (session.messages.get already returns content; ensure TUI/GUI trace render shows summary fields when entry_type=compaction - add parsing if trace parser strips it) | Modify: internal/tui trace parser/model (+ test), ui/flutter_ui trace parsing if any | `go test ./internal/tui/ -run 'TestCompactionTrace' -count=1` | trace hides fields | pass | Given compaction entry; When trace rendered; Then telemetry shown |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] Legacy compaction JSON decodes unchanged
- [ ] `go test ./internal/session/... ./internal/agent/... -count=1` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G4 exact; no field renames; failure paths write failures
- [ ] No edits to store_export.go (sibling leaf 05)

Output: APPROVED or gaps.

## Notes

Token counts are estimates from the compressor's own accounting; if only one side is available set the other to 0, never negative.
