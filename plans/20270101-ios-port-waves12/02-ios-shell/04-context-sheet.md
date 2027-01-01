# Context Bottom Sheet (5 Tabs) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Replace the stub ios_context_sheet.dart with a real modal bottom sheet exposing the existing 5 ContextTab views.
- **Dependencies:** 00T gate, 01 (stub)
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver the context surface as an iOS bottom sheet: drag handle, header "context", close button, 5 segmented tabs (session, plans, branches, trace, changes) rendering the same content the desktop drawer shows, with a scrim and drag-to-dismiss.

## Context

`lib/features/home/widgets/context_drawer.dart:42` enum ContextTab { session, plans, branches, trace, changes } and `:57` ContextDrawer. Inspect how ContextDrawer renders each tab body; extract/reuse the per-tab widgets rather than duplicating them. The iOS stub `lib/features/ios/ios_context_sheet.dart` (created in leaf 01) is owned by this leaf. Use `showModalBottomSheet(isScrollControlled: true)` with DraggableScrollableSheet or a fixed 84% height sheet.

## Verified Anchors

- `ui/flutter_ui/lib/features/home/widgets/context_drawer.dart:42,57` - `ui/flutter_ui/lib/features/ios/ios_context_sheet.dart` (stub from 01) - `sketches/ios-app/shared/ios.css` `.sheet`/`.seg` reference

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Future<void> showIosContextSheet(BuildContext context); // opens modal sheet with 5 ContextTab tabs
```

### What This Leaf Consumes

- C4 IosShell calls showIosContextSheet from the top bar (already wired to the stub in 01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Sheet scaffold + handle + close | Modify: `lib/features/ios/ios_context_sheet.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_context_sheet_test.dart` | stub no-op | sheet opens with handle, title context, close control; scrim dismisses | Given tap context; When sheet opens; Then 5 tabs visible |
| T2 | Five tabs render real content | Modify: same (+ shared tab widgets if extracted from context_drawer.dart) | same test + `flutter test test/features/home/` | only placeholder text | session/plans/branches/trace/changes tabs switch body; session tab shows project/branch fields; changes tab lists pending changes | Given sheet open; When changes tab tapped; Then change rows render |
| T3 | Desktop drawer untouched | Verify: `cd ui/flutter_ui && flutter analyze && flutter test` | - | context_drawer.dart modified destructively | desktop drawer tests pass unchanged; extraction purely additive | Given desktop tests; When run; Then green |

## Self-Verification Checklist

- [ ] All tasks implemented and the verify commands pass
- [ ] Interface contracts satisfied exactly
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - only what the tasks specify
- [ ] Existing desktop tests still pass

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines of each verify command
3. **Deviations:** none or list with rationale
4. **Discovered issues:** any new problem found, with evidence

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; tests passing; gate tests untouched
- [ ] Interface contracts match exactly (signatures, types, paths)
- [ ] Conventions followed; no bugs, no security issues, no secret logging
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

Do not fork tab logic. If ContextDrawer tab bodies are private widgets, extract them into shared widgets used by both the desktop drawer and the iOS sheet, keeping desktop output identical.
