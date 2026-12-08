# Go Gate Tests (roster voice keys + TUI column) - Test-Gate Leaf

> **DISPATCH INSTRUCTION:** You are the test implementer for this leaf.
> Write tests ONLY — no implementation code. New symbols referenced below
> (`RosterVoiceLeg`, `RosterEntry.VoiceLegs`, `AgentSummary.VoiceLegs`) do
> not exist yet: the files MUST fail to compile / fail RED for
> missing-implementation reasons, which is the gate shape. Pin exact wire
> keys from contract C1/C2 in the master. Do NOT commit. Do NOT run
> `git add`. Report results; the orchestrator commits.

## Meta

- **Role:** Leaf (test gate, Go half)
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** RED tests for C1 (roster `voice_legs` key), its byte-identity
  rule (R5), and the TUI conditional voice column (C2).
- **Dependencies:** none (runs first; gates 01, 02)
- **Estimated context:** 45K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none. Do NOT run repo-wide sweeps; run only the
  three packages named in Tasks.

## Goal

Freeze, in executable form, exactly what 01-daemon and 02-tui must ship,
so implementation cannot silently re-shape C1/C2.

## Context

- Roster RPC: `internal/rpc/roster.go` (RosterEntry, handleRoster), tests
  in `internal/rpc/roster_test.go` — mirror its existing table style,
  including the M11 byte-identity test (`TestRosterEntry_AdditiveKeysOmittedWhenZero`)
  as the model for the new R5 pin.
- Daemon wiring: `internal/daemon/roster_rpc.go`
  (`registerRosterRPC(c *Components, ...)`, `rosterEmployeeEntry`),
  config at `c.Config.Voice.EmployeeLeg` ([]EmployeeLegConfig: fields
  Employee, Leg, TTSVoice, Haru *bool — `internal/config/schema.go:6632,7392`).
- TUI: `internal/tui/agents_panel.go` (`showExec` :747 is the precedent
  the voice column must copy; `agents_panel_render_test.go` and
  `agents_roster_test.go` show the existing render/roster test harness).

## Verified Anchors

Re-verify each line before use (tree moves):
- `internal/rpc/roster.go:45-65` RosterEntry field block + omitzero comment
- `internal/rpc/roster_test.go` TestRosterEntry_JSONKeys (full-set) +
  TestRosterEntry_AdditiveKeysOmittedWhenZero (zero-shape)
- `internal/daemon/roster_rpc.go:186-206` listEmployees source closure
- `internal/tui/agents_panel.go:556-566` NewAgentsPanel column list

## Interface Contracts (From Parent)

Consumes C1 + C2 verbatim from the master (reproduced here for the
dispatch brief — the master is authoritative):

```go
// C1 (internal/rpc/roster.go):
type RosterVoiceLeg struct {
    Leg      string `json:"leg"`
    TTSVoice string `json:"tts_voice,omitempty"`
    Haru     *bool  `json:"haru,omitempty"`
}
// RosterEntry gains: VoiceLegs []RosterVoiceLeg `json:"voice_legs,omitempty"`
// C2 (internal/tui): AgentSummary gains VoiceLegs; showVoice() gates a
// conditional "voice" column; token format `tts_voice·leg` (+`+haru`),
// legs comma-joined; column absent entirely when no row carries legs.
```

### What This Leaf Exposes

Three new test files (names frozen — 01/02 make them pass):
- `internal/rpc/roster_voice_test.go`
- `internal/daemon/roster_voice_test.go`
- `internal/tui/agents_panel_voice_test.go`

## Tasks

### T1: wire-key pin (internal/rpc/roster_voice_test.go)

1. `TestRosterEntry_VoiceKeysJSON`: build a fully-populated entry
   (`VoiceLegs` with 2 legs: `{Leg:"local",TTSVoice:"vc_nicodemus",Haru:ptr(true)}`
   and `{Leg:"phone",TTSVoice:"vc_secretary"}`), marshal, assert exact
   key set on a row: `voice_legs` + inner `leg`/`tts_voice`/`haru`
   present; haru absent on the second leg.
