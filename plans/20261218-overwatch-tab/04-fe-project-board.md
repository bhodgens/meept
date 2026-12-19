# Leaf 04: Project Board View - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (F4 rows) exist — make them pass. Do NOT weaken gate tests. Do NOT
> commit. No read_file on source — search_files/cat. Write once, stop.
> The mockup file sketches/mission-control/mission-commander/index.html
> is INLINED in your dispatch context — it is your visual spec.

## Meta

- **Parent:** ../master.md
- **Scope:** Project BOARD mode of Overwatch + the drill-down top strip:
  project list cards -> select -> missions grid for that project.
- **Dependencies:** 03 (REVIEWED — models/provider frozen)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Concurrency Group:** C (file: board_view.dart only)

## Goal

Replace the shell's board placeholder with the real surface:

1. Project rail/cards: consume project list (project_provider) +
   project.missions summary counts; card per project (name, mode badge,
   status dot, N missions, X asks, $ total). Click -> selectedProjectProvider
   -> missions grid. An ALL bucket shows Unassigned missions last.
2. Missions grid: MissionCard per goal — mockup top-tab anatomy: state dot,
   employee, rounds started/max, cost rollup, asks badge (amber, from the
   SAME attentionProvider list count for that goal — never a second query).
   Click -> selectedMissionProvider -> drill pane (05).
3. States: loading shimmer-free simple spinner; endpoint error -> stale
   banner ("showing data from HH:MM") over last payload; zero projects ->
   minimalist empty card with one-line hint.

Layout: minimalist, high-view — grid auto-wraps, generous negative space,
mono numerals via theme text styles. No decoration beyond palette accents.

## Context

- lib/features/overwatch/ — 03's frozen shell/models/provider (import only)
- lib/features/kanban/board_view.dart + lib/features/plans/ — card grid
  idioms to match (spacing, inkWell patterns)

## Verified Anchors

- OW-C1 shape (master) — mission entries carry goal/plans/tasks/rollup/asks
- overwatch_models.dart ProjectMission (owner 03; read its actual fields
  once via cat before rendering against them)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `BoardView` widget (drill shell swaps board<->drill) — name frozen for
  leaf 07 integration tests.

### What This Leaf Consumes

- [OW-C1] via overwatchProvider; selection providers (03)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | project cards + selection | Create: lib/features/overwatch/board_view.dart; wire into overwatch_tab.dart via constructor hook 03 left | `flutter test test/overwatch/` (board pins) | — | F4 GREEN | Given 2 projects w/ missions; Then cards show counts; tap filters |
| T2 | mission card grid + asks badge | same | same | — | GREEN | Given mission w/ 2 asks; Then badge reads 2 AND attentionProvider list len matches (assert same-source) |
| T3 | empty/error/stale states | same + theme text styles | widget test per state (fake provider override) | — | GREEN | Given error + stale data; Then banner + last payload |

## Self-Verification Checklist

- [ ] No hex literals; no new files outside board_view.dart (+ its test)
- [ ] No second ask-count path (single attentionProvider use — grep)
- [ ] `flutter analyze` clean; existing suites untouched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** flutter test tail
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Matches mockup anatomy (dot/name/meta/badge) minus invented colors
- [ ] Stale banner logic; APPROVED or gaps
