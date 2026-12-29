# Aging Policy: keep hot, roll together, prune - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The branch test gate ALREADY
> EXISTS and is committed (`e2e/suites/session-collections/aging_policy_test.go`): make it pass GREEN.
> Implement ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate test - report a
> suspected-wrong gate test to the orchestrator instead. Do NOT commit. Do NOT run git add. Do NOT
> use read_file on existing source files - explore with search_files or terminal cat. After writing a
> file, do NOT read it back; write once and stop. Report what you built, files touched, deviations,
> and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contracts C2 + C3: the four `[session.aging]` knobs with defaults/validation, effective-value getters, `archive.Options` additions, R5 eligibility rules over `session_collection_members`, R6 roll-together unit rolling, R7 prune path with `RolloverReport.Pruned`, daemon boot wiring, and the `docs/workflows/archive.md` update.
- **Dependencies:** `01-collections-store.md` REVIEWED (C1 tables/methods exist); gate `00T-backend-tests.md` validated
- **Estimated Context:** 85K
- **Budget:** wall 30m | tool calls 140 | thinking full
- **Budget exceptions:** `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...` (~2-4m declared bounded sweep)
- **Concurrency Group:** B

## Goal

Make a collection a retention promise at the global-aging layer: collection members stay hot
(`never_archive_hot`, default on) or get a `keep_hot_days` override (no archived/cold grace),
a collection can roll to ONE archive file as a unit (`roll_together`, default on), and eligible
sessions can be pruned instead of archived (`prune_instead_of_archive`). Non-members are unchanged.

## Context

- Config: `internal/config/schema_workflow.go:589` `AgingConfig`; `:617` `NormalizeSessionAgingDefaults`;
  `:634` `ValidateSessionAging`; defaults struct literal `internal/config/schema_defaults.go:1116`
  (`Aging: AgingConfig{...}`); load-boundary hook `internal/config/config.go:403`.
- Archive: `internal/session/archive/manager.go:25-26` default grace constants, `:37` `Options`,
  `:68` `RolloverReport`, `:99` `NewManagerWithOptions` (defaults applied around `:129-134`),
  `:155` `nowUTC`.
- Eligibility: `internal/session/archive/eligibility.go:26` `Eligible`, `:95` `ineligibleReason`,
  `:104` current-month rejection, `:145` `parseActivityTime`, `:153` `hasAttachedClients`,
  `:168` `childDescriptorsPresent`, `:184` `leaseActive`.
- Rollover: `internal/session/archive/rollover.go:59` `Rollover`, `:162` `loadCandidates`
  (bucket resolved at `:174` via `archiveFileName(at)`), `:193` `rolloverSession`,
  `:456` `deleteHotAndMarkDone`, `:482` `deleteAggregateTx`;
  `internal/session/archive/archive_file.go:31` `archiveFileName(lastActivity time.Time) string`.
- Daemon: `internal/daemon/components_boot_session.go:110-133` builds `archive.Options` and calls
  `archive.NewManagerWithOptions` at `:122`; ticker at `internal/daemon/session_aging_wiring.go:59`.
- Docs: `docs/workflows/archive.md:52` Eligibility, `:70` Rollover, `:114` Configuration and surfaces.
- File ownership: you own `internal/config/*`, `internal/session/archive/*`,
  `internal/daemon/components_boot_session.go`, `docs/workflows/archive.md`. Do NOT edit
  `internal/session/session.go`, `internal/session/store*.go`, `internal/session/collections*.go`
  (leaf 01/03 own them); read C1 tables directly with SQL (`session_collection_members`).

## Verified Anchors

- internal/config/schema_workflow.go:589,617,634 - `AgingConfig`, `NormalizeSessionAgingDefaults`, `ValidateSessionAging`.
- internal/config/schema_defaults.go:1116 - `Aging: AgingConfig{...}` default literal.
- internal/session/archive/manager.go:25-26,37,68,99,129-134,155 - defaults, `Options`, `RolloverReport`, constructor, `nowUTC`.
- internal/session/archive/eligibility.go:26,95,104,145,153,168,184.
- internal/session/archive/rollover.go:59,162,174,193,456,482.
- internal/session/archive/archive_file.go:31 - `archiveFileName`.
- internal/daemon/components_boot_session.go:110-133 - archive options + `NewManagerWithOptions`.
- docs/workflows/archive.md:52,70,114.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- C2 exact `AgingConfig` additions, `EffectiveNeverArchiveHot()`, `EffectiveRollTogether()`,
  `NormalizeSessionAgingDefaults` (`KeepHotDays == 0 -> 90`), `ValidateSessionAging`
  (`KeepHotDays >= 0`).
