# daemon sections and config files - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Orchestrator section with topic groups, config files section with
  collapsed raw editors, users status section. Remove the flat editor blocks.
- **Dependencies:** 01, 02
- **Estimated Context:** 28K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Move the daemon-side settings into the hub's section/topic model: orchestrator
fields grouped into planner limits, handoff, thresholds (with unit hints and
tooltips); config files as four file cards whose raw editor is collapsed
behind an `edit raw` disclosure (syntax hidden by default, S-6); users as a
status section (S-10). Delete the old stacked editors from the page.

## Context

- `ui/flutter_ui/lib/features/settings/orchestrator_config_editor.dart:26-282`
  - 10 fields, flat column; GET/PUT `/api/v1/config/orchestrator`
- `ui/flutter_ui/lib/features/settings/main_config_editor.dart:36-191` - raw
  meept.json5 editor with reconcile and error handling
- `ui/flutter_ui/lib/features/settings/users_panel.dart:75-187` - status only
- `ui/flutter_ui/lib/features/settings/settings_panel.dart:385-450, 615-691` -
  old chip bar and generic raw editor

## Verified Anchors

- `ui/flutter_ui/lib/features/settings/orchestrator_config_editor.dart:26-53` -
  `_orchestratorFields`
- `ui/flutter_ui/lib/features/settings/orchestrator_config_editor.dart:157-177` -
  payload builder (keep type strictness)
- `ui/flutter_ui/lib/features/settings/main_config_editor.dart:130-191` - save
  reconcile path (keep intact)
- `ui/flutter_ui/lib/services/sdk_client.dart` - `getOrchestratorConfig`,
  `saveOrchestratorConfig`, `getMainConfig`, `saveMainConfig`,
  `getClientConfig/getModelsConfig/getMenubarConfig` and their save calls

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/features/settings/settings_daemon_sections.dart
List<SettingsSection> daemonSettingsSections(); // orchestrator, files, users
```

### What This Leaf Consumes

- C1/C3, existing SDK config methods. No daemon API changes.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Orchestrator section | Create `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart`: three topics (planner limits, handoff, thresholds), 10 rows with hints and tooltips; save button appears when dirty; invalid number blocks save with an inline error | `flutter test test/features/settings/settings_daemon_sections_test.dart` | section missing | topic headers match mockup; PUT sends typed block; invalid input shows inline error |
| T2 | Config files section | Same file: four file rows (client, models, menubar, meept); each row expands to a raw editor only after `edit raw`; meept.json5 keeps the reconcile/loopback error path | same test | section missing | no textarea in tree until `edit raw` tapped; after tap the editor renders; save error text still shown verbatim |
| T3 | Users section | Same file: read-only multi-user status row with hint and tooltip; no polling change | same test | section missing | status row renders on/off/unknown with the existing wording |
| T4 | Remove old stacked editors | Modify `ui/flutter_ui/lib/features/settings/settings_panel.dart`: delete the old orchestrator/users/chip-bar/generic-editor blocks and the legacy main-config chip wiring; keep exit-guard behavior through the hub only | `flutter test test/features/settings` | old blocks remain | settings page renders hub sections only; exit guard still asks when dirty |

Given `orchestrator.max_phases` edited to a valid number, when save is
pressed, then the PUT body contains the full typed block. Given the files
section, when first rendered, then no `TextField` with raw JSON5 exists in the
tree; tapping `edit raw` reveals it.

> **Deviation (recorded 2026-12-27, bughunt0927 scope-H H-08):** T4 was never
> executed, so this leaf is COMPLETE on T1-T3 only. `settings_panel.dart` still
> builds the old stacked editors (`OrchestratorConfigEditor` at :421,
> `UsersPanel` at :425, `MainConfigEditor` at :656), and nothing in
> `ui/flutter_ui/lib` mounts `SettingsPanel` — `/settings` renders
> `SettingsPage` -> `settings_hub.dart`, so the legacy blocks are dead UI
> reachable only from tests (`test/features/home/tools_menu_test.dart:168` and
> `test/features/settings/main_config_editor_test.dart`). The user-facing
> surface is correct: `docs/workflows/flutter_gui.md` already says the legacy
> panel "stays in the tree but is unmounted". Do not read T4 as delivered;
> deleting the blocks (and the stale `core/router.dart:52` comment naming
> SettingsPanel) is an open cleanup.

## Self-Verification Checklist

- [ ] Orchestrator payload typing preserved (int vs double vs bool)
- [ ] Raw editor hidden until disclosure tapped; error texts preserved
- [ ] No dotted keys or JSON rendered outside the raw editors
- [ ] Every row has a tooltip; hints carry units for thresholds (0..1)
- [ ] Gate tests for F6 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, settings tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Contracts exact; old dead code removed cleanly
- [ ] Loopback/read-only/meept.json5 reconcile behavior not regressed
- [ ] No hex literals; lowercase; hyphens only
