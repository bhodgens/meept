# Docs + Parity Sweep - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. Run
> LAST, after 01-04 are committed on the tree. Documentation and parity
> claim sweep only — zero behavior code. Do NOT commit. Do NOT run
> `git add`. Report results; the orchestrator commits.

## Meta

- **Role:** Leaf
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** C5: regenerate generated docs, update the HTTP API
  reference, correct the stale parity claim in `agents_tab.dart:26`, and
  document the voice surface behavior (R6).
- **Dependencies:** 01, 02, 03, 04 committed (read their diffs first:
  `git log --oneline -8`)
- **Estimated context:** 35K
- **Budget:** wall 20m | tool calls 50 | thinking low
- **Budget exceptions:** `make docs-generate` (~3m, declared sweep).

## Goal

Every doc/claim surface matches shipped behavior: roster carries
`voice_legs`, the menubar lists the roster, all three surfaces mark
voice agents.

## Context

- Generated docs gate: `make docs-generate` then `make docs-check`
  (hard CI gate; `RosterVoiceLeg` is exported so `docs/reference/`
  output changes).
- `docs/reference/http-api-complete.md`: roster row keys table.
- `docs/workflows/tui.md` + `docs/workflows/flutter_gui.md`: agents-tab
  feature lines.
- `ui/flutter_ui/lib/features/agents/agents_tab.dart:21-33` header
  comment: claims menubar+Flutter "query the same REST API
  (/api/v1/agents/*)" — post-04 this is TRUE for the LIST (both use
  `/api/v1/agents/roster`; menubar detail uses `/api/v1/agents/{id}`);
  rewrite the sentence to state exactly that, no more.
- `docs/workflows/voice.md`: add one paragraph: employee_leg bindings
  are visible on the roster (`voice_legs`) + TUI column + GUI badge +
  menubar symbol; conditional presence rule (absent when unbound).
- Parity reference (owner skill doc, NOT in repo): record results for
  the tui-gui-parity map in your report so the orchestrator can amend
  the skill — do not edit `~/.hermes` from a leaf.

## Verified Anchors

- `agents_tab.dart` header comment lines (03 may have shifted them —
  locate by text 'Both surfaces query', not by number)
- `docs/reference/http-api-complete.md` roster section (grep
  'agents/roster')
Re-verify before editing.

## Interface Contracts (From Parent)

C5 verbatim (list above). Wire shape authoritative from C1:
`voice_legs: [{leg, tts_voice, haru?}]` on employee rows only.

### What This Leaf Exposes

- Corrected docs; final integration state for closeout.

### What This Leaf Consumes

- 01-04 diffs + the 04 HANDOFF note.

## Tasks

### T1: generated

1. `make docs-generate`
2. Commit-worthy diff only: if unrelated sibling drift appears in
   generated files, isolate — report extras as DISCOVERED ISSUES rather
   than sweeping them in.

### T2: reference + workflows

1. `http-api-complete.md`: voice_legs row-key entry.
2. `docs/workflows/tui.md`: voice column line (conditional presence).
3. `docs/workflows/flutter_gui.md`: badge line.
4. `docs/workflows/voice.md`: employee_leg visibility paragraph.
5. `menubar/README.md` was updated by 04 — verify, no double-edit.

### T3: parity claims

1. Rewrite the `agents_tab.dart` header sentence per C5 (it survives
   03's edits — re-read the file fresh).
2. Grep for stale claims: `rg "same REST API|/api/v1/agents" docs
   ui/flutter_ui/lib menubar -g '!*.g.dart'` and reconcile each hit
   (list what you checked, fix only real drift).

### T4: final gate run

1. `make docs-check` and `make lint` (repo gates on the merged tree).
2. Record the integration checklist outputs for the orchestrator
   (master's Integration Test Plan items 1-6 status).

## Self-Verification Checklist

- [ ] docs-check green.
- [ ] No behavior code touched (diff is docs + one comment).
- [ ] agents_tab.dart comment now matches shipped endpoints exactly.
- [ ] Every grep hit in T3.2 dispositioned (fixed / already-correct
      listed).

## Completion Report Format

```
FILES: <paths>
GATES: docs-check / lint results (verbatim tails)
CLAIMS: grep hit list + disposition
PARITY-MAP NOTES: text for the owner skill's tui-gui-parity reference
DELTAS / DISCOVERED ISSUES: evidence
```

## Review Checklist (For Review Agent)

- [ ] Generated diff contains ONLY this tree's surface changes.
- [ ] Workflow prose is lowercase-UI-string compliant + STE style
      (short sentences, no jargon).
- [ ] The corrected comment names roster for the list AND /agents/{id}
      for menubar detail (both halves true).

## Notes

- If `make docs-check` fails on pre-existing drift unrelated to this
  tree, stop and report — do not regenerate the world to force green.