- C3 exact `archive.Options` additions (`KeepHotDays`, `NeverArchiveHot`, `RollTogether`,
  `PruneInsteadOfArchive`), `RolloverReport.Pruned []string`, and the R5/R6/R7 semantics.
- Daemon boot wiring populating the four options from `cfg.Session.Aging`.
- Updated `docs/workflows/archive.md`.

### What This Leaf Consumes

- C1 Collections data model (owner 01-collections-store.md) - the `session_collection_members` table
  and `session_collections(id)`: read-only SQL inside package `archive`; do not import a new package
  or call new Store methods you do not own (use `m.hotDB`).
- C6 Tests - `e2e/suites/session-collections/aging_policy_test.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | C2 config knobs + effective getters + defaults + validation | Modify: `internal/config/schema_workflow.go`, `internal/config/schema_defaults.go` (`:1116`) | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestAgingPolicy` | compile-RED: `KeepHotDays` etc. undefined | config arm GREEN | Given zero `AgingConfig`; When `NormalizeSessionAgingDefaults`; Then `KeepHotDays == 90`, `EffectiveNeverArchiveHot() == true`, `EffectiveRollTogether() == true`; explicit false pointer -> false; `ValidateSessionAging` rejects `KeepHotDays < 0` |
| T2 | C3 options + R5 eligibility for collection members | Modify: `internal/session/archive/manager.go` (`Options` :37, constructor defaults :129-134), `internal/session/archive/eligibility.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestAgingPolicy` | compile-RED on `Options.KeepHotDays`; eligibility arm fails | eligibility arm GREEN | Given a member and a non-member both older than cold grace; When `NeverArchiveHot` -> member ineligible reason "never archive hot sessions", non-member eligible; When false + `KeepHotDays=90` -> member eligible at last_activity+90d (archived/cold grace skipped), non-member by default rules; exclusions (attached, foreground, lease, parked, child descriptors, current month) still block the member |
| T3 | R6 roll-together + R7 prune path + `RolloverReport.Pruned` | Modify: `internal/session/archive/manager.go` (`RolloverReport` :68), `internal/session/archive/rollover.go` (:59, :162, :193, :456), `internal/session/archive/archive_file.go` only if a helper is needed | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestAgingPolicy` | roll-together/prune arms fail | both arms GREEN | Given collection {a,b} both eligible with months 2024-03 / 2024-07; When `RollTogether` -> one archive file for 2024-07 holds both; one member ineligible -> whole collection skipped, `Rolled` empty; When `PruneInsteadOfArchive` -> eligible session deleted, `Pruned` holds id, `Rolled` empty, no archive file; member with `NeverArchiveHot` still ineligible for prune |
| T4 | Daemon boot wiring of the four options | Modify: `internal/daemon/components_boot_session.go` (`:110-133`) | `go build ./... && go test -p 2 -short ./internal/daemon/... -count=1` | compile-RED on option fields; log/mis-wire | options populated from config, build clean | Given `cfg.Session.Aging`; When `NewManagerWithOptions` runs; Then `archiveOpts.KeepHotDays == agingCfg.KeepHotDays`, `NeverArchiveHot == agingCfg.EffectiveNeverArchiveHot()`, `RollTogether == agingCfg.EffectiveRollTogether()`, `PruneInsteadOfArchive == agingCfg.PruneInsteadOfArchive` |
| T5 | Document the new knobs + eligibility/rollover/prune semantics | Modify: `docs/workflows/archive.md` (`:52`, `:70`, `:114`) | `grep -n "keep_hot_days\|never_archive_hot\|roll_together\|prune_instead_of_archive\|pruned" docs/workflows/archive.md` | doc still describes old rules | all keys + `pruned` present in Eligibility/Rollover/Configuration sections | Given the doc; When read; Then the four keys, defaults, R5/R6/R7 semantics and `RolloverReport.Pruned` are documented |

**R5 implementation rule (T2):** add a member lookup inside `ineligibleReason` (or before the
archived/cold grace branch) using `m.hotDB`:
`SELECT 1 FROM session_collection_members WHERE session_id = ? LIMIT 1`. If the session is a member of
any collection:
- `m.opts.NeverArchiveHot` -> return reason `"never archive hot sessions"` (after the current-month,
  attached, foreground, child-descriptor, lease and parked-turn checks, or before them - but all
  existing exclusions MUST still be able to reject the candidate; put the keep-hot short-circuit
  AFTER the existing exclusion checks so an attached/leased member is excluded for the same reasons
  as today, and note the ordering in the report).
- `!NeverArchiveHot`: eligibility deadline is `last_activity + KeepHotDays days`; archived grace and
  cold grace do NOT apply. (i.e. member: `!at.Before(keepHotCutoff)` -> reason
  `"within keep hot window"`; non-member: unchanged archived/cold branches.)
Non-members keep byte-identical behavior. `KeepHotDays` default: `<= 0` in constructor -> 90.

**R6 implementation rule (T3):** in `loadCandidates`, after resolving the eligible set, partition
eligible candidate ids by collection membership (a session may be in several collections; treat the
UNION of its collections as its roll unit - if any member of a unioned unit is ineligible, skip the
whole unit). For each collection whose >=1 member is eligible: roll only when EVERY member of the
collection is in the candidate (eligible) set; the archive file for every member is
`archiveFileName(newestMemberLastActivity)` (UTC month of the most recently active member). Members
not in any collection keep their own `archiveFileName(at)`. If `RollTogether` is false, skip the
grouping entirely. Skipped members go into `report.Skipped`.

**R7 implementation rule (T3):** when `PruneInsteadOfArchive` is true, for each eligible session:
delete the hot aggregate in one hot transaction (`deleteAggregateTx`, rollover.go:482 - plus the same
membership-row cleanup `DELETE FROM session_collection_members WHERE session_id = ?` so a pruned
session leaves no dangling member id), append the id to `report.Pruned`, write NO ledger row and NO
archive file. `DryRun` reports the planned `Pruned` ids without writing. `NeverArchiveHot` members are
already ineligible so they are never pruned; when `NeverArchiveHot` is false the member is prunable
at its keep-hot deadline. Rollover-to-ARCHIVE keeps membership rows (a rolled collection stays intact
across the archive boundary); only deletion/prune removes them.

## Self-Verification Checklist

- [ ] Gate test `TestAgingPolicy` GREEN; gate file untouched
- [ ] `go build ./...` clean; `gofmt -l internal/config internal/session/archive internal/daemon` empty
- [ ] `go test -p 2 -short ./internal/config/... ./internal/session/archive/... ./internal/daemon/... -count=1` green
- [ ] Existing exclusion reasons unchanged for non-members (`internal/session/archive/rollover_gate_test.go` stays green)
- [ ] `docs/workflows/archive.md` updated; no new package; no file owned by leaf 01/03 edited
- [ ] No debug artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] C2/C3 signatures and defaults exact (`*bool` nil = true; KeepHotDays 0 -> 90)
- [ ] R5: members never archived/pruned when `NeverArchiveHot`; override skips archived/cold grace only; exclusions still apply; non-members unchanged
- [ ] R6: one archive file per collection keyed by newest member's UTC month; all-or-skip; `RollTogether=false` per-member months
- [ ] R7: `Pruned` populated, no archive file, no ledger row, membership rows cleaned, `DryRun` writes nothing
- [ ] Daemon wiring passes effective values; docs updated
- [ ] Gate test untouched; no file owned by sibling leaves modified

Output: APPROVED or specific gaps with file + line references.

## Notes

- Multi-collection members: take the union of collections as the roll unit (document this in
  `docs/workflows/archive.md`); a session in no collection is its own unit.
- `archive.Options` booleans are EFFECTIVE values (already defaulted by the daemon); zero-value
  `Options{}` from existing tests therefore means `RollTogether=false`, `NeverArchiveHot=false` -
  the gate builds its own options explicitly.
- Keep the existing `Eligible` sort (`sort.Strings`) and `Rollover` report ordering deterministic;
  sort `Pruned`.
