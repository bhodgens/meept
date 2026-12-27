# settings hub scaffold - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests already exist and must be made to
> pass; never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Build the settings hub shell: model, left section list, right
  topic-card pane, shared row + tooltip widgets, rail-aware routing.
- **Dependencies:** 00T
- **Estimated Context:** 30K
- **Budget:** wall 30m | tool calls 140 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver the layout skeleton and shared widgets from the mockup
`sketches/settings-tools/04-variation-c2-sections.html`: a left list of high
level settings sections, a right pane rendering one section as topic cards
with rows, shared `SettingsRow` and `InfoTip`, a sticky save bar driven by the
hub's dirty set, and a `/settings` route that keeps the rail shell mounted.

## Context

- `ui/flutter_ui/lib/core/router.dart:183-190` - `/settings` today renders
  `SettingsPanel` outside `_LayoutShell`
- `ui/flutter_ui/lib/features/settings/settings_panel.dart:49-613` - current
  page, dirty union, exit guard
- `ui/flutter_ui/lib/widgets/tool_panel_shell.dart:46-222` - shared panel chrome
- `ui/flutter_ui/lib/features/home/gui_shell.dart` - `_LayoutShell` shell
- `ui/flutter_ui/lib/theme/colors.dart` - `CyberpunkColors` role layer

## Verified Anchors

- `ui/flutter_ui/lib/core/router.dart:183-190` - `/settings` route builder
- `ui/flutter_ui/lib/features/home/gui_shell.dart:178-247` - shell grid
- `ui/flutter_ui/lib/theme/app_palette.dart:13-57` - palette roles
- `ui/flutter_ui/lib/features/settings/settings_panel.dart:544-568` -
  `_hasUnsavedConfigEdits` union (reuse the exit-guard idea)
- `ui/flutter_ui/lib/widgets/loading.dart:30-230` - LoadBar, InlineSpinner,
  LoadingOrContent, LoadingNote, TransientStatusLine

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/features/settings/settings_model.dart
enum SettingKind { toggle, choice, number, text, secret, status, action, file }
class SettingRowSpec { final String key, label, help; final String? hint; final SettingKind kind; final List<String> options; final String? initial; ... }
class SettingTopic { final String title, help; final List<SettingRowSpec> rows; ... }
class SettingsSection { final String id, label, help; final IconData icon; final List<SettingTopic> topics; final bool advanced; ... }

// lib/features/settings/settings_row.dart
class SettingsRow extends StatelessWidget { const SettingsRow({required this.label, required this.help, this.hint, required this.trailing, this.dirty = false}); }
class InfoTip extends StatelessWidget { const InfoTip({required this.message}); }

// lib/features/settings/settings_hub.dart
class SettingsHub extends ConsumerStatefulWidget { const SettingsHub({super.key, required this.sections, this.onDirtyChanged}); }
```

### What This Leaf Consumes

- C1, C3 (owned here), existing `CyberpunkColors`, `CyberpunkTypography`,
  `toolExitGuardProvider`, `_LayoutShell`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Section/topic/row model | Create `ui/flutter_ui/lib/features/settings/settings_model.dart` | `flutter test test/features/settings/settings_hub_test.dart` | model missing | types compile; const specs constructible |
| T2 | Shared row + InfoTip | Create `ui/flutter_ui/lib/features/settings/settings_row.dart` | `flutter test test/features/settings/settings_row_test.dart` | widgets missing | row renders label, hint, trailing; InfoTip shows message on hover and focus; Semantics label set |
| T3 | Hub scaffold | Create `ui/flutter_ui/lib/features/settings/settings_hub.dart` | `flutter test test/features/settings/settings_hub_test.dart` | hub missing | left list of 9 section labels; tapping a section swaps right pane; right pane renders topic cards; save bar appears when dirty > 0 |
| T4 | Route + shell retention | Modify `ui/flutter_ui/lib/core/router.dart:183-190` and `ui/flutter_ui/lib/features/settings/settings_panel.dart` to render the hub inside the shell layout wrapper; back/esc returns to prior location | `flutter test test/features/settings/settings_hub_test.dart` | route outside shell today | navigating to /settings keeps rail visible; back returns to previous route |
| T5 | Dirty tracking and exit guard | In `settings_hub.dart` collect row keys changed since last save; reuse `toolExitGuardProvider` to veto exit while dirty | `flutter test test/features/settings/settings_hub_test.dart` | dirty set missing | dirty count matches changed rows; exit guard asks once |

Given the mockup section data, when the hub builds, then the left list shows
only section labels and the right pane shows the selected section's topic
cards. Given a changed row, when the user leaves, then the discard dialog
appears.

## Self-Verification Checklist

- [ ] C1 and C3 match the parent contract exactly
- [ ] Left list renders only section labels; no dotted keys rendered
- [ ] InfoTip works on mouse hover and keyboard focus
- [ ] Rail visible on /settings; back returns to previous location
- [ ] Gate tests for F1/F2 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub` and hub/row tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Model, row, tooltip, hub match C1/C3 signatures
- [ ] No hex literals; lowercase labels; hyphens only
- [ ] Existing settings panel functionality not deleted yet (leaf 02/05 replace it)
- [ ] No debug prints or TODOs
