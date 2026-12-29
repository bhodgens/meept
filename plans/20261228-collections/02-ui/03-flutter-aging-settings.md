# Flutter Session-Aging Settings Card - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The UI test gate ALREADY EXISTS
> and is committed (`ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart`): make it pass
> GREEN. Implement ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate test - report a
> suspected-wrong gate test to the orchestrator instead. Do NOT commit. Do NOT run git add. Do NOT
> use read_file on existing source files - explore with search_files or terminal cat. After writing
> a file, do NOT read it back; write once and stop. Report what you built, files touched,
> deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contract C5 for Flutter settings: a `session aging` settings section + card wiring the `[session.aging]` knobs (C2) through the existing daemon-config surface (GET/POST `/api/v1/config/main`, see C5 NOTE), and update `docs/workflows/flutter_gui.md` (both the new settings card section and the sessions collections-lane section + the stale session-list path).
- **Dependencies:** UI gate `00T-ui-tests.md` validated
- **Estimated Context:** 70K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Give the Flutter settings hub a `session aging` section that reads and writes the global aging knobs
(`keep_hot_days`, `never_archive_hot`, `roll_together`, `grace_days`, `cold_grace_days`,
`interval_hours`, `prune_instead_of_archive`) with lowercase labels, and document both Flutter
surfaces in `docs/workflows/flutter_gui.md`.

## Context

- Settings hub: `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:26`
  `daemonSettingsSections()` returns `List<SettingsSection>` (`orchestrator`, `files`, `users` are the
  daemon sections; add `session aging`). Section/row models in
  `ui/flutter_ui/lib/features/settings/settings_model.dart` (`SettingRowSpec` `:17`, `SettingTopic`
  `:72`, `SettingsSection` `:90`; `SettingKind` enum `:8`). The hub renders `bodyBuilder` sections as
  a whole pane (`settings_hub.dart:82`, orchestrator body at `settings_daemon_sections.dart:362` is
  the worked pattern for a load/save body with its own save bar).
- Config HTTP (the existing daemon-config surface): `sdk_client.dart:2394` `getMainConfig()` returns a
  `MainConfigFile {path, content, writable}`; `:2422` `saveMainConfig(String content)` POSTs
  `{content}` to `/api/v1/config/main` (daemon validates JSON5, loopback-only). JSON5 parsing helper:
  `ui/flutter_ui/lib/features/settings/json5_ish.dart` re-exports `decodeJson5Object`
  (`ui/flutter_ui/lib/core/json5_ish.dart`).
- Keys: `session.aging.keep_hot_days`, `session.aging.never_archive_hot`, `session.aging.roll_together`,
  `session.aging.prune_instead_of_archive`, `session.aging.grace_days`, `session.aging.cold_grace_days`,
  `session.aging.interval_hours` (C2 defaults: keep_hot_days 90, never_archive_hot true,
  roll_together true, prune_instead_of_archive false, grace_days 45, cold_grace_days 365,
  interval_hours 24).
- Docs: `docs/workflows/flutter_gui.md:116` "Settings command hub" (add the session aging card
  subsection after `:126` Background image); `:185` "Session origin filter + group modes" (add a
  collections-lane section after it); `:187` cites the nonexistent
  `ui/flutter_ui/lib/features/sessions/sessions_list.dart` - correct it to
  `ui/flutter_ui/lib/features/home/widgets/session_column.dart`. You are the ONLY writer of this doc
  in the branch (leaf 02 writes no docs).
- File ownership: you own `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart`, new
  `ui/flutter_ui/lib/features/settings/session_aging_card.dart`, `docs/workflows/flutter_gui.md`. Do
  NOT touch other settings files, `sdk_client.dart`, session-column files, `internal/**`, `e2e/**`,
  or tests.

## Verified Anchors

- ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:26 `daemonSettingsSections`; :362 `_OrchestratorBody`.
- ui/flutter_ui/lib/features/settings/settings_model.dart:8,17,72,90.
- ui/flutter_ui/lib/features/settings/settings_hub.dart:82 `SettingsHub`.
- ui/flutter_ui/lib/services/sdk_client.dart:2394 `getMainConfig` (`MainConfigFile.path/content/writable`), :2422 `saveMainConfig`.
- ui/flutter_ui/lib/features/settings/json5_ish.dart:5 `decodeJson5Object`; ui/flutter_ui/lib/core/json5_ish.dart.
- ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart (gate test - read with terminal cat to match keys/labels).
- master C5 pinned settings keys (`session-aging-card`, `session-aging-never-archive-hot`,
  `session-aging-keep-hot-days`, `session-aging-roll-together`, `session-aging-grace-days`,
  `session-aging-cold-grace-days`, `session-aging-interval-hours`,
  `session-aging-prune-instead-of-archive`, `session-aging-save`).
- docs/workflows/flutter_gui.md:116,126,185,187.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `session aging` `SettingsSection` in `daemonSettingsSections()` with a `session_aging_card.dart`
  body widget building the 8 pinned controls, loading from `getMainConfig()` and saving through
  `saveMainConfig(content)`.
- Updated `docs/workflows/flutter_gui.md`.

### What This Leaf Consumes

- C5 UI contract (master) - settings card controls, labels, pinned keys, save path; C5 NOTE (config
  surface = GET/POST `/api/v1/config/main`).
