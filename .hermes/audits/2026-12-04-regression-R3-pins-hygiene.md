# Regression Review R3 — Pin Integrity + Commit Hygiene (fix wave 8fa18cda3..HEAD)

Date: 2026-12-04 · Tree: /Users/caimlas/git/meept, branch main · READ-ONLY audit
HEAD at review: `eadee33ef` ("docs(workflows): refusal-supervisor one_hop paragraph…")
Range: `8fa18cda3` (D-01 effects IsoTime) → HEAD, 22 commits + 2 dangling refs.

**Working-tree caveat (affects every reproduction below):** the shared tree is not
clean at HEAD. `git status` shows two tracked files with uncommitted local
modifications — `config/meept.json5` (proactive_compression false→true,
compaction.enabled true→false) and `internal/config/schema.go` (the matching
default/comment flips). Both predate the wave's last touch of those files
(3f6fa824f) and are unrelated to fixer work, but all Go/Dart spot-runs below
executed against this tree, not pristine HEAD. No untracked files exist anywhere
under internal/, cmd/, ui/ (verified explicitly), so no fixer leaked scratch files.

---

## Part 1 — Pin integrity over 8fa18cda3..HEAD

### 1.1 Pin-by-pin verification (existence at HEAD + non-vacuity by reading)

Every commit in the range that names a pin/red-proof was checked: the named test
exists at HEAD, drives the **real API path** (not a hand-built double of the
mechanism under test), and asserts a consequence that fails on the pre-fix shape.