2. `TestRosterEntry_VoiceOmittedWhenEmpty`: nil and empty-slice entries
   marshal byte-identical to the same entry with VoiceLegs unset
   (compare against the existing M11 zero-shape baseline string,
   following TestRosterEntry_AdditiveKeysOmittedWhenZero).
3. `TestRosterHandler_StampsVoiceThroughMerge`: a deps-provided employee
   source row with VoiceLegs survives `handleRoster` merge with Type
   stamped `employee`; agent/bot source rows keep the key absent.

### T2: daemon source pin (internal/daemon/roster_voice_test.go)

1. `TestRosterVoiceLegs_FromEmployeeLegConfig`: construct Components with
   a Config whose `Voice.EmployeeLeg` has companion(local,vc_nicodemus,
   haru=true) + two secretary rows (phone,vc_secretary) + one row for an
   employee id NOT hired ("ghost"). Register roster RPC through the REAL
   `registerRosterRPC` against the capture-server pattern used in
   `roster_rpc.go:209-223` (copy how existing daemon roster tests build
   Components — check `internal/daemon/*_test.go` for the harness; if no
   harness exists for registerRosterRPC, call it with a minimal
   Components{Config, EmployeeManager fake} exactly as roster_rpc.go's
   own tests do).
2. Assertions: companion/secretary employee rows carry voice_legs in
   CONFIG ORDER (companion: 1 leg; secretary: 1 leg); the ghost row is
   NOT attached to any roster row (config row without a hired employee
   is inert); registry-agent rows never carry voice_legs.
3. `TestRosterVoiceLegs_NilConfigSafe`: `c.Config == nil` or empty
   EmployeeLeg -> roster answers valid rows, zero voice_legs keys, no
   panic.

### T3: TUI render pin (internal/tui/agents_panel_voice_test.go)

1. `TestAgentsPanel_ShowVoiceColumn`: feed a roster with one employee row
   carrying voice_legs; assert the table renders a "voice" column whose
   cell for that row is exactly `vc_nicodemus·local+haru` (haru ptr
   true), and multi-leg row renders `vc_nicodemus·local+haru, vc_secretary·phone`
   style tokens (pick the fixture rows to cover both).
2. `TestAgentsPanel_VoiceColumnAbsent`: no row carries legs -> column
   list byte-identical to today's (no "voice" title anywhere in render
   output); mirror how existing tests assert the exec column absence.
3. `TestAgentsPanel_DetailVoiceLine`: detail view for a voice-bound
   selection contains `voice: vc_nicodemus·local+haru` (lowercase rule).

### T4: run + report

`go vet ./internal/rpc/ ./internal/daemon/ ./internal/tui/` then
`go test ./internal/rpc/ -run Voice -count=1` (expect compile failure =
RED, that IS the pass condition for a gate leaf; record the exact error).
Same for daemon + tui. Do not chase green.

## Self-Verification Checklist

- [ ] All three files exist and fail ONLY on missing symbols
      (`undefined: RosterVoiceLeg` etc.), not on typos in existing code.
- [ ] No implementation file touched (`git status` clean outside the 3
      new test files).
- [ ] Test names byte-match the list above (01/02 briefs cite them).
- [ ] Existing suites still compile when the new files are excluded.

## Completion Report Format

```
FILES: <3 paths>
RED EVIDENCE: first compile/test error per package (verbatim, one line)
DELTAS: any contract ambiguity found + the reading you pinned
DISCOVERED ISSUES: new problems found (evidence)
```

## Review Checklist (For Review Agent)

- [ ] Contracts C1/C2 quoted exactly (keys, token format, order rules).
- [ ] R5 byte-identity test compares FULL row JSON, not key presence.
- [ ] Ghost-config case included (unhired employee row inert).
- [ ] No assertion invented beyond the master (e.g. persona names —
      forbidden by C1 ruling).

## Notes

- staticcheck/U1000 gate: unreferenced test helpers fail the hook — keep
  every helper called.
- If the daemon Components harness makes T2 unreasonably heavy, degrade
  the test to the capture-server path already used in
  `roster_rpc.go:209` and note it as a DELTA; do not skip the ghost-row
  assertion (it is the L12-split analogue).
