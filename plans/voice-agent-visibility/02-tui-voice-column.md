# TUI Voice Column - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The
> gate test `internal/tui/agents_panel_voice_test.go` is committed
> (TESTS_VALIDATED). Make it GREEN. This leaf is Go-only and wires to a
> PINNED contract (C2) — mechanical. Do NOT commit. Do NOT run `git add`.
> Report results; the orchestrator commits.

## Meta

- **Role:** Leaf
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** Conditional "voice" column + detail line in the TUI agents
  panel (C2), driven by the roster's `voice_legs` key (C1, landed by 01
  or pinned by the contract — this leaf must not wait on 01's commit if
  the wire shape is unchanged; re-check `internal/rpc/roster.go` first).
- **Dependencies:** 00T-go gate; C1 shape (01 in the same wave — file
  ownership keeps us disjoint; decode from JSON tags, not the Go type,
  if 01 has not landed when you start)
- **Estimated context:** 55K
- **Budget:** wall 25m | tool calls 80 | thinking low
- **Budget exceptions:** none (targeted `-run` test filters only).

## Goal

A fleet with voice-bound employees shows a `voice` column
(`vc_nicodemus·local+haru` tokens) and a detail line; a fleet without
them renders byte-identically to today (R5; existing width pins hold).

## Context

- Panel: `internal/tui/agents_panel.go` — AgentSummary (:139), column
  setup in NewAgentsPanel (:556), showExec precedent (:747),
  updateAgentsTable refit pattern (:529+ read current), detail render
  (agentsViewDetail block; find the current line-emitting function).
- Fetch path needs NO change: `fetchAgents` (:906) decodes roster JSON
  straight into AgentSummary — the new json tag rides automatically.
- Gate test names: TestAgentsPanel_ShowVoiceColumn,
  TestAgentsPanel_VoiceColumnAbsent, TestAgentsPanel_DetailVoiceLine.

## Verified Anchors

- `agents_panel.go` showExec/updateAgentsTable/resizeColumns trio —
  copy their column-flip mechanics EXACTLY (SetColumns clears rows;
  rows rebuild immediately).
- `agents_panel_render_test.go` + `agents_roster_test.go` harness.
Re-verify before editing.

## Interface Contracts (From Parent)

C2 frozen render rules:

```
token: <tts_voice>·<leg>  (bare <leg> when tts_voice empty)
haru true appends "+haru" to that leg's token
legs joined ", " (config order); truncate helper for width
column title "voice" between "type" and "active"
detail line: `voice: <tokens>` lowercase
showVoice() false -> column absent (byte-identical legacy layout)
```

Local struct for decode (do NOT import internal/rpc into tui if the
panel currently avoids it — check imports; a twin struct with matching
json tags is acceptable and keeps the panel's existing decode style):

```go
type agentVoiceLeg struct {
    Leg      string `json:"leg"`
    TTSVoice string `json:"tts_voice,omitempty"`
    Haru     *bool  `json:"haru,omitempty"`
}
// AgentSummary: VoiceLegs []agentVoiceLeg `json:"voice_legs,omitempty"`
```

### What This Leaf Exposes

- Rendered voice column + detail line (consumers: 05 docs, integration
  screenshot step; parity reference for the GUI badge).

### What This Leaf Consumes

- C1 wire key `voice_legs` (pinned; does not require 01 merged).
- Gate tests (green target).

## Tasks

### T1: model + predicate

1. Add VoiceLegs to AgentSummary with the twin struct above.
2. `showVoice()` mirroring showExec (:747) — TrimSpace-free, it is a
   slice length check.

### T2: column mechanics

1. NewAgentsPanel: add the voice column to the optional-column set
   beside exec — follow the existing exec-column insertion
   (resizeColumns / column list construction); the default 9-column
   layout must stay UNCHANGED when showVoice is false.
2. updateAgentsTable: extend the shape-flip check to
   `wantExec || wantVoice` refit logic (two independent optional
   columns: refit when EITHER flips; row append order: voice before
   exec marker cell, matching the header order "voice" then exec).
   Mind the existing comment: the exec column is appended last today —
   header order is id,status,tier,drift,cost,findings,last run,
   type,active[,voice][,exec].
3. Fitted widths: tableutil.FitWidthsMin path — add mins/weights per
   the exec precedent; narrow-viewport (`p.width < 30`) early return
   stays.

### T3: render + detail line

1. Cell text per the frozen token rules.
2. Detail view: after the existing rows, when the selected agent has
   legs, one line `voice: <tokens>` (lowercase convention).

### T4: green + pins

1. `go test ./internal/tui/ -run 'Voice|AgentsPanel|Golden' -count=1`
   (gate tests + render/roster/golden neighbors).
2. Confirm `internal/tui/testdata/golden/` sessions/agents goldens
   untouched (voice-less fixture => byte-identical; if a golden embeds
   the agents table, verify no diff).
3. `go vet ./internal/tui/`.

## Self-Verification Checklist

- [ ] Gate tests green, unedited (or dated delta).
- [ ] Voice-less fleet: rendered table identical to HEAD output.
- [ ] Both optional columns together (exec + voice) render correct
      header order.
- [ ] No new imports of internal/rpc unless the panel already imports
      it.
- [ ] Lowercase UI strings.

## Completion Report Format

```
FILES: <paths>
TESTS: commands + counts
RENDER EVIDENCE: sample table render (voice fleet fixture) verbatim
DELTAS / DISCOVERED ISSUES: evidence
```

## Review Checklist (For Review Agent)

- [ ] Token format byte-exact (`·` U+00B7 middle dot, ", " join, "+haru").
- [ ] showVoice false => zero layout change (R5).
- [ ] Cursor preservation across refit intact (updateAgentsTable tail).
- [ ] Detail line only when legs present.

## Notes

- e2e tui-flows width pins (2026-10-25 note at :552) are the hazard:
  the column must be additive-conditional or those suites red.
- Do not add a `voice` key binding to the palette/config — out of scope.
