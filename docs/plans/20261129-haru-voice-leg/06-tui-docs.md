# Haru TUI Status + Docs - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all
> git operations after review. Do NOT use read_file on existing source
> files - explore with search_files or terminal cat. After writing a
> file, do NOT read it back - write once and stop. Report what you built,
> files touched, and any deviations.

## Meta

- **Parent:** ../master.md (Contract CH5 telemetry; R6/R7)
- **Scope:** TUI/GUI status parity for the haru leg + workflow doc + AGENTS.md row
- **Dependencies:** 04 (telemetry names), 05 (emission behavior)
- **Estimated Context:** ~50K
- **Concurrency Group:** D

## Goal

Close the tree's user-surface and documentation obligations: the TUI
shows haru-leg status at parity with the omni leg, the workflow doc
exists, the root AGENTS.md package table covers the new package, and the
config gendoc examples carry the new fields. Every UI rule of the repo
applies (lowercase text, bubblezone clickable, table sizing via
tableutil.Size/SetRows).

## Context

- docs/workflows/voice-sidecar.md + docs/workflows/tui.md - the parity
  docs this leaf extends; deviations must be documented with a reason
- ui/flutter_ui - GUI parity surface (kIsWeb guard rule for shared code)
- internal/tui - status elements + telemetry rendering; find the omni
  status element and mirror it
- Root AGENTS.md - package table row requirement; `make agents-check`
  enforces (size gate 16 KiB - one row only, keep the root file lean)
- internal/voice/AGENTS.md - the sidecar contract doc: add the haru leg
  section (engine shape, duck/inject semantics, telemetry kinds)

## Verified Anchors

- internal/tui/ - grep for the omni leg status element (grep -rn "omni" internal/tui/) - mirror shape
- ui/flutter_ui/ - grep the omni status mirror (parity requirement)
- docs/workflows/voice-sidecar.md - spec-rev structure to extend
- AGENTS.md package table - row format; 48 packages listed today
- internal/voice/AGENTS.md - section list where the haru leg doc lands

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/tui/<status file>:     haru leg status element (telemetry kinds:
                                haru_leg_attached, haru_duck_start/end,
                                haru_inject_done, haru_duck_cap_reengaged,
                                haru_resume, haru_pool_unavailable) at
                                parity with the omni element; lowercase
                                labels; clickable per bubblezone; sized
                                via tableutil
ui/flutter_ui/<mirror>:         same status surface (kIsWeb-guarded shared code)
docs/workflows/haru-leg.md:     NEW: engine shape, config reference (CH1
                                fields + defaults + tuning notes incl.
                                eop_bias 0.5 recommendation + temperature
                                0.6 requirement + RSS/capacity math),
                                spike citations, limitations (duck cap,
                                react-not-relay, temp<=0.15 silence),
                                runbook (download weights OUTSIDE repo,
                                start/stop, port hygiene 8100 vs 8091)
internal/voice/AGENTS.md:       haru leg section (contracts CH2/CH5
                                summary, telemetry kinds, invariants:
                                absent-selector byte-identity, played
                                edge, duck cap, omni precedence)
AGENTS.md (root):               one package-table row for internal/voice/haru
config docs (gendoc comments):  examples for voice.haru fields (already
                                required by schema comments from 01; this
                                leaf verifies they render and fixes gaps)
```

### What This Leaf Consumes

- [CH5 telemetry kinds] - landed by 04
- [CH1 config fields] - landed by 01

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | TUI haru status element at omni parity (telemetry kinds -> status lines; clickable; tableutil-sized) | Modify: internal/tui/<omni-element file> or Create: internal/tui/haru_status.go per existing structure | `go build ./... && go test ./internal/tui/` | element absent | builds; tui tests GREEN; element renders kinds | Given haru telemetry on a call; When TUI renders; Then status lines match omni-element shape (lowercase, clickable) |
| T2 | Flutter GUI parity element | Modify: ui/flutter_ui/<mirror> | `cd ui/flutter_ui && flutter analyze` (or the repo's flutter gate) | mirror absent | analyze clean; parity present | Given shared status model; When GUI renders; Then same fields as TUI (deviations documented) |
| T3 | docs/workflows/haru-leg.md: full reference per the plan above (define every acronym at first use; plain language; no marketing words) | Create: docs/workflows/haru-leg.md | `ls docs/workflows/haru-leg.md && grep -c "haru" docs/workflows/haru-leg.md` | doc absent | doc exists, covers config/runbook/limits/citations | Given a new operator; When reading; Then they can enable + run the leg without other docs |
| T4 | internal/voice/AGENTS.md haru section + root AGENTS.md package row | Modify: internal/voice/AGENTS.md, AGENTS.md | `make agents-check` | row absent | agents-check GREEN; size gate holds | Given the new package; When agents-check; Then table row present, size < 16 KiB |
| T5 | Cross-ref + gate sweep: link haru-leg.md from voice-sidecar.md; verify every doc claim against landed code (telemetry names, config keys) | Modify: docs/workflows/voice-sidecar.md | `make agents-check && make lint-ci` (scoped) | n/a | lint/agents GREEN; zero dangling refs | Given all docs; When cross-checked; Then every named symbol/key exists in code |

## Self-Verification Checklist

- [ ] TUI + GUI parity present; any deviation documented with reason (repo rule)
- [ ] make agents-check GREEN (root AGENTS.md size + table row)
- [ ] haru-leg.md complete: config, runbook, limits, spike citations, tuning notes
- [ ] Every doc-claimed telemetry kind and config key grep-exists in code
- [ ] All UI text lowercase; no marketing words; acronyms defined at first use
- [ ] gofmt/flutter gates clean; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** tui tests + agents-check + lint (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Parity: TUI element shape mirrors omni element; GUI mirrors TUI
- [ ] Doc accuracy: every config key/telemetry kind verified against code
- [ ] agents-check GREEN; root AGENTS.md within size gate
- [ ] Plain-language standard met (define acronyms; no jargon-only prose)
- [ ] Runbook covers weights-outside-repo posture + port hygiene

Output: APPROVED or specific gaps with file + line references.

## Notes

- RSS capacity table for the runbook (from spike 00): F16 instance
  ~10.2 GB RSS; 64 GB Mac Studio => daemon + 3-4 instances max; Q8_0
  fallback exists but degrades speak/not-speak (spike CE) - document as
  NOT RECOMMENDED.
- The tuning table (from spike findings): temperature 0.6 REQUIRED at
  serve level; eop_bias +0.5 recommended; duck cap 130 hard; phatic ack
  rate 40-70% stochastic.
