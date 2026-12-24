# 04-automation-gui — Branch Orchestrator

## Meta

- **Role:** Branch (child of root)
- **Parent:** ../master.md
- **Children:** 3 leaves, serial: 01-api-surface -> 02-feature-automations -> 03-records-linkage
- **Tree:** dsh-autoparity, worktree `.hermes/worktrees/dsh-autoparity`, branch `plan/dsh-autoparity`

## Goal

Give the Flutter GUI a first-class automations surface at parity with dsh's
sidebar "Automation tasks" page: an `automations` rail section listing
scheduler jobs with `enabled | paused | ended | all` filters, row actions
(pause/resume/run now/delete), and a detail page (rules + delivery-floor
hint + delivery records) that links each run to its conversation. Branch 01
owns the missing HTTP surface (single-job GET, run-now, history); branches
02/03 build the Dart feature on top. Per user decision D5/D3 the GUI is a
branch IN this plan tree — augment the existing rail shell and queue-feature
idiom, no new shell.

## Architecture

Augment, never replace. Verified today:

- HTTP scheduler routes exist (`internal/comm/http/server.go:1925-1930`):
  GET/POST `/api/v1/scheduler/jobs`, DELETE `/jobs/{id}`, POST
  `/jobs/{id}/enable|pause|resume`. Handlers:
  `internal/comm/http/api_handlers.go:1294` (`handleSchedulerListJobs`)
  through `:1406` (`handleSchedulerResumeJob`).
- The HTTP layer does NOT proxy RPC: `handleSchedulerListJobs` calls
  `s.services.Scheduler.ListJobs(ctx)` (`api_handlers.go:1301`) ->
  `internal/services/scheduler_service.go:34` -> `Scheduler.ListJobs()`
  (`internal/scheduler/scheduler.go:555`), mapping `[]scheduler.JobInfo`
  (`internal/scheduler/jobs.go:230`) into `[]services.ListJobsResponse`
  (`internal/services/scheduler_service.go:21-31`, 9 fields, no type/
  tags/target).
- RPC parity already exists: `RegisterRPCHandlers`
  (`internal/scheduler/rpc.go:27`) registers `scheduler.run_job` (:33,
  -> `Scheduler.RunNow(jobID string) error`, `scheduler.go:440`) and
  `scheduler.get_job` (:34, -> `Scheduler.GetJob(jobID) (JobInfo, bool)`,
  `scheduler.go:594`, plus full `JobConfig` via `Scheduler.Store().Get(id)`,
  `internal/scheduler/persistence.go:212`, `rpc.go:259-261`).
- Missing TODAY (verified by grep, say so plainly): no
  `POST /api/v1/scheduler/jobs/{id}/run`, no
  `GET /api/v1/scheduler/jobs/{id}/history`, no
  `GET /api/v1/scheduler/jobs/{id}` (single). Leaf 01 adds all three.
- History getter: there is no dedicated Scheduler method returning a
  job's `DeliveryHistory`; the getter IS
  `Scheduler.Store().Get(jobID)` -> `JobConfig.DeliveryHistory
  *DeliveryHistory` (`internal/scheduler/jobs.go:93`; records bounded by
  `MaxDeliveryHistoryRecords = 200`,
  `internal/scheduler/receipts.go:54`; receipt shape
  `ScheduleDeliveryReceipt`, `receipts.go:36-51`).
