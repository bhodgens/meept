# GUI Voice Badge - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The
> gate test `ui/flutter_ui/test/features/agents/voice_badge_test.dart`
> is committed (TESTS_VALIDATED). Make it GREEN. Dart-only; model wiring
> to a PINNED contract (C3). Do NOT commit. Do NOT run `git add`. Report
> results; the orchestrator commits.

## Meta

- **Role:** Leaf
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** Flutter agents tab shows voice identity: `VoiceLeg` model +
  `Agent.voiceLegs` decode (C1 wire keys), mic badge with tooltip, and a
  `voice:` segment on the C1 roster line (C3).
- **Dependencies:** 00T-dart gate; C1 wire shape (pinned — no wait on 01)
- **Estimated context:** 55K
- **Budget:** wall 25m | tool calls 90 | thinking low
- **Budget exceptions:** `dart run build_runner build` (~5m, declared
  sweep); `flutter test test/features/agents/` only (never the full
  suite).

## Goal

Voice-bound employees get a mic badge + roster-line text on their card;
voice-less cards render unchanged (R5).

## Context

- Model: `ui/flutter_ui/lib/models/api_models.dart` — the freezed
  `Agent` class (M11 keys use `@JsonKey(name: 'executor_agent')`;
  follow that). Generated files: `api_models.freezed.dart`,
  `api_models.g.dart` (regenerate via build_runner, never hand-edit).
- Card: `ui/flutter_ui/lib/features/agents/agents_tab.dart` —
  `_buildAgentCard` (:463 current), C1 roster line (:595-599), compact
  card layout (childAspectRatio 3.6 — the badge must ride the EXISTING
  trailing row, no new wrapping row; overflow at the 900x600 floor is
  the known widget-test trap).
- Provider: `ui/flutter_ui/lib/providers/agent_provider.dart` decodes
  raw roster maps via `Agent.fromJson` — no provider change needed once
  the model carries the key (verify with a grep).
- Harness: `test/features/agents/voice_badge_test.dart` (gate, committed)
  + `supervisor_mount_test.dart` for bootstrap comparison.

## Verified Anchors

- `agents_tab.dart` card build chain and status-chip block (~:474-500)
- `api_models.dart` Agent freezed block
- Gate test file (green target — its exact assertions win)
Re-verify before editing.

## Interface Contracts (From Parent)

C3 frozen shape:

```dart
// api_models.dart:
@JsonSerializable()  // via freezed, matching Agent's setup
class VoiceLeg { final String leg;            // default ''
  @JsonKey(name: 'tts_voice') final String ttsVoice; // default ''
  final bool? haru; }                          // null = inherit
// Agent gains:
@JsonKey(name: 'voice_legs') final List<VoiceLeg> voiceLegs; // default const []
// Card badge: Icon(Icons.mic, size 14) in the trailing row when
//   voiceLegs.isNotEmpty; Tooltip message EXACTLY
//   'voice: <tts_voice>·<leg> (+haru)'  // SHARED C2 format; '(+haru)'
//   only when haru==true; multi-leg tokens ', ' joined
// Roster line (the 'type: ...' text, :595): append segment
//   'voice: <tts_voice>·<leg>' per leg, ', ' joined, same TextStyle.
// Voice-less rows: zero visual difference.
```

### What This Leaf Exposes

- Decoded `Agent.voiceLegs` (consumers: 05 docs; future voice-page use).

### What This Leaf Consumes

- Gate test assertions (authoritative strings).
- C1 wire keys via the roster payload (client already fetches roster).

## Tasks

### T1: model

1. Add `VoiceLeg` freezed class + `voiceLegs` field to `Agent` (default
   `const []`).
2. `cd ui/flutter_ui && dart run build_runner build --delete-conflicting-outputs`.
3. `dart format lib/models/api_models.dart`.

### T2: card render

1. Mic badge in the trailing row (Tooltip per C3), gated on
   `voiceLegs.isNotEmpty`.
2. Roster-line voice segment per C3.
3. Check overflow: run `flutter test test/features/agents/
   voice_badge_test.dart` — the 900x600 floor must report no
   RenderFlex overflow (trap documented in the parity reference).

### T3: green + neighbors

1. `flutter test test/features/agents/ -j 1` (gate + quota/supervisor
   neighbors).
2. `flutter analyze` — zero NEW issues (baseline warnings allowed).

## Self-Verification Checklist

- [ ] Gate test green, unedited (or dated delta).
- [ ] Generated files changed ONLY via build_runner (diff check).
- [ ] Voice-less agent cards visually unchanged (widget test asserts no
      'voice:' text).
- [ ] Tooltip string byte-exact incl. '(+haru)' spacing.
- [ ] No overflow errors in test output.

## Completion Report Format

```
FILES: <paths incl. generated>
TESTS: commands + counts
ANALYZE: new-issue count (must be 0)
DELTAS / DISCOVERED ISSUES: evidence
```

## Review Checklist (For Review Agent)

- [ ] haru null vs false rendering: tooltip shows '(+haru)' ONLY on true.
- [ ] Multi-leg rows: badge appears once; roster line lists every leg.
- [ ] No hand-edits in .freezed/.g files.
- [ ] agent_provider untouched (decode rides fromJson).

## Notes

- Do NOT extend the voice page (`features/voice/voice_page.dart`) —
  verified already lists employees; out of scope.
- If the trailing row has no space for the icon at width 290, shrink
  badge placement into the existing status-chip row instead — keep the
  tooltip string identical (the gate test finds by tooltip, not by
  position).
