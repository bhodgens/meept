# Theme shape - radius 6 for cards and buttons

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** ui/flutter_ui/lib/theme/cyberpunk_theme.dart radii
- **Dependencies:** 00T-gui-gate
- **Estimated Context:** 15K
- **Budget:** wall 15m | tool calls 50 | thinking tier low
- **Budget exceptions:** one flutter test (~60s)
- **Concurrency Group:** G1

## Goal

Set card and button radii to 6 per the 02 sketch.

## Context

`cyberpunk_theme.dart` sets card radius 4 and button radius 2. The sketch uses `--r: 6px` everywhere.

## Verified Anchors

- ui/flutter_ui/lib/theme/cyberpunk_theme.dart:100-120
- ui/flutter_ui/test/theme/cyberpunk_theme_test.dart (gate)
- sketches/gui-layouts/02-variant-a-rail-split.html:14 --r:6px

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
card radius 6, button radius 6
```

### What This Leaf Consumes

master.md C8

## Tasks

| T1 | Change the radii | Modify: ui/flutter_ui/lib/theme/cyberpunk_theme.dart | `flutter test test/theme/cyberpunk_theme_test.dart` | PASS | Given theme; When inspected; Then card radius 6, button radius 6 |

## Self-Verification Checklist

- [ ] Test passes
- [ ] `flutter analyze` clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Only radius values changed
- [ ] No colour literal touched

Output: APPROVED or specific gaps with file + line references.

## Notes

- `cyberpunk_theme.dart` has both `elevatedButtonTheme` and `outlinedButtonTheme`; set both radii to 6.
