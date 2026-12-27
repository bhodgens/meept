# settings + tools command hub - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Dispatch implementation agents, review their work in-session, re-dispatch on
> gaps, track completion. Do NOT implement code yourself.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 9 leaves (00T + 01..08)
- **Scope:** Rebuild the Flutter GUI settings surface and tools surface as the
  command hub chosen by the owner on 2026-12-26 (variation C2), plus a new
  background image show/choose setting under the palette topic.

## Goal

Replace the single-scroll settings page and the flat tools popup with one
command hub: a persistent rail, a left list of high level sections (settings)
or grouped tools, and a right pane that renders the selected section as topic
cards with switches, dropdowns and text fields. Every control carries a
plain-words tooltip. Configuration syntax is hidden: no dotted keys, no JSON,
no patch preview in the structured settings. Raw JSON5 appears only under
`config files`, behind a collapsed `edit raw` disclosure.

The mockup is the layout and interaction spec:
`sketches/settings-tools/04-variation-c2-sections.html`. The FIELD CONTRACT
and section catalogue below override the mockup where the code differs.

## Architecture

- New settings hub lives in `ui/flutter_ui/lib/features/settings/`:
  `settings_model.dart` (section/topic/row data), `settings_hub.dart`
  (left list + right pane), `settings_row.dart` (shared row + tooltip),
  `settings_client_sections.dart` (client.json5 sections),
  `settings_daemon_sections.dart` (orchestrator, config files, users).
- Settings and tools routes stay mounted INSIDE the rail shell (fixes S-5 and
  T-2): `/settings` and `/tools/*` render a `ToolPanelShell`-styled pane inside
  `_LayoutShell` so the rail, footer and drawer stay visible. Back and esc
  return to the previous section route, not always `/`.
- Client config gets one shared store: `clientConfigProvider` in
  `lib/providers/client_config_provider.dart`. Every client setting reads and
  writes through it; `PATCH /api/v1/config/client` is the only writer.
- Tools directory is one registry consumed by the rail tools entry and the
  tools list. Settings is not in the tools list; search, branches and skills
  are added.
- Tool content panels keep `ToolPanelShell` and their existing RPC surfaces;
  only their header controls change where the review found violations.

## Interface Contracts

### C1: Settings section model

```dart
// lib/features/settings/settings_model.dart
enum SettingKind { toggle, choice, number, text, secret, status, action, file }
class SettingRowSpec {
  final String key;        // stable id; for client-config rows the dotted client key (hub auto-binds), NEVER rendered
  final String label;      // lowercase UI text
  final String help;       // tooltip text, plain words
  final String? hint;      // one-line hint under the label
  final SettingKind kind;
  final List<String> options; // choice only; <= 5 uses a dropdown (all choices use a dropdown)
  final String? initial;   // default display value
  final WidgetBuilder? trailingBuilder; // optional: replaces the default control (e.g. background picker dialog)
  final WidgetBuilder? rowBuilder;      // optional: replaces the whole row (e.g. config file card)
}
class SettingTopic { final String title; final String help; final List<SettingRowSpec> rows; }
class SettingsSection { final String id; final IconData icon; final String label; final String help; final List<SettingTopic> topics; final bool advanced; final WidgetBuilder? bodyBuilder; }
```
Hub binding rule (frozen): a row whose `key` contains a dot is read from
`clientConfigProvider.read(key)` when non-null (else `initial`) and any change
is written through `clientConfigProvider.notifier.setValue(key, typedValue)`
(bool for switch, String for choice/text, int for number). Rows whose key has
no dot are display-only unless they carry `trailingBuilder`/`rowBuilder`, which
own their own behaviour. A section with `bodyBuilder` renders that instead of
the topic cards (escape hatch for the orchestrator save bar and the config
file cards). Owner: `01-settings-hub-scaffold.md`. Consumers: 02, 03, 05.

### C2: Client config store

