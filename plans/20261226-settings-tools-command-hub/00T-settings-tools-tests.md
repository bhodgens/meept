# settings + tools command hub - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this test-gate
> leaf. Write tests ONLY, no implementation. Tests must fail RED for
> missing-implementation reasons. Do NOT commit, do NOT run git add. Do NOT
> touch lib/ code. Report test file paths and the RED output.

## Meta

- **Parent:** ../master.md
- **Scope:** Widget tests pinning the command hub surfaces and control rules.
- **Dependencies:** none
- **Estimated Context:** 22K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin every behaviour in the master Test Gate matrix F1..F8 as widget tests in
`ui/flutter_ui/test/features/settings/` and `.../home/`, using the existing
stub-client pattern (`test/features/settings/client_prefs_editor_test.dart`
shows `_StubConfigClient` overriding `getClientConfig` / `setClientConfig`).

## Context

- `ui/flutter_ui/lib/features/settings/settings_panel.dart` - current page
- `ui/flutter_ui/lib/features/settings/client_prefs_editor.dart` - current prefs
- `ui/flutter_ui/lib/features/home/tools_dropdown.dart` - tool routes/names
- `ui/flutter_ui/lib/features/home/gui_shell.dart:675-704` - tools popup
- `ui/flutter_ui/lib/providers/stt_provider.dart` - STT state
- `ui/flutter_ui/lib/features/search/search_panel.dart:203-279` - scope chips
- `ui/flutter_ui/lib/features/skills/skill_panel.dart:674-711` - boolean box
- `ui/flutter_ui/lib/features/voice/voice_page.dart:719-777` - start row
- `ui/flutter_ui/lib/features/prompts/prompt_panel.dart:529-547` - detail page

## Verified Anchors

- `ui/flutter_ui/test/features/settings/client_prefs_editor_test.dart:9-58` -
  `_StubConfigClient` pattern - copy this stub for PATCH assertions
- `ui/flutter_ui/lib/models/api_models.dart:1316` - `SearchScope` has 6 values
- `ui/flutter_ui/lib/features/home/tools_dropdown.dart:37-65` - current
  `knownTools` (9) + `routeOnlyTools` (1)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Section list and topic-card tests (F1) | Create: `ui/flutter_ui/test/features/settings/settings_hub_test.dart` | `flutter test test/features/settings/settings_hub_test.dart` | SettingsHub type missing | 9 section rows, labels only; appearance shows topic headers palette / markdown rendering / chrome / timestamps; tapping chat swaps pane |
| T2 | Shared row and tooltip tests (F2) | Create: `ui/flutter_ui/test/features/settings/settings_row_test.dart` | `flutter test test/features/settings/settings_row_test.dart` | SettingsRow / InfoTip missing | switch/select/text render; every row has InfoTip with text length >= 8; tooltip text visible on hover (`tester.createGesture` + pump) |
| T3 | Client sections and persistence tests (F3) | Create: `ui/flutter_ui/test/features/settings/settings_client_sections_test.dart` | `flutter test test/features/settings/settings_client_sections_test.dart` | clientConfigProvider missing | time_display dropdown sends PATCH with string `"local"`; toggling markdown sends `{"rendering":{"markdown":false}}`; stt engine dropdown sends `{"stt":{"engine":"native"}}` |
| T4 | Background image tests (F4) | Create: `ui/flutter_ui/test/features/settings/background_image_test.dart` | `flutter test test/features/settings/background_image_test.dart` | backgroundPrefsProvider / background rows missing | prefs default show=true file=''; BackgroundImage returns child only when show=false; palette topic shows show background image switch + background image select; select disabled while show off; choosing choose image file... reveals image path row; PATCH carries bool for `rendering.background_image` and string for `rendering.background_image_file`; custom file copy rejects non png/jpg/webp |
| T5 | STT wiring tests (F5) | Create: `ui/flutter_ui/test/features/settings/stt_wiring_test.dart` | `flutter test test/features/settings/stt_wiring_test.dart` | sttPrefsFrom missing | prefs parse from map; mic button hidden when enabled false, visible when true |
| T6 | Daemon sections and files tests (F6) | Create: `ui/flutter_ui/test/features/settings/settings_daemon_sections_test.dart` | `flutter test test/features/settings/settings_daemon_sections_test.dart` | orchestrator section widget missing | orchestrator shows topic headers planner limits / handoff / thresholds; config files shows 4 file cards and NO textarea until `edit raw` tapped; structured settings contain no `rendering.` or `PATCH` text |
| T7 | Tools directory tests (F7) | Create: `ui/flutter_ui/test/features/home/tools_directory_test.dart` | `flutter test test/features/home/tools_directory_test.dart` | kToolEntries missing | 11 entries; groups recall/work/observe/board; no settings; search, branches, skills present |
| T8 | Tool panel control tests (F8) | Modify/Create: `ui/flutter_ui/test/features/search/search_panel_test.dart` (scope dropdown, mode switch), `ui/flutter_ui/test/features/skills/skill_panel_test.dart` (boolean field renders Switch), `ui/flutter_ui/test/features/voice/voice_page_test.dart` (single employee picker, manual id reveals text field), `ui/flutter_ui/test/features/prompts/prompt_panel_test.dart` (detail rendered inside ToolPanelShell) | `flutter test test/features/search test/features/skills test/features/voice test/features/prompts` | chips/box/Scaffold present today | all four tests fail RED today and pass after leaf 07 |

Given a stub client returning a JSON5 client config, when a control changes,
then the PATCH payload uses the dotted-key merge shape and the exact value
type written. Given the settings hub, when a section row is tapped, then only
that section's topics render.

## Interface Contracts (From Parent)

- C1 `SettingsSection`, `SettingTopic`, `SettingRowSpec`, `SettingKind`
- C2 `clientConfigProvider`, `ClientConfigState.read/setValue`
- C3 `SettingsRow`, `InfoTip`
- C4 `kToolEntries`
- C5 `SttPrefs`, `sttPrefsFrom`
- C6 `BackgroundPrefs`, `backgroundPrefsProvider`, `pickBackgroundImage`

## Self-Verification Checklist

- [ ] All 8 test tasks exist and compile independently where they target existing code
- [ ] Each new test fails RED for a missing-symbol or wrong-behaviour reason (record the output)
- [ ] No lib/ file changed
- [ ] Tests use `_StubConfigClient` style stubs, no network

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified test path
2. **Verify command + output:** last 20 lines per file
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Matrix F1..F8 all covered by a named test
- [ ] No test asserts implementation details that the plan does not freeze
- [ ] No lib/ changes; no skipped tests
- [ ] Tests are deterministic (no wall-clock, no real network)
