# Leaf 04/02 — Flutter Automations Tab + List (Dart)

Do NOT commit - the orchestrator handles all git operations.

## Meta

- **Parent:** ./orchestrator.md
- **Budget:** wall [25m] | tool calls [130] | thinking [full]
- **Estimated Context:** ~55K tokens (queue feature dir read + 4 registration
  files + sdk_client + provider + models + one e2e test to copy idiom from)
- **Concurrency Group:** solo (runs only after 04/01 is merged/reviewed)
- **Language:** Dart ONLY. Touch no Go.

## Goal

Ship the Automations rail section: `automations` GuiSection + route +
shell-body wiring, `AutomationsTab` with `enabled | paused | ended | all`
filter chips and a `search automations` field, and `AutomationsList` rows
showing name, friendly schedule label, `next run: ...`, and a row menu with
pause / resume / run now / delete. Backing: `automationProvider`
(StateNotifier) + `SdkApiClient` methods for the 04/01 endpoints +
`AutomationJobView` model. The detail PAGE is NOT yours — 04/03 creates
`automation_detail.dart` and wires row-tap -> detail; leave the tap
callback as a named hook.

## Context

dsh's sidebar "Automation tasks" page = list of schedules with state
filters and per-run history. meept's GUI has nothing scheduler-facing today
(verified: `grep -rn 'scheduler' ui/flutter_ui/lib` hits only
`core/constants.dart:86,112` — an agent-type label, not a feature). The
queue feature is the shape template: same tab/list/detail layout, same
raw-map parsing, same provider idiom. 04/01 already landed the HTTP
routes; you call them through `SdkApiClient`.

## Verified Anchors

Re-verified 2026-12-24 in `.hermes/worktrees/dsh-autoparity`.

- **Registration sites** (you own ONLY these lines):
  - `ui/flutter_ui/lib/core/gui_section.dart:11` —
    `enum GuiSection { chat, sessions, plans, tasks, agents, overwatch,
    queue }` — "The declaration order IS the rail order ... add a section
    at the end or not at all" (:3-5). Append `automations` last.
    Maps to extend with one entry each: `kSectionRoutes` (:16-24, add
    `'/automations'`), `kSectionLabels` (:29-37, add `'automations'` —
    label is the section name verbatim, lowercase rule :26-28),
    `kSectionKeys` (:46-54 — use `'a'`; note: TUI has no automation
    binding today, `internal/tui/rpc.go` references scheduler RPC only;
    deviation allowed per AGENTS.md "document deviations with a reason" —
    add the comment), `kSectionHints` (:59-67, add
    `'j/k navigate · enter open · a actions'`-style hint mirroring queue's
    at :66).
  - `ui/flutter_ui/lib/features/home/section_content.dart:13` (import
    `../queue/queue_tab.dart' as queue;`) and :54-55 (`case
    GuiSection.queue: return const queue.QueueTab();`) — mirror both for
    automations.
  - `ui/flutter_ui/lib/core/router.dart:158-165` — the `/queue` GoRoute
    (`NoTransitionPage(child: _LayoutShell(section: GuiSection.queue))`);
    add `/automations` beside it. Helper precedent:
    `router.dart:373` `void goQueue() => go('/queue');` — add
    `goAutomations()` next to it. `buildRouter({String? initialLocation})`
    is `router.dart:63` (tests pump through the REAL router).
  - Rail widget needs NO edit: `ui/flutter_ui/lib/features/home/
    gui_shell.dart:181` builds `GuiRail` from the enum maps
    (`features/home/widgets/gui_rail.dart`); test key seam is
    `rail-<enum member name>` (`test/e2e/gui_rail_test.dart:39`,
    `Key railKey(String name) => ValueKey('rail-$name');`) — your section
    automatically gets `rail-automations`.
- **Feature dir idiom** — `ui/flutter_ui/lib/features/queue/`:
  - `queue_tab.dart` (343 lines): header imports include
    `flutter_riverpod`, `../../providers/providers.dart' show
    sdkClientProvider` (:5), `../../services/sdk_client.dart` (:6),
    theme `../../theme/colors.dart` + `typography.dart` (:7-8). View
    model `QueueJobView` (:23) with tolerant `fromJson` (:44-60) — raw
    maps, `json['x'] as String? ?? ''`, `DateTime.tryParse`. You copy
    this structure, NOT the built_value/SDK generated path.
  - List/detail split: `queue_list.dart` (222 lines) + `queue_detail.dart`
    (162 lines) — the tab holds state (filter/search), list renders rows,
    detail is full-screen. For you, 04/03 owns the detail file; 04/02
    ships tab + list only.