```dart
// lib/providers/client_config_provider.dart
class ClientConfigState {
  final bool loading; final String? error; final Map<String, dynamic> config;
  dynamic read(String dottedKey);
}
class ClientConfigNotifier extends StateNotifier<ClientConfigState> {
  Future<void> load();
  Future<void> setValue(String dottedKey, dynamic value); // PATCH then re-read
}
final clientConfigProvider = StateNotifierProvider<ClientConfigNotifier, ClientConfigState>((ref) => ...);
```
`setValue` builds a nested merge patch from the dotted key and calls
`SdkApiClient.setClientConfig`, then re-reads. `rendering.time_display` is
always a String `"daemon" | "local"`, never a bool. After a successful
re-read, `setValue` syncs the live providers for keys they mirror:
`rendering.markdown` / `rendering.word_wrap` / `rendering.time_display` /
`session.auto_resume` -> `renderingPrefsProvider`; `chat.verbosity` ->
`verbosityProvider`. Owner: `02-client-config-sections.md`. Consumers: 03, 04.

### C3: Shared settings widgets

```dart
// lib/features/settings/settings_row.dart
class SettingsRow extends StatelessWidget {
  const SettingsRow({super.key, required this.label, required this.help,
    this.hint, required this.trailing, this.dirty = false});
}
class InfoTip extends StatelessWidget {
  const InfoTip({super.key, required this.message}); // 16px 'i' badge, Tooltip + Semantics label
}
```
All controls are Material `Switch`, `DropdownButton`, or `TextField` inside
`SettingsRow`; `InfoTip` also wraps the control itself so hover and focus both
show the same plain-words text. Owner: `01-settings-hub-scaffold.md`.

### C4: Tools registry

```dart
// lib/features/home/tools_dropdown.dart
class ToolEntry {
  final String id, label, description, group; final IconData icon; final String route;
}
const List<ToolEntry> kToolEntries = [...]; // memory, search, reflection, prompts, calendar, changes, branches, skills, metrics, voice, kanban
```
`settings` is NOT in the list. `toolRoutePaths` stays for route resolution.
Owner: `05-tools-directory.md`.

### C5: STT prefs

```dart
// lib/providers/stt_provider.dart
class SttPrefs { final bool enabled; final String engine; final String language; final bool autoSend; }
SttPrefs sttPrefsFrom(Map<String, dynamic> clientConfig); // reads stt.*
```
`sttProvider` reads C2 on use; the composer mic button is shown only when
`stt.enabled`. Owner: `04-stt-wiring.md`.

### C6: Background prefs

```dart
// lib/providers/background_prefs_provider.dart
class BackgroundPrefs { final bool show; final String file; } // file '' = built-in gui-bg.png
final backgroundPrefsProvider = Provider<BackgroundPrefs>((ref) { ... }); // derived from clientConfigProvider

// lib/features/settings/background_picker.dart
const String kBackgroundsDirName = 'backgrounds'; // ~/.meept/backgrounds
Future<String?> pickBackgroundImage(BuildContext context, {String current});
```
Config keys in client.json5: `rendering.background_image` (bool, default true)
and `rendering.background_image_file` (string, default "", else a file name in
`~/.meept/backgrounds`). `BackgroundImage` watches C6: show=false renders only
its child; file="" paints the bundled asset; file set paints the local file on
native. Owner: `03-background-image.md`. Consumer: `02-client-config-sections.md`
(adds the rows to the palette topic).

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-settings-tools-tests.md | leaf (test gate) | none | 24K | A |
| 01 | 01-settings-hub-scaffold.md | leaf | 00T | 30K | B |
| 02 | 02-client-config-sections.md | leaf | 01 (C1, C2, C3) | 32K | C |
| 03 | 03-background-image.md | leaf | 02 (C1, C2, C3) | 28K | D |
| 04 | 04-stt-wiring.md | leaf | 02 (C2, C5) | 22K | D |
| 05 | 05-daemon-sections-files.md | leaf | 01, 02 | 28K | D |
| 06 | 06-tools-directory.md | leaf | none (C4) | 24K | B |
| 07 | 07-tool-panel-controls.md | leaf | 06 | 26K | D |
| 08 | 08-parity-and-pins.md | leaf | 01..07 | 14K | E |

