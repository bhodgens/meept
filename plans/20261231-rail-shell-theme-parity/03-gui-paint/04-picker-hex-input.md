# Colour picker - accept hex without # and keep hue

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** ui/flutter_ui/lib/features/settings/palette_picker.dart
- **Dependencies:** 00T-gui-gate
- **Estimated Context:** 15K
- **Budget:** wall 15m | tool calls 50 | thinking tier low
- **Budget exceptions:** `flutter test test/features/settings` (~120s)
- **Concurrency Group:** G1

## Goal

Fix the hex field and hue handling: accept `FF6600`, `#ff6600`, `#f60`; keep the last hue when the colour is a grey.

## Context

Today `parseHexColor` requires `^#[0-9a-fA-F]{6}$`; typed text without `#` leaves the value stale and Apply disabled. `HSVColor.fromColor` returns hue 0 for greys, so a grey loses its hue.

## Verified Anchors

- ui/flutter_ui/lib/features/settings/palette_picker.dart:13-25 parse/format, :76-80 _onHexChanged, :115-141 sliders
- ui/flutter_ui/test/features/settings/palette_picker_test.dart (gate)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
parseHexColor accepts optional # and 3 or 6 digits; formatHexColor upper-case 6 digits
```

### What This Leaf Consumes

master.md C8

## Tasks

| T1 | Normalise hex input | Modify: ui/flutter_ui/lib/features/settings/palette_picker.dart | `flutter test test/features/settings/palette_picker_test.dart` | PASS | Given FF6600; When parsed; Then #FF6600 |
| T2 | Preserve hue across grey edits | Modify: palette_picker.dart | same test | PASS | Given hue 200 then saturation 0; When hue kept; Then re-saturating returns hue 200 |
| T3 | Clamp the hue slider to 359.9 | Modify: palette_picker.dart | same test | PASS | slider never reaches 360 |

## Self-Verification Checklist

- [ ] Tests pass
- [ ] `flutter analyze` clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Parsing matches the gate test
- [ ] No slider range left at 360

Output: APPROVED or specific gaps with file + line references.

## Notes

- The dialog's Apply gate uses its own `_hexRe` (`^#[0-9a-fA-F]{6}$`); switch `hexValid` to `parseHexColor(text.trim()) != null` so `FF6600` and `#f60` enable Apply.
