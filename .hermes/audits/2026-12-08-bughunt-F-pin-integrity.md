# Bughunt 2026-12-08 — Auditor F: pin-integrity + gate reachability (3fb94a1b9..eec3656b2)

READ-ONLY audit. Repo /Users/caimlas/git/meept @ main eec3656b2. Nothing was fixed, committed, stashed, or checked out; the only write is this file.

## Per-pin ledger

Reachability key: **CI-full** = `make e2e-fast` → `go test -tags e2e -count=1 ./e2e/...` (ci.yml job `e2e-fast` line ~307, code-quality.yml job `e2e-fast` line ~321); **affected** = `scripts/e2e-affected.sh` via path_map (pre-commit-e2e hook + `make e2e-affected-area`); **unit** = untagged, reached by CI `go test -short ./...` (ci.yml ~211) and race tier.

| # | Test(s) | File (tag) | Reachable by | Non-vacuity verdict |
|---|---------|-----------|--------------|---------------------|
| P1 | TestSessionOrigin01OriginColumnPresent … 05AgentsArray (5) | e2e/suites/session-origin/session_origin_test.go (`//go:build e2e`) | CI-full ✓; affected ✓ (path_map keys `internal/rpc/`, `internal/session/`, `cmd/meept/`, `internal/comm/http/`, self-key `e2e/suites/session-origin`; suites[] entry `session-origin` implemented; scenarios session-origin-01..05 registered) | **NON-VACUOUS.** 03 fails if `origin_any` is ignored ("origin_any=[\"gui\"] still returned the cli row (filter ignored)"); 04 fails if `?origin=` ignored (gui row leaks into `?origin=cli`); 02 fails if creation sites stop stamping (origin key absent or wrong value per site); 01/05 fail if row keys disappear. Read in full — each names the reverted-mechanism assertion. |
| P2 | 15 guard unit tests: TestSnapshotCreatesBackupWithPreBytes, TestSnapshotPrunesTo20NewestPerBasename, TestVerifyMismatchNamesPathAndHashes, TestNilReceiver* etc | internal/tools/guard/guard_test.go (untagged) | unit ✓ (CI short tier) | **NON-VACUOUS.** TestVerifyMismatchNamesPathAndHashes fails if Verify's SHA256 read-back is dropped ("Verify on mismatched bytes: expected error, got nil" + error must name path); prune tests fail if the 20-per-basename prune regresses; backup-bytes assertions fail if the pre-image snapshot is removed. |
| P3 | 8 integration tests: TestEditGuardFileEditDirectWrite, TestEditGuardFileWriteOverwrite, TestEditGuardFileDelete, TestEditGuardInvalidGuardDirEditStillApplies, etc | internal/tools/builtin/editguard_integration_test.go (untagged) | unit ✓ | **NON-VACUOUS.** Drives the REAL tools' Execute() entrypoints; asserts exactly one `[editguard backup: <path>]` marker + reads the backup file BY THE TEST and compares to the pre-image bytes + reads back on-disk content — fails if leaf 02's wiring (snapshot-before-write / verify-after) is reverted. R4 log-and-continue pinned via invalid-guard-dir (edit still applies). |
| P4 | TestServerTLSConfig_FloorsAtTLS13, TestClientTLSConfig_FloorsAtTLS13, TestClientTLSConfig_FloorKeepsCallerMaxVersion | internal/security/tls_floor_pin_test.go (untagged) | unit ✓; affected ✓ (`internal/security/` → security-tls, security-fence) | **NON-VACUOUS.** 5-row floor table (0/TLS10/11/12/13) asserts `cfg.MinVersion == VersionTLS13` for both constructors — fails on reverting to the old `==0 → TLS1.2` default or pass-through; FileHeader documents the red-proof (remove either floor → every `in != TLS13` row fails). MaxVersion non-ceiling corollary pinned separately. Mechanism present at tls.go:45-46,108-109. |
| P5 | TestRehireOverLiveLoopDeliversNewConstitution, TestFreshHirePathUnchangedByLiveLoopDelivery, TestRetireThenRehireRegistersFreshLoop | internal/employee/rehire_live_loop_delivery_pins_test.go (untagged) | unit ✓; affected ✓ (`internal/employee/` → goal-loop etc.) | **NON-VACUOUS.** Pin (a) fails if `deliverHireConstitutionToLiveLoop` (manager.go:1096, called at :1825) is deleted: live loop still holds v1 after re-hire (asserts Version==2 + charter text + loop struct NOT swapped, L5). Pins (b)/(b2) guard against over-firing (fresh path inert, retire-then-rehire unchanged). |
| P6 | TestAMED1_SecondVerdictLoggedNotDropped; TestAMED2_CarriedFenceNeverAppliedInsideShrunkWindow / StableWindowCarryByteIdentical / ByteConsistencySkipsFreshBytes / WiredCarryEndToEnd | internal/agent/amed_med_fixes_test.go (untagged) | unit ✓; affected ✓ (`internal/agent/` → context-engineering etc.) | **NON-VACUOUS.** AMED-1: captured slog record must be LevelInfo with mapped `user_sentence` (no `resets_at=`/`provider=`) — fails on reverting to the Debug raw drop; mechanism at handler.go:2722-2727. AMED-2 shrunk-window: fresh bytes must stay RAW after reapply (`require.False(isMaskedFence)` at line 260) — fails exactly when the age gate `if currentDepth < rec.age { continue }` (loop_masking.go:397-398) is dropped; byte-equal-to-never-carried assertion proves single re-mask. |
| P7 | TestGoalRoundSuites_CarryNoRegistrationRestartDance, TestGoalRoundSuites_ContainGoalRoundFunctions, TestPinDetectsInjectedRestartInScratchCopy | e2e/suites/goal-round-restart-pin/restart_dance_pin_test.go (`//go:build e2e`) | **CI-full only** (`./e2e/...` glob); NOT selectable by e2e-affected — no path_map key names this suite/dir anywhere in e2e/manifest.json (0 hits; never registered, pre-window gap, but rewritten in-window by 1cdc65360 without registration). Watched suites exist at HEAD ✓ | **NON-VACUOUS.** Call-shape scanner + self-proof: TestPinDetectsInjectedRestartInScratchCopy injects a RENAMED restart wrapper (`rebootForRegistration` with raw exec.Command) into a scratch copy and fails if the scan misses it; TestGoalRoundSuites_ContainGoalRoundFunctions is the anti-vacuity floor (≥4 goal-round functions or the pin scope collapsed). Catches the dance reintroduced under any name. See FINDING F1 (reachability). |
| P8 | TestSecurityTLS_MinVersionFloorEnforced (updated default-floor section) | e2e/suites/security-tls/security-tls_test.go (`//go:build e2e`) | CI-full ✓; affected ✓ (`internal/security/` → security-tls) | **NON-VACUOUS.** 27c85cc55 flipped the default-floor expectation with a dated contract-delta comment: TLS 1.2 under the DEFAULT floor must now FAIL (`if err == nil { t.Fatal("...the 1.3 floor regressed") }`) — fails if the B6 floor (P4) is reverted. Suite ran green (19.2s). |
| P9 | TestE2ECLITimeoutKnob, TestE2EWebhookTimeoutKnob, TestRunCLIHonorsCLITimeoutEnv (wall knobs, b21792a18); TestHarnessBinDirReaper/Sweep etc | e2e/harness/wall_knob_pin_test.go, harness_selftest_test.go (`//go:build e2e`) | CI-full ✓; affected ✓ (path_map key `e2e/harness/`) | In scope only as window-created e2e-tagged files; ran as part of the tagged package compile in this audit's targeted runs. |
| P10 | f668b0fdf (scripts/e2e-affected.sh TMPDIR shrink) + b21792a18 (gates-speedup-selftest.sh) | non-Go runners | Both COMMITTED in the window (`git diff --stat` shows scripts/e2e-affected.sh +57, gates-speedup-selftest.sh +56; `bash -n scripts/e2e-affected.sh` = SYNTAX_OK). No uncommitted runner artifacts at HEAD (only docs/generated/bus-topology.{json,md} WIP — sibling, out of scope per instructions). Makefile: NOT touched in window (verified `git diff 3fb94a1b9..eec3656b2 --stat -- Makefile` empty). e2e/manifest.json rows committed (57cb7aaba). |