Same-letter children are file-disjoint. Group D starts after B and C are
REVIEWED: 03 edits `settings_client_sections.dart` (created by 02) and adds
background rows; 04 edits `stt_provider.dart` and `chat_input.dart`; 05 edits
`settings_panel.dart` and a new daemon-sections file; 07 edits the four tool
panel files.

## Dispatch Protocol

For each concurrency group, in dependency order.

### Phase 0: Test Gate

Dispatch `00T-settings-tools-tests.md`: tests only, RED for missing
implementation. Orchestrator validates the tests against the Test Gate matrix
in-session, commits them, sets 00T TESTS_VALIDATED. Implementation leaves
dispatch only after that.

### Phase 1: Dispatch Concurrency Group B (01, 06)

`delegate_task` with one `tasks[]` entry per leaf. Goal: "Implement all tasks
from <leaf>". Context: leaf text, contracts C1/C3/C4, coding conventions,
inlined source anchors, and the rules: do NOT commit, do NOT git add, do NOT
re-read written files, write once. 06 is file-disjoint from 01 (tools files
only).

### Phase 2: Dispatch Concurrency Group C (02)

02 writes `client_config_provider.dart`, `settings_client_sections.dart`,
and replaces `client_prefs_editor.dart`. 01 must be REVIEWED first.

### Phase 3: Dispatch Concurrency Group D (03, 04, 05, 07)

03 adds the background image provider, chat control rows and Palette rows in
`settings_client_sections.dart`. 04 touches `stt_provider.dart` and
`chat_input.dart`. 05 writes `settings_daemon_sections.dart` and edits
`settings_panel.dart`. 07 touches `search_panel.dart`, `skill_panel.dart`,
`voice_page.dart`, `prompt_panel.dart`. All four are file-disjoint; 03 and 05
need 02 REVIEWED, 07 needs 06 REVIEWED.

### Phase 4: Dispatch Group E (08)

Parity manifest, docs regen and pinned-test updates after all others.

### Review and Commit Each Child

Review in-session (main model). Check the leaf spec, contracts, Review
Checklist; run `flutter analyze --no-pub` and the leaf's tests. Pass: commit
(leaf scope only), status REVIEWED. Gaps: re-dispatch with findings, max 3
cycles.

### Integration Review

After all leaves REVIEWED: run full `flutter test`, `flutter analyze --no-pub`,
`make docs-check` in the GUI worktree. Verify the mockup fidelity checklist
below. Then commit integration and set COMPLETE.

## Review Checklist

- [ ] All tasks from the leaf are implemented
- [ ] Contracts C1..C6 match exactly (names, signatures, file paths)
- [ ] No dotted config key, JSON5 snippet, or patch text renders in structured settings
- [ ] Every row has a tooltip (help text, >= 8 words, plain words)
- [ ] Switch for booleans; dropdown for every choice (<= 5 and > 5)
- [ ] Left list shows only section names for settings, grouped tools for tools
- [ ] settings and tools routes keep the rail shell; back returns to origin
- [ ] Background toggle hides every mount; selected image renders; defaults hold
- [ ] No new hex literals; AppPalette/CyberpunkColors roles only
- [ ] All UI text lowercase; hyphens not em-dashes
- [ ] Gate tests untouched; full suite green

## Coding Conventions

- Flutter 3.x / Dart 3, Riverpod (`StateNotifierProvider` pattern already used),
  go_router routes.
- Lowercase UI strings; hyphens not em-dashes.
- Theme: `CyberpunkColors` / `AppPalette` roles only; zero hex literals outside
  `lib/theme/`.
- Reuse `lib/widgets/loading.dart` for load and error states.
- Tests in `ui/flutter_ui/test/features/settings/` and `.../home/`, matching
  the existing stub-client pattern (`_StubConfigClient`).
- Run `dart format <touched files>` before reporting.

## Requirement Traceability