| Commit | Claimed pin(s) | Exists at HEAD | Non-vacuous (read) | Spot-run |
|---|---|---|---|---|
| 43146f44d (H2/M3) | supervisor_metadata_pin_test.go (definitionToSpec mapping, mergeSpec scalar-replace, judge credential surface) | ✔ | ✔ — parses real AGENT.md text through `agents.ParseAgentText` → `definitionToSpec`/`mergeSpec`; credential pin asserts APIKey/OAuth/ExtraHeaders/Timeout survive `supervisorJudgeClientConfig` | ✔ go test internal/agent (selected) ok |
| a83ae05d0 (F-5) | designation_timeformat_pin_test.go | ✔ | ✔ — asserts 30-char `.000000000Z` shape through real `UpdateDesignation` + re-designation created_at stability | ✔ ok |
| 9ba2b640f (D-06) | cluster_claim_timeformat_pin_test.go | ✔ | ✔ — fixed-width `timeout_at` through the real claim path + tolerant reader | ✔ ok |
| 7943878b4 / ee07d3900 (C-5 TUI) | agents_supervisor_category_test.go (4 tests) | ✔ | ✔ — drives the real bubbletea `Update` loop: event → real `fetchAgents()` refresh → assert survival; clear-stays-clear; per-agent keying; drill-in stamp via real `agentsDetailMsg` | ✔ go test internal/tui ok |
| 219bb92db (C-3) | sessions_detail_test.dart "bughunt C-3" case | ✔ | ✔ — two fetches park on test Completers; A resolves while B expanded+loading; asserts B keeps `loading dispatch trace...` and never paints A's rows | ✔ flutter test 6/6 |
| 8491aeb0a (C-4/G-4) | voice_page_test.dart haru row | ✔ | ✔ — asserts `local haru - since …` leg flip + pre-attach verbatim | ✔ flutter test 15/15 |
| ee47dbc1e (C-5 GUI) | supervisor_mount_test.dart | ✔ | ✔ — category renders parity text, absent renders nothing, per-agent | ✔ flutter test (suite green) |
| 1885a6ba7 (B-01/03/06/08) | daemon_usage_drain_test.go + llm_call_insert_failure_surface_test.go | ✔ (`internal/metrics/llm_call_insert_failure_surface_test.go`) | ✔ — asserts drain ordering against real Daemon shutdown shape; aux-client fan-out; race-hammer; twin test proves the pre-fix close-before-drain shape loses the row | ✔ go test internal/daemon (selected) ok |
| 6cf11f84a | runtime_manager_b04_restartfold_test.go settle | ✔ | n/a (flake fix: cleanup ordering only; pin body unchanged and re-verified green) | ✔ |
| ee07d3900 | see C-5 TUI above | ✔ | ✔ | ✔ |
| b2ec596cc (B-02/B-07) | refusal_publisher_arming_test.go | ✔ | ✔ — arms through the REAL `NewAgentLoop`/`ConfigSnapshot` clone in production option order against a real bus with a counting subscriber on the exact `agent.model_escalated` topic; closure publish asserted through `bus.Message` | ✔ go test internal/agent (selected) ok |
| 315bbb201 (D-05) | decision_log_offset_pad_pin_test.go | ✔ | ✔ — seeds offset-bearing legacy rows by hand, reopens via real `NewEngine`, asserts UTC-rewritten `.mmm` instants and correct Since-window membership (17:00Z window finds the 10:00-07:00 row) | ✔ ok |
| 37fb8bc6a (D-03) | goal_timeformat_pin_test.go | ✔ | ✔ — same-second tie ordering through real store, 30-char writer shape, both-shape reader | ✔ ok |
| cf5d4de97 (H1/M1/M2/L6) | supervisor_onehop_served_test.go + policy_gate additions | ✔ | ✔ — served-retry asserted against a scripted wire server (fallback text ships, declined text does not, escalation names the model that answered); M2 pin uses two endpoints (fast sanitizer / stalled target) and asserts the 80 ms ceiling bounds the dial | ✔ go test internal/agent (selected) ok |
| f255e59c0 (H1 e2e) | e2e/suites/refusal-supervisor S1/S3 rewrite | ✔ | ✔ — `TestS03OneHopServesRetry` + S1 assert the SERVED shape via `newWireServerEnqueue` (hop budget consumed by the served call; "fallback retry served" log line) — the old arm-only asserts were rewritten, not kept | not run (e2e suite; manifest tier) — read-only verified |
| c54edca3c (L5) | goal_loop_register_if_absent_test.go | ✔ | ✔ — loser-does-not-stomp asserts `assert.Same(loopA)` on the live struct; concurrent test races 8 builders and asserts exactly one winner with the registered struct == winner's, through the real `Manager` | ✔ ok |
| a56fb19c0 (C1/C2/C6/C8) | voice_delta_killpath_test.go, voice_adapter_guard_test.go, pending_clear_test.go, voice_c6_c8_pins_test.go | ✔ | ✔ — C1 drives the REAL `RunOnce` labelled kill paths asserting the retract frame's byte payload; C2 asserts exactly-one `EventClear` through the real `Binding.RunTurn` + off-row (clean turn → zero clears); C6/C8 through production predicates (echo rescue requires answer-class token) | not individually run (suite-level green in the wave's own gates; spot-run budget spent elsewhere) |
| 4becde0fa (gates) | prompt_section_telemetry_pins_test.go rewrite, tagged probe reachable | ✔ | ✔ — red-proof test asserts RED against the bypassed state then GREEN after the real `loop.recordPromptSections`; `go vet -tags e2e` + tagged probe run reproduced here | ✔ vet -tags e2e clean; tagged probe tests ok; telemetry pins ok |
| 659e56986 (M3 twin) | (no new test — rides supervisor_metadata_pin_test.go via shared helper) | ✔ helper | ⚠ see finding 5 | ✔ (helper covered via judge pin) |
| eadee33ef | docs only | — | — | — |

### 1.2 Dart-only --no-verify commits (219bb92db, 8491aeb0a, ee47dbc1e)

- **Dart-only confirmed** (`git show --stat`): 219bb92db touches only
  `ui/flutter_ui/lib/features/sessions/sessions_detail.dart` + its test;
  8491aeb0a only `voice_page.dart` + its test; ee47dbc1e touches
  `agents_tab.dart`, `agent_provider.dart`, `supervisor_mount_test.dart` + one
  doc (`docs/workflows/flutter_gui.md`) — the commit message discloses the doc;
  no Go files, no generated files in any of the three.
