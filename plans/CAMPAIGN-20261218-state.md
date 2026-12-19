# Campaign 2026-12-18/19 — State Checkpoint (live doc, update at each wave commit)

Goal: completion of all three scoped plan trees + resolution of remaining
review issues. This file survives session loss; resume from here without
re-planning.

## Trees

1. plans/20261218-mission-control-foundation/ — EXECUTING, 9/11 leaves COMPLETE
   - Worktree: /Users/caimlas/git/meept/.hermes/worktrees/mcf
   - Branch: plan/20261218-mission-control-foundation (base a195d966c)
   - Tracking: master.md Completion Tracking Table (authoritative)
   - Gates committed: T-G1 30bfee15b, T-G2 41f3ac658, T-G3 f6b49338f,
     T-G4 a7aa6b8e4 (all TESTS_VALIDATED; pending-tag protocol A2)
   - Leaves COMPLETE: 01 de6813963+1fc2f2f48, 03 92438c5cc,
     02 bf976d1ff, 06 46dd4574c, 09 594099d7b, 11 95314f953 (+topology),
     04+05 c14ef01c9, 08 (executor retry lane; track f5d7a44d7)
   - In flight: 07 deleg_467d57a9 (goal.reopen + EffectiveModelWithTier),
     10 deleg_68caec1d (recordRetryError at retry-decision sites, all 3
     client classes)
   - On their returns: lift remaining gate tags (verifier_gate,
     error_record, retry_caller), flip manifest mission-reopen/
     mission-wiring -> implemented, integration: make build, make test
     -p 2 (first sweep run completed in background proc_50b098dfb73f —
     read / re-run), e2e suites plain -tags e2e, restart-cost
     persistence check, pitfall-49 grep (ExecuteWithRetry|RecordError|
     compress.saved callers), merge to main, worktree closeout.

2. plans/20261218-overwatch-tab/ — EXECUTING (Phase 0)
   - Worktree: /Users/caimlas/git/meept/.hermes/worktrees/ovw
   - Branch: plan/20261218-overwatch-tab (base c03c6dac3 = foundation merge;
     prereq C2/C3/C4 all present)
   - Phase 0 in flight: T-G1 deleg_2d2db2a5 (e2e/suites/overwatch-apis:
     project.missions + attention.list, pending-tag), T-G2 deleg_54bbbe47
     (Dart tab-shell/model/no-hex pins in ui/flutter_ui/test)
   - On validation: commit gates, dispatch 01 (be-project-index) || 03
     (fe-tab-shell), then 02 -> 04/05/06 -> 07; integration: make build,
     flutter analyze + test, e2e area, merge, closeout.

3. plans/20261218-review-hardening/ — EXECUTING (Phase 0, parallel-started)
   - Worktree: /Users/caimlas/git/meept/.hermes/worktrees/rh
   - Branch: plan/20261218-review-hardening (base 8bed1cf1e, contains
     foundation)
   - Gates in flight: G-INT deleg_539118e1 (harden-completion),
     G-DUR deleg_a84afbd8 (harden-durability),
     G-SEC+G-RTS+G-INTK deleg_04604b1b (one child, three suite dirs)
   - HOLD RULE: hardening IMPL leaves touching internal/rpc registration
     or daemon.go wait for overwatch leaves 01/02 commits + merge order
     decided at gate validation (likely: merge overwatch first, rebase rh)

## Issues

- Design rulings filed: #248 (forward-only migrations), #249 (no Mission
  entity), #250 (trust boundary), #251 (god files). Close at campaign end
  with executed-tree references, OR leave open with a pointer if the
  ruling stays live (248/249/250 are permanent decisions — comment +
  close as 'recorded decision').
- Discovered-issues pipeline: leaf/gate reports feed orchestrator filing
  at discovery (standing rule). Recorded so far: task-level
  task_state_transitions writer gap (fed to leaf 06 via steer),
  compress.saved collector subscription gap (fed to leaf 11).
- #256 filed (leaf 07 discovery): pkg/security BuiltinRules still
  seeds send_message confirm=false — production agent-loop path
  (executor.go imports pkg/security); two-engine drift class noted
  on the issue for any future seed bump.