| Req | Source (owner words) | Plan element | Verified by |
|-----|----------------------|--------------|-------------|
| R1 | "03-variation-c-command-hub ... let's make a plan to implement a variation of this" | C1, 01, 02, 04 | settings hub widget tests + mockup checklist |
| R2 | "the plan should also cover tooltips" | C3, every row spec `help`, InfoTip | test: every row renders InfoTip with non-empty text |
| R3 | "where configuration syntax can be hidden, it should be" | no key/patch rendering; files behind `edit raw` | test: structured pane has no `rendering.` / `PATCH` text |
| R4 | "settings on the left should only be broken down into their high level items (appearance, chat, speech, orchestrator, etc.)" | left list = SettingsSection labels only | test: list item count == 9, labels only |
| R5 | "those sections should then have their children items on the right side with topic headers (eg. palette, markdown rendering ... under appearance)" | SettingsTopic cards under each section | test: appearance shows palette, markdown rendering, chrome, timestamps headers |
| R6 | "dropdowns and toggles when possible (5 or fewer options) and sectional layout ... cover as many of the settings as possible" | section catalogue in each leaf; choice -> dropdown, bool -> switch | widget tests per section; coverage table in 02/04 |
| R7 | "Create a mockup of this before proceeding" | mockup `sketches/settings-tools/04-variation-c2-sections.html` | exists and CDP-checked before dispatch |
| R8 | "pallet needs a checkbox for whether to show the background image (and potentially select one - we want that functionality if we don't have it already)" | C6, leaf 03 (rows in the palette topic, BackgroundPrefs, BackgroundImage honouring show/file, picker) | background_image_test.dart: show=false hides background, select disabled when off, choose reveals path row, PATCH bool/string keys |

## Test Gate

Test leaf: `00T-settings-tools-tests.md`, dispatched Phase 0, validated
in-session.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | left section list, topic cards | 01 | settings_hub_test.dart: renders 9 sections, each section topic headers, selection swaps pane | n/a (widget tests) | VALIDATED |
| F2 | shared row + tooltip | 01 | settings_row_test.dart: switch/select/text render, InfoTip text non-empty, tooltip message shown on hover | n/a | VALIDATED |
| F3 | client sections + persistence | 02 | settings_client_sections_test.dart: time_display writes "local"/"daemon" string, toggle PATCHes dotted key, stt engine dropdown | n/a | VALIDATED |
| F4 | background image setting | 03 | background_image_test.dart: prefs defaults/parse, show=false renders child only, palette rows, select disabled when off, choose reveals path row, custom file copy validation | n/a | VALIDATED |
| F5 | STT wiring | 04 | stt_provider_test.dart: prefs from config, mic visibility, auto-send | n/a | VALIDATED |
| F6 | daemon sections + files disclosure | 05 | settings_daemon_sections_test.dart: orchestrator topics, edit raw hidden until tapped, users status | n/a | VALIDATED |
| F7 | tools directory | 06 | tools_directory_test.dart: 11 entries, groups, no settings, search+branches+skills present, rail entry opens tools view | n/a | VALIDATED |
| F8 | tool panel controls | 07 | search_panel_test.dart scope dropdown, mode switch; skill_panel_test.dart boolean switch; voice_page_test.dart single picker; prompt_panel_test.dart detail uses ToolPanelShell | n/a | VALIDATED |
| F9 | parity + pins | 08 | existing pins updated | n/a | VALIDATED |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 25m | 120 | full | none |
| 01 | 30m | 140 | full | none |
| 02 | 25m | 110 | full | none |
| 03 | 25m | 110 | full | none |
| 04 | 20m | 90 | full | none |
| 05 | 25m | 100 | full | none |
| 06 | 20m | 90 | full | none |
| 07 | 20m | 80 | full | none |
| 08 | 15m | 60 | low - mechanical manifest and pin updates | `flutter test` (~5m) |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves. Children run under the no-progress
stall watchdog. Declare any full `flutter test` sweep as a gate exception in
dispatch context.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-settings-tools-tests | COMPLETE | 1 | committed f66d2d0c1 (RED verified) |
| 01-settings-hub-scaffold | COMPLETE | 1 | committed 9a5cc13ba; gate F1/F2 green |
| 02-client-config-sections | COMPLETE | 1 | committed c7ee1ce70; gate F3 green |
| 03-background-image | COMPLETE | 1 | committed 5d93faa5b; gate F4 green |
| 04-stt-wiring | COMPLETE | 1 | committed 401bc4d4a; gate F5 green |
| 05-daemon-sections-files | COMPLETE | 1 | committed 7bfb592f2; gate F6 green |
| 06-tools-directory | COMPLETE | 1 | committed 9a5cc13ba; gate F7 green |
| 07-tool-panel-controls | COMPLETE | 1 | committed 441958547; gate F8 green |
| 08-parity-and-pins | COMPLETE | 1 | leaf 08 commit (manifest deviations, flutter_gui.md, llms-readme regen); full suite 1310 green, analyze 0 errors, docs-check green |

