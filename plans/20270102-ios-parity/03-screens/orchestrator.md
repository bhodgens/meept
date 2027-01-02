# Branch 03-screens - Orchestrator

Parent: ../master.md. Contracts C1-C6.

## Leaves

| Leaf | Status | Iters | Notes |
|------|--------|-------|-------|
| 00T-screens-gate | TESTS_VALIDATED | 1 | 4 gate files; 62 pass / 59 RED (waves-2 tests stay green) |
| 01-surface-kit | PENDING | 0 | surface_kit.dart |
| 02-ios-panel-routes | PENDING | 0 | router.dart, ios_shell.dart, widgets/tool_panel_shell.dart |
| 03-plans | PENDING | 0 | plans_tab.dart |
| 04-tasks | PENDING | 0 | tasks_section.dart |
| 05-agents | PENDING | 0 | agents_surface.dart, agents_list_tab.dart, agents_tab.dart |
| 06-overwatch | PENDING | 0 | overwatch_tab.dart, board_view.dart, mission_panes.dart, attention_pane.dart |
| 07-queue-automations | PENDING | 0 | queue_*.dart, automations_*.dart |
| 08-tools-hub | PENDING | 0 | tools_hub.dart |
| 09-voice | PENDING | 0 | voice_page.dart |
| 10-small-panels | PENDING | 0 | reflection/prompt/calendar/metrics/users panels |
| 11-activity-intake-kanban | PENDING | 0 | activity_*.dart, intake_*.dart, kanban_tab.dart, kanban/board_view.dart |

## Waves

- Wave A: 00T gate (alone), validate gate tests.
- Wave B (file-disjoint, parallel): 01, 02, 03, 04, 05, 06.
- Wave C (file-disjoint, parallel): 07, 08, 09, 10, 11 (07/08 reuse 01's pattern; 09/10/11 gate tests depend on 02's route chrome).
- Integration gate: flutter analyze, full flutter test, flutter build ios --no-codesign, go test unchanged suites.

## Gate pins (dated 2027-01-02; frozen gate files)

- Back affordance key: ValueKey('ios-panel-back'), >=44pt, for pushed/sheet detail and non-rail panels.
- Portrait (340pt body) collapse pins: plans-detail-pane, tasks-detail-pane, agent-overview-now, queue-detail-pane, automation-detail-pane ABSENT on initial mount; appear after row selection (post-select content keys: plans-phase-0, tasks-inspector, agent-overview-now, queue-detail, automation-detail-j-daily).
- Panel probes mount at 340x796 / 794x342 (iOS body); nonrail route test uses real buildRouter; tools hub narrow list width pinned.
- SurfaceFilterStrip at 340pt: search flexible, no overflow; at 900pt search stays 220. SurfaceTopbar at 340: pills wrap; action >=44 iOS, <44 desktop compact.
- Gate tests compile at HEAD; RED is assertion/overflow only.

## Gate fixtures

Gate test helpers must set debugDefaultTargetPlatformOverride = TargetPlatform.iOS inside the pump helper + addTearDown clear; bounded pumps only (no pumpAndSettle on chat-mounted trees). Stub HermeticSdkClient must override missions/attention and voice to avoid real HTTP.
