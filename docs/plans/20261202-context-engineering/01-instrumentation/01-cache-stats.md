# Cache Stats Store Helpers — Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The gate tests ALREADY EXIST (RED)
> in e2e/suites/context-engineering/telemetry_test.go — your job is to make
> them pass; do NOT delete, skip, weaken, or rewrite any gate test (report
> suspected-wrong gate tests to the orchestrator instead). Do NOT commit —
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. After writing a file, do NOT read it back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C1 store helpers (SessionCacheStats, DetectCacheBreak,
  CacheStats type) + verified parse-gap report for cached-token capture.
- **Dependencies:** none
- **Estimated Context:** 60K
- **Budget:** wall 15m | calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** root master.md C1; report section 3 M0

## Goal

Add two read helpers on `metrics.Store` (contract C1, verbatim in
../orchestrator.md) over the EXISTING llm_calls columns, and produce a
verified parse-coverage report so the orchestrator knows whether any
client path drops cached-token counts.

## Context

- internal/metrics/store.go — llm_calls schema at :271-273
  (tokens_cached, cache_creation_tokens columns; tokens_sent,
  tokens_received also present); RecordLLMCall at :901; LLMCallRecord
  struct at :859 (TokensCached, CacheCreationTokens, SessionID fields);
  existing aggregation query style at :1036 (SUM(...) AS ...).
- The store is SQLite via the repo's modernc driver; follow existing
  query patterns in this file (two-value reads; context param where the
  file uses it).
- Parse sites to verify (grep, do not trust this list blindly):
  internal/llm/client.go CachedTokens constructions (:2750, :2899, :3073,
  :3102, :3145, :3337, :3346, :3797-3798, :3815, :3914, :3924) and
  internal/llm/anthropic.go CacheCreationTokens (:319, :1610, :2028,
  :2128, :2234). Confirm each site fills BOTH fields where the provider
  reports them; note any streaming final-usage path that drops one.

## Verified Anchors

- internal/metrics/store.go:271 — `tokens_cached INTEGER NOT NULL DEFAULT 0`
- internal/metrics/store.go:273 — `cache_creation_tokens INTEGER NOT NULL DEFAULT 0`
- internal/metrics/store.go:859 — type LLMCallRecord struct (SessionID, TokensCached, CacheCreationTokens)
- internal/metrics/store.go:901 — func (s *Store) RecordLLMCall(record LLMCallRecord)
- internal/llm/models.go:168-175 — TokenUsage fields incl. CachedTokens, CacheCreationTokens
- internal/llm/client.go:2899-2902 — non-streaming record: TokensCached: usage.CachedTokens
- internal/llm/anthropic.go:1610 — CacheCreationInputTokens mapping

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Contract C1 verbatim (../orchestrator.md Interface Contracts section):
package metrics
func (s *Store) SessionCacheStats(sessionID string) (CacheStats, bool)
func (s *Store) DetectCacheBreak(sessionID string) (bool, error)
type CacheStats struct{ CachedTokens, UncachedTokens, OutputTokens, Calls int64; HitRatio float64 }
```

### What This Leaf Consumes

- Existing Store methods/query patterns only; no new deps.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Gate tests RED confirmation: run the three telemetry gate tests, capture RED reasons (undefined Store methods) | none (read-only) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestSessionCacheStats|TestDetectCacheBreak -count=1` | methods undefined | RED evidence captured |
| T2 | Add CacheStats type + SessionCacheStats per C1 (SUM over llm_calls WHERE session_id = ?; UncachedTokens floor 0; HitRatio guard denom 0; no rows -> ok=false) | Modify: internal/metrics/store.go (helpers section near AvgTTFTMs ~:998); assertions appended to an EXISTING internal/metrics unit test file if a pinned edge case needs one (no new test files) | `go test -p 2 ./internal/metrics/ -count=1` | methods undefined (gate) | gate tests T2 rows GREEN |
| T3 | Add DetectCacheBreak per C1: latest two non-error rows for session; true iff row_n.cached < row_{n-1}.tokens_sent/2; <2 rows -> false,nil | Modify: internal/metrics/store.go | same as T2 | undefined (gate) | GREEN |
| T4 | Parse-gap verification report: grep every CachedTokens/CacheCreationTokens construction site; for each, one line: file:line, path (streaming/non-streaming/anthropic/codex), fields filled, verdict OK/GAP | none — report in completion report | `grep -rn "CachedTokens:" internal/llm/client.go internal/llm/anthropic.go | wc -l` | n/a | report delivered; every GAP listed with file:line + missing field |

## Self-Verification Checklist

- [ ] Gate tests passing: `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestTelemetryTokensRecorded|TestSessionCacheStats|TestDetectCacheBreak -count=1`
- [ ] `go build ./internal/metrics/ ./internal/llm/` clean; `go vet` clean
- [ ] `gofmt -l internal/metrics/` empty
- [ ] C1 signatures exact; no migration added
- [ ] Parse-gap report complete in the completion report
- [ ] No new test files; assertions appended to existing files only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.
**Discovered issues:** report every NEW problem found (flakes, foreign-code
regression risk, out-of-scope defects) with evidence — the orchestrator
files each as a GitHub issue at discovery.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Parse-gap report:** the T4 table

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched (`git diff e2e/` empty)
- [ ] C1 exact: names, receiver, ok=false on no rows, floor on Uncached
- [ ] SQL parameterized (no string-built session ids — injection surface)
- [ ] No scope creep; no debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- HitRatio is informational for ops; consumers (masking, rewind) use raw
  sums. Keep HitRatio math float64 with a zero-denom guard (no NaN).
- sessions with thousands of rows: SUM over an indexed session_id — check
  whether an index exists on llm_calls.session_id (grep CREATE INDEX); if
  absent, note it in the report; do NOT add a migration in this leaf.
