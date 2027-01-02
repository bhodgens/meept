# Branch 03-screens - Orchestrator

Parent: ../master.md. Contracts C1-C6.

## Leaves

| Leaf | Status | Iters | Notes |
|------|--------|-------|-------|
| 00T-screens-gate | TESTS_VALIDATED | 1 | 4 gate files; 62 pass / 59 RED (waves-2 tests stay green) |
| 01-surface-kit | REVIEWED | 1 | surface_kit_responsive 4/4; home 207/207 |
| 02-ios-panel-routes | REVIEWED | 1 | nonrail_reachability 28/28 |
| 03-plans | REVIEWED | 1 | plans gate 5/5; plans tests 33/33 |
| 04-tasks | REVIEWED | 1 | tasks gate 5/5; tasks tests 30/30 |
| 05-agents | REVIEWED | 1 | agents gate 5/5; agents tests 38/38 |
| 06-overwatch | REVIEWED | 1 | overwatch gate 8/8; overwatch tests 95+ |
| 07-queue-automations | REVIEWED | 1 | queue 5/5, automation 5/5; queue+automations 38/38; surface_kit pill chip follow-up |
| 08-tools-hub | REVIEWED | 1 | tools hub panel 2/2; nonrail 28/28; qa/e2e 119+ |
| 09-voice | REVIEWED | 1 | voice panel 2/2; voice tests 23/23 |
| 10-small-panels | REVIEWED | 1 | 10 panel cases; existing panels 56/56 |
| 11-activity-intake-kanban | REVIEWED | 1 | activity/intake/kanban 6/6; activity+intake+kanban 83/83 |

## Waves

- Wave A: 00T gate (alone), validate gate tests.
- Wave B (file-disjoint, parallel): 01, 02, 03, 04, 05, 06.
- Wave C (file-disjoint, parallel): 07, 08, 09, 10, 11 (07/08 reuse 01's pattern; 09/10/11 gate tests depend on 02's route chrome).
- Integration gate: flutter analyze, full flutter test, flutter build ios --no-codesign, go test unchanged suites.

## Wave C progress (dated 2027-01-02)

Leaves 07-11 committed. Combined verify: flutter analyze 0; test/features/ios 121/121 ALL GREEN (waves-2 36 + wave-3 gate 85); features suites 675/675. Branch 03-screens leaves all committed; integration gate next.

## Wave B progress (dated 2027-01-02)

Leaves 01-06 committed. Combined verify: flutter analyze 0 issues; ios suite +96 -25 (remaining 25 = leaves 07-11 gate tests: queue/automations section parity + 10 non-rail panels); features/home+plans+tasks+agents+settings 432/432. Off-host branch (Go) also landed: go http/config ok, remote-config e2e ok, graphs-check + docs-check 0.

## Gate pins (dated 2027-01-02; frozen gate files)

- Back affordance key: ValueKey('ios-panel-back'), >=44pt, for pushed/sheet detail and non-rail panels.
- Portrait (340pt body) collapse pins: plans-detail-pane, tasks-detail-pane, agent-overview-now, queue-detail-pane, automation-detail-pane ABSENT on initial mount; appear after row selection (post-select content keys: plans-phase-0, tasks-inspector, agent-overview-now, queue-detail, automation-detail-j-daily).
- Panel probes mount at 340x796 / 794x342 (iOS body); nonrail route test uses real buildRouter; tools hub narrow list width pinned.
- SurfaceFilterStrip at 340pt: search flexible, no overflow; at 900pt search stays 220. SurfaceTopbar at 340: pills wrap; action >=44 iOS, <44 desktop compact.
- Gate tests compile at HEAD; RED is assertion/overflow only.

## Gate fixtures

Gate test helpers must set debugDefaultTargetPlatformOverride = TargetPlatform.iOS inside the pump helper + addTearDown clear; bounded pumps only (no pumpAndSettle on chat-mounted trees). Stub HermeticSdkClient must override missions/attention and voice to avoid real HTTP.

## Closeout (2027-01-02)

Branch 03-screens COMPLETE. 12 leaves + gate committed; ios suite 121/121; full flutter test 2398/2398; ios build ok. Integration repairs: c3a79fe87 (palette-law consts, iOS-only tasks auto-load).