- C2 Aging config - the 7 key names and defaults.
- C6 Tests - `ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Register the `session aging` section + card rendering the 8 pinned controls from main config | Modify: `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart`; Create: `ui/flutter_ui/lib/features/settings/session_aging_card.dart` | `cd ui/flutter_ui && flutter test test/e2e/gui_session_aging_settings_test.dart` | gate compile-RED: section/card/keys missing | section listed; card renders keys with lowercase labels; values parsed from `session.aging` block with C2 defaults; `session-aging-keep-hot-days` disabled while `session-aging-never-archive-hot` is on | Given config content carrying `session.aging`; When the `session aging` section opens; Then the 8 controls render with current values and labels lowercase |
| T2 | Save path: edit -> compose JSON5 -> POST /api/v1/config/main preserving unrelated keys | Modify: `ui/flutter_ui/lib/features/settings/session_aging_card.dart` (and section registration if the hub needs a save bar hook) | `cd ui/flutter_ui && flutter test test/e2e/gui_session_aging_settings_test.dart` | gate fails: save not posted / keys dropped | `session-aging-save` POSTs content whose `session.aging` block holds the edited ints/bools, an unrelated top-level key (`llm`) is preserved, validation rejects negative ints with a visible error | Given an edit to keep hot days 60 and never-archive off; When save tapped; Then `saveMainConfig` received JSON5 with `session.aging.keep_hot_days == 60`, `never_archive_hot == false`, `llm` unchanged |
| T3 | Document the settings card + collections lane; fix the stale session-list path | Modify: `docs/workflows/flutter_gui.md` (`:116-131`, `:185-188`) | `grep -n "session aging\|collections lane\|session_column.dart\|keep_hot_days" docs/workflows/flutter_gui.md` | doc lacks sections / stale path remains | both sections present lowercase, stale path corrected | Given the doc; When read; Then the `session aging` card controls, the sessions collections lane (lane switch, derived state, policy row, dialog, chips) and the corrected `session_column.dart` path are documented |

**Behaviour rules (T1/T2):**
- Controls and labels (lowercase, exact intent):
  - `session-aging-never-archive-hot` - switch - `keep collection members hot`
  - `session-aging-keep-hot-days` - number field - `keep hot period` / hint `days after last activity`;
    disabled while never-archive-hot is on
  - `session-aging-roll-together` - switch - `roll collection sessions together`
  - `session-aging-grace-days` - number field - `archived grace` / hint `days after last activity`
  - `session-aging-cold-grace-days` - number field - `cold grace` / hint `days after last activity`
  - `session-aging-interval-hours` - number field - `check interval` / hint `hours`
  - `session-aging-prune-instead-of-archive` - switch - `prune instead of archive`
  - `session-aging-save` - save button (`save`)
- Read: `getMainConfig()` -> `content` -> `decodeJson5Object`; absent `session.aging` uses C2
  defaults (90, true, true, false, 45, 365, 24). Note `never_archive_hot` / `roll_together` are
  written as explicit booleans (true/false), never omitted.
- Write: decode the current content map, set the `session.aging` keys (preserving every other key
  and the block's other keys such as `enabled`, `archive_dir`, `search_archives`, `auto_thaw`),
  re-encode as JSON5-valid JSON text, `saveMainConfig(newContent)`. The existing config-file raw
  editor stays for comment-preserving edits; record this re-encode behavior in the doc section.
- Validation: integers must be >= 0 (and `grace_days < cold_grace_days` when both known - surface
  the daemon's/validator's message, do not silently save an invalid pair).
- Section registration: either a `bodyBuilder` section (own load/save bar like `_OrchestratorBody`)
  or `topics` rows with `SettingKind`s - follow whichever the gate test drives; pinned keys must be
  present on the controls either way.

## Self-Verification Checklist

- [ ] Gate test `gui_session_aging_settings_test.dart` GREEN; gate file untouched
- [ ] `cd ui/flutter_ui && flutter analyze lib/features/settings` clean (or no new issues)
- [ ] `make fmt-gui` run; `flutter test test/e2e/gui_session_aging_settings_test.dart` green
- [ ] C5 labels/keys exact; C2 keys + defaults exact; unrelated config keys preserved
- [ ] `docs/workflows/flutter_gui.md` updated (both surfaces + corrected path); no other leaf's files touched
- [ ] No debug artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale (incl. the JSON5 re-encode behavior)
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] `session aging` section in `daemonSettingsSections()`; card keys + labels match C5
- [ ] Keep-hot-days disabled state follows never-archive-hot
- [ ] Save preserves unrelated top-level + sibling aging keys; validation surfaced
- [ ] C5 NOTE honored: uses GET/POST `/api/v1/config/main` (no nonexistent config RPC)
- [ ] `docs/workflows/flutter_gui.md` covers the settings card AND the collections lane; stale path fixed
- [ ] Gate test untouched; no sibling-owned files modified; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- The doc section for the collections lane must describe leaf 02's surface from C5 (lane switch
  labels, `hot · never archived`, policy row, `+` dialog, chips) - leaf 02 writes no docs.
- `MainConfigFile.content` may carry comments; `decodeJson5Object` tolerates them, the re-encode
  drops them - the doc's "config files" raw editor remains the comment-preserving path (say so in the
  new section).