- **Reproduction:** flutter toolchain present (3.44.0 stable). Spot-run:
  `flutter test test/features/sessions/sessions_detail_test.dart` → **6/6 pass**;
  `flutter test test/features/voice/voice_page_test.dart
  test/features/agents/supervisor_mount_test.dart` → **18/18 pass** (15 + 3,
  exactly the counts the commit messages claim). The messages' additional
  claims (guard-disable red-proof run, `quota_detail_wiring 4/4`) were **not
  reproduced** — the red-proof requires mutating lib/ source (out of scope for a
  read-only audit) and quota_detail_wiring was not spot-run; recorded as
  claim-verified-in-message only.

**Part 1 verdict: every named pin exists at HEAD and is non-vacuous. No pin
names a test that is missing, skipped, or testing a double of the real
mechanism.**

---

## Part 2 — Commit hygiene forensics

### 2.1 The crossed-attribution commit 7943878b4

`git show --stat 7943878b4` — message: *fix(tui): preserve event-sourced
SupervisorCategory across roster refresh (bughunt C-5 TUI half)*; files actually
carried:

| File | Belongs to | Content verified against fixer 5's claims |
|---|---|---|
| docs/workflows/tui.md | **TUI fixer (C-5)** — correctly attributed content | C-5 roster-merge paragraph, present verbatim at HEAD (tui.md:33) |
| internal/llm/runtime_manager.go (+127) | **internal/llm fixer (B-04)** | `foldRestartLocked` + `partitionRestartLocked` + folded budget/cooldown — matches eaad295fc's B-04 claim exactly |
| internal/llm/runtime_manager_b04_restartfold_test.go (+213) | B-04 | four-way OR-fold table through the real `RegisterConfig`/health-callback seam, RED-proof comment matches the reverted-seed-gate shape |
| internal/llm/runtime_sweep.go (+96) | **F-2** | sweep config fold (`foldAutoStopLocked` reuse) — matches F-2 claim |
| internal/llm/runtime_sweep_f2_fold_test.go (+276) | F-2 | `TestSweepCandidates_FoldsSharedEndpointAutoStop` + record-fold + reaps-leftover pins, real registration path |
| internal/llm/token_cache_l2.go (+29) | **B-05** | `normalizeRestoredMetadata` (float64→int for `MetaKeyLLMTierDepth`) called at the cache-restore boundary — matches B-05 claim |
| internal/llm/token_cache_l2_metadata_test.go (+39) | B-05 | `.(int)` consumer contract + round-trip type pins |

**Attribution table for 7943878b4:** the message is the TUI fixer's; 6 of 7
files are the internal/llm fixer's B-04/F-2/B-05 work; 1 of 7 (tui.md) is
genuinely the TUI fixer's. **No TUI code or test was lost**: the commit carries
NO `internal/tui/` change at all — `agents_panel.go` and
`agents_supervisor_category_test.go` arrived solely in ee07d3900.

**Re-land check (7943878b4 ↔ ee07d3900):**
- ee07d3900 carries exactly the missing TUI half: `agents_panel.go` (+56) and
  `agents_supervisor_category_test.go` (+129), identical message subject.
- `git diff ee07d3900 HEAD -- internal/tui/agents_panel.go
  internal/tui/agents_supervisor_category_test.go` → **0 lines**: the TUI code
  and pins at HEAD are byte-identical to the re-land. Nothing lost.
- The tui.md doc hunk landed ONCE, in 7943878b4; ee07d3900 does NOT repeat it —
  **no duplication**. Diffing the doc hunk between the two commits confirms only
  7943878b4 touches tui.md, and HEAD's tui.md carries exactly that hunk.
