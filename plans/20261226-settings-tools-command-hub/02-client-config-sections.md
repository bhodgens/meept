# client config sections - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Shared client config store plus the appearance, chat, speech,
  notifications, keybindings and connection sections.
- **Dependencies:** 01 (C1, C3); owns C2
- **Estimated Context:** 32K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

One client config store (`clientConfigProvider`) that loads
`GET /api/v1/config/client`, parses JSON5 via `parseClientConfig`, and writes
single keys with `PATCH /api/v1/config/client` merge patches. Build the client
settings sections on the hub from leaf 01: appearance, chat, speech,
notifications, keybindings and connection. Fix two review bugs at the same
time: S-2 (`rendering.time_display` is a String, never a bool) and the dead
STT persistence path (S-1: values are persisted; leaf 04 wires the consumer).
Remove the legacy `modifier key` control (S-3).

## Context

- `ui/flutter_ui/lib/features/settings/client_prefs_editor.dart:21-237` -
  current 9-row editor and its PATCH logic to reuse
- `ui/flutter_ui/lib/core/client_config_parse.dart:14-39` - JSON5 decode
- `ui/flutter_ui/lib/providers/rendering_prefs_provider.dart:68-106` - live
  rendering prefs; update it when a rendering key changes
- `ui/flutter_ui/lib/providers/providers.dart:1-16` - export the new provider
- `internal/tui/config.go:23-200` - client config schema (field names)

## Verified Anchors

- `ui/flutter_ui/lib/features/settings/client_prefs_editor.dart:62-66` -
  `time_display` bool toggle (the S-2 bug)
- `ui/flutter_ui/lib/features/settings/client_prefs_editor.dart:189-227` -
  `_saveField` PATCH + re-read + live provider sync
- `ui/flutter_ui/lib/providers/rendering_prefs_provider.dart:68-72` - reader
  expects `time_display` String `"local"`
- `ui/flutter_ui/lib/features/settings/settings_panel.dart:931-979` - legacy
  modifier dropdown to remove
- `internal/tui/config.go:67-176` - `rendering`, `chat`, `session`, `stt`,
  `tts`, `keybindings` field names

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/providers/client_config_provider.dart  (C2)
class ClientConfigState { bool loading; String? error; Map<String,dynamic> config; dynamic read(String dottedKey); }
class ClientConfigNotifier extends StateNotifier<ClientConfigState> { Future<void> load(); Future<void> setValue(String dottedKey, dynamic value); }
final clientConfigProvider = StateNotifierProvider<ClientConfigNotifier, ClientConfigState>((ref) => ...);

// lib/features/settings/settings_client_sections.dart
List<SettingsSection> clientSettingsSections(); // appearance, chat, speech, notifications, keybindings, connection
```

### What This Leaf Consumes

- C1 `SettingsSection/SettingTopic/SettingRowSpec`, C3 `SettingsRow/InfoTip`.
- `SdkApiClient.getClientConfig/setClientConfig`, `parseClientConfig`,
  `renderingPrefsProvider`, `verbosityProvider`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Client config store | Create `ui/flutter_ui/lib/providers/client_config_provider.dart`; export it in `lib/providers/providers.dart` | `flutter test test/features/settings/settings_client_sections_test.dart` | provider missing | load parses config; `read('rendering.markdown')` returns value; `setValue` PATCHes nested patch and re-reads |
| T2 | Appearance section | Create `ui/flutter_ui/lib/features/settings/settings_client_sections.dart`: palette select, markdown rendering topic (markdown, syntax highlighting, word wrap), chrome topic (show header, sidebar animation, sparklines, activity feed), timestamps select `daemon|local` | same test | section missing | appearance renders 4 topic headers; time_display PATCH value is the string `"local"`; toggle PATCH is a bool |
| T3 | Chat + connection sections | Same file: verbosity select (3), scroll speed number, auto-copy toggle, liveness timeout number, auto-resume toggle, default name text; connection: host text, port number, token secret, token status row; remove modifier control | same test | section missing | chat topic headers match mockup; connection has no modifier row |
| T4 | Speech, notifications, keybindings sections | Same file: stt (enabled, engine, language, auto-send), tts (enabled, engine, voice, interrupt, queue), notifications (do not disturb), keybindings (escape behaviour select, vim toggle, command mode key) | same test | section missing | stt engine dropdown PATCHes `{"stt":{"engine":"native"}}`; every choice control is DropdownButton; every bool is Switch |
| T5 | Wire into hub and live providers | Replace the old `ClientPrefsEditor` mount in `settings_panel.dart` with the hub sections; on rendering/verbosity keys update live providers as today | `flutter test test/features/settings` | old editor still rendered | hub shows client sections; toggling markdown updates `renderingPrefsProvider` immediately |

Given a stub client, when the user picks `local` for quota timestamps, then
the PATCH body is `{"rendering":{"time_display":"local"}}` and the stored
config carries a String. Given `stt.engine` change, then the PATCH body is
`{"stt":{"engine":"native"}}`.

## Self-Verification Checklist

- [ ] C2 signatures match the parent contract
- [ ] `time_display` is a choice, never a toggle; PATCH value is a String
- [ ] All booleans render Switch; all choices render DropdownButton
- [ ] No dotted key or JSON text rendered in these sections
- [ ] Every row has a non-empty `help` tooltip
- [ ] No modifier key control remains

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, settings tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Contracts exact; S-1/S-2/S-3 addressed
- [ ] No hex literals; lowercase; hyphens only
- [ ] Existing live-provider sync preserved
- [ ] Gate tests untouched and passing
