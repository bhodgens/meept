# Campaign 2026-12-18/19 — State Checkpoint (live doc, update at each wave commit)

Goal: completion of all three scoped plan trees + resolution of remaining
review issues. This file survives session loss; resume from here without
re-planning.

## Trees

1. plans/20261218-mission-control-foundation/ — EXECUTING
   - Worktree: /Users/caimlas/git/meept/.hermes/worktrees/mcf
   - Branch: plan/20261218-mission-control-foundation (base a195d966c)
   - Tracking: master.md Completion Tracking Table (authoritative)
   - Gates committed: T-G1 30bfee15b, T-G2 41f3ac658, T-G3 f6b49338f,
     T-G4 a7aa6b8e4 (all TESTS_VALIDATED; pending-tag protocol A2)
   - Leaves committed: 01 (de6813963+1fc2f2f48), 03 (92438c5cc)
   - In flight at last checkpoint (children, dispatch ids):
     02 deleg_c3e5f583 (internal/llm/client.go + daemon resolver)
     04 deleg_2f796a9a (internal/rpc/goal_control.go)
     05 deleg_343a80d3 (internal/rpc/goal_graph.go; C2 wired)
     06 deleg_9c7708ab (internal/task reopen edge; gate split sanctioned;
        STEERED: task-level transitions writer decision; SCOPE FLAG:
        touched amendment_manager.go, kanban_events_test.go,
        tools/builtin/task.go beyond declared list — audit hunks at commit)
     08+09 deleg_47cb36d9 pair (executor ExecuteWithRetry route; MCP
        bounded respawn; FLAG: 08 may have added unit test file in
        internal/agent — reconcile against e2e-tier rule)
     11 deleg_bb86bd2d (compress.saved publisher + collector SUBSCRIPTION
        [discovered gap: listener has no bus subscription at all] +
        metrics.md/logging.md docs corrections)
   - Queue: 10 after 02 (internal/llm serialize), 07 after 04/05/06
     (internal/rpc serialize). Then integration gates per master
     Integration Test Plan (make build, make test -p 2, e2e areas,
     restart-cost persistence), manifest todo->green flips, merge main,
     remove worktree.
   - Commit trail so far: 6a9e34a2f (A1) ... 26730c446/d55e6f3fa (03)
     a7aa6b8e4 (T-G4) 41f3ac658 (T-G2) 779e85091 (track2)

2. plans/20261218-overwatch-tab/ — QUEUED after foundation merge
   - Master A1 addendum already encodes: e2e gate placement
     (overwatch-apis suite), Dart gates under test/e2e gui-flows tier,
     harness seams (DialRPC clients.go:306, Stack helpers daemon.go:1010+),
     manifest/doc.go rules. Prereq: foundation leaves 03+05 merged (C2/C3).

3. plans/20261218-review-hardening/ — QUEUED after overwatch
   - Master A1 addendum (391b97736) encodes same protocol for its five
     gates (harden-completion/-durability/-security/-routing/-intake).
   - Owner rulings locked: completion_strict default TRUE (A1 2eae4ce4e);
     god-file split deferred (#251).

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
- 'Remaining issues' scope = these three trees + their filed issues. The
  repo's ~80 older open issues are pre-existing backlog, out of scope;
  final report lists disposition without touching them.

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