- GUI navigation model: `ui/flutter_ui/lib/core/gui_section.dart` — the
  `GuiSection` enum (`:11`, declaration order IS rail order, "add a
  section at the end or not at all") plus `kSectionRoutes` (:16),
  `kSectionLabels` (:29), `kSectionKeys` (:46), `kSectionHints` (:59).
  Body wiring: `ui/flutter_ui/lib/features/home/section_content.dart:54-55`
  (`case GuiSection.queue: return const queue.QueueTab();`). Route wiring:
  `ui/flutter_ui/lib/core/router.dart:158-165` (`/queue` GoRoute with
  `_LayoutShell(section:)`); rail widget
  `ui/flutter_ui/lib/features/home/widgets/gui_rail.dart` renders from
  the enum maps — adding an enum member + map entries is the registration.
- Feature dir idiom: `ui/flutter_ui/lib/features/queue/`
  (`queue_tab.dart` 343 lines — view model `QueueJobView.fromJson`
  (:20-60) parsing raw JSON maps + tab shell consuming
  `sdkClientProvider` from `../../providers/providers.dart` (declared
  `providers.dart:38`); `queue_list.dart`, `queue_detail.dart`).
  StateNotifier provider idiom:
  `ui/flutter_ui/lib/providers/task_provider.dart:133`
  (`final taskProvider = StateNotifierProvider<TaskNotifier, TaskState>`).
- API client: `ui/flutter_ui/lib/services/sdk_client.dart` — REST over
  dio (NOT RPC-over-WS for these routes): `_get` (:226), `_post` (:238),
  `_getList` (:309); example method `listJobs()` (:1059-1072,
  `GET /api/v1/queue/jobs`, returns raw `List<Map<String, dynamic>>`).
  Model conventions: `ui/flutter_ui/lib/models/api_models.dart`
  (plain classes + `fromJson`, defaults on missing keys — same tolerance
  idiom as `QueueJobView.fromJson`).
- Dart e2e tier: `ui/flutter_ui/test/e2e` run via
  `flutter test test/e2e` (`docs/workflows/e2e-testing.md:13`; CI
  `code-quality.yml` job `e2e-gui` (:323) runs
  `make e2e-affected-area AREA=gui-flows`). Pumping idiom:
  `test/e2e/pump_app.dart` `stubOverrides(daemon)` (:67) /
  `pumpRealApp` (:111) with the real router; fake-Dio-adapter idiom:
  `test/e2e/overwatch_option_rationale_test.dart` (adapter class
  implements `HttpClientAdapter`, driven against the real notifier).
  Rail keys pinned pattern: `test/e2e/gui_rail_test.dart` — test seam
  `rail-<section enum name>` (e.g. `rail-automations`).
- Doc rule (AGENTS.md): feature code changes need a
  `docs/workflows/<pkg>.md` update — `docs/workflows/flutter_gui.md`
  exists; leaf 03 updates it. All UI text lowercase.

## Dispatch Protocol

Serial dispatch A -> B -> C (master.md:206: "04: 01-api-surface ->
02-feature-automations -> 03-records-linkage (Go then Dart serial)"):

1. **A = 01-api-surface** (Go only). Land and review GREEN first: leaf 02
   hard-codes its endpoint paths and JSON shapes against 01's shipped
   responses; running 01 first removes the stub-first fallback entirely.
2. **B = 02-feature-automations** (Dart only). Tab + list + registration +
   provider + client methods + models. GREEN before C: 03 edits
   navigation INTO `automation_detail.dart`, which must exist.
3. **C = 03-records-linkage** (Dart only). Detail page (rules tab, records
   tab, conversation links) + `docs/workflows/flutter_gui.md` update.

Do NOT implement code yourself. Review each child against its leaf doc's
Review Checklist before dispatching the next. Commit only at branch level
(one commit per leaf, authored by this orchestrator).

## Interface Contracts

Pinned verbatim from master.md (owner IDs are within THIS branch where noted):

### C5 (master) — HTTP automation API — Owner: THIS BRANCH, leaf 01-api-surface

```
GET    /api/v1/scheduler/jobs/{id}            -> single job + target/floor/permission
POST   /api/v1/scheduler/jobs/{id}/run        -> run-now through C4 floor
GET    /api/v1/scheduler/jobs/{id}/history?limit=&before=  -> paged delivery receipts
List/detail JSON gains the C1/C3/C4 fields + permission (D7 values:
""|full|workspace-write|read-only). Existing six routes unchanged.
Consumers: 04/02, 04/03
```

Response envelope for the new routes (this branch's freeze, matching the
task brief): `run` -> `{success, job_id, error}`; `history` ->
`{success, job_id, deliveries: [...], error}`; single GET -> 200 with the
detail object, 404 `{error}` when unknown.

### C6 (task brief) — RPC parity

`scheduler.run_job` ALREADY exists (`internal/scheduler/rpc.go:33` ->
`Scheduler.RunNow`, `scheduler.go:440`). HTTP does not proxy RPC today
(verified: `api_handlers.go:1301` goes through `services.SchedulerService`)
— leaf 01 wires the new routes to the SAME Scheduler methods the RPC
handler uses: `RunNow(jobID)` (`scheduler.go:440`),
`Store().Get(jobID)` (`persistence.go:212`) for single job +
`JobConfig.DeliveryHistory` (`jobs.go:93`) for history. No new Scheduler
methods; NO new RPC surface.

### C1 (master:01-delivery-targets) — ScheduleTarget; JobConfig gains

```go
// internal/scheduler/jobs.go
type ScheduleTarget struct {
    Kind         string `json:"kind,omitempty"`          // ""|session|new_once|new
    SessionID    string `json:"session_id,omitempty"`
    WorkspaceCwd string `json:"workspace_cwd,omitempty"`
    AgentPreset  string `json:"agent_preset,omitempty"`
}
// JobConfig gains:
//   Target            *ScheduleTarget `json:"target,omitempty"`
//   LastRunSessionID  string          `json:"last_run_session_id,omitempty"`
```

### C3 (master:02/05) — `UpdatedAt *time.Time \`json:"updated_at,omitempty"\`` on JobConfig.

### C4 (master:01/03) — `FloorEndsAt *time.Time \`json:"floor_ends_at,omitempty"\``;
RunNow refuses while `now < FloorEndsAt`. The GUI's run-now button surfaces
that refusal as the error string.

### C6-posture (master:03) — `Permission string \`json:"permission,omitempty"\`` on
JobConfig; detail view shows posture (read-only | workspace-write | full | unset=inherit).

### Serialization delta (leaf 01 must close this)

`ListJobsResponse` today = `{id, name, schedule, enabled, last_run,
next_run, last_error, run_count, is_running}`
(`internal/services/scheduler_service.go:21-31`) sourced from
`scheduler.JobInfo` (`internal/scheduler/jobs.go:230-241`) — NO type, NO
target, NO floor_ends_at, NO permission, NO updated_at, NO
last_run_session_id. Leaf 01 extends the response structs to carry the C1/
C3/C4/posture fields (pulling from `Store().Get` / `JobConfig` where
`JobInfo` lacks them) so the GUI has one source of truth.

### Field-level ownership (HARD — enforce at review)

- **01-api-surface:** `internal/comm/http/server.go` (route lines ONLY —
  append the three `mux.HandleFunc` lines beside :1925-1930, touch nothing
  else in the file) + `internal/comm/http/api_handlers.go` (new handler
  funcs appended after :1421; may extend `internal/services/
  scheduler_service.go` response structs — services layer is part of the
  Go HTTP surface) + NEW test `internal/comm/http/scheduler_api_test.go`.
  No Dart files.
- **02-feature-automations:** NEW dir `ui/flutter_ui/lib/features/
  automations/` — `automations_tab.dart`, `automations_list.dart` ONLY;
  registration lines ONLY in `ui/flutter_ui/lib/core/gui_section.dart`
  (enum member + 4 map entries), `ui/flutter_ui/lib/features/home/
  section_content.dart` (one `case`), `ui/flutter_ui/lib/core/router.dart`
  (one GoRoute + one `goAutomations()` helper next to :373); providers
  addition NEW `ui/flutter_ui/lib/providers/automation_provider.dart`;
  `sdk_client.dart` new methods block ONLY; `models/api_models.dart`
  additions ONLY. Creates NO `automation_detail.dart` (03 owns it) —
  the row/detail navigation call sites live in 03.
- **03-records-linkage:** NEW `ui/flutter_ui/lib/features/automations/
  automation_detail.dart` + edit of 02's list to wire the selected-row ->
  detail call (its ONLY allowed edit inside 02's files) + NEW Dart tests +
  `docs/workflows/flutter_gui.md` update. Touches zero Go.

## Child Index

| Leaf | Lang | Depends on | Owns |
|------|------|-----------|------|
| 01-api-surface | Go | branches 01/02 field names (C1/C3/C4) present in tree; if a field is absent at dispatch, serialize from what `JobConfig` has and note the gap | http routes+handlers+service structs+`scheduler_api_test.go` |
| 02-feature-automations | Dart | 01 merged | automations tab/list, registration, provider, client+model additions, `automations_list_test.dart` |
| 03-records-linkage | Dart | 02 merged | `automation_detail.dart`, list->detail wiring, `automations_detail_test.dart`, `docs/workflows/flutter_gui.md` |

## Review Checklist

- [ ] 01: three routes registered; existing six unchanged
      (`git diff internal/comm/http/server.go` shows 3 added lines only);
      run route reaches `Scheduler.RunNow` (C4 floor respected by
      RunNow itself, verified `scheduler.go:440`); history reaches
      `Store().Get` + `JobConfig.DeliveryHistory`, honors `limit`/`before`;
      single GET 404s on unknown id; list/detail JSON carries
      target/floor_ends_at/permission/updated_at/last_run_session_id when
      the branch-01/02 fields exist in `JobConfig`.
- [ ] 01: hermetic tests — handler-direct pattern (no daemon):
      `httptest.NewRequest` + `&Server{services: ...}` per
      `internal/comm/http/intake_handlers_test.go:9-50`; no real clock/
      filesystem beyond `t.TempDir()`.
- [ ] 02: labels lowercase; filters `enabled | paused | ended | all`;
      search field placeholder `search automations`; rows show name,
      friendly schedule label, `next run: ...`; row menu pause/resume/
      run now/delete; rail entry renders as `rail-automations` key
      (gui_rail_test seam); `make agents-check` unaffected (no Go edits).
- [ ] 03: detail has rules tab + records tab + `delivery floor` hint;
      records rows link via `target.session_id` / `last_run_session_id`
      into the existing sessions view (open `/sessions` with the session
      selected — the app shows `SessionsDetailPane(session:)` inside
      `sessions_overview_tab.dart:25`; there is NO deep-link route for a
      session id, so linkage = navigate to sessions section + select;
      pin in doc); `docs/workflows/flutter_gui.md` updated.
- [ ] All: `flutter test test/e2e` green; `go test ./internal/comm/http/
      -p 2` green; no cross-leaf file edits (check `git show --stat` per
      commit against Field-level ownership).

## Coding Conventions

- Go: handlers follow the existing nil-guard + `s.writeError` +
  `s.writeJSON` shape (`api_handlers.go:1294-1421`); errors via
  `s.handleServiceError`; never hold locks across I/O; IDs via
  `pkg/id.Generate` if any are minted (none expected).
- Dart: lowercase UI text; no hex colors (theme getters only — the
  no-hex gate, see `overwatch_option_rationale_test.dart` header);
  `ConsumerStatefulWidget` + `ref.watch(sdkClientProvider)` per
  `queue_tab.dart`; raw-map parsing with tolerant `fromJson`
  (missing key => default) per `QueueJobView.fromJson` — DO NOT type the
  response through built_value generated code.
- Tests: new feature tests go in the hermetic e2e tier only
  (AGENTS.md); Dart tier = `ui/flutter_ui/test/e2e/automations_*_test.dart`.

## Completion Tracking Table

| Leaf | Status | Commits | Notes |
|------|--------|---------|-------|
| 01-api-surface | PENDING | 0 | |
| 02-feature-automations | PENDING | 0 | |
| 03-records-linkage | PENDING | 0 | |

## Integration Test Plan

1. `go test ./internal/comm/http/ -run TestScheduler -p 2` — 01's routes
   against a real `services.SchedulerService` wrapping a
   `scheduler.NewScheduler(...)` (`scheduler.go:141`) with
   `NewStore(t.TempDir())` (`persistence.go:40`), or handler-direct with
   the nil-service 503 pin + fake service; add-job then run-now then
   history.
2. `flutter test test/e2e/automations_list_test.dart` and
   `automations_detail_test.dart` — stub data (02) and Dio-adapter fake
   daemon (03), rail key `rail-automations` navigation.
3. Full tier: `make e2e-affected-area AREA=gui-flows` (CI parity,
   code-quality.yml:345) then `flutter test test/e2e`.
4. Manual smoke against a live daemon: create a job via
   `POST /api/v1/scheduler/jobs`, see it in the automations tab, run-now,
   watch a record appear in the detail records tab, click its conversation
   link -> sessions view shows that session.
5. Cross-branch: after branches 01/02 merge, one job with
   `target.kind=new_once` must show a pending-creation link before first
   run and a live link after (C2 note, master.md:112-116).

## Test Gate

- 01: `internal/comm/http/scheduler_api_test.go` exists, passes; nearest
  existing hermetic HTTP precedent is
  `internal/comm/http/intake_handlers_test.go` (no scheduler HTTP test
  exists today — verified by `ls internal/comm/http/*_test.go`).
- 02: `ui/flutter_ui/test/e2e/automations_list_test.dart` exists, passes.
- 03: `ui/flutter_ui/test/e2e/automations_detail_test.dart` exists,
  passes; `docs/workflows/flutter_gui.md` diff present.
- Stub-first policy (fallback ONLY): serial dispatch guarantees 01 lands
  first, so 02/03 code against 01's real routes. If 01 is blocked, 02/03
  may code against the pinned JSON shapes above with a fake client — the
  fake-adapter test style (`overwatch_option_rationale_test.dart`) already
  provides this seam — and must leave a `// TODO(04/01)` marker; the
  orchestrator removes the stub path before branch close.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | First-run cost |
|------|------|-----------|----------|----------------|
| 01-api-surface | 20m | 90 | low | none |
| 02-feature-automations | 25m | 130 | full | `flutter pub get` first run |
| 03-records-linkage | 25m | 120 | full | none |

## Open Questions

1. Rail key letter for `automations`: the enum uses bare letters
   (c s l t e o q; `p` reserved for projects in the TUI,
   gui_section.dart:40-42). `a` looks free but needs a TUI binding to
   honor the "TUI and Flutter GUI stay at parity: same commands, keys"
   rule — branch 02's owner (me, this leaf) assigns `a` and files the TUI
   binding as a note for the manage-surface branch; revisit if the TUI
   owner claims it.
2. "ended" filter semantics (dsh parity): implemented client-side as
   one-shot jobs past fire/failure (`one_shot_failed` / fired `TimingAt`,
   jobs.go:87-88, or empty `next_run` + `Timing.Kind == "at"`); revisit
   when branch 01/05 expose an explicit status field.
3. Whether `history` should include non-delivery run errors (shell jobs
   have no receipts). Default: receipts only (DeliveryHistory), plus the
   job's `last_error` on the rules tab.
4. Search field: client-side substring filter on name/tags only in v1.

## Notes

- Anchor verification 2026-12-24 in the worktree; corrections vs the
  dispatch brief recorded in each leaf's Verified Anchors ("corrected"
  lines).
- master.md dependency: branch 04 consumes 01/02/03 JSON shapes
  (master.md:200); leaf 01 must run AFTER the branch-01 field additions
  land, or serialize only the fields present.
