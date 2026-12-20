# Overwatch Tab - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 9 leaf documents under this node
- **Scope:** "Overwatch" — a new Flutter client tab (next to Agents) that is
  the Mission Control view: project-scoped drill-down (projects -> goals ->
  plans -> tasks -> steps) + attention queue, backed by two new read/
  aggregate endpoints. Visual target: the owner-approved mockup
  sketches/mission-control/mission-commander/index.html, reskinned to
  meept's palette.

## Goal

The readiness review (2026-12-18) confirmed the backend mission primitives
exist but no client presents mission-level state. The owner picked the
Mission Commander Split mockup and set three requirements:

1. Scoped per-project: view only items belonging to one project.
2. Drill down from the project top level into plans/tasks.
3. Ship as "Overwatch": a tab next to Agents, themed to meept's UI.

The foundation tree (plans/20261218-mission-control-foundation/) already
pins goal.graph/goal.pause/resume/cancel/reopen (C3/C4) and cost rollups
(C2). THIS tree consumes those contracts and adds the project index, the
attention aggregation, and the whole Flutter surface.

## Mockup-to-Feature Map (owner requirement: everything maps to existing features)

Every surface in mission-commander/index.html maps to real code. No
invented capabilities:

| Mockup element | Real meept feature | Anchor |
|---|---|---|
| Top goal tabs (name, employee, rounds x/y, cost, "no asks" badge) | employee Goal: Title/EmployeeID/RoundsStarted/MaxRounds/State | internal/employee/goal.go:228-300 |
| Project scoping selector | Project store + registry RPC; plans carry project_id (indexed) | internal/project/types.go:12-24; internal/rpc/projects.go:76-82; internal/plan/store_sqlite.go:80,104 |
| Phase chips 00-05 with states | Compiled plan phases + state strings | internal/plan/plan.go:37-45; compiler.go:86,93 (DependsOn) |
| Task cards t-101/102/103 + status + assigned agent | Task + TaskStep: State, AssignedAgent, Progress | internal/task/task.go:18-36,41,81,127-133 |
| Step rows + "dep s3 -> s4" arrows | task_steps.depends_on (data, not prose) | internal/task/step.go:209,491,571 |
| VERDICT PASS / FLAGGED badges | model_review_verdicts rows (step_id indexed) | internal/metrics/review_verdicts.go:57-82 |
| COST tab bar chart + cap line | C2 CostByGoal (foundation tree) + budget caps | plans/20261218-mission-control-foundation/master.md C2; internal/llm/budget.go:29-51 |
| Attention card: GATE APPROVAL | approval-type gate parks turns; RPC goal gate approve | internal/gate/gate.go:47-54,163-173; agents.goals.approve_gate |
| Attention card: BUDGET (over cap) | Budget advisory seam + per-task cost | internal/llm/budget.go:108-140 (AdvisoryPublisher) |
| Attention card: REOPEN (auditor rejected) | rejected step -> revision chain + foundation goal.reopen | internal/task/step.go:348-378; foundation C4 |
| Card options A/B resolve | task.approve / task.reject RPC | internal/rpc/task_approval.go:38-39 |
| Tab strip position "next to Agents" | HomeTab enum + router | ui/flutter_ui/lib/features/home/home_screen.dart:100; tab_content.dart:26-46 |
| Dark mono + cyan/amber/red theme | ORANGE VOID palette shim + AppPalette (cyberpunk default) | ui/flutter_ui/lib/theme/colors.dart:12-24; app_palette.dart |
| ALL CLEAR empty state | client-only state over attention.list | n/a (client) |

Deferred/absent (do NOT fake in the plan): live WS push (poll provider
instead), checkpoint/replay view (no backend), mission-cost history
pre-foundation (accept: foundation ships it).

## Architecture

