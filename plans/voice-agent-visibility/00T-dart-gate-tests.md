# Dart Gate Tests (GUI voice model + badge) - Test-Gate Leaf

> **DISPATCH INSTRUCTION:** You are the test implementer for this leaf.
> Write tests ONLY — no implementation code, no model changes. The
> symbols referenced (`VoiceLeg`, `Agent.voiceLegs`) do not exist yet:
> the new test file must fail RED (compile error is the expected gate
> shape). Pin exact wire keys from contract C1/C3 in the master.
> Do NOT commit. Do NOT run `git add`. Report results; the orchestrator
> commits.

## Meta

- **Role:** Leaf (test gate, Dart half)
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** RED widget/JSON tests for C3 (GUI voice_legs decode + mic
  badge + roster-line voice segment) on the Flutter agents tab.
- **Dependencies:** none (runs first; gates 03)
- **Estimated context:** 40K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** `flutter test <one file>` (~2m) allowed; do NOT
  run the whole suite.

## Goal

Freeze in executable form what 03-gui must ship: the decode shape, the
badge presence rule, and the byte-identity rule for voice-less rows.

## Context

- Agent model: `ui/flutter_ui/lib/models/api_models.dart` (freezed
  `Agent`, `@JsonKey(name: 'executor_agent')` precedent for M11 keys).
- Tab: `ui/flutter_ui/lib/features/agents/agents_tab.dart`
  (`_buildAgentCard` :463; the C1 roster line renders 'type: ...' at
  :595-599 — the voice segment rides the same line).
- Existing widget-test harness: `ui/flutter_ui/test/features/agents/`
  (`supervisor_mount_test.dart` shows the provider-override + pump shape;
  copy its bootstrapping, including how it fakes `agentProvider` state).

## Verified Anchors

- `agents_tab.dart:595-599` roster line ('type: ${agent.type...}')
- `api_models.dart` Agent freezed block + `fromJson` (generated)
- `test/features/agents/supervisor_mount_test.dart` harness pattern
Re-verify before use (tree moves).

## Interface Contracts (From Parent)

```dart
// C3 (owner leaf 03 implements; this leaf pins):
class VoiceLeg { final String leg;
  @JsonKey(name: 'ttsVoice' -> wire 'tts_voice') final String ttsVoice;
  final bool? haru; }            // freezed, defaults ''/''/null
// Agent gains: @JsonKey(name: 'voice_legs') List<VoiceLeg> voiceLegs
//   default const [] — absent key decodes to empty, never throws.
// Card: Icons.mic badge + tooltip 'voice: <tts_voice>·<leg> (+haru)'
//   when voiceLegs.isNotEmpty (SHARED C2 token format; '(+haru)' only
//   when haru==true; multi-leg tokens ', ' joined).
// Roster line: append segment 'voice: <tts_voice>·<leg>' per leg,
//   ', ' joined, same style as 'type:'; nothing when empty (R5).
```

// Wire keys are `voice_legs` / `leg` / `tts_voice` / `haru` — C1 owns
// them; tests decode RAW maps with those literal keys.

### What This Leaf Exposes

One new file (name frozen): `ui/flutter_ui/test/features/agents/voice_badge_test.dart`

## Tasks

### T1: JSON decode tests (no widget)

1. `voice_legs decodes: companion-shaped raw map with
   `{'voice_legs':[{'leg':'local','tts_voice':'vc_nicodemus','haru':true}]}`
   -> `agent.voiceLegs` length 1, fields exact (haru true).
2. absent key -> empty list (row map WITHOUT voice_legs parses unchanged;
   all pre-existing Agent fields still decode — the R5 shape test).
3. haru absent -> null (tri-state preserved, not coerced false).

### T2: badge widget test

1. Pump AgentsTab with a provider-overridden roster containing one voice
   employee row + one plain agent row (copy supervisor_mount_test.dart
   bootstrapping).
2. Expect: exactly one `Icons.mic` badge; find its Tooltip message
   string equals `voice: vc_nicodemus·local (+haru)` (shared C2 token
   format).
3. Voice-less roster variant: zero mic badges, and the roster line text
   contains no `voice:` substring (R5).

### T3: roster-line test

1. Selected/visible voice row's card contains text matching
   `voice: vc_nicodemus·local` (substring on the C1 line; assert via
   find.textContaining).

### T4: run + report

`flutter test test/features/agents/voice_badge_test.dart` — expect
compile failure (undefined: VoiceLeg) = RED = this leaf's pass condition.
Record the first error verbatim. Do not chase green. Do NOT touch
`lib/` — if you believe a lib change is needed, file it as a DELTA.

## Self-Verification Checklist

- [ ] Only the one new test file created (git status).
- [ ] RED failure is a missing-symbol error, not a harness error.
- [ ] No existing test file modified.
- [ ] Tooltip + roster-line strings byte-match C3.

## Completion Report Format

```
FILES: <1 path>
RED EVIDENCE: first flutter test error (verbatim)
DELTAS: contract ambiguities found + reading pinned
DISCOVERED ISSUES: new problems found (evidence)
```

## Review Checklist (For Review Agent)

- [ ] Wire keys spelled `voice_legs`/`tts_voice` in raw maps (not camel).
- [ ] R5 case present (absent-key row unchanged).
- [ ] haru tri-state case present (null != false).
- [ ] Harness copied from an existing agents-tab test (no new
      bootstrap invention).

## Notes

- Widget tests run at the 900x600 floor; the badge must not overflow the
  compact card (childAspectRatio 3.6) — keep it a trailing Icon in the
  existing row, never a new wrapping row. If the natural placement
  overflows, pin the tooltip-only variant and note it as a DELTA.
