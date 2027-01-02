# Session Column Touch Parity - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Adapt SessionColumn and CollectionsLane for iOS touch: 44pt targets, compact header, row sizing, filter popover, inline search, group collapse, collections lane.
- **Dependencies:** 00T gate
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Make the existing session column usable on a phone without forking it: keep the current header structure (sessions|collections lane tabs, search/+ /<< icons row, filter summary popover, group collapse, collections lane) and ensure every tappable target is at least 44x44 on iOS with text that does not overflow at 280pt width.

## Context

`lib/features/home/widgets/session_column.dart:817` SessionColumn (3617 lines); header `_header` at :1880; lane tabs `_SessionLaneTab` :2681; filter popover `_SessionFilterPopover` :2789; rows `_SessionRow` :3155; constants kSessionRowHeight 46, kSessionRowRuleWidth 3 at :110-113. Collections lane: `collections_lane.dart`. Desktop sizes already use 44 minimum hit targets in many controls; audit and fix only iOS-relevant sizes behind `isIosPlatform` (or use LayoutBuilder on width < 320 for the column).

## Verified Anchors

- `ui/flutter_ui/lib/features/home/widgets/session_column.dart:110-113,817,1880-2095,2681,2789,3155` - `ui/flutter_ui/lib/features/home/widgets/collections_lane.dart` - `sketches/ios-app/shared/ios.css` `.srow`, `.colhead`, `.lanetab` reference

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// no new public API; behaviour-preserving touch adaptations guarded by isIosPlatform
```

### What This Leaf Consumes

- C1 isIosPlatform, C7 kIosTouchTarget 44
- SessionColumn consumed by IosShell (01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Touch target audit + fixes | Modify: `lib/features/home/widgets/session_column.dart`; Test: `test/features/ios/ios_session_column_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_session_column_test.dart` | some controls < 44 under iOS | lane tabs, search, +, <<, filter summary, group collapse all >=44x44 on iOS | Given iOS and 280pt width; When header built; Then each button rect >= 44 |
| T2 | Narrow width layout | Modify: session_column.dart / collections_lane.dart | same test | overflow at 280pt | no RenderFlex overflow at 280x390; titles ellipsize; meta line one line | Given 280 wide; When built; Then no overflow exceptions |
| T3 | Collections lane + filter popover behaviour preserved | Verify: existing session-column tests + new iOS test | `cd ui/flutter_ui && flutter test test/features/home/ test/features/ios/ios_session_column_test.dart` | regressions | lane switching, popover status/origin, inline search, group collapse work on iOS | Given collections lane; When collection tapped; Then feed filters to members |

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

Do not replace the header with chip rows: the current Flutter UI shape is the spec. If a desktop-only affordance has no touch equivalent (hover-only buttons), add a tap-visible variant behind isIosPlatform.
