# stt wiring - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Make the speech-to-text settings real: sttProvider reads
  `stt.*` from client config; composer gains a mic button that starts and
  stops dictation and respects `stt.auto_send`.
- **Dependencies:** 02 (C2, C5)
- **Estimated Context:** 22K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Delete the dead-control finding S-1. `sttProvider` reads prefs from
`clientConfigProvider` (`enabled`, `engine`, `language`, `auto_send`). The
composer shows a mic control only when `enabled` is true. Recording inserts
the transcript into the composer; when `auto_send` is true it sends the message.

## Context

- `ui/flutter_ui/lib/providers/stt_provider.dart:23-91` - `SttNotifier`,
  `startRecording(language: ...)`, `sttProvider` currently with no callers
- `ui/flutter_ui/lib/services/stt_service.dart:16-80` - `SttService`
- `ui/flutter_ui/lib/features/chat/chat_input.dart:2271-2272` - tts chip
  pattern (watch provider, read notifier) to mirror for the mic button
- `ui/flutter_ui/lib/features/chat/chat_input.dart` - composer action row (find
  the send button and its 44x44 `_kSendSize` row)
- `ui/flutter_ui/lib/providers/client_config_provider.dart` - C2 store

## Verified Anchors

- `ui/flutter_ui/lib/providers/stt_provider.dart:39-57` - `startRecording`
- `ui/flutter_ui/lib/providers/stt_provider.dart:89-91` - provider construction
- `ui/flutter_ui/lib/features/chat/chat_input.dart:2271` - provider watch site
- `ui/flutter_ui/lib/features/chat/chat_input.dart:78-79` - send button size 44

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/providers/stt_provider.dart  (C5)
class SttPrefs { final bool enabled; final String engine; final String language; final bool autoSend; }
SttPrefs sttPrefsFrom(Map<String, dynamic> clientConfig);
```

### What This Leaf Consumes

- C2 `clientConfigProvider` (leaf 02), `sttProvider` existing states
  (`SttState.idle/recording/transcribing`), `chat` send path in
  `chat_input.dart`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Parse STT prefs | Modify `ui/flutter_ui/lib/providers/stt_provider.dart`: add `SttPrefs` + `sttPrefsFrom`; `sttProvider` reads `sttPrefsFrom(ref.read(clientConfigProvider).config)` | `flutter test test/features/settings/stt_wiring_test.dart` | `sttPrefsFrom` missing | defaults enabled false, engine whisper, language en, autoSend false; explicit values override |
| T2 | Mic button in composer | Modify `ui/flutter_ui/lib/features/chat/chat_input.dart`: render a mic control in the composer action row only when `stt.enabled`; tap starts recording with configured language; second tap stops and inserts transcript at cursor; auto_send sends | same test | no mic control | enabled false hides the button; enabled true shows it; transcript lands in the text controller; auto_send triggers the send path |
| T3 | Error path honesty | Same file: on STT error show a TransientStatusLine message, never swallow | same test | no error handling | error text appears in the composer status line |

Given `stt.enabled=true`, when the composer builds, then the mic control
renders. Given a finished transcription with `auto_send=false`, when recording
stops, then the composer text contains the transcript and nothing was sent.

## Self-Verification Checklist

- [ ] C5 exact; `sttPrefsFrom` has no side effects
- [ ] Mic control has Semantics label and a tooltip
- [ ] No new hex literals; lowercase text
- [ ] Gate tests for F5 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, stt tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] STT is no longer a dead control path
- [ ] Composer layout not broken at narrow widths
- [ ] No debug prints or TODOs