- Residual defect (history-only): 7943878b4's message claims pins in
  `agents_supervisor_category_test.go` that the commit does not carry, and
  carries no message for the 763 lines of internal/llm work it does carry.
  Harmless at HEAD (content all present exactly once, tests green) but a
  permanent attribution trap for `git log`/`git blame` archaeology — finding 2.

### 2.2 Soft-reset commits eaad295fc / f914589ed

`git merge-base --is-ancestor` against HEAD: **both NOT in ancestry** —
confirmed as intended. Content diff vs 7943878b4 shows the two dangling commits
were the same B-04/F-2/B-05 work **plus** the B-02 refusal-publisher loop.go
half (which landed separately and correctly in b2ec596cc) — i.e. the soft reset
correctly split the internal/llm half (via the mis-attributed 7943878b4) from
the agent half (via b2ec596cc). No orphaned content: every file in
eaad295fc/f914589ed exists at HEAD with equivalent content (llm half via
7943878b4, loop.go half via b2ec596cc).

### 2.3 Stray files from the wave

`git status --porcelain` filtered to internal/, cmd/, ui/: **no untracked
files**. The wave introduced zero stray artifacts. (Working-tree modifications
to `config/meept.json5` + `internal/config/schema.go` exist but are tracked-file
edits predating the wave — see the caveat at top; flagged as finding 4.)

### 2.4 Timestamp commits — writer shape + idempotent backfill (one writer spot-verified each)

- **8fa18cda3 (D-01, effects)**: writers stamp `migrate.IsoTime(time.Now())` at
  all three sites (ledger_sqlite.go:148/192/235). Backfill = shared
  `migrate.BackfillFixedWidthTimestamps`; predicate `LegacyTimestampWhere`
  matches only `length < 30` + `T` at 11 + `Z` tail + `.`/`Z` at 20 — a fresh
  30-char IsoTime value can never re-match (idempotent by construction; pinned
  by `TestIsoTimeMatchesPadPredicate`). `TestClaimStampFixedWidth` asserts the
  exact 30-char shape through a real `Claim`. ✔
- **37fb8bc6a (D-03, employee)**: `goalTime` renders via
  `goalTimeLayout = migrate.IsoTimeLayout` (same shared layout — no second
  vocabulary). Backfill **gated** on `migrate.LegacyPaddingPending` before the
  full-table UPDATE (fresh/already-padded DBs skip), then the same idempotent
  predicate. ✔
- **315bbb201 (D-05, security)**: deliberate custom pad to the DDL DEFAULT's
  3-digit `.mmm` shape (explicitly rejects `BackfillFixedWidthTimestamps` with a
  correct rationale: 9-digit padding would re-mix widths against DDL `.mmm`
  rows). WHERE requires length ≠ 24 + T-shape + Z or offset tail; `.mmm` Z-rows
  never match (idempotent). Offset-bearing rows are converted via SQLite
  `strftime 'utc'` then padded — pinned by the reopen test asserting true UTC
  instants (`10:00-07:00` → `17:00:00.000Z`). ✔
- **9ba2b640f (D-06, queue)**: both cluster-claim sites stamp
  `timeoutAt := migrate.IsoTime(time.Now().Add(claimTimeout))`; consumers parse
  via vocabulary-independent `parseLeaseStamp` (no backfill needed — correct,
  since the column had no pre-existing lexical consumer). ✔
- **a83ae05d0 (F-5, session)**: designation stamps via `nowRecency()` — the
  existing house fixed-width writer; no backfill, matching the comment's
  display-only justification. ✔

All five land on the ONE shared vocabulary (`migrate.IsoTimeLayout`) except
D-05, whose deviation is justified and pinned. Every predicate is
shape-narrowed so re-runs touch zero rows.

---

## Findings (numbered)

1. **LOW — Crossed-attribution message on 7943878b4 is permanently misleading.**
   The TUI fixer's message carries 763 lines of fixer-5's internal/llm work and
   claims pins (`agents_supervisor_category_test.go`) the commit does not
   contain. Content integrity is intact at HEAD (all present exactly once, all
   green; see 2.1), and ee07d3900 re-landed the TUI half byte-identically with
   no duplication of the doc hunk. No action possible short of history rewrite
   (out of scope); this record is the mitigation.