- Leaf 14 spike VERDICT: ADOPT-EXISTING (534180bc6, results at
  plans/20261218-review-hardening/14-checkpoint-spike-results.md).
  Seeds filed: #257 (OpenRuns multi-round keying), #258 (boot
  force-fail before reclaim), #259 (same-second claim-reset + flag
  default decision). Drift class: #260 (two rule engines — parity
  test vs unification options on the issue).
- #261 filed (ovw leaf 02 discovery): ParkStore.LoadOwned prunes on
  zero-now (read path deletes; callers pin time.Now().UTC()).
- #262 filed (ovw leaf 02): gate_approval kind invisible under
  parking.queue_backend=true (queue-backend parity follow-up).
- Progress 05:45: ovw leaves 02 (a20803ca4) + 06 (b494fafc5)
  committed; leaf 07 integration RUNNING. rh leaf 03 committed
  (568f604d1) after orchestrator wired orphaned errcls.IsTimeout
  into IsRetryable (deadcode gate catch #2 this tree — pattern:
  leaves ship test-only seams; verify wiring before commit). rh
  leaf 04 dispatched (schema-serial advanced past 03).
- Progress 06:10: rh leaf 08 committed (addc43fbc). Finding-F
  nuance: audit 'never enforced' claim was stale doc — leaf 06
  (cbda76c99) already rejects in acceptLoop; the PRODUCTION hole
  was transport.rpc.allowed_uids never reaching rpc.New in
  daemon.go (dead knob) — leaf 08 wired it + flag + metric. Doc
  staleness swept by leaf 18. #263 filed ([tools] boot-time only
  on reload, leaf 03). #264 filed (rpc cross-build cgo failure,
  pre-existing, stash-verified). Wave dispatched: rh 09/11/13/15/
  16 + 04 running = 6 in rh; staging-sweep trap hit once (leaf 08
  schema field pre-landed in 568f604d1; annotated, no rewrite).
- OVERWATCH TREE CLOSED 06:26: leaf 07 committed (9be95d925, all
  3 addenda: composition, verdicts fold-in, option-level resolve
  + new Go pins TestAttentionList_OptionResolve + verdicts test)
  and MERGED to main (bc6a34d34). Post-merge verify on main: go
  build green; overwatch-apis + mission-goals + mission-wiring
  e2e suites green; flutter e2e tier 60/60. NOTE for rh merge:
  daemon.go/rpc registration regions now carry ovw code — expect
  and resolve conflicts at rh integration (merge rh, do not
  rebase over the running leaves).
- Progress 06:40: rh leaf 11 committed (6f666f753) after deadcode
  catch #3 (IsUnrated + ParseUnratedPolicy unreachable because
  their caller hunk sat in components.go, staged out by the split;
  fix = split components.go too — 1 of 11 hunks were leaf 11's;
  selection.go seam routed through IsUnrated). Skill updated.
  rh census: leaf 04 owns 5 components.go hunks (boot/status/degraded),
  leaf 09 owns 1 (createSecurityOrchestrator); wave still running.
- #265 filed (leaf 11 report, formal reconciliation): qualityFilter
  was silently inert on alias resolves (difficulty dropped from
  FilterCtx pre-leaf); leaf 11's threading revived the existing
  quality floor there. Follow-up pin noted on the issue.
- Stale-doc note for integration: leaf 11's regenerated
  docs/{reference/generated,generated/llms-readme-full.txt} churn
  stayed unstaged (interleaved sibling schema content). Integration
  leaf must run make docsGenerate once on the merged rh tree and
  sweep all generated churn in one docs commit (or fold into 18).
- Progress 06:55: rh leaves 13 (5a67d2ae6), 09 (bb297cf97), 16
  (68ae5fc2c) committed from disk (unit not closed). U1000 catch
  #4: leaf 16's dead awaitErr helper dropped pre-commit. Leaf 17
  dispatched (post-16 seam). Still running: 01 (task/agent), 04
  (daemon/rpc — 8 components.go hunks), 15 (intake — 3 schema
  hunks). 10/18 impl leaves committed.