Two backend leaves add read aggregations; five client leaves build the
feature/overwatch package mirroring the mockup layout: project board ->
commander split (goal tabs / graph-cost-verdicts panes / attention inbox).
Flutter talks HTTP via the existing sdk/dart client pattern (services/
sdk_client.dart) and Riverpod providers, matching the agents tab style.
Refresh is polling (15s + pull-to-refresh + on-action), not WS — the WS
relay exists but an event contract for overwatch is out of scope.

## Interface Contracts

### OW-C1: Project missions index (owner: 01-be-project-index.md)

```
RPC:  project.missions   params {"project_id": "..."} ; project_id=="" => all
HTTP: GET /api/v1/projects/{id}/missions
result:
{
  "project": {"id","name","mode","status"},           // project.Project verbatim
  "missions": [{
     "goal":   { ...foundation C3 goal block... },     // existing fields
     "plans":  [ ...C3 plan block... ],
     "tasks":  [ ...C3 task block (with steps)... ],
     "rollup": {"cost_usd","tokens_sent","tokens_recv","calls","errors"},
     "asks":   <int>                                    // open attention items
  }],
  "attention": [ ...OW-C2 items for this project... ]
}
// Join path (pinned): plans WHERE project_id=?  ->  goal_ids from
// plans.goal_id + task ids from plans.task_id and tasks.goal_id; goals
// have NO project column — never invent one; unlinked goals surface under
// project_id=="" bucket "Unassigned" ONLY in the all-projects call.
```

Consumers: 02, 04, 05, 06. Shapes reuse foundation C3 field names verbatim
(copy from plans/20261218-mission-control-foundation/master.md C3 at
dispatch; do not paraphrase).

### OW-C2: Attention item (owner: 02-be-attention-feed.md)

```
RPC:  attention.list   params {"project_id": ""}   // "" = all
HTTP: GET /api/v1/attention
item:
{
  "id": "att:<kind>:<subject_id>",      // deterministic, idempotent
  "kind": "gate_approval|task_approval|budget|reopen|blocked",
  "project_id": "...", "goal_id": "...", "plan_id": "...", "task_id": "...",
  "step_id": "...",                      // optional
  "question": "...",                     // one-line, operator-facing
  "why": "...",                          // facts from the source record
  "options": [{"key":"A","label":"..."},{"key":"B","label":"..."}],
  "recommendation": {"key":"...","rationale":"..."},   // may be null
  "evidence": [{"kind":"gate|bench|journal|verdict","ref":"..."}],
  "created_at": "...", "age_secs": <int>,
  "resolve": {"rpc":"task.approve|task.reject|agents.goals.approve_gate|goal.reopen","params":{...}}
}
// Source mapping (pinned):
//  task_approval  <- tasks WHERE state='awaiting_approval'
//  gate_approval  <- parked approval gates (internal/gate RunGate
//                   approval type; enumerate via goal.Gate + parked state)
//  budget         <- per-task in-memory cost vs cap (budget.go); NO
//                   persisted advisory history pre-foundation -> synthesize
//                   from Budget scope snapshots; note staleness in report
//  reopen         <- steps in StepRejected w/o successful revision
//                   (step.go AreAllCompleted rule :919-931)
//  blocked        <- tasks pending with unmet deps (pending+blocked-on)
```

Consumers: 06 (render + execute resolve.rpc), 04 (asks badge).

### OW-C3: Client surface contract (owner: 03-fe-tab-shell.md)

