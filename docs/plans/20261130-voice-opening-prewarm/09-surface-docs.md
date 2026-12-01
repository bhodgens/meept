# Surface and Docs - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. You
> write documentation and config reference only: no production Go changes.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing docs; explore with `search_files`/`grep`.

## Meta

- **Parent:** ../master.md (Contracts CP2, CP9, Requirement Traceability)
- **Scope:** the user-facing doc for the feature, the config reference rows, and the AGENTS.md pointers
- **Dependencies:** 03, 07, 08 (final telemetry strings and behaviour)
- **Estimated Context:** ~45K
- **Concurrency Group:** F

## Goal

Every feature in this repo needs at least one user surface and a doc
(`AGENTS.md` coding practices). This leaf writes the doc that a deployment
operator reads, updates the config reference, and points the package docs at
the new mechanisms.

## Context

- `docs/workflows/voice-sidecar.md` - the existing sidecar contract doc. Add a
  short section that links to the new doc; do not restate the whole design.
- `docs/workflows/voice.md` - the operator runbook. Add the two config blocks
  to the runbook's config table if that table exists there, else in
  `docs/agents/configuration.md`.
- `internal/voice/AGENTS.md` - add one section for the opening lane, the
  prewarm call id, and the inbound hold, in the house style (invariants, file
  anchors, defaults).
- Root `AGENTS.md` - only if a new package appears (`internal/voice/opening`).
  If so, add the package-table row and the routing pointer; keep the file
  under 16 KiB (`make agents-check`).

## Verified Anchors

- `docs/workflows/voice-sidecar.md` - sidecar contract; link target.
- `internal/voice/AGENTS.md:958` - the filler clip cache section this feature extends.
- `AGENTS.md` - the package-table row format and the 16 KiB rule.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `docs/workflows/voice-opening.md`: purpose, config reference for
  `voice.opening`, `voice.inbound`, `voice.clip_store`, the three clip classes
  and their lifecycle, the prewarm call id, the inbound hold with its
  fail-open rules, the telemetry lines, and a short "what to tune first"
  table.
- Config reference rows with defaults and ranges.
- `internal/voice/AGENTS.md` section with the frozen facts: key formula is
  untouched, class is never a key component, the store is child-owned, the
  daemon is read-only plus frames, the hold is fail-open.

### What This Leaf Consumes

Final strings from 03, 07, 08 (CP9 lines) and the CP2 defaults.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Write `docs/workflows/voice-opening.md` covering every CP2 key with default, range, and effect, the three classes, and the fail-open rules. Table-driven, lowercase headings, hyphens not em-dashes. | Create: docs/workflows/voice-opening.md | manual cross-check against CP2 (list any key missing) | n/a | every CP2 key documented |
| T2 | Add a linked section to `docs/workflows/voice-sidecar.md` and the config rows to the operator config doc. Link, do not duplicate. | Modify: docs/workflows/voice-sidecar.md, docs/agents/configuration.md | `grep -c 'voice.opening\|voice.inbound\|voice.clip_store' docs/workflows/voice-sidecar.md docs/agents/configuration.md` | no rows | rows present |
| T3 | Add the `internal/voice/AGENTS.md` section (opening lane, prewarm call id, hold) with file anchors, and the root `AGENTS.md` package row if `internal/voice/opening` is new. | Modify: internal/voice/AGENTS.md, AGENTS.md (conditional) | `make agents-check` | gate fails | gate passes |
| T4 | Verify the docs match the code: grep each documented default against `internal/config/schema.go` and each telemetry string against its emitter. Report any mismatch to the orchestrator instead of editing code. | Verify only | `grep -rn 'voice opening\|voice inbound hold\|voice clipstore sweep' internal/` | n/a | strings match |

## Self-Verification Checklist

- [ ] Every CP2 key appears with its default and range
- [ ] Every CP9 telemetry line appears with its fields
- [ ] No em-dashes; lowercase UI text; short sentences
- [ ] No duplicated contract text (links only) in `voice-sidecar.md`
- [ ] `make agents-check` passes; root AGENTS.md still under 16 KiB
- [ ] No code files touched by this leaf

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created/modified:** list
2. **Cross-check result:** documented defaults vs schema values, mismatches listed
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Doc matches the code, key by key (spot-check five)
- [ ] Fail-open rules stated exactly as CP8 orders them
- [ ] Class lifecycle table matches CP1 (persistent never swept)
- [ ] No promises the code does not keep (for example, "guaranteed 300 ms")
- [ ] `make agents-check` GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do not document the hold as "3 seconds by default". The default is 0 (off);
  3000 ms is an example deployment value.
- Do not describe the prewarm lane as a second speech path; it produces files
  only.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A7: document tier 1 as the `voice.greeting` line cached with class
   `persistent`; there is no separate pickup key.
2. A1/A2/A8: the opening lane resolver is `VoiceOpeningLanes`, clip-store
   config has no `enabled`, and `voice.opening.persona` / `.goal` exist.
3. Document the pending build tags nowhere in user docs (they are internal).