## Targeted gates executed (pass/fail with command)

| Command | Result | Exit |
|---|---|---|
| `go test -tags e2e -count=1 ./e2e/suites/manifest/` | ok 0.28s (the untagged suite is blind to tagged failures — ran TAGGED as instructed) | 0 |
| `go test -tags e2e -count=1 ./e2e/suites/security-tls/` | ok 19.17s | 0 |
| `go test -tags e2e -count=1 ./e2e/suites/goal-round-restart-pin/` | ok 1.28s | 0 |
| `go test -tags e2e -count=1 ./e2e/suites/session-origin/` | ok 23.14s | 0 |
| `go test -count=1 ./internal/tools/guard/` | ok 0.25s | 0 |
| `go test -count=1 ./internal/security/` | ok 1.58s | 0 |
| `go test -count=1 -run 'TestAMED' ./internal/agent/` | ok 1.25s | 0 |
| `go test -count=1 -run 'TestRehireOverLiveLoop\|TestFreshHirePath\|TestRetireThenRehire' ./internal/employee/` | ok 0.63s | 0 |
| `go test -count=1 -run 'TestEditGuard' ./internal/tools/builtin/` | ok 0.75s | 0 |
| `bash -n scripts/e2e-affected.sh` | SYNTAX_OK | 0 |