## Integration Test Plan

```
cd ui/flutter_ui
flutter analyze --no-pub
flutter test test/features/settings test/features/home test/features/search test/features/skills test/features/voice test/features/prompts
flutter test            # full suite, gate exception in dispatch context
```
Expected: analyze clean; all listed tests pass; full suite no new failures.

Mockup fidelity checklist (manual, in-session, against
`sketches/settings-tools/04-variation-c2-sections.html`):
- left column width about 272px; 9 section rows with icon, name, count
- right pane: section title + one-line description, topic cards with mono
  topic header and description, info badge per topic and per row
- rows: label + hint left, control right; switch / dropdown / number / text
- palette topic shows: palette, show background image (switch), background
  image (select), image path (text, only when choose image file... selected)
- background image select is dimmed/disabled while show background image is off
- save bar appears only when a section has unsaved edits
- config files rows show a file card with `edit raw`; raw textarea collapsed
- tools: grouped list (recall / work / observe / board), 11 entries, no
  settings row; right pane has title, description, refresh, section tabs

## Open Questions

- Q1: Should the tools list replace the rail tools menu entirely (one click
  opens the tools view) or keep a small popup for quick switch? Plan default:
  rail tools opens the tools view in the hub, menu removed. Owner may override.
- Q2: The speech-to-text feature had no composer control before this tree.
  Leaf 04 adds a mic button to the composer so the section is wired. If the
  owner prefers to hide the speech section instead, drop leaf 04 and keep the
  two TTS rows only.
- Q3: Background image selection uses a path dialog on native and cards the
  file into `~/.meept/backgrounds` (no file-picker package added). Owner may
  prefer a native OS picker package; default is the path dialog to avoid a new
  dependency.

## Notes

- Review findings referenced: S-1..S-10, T-1..T-8, X-1 in
  `.scratch/settings-tools-review-2026-12-26.md`.
- Mockup variation C (earlier) is superseded by C2 for layout:
  `sketches/settings-tools/04-variation-c2-sections.html`.
- Background image today: one asset `assets/images/gui-bg.png`, no show/choose
  setting exists. Leaf 03 adds `rendering.background_image` (bool) and
  `rendering.background_image_file` (string) to client.json5; both are unknown
  to the Go ClientConfig struct and preserved by merge-patch (verified: no
  background fields in `internal/tui/config.go`).
- Do not add daemon endpoints for settings in this tree; client settings use
  the existing PATCH endpoint. Daemon settings are limited to orchestrator
  (existing PUT) and raw file editors (existing endpoints).
- Wave-B erratum (2026-12-27): leaf 01 ships SettingsHub with optional
  readValue/writeValue binder callbacks and no C2 import (C2 lands in leaf 02).
  Leaf 02 MUST default-bind those callbacks to clientConfigProvider inside
  SettingsHub so `SettingsHub(sections: clientSettingsSections())` reads and
  writes client.json5 with no extra params (F3 gate test).
- Wave-D erratum (2026-12-27): leaf 05 does NOT delete the legacy
  `settings_panel.dart` or the old editor files/tests (their 40+ unit tests pin
  reconcile logic that still has value); the old SettingsPanel is simply left
  unmounted. Cleanup/deletion of legacy files is a separate owner decision and
  out of this tree.
