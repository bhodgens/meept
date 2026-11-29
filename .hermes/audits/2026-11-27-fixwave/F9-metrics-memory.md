# F9 — metrics/memory fix wave (M11, L1, L15)

Date: 2026-11-27. Branch main. Findings source:
`.hermes/audits/2026-11-27-bughunt.md` (M11, L1, L15) +
`05-voice-tools-others.md` (T-5, T-6) + `01-agent-dispatch-loop.md` (A-5).

## Commits (concern-split, all gates green, no --no-verify)

| Commit | Concern | Files |
|---|---|---|
| 81f13313 | M11/T-5 agent-dimension breakdown window index | internal/metrics/review_verdicts.go, review_verdicts_agent_plan_test.go (new) |
| 55305b0b | L1/A-5 review counters count final cycles only | internal/metrics/collector.go, review_counter_final_filter_test.go (new) |
| 998422ff | L15/T-6 compressed rows leave compress selection, reclaimable | internal/memory/tierpolicy/engine.go, internal/memory/distill_async.go, compress_reclaim_test.go (new) |

## M11 (81f13313)

- Added `idx_mrv_breakdown_agent_window(reviewed_model_id, agent_id,
  timestamp) WHERE scope != 'workflow'` — the twin of the L5 category
  index. Probe in the pin confirmed the audited defect plan: with the
  index dropped, the dim=agent query plans `SCAN ... USING INDEX
  idx_mrv_breakdown | USE TEMP B-TREE FOR GROUP BY`; with it,
  `SCAN ... USING INDEX idx_mrv_breakdown_agent_window` and no GROUP BY
  temp tree.
- **Placement lesson (pinned):** the CREATE INDEX lives AFTER the
  agent_id ALTER/backfill in `initReviewVerdictSchema`, not in the DDL
  block. The first cut put it in the DDL and broke
  TestVR_VERSION_2/TestVR_AGENT_3 — legacy DBs reopen through this
  function with a pre-agent_id table, so a DDL-block index on agent_id
  fails "no such column" before the migration runs. SQLite has no
  ALTER ADD INDEX; `CREATE INDEX IF NOT EXISTS` from this position is
  the additive, idempotent migration for existing DBs
  (TestVR_BREAKDOWN_PLAN_4 pins legacy-reopen + idempotence).

## L1 (55305b0b)

- **Chosen semantics (smaller diff):** `recordReviewMetrics` skips
  `RecordReviewResult` AND the `review.revision_cycles` record when
  `payload.IsFinal` is false. `review_source` is not decoded (is_final
  is the rollup-honoured predicate; A-5's review_source option was the
  larger-diff alternative). Counters now count FINAL cycles only,
  matching the L7 SQL rollups.
- **Pin-caught extra:** the first pin run failed —
  `review.revision_cycles` rode outside the initial guard. A-5 names
  it; it is inside the is_final filter now.
- Boundary kept: verdict-row persistence is NOT filtered (non-final
  rows still persist verbatim, pinned).

## L15 (998422ff)

- **Chosen semantics:** `planCompress` skips rows flagged
  `memory.RowCompressedKey` (`excludeCompressedRows`, mirroring the
  A3-2 excludeDemotedCopies shape). This makes the compressed row's
  same-pass eviction shield expire one pass after compression — the
  evict action then reclaims it. The alternative reading ("let the
  compressed tier count toward the band target") was rejected: Tokens
  is a live state number the selector cannot adjust from the
  candidate side without lying to the band math.
- `memory.metaStringFlag` exported as `MetaStringFlag` (thin wrapper,
  in-package alias kept) for the cross-package flag read.
- H7/A3-1 same-pass protection unchanged and pinned (no
  compress/evict overlap in one pass).

## Pins + vacuity (teeth) verification

- TestVR_BREAKDOWN_PLAN_3 (positive: index used, no GROUP BY temp
  tree, results stable; negative: dropped index regresses to the temp
  B-tree — plan output quoted in the commit body).
- TestVR_BREAKDOWN_PLAN_4 (legacy reopen: index appears exactly once,
  schema re-run idempotent).
- TestL1_Collector_NonFinalReviewDoesNotBumpCounters +
  TestL1_Collector_NonFinalVerdictRowsStillPersist. Probe: guards
  removed → pin fails (verified), restored byte-identical.
- TestL15_CompressSkipsCompressedRows,
  TestL15_HardBandSelectsDifferentCandidatesWithCompressedRows,
  TestL15_HardBandEvictReachesCompressedRows. Probe: filter line
  removed → ALL THREE fail (verified), restored byte-identical.

## Gate evidence

- `go test -count=1 ./internal/metrics/ ./internal/memory/...`:
  all 11 packages ok (before commits); re-run at final HEAD:
  metrics / memory / tierpolicy all ok.
- `gofmt -l internal/metrics internal/memory`: clean.
- Pre-commit hook chain: full 22-gate run passed on each commit
  (first M11 attempt was blocked by a sibling's concurrent
  `go clean -cache` nuking the build cache mid-vet — environmental,
  re-run green once the sibling finished).

## Shared-tree notes / disclosure ledger

- Arrived mid-sibling-merge (MERGE_HEAD, gh-186); held all commits
  until the merge concluded (3f628d4f), per shared-tree rules. No
  stash used.
- A sibling session concurrently ran `go clean -cache` while my
  commits' hooks vetted downstream packages: two pre-commit blocks
  were environmental (missing stdlib cache entries), not code. Both
  re-ran green.
- One `git commit` hit a sibling's transient index.lock; waited for
  process+lock to clear, re-ran unchanged.
- `docs/workflows/model-rating.md` doc lines: NOT touched (outside
  my ownership). The agent-dimension index is internal to
  initReviewVerdictSchema; the doc's model-rating workflow prose
  does not describe index internals, so no drift was introduced. If
  the doc later documents the breakdown indexes, name both
  idx_mrv_breakdown_window and idx_mrv_breakdown_agent_window.
- Surface-unacted observations: `handleReviewMetrics` also writes a
  `review.completed` RecordEvent (event log, not counter) for
  non-final rounds — left as-is (it's the audit event stream, and
  the L1 finding scoped the counters); flag if the event lane should
  also filter.