```
- HomeTab enum gains: overwatch  (order: ..., agents, overwatch, queue)
- TabContent router: case HomeTab.overwatch => const OverwatchTab()
- New dir lib/features/overwatch/: overwatch_tab.dart (project board shell
  + drill-down switch), overwatch_provider.dart (Riverpod, polling 15s),
  mission_panes.dart (goal strip + GRAPH/COST/VERDICTS), attention_pane.dart,
  overwatch_theme.dart (CyberpunkColors role mapping only — no new hex
  literals in widgets), widgets_* per leaf.
- Models parse OW-C1/OW-C2 JSON keys verbatim (add to models/api_models.dart
  or feature-local overwatch_models.dart — 03 decides, then pins for 04-06).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| T-G1 | gate-backend-apis.md | leaf (gate) | none | 40K | W0 |
| T-G2 | gate-client-shell.md | leaf (gate) | none | 35K | W0 |
| 01 | 01-be-project-index.md | leaf | T-G1 | 55K | A |
| 02 | 02-be-attention-feed.md | leaf | T-G1, foundation-03, foundation-05 | 60K | A |
| 03 | 03-fe-tab-shell.md | leaf | T-G2 | 55K | B |
| 04 | 04-fe-project-board.md | leaf | 03 | 60K | C |
| 05 | 05-fe-mission-panes.md | leaf | 03 | 70K | C |
| 06 | 06-fe-attention-pane.md | leaf | 03, 02 | 65K | C |
| 07 | 07-integration-polish-docs.md | leaf | 01, 04, 05, 06 | 45K | D |

Gate leaves write only *_test.go (T-G1) / *_test.dart (T-G2).

## Dispatch Protocol

Prerequisite gate: foundation tree leaves 03+05 REVIEWED (C2 rollups + C3
graph/control exist) before 02 and 06 dispatch. If foundation is not
merged into the worktree branch, rebase onto it first; never stub C3.

Phase 0 — Test Gate: dispatch T-G1 + T-G2 together (file-disjoint:
internal/rpc vs ui/flutter_ui). Validate in-session vs matrix; commit
gate tests; TESTS_VALIDATED.

Phase 1 — Wave A/B parallel: 01 (internal/rpc/projects*.go + plan store
read) || 03 (lib/features/home + new overwatch dir skeleton). 02 after 01
REVIEWED (both touch internal/rpc registration surface — serialized).

Phase 2 — Wave C: 04, 05, 06 together after 03 REVIEWED — each owns
disjoint files in lib/features/overwatch (board_view.dart vs mission_panes
.dart vs attention_pane.dart; shared models/provider are FROZEN by 03 —
report needed model changes instead of editing 03's files).

Phase 3 — 07 integration: after all REVIEWED: wire empty/error states,
run flutter analyze + widget tests, docs, screenshots vs mockup.

Review each child in-session (main model). Pass -> commit exact leaf
files, status REVIEWED. Max 3 re-dispatch iterations per leaf.

File-serialization override: internal/rpc written in order 01 -> 02;
lib/features/home/tab_content.dart + home_screen.dart edited ONLY by 03;
lib/features/overwatch/*.dart one-owner-per-file per wave C.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All leaf tasks implemented; contracts OW-C1/C2/C3 exact (diff JSON
      keys against master, not paraphrase)
- [ ] Gate tests GREEN and unmodified (diff on gate files = NEEDS_FIXES)
- [ ] Every UI element traces to the mockup map table; anything invented
      (no backend source) is stripped or filed as follow-up
- [ ] Flutter: theme comes from CyberpunkColors/AppPalette getters only —
      grep the leaf diff for literal Color(0x → reject if found
- [ ] Go: ctx-first new exported funcs, slog, %w, table-driven tests
- [ ] No debug artifacts, no line-number corruption
- [ ] pitfall-49: endpoints have registered handlers + route + test

Output: APPROVED or specific gaps.

## Coding Conventions

- **Go:** go.mod toolchain; internal/rpc handler pattern (RegisterHandler +
  makeProxy or direct); params/result via encoding/json structs with json
  tags matching OW-C1/C2 keys; wrap errors with %w; slog structured fields.
- **Flutter/Dart:** follow lib/features/agents style; Riverpod providers in
  lib/providers or feature-local; flutter_riverpod ConsumerWidget; const
  constructors; no print — debug.log via existing logger util; run
  `dart format` + `flutter analyze` before reporting.
- **Naming:** tab id `overwatch`, route label "Overwatch".
- **Tests:** Go table-driven, `go test ./internal/rpc -run <pattern>
  -count=1`; Flutter widget tests `flutter test test/overwatch/` (create dir).

## Requirement Traceability

| Req | Source (owner words) | Plan element | Verified by |
|-----|----------------------|--------------|-------------|
| R1 | "scoped per-project so I could look at only items per project" | OW-C1 project.missions join + 04 project board | T-G1 TestProjectMissions_* |
| R2 | "drill down from the top level from each project, where different plans/tasks would be represented" | 05 mission panes (goal->plans->tasks->steps + dep arrows + verdicts) | T-G2 widget tests + 05 tests |
| R3 | "call it Overwatch, another tab next to Agents" | OW-C3 HomeTab.overwatch ordering | T-G2 TestTabRouting + golden order assert |
| R4 | "themed to meept's colors/UI" | overwatch_theme.dart over CyberpunkColors/AppPalette | 07 review grep: no literal hex in widgets |
| R5 | "make sure the plan maps everything to existing meept features" | this doc's Mockup-to-Feature Map | orchestrator check + 07 |
| R6 | Question/answer attention area w/ decision, trade-offs, recommendation (from pick session) | OW-C2 + 06 attention pane | T-G1 TestAttentionList_* |
| R7 | "minimalist ... high view of everything" | 04 board density + 05 tabs; mockup parity screenshots | 07 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| T-G1 | TESTS_VALIDATED | 0 | orchestrator-verified RED (-32601 on both methods, 4 pinned names, manifest registered todo); gate committed; helpers tagged overwatch_apis_pending — leaf 01 lift mechanics pre-briefed |
| T-G2 | TESTS_VALIDATED | 0 | committed (4 Dart gate files, compile-RED verified, format clean; gui-flows tier) |
| 01 | IN_PROGRESS | 0 | child deleg_959698ca (project_missions.go; near verify) |
| 02 | PENDING | 0 | after 01 REVIEWED (internal/rpc serialize); attention_gate stays tagged |
| 03 | COMPLETE | 0 | committed; enum+router (A2 site)+TabContent+4 shell files; 11/11 T-G2 gates GREEN; format+hooks clean |
| 04 | IN_PROGRESS | 0 | child deleg_c3c45054 (board_view.dart only; BoardView frozen name) |
| 05 | IN_PROGRESS | 0 | child deleg_644fd767 (mission_panes.dart only; MissionPanes frozen name) |
| 06 | PENDING | 0 | |
| 07 | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| T-G1 | 20m | 60 | full | none |
| T-G2 | 20m | 60 | full | none |
| 01 | 25m | 110 | full — join correctness critical | none |
| 02 | 25m | 120 | full | none |
| 03 | 20m | 90 | full — frozen models decision | none |
| 04 | 25m | 110 | full | none |
| 05 | 30m | 140 | full | none |
| 06 | 25m | 120 | full | none |
| 07 | 25m | 90 | low — mechanical checks+docs; `flutter test` run (~5m) | flutter test sweep |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; no wall-clock cap — stall
watchdog governs; 05 is the largest leaf, monitor its transcript.

## Integration Test Plan

1. `go build ./... && go test ./internal/rpc ./internal/plan -count=1`.
2. `make test` (full unit sweep, ~20m, bounded).
3. `cd ui/flutter_ui && flutter analyze && flutter test test/overwatch/`.
4. Live smoke: start daemon (local-dev-stack), create 2 projects w/ plans,
   open Overwatch: board shows both, project filter scopes, drill-down
   renders phases/steps, one awaiting_approval task produces an attention
   card, resolving it calls task.approve and clears the card (verify via
   GET /api/v1/attention again).
5. Theme check: switch AppPalette theme; Overwatch follows (no hard-coded
   colors).

## Test Gate

Test leaves: gate-backend-apis.md (T-G1), gate-client-shell.md (T-G2) —
dispatched Phase 0, validated by the control agent (orchestrator,
in-session).

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | project.missions index + join + Unassigned bucket | 01 / OW-C1 | T-G1 TestProjectMissions_ScopeAndJoin | smoke step 4 | PENDING |
| F2 | attention.list sources + resolve passthrough | 02 / OW-C2 | T-G1 TestAttentionList_Sources / _ResolvePassthrough | smoke step 4 | PENDING |
| F3 | HomeTab.overwatch next to Agents + routing | 03 / OW-C3 | T-G2 tab routing + ORDER assert | n/a widget | PENDING |
| F4 | project board cards | 04 | T-G2 board widget pins | n/a | PENDING |
| F5 | mission panes (phases/steps/dep arrows/verdicts/cost) | 05 | T-G2 panes render pins | n/a | PENDING |
| F6 | attention cards A/B resolve + empty state | 06 | T-G2 attention pins | n/a | PENDING |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty)

## Open Questions

1. Budget attention items: pre-foundation there is no persisted advisory
   history — leaf 02 synthesizes from live Budget snapshots. If the owner
   wants durable budget alerts, that is a foundation-tree follow-up, not
   silent scope creep here.
2. Unassigned bucket (goals with no project-linked plan): shown only in the
   all-projects view. Owner can hide later via a filter chip — not built now.
3. TUI parity: this tree is Flutter-only ("tab next to Agents"). A TUI
   Overwatch mode is a separate follow-on if requested.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Dispatch Addenda (dated)

### A1 — 2026-12-19: test-tier placement (repo invariants, learned at foundation execution)

1. Go gate tests go in the hermetic e2e tier (AGENTS.md: "All new feature
   tests go in the hermetic e2e tier. No new unit test files for new
   features" — docs/workflows/e2e-testing.md). Placement + tags:
   - gate-backend-apis.md (T-G1) -> e2e/suites/overwatch-apis/ with
     `//go:build e2e && overwatch_apis_pending`; verify
     `go test -tags 'e2e overwatch_apis_pending' ./e2e/suites/overwatch-apis ...`.
     Impl leaves lift ONLY the `&& overwatch_apis_pending` token.
   - e2e/manifest.json registration (suites + path_map) is ORCHESTRATOR-
     owned at gate commit; leaves never edit the manifest.
   - Harness seams (verified live in mcf worktree):
     e2e/harness.DialRPC(t, socket).Call/CallResult/CallError
     (clients.go:306-376), Stack.RunCLI (:1041), RegisterProject (:1066),
     GetTaskHTTP (:1128), TasksDBPath (:1013), HTTPBaseURL (:1010).
