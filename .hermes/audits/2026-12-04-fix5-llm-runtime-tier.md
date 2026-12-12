# Fixer 5 — LLM runtime manager + tier metadata (B-04, B-05, F-2)

Branch `main`, finished at HEAD `6cf11f84a` (shared tree, heavy sibling traffic).
Gate: `go test -count=1 -p 1 ./internal/llm/` green **twice consecutively**
(90.9s / 94.0s) at final HEAD, plus targeted red-proof runs per finding.

## B-05 — L2 tier-depth float64 (MED) — FIXED

**Root cause confirmed at HEAD:** `cachedResponseWire.toResponse`
(token_cache_l2.go) returned the raw `json.Unmarshal` product; `encoding/json`
decodes every JSON number as `float64`, so `llm_tier_depth` came back as
`float64` on every L2 hit while the fresh path (tier_policy.go `stampMetadata`)
stamps `int`. Both consumers (`client.go:2965` and `internal/agent/loop.go`
`tierMetadataFromResponse`) assert `.(int)`, so L2 hits silently recorded the
`-1` no-tier-signal sentinel — self-contradictory ledger rows (tier present,
depth -1) and diverging L1-vs-L2 Metadata.

**Fix at the cache-restore boundary** (as instructed): `toResponse` now calls
`normalizeRestoredMetadata`, which coerces `MetaKeyLLMTierDepth` back to `int`
in place (the map is always a fresh Unmarshal product, never shared with a
live Response). A cache-hit response's Metadata is now type-identical to a
fresh call's. `llm_tier` (string) and `llm_tier_degraded` (bool) round-trip as
their Go types already; only the depth key has a type-sensitive consumer.

**Pins** (`token_cache_l2_metadata_test.go`, both round-trip tests updated):
depth goes in as `int` (the fresh-path type) and must survive the exact
`.(int)` consumer assertion; every round-tripped key is additionally asserted
`reflect.TypeOf`-identical. Public JSON shape pin
(`TestResponsePublicJSONOmitsMetadata`) untouched and green.

**Red-proofed:** disabling the `normalizeRestoredMetadata` call turns
`TestCoordinatorL2HitRestoresMetadataAfterL1Eviction` RED with exactly
`Metadata["llm_tier_depth"] type = float64, want int` + the consumer-contract
failure. Restored → green.

## B-04 — auto-restart first-registrant-wins (MED) — FIXED

**Root cause confirmed:** `attemptAutoRestart` gated on
`ep.cfg.RestartEnabled` (the seed/first-registrant cfg); `mergeProviderLocked`
never folded `RestartEnabled`/`RestartMaxAttempts`/`RestartCooldown`. A
provider merging in with `restart_policy.enabled: true` got no recovery on a
shared subprocess whose first registrant disabled it — the exact #216 shape
b8ac041a8 fixed for `auto_stop`.

**Fix** (`runtime_manager.go`), same fold semantics as `foldAutoStopLocked`:
- `foldRestartLocked` / `partitionRestartLocked` /
  `providersWithoutRestartLocked` — OR-fold over every merged provider's OWN
  `m.configs[pid].RestartEnabled`, with the conflict WARN posture identical to
  StopAll's (`restart_true_providers` / `restart_false_providers` + endpoint).
- Attempt budget/cooldown resolve across the restart-true providers
  (`foldedRestartMaxAttemptsLocked` / `foldedRestartCooldownLocked`, tightest
  positive bound wins, seed-cfg fallback).
- `restartState` is armed **on demand** when the fold says restart but the
  endpoint never armed one — this removes the second half of the wedge
  (`ep.rs` was only created when the FIRST registrant enabled restart).
- StopAll still wins (the `m.shutdown` re-checks are upstream and untouched).

**Pins** (`runtime_manager_b04_restartfold_test.go`, internal package, drives
the REAL `makeHealthCallback` seam): four-way fold table
(conflict-first-false / conflict-first-true / both-false / both-true) asserting
restart-attempted, WARN presence, both provider ids in the WARN payload, and
restartState arming.

**Red-proofed:** reverting the fold to the seed-cfg gate makes
`conflict_first_false_second_true` RED with `restart attempted = false` and
drops the WARN in both conflict cases. Restored → green.

## F-2 — sweep judges auto_stop per-config while StopAll folds OR (MED) — FIXED

Both CONFIG-side sites reconciled to StopAll's OR-fold; the RECORD side is
untouched (F57/F58 per-record semantics preserved per the task):

1. **Manager sweep** (`runtime_sweep.go sweepCandidatesLocked`): for a
   multi-provider shared endpoint (`len(ep.providers) > 1` — the scope guard,
   single-provider endpoints keep their own config untouched), the endpoint's
   seed cfg participates in `foldAutoStopLocked`. When the fold flips a
   spared endpoint to sweepable, a **shallow copy** with `AutoStop=true` is
   contributed (the live `*RuntimeConfig` is never mutated, so the live-owner
   veto and StopAll still see the original). The fold flipping an endpoint
   emits the same conflict WARN posture StopAll has.
