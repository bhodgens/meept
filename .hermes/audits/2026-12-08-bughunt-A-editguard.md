# Bughunt 2026-12-08 — Auditor A: editguard safety-net tree

Scope commits: faf1fb744 (plan tree doc), 6912d3e93 (guard package leaf 01 + gate tests),
1ee031b98 (wire six write sites + daemon, leaf 02), 1b40b85d1 (tracking table COMPLETE).
All findings re-verified at HEAD eec3656b2. Sibling WIP (docs/generated/bus-topology.{json,md})
excluded; no uncommitted hunks reported.

## Verdict summary

- All SIX sites named in 1ee031b98's message ARE wired at HEAD, on the right mutation
  paths, with the guard resolving the same path the executor writes. No executor-vs-gate
  path mismatch found.
- Daemon wiring: single construction path (`NewComponents` is called only from
  `internal/daemon/daemon.go:303`); `guard.InitGuard` sits inline in that function
  (components.go:4226) — no option-order dead-seam. `cfg.Daemon.DataDir` is `~`-expanded
  by config load (config.go:547, expandPath at config.go:504). PASS.
- Gate tests: 15 unit + 8 integration, no `go:build` tags, green at HEAD
  (`go test ./internal/tools/guard/ -count=1` ok 0.677s; `-run TestEditGuard` ok 0.776s).
  Two wiring seams are NOT pinned (Findings 1, 2).
- Tracking-table COMPLETE claim: accurate for the tree's own C2 scope; overstated vs the
  master Goal's "every destructive write" wording — at least two edit-tool overwrite
  paths outside the six remain unguarded (Finding 3).

## Findings

### 1. HIGH — R2 (post-write verify) wiring is unpinned: deleting every `editGuardVerify` call keeps the gate 8/8 green

No integration test can detect removal of the verify calls. The eight
`internal/tools/builtin/editguard_integration_test.go` tests assert (a) marker
presence/count and (b) on-disk content equals intended output. Marker presence proves
`editGuardSnapshot` ran, NOT `editGuardVerify`; on-disk content equality is satisfied by
the plain write itself. Evidence:

- `internal/tools/builtin/editguard_integration_test.go:135-185`
  (`TestEditGuardFileEditDirectWrite`): asserts `editGuardRequireMarker` and re-reads
  `path` expecting `"alpha\nBETA\ngamma"` — both hold with `editGuardVerify` deleted from
  `file_edit.go:449`.
- The verify-failure→failed-ToolResult path (`editGuardFailResult`,
  editguard_wiring.go:48-56) is exercised by NO tool-level test at all; the only R4
  integration test is `TestEditGuardInvalidGuardDirEditStillApplies`
  (editguard_integration_test.go:486), which covers the SNAPSHOT-fail/continue half. Grep
  confirms: no test references `editGuardFailResult`, `verification failed`, or
  `DefaultVerify` failure injection at the tool boundary.
- Leaf 01T's own coverage rationale is factually wrong about this:
  `plans/edit-tool-safety-net/01T-guard-and-tool-tests.md:64` — "accept T1-level coverage
  for mismatch plus tool-level assertion that verify is CALLED (marker text)". The marker
  text is emitted from the snapshot path (editguard_wiring.go:59-66), so it cannot pin
  the verify call.

Consequence: a future refactor dropping verify wiring (the entire R2 requirement at tool
level) passes CI. Pin gap, not a current behavior bug — at HEAD the calls exist and run.

### 2. HIGH — C2 row 3 (file_edit session-chain recovery write) has no gate test; its guard wiring is unpinned

The six-site wiring at HEAD includes session-chain recovery (file_edit.go:350-365), but
the integration suite covers only the stale-anchor recovery variant:

- Test inventory (grep `^func Test` of editguard_integration_test.go):
  `TestEditGuardFileEditDirectWrite`, `TestEditGuardFileEditRecoveryWrite`,
  `TestEditGuardFileWriteOverwrite`, `TestEditGuardFileWriteNewFileNoSnapshot`,
  `TestEditGuardFileWriteAppendNoSnapshot`, `TestEditGuardFileDelete`,
  `TestEditGuardResolveAcceptChange`, `TestEditGuardInvalidGuardDirEditStillApplies`.
  Nothing named or exercising session-chain recovery.
- `TestEditGuardFileEditRecoveryWrite` (line 186) forces the stale-anchor path by seeding
  the ReadCache with a shifted layout; it does not reach
  `attemptSessionChainRecovery`/file_edit.go:347-365.

Master.md's own gate requirement — "every C2 row covered by ≥1 subtest"
(plans/edit-tool-safety-net/01T-guard-and-tool-tests.md:58, PASS column) — is therefore
unmet for row 3, and the tracking table's "VALIDATED" for 01T
(plans/edit-tool-safety-net/master.md:194, commit 1b40b85d1) is wrong on that row.
Deleting the guard calls at file_edit.go:350-365 fails no test.

