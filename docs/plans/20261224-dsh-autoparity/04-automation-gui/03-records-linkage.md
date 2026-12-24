# Leaf 04/03 — Automation Detail Page, Records + Conversation Linkage (Dart)

Do NOT commit - the orchestrator handles all git operations.

## Meta
- **Parent:** ./orchestrator.md
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Estimated Context:** ~50K tokens (02's files + sessions feature + router + sdk_client + flutter_gui.md read, 1 page + 1 test + doc edit write)
- **Concurrency Group:** solo (runs only after 04/02 is merged/reviewed)
- **Language:** Dart ONLY + one markdown doc. Touch no Go.

## Goal

Build the automation detail page (`automation_detail.dart`) with a **rules**
tab (schedule/timing/target/permission/delivery-floor) and a **records**
tab (paged delivery history from 04/01's history route), wire row-tap in
02's list to open it, make each record link to its conversation
(`target_session_id`, plus the job's `last_run_session_id` /
`new_once` pending-creation state), and document the whole Automations
surface in `docs/workflows/flutter_gui.md` (AGENTS.md rule: "Feature code
changes need a doc update: `docs/workflows/<pkg>.md`").

## Context

dsh parity requirement R4 (master.md:305): "every run is a chat entry" —
01 (mint) + 04/03 (linkage), pinned by a GUI records-tab widget test.
04/02 shipped the tab/list with an `onOpenDetail` no-op hook (its leaf doc,
What This Leaf Exposes, last bullet) — you replace that hook with real
navigation. 04/01 shipped `GET /api/v1/scheduler/jobs/{id}` (`{job,
config}` envelope) and `GET .../history?limit=&before=` (`{success,
job_id, deliveries, error}`); 02 already declared the client methods
(`getSchedulerJob`, `getSchedulerJobHistory`) — call them, do not re-declare.

There is **no per-session deep-link route** (verified: router.dart has one
`/sessions` route; the detail pane is state-driven —
`sessions_overview_tab.dart:17,25` shows `SessionsDetailPane(session:
activeSession)` when `activeSessionProvider` (declared
`providers/providers.dart:63`, `StateProvider<Session?>`) is set, and
`sessions_list.dart:229,273` set it on row tap). Your conversation link =
fetch the session by id, set `activeSessionProvider`, navigate `/sessions`.

## Verified Anchors

Re-verified 2026-12-24 in the worktree (04/01+02 merged state assumed for
their artifacts; every PRE-EXISTING anchor below is from the current tree).

- **02's files (read first):**
  - `ui/flutter_ui/lib/features/automations/automations_tab.dart` —
    `onOpenDetail: (_) {}` placeholder + `// 04/03 wires this to
    automation_detail` marker (grep `onOpenDetail` in the file; if 02
    named the hook differently, use 02's actual name and note it).
  - `automations_list.dart` — required ctor param `onOpenDetail`, row keys
    `ValueKey('automation-<id>')`, exported `friendlyScheduleLabel`.
  - `ui/flutter_ui/lib/providers/automation_provider.dart` —
    `AutomationNotifier`/`automationProvider`; state carries
    `List<AutomationJobView>` — you add detail-side state HERE
    (`fetchDetail(id)`, `loadHistory(id, {before})`) since you own 02's
    provider? **NO — ownership:** 02 owns `automation_provider.dart`
    creation, but per the orchestrator Child Index 03 owns
    "detail wiring"; adding methods to the notifier is the sanctioned
    03->02 seam (the list file edit is the sanctioned one too, per
    Field-level ownership: 03 may edit 02's list for the detail call +
    may extend the provider with detail/history methods — record both
    diffs explicitly in the completion report).
  - `ui/flutter_ui/lib/services/sdk_client.dart` — `getSchedulerJob`,
    `getSchedulerJobHistory` (02 block `// ===== Automations (scheduler)
    =====`); envelope keys pinned in 04/01 leaf ("What This Leaf Exposes").
  - `ui/flutter_ui/lib/models/api_models.dart` — `AutomationJobView`
    (targetKind/targetSessionId/lastRunSessionId/floorEndsAt/permission
    fields, tolerant fromJson).
- **Detail pane idiom to mirror:** `ui/flutter_ui/lib/features/queue/
  queue_detail.dart` (162 lines — ConsumerStatefulWidget, back control).
- **Session fetch:** `SdkApiClient.getSession(String id)` ->
  `Future<Map<String, dynamic>>` (`sdk_client.dart:617`); the Session
  model lives in `models/api_models.dart` (class `Session` — grep
  `class Session extends\\|class Session ` at dispatch; `api_models.dart`
  is imported by section_content.dart:4 so `Session` is there).
  Raw-map path precedent: `providers/session_detail.dart:25`
  (`final raw = await client.getSession(id)`).
- **Conversation-link target:** `providers/providers.dart:63`
  `final activeSessionProvider = StateProvider<Session?>((ref) => null);`
  tap pattern `features/sessions/sessions_list.dart:229`
  (`ref.read(activeSessionProvider.notifier).state = session;`) then
  `router.dart` `/sessions` route (GuiSection.sessions body =
  `SessionsOverviewTab()`, section_content.dart:44-45). Chat-open
  alternative if session is chat-capable: same provider + `go('/')` —
  v1 uses `/sessions` (matches "opening existing sessions view" in the
  brief).
- **Navigation to a non-rail page:** two options, both in the tree:
  (a) full-screen GoRoute like `/settings` (router.dart:177-183,
  `builder:` + `onExit: guardRouteExit`) — preferred, detail is
  full-screen over the shell like settings; add route
  `/automations/detail` with `state.extra` = the job map (precedent:
  `/tools/search` passes scope via `extra`, router.dart:186-190).
  (b) Navigator.push with a MaterialPageRoute — not the established
  seam here. Use (a); registration in router.dart is 02's file but the
  orchestrator assigned "detail page + navigation wiring" to you —
  append the route + a `goAutomationDetail(job)` helper next to
  `goQueue()` (router.dart:373) and flag the two-hunk diff in your
  report.
- **Delivery receipt JSON keys** (verbatim from
  `internal/scheduler/receipts.go:36-51`, surfaced by 04/01 as the
  `deliveries` array): `schedule_id`, `scheduled_at`, `occurrence_at`,
  `delivered_at`, `message_id`, `target_session_id`, `prompt`, `status`,
  `recovery_note`. Status values: `DeliveryStatus` (grep
  `type DeliveryStatus` + its consts in receipts.go for the exact wire
  strings at dispatch; pending | in_flight | delivered are the ones the
  recovery code paths reference, receipts.go:46-49 comments).
- **E2e tier:** `ui/flutter_ui/test/e2e`, `flutter test test/e2e/automations_detail_test.dart`;
  fake-Dio-adapter idiom `overwatch_option_rationale_test.dart:28`
  (`class _...Adapter implements HttpClientAdapter`) — extend the adapter
  to answer `/api/v1/scheduler/jobs/<id>` and `.../history`.
- **Doc:** `docs/workflows/flutter_gui.md` (431 lines; `## Surfaces` at :46;
  sibling feature sections are `### Overwatch tab` (:208), `### Shell
  (rail, context column, drawer, footer)` (:255)). Add `### Automations
  tab (dsh-autoparity 04, 2026-12)` before `### Shell` or at section end;
  include 02's `flutter_gui_doc_lines` draft from its completion report.
  No-hex + lowercase rules apply in rendered text (repo AGENTS.md).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `ui/flutter_ui/lib/features/automations/automation_detail.dart`:
  - `class AutomationDetailPage extends ConsumerStatefulWidget`
    (`required this.job` — an `AutomationJobView`), tabbed:
    `DefaultTabController` length 2, tab labels lowercase `rules` /
    `records` (mirrors the `enabled | paused | ended | all` chip style
    from the list).
  - **Rules tab** rows (each a labeled line, missing/empty => omit the
    row, never render `null`): name; schedule (`friendlyScheduleLabel` +
    raw cron `schedule` in muted text); timing kind when set; `enabled` /
    `paused` pill; next run (`next run: ...`) + last run; run count +
    last error (muted, monospace-ish); `permission` posture
    (`full | workspace-write | read-only`, unset => `inherit`); delivery
    floor hint — if `floor_ends_at` is in the future:
    `delivery floor: locked until <time>` (C4: RunNow refuses while
    `now < FloorEndsAt`); target: kind + when `kind == session` show
    `session <short id>` link, when `new_once` and no id yet:
    `pending creation` (C2 note, master.md:112-116) rendered as a
    non-link pill.
  - **Records tab**: reverse-chron list of receipts: status pill,
    `scheduled_at`/`delivered_at` local times, `target_session_id` as a
    conversation link button (`view conversation`, key
    `ValueKey('automation-record-<message id>-session')`), prompt first
    line muted, `recovery_note` when present. `load more` button using
    `before=<oldest scheduled_at>`; empty state `no deliveries yet`.
    Records row keys `ValueKey('automation-record-<message id>')`.
  - Actions header on the page: run now / pause|resume / delete (reuse
    `automationProvider` methods from 02; delete confirms then pops back
    to the tab).
- Conversation-link behavior: link tap -> `client.getSession(id)` ->
  build `Session` -> `ref.read(activeSessionProvider.notifier).state = s`
  -> `context.go('/sessions')`. Unknown/unfetchable id: snack bar
  `session <id> not available` — never throw.
- Route `/automations/detail` (name `automationDetail`, `extra` carries
  the `AutomationJobView`; `onExit: guardRouteExit` per router.dart:174-183
  full-screen convention).
- `docs/workflows/flutter_gui.md` new section documenting: automations
  rail entry + key `a`, filters, row actions, detail tabs, delivery-floor
  hint semantics, conversation-link mechanism (activeSessionProvider,
  not a deep link), and the deviation note: rail key `a` has no TUI
  counterpart yet (TUI parity rule requires documented deviations).

### What This Leaf Consumes (IDs + signatures only)

- 04/01: `GET /api/v1/scheduler/jobs/{id}` -> `{job, config}`;
  `GET /api/v1/scheduler/jobs/{id}/history?limit=&before=` ->
  `{success, job_id, deliveries: [ScheduleDeliveryReceipt JSON], error}`;
  receipt keys pinned in Verified Anchors.
- 04/02: `onOpenDetail(AutomationJobView job)` hook in AutomationsList;
  `AutomationJobView` (targetKind, targetSessionId, lastRunSessionId,
  floorEndsAt, permission, timingKind, oneShotFiredAt);
  `automationProvider` + `SdkApiClient.getSchedulerJob /
  getSchedulerJobHistory / runSchedulerJob / pauseSchedulerJob /
  resumeSchedulerJob / deleteSchedulerJob`;
  `friendlyScheduleLabel` export.
- C1 `target {kind, session_id}` + C2 pending-creation rule;
  C4 `floor_ends_at`; C6-posture `permission`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| 03a | Detail page shell + rules tab | features/automations/automation_detail.dart (NEW) | `flutter test test/e2e/automations_detail_test.dart` | file absent (compile fail) | rules rows render incl. floor hint | Given job w/ future floor_ends_at, when detail opens, then `delivery floor: locked until` renders |
| 03b | Records tab + paging | automation_detail.dart | same test | history unrendered | receipts list + `load more` honors before | Given 3 receipts adapter, when records tab, then 3 rows newest-first; when tap load more, then before=<oldest> sent |
| 03c | Conversation linkage | automation_detail.dart (+ provider fetch/history methods) | same test | link inert | tap sets activeSessionProvider + go('/sessions'); missing session -> snack bar, no throw | Given receipt target_session_id=s1 + getSession stub, when tap `view conversation`, then activeSessionProvider.state.id == s1 |
| 03d | Wire list -> detail | automations_tab.dart or automations_list.dart (the onOpenDetail hook line), core/router.dart (route + helper) | `flutter test test/e2e/automations_list_test.dart` (02's suite stays green) + manual rail walk in test | hook still no-op | row tap pushes `/automations/detail` | Given enabled job row, when tap row, then AutomationDetailPage mounted |
| 03e | E2e widget test | test/e2e/automations_detail_test.dart (NEW) | `flutter test test/e2e/automations_detail_test.dart` | this IS the gate | 03a-d each covered by >=1 case | — |
| 03f | Doc update | docs/workflows/flutter_gui.md (append section) | `git diff --stat docs/workflows/flutter_gui.md` non-empty + `make agents-check` green | doc lacks the surface | section `### Automations tab` present | — |

Commands:

```bash
cd /Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity/ui/flutter_ui
flutter analyze
flutter test test/e2e/automations_detail_test.dart
flutter test test/e2e            # 02's suite + rail/shell regression
cd /Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity
make agents-check                # AGENTS.md pointer/size gate (doc edit is in docs/, still cheap to run)
```

## Self-Verification Checklist

- [ ] Diffs land ONLY in: `features/automations/automation_detail.dart`
      (new), `features/automations/automations_tab.dart`/`automations_list.dart`
      (the onOpenDetail wiring hunk ONLY), `core/router.dart` (detail
      GoRoute + goAutomationDetail hunk ONLY),
      `providers/automation_provider.dart` (appended detail/history
      methods ONLY), `test/e2e/automations_detail_test.dart` (new),
      `docs/workflows/flutter_gui.md` (appended section). NO Go files,
      NO gui_section.dart, NO sdk_client.dart (02 declared your methods —
      if one is missing/broken, fix minimally and flag in report).
- [ ] All rendered text lowercase; no hex colors (theme getters).
- [ ] Missing C1/C4/posture fields (older daemon payloads) => rows omitted,
      detail still renders — tolerant parse test case included.
- [ ] `pending creation` pill for `new_once` pre-first-run (C2), live link
      after `last_run_session_id` set — both cases tested.
- [ ] Records paging: `before` uses the oldest rendered `scheduled_at`;
      no infinite loop when server returns repeats (dedupe by message_id).
- [ ] `flutter test test/e2e` fully green including 02's
      automations_list_test.
- [ ] Doc section pastes 02's `flutter_gui_doc_lines` draft.
- [ ] **DO NOT COMMIT.**

## Completion Report Format

```
STATUS: complete|blocked
files: <paths + line deltas, hunk-level for shared 02 files>
route_added: /automations/detail (automationDetail)
linkage_mechanism: activeSessionProvider + go('/sessions') | deviation: <...>
doc_section: docs/workflows/flutter_gui.md:<line> '### Automations tab ...'
test_output: <tail of automations_detail_test run + full e2e pass count>
deviations: <anchor drift, sdk_client fixes, DeliveryStatus wire strings found>
```

## Review Checklist (For Review Agent)

- [ ] 02's files changed ONLY at the hook/registration hunks (`git diff
      ui/flutter_ui/lib/features/automations/` shows detail file new,
      others <= ~10 lines).
- [ ] Receipt key spellings match receipts.go:36-51 exactly
      (`target_session_id`, not `session_id`).
- [ ] Floor hint text present when `floor_ends_at` future; absent otherwise.
- [ ] No session deep-link route invented — linkage uses the existing
      sessions surface; deviation note is in the doc section.
- [ ] `docs/workflows/flutter_gui.md` section factual against 01+02 merged
      code (labels, keys) — spot-check two claims against the tree.
- [ ] Widget test asserts the R4 behavior (record -> conversation), not
      just rendering.

## Notes

- Ownership conflict resolved at authoring (per brief): 02 creates tab +
  list + registration; **03 creates automation_detail.dart** and the doc
  update; the provider/router additions for detail ride with 03 as
  append-only seams, flagged in its diff. This matches the orchestrator's
  Child Index ("03 owns automation_detail.dart, list->detail wiring,
  automations_detail_test.dart, flutter_gui.md").
- If `getSession` for a minted-but-archived session 404s, the snack-bar
  path is correct behavior (dsh shows the conversation only when it
  exists); do not add server fallback logic.
- Brief said "records/history route — check if any exist": verified none
  exist pre-04/01 (no scheduler `/run` or `/history` in server.go today);
  after 01 they exist as pinned above.