2. Dart gate tests (gate-client-shell.md) go in ui/flutter_ui/test/e2e/
   (the gui-flows tier, `flutter test test/e2e`), mirroring pump_app.dart
   / stub_daemon.dart idioms — NOT test/overwatch/. Red-at-compile is
   acceptable there (no Go-analyzer equivalent blocks Dart).
3. RED gates vs the U1000 hook: the foundation tree proved the staticcheck
   lane compiles tagged test packages and blocks non-compiling commits —
   the `_pending` tag pattern is mandatory for Go gates, sanctioned-diff
   token lift for impl leaves.

### A2 — 2026-12-19: second tab-registration site (found at leaf 03 dispatch)

lib/core/router.dart carries one GoRoute per HomeTab (path/name/'agents'
pattern ~:100-118) consumed by the ui-view-restore route persistence.
Leaf 03's allowed file list extends to router.dart: add '/overwatch'
GoRoute after agents + audit every `HomeTab.agents` reference site
(grep). Gate files remain the frozen oracle. Tracking note: commit the
route site in leaf 03's commit.

## Notes

- Check sibling sessions before wave 1 (`git worktree list`); create the
  isolation worktree per skill; rebase it on the foundation branch/merge.
- Mockup is the visual spec: dispatch 04/05/06 with
  sketches/mission-control/mission-commander/index.html INLINED (cat) —
  children may not browse the repo mockup reliably.