- **Provider idiom** — `ui/flutter_ui/lib/providers/task_provider.dart`:
  class + state (:8-30, `TaskNotifier extends StateNotifier<TaskState>`,
  ctor takes `required this.sdkClient`), registration
  `final taskProvider = StateNotifierProvider<TaskNotifier, TaskState>((ref)
  { final client = ref.watch(sdkClientProvider); return
  TaskNotifier(sdkClient: client); });` (:133-136). `sdkClientProvider` is
  declared `ui/flutter_ui/lib/providers/providers.dart:38`. New file
  `ui/flutter_ui/lib/providers/automation_provider.dart` (providers.dart
  itself untouched unless you need a re-export — prefer direct imports as
  queue_tab.dart does).
- **Client layer** — `ui/flutter_ui/lib/services/sdk_client.dart` (2459
  lines): REST over dio. Private helpers `_get` (:226), `_post` (:238),
  `_put` (:261), `_delete` (:295 — returns nothing, `await
  _dio.delete(path)`), `_getList` (:309). Method example: `listJobs()`
  (:1059-1072) — `final raw = await _get('/api/v1/queue/jobs', query:
  query); final jobsRaw = raw['jobs'] as List?; ... .whereType<Map>()
  .map(Map<String, dynamic>.from)`, wrapped `on DioException catch (e) {
  throw _handleError(e); }`. Methods live ON the class (not extension) so
  tests can subclass — comment at :338-341 says exactly this. Add your
  block under a `// ===== Automations (scheduler) =====` header near the
  Queue block (:1056).
- **Models** — `ui/flutter_ui/lib/models/api_models.dart`: plain classes
  + `fromJson` with defaults. (Queue feature keeps its view model local to
  `queue_tab.dart` — precedent supports EITHER; put `AutomationJobView` in
  `api_models.dart` per the brief's "models addition" ownership, since 03
  imports it too.)
- **E2e test tier** — `ui/flutter_ui/test/e2e`, run `flutter test
  test/e2e` (`docs/workflows/e2e-testing.md:13`; CI
  `.github/workflows/code-quality.yml:323` job `e2e-gui`, runs
  `make e2e-affected-area AREA=gui-flows`). Two idioms available:
  (a) real router + stub daemon: `pump_app.dart` `stubOverrides(daemon)`
  (:67), `pumpRealApp` (:111) — gui_rail_test.dart header (:18-21);
  (b) fake Dio adapter against the real notifier:
  `overwatch_option_rationale_test.dart` (`class _RationaleAdapter
  implements HttpClientAdapter` :28, ProviderContainer +
  pumpWidget :57-63). For a list UI with actions, (b) is simpler; use (a)
  for the rail-entry assertion.
- **Repo rules** (AGENTS.md + `docs/agents/ui-and-feature-rules.md`): all
  UI text lowercase; no top-level `dart:io` in shared code; no hex colors
  (theme getters — the no-hex gate, see overwatch test header :11).
  `docs/workflows/flutter_gui.md` exists — its update belongs to 03 with
  the detail page; you leave a bullet-draft in your completion report.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `GuiSection.automations` + route `/automations` + rail entry
  `rail-automations`; body returns `const automations.AutomationsTab()`
  from `features/home/section_content.dart`.
- `ui/flutter_ui/lib/features/automations/automations_tab.dart`:
  - `class AutomationsTab extends ConsumerStatefulWidget`
  - filter state: `enum AutomationFilter { enabled, paused, ended, all }`
    (chip labels verbatim lowercase: `enabled`, `paused`, `ended`, `all`)
  - search TextField, placeholder `search automations`, substring filter
    on name + tags.
- `ui/flutter_ui/lib/features/automations/automations_list.dart`:
  - `class AutomationsList extends ConsumerWidget`
  - row keys: `ValueKey('automation-<job id>')`; actions button key
    `ValueKey('automation-<job id>-actions')`; menu item keys
    `automation-<id>-pause|resume|run|delete`.
  - row content: name; friendly schedule label (derive: cron `*/n * * * *`
    -> `every n minutes`, `0 9 * * *` -> `daily at 09:00`, one-shot
    timing `at <datetime>` — helper `String friendlyScheduleLabel(Map)`
    exported from automations_list.dart for 03 reuse); `next run: <local
    datetime>` when next_run set, `ended` pill when filter-eligible.
  - **row tap hook:** `final void Function(AutomationJobView job)
    onOpenDetail;` — a required constructor param on AutomationsList. 02's
    AutomationsTab passes a no-op placeholder `(_) {}` with a
    `// 04/03 wires this to automation_detail` marker; 03 owns both the
    detail page AND the real wiring. (This keeps 02 shippable/testable
    without automation_detail.dart existing.)