### 3. MEDIUM — Seventh+ write sites the tree missed: destructive overwrites via edit tools remain unguarded while master Goal claims "every destructive write"

master.md Goal (plans/edit-tool-safety-net/master.md:25): "Before any destructive write
(file_edit apply, file_write overwrite, file_delete, recovery writes), save the
pre-image". The C2 table froze scope to six sites; the tree completed its scope, but
these edit-tool write paths at HEAD take no snapshot and no verify:

- `internal/tools/builtin/json_extract.go:329` —
  `if err := os.WriteFile(p, []byte(doc+"\n"), 0o644); err != nil` in
  `JSONExtractTool.writeOutput` (line 317). An explicit absolute `output_path` is
  honored (comment: "an explicit absolute output_path is honored"), so this silently
  truncates and replaces any existing file inside policy with no pre-image backup.
- `internal/tools/builtin/spreadsheet_write.go:188` and `:210` —
  `f, err := os.Create(path)` in `writeCSVToFile`/`writeXLSXToFile`: os.Create truncates
  an existing CSV/XLSX in the session dir with no pre-image snapshot.

These are lower blast radius than the six (session-dir fenced / policy-fenced), hence
MEDIUM not HIGH, but the tracking-table COMPLETE claim (master.md:195-196, commit
1b40b85d1) read against the Goal sentence is not "every destructive write". Either scope
the Goal or wire the sites.

Related, narrower: `internal/tools/builtin/lsp_writethrough.go:372` —
`applyFormattingEdits` rewrites the file via `os.WriteFile` AFTER the guard's verify ran
(file_edit.go:449 verify → line 466 `NotifyWrite` → formatFile → rewrite;
filesystem.go:715-716 same order). The final on-disk bytes can differ from the verified
bytes while the result still carries the single marker and the evidence hash computed
from `output` (file_edit.go:455+). The reformat write itself gets no snapshot/verify.
Pre-image of the pre-edit content IS captured, so recoverability is partially preserved —
flagged as a seam, not a loss.

### 4. LOW — Snapshot failure is fail-open by design (R4); confirmed deliberate, pinned, and logged

`editGuardSnapshot` (editguard_wiring.go:30-37) logs `slog.Warn(site+": backup snapshot
failed")` and returns `""`; the edit proceeds. This is the tree's explicit R4 contract
(master.md:41 "Guard failures ... are LOGGED and skipped") and is pinned by
`TestEditGuardInvalidGuardDirEditStillApplies`. Recorded because the audit question asks:
it is a safety net that permits on its own error, but the permit is spec'd, site-tagged,
warn-level, and tested. No action implied beyond awareness.

### 5. LOW — Prune failure is logged at Debug only; the 20-per-basename cap can silently lapse

`internal/tools/guard/guard.go:63-65`:
```go
if err := g.pruneLocked(base); err != nil {
    slog.Debug("editguard: backup prune failed", "basename", base, "error", err)
}
```
A persistently failing prune (permissions, ENOSPC on readdir) leaves the backup dir
growing unbounded with only a Debug line, while every snapshot still succeeds. Warn would
match the snapshot-failure level.

### 6. LOW — file_delete can back up empty bytes on a read race

`editguard_wiring.go:66-78` `mustReadIfExists` returns nil on ANY read error, and
`filesystem.go:875` snapshots that: `backupPath := editGuardSnapshot("file_delete",
resolved, mustReadIfExists(resolved))`. The comment says the stat check above proved
existence, but between `os.Stat` (filesystem.go:866) and the read the file can vanish or
become unreadable; the tool then deletes with a `.bak` containing zero bytes as "the only
remaining copy". Snapshot failure (or an abort) would be safer than an empty backup.

### 7. LOW — basename-only backup keys conflate same-named files across directories

`internal/tools/guard/guard.go:139-141`:
```go
func sanitizeBase(path string) string {
	return filepath.Base(path)
}
```
`Snapshot`/`BackupsFor`/prune key everything on basename: edits to `repoA/main.go` and
`repoB/main.go` share one 20-slot prune pool (each site's backups evict the other's), and
a future `BackupsFor`-based restore surface cannot distinguish which original directory a
backup belongs to. Traversal-safe (as intended), but the collision is structural.

## Answers to the four audit questions

1. **Wiring completeness** — all six named sites wired at HEAD on every mutation path:
   file_edit direct (file_edit.go:445-450, marker :475), stale-anchor recovery (:324-339),
   session-chain recovery (:350-365), file_write overwrite-only
   (filesystem.go:684-692 snapshot, :706-712 verify, :766 marker; correctly skipped for
   create/append), file_delete (filesystem.go:875, marker :905; no verify per C2), resolve
   AcceptChange (resolve.go:267/275; verify failure fails the accept before
   `registry.Remove`, so the change stays registered). The staging path (pending-change
   StageWrite at filesystem.go:629 / file_edit.go:397) intentionally does NOT snapshot —
   correct: no disk write occurs at stage time, and the disk mutation goes through
   AcceptChange, which is wired. Seventh+ sites: Finding 3 (json_extract, spreadsheet_write,
   LSP reformat). Guard path == executor path at every site (all pass the same `resolved` /
   `change.FilePath` used by the write) — no executor-vs-gate mismatch.
