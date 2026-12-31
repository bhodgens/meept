# Palette editor - preview becomes the real rail-split shell

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** ui/flutter_ui/lib/features/settings/palette_preview.dart and the kPreviewElementRoles map in palette_editor_dialog.dart
- **Dependencies:** 00T-gui-gate
- **Estimated Context:** 35K
- **Budget:** wall 30m | tool calls 110 | thinking tier full
- **Budget exceptions:** `flutter test test/features/settings` (~120s)
- **Concurrency Group:** G1

## Goal

Replace the miniature invented preview with the 02 rail-split shell layout (rail, topbar, session column, main, drawer, footer) painted from the dialog's local colour map. Each element carries its real on-screen name, every one of the 19 roles is reachable, and a repeat tap cycles the roles of a shared element.

## Context

The dialog passes `colors`, `onSelect(role)` and `selectedRole` to PalettePreview. Keep that signature; change only the element set and the mapping. An element with several roles highlights whenever `selectedRole` is in its list.

## Verified Anchors

- ui/flutter_ui/lib/features/settings/palette_preview.dart:1-343
- ui/flutter_ui/lib/features/settings/palette_editor_dialog.dart:26-48 kPreviewElementRoles, :157-200 _selectRole
- sketches/gui-layouts/02-variant-a-rail-split.html (regions: brand, topbar, rail, session column, main, composer, drawer, footer)
- ui/flutter_ui/test/features/settings/palette_preview_test.dart (gate)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
kPreviewElementRoles (every role covered):
bg[background,backgroundTint] brand[primary] topbar-crumb[textMuted,textPrimary]
topbar-search[border,surface] topbar-conn[success,surface] rail-active[primary,surface]
rail-item[textMuted,background] rail-rule[border,background] session-header[textMuted,surface]
session-row[textPrimary,surface] session-row-selected[surfaceAlt,primary]
session-dot-run[warning] session-dot-err[error] mainhead[surface,border]
composer[surface,textMuted] composer-accent[accent,primaryGlow]
send-bright[primaryBright,primaryDark] secondary-badge[secondary,surface]
drawer-tab-active[primary,primaryDark] change-card[surfaceAlt,warning]
status-chip-info[info,background] status-terminal[terminalGreen,terminalAmber]
```

### What This Leaf Consumes

master.md C8; gate expectations

## Tasks

| T1 | Rewrite the preview shell | Modify: ui/flutter_ui/lib/features/settings/palette_preview.dart | `flutter test test/features/settings/palette_preview_test.dart` | PASS | Given preview; When tapped; Then ids equal the 02 region set |
| T2 | Replace the role map and cycle shared roles | Modify: ui/flutter_ui/lib/features/settings/palette_editor_dialog.dart | `flutter test test/features/settings` | PASS | Given two taps on session-row-selected; When mapped; Then selects surfaceAlt then primary |
| T3 | Verify all 19 roles reachable | (gate test) | `flutter test test/features/settings/palette_preview_test.dart` | PASS | Given the map; When union; Then 19 roles |

## Self-Verification Checklist

- [ ] Preview reads only local colours
- [ ] Every role reachable
- [ ] `flutter analyze` clean
- [ ] No literal colour outside role lookups

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Element ids name real 02 regions
- [ ] Highlight covers shared-role elements
- [ ] No dialog signature break

Output: APPROVED or specific gaps with file + line references.