- `ui/flutter_ui/lib/providers/automation_provider.dart`:
  `class AutomationNotifier extends StateNotifier<AutomationState>` +
  `final automationProvider =
  StateNotifierProvider<AutomationNotifier, AutomationState>` (mirror
  task_provider.dart:133-136 exactly: ctor `required this.sdkClient`).
  Methods: `refresh()`, `pause(id)`, `resume(id)`, `runNow(id)`,
  `delete(id)` — each mutates state + re-lists; `runNow` failure stores
  the error string on the job view (`last_action_error`) so the UI can
  toast/show it (floor refusal rides this path).
- `SdkApiClient` additions (block header
  `// ===== Automations (scheduler) =====`):
  - `Future<List<Map<String, dynamic>>> listSchedulerJobs()` -> `_get(
    '/api/v1/scheduler/jobs')`, unwrap `raw['jobs'] as List?` (04/01 list
    envelope: `{jobs: [...], count: n}` — server.go handler :1307-1310).
  - `Future<Map<String, dynamic>> getSchedulerJob(String id)` -> `_get(
    '/api/v1/scheduler/jobs/$id')`.
  - `Future<Map<String, dynamic>> runSchedulerJob(String id)` -> `_post(
    '/api/v1/scheduler/jobs/$id/run', {})`.
  - `Future<void> pauseSchedulerJob(String id)` / `resumeSchedulerJob` ->
    existing POST `/pause` `/resume` paths (:1929-1930). NOTE: there is no
    DELETE-single-by-UI needed beyond existing
    `handleSchedulerRemoveJob` -> `Future<void>
    deleteSchedulerJob(String id)` -> `_delete(
    '/api/v1/scheduler/jobs/$id')`.
  - history method `Future<List<Map<String, dynamic>>>
    getSchedulerJobHistory(String id, {int limit = 50, String? before})`
    -> belongs to 03's records tab; YOU declare it anyway (it is a client
    method, and 03 may not edit sdk_client.dart) — pinned shape:
    `{success, job_id, deliveries: [...], error}` per 04/01 contract.
- `AutomationJobView` in `models/api_models.dart`: id, name, schedule,
  timingKind (`String`), enabled, isRunning, nextRun (`DateTime?`),
  lastRun, lastError, runCount, oneShotFailed, targetSessionId,
  targetKind, lastRunSessionId, floorEndsAt, permission, updatedAt,
  oneShotFiredAt — all tolerant defaults (`as String? ?? ''`,
  `as bool? ?? false`) so missing keys never throw (payloads from
  branches 01/02/03 are additive; older daemons omit them).

### What This Leaf Consumes (IDs + signatures only)

- 04/01 (already merged): the six existing routes unchanged +
  `POST .../run` -> `{success, job_id, error}`;
  `GET .../history?limit=&before=` -> `{success, job_id, deliveries,
  error}`; `GET .../jobs/{id}` -> `{job, config}`; list item JSON gains
  additive `target {kind, session_id, workspace_cwd, agent_preset}`,
  `floor_ends_at`, `permission`, `updated_at`, `last_run_session_id`,
  `one_shot_failed`, `timing`.
- C1/C3/C4/C6-posture field names as serialized by 04/01 (snake_case JSON).
- dsh parity semantics: filter buckets — `enabled` = enabled && !
  one_shot_failed && (has next_run or recurring); `paused` = !enabled &&
  !ended; `ended` = one-shot fired (one_shot_fired_at set) OR
  one_shot_failed OR (recurring && !enabled && past) — v1 rule per
  orchestrator Open Q2: `oneShotFailed || oneShotFiredAt != null ||
  (!enabled && timingKind == 'at')`; `all` = everything.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| 02a | Client + model + provider | sdk_client.dart (append block), models/api_models.dart (append class), providers/automation_provider.dart (NEW) | `flutter analyze` in ui/flutter_ui | no scheduler methods | compiles; provider mirrors task_provider idiom | Given fake client json, when AutomationJobView.fromJson, then defaults on missing keys |
| 02b | Registration | gui_section.dart, section_content.dart, router.dart (registration lines only) | `flutter test test/e2e/automations_list_test.dart` (rail-entry case) | rail has no automations entry | `rail-automations` key found | Given pumpRealApp, when rail renders, then automations entry + route resolves |
| 02c | Tab + filters + search | features/automations/automations_tab.dart (NEW) | `flutter test test/e2e/automations_list_test.dart` | file absent (compile fail) | chips lowercase, filter switches rows | Given 4 stub jobs, when tap `paused` chip, then only !enabled rows render |
| 02d | List rows + actions menu | features/automations/automations_list.dart (NEW) | same test file | absent | run now/pause/resume/delete call client, row shows `next run:` | Given enabled job, when open menu + tap pause, then client.pauseSchedulerJob called once with id |
| 02e | E2e widget test | test/e2e/automations_list_test.dart (NEW) | `flutter test test/e2e/automations_list_test.dart` | this IS the gate | all cases green | fake-Dio-adapter style per overwatch_option_rationale_test.dart:28 |