2. **Raw config path** (`endpointSparedSet`, the doctor shape): configs are
   grouped by endpoint key; an endpoint is spared only when **no** config in
   its group folds true. A lone false config, an all-false group, and any
   config with no endpoint key behave byte-identically to before. Records
   keep their exact per-record sparing (pid-gone expiry, F78) and
   `sweepableRecord` / `sweepableEndpoint` are untouched.

**Pins** (`runtime_sweep_f2_fold_test.go`): manager-side fold (sweepable copy +
WARN payload + seed-config non-mutation + all-false-stays-spared +
single-provider-stays-spared); raw-path fold (false+true on one key → sweepable;
all-false → spared; F57 single-false-outvotes-stale-record stays green);
end-to-end `SweepOrphanRuntimes` reap of a folded endpoint's leftover with the
WARN present.

**Red-proofed both sites independently:** disabling the manager fold →
`TestSweepCandidates_FoldsSharedEndpointAutoStop` RED (AutoStop=false, WARN
missing); restoring per-config sparing in `endpointSparedSet` →
`TestFindOrphanRuntimesWithRecords_ConfigFoldFreesSharedEndpoint` RED (the
conflicted endpoint's leftover survived). Both restored → green, and all
pre-existing spare pins (`TestSweepOrphanRuntimes_LeavesRecordWithAutoStopFalseAlone`,
F57/F58/F78/F61 pins, `TestFindOrphanRuntimes`) stayed green throughout.

## Commits

Content is on main and verified at HEAD's ancestry, but the **attribution is
crossed** by shared-index collisions with sibling fixers committing
concurrently:

- **`7943878b4`** carries ALL my fix code (runtime_manager.go, runtime_sweep.go,
  token_cache_l2.go, both pin-test files — 7 files, 763 insertions) but wears
  the TUI sibling's message ("fix(tui): preserve event-sourced
  SupervisorCategory…", bughunt C-5). It landed while my
  pathspec-limited `git commit -- <files>` was beating on the same ref: two
  earlier attempts (eaad295fc, f914589ed) swept staged sibling files
  (internal/agent, internal/tui) into my commits via the shared index and were
  soft-reset; the sibling then committed from the index that still held my
  staged files. My sixth commit attempt failed with
  `cannot lock ref 'HEAD': is at 7943878b4…` — the ref had moved under it.
  The TUI sibling then re-committed their own two files cleanly as
  `ee07d3900e`, so 7943878b4's *content* is exclusively mine despite its
  message. Rewriting it would require rebasing five sibling commits (C-3,
  C-4, C-5 GUI, D-05, B-02) — left alone deliberately.
- **`6cf11f84a`** (correct message): flake fix — the B-04 pin's cleanup raced
  the restart goroutine's fresh `sleep 30` spawn (TempDir `directory not
  empty` once in the full gate, never in isolation); the cleanup now settles
  the goroutine and stops via synchronous `StopProvider`.

Verified at final HEAD: `foldRestartLocked` in committed runtime_manager.go,
`normalizeRestoredMetadata` in committed token_cache_l2.go, the sweep fold in
committed runtime_sweep.go, both new pin files committed; working tree for
internal/llm carries only sibling-owned drain-seam edits (anthropic.go /
client.go / codex.go — B-06, another fixer's).

## Files

- `internal/llm/token_cache_l2.go` — restore-boundary normalization (B-05)
- `internal/llm/runtime_manager.go` — restart fold + WARN + on-demand
  restartState + folded budget/cooldown (B-04)
- `internal/llm/runtime_sweep.go` — manager-side config fold in
  `sweepCandidatesLocked` + grouped config fold in `endpointSparedSet` (F-2)
- `internal/llm/token_cache_l2_metadata_test.go` — type-identity pins (B-05)
- `internal/llm/runtime_manager_b04_restartfold_test.go` — new (B-04, + flake fix)
- `internal/llm/runtime_sweep_f2_fold_test.go` — new (F-2)

Not touched (per ownership rules): internal/daemon/**, internal/agent/**
(the B-02/B-07 fix there is a sibling's), config/meept.json5,
internal/config/schema.go, docs/generated/*, drain-seam files.

## Observations (unacted, per the surface rule)

- `internal/daemon/daemon.go`, `internal/agent/loop.go` hold sibling WIP in
  the working tree at report time (B-01/B-02 fixes by other fixers) — not
  mine to verify or commit.
- The B-04 conflict WARN fires per unhealthy edge (inside
  `attemptAutoRestart`), not once per registration like StopAll's: an
  endpoint flapping with a persistent restart-policy conflict logs the WARN
  repeatedly. Matches the "same WARN posture" instruction, but a
  registration-time WARN (in `mergeProviderLocked`, next to the pid_file one)
  would be quieter if log volume becomes a concern.
- `docs/configuration/llm-lifecycle.md` §Graceful-Shutdown and
  §Orphaned-Runtimes still describe `auto_stop_on_exit` per-endpoint without
  mentioning the OR-fold or the sweep's fold; §Auto-Restart likewise doesn't
  document the restart fold on shared endpoints. The doc work belongs to the
  docs-truth pass, not this fixer's file set.
- `group` handling in `endpointSparedSet` keys solely on `EndpointKey`; two
  providers that normalize to different keys but share a PID file keep the
  old per-config pid_file sparing (unchanged from pre-fold behavior).
