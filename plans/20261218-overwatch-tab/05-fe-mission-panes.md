# Leaf 05: Mission Panes - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (F5 rows) exist — make them pass. Do NOT weaken gate tests. Do NOT
> commit. No read_file on source — search_files/cat. Write once, stop.
> The mockup file sketches/mission-control/mission-commander/index.html
> is INLINED in your dispatch context — its left pane is your visual spec.

## Meta

- **Parent:** ../master.md
- **Scope:** DRILL mode detail pane: goal header, phase strip, and the
  GRAPH / COST / VERDICTS tab set with dep arrows and verdict badges.
- **Dependencies:** 03 (REVIEWED)
- **Estimated Context:** 70K — largest leaf; split report if context tight
- **Budget:** wall 30m | tool calls 140 | thinking full
- **Concurrency Group:** C (file: mission_panes.dart only)

## Goal

Mirror the mockup's left pane using OW-C1 blocks only:

1. Goal header: title, ACTIVE/PAUSED/BLOCKED pill (map employee GoalState
   strings), plan id, employee, rounds started/max, cost rollup.
2. Phase strip: chips 00..N from plans[].phases with state classes
   (completed / in_progress dim-pulse-free / failed red / confirmed).
3. GRAPH tab: task cards (id, assigned_agent uppercase, state pill, step
   list) — each step row shows status marker; steps with depends_on render
   an inline 'dep sX -> sY' dim annotation (mockup pattern; NO canvas
   graph widget — keep minimalist, data stays list+arrows-as-text). Blocked
   tasks show the blocking source (from pending+unmet-dep or the item's
   why). End footer '// end of graph - N tasks, M steps' (mockup parity).
4. COST tab: horizontal bar per mission of the project (CSS-equivalent:
   linear FractionallySizedBox bars), cap line when the goal/task has a
   budget cap in the payload (else omit line + note), totals row from
   rollup. Values mono.
5. VERDICTS tab: per-step verdict rows from the C3 verdicts block
   (subject_id, verdict, judge_model_id, created_at) — PASS green dim,
   REJECT red, plus the revision link ('-> s2r') when present.
6. Tab switch is local state (IndexedStack); keyboard shortcuts NOT
   required (desktop focus handling follows agents tab conventions).

## Context

- lib/features/overwatch/ frozen models (03) — cat once, import only
- lib/features/plans/phase card widgets — reuse chips idiom if exported;
  otherwise plain Container chips (do NOT import across feature dirs if
  unexported — copy the pattern, not the code)

## Verified Anchors

- OW-C1 plans[].phases{name,state,depends_on} (foundation C3 verbatim)
- OW-C1 tasks[].steps[].{depends_on,revision_of,state}, verdicts[]

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `MissionPanes` widget (name frozen for 07).

### What This Leaf Consumes

- selectedMissionProvider (03); OW-C1 blocks.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | header + phase strip + GRAPH | Create: lib/features/overwatch/mission_panes.dart | `flutter test test/overwatch/` (pane pins) | — | F5 GREEN | Given mission payload; Then chips per phase, dep text renders, end-line present |
| T2 | COST tab | same | same | — | GREEN | Given rollups; Then bars + totals; cap line only when cap present |
| T3 | VERDICTS tab | same | same | — | GREEN | Given verdict rows; Then color-coded list w/ judge model |

## Self-Verification Checklist

- [ ] Zero hex; theme getters only
- [ ] Reads only OW-C1 fields — no invented payload keys (if a needed
      display value is missing, list it in report as contract-gap, do not
      hack a guess)
- [ ] mission_panes.dart is your ONLY file; analyze clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Contract gaps:** [none / list of display values OW-C1 lacks]

## Review Checklist (For Review Agent)

- [ ] Mockup anatomy fidelity; no fake data fallbacks in widgets
- [ ] APPROVED or gaps