Commands:

```bash
cd /Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity/ui/flutter_ui
flutter pub get            # first run in this worktree
flutter analyze
flutter test test/e2e/automations_list_test.dart
flutter test test/e2e      # full tier regression — rail/shell tests must stay green
```

## Self-Verification Checklist

- [ ] `git diff --stat` touches ONLY: gui_section.dart, section_content.dart,
      router.dart (each a few lines), sdk_client.dart (append),
      api_models.dart (append), automation_provider.dart, the 2 new
      feature files, the 1 new test, AND the one pinned-count rail test
      (next item). NO automation_detail.dart (03's).
- [ ] **REQUIRED EDIT discovered at authoring:** `test/e2e/gui_rail_test.dart:103`
      asserts `findsNWidgets(9)` ("7 sections (GUI-C1) + tools + settings
      (R5), no extras") — with the 8th section it becomes `findsNWidgets(10)`
      with the reason string updated ("8 sections ..."). This is the ONLY
      existing-test edit allowed. Also check `test/e2e/gui_key_dispatch_test.dart`
      (it loops `GuiSection.values`, :133/:224 — if it pins the
      cmd/ctrl+digit range 1..7 header rule from gui_section.dart:3-4,
      extend minimally and report the delta).
- [ ] All rendered strings lowercase (chips, menu items, `search
      automations`, `next run: `).
- [ ] Enum member appended LAST (rail-order rule, gui_section.dart:3-5);
      all four maps updated or the section throws at rail render.
- [ ] No hex colors; theme getters only.
- [ ] fromJson tolerant against a minimal legacy payload
      (`{id, name, schedule, enabled, next_run, ...}` only) — the test
      fixture includes one.
- [ ] run-now error path: floor refusal error string reaches the UI
      (toast or inline `last_action_error`) — pinned in a test case.
- [ ] `flutter test test/e2e` fully green (gui_rail_test enumerates
      sections — if it asserts an exact section count, update it? NO —
      check: gui_rail_test derives expectations from the enum itself; if
      any test hardcodes 7, flag it in the completion report as an
      allowed one-line test edit, everything else forbidden).
- [ ] **DO NOT COMMIT.**

## Completion Report Format

```
STATUS: complete|blocked
files: <list with line deltas>
registration_diff: <paste the gui_section/section_content/router hunks>
test_output: <tail of flutter test test/e2e/automations_list_test.dart + full-tier count>
hardcoded-count-edits: <none | file:line if a test pinned the section count>
flutter_gui_doc_lines: <draft bullet(s) for 03 to paste into docs/workflows/flutter_gui.md>
deviations: <anchor drift found while working>
```

## Review Checklist (For Review Agent)

- [ ] Anchors spot-checked (rail key seam, task_provider idiom, listJobs
      unwrap at sdk_client.dart:1063-1071 — your methods follow the same
      envelope handling).
- [ ] Ownership: zero Go files, zero detail page, minimal diff in the 3
      registration files.
- [ ] JSON keys consumed match 04/01's exposed shapes EXACTLY (`jobs`
      array key, run envelope `{success, job_id, error}`).
- [ ] onOpenDetail no-op hook present with the 04/03 marker (03 replaces
      it — a leaf that deleted the hook fails).
- [ ] Lowercase gate + no-hex gate: `flutter test test/e2e` includes the
      accent-law/no-hex checks (gui_accent_law_test.dart) — confirm green.
- [ ] Row menu is the ONLY mutation surface (no stray buttons); delete has
      a confirm step (dsh parity + repo norm).

## Notes

- Brief correction recorded: task brief implied `queue_list.dart uses
  taskProvider` — actually `tasks_list.dart` uses `taskProvider`
  (providers/task_provider.dart:133); the QUEUE tab parses raw maps
  directly in `queue_tab.dart` without its own notifier. You follow the
  task_provider notifier pattern (cleaner for mutations) with the
  queue_tab raw-map parsing.
- The settings tab has no scheduler section today (`grep scheduler
  ui/flutter_ui/lib/features/settings` empty — verified; brief's "a
  settings tab ... to adapt" refers to the SettingsPanel surface shape
  generally, not existing scheduler UI). Nothing to remove or migrate.
- If `ended` classification feels wrong against a live daemon, do NOT
  invent server fields — record it for orchestrator Open Q2.