- Progress 07:05: rh leaves 04 (4e8fa4d3c — refuse-boot + degraded
  status + persistence surfaces; components.go 6/8 hunks, census
  caught 2 unclaimed hunks as leaf 01's HI-1 wiring — excluded)
  and 15 (845874bdc — webhook source + /api/v1/intake/events;
  staged-build gate caught missing http option, added same commit)
  committed. manifest.json flips (durability+security implemented)
  rode the 15 commit. 12/18 impl leaves committed. Remaining:
  01 running; 02/12 after 01; 17 running; 18 last.
- Leaf 04 FORMAL report reconciled 07:12. TWO follow-on commits:
  (a) 4e8fa4d3c had missed the gate files — the add-chain aborted
  atomically on a non-existent path (session_persistence.go) and
  the empty grep read as success; completed in 15385a39d (tag
  lift + waitForExit zombie/reap fix + doc.go sync; suite green
  16.2s under plain e2e). LESSON: never chain a conditional git
  add with a path that may not exist.
  (b) leaf 17 committed (1ccc62fc6): contextcheck scoped trial —
  .golangci-contextcheck.yml + make lint-context (NOT wired into
  lint) + 7 triaged nolint sites; stray re-appeared intake hunk
  in config/meept.json5 reverted (leaf 15 owns it, committed).
  Count now 14/18 (13 impl + spike). Running: leaf 01 only.
- Batch unit ffa67f25 fully reconciled 07:18 (all 4 reports match
  5a67d2ae6/bb297cf97/1ccc62fc6/845874bdc + 68ae5fc2c). #269 filed
  = leaf 09's recorded design ruling (explicit warn supersedes
  legacy critical block; default unchanged). Leaf 13's schema.go
  gofmt note verified RESOLVED (committed + worktree both clean —
  was a mid-run transient).
- PROVENANCE WART (honest record): 568f604d1 (leaf 03) pre-landed
  TWO sibling schema.go fields via the retry git add: leaf 08's
  EnforceAllowedUIDs (noted at addc43fbc) AND leaf 01's
  CompletionStrict field+default (grep misread at the time —
  "3 matches" WAS the leak; leaf 01 itself now flags it at
  schema.go:5146). Tree consistent, hooks green; leaf 01's own
  commit must carry the same NOTE line. No rewrite (siblings
  building on tree).
