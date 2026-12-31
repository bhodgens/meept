# Typography - sans body, mono labels

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** ui/flutter_ui/lib/theme/typography.dart and the sites that read primaryFont for body styles
- **Dependencies:** 00T-gui-gate
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 70 | thinking tier low
- **Budget exceptions:** `flutter analyze` (~60s)
- **Concurrency Group:** G1

## Goal

Match the 02 sketch: body text uses the platform sans; labels, buttons, code and crumbs stay SourceCodePro. Add `sansFont` (null) and `monoFont` ('SourceCodePro') to CyberpunkTypography and switch body styles to sans.

## Context

The 02 sketch sets `font: 400 14px/1.55 -apple-system, ...` on body and mono only on crumbs, labels and code. Today every style uses `primaryFont = 'SourceCodePro'`.

## Verified Anchors

- ui/flutter_ui/lib/theme/typography.dart:6 primaryFont, :7 displayFont, :21-79 styles
- grep `CyberpunkTypography.primaryFont` - 13 sites
- ui/flutter_ui/test/theme/typography_theme_test.dart (gate)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
CyberpunkTypography.sansFont (null) and .monoFont ('SourceCodePro'); body styles fontFamily == sansFont
```

### What This Leaf Consumes

master.md C8

## Tasks

| T1 | Split the font constants and apply to body styles | Modify: ui/flutter_ui/lib/theme/typography.dart | `flutter test test/theme/typography_theme_test.dart` | PASS | Given bodyLarge; When read; Then fontFamily null |
| T2 | Keep label/button/code/display mono | Modify: ui/flutter_ui/lib/theme/typography.dart | `flutter test test/theme/typography_theme_test.dart` | PASS | Given label; When read; Then SourceCodePro |
| T3 | Fix primaryFont call sites that mean mono | Modify: the 13 sites as needed | `cd ui/flutter_ui && flutter analyze` | PASS | zero new issues |

## Self-Verification Checklist

- [ ] Test passes
- [ ] `flutter analyze` clean
- [ ] No other colour or size changed

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Only font family changed
- [ ] Body styles have no fontFamily

Output: APPROVED or specific gaps with file + line references.

## Notes

- `cyberpunk_theme.dart` `build()` sets `ThemeData(fontFamily: CyberpunkTypography.primaryFont)` - remove or point it at `sansFont` so body text stops inheriting mono.
- `typography.dart` `code` uses `fontFamily: 'monospace'` - change it to `monoFont` ('SourceCodePro').