E2e-tagged files created/touched in the window (grep over `git diff --name-only` ∩ `go:build e2e`): e2e/harness/harness_selftest_test.go, e2e/harness/wall_knob_pin_test.go, e2e/suites/goal-round-restart-pin/restart_dance_pin_test.go, e2e/suites/security-tls/security-tls_test.go, e2e/suites/session-origin/session_origin_test.go. The three suite dirs among them ran individually above (the two harness files live in packages covered by the manifest+session-origin runs' shared compile and by CI-full; not run separately to keep runs targeted).

## Plan-tree COMPLETE claims (stale-tracking check, by code presence)

**editguard tree (faf1fb744, 1b40b85d1):** Tracking table says 01T VALIDATED / 01+02 COMPLETE. Named gate command `go test ./internal/tools/builtin/ -run TestEditGuard -count=1` — tests exist (P3) and pass. Named unit surface TestSnapshot*/TestVerify*/TestNilDefault* — all exist (P2). **But** master.md:151 references `TestGuard -count=1` — no test named `TestGuard*` exists in the guard package (naming drifted to TestSnapshot*/TestVerify*/*Wrappers*). **And** the Test Gate coverage matrix (master.md:205-210) still reads PENDING for R1–R6 while the completion table two sections up says COMPLETE — stale within the same file. Findings F2/F3.

**session-origin tree (caa06c604, 5b3dc6dfa, 62ed51f60):** All leaves COMPLETE, F1–F6 VALIDATED. Gate tests TestSessionOrigin01–05 exist and pass (P1); scenarios session-origin-01..05 + suite row registered in manifest. Unit extensions verified at HEAD: store_sqlite_test.go `TestSQLiteStore_OriginColumnConstantsAndRoundTrip` (F1), voice/binding_test.go `TestBindingOriginStamp` + comm/http `TestSessionListOriginQueryParsing`/`TestHandleSessionListOriginFilter` (F2/F3), tui models 5 new OriginFilter/GroupMode tests (F5), dart tests origin assertions in sessions_list_test.dart/session_tree_test.dart (F6, C3/C4 groups present). F6 reachable via CI `e2e-gui` job (`make e2e-affected-area AREA=gui-flows`, dart runner in manifest). No stale test names found in this tree — but the 00T doc's example scenarios are voice-flavored (`origin_any=["voice"]`, T3 voice backfill) while the implemented suite covers cli/gui only; the deviation is DOCUMENTED in the suite package comment and the master delta log ("backfill → store unit assertion"), so this is disclosed drift, not a fake. Finding F4 (LOW).

## Findings

1. **F1 — MEDIUM — goal-round-restart-pin suite is invisible to the affected/pre-commit tier.** `e2e/suites/goal-round-restart-pin/` has no `path_map` key and no `suites[]` row anywhere in e2e/manifest.json (0 grep hits; `git log -S` shows it was never registered, including by pre-window creator ed6a92bad or in-window rewriter 1cdc65360). It IS reachable by CI-full (`make e2e-fast` → `./e2e/...`), so the gate can still fail in CI — not fully blind, hence not HIGH. But a local/pre-push `make e2e-affected` (and the pre-commit-e2e hook) can never select it — not even when its OWN file or its four watched suite files change. The manifest completeness tests only enforce "declared suite unreachable = error", not "undeclared suite dir exists = error", so nothing will ever flag this. Also note `TestEverySuiteIsReachableFromSomePath`'s protection doesn't apply to suites that were never declared at all.

2. **F2 — LOW — editguard master.md Test Gate matrix stale (R1–R6 all PENDING).** plans/edit-tool-safety-net/master.md:205-210 — every row reads PENDING while the same file's Completion Tracking Table (:194-198) marks 01T VALIDATED and both leaves COMPLETE (1b40b85d1 flipped the tree COMPLETE without updating the matrix). Code presence verified (P2/P3 green), so this is tracking drift only — but the matrix is the artifact the next reader trusts.

3. **F3 — LOW — editguard master names a nonexistent gate test `TestGuard`.** master.md:151 says `TestGuard -count=1`; the guard package has no `TestGuard*` — actual names are TestSnapshot*/TestVerify*/TestBackupsFor*/TestNilReceiver*/TestDefaultWrappers*/TestSnapshotAgainstInvalidDirFailsBestEffort. Anyone re-running the gate by the doc's command runs nothing.

4. **F4 — LOW — 00T gate doc scenarios vs implemented suite divergence (disclosed).** plans/session-origin-views/00T-gate-session-origin-e2e.md T1 example asserts `origin_any=["voice"]` and T3 a voice backfill scenario; the committed suite exercises cli/gui only and voice/employee/mcp/telegram stamps are deferred to unit tests. The gap is honestly reported in the suite's package comment and the master delta log, and the doc itself anticipates exactly this fallback ("otherwise drop T3 to a unit assertion... report the choice"). No action implied beyond keeping the 00T doc's example honest in a future doc pass.

5. **F5 — INFO — AMED-1 red-proof comment contains garbled slog-level arithmetic.** internal/agent/amed_med_fixes_test.go:96-100 ("LevelDebug=4, not LevelInfo=4? no: LevelInfo=4 < LevelDebug? no — slog: Debug=4, Info=8...") — the actual slog constants are LevelDebug=-4, LevelInfo=0; the assertion itself (`require.Equal(t, slog.LevelInfo, rec.Level)`) is correct and the pin is non-vacuous, but the comment teaches wrong constants to the next pin author.

**No HIGH findings.** No pin in the window is vacuous, unregistered-at-HEAD, or compiled under an unreachable tag; every new e2e suite dir in the window (session-origin) is fully registered (suites[] + scenarios + path_map keys incl. its sources and self-key); every non-Go artifact the pins touched (e2e-affected.sh, gates-speedup-selftest.sh, manifest rows, tui golden fixture, dart generated code) is committed.

## Files read

- e2e/suites/session-origin/session_origin_test.go (full, 429 lines)
- internal/security/tls_floor_pin_test.go (full)
- internal/agent/amed_med_fixes_test.go (full)
- e2e/suites/goal-round-restart-pin/restart_dance_pin_test.go (full)
- internal/employee/rehire_live_loop_delivery_pins_test.go (full)
- (grep-level, not full reads) internal/tools/guard/guard_test.go, internal/tools/builtin/editguard_integration_test.go, e2e/suites/security-tls/security-tls_test.go (via `git show 27c85cc55`), e2e/harness/{wall_knob_pin_test,harness_selftest_test}.go (test names only), internal/security/tls.go, internal/employee/manager.go, internal/agent/loop_masking.go, internal/agent/handler.go (anchor greps), e2e/manifest.json (structured reads), e2e/suites/manifest/manifest_completeness_test.go (partial), Makefile (e2e targets + grep), .github/workflows/{ci,code-quality}.yml (grep), .githooks/pre-commit-e2e (grep), scripts/e2e-affected.sh (partial), plans/edit-tool-safety-net/{master,01T-guard-and-tool-tests}.md (partial), plans/session-origin-views/{master,00T-gate-session-origin-e2e}.md (partial), git window diffs (git show/log per scope commit), .hermes/audits/2026-12-08-bughunt-baseline.log (tail only)

## Commands run + exit codes

See "Targeted gates" table above (all exit 0). Plus ~25 read-only inspection commands (git log/show/diff/status, grep, python3 manifest parses, bash -n) — all exit 0 except two expected-empty greps (exit 1: `ls docs/plans | grep -iE 'editguard...'` — plan dirs live under plans/ not docs/plans/; grep with no t.Skip hits in pin files).

## What was NOT read

- Full text of internal/tools/guard/guard_test.go and internal/tools/builtin/editguard_integration_test.go (assertion-level greps only; every named test verified present + passing)
- e2e/suites/security-tls/security-tls_test.go beyond the 27c85cc55 diff hunk
- The baseline full-suite log beyond its tail (still running; not waited on per instructions)
- Any Flutter/Dart test execution (gui-flows tier) — existence + wiring verified statically only
- internal/tui/models/sessions_tree_test.go, internal/session/store_sqlite_test.go beyond anchor greps
- Voice/telegram/daemon/comm-http unit-extension test bodies (presence + names verified via git show stats + grep)
- Any file under .hermes/worktrees/ (execution worktrees)