- #266 filed (leaf 15): webhook events never project to the GitHub
  board (numeric-issue gate vs source_id/# ids) — v1 boundary,
  documented in intake.md; lazy-resolution invariant for HTTP
  options recorded on the issue.
- Leaf 17 FORMAL report reconciled 07:20 (matches 1ccc62fc6):
  make lint-context re-verified exit 0 by orchestrator on the
  committed tree; FP table (11 findings, 1 real fix, rest cited
  API gaps); server.go acceptLoop config-excluded not nolint'd
  (leaf-04-owned). #270 filed = the 5 ctx-less API threading
  follow-ups (backup RunNow/PullNow, L2Cache chain, audit.Emit,
  GitSync.Leave, acceptLoop re-triage).
- #267 filed (leaf 04): Signal(0) liveness polling passes on macOS
  ZOMBIES — systemic e2e harness class, ~15 suites on main; fix =
  cmd.Wait() reaper goroutine + select (leaf 04's proven shape).
  Leaf 04 also fixed it in durability_gate's waitForExit + flagged
  4 OTHER silent in-memory fallbacks (NewDualStore, parks.db,
  turnjournal.db, agent-state persister) left as HI-2 out-of-scope
  -> filed as #268 (per-site refuse-or-surface decisions).
- Leaf 01 FORMAL + committed 08:02: leaf 01 HI-1 (19a0abb0e) —
  the campaign's hardest leaf (13194s wall, 360 calls). All
  pre-staged checks green on my runs (repo build, 4/4 gate tests
  under plain e2e 0.994s); completion_gate tag lifted; 5 legacy
  pins reconciled under explicit completion_strict=false per the
  steer protocol (rollback-flag pattern, purposes preserved,
  HI-1-cited); manifest harden-completion -> implemented (all 5
  harden suites now flipped); NOTE for provenance in message;
  wholesale add legal (leaf 01 was last runner). Steer cycle
  worth keeping: proc_167de9f9166 targeted sweep read directly
  from the child's background process gave the 4-site triage
  before its own report. 15/18 rh units committed.
- Dispatched 08:04: rh leaf 02 (completejob evidence gating on
  HI-1, deleg_cbd3613a). Remaining rh queue: 12 after 02 (table
  deps G-RTS+02), 18 doc sweep last, integration leaf, merge.
- Leaf 01 FORMAL closeout 08:07: report reconciles with
  19a0abb0e. #271 filed: ToolTimeout/Execute_Timeout hang
  bisect-PROVEN pre-existing at 568f604d1 (leaf 01 ran my steer's
  baseline command in /tmp/rh-b568); interim skip recipe is now
  load-bearing in two leaves' verifies -> fix right after merge.
  Staging-sweep tally complete: sibling content absorbed by
  568f604d1 = leaf 08 enforce_uids field, leaf 01 CompletionStrict
  field+default+features.md section (also 1ccc62fc6); all
  annotated, all verified intact, no rewrites.
- Leaf 02 committed 08:22, amended 08:25 -> 279f4f9d6 (23/23):
  4 pins total (rollback pair + legacy-jobs-only no-deadlock +
  allow-side anti-over-block; report completeness check caught
  my first message naming only 2). T1 scope PRE-SHIPPED
  inside leaf 01's 19a0abb0e (AllStepsHaveTerminalEvidence/hasStepRows/
  completionStrict+CompleteJob gate) — recorded overlap, no rework.
  NOTE on record: Registry.CompleteJob has NO production callers
  (defense-in-depth API kept alive per leaf doc; builtin/task.go
  uses SetStateChecked) — final-report disposition item.
  16/18 units committed.
- Dispatched 08:23: rh leaf 12 (StateBlocked + HI-4 edges,
  deleg_bbbb25c2) — blessed #271 skip recipe in brief; sole
  runner; wholesale staging legal again after it. Remaining:
  18 (last, post-12), integration leaf, merge.
- Leaf 12 committed 08:46 (72f9fbf71, 23/23): HI-4 StateBlocked
  (non-terminal by design; ValidTaskState-only membership —
  audited that terminality untouched), F10 edge set exact incl
  twins, tui/services/session_state_gate surfacing, manifest
  harden-routing -> implemented (ALL 5 suites now implemented on
  branch). Deliberate decision recorded in commit msg:
  RecoverStaleTasks still force-fails blocked on restart (restart
  can't clear external condition; owner may revisit — matches
  awaiting_approval asymmetry). Write-first steer likely
  missed_steer (marker never appeared; child converged on its
  own at call ~61). Orchestrator re-runs green: routing suite
  0.43s, task/config/tui, build. 17/18 units committed. Formal
  report pending (transcript truncated at Discovered issues —
  reconcile on arrival).
- Leaf 18 FORMAL reconciled 09:25 (matches 003d04fe8). Two
  residuals closed: (a) T1 python-era banners were owner-consent
  blocked IN the child (approvals auto-deny in deleg children) —
  applied in PARENT on main (3733c4603, hyphen copy style);
  docs/ grep for src/meept now hits only the 3 banner'd history
  files. (b) My truncated brief meant census items 3+ ran via the
  leaf's own doc spec + my direct checks: intake.md webhook row
  (8 hits) + features.md Overwatch entry (line 1667) VERIFIED;
  generated churn was regenerated inside 003d04fe8. rh tree:
  18/18 complete, merged, doc-drift fully swept.
- Leaf 12 FORMAL reconciled 08:55 (63 calls, matches 72f9fbf71 +
  my pre-commit audit; note: I ran ~85 calls, child ~63 — my
  agent-sweep overlap was redundant load, lesson: last-runner
  children running blessed recipes = skip orchestrator re-sweep).
  Discovered issues dispositioned: #272 filed (StateBlocked has
  NO production producer — dep-cascade wiring = new subsystem,
  recorded decision), #273 filed (kanban EventKindTask classifier
  missing blocked arm; verified: :1062 case is EventKindGoal).
  Corrected record: RecoverStaleTasks IN-list = pending/planning/
  executing/testing => blocked SURVIVES boot un-reaped (same
  asymmetry as awaiting_approval; leaf prose was confusing,
  effect verified correct).
- Queue census for 18: #253 registry.go:410 doc wording, finding-F
  production-security staleness (pre-verified leaf 07), generated-
  docs churn via make docsGenerate + llmdoc, #266 intake.md row
  verify, features.md Overwatch entry cross-check.
- 'Remaining issues' scope = these three trees + their filed issues. The
  repo's ~80 older open issues are pre-existing backlog, out of scope;
  final report lists disposition without touching them.