- The "asks" badge count on goal tabs must come from attention.list, same
  source as the pane — never a second count path (drift bug class).

## Leaf 05 contract-gap addendum (committed ae320de1d)
1. project.missions payload omits `verdicts[]` (goal.graph has it,
   project_missions.go:11 block list). VERDICTS tab currently derives
   rows from step states. FOLD INTO LEAF 07: add verdicts to the
   project.missions join (reuse C3 GoalGraphVerdict builder; additive
   key, same sanction as leaf 01's project_id/name) + ProjectMission.
   verdicts model field. judge_model_id/created_at then render.
2. No budget-cap field in OW-C1 anywhere. MOCKUP cap line stays
   omitted-by-design. Out of scope this campaign; revisit if goal
   budgets ship.
3. Rollup is mission-level only; per-plan/task cost bars deferred
   (server cost rollups are per-goal C2). COST tab shows rollup fields.
4. Step name/description not in OW-C1 MissionStep; step rows label by
   state. Accept v1.

## Leaf 07 close-out addendum (2026-12-19)

Gap-1 fold-in SHIPPED (project_missions.go + overwatch_models.dart +
mission_panes.dart): missions[].verdicts[] reuses the C3 GoalGraphVerdict
builder (additive key, same sanction as leaf 01 project_id/name); the
VERDICTS tab prefers payload rows (real judge_model_id/created_at), state-
derived rows + gap note remain the fallback for pre-fold-in daemons.
Pinned: TestProjectMissions_VerdictsFoldIn + overwatch_integration_test.dart.

Leaf 06 contract gap #1 SHIPPED (option-level resolve): options[] entries
gain an optional resolve{rpc,params} where a backend rpc exists — wiring
table shipped: task_approval B reject -> task.reject {task_id}; gate_approval
B decline -> none (no server-side gate reject; stays disabled, tooltip);
budget A continue -> none (cap-raise out of scope; item resolve task.cancel
names B); reopen B leave-closed -> client-local, none; blocked pair ->
read-only, item resolve null. Item-level resolve stays verbatim (backward
shape). AttentionOption.resolve nullable in Dart; resolveAttention widened
with an optional {via} param (existing callers unchanged). Pinned:
TestAttentionList_OptionResolve + integration test (A posts task.approve, B
posts task.reject).

Leaf 06 gaps #2 (per-option pro/con text) and #3 (evidence-jump anchors):
ACCEPTED v1 — not built this campaign; the option labels + evidence refs
carry the surface as-is.

## Issue #287 addendum (2026-12-20): the `changes` source

OW-C2's kind enum and resolve verb set are widened by one each, deliberately,
in the tree that follows gui-rail-shell:

- kind `changes`: staged pending file changes (the pending-changes registry
  behind `POST /api/v1/pending-changes/{id}/accept`). SESSION-scoped at the
  source; attributed to a project through the session binding
  (`sessions.project_id`, goal via `sessions.goal_id`) read in ONE bulk pass,
  then ONE aggregate change read for the whole session set
  (`PendingChangesRegistry.GetBySessions`) — never one `changes.list` per
  session. Scoped calls see that project's sessions' changes; all-scope sees
  every change whose session is bound to some project (an unbound session's
  change is not attributable and is left out).
- item id `att:changes:<session_id>:<change_id>` (the base
  `att:<kind>:<subject>` form with a session-qualified subject, because a
  change id alone is not unique in the all-scope view).
- resolve verb set gains a FIFTH item-level verb: `changes.accept`
  (`{id}` — the shape internal/daemon/changes_rpc.go registers, dispatching the
  same shared accept path as the HTTP route). Option B carries `changes.reject`
  at OPTION level, which is leaf 07's additive `options[].resolve` slot, not a
  sixth item-level verb.
- The leaf-07 close-out addendum's rule "an option with no backend rpc stays
  disabled with a tooltip" is therefore LIFTED FOR THIS KIND ONLY: every
  `changes` option dispatches a registered RPC.

`project.missions` asks remain the task-store projection, so a `changes` item
is counted by `attention.list` and not by `asks` — the same posture as
`gate_approval` and `budget`. Pinned by
`e2e/suites/overwatch-apis/attention_changes_test.go`.

