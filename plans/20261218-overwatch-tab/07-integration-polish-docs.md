# Leaf 07: Integration, Polish, Docs - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Do NOT
> weaken any gate or leaf tests. Do NOT commit. No read_file on existing
> source — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Cross-leaf wiring checks, board<->drill<->attention coherence,
  theme audit, docs, screenshot comparison against the mockup.
- **Dependencies:** 01, 04, 05, 06 (REVIEWED)
- **Estimated Context:** 45K
- **Budget:** wall 25m | tool calls 90 | thinking low — mechanical checks + docs; `flutter test` full sweep (~5m) is a declared bounded run
- **Concurrency Group:** D

## Goal

Make Overwatch one coherent product surface:

1. Wire drill-mode composition: overwatch_tab.dart swaps BoardView <->
   (MissionPanes + AttentionPane) on selection; back affordance returns to
   board. Confirm asks-badge (04) and pane list (06) read the identical
   provider (grep single-source check).
2. Resolve side-effects refresh: after resolveAttention success, both the
   attention list and the affected mission's asks/step states refresh
   within one poll or via immediate provider invalidate — implement the
   invalidate path (Riverpod) so journaled cards do not linger.
3. Theme audit: `grep -rn 'Color(0x' lib/features/overwatch/` must be
   empty; spot-check light/dark palette switch follows AppPalette (gate
   T4 already pins; re-run).
4. Flutter integration test test/overwatch/integration_test.dart: fake
   HTTP layer returning OW-C1/C2 fixtures -> pump tab -> assert board
   cards -> tap project -> tap mission -> assert panes + attention cards
   -> resolve -> journaled strip -> ALL CLEAR path.
5. Docs: docs/features.md Overwatch entry (short: purpose, project scope,
   attention sources, 15s poll); docs/reference/http-api-complete.md rows
   verified present for /api/v1/projects/{id}/missions + /api/v1/attention
   (added by 01/02 — fix drift if worded differently).
6. Visual check: run `flutter test --update-goldens` ONLY if the repo
   uses golden files elsewhere (grep); else skip goldens and note it.

## Context

- All prior leaf files (read-only to you; edits allowed in overwatch_tab.dart
  composition section, docs files, test dir)
- If any wiring gap in 03's shell blocks composition: minimal edit to
  overwatch_tab.dart + list it in report deviations (shell is otherwise frozen)

## Verified Anchors

- 03 composition hooks; 04/05/06 widget names (BoardView, MissionPanes,
  AttentionPane)
- docs/features.md structure (existing per-feature sections)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Finished tab; integration test; doc rows. (Consumers: none — tree close.)

### What This Leaf Consumes

- All prior leaves' shipped files

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | composition + invalidate | Modify: lib/features/overwatch/overwatch_tab.dart, overwatch_provider.dart | `flutter test test/overwatch/` | — | all green | Given resolve; Then list + asks update without waiting 15s |
| T2 | integration test | Create: ui/flutter_ui/test/overwatch/integration_test.dart | `cd ui/flutter_ui && flutter test test/overwatch/` | — | green | Fixture-driven full path incl. ALL CLEAR |
| T3 | docs rows | Modify: docs/features.md, docs/reference/http-api-complete.md | grep both routes + 'Overwatch' | — | present | Given docs; Then endpoint rows match handlers |
| T4 | final sweep | — | `make build` + `go test ./internal/rpc -count=1` + `flutter analyze` | — | green | Given merged tree state; Then repo gates green |

## Self-Verification Checklist

- [ ] Only permitted files touched; deviations escalated in report
- [ ] No new endpoints/fields invented for convenience
- [ ] fmt/analyze clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tails of all four commands
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Mockup map table still 100% honored (walk every UI element to its
      real source; anything orphaned = gap)
- [ ] Approve -> COMPLETE candidate
- [ ] APPROVED or gaps