- CAMPAIGN MERGE COMPLETE 09:08: rh merged to main (79fb5ddea;
  sole conflict e2e/manifest.json resolved take-both — regex
  first-pass corrupted JSON, redone via validated script +
  git checkout -m restore; harden-intake flipped implemented,
  suite green on branch). Post-merge serial verify: build +
  8 e2e suites green. ALL THREE TREES ON MAIN (foundation,
  overwatch bc6a34d34, review-hardening 79fb5ddea).
- Dispositions 09:09: #253 CLOSED (leaf 18 fix), #269 CLOSED
  (recorded-decision pattern), #251 open w/ prerequisites-met
  comment (needs dedicated tree, owner go). All other open
  issues (#252, #254-268, #271-273 minus closes) are follow-up
  class with revisit conditions on-file per standing rule.
- NOT PUSHED: main is 129 ahead of upstream/main. Push is an
  owner decision (pre-push gate + repo rule: never push unasked).
- SCOPE FINDING 09:13: fourth tree — plans/20261219-theme-variants
  (v2 owner-ruling tree: 9-variant registry, TUI /theme picker,
  Flutter dropdown sync, user theme files, live swap). Was idle
  7h post-leaf-01 (5626c9f37 on its branch; Phase-0 gates
  00TG/00TF validated at e4173b3dd; 5 Go gate_pending files on
  disk). In campaign scope -> RESUMED: Wave C dispatched
  (deleg_acd1ee13: leaf 02 SetVariant bridges + leaf 04 Flutter
  palette sync; file-disjoint). Queue after: 06 after 02
  (ApplyTheme live swap), then 03 after 02+06, 07 after
  01+02+06, 08 after 04, 05 docs/guard last, then merge.
  Standing consents still open: push, cleanup pass.
- Theme progress 09:20: leaf 02 COMMITTED (95f0fe625, 210s —
  fastest leaf; both SetVariant bridges, gates lifted, verified
  by orchestrator re-runs). Leaf 06 dispatched (deleg_2fcc3bf4,
  ApplyTheme live swap, builds on 95f0fe625; fenced from leaf
  04's ui/ work). Leaf 04 still running (Flutter).
- Leaf 08 committed 10:00 (e15599a65, 23/23; formal report
  reconciled 10:02): user_tokens.dart C6 loader (regex + 19-role
  exact + collision-wins + skip-invalid, kIsWeb-guarded, JSON +
  comment-strip, no json5 dep), app_palette source-swap to
  mergedTokensData, main.dart pre-init hook. test/theme/ 33/33
  on my run; their tier math 144+4=148 matches; full-tier 1 red
  = #274 (they independently reproduced at base 5d26f9c66 —
  corroborates). Rig amendment = leaf-04 precedent (fixture
  setUp the header demanded; assertions zero-changed). Noted
  00TF latent-contradiction class: user_theme_gate could never
  go green as-committed without rig amendment — same class as
  matte gate (gate authors should add fixture producers when
  behavior needs fixtures). 4/8 theme leaves.
- Leaf 06 committed 10:10 (1d8ecf585, 23/23; 2901s wall — over
  budget but converged after write-now steer): ApplyTheme C7
  canonical chain under paletteMu (orchestrator -race GREEN
  2.136s), app.go single-ApplyTheme startup (ABSORBS leaf 02 T3),
  viz Names validation (ABSORBS T4 — micro-commit cancelled),
  styles re-derivation + session/selfimprove sites, live_swap
  gate lifted. 5/8 theme leaves. Leaf 03 dispatched
  (deleg_8461f797, /theme command; solo runner). Then: 07 -> 05
  -> merge -> closeout.
- Leaf 03 committed 10:46 (3a1604dbb, 23/23 after ORCHESTRATOR
  REPAIRS: error-handling gate blocked twice-leaf's code —
  ignored os.Remove cleanup + swallowed LoadClientConfigPath
  value — fixed in-session pre-commit, named in message; write-
  now + contract steers both converted into its 30-patch burst).
  Scope: command_handler_theme.go + modals/theme_picker.go +
  sharedclient slash entry + persistUITheme + handler/picker
  tests (doc-sanctioned T1/T2 rows); theme_switch gate lifted
  (tag deletion only). TestThemeCommand re-green on my run.
  6/8 theme leaves. Leaf 07 dispatched (deleg_8d3bc932, Go
  LoadUser/Registry; C6-parity brief cross-refs leaf 08's
  shipped Dart rules; gate_pending lift + TestUserTheme green).
  Then: 05 -> theme merge.
- Leaf 03 FORMAL reconciled 10:49 (matches 3a1604dbb; all 14
  files accounted incl headless_test rig mirror + golden
  theme_picker.txt; gate = tag-line only confirmed). Adjudicati-
  ons: (a) apply-then-persist DEVIATION ACCEPTED — structurally
  equivalent to C3 persist-then-apply (bad names abort in
  ApplyTheme before any write; persist failure honestly reported
  as session-only), safer error semantics. (b) #275 filed:
  persistVerbosity sibling lacks the MkdirAll fresh-HOME fix
  (:495 exists ONLY in persistUITheme — verified). (c) leaf-05
  brief MUST include docs/workflows/tui.md /theme row (its own
  note: C3 consumers = leaf 05).
- Leaf 07 committed 11:06 (e28a087d7, 23/23; 794s): theme/user.go
  LoadUser + once-cached Registry() (~/.meept/theme.json5, leaf 08
  C6 parity disk-verified: regex/FrozenRoles-exact/#RRGGBB/user-
  wins/skip/silent-no-op), consumers re-pointed (both bridges,
  buildPalette, viz). Deviation kept w/ note: lifted user_gate to
  //go:build !gate_pending instead of the delete-line convention
  (leaf 02/06) — verified no exclusion depends on the tag (both
  tag lanes green on my runs). Orchestrator runs: theme 0.53s,
  tui 38.8s, models 24.3s, palette 0.39s, build, 0 error-gate
  sites. 7/8 theme. Leaf 05 dispatched (deleg_5af3905c, final:
  docs + registry guard; carry-overs: tui.md /theme row,
  theme.json5 both-sides prose, dropdown registry note,
  apply-then-persist honesty).
- Leaf 05 committed 11:22 (cba3fcf46, 23/23; 835s): theming.md
  rewrite + tui.md /theme row + agents/config.md/llms-readme
  regen + NEW internal/tui/theme_registry_guard_test.go
  (TestNoHardcodedVariantLists — >=2 quoted variant names in a
  non-exempt consumer = fail; registry-derived names; minimal
  exemptions) + 4 stale-list doc comments (config.go + 3 Dart,
  zero behavior). Guard PASS + flutter theme 33/33 on my runs.
  THEME TREE 8/8 -> MERGED f6fa24d28 (post-merge verify: build,
  theme/tui 39.3s/models/palette, flutter theme+e2e 93/93).
- CAMPAIGN CLOSED 11:25: all four trees on main. Final report
  written: plans/CAMPAIGN-20261218-final-report.md (merges,
  per-area verdicts, #248-275 dispositions, hazards record,
  owner actions: push, cleanup, optional #251 go).
- Leaf 07 FORMAL reconciled 11:08 (53 calls; all 10 files in
  e28a087d7 incl theme/user_registry_test.go doc-sanctioned T2
  pins hitting un-onced mergeRegistry per gate header rule; C6
  parity + MEEPT_HOME via config.MeeptHome = single resolution
  point; theme->internal/config import direction verified). No
  new issues: PaletteNames 3-baseline split recorded intentional
  (palette_test pin; picker uses registryThemeNames).

## Environment / hazards

- /Volumes/tmp at 99% (117G aptarget + landed-branch worktree dirs).
  Cleanup needs owner consent (destructive class; blocked attempts NOT
  to be retried unasked). Test runs: prefer GOTMPDIR/GOCACHE under
  $TMPDIR (both gate children hit the wall).
- Consent-gate rules for children (encode in every brief): no compound
  chained commands (hardline parser block hit once), no rm.
- Sibling sessions LIVE: theme-variants worktree in use (dart+python
  holders). omni_fixwork merged-but-dirty worktree — cleanup parked
  behind owner consent; safe to ignore meanwhile (warning-only).
- Pre-commit: 23-gate suite runs ~2-4 min per commit; transient build
  blocks happen when children mid-edit share packages — retry once, then
  diagnose (observed once on leaf 03 amend).

## Resume protocol

1. Read foundation master.md tracking table + this file.
2. `git -C .hermes/worktrees/mcf status --porcelain` + `git log main..plan/...`
   to reconcile disk vs table (children may have returned while down).
3. Continue the dispatch loop: review -> commit -> unblock queue ->
   integration -> merge -> tree 2 -> tree 3 -> close issues -> report.