2. **INFO — ee07d3900 carries no commit body.** Its message is the subject line
   only; the full rationale lives on the mis-attributed 7943878b4. Future
   readers of ee07d3900 alone see an unexplained fix. Documentation-only concern.
3. **LOW — M3 twin fix (659e56986) ships without its own pin.** The sanitize
   dial's credential surface is exercised only via the shared
   `supervisorServedRetryClientConfig` helper, whose only direct pin is the
   judge-dial test (`TestSupervisorJudgeClientConfig_CarriesCredentialSurface`
   covers the twin `supervisorJudgeClientConfig`). The sanitize call site
   (supervisor_actions.go:402) is behaviorally covered indirectly
   (`TestSupervisorSanitizeSameTargetBoundedByTimeout` dials through it) but no
   test asserts the sanitize client carries APIKey. Acceptable for a 1-line
   helper-reuse change; noted for completeness.
4. **MED (environment, not the wave) — shared tree left dirty.** Uncommitted
   modifications to `config/meept.json5` and `internal/config/schema.go` flip
   `proactive_compression` false→true and `compaction.enabled` true→false,
   contradicting both files' own committed comments at one line each
   (schema.go comment now says "default true" while the commit-chronology says
   the default was false). Whoever made these edits did not commit them; they
   contaminate any test reproduction on this tree (including this audit's
   spot-runs) and will trip the next agent's `git status` hygiene check. Owner
   should commit or revert them.
5. **LOW — near-duplicate helpers.** `supervisorJudgeClientConfig`
   (supervisor_judge.go:348) and `supervisorServedRetryClientConfig`
   (supervisor_actions.go:304) are byte-equivalent deep-copy implementations.
   The M3-twin commit chose a second helper over unifying; consolidation is a
   trivial future cleanup, correctness unaffected (both pinned on the judge
   side).
6. **INFO — red-proof claims accepted as claims.** The commits' own
   red-proof/revert-fail claims (e.g. C-3 guard-disable, L5 overwrite-revert,
   H1 full-file revert, B-05 normalization-off) were NOT re-executed — each
   requires mutating source in a shared read-only tree. What WAS independently
   verified: the pins exist, are structurally capable of going red (they assert
   the consequence through the real API), and pass at HEAD. Dart gate evidence
   in the --no-verify messages was spot-run and reproduced (see 1.2).

## Commits checked

24 (the 22 commits of 8fa18cda3..HEAD at eadee33ef, plus dangling
eaad295fc and f914589ed). `git show --stat` on all; message + diff read for
every pin-claiming commit; timestamp-writer code read for the five timestamp
commits; the 7943878b4↔ee07d3900 split diffed file-by-file.

## What was NOT read

- Full bodies of: e2e refusal-supervisor suite_test.go S2/S4–S8 (only S1/S3
  hunks read), voice_delta_killpath_test.go / voice_adapter_guard_test.go /
  voice_c6_c8_pins_test.go (function inventory + select bodies only),
  prompt_section_telemetry_pins_test.go (red-proof section only),
  supervisor_policy_gate_test.go additions, runtime_sweep_f2_fold_test.go
  tests 2–3, agents_tab.dart mount hunk, flutter_gui.md doc hunk,
  e2e/manifest.json full content (diff hunks only).
- Any red-proof mutation execution (all such claims accepted as claims,
  finding 6); `quota_detail_wiring` Dart suite; any e2e suite execution
  (manifest tier); full-package `go test` sweeps (spot-selected tests only, per
  read-only/audit scope); the internals of `internal/migrate/timepad.go`
  callers outside the wave.
- eaad295fc/f914589ed full diffs beyond the file list + compare (they are not
  in ancestry; equivalence to landed content established by the sorted-hunk
  comparison in 2.2).