2. **Guard semantics** — read in full. `~` expansion: not the guard's job; `cfg.Daemon.DataDir`
   arrives already expanded (config.go:547). Symlinks: guard and executor both use the
   logical path (executor's write follows symlinks; Verify reads the same logical path) —
   consistent. Fail-open snapshot / fail-closed verify, exactly per R4. Nil-receiver
   no-ops are R6 by design (CLI `changes revert` path never calls InitGuard and its
   `writeFileAtomic` revert-write is unguarded — accepted tree posture). Residual issues:
   Findings 5-7.
3. **Daemon wiring** — exactly one construction path: `NewComponents`
   (components.go:1122), sole caller daemon.go:303; `guard.InitGuard(filepath.Join(
   cfg.Daemon.DataDir, "editguard"))` is a plain inline statement (components.go:4226),
   not inside any option closure, so no option-order dead-seam is possible. The
   "EditGuard armed" log (:4227) is a live observable. No other boot path constructs
   components (checked cmd/ and internal/tui/); voice/kanban mains do not. PASS.
4. **Pins** — guard_test.go: 15 tests, editguard_integration_test.go: 8 tests; no
   `go:build` tags anywhere in the four tree files (grep empty); suites green at HEAD.
   Snapshot wiring is non-vacuously pinned (marker count + backup bytes + guard-dir
   prefix + invalid-dir continue). NOT pinned: tool-level verify wiring (Finding 1) and
   the session-chain site (Finding 2).

## Files read (evidence-bearing)

- internal/tools/guard/guard.go (full, 158 lines)
- internal/tools/guard/guard_test.go (test inventory, NilDefault, prune tests, key excerpts)
- internal/tools/builtin/editguard_wiring.go (full, 79 lines)
- internal/tools/builtin/editguard_integration_test.go (test inventory + lines 135-200,
  262-340, 486-517 + helper excerpts)
- internal/tools/builtin/file_edit.go (guard call sites + staging block 397-440 + entry
  checks + LSP suffix region; via git show HEAD:)
- internal/tools/builtin/filesystem.go (executeWrite 557-770 incl. staging/direct split,
  flag selection, guard block; DeleteFileTool 840-905; tool names; via git show HEAD:)
- internal/tools/builtin/resolve.go (AcceptChange 227-300 full)
- internal/tools/builtin/change_journal.go (Revert + writeFileAtomic 282-395)
- internal/tools/builtin/lsp_writethrough.go (formatFile/applyFormattingEdits 160-200, 300-372)
- internal/tools/builtin/json_extract.go (writeOutput 317-331)
- internal/tools/builtin/spreadsheet_write.go (fence + writeCSVToFile/writeXLSXToFile 82-115, 178-215)
- internal/tools/builtin/media_client.go (write site 150-180, read for exclusion)
- internal/tools/builtin/transcript_fetch.go (writeTranscriptFile 631-641, read for exclusion)
- internal/tools/builtin/pending_changes.go (StageWrite signatures)
- internal/daemon/components.go (InitGuard site 4217-4227, imports)
- internal/daemon/daemon.go (NewComponents call site 303)
- internal/config/config.go (expandPath 504-519, DataDir expansion 547)
- plans/edit-tool-safety-net/master.md, 01-guard-package.md, 01T-guard-and-tool-tests.md, 02-tool-integration.md (full)
- office_pptx.go / office_workbook.go / skill_create_tool.go / skill_patch_tool.go / intake_save.go / codemode.go (grep-level write-site enumeration only)

## Commits fully diffed

- faf1fb744 (full: 4 plan docs)
- 6912d3e93 (full: guard.go 158 lines; test files via HEAD reads + stat)
- 1ee031b98 (full: components.go, editguard_wiring.go, file_edit.go, filesystem.go, resolve.go hunks)
- 1b40b85d1 (full: tracking-table deltas)

## What was NOT read

- guard_test.go and editguard_integration_test.go line-by-line in full (inventoried; read
  the R1/R2/R3/R4-bearing tests and helpers; untested-for-verify subtests scanned, not
  every assertion line).
- Full bodies of the ~90 other builtin tool files (write-site enumeration was
  grep-driven over os.WriteFile/OpenFile/Create/Remove/Rename across internal/, then
  targeted reads of every edit-tool hit; internal/configui, internal/cluster,
  internal/preferences, internal/llm config/credential writers are daemon-internal
  config writers, not model-reachable edit tools, and were excluded on that basis
  without full reads).
- office_pptx.go / office_docx.go write internals beyond the writeFileAtomic seam
  (they self-verify via reopen; out of the six-site scope).
- The stale-anchor/session-chain recovery engines in file_edit.go (lines ~500-950) beyond
  the write sites and their anchors.
