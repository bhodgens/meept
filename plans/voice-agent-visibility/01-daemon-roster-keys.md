# Daemon Roster Voice Keys - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The
> gate tests `internal/rpc/roster_voice_test.go` and
> `internal/daemon/roster_voice_test.go` are committed (TESTS_VALIDATED).
> Make them GREEN without editing them unless a finding proves a test
> wrong — then record a dated delta comment in the test AND report it.
> Do NOT commit. Do NOT run `git add`. Report results; the orchestrator
> commits.

## Meta

- **Role:** Leaf
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** Add `voice_legs` to the roster wire type (C1) and populate
  it from `voice.employee_leg` config in the daemon source closures.
- **Dependencies:** 00T-go gate (TESTS_VALIDATED)
- **Estimated context:** 60K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** `go test -p 2` on the two touched packages only.

## Goal

Every roster row for a hired employee that has `[voice].employee_leg`
config rows carries `voice_legs` in config order; every other row stays
byte-identical to today (R5).

## Context

- Wire type + merge handler: `internal/rpc/roster.go` (RosterEntry :45,
  handleRoster stamp order :100-111).
- Daemon sources: `internal/daemon/roster_rpc.go` — `registerRosterRPC`
  closure set (:137+); employee rows built in `rosterEmployeeEntry`;
  ONE snapshot per call already exists (`rosterEmployeeSnapshot`) —
  extend the snapshot, do not add a second config read.
- Config: `c.Config.Voice.EmployeeLeg []EmployeeLegConfig`
  (`internal/config/schema.go:6632`; fields Employee, Leg, TTSVoice,
  Haru *bool at :7392+). Components carries `Config` (check the field
  name in `internal/daemon/components.go`).
- Precedent doc-comment style: cite this plan + purpose on every added
  field (the M11 block, roster.go:55-64).

## Verified Anchors

- `internal/rpc/roster.go:45-65,100-113`
- `internal/daemon/roster_rpc.go:60-125 (snapshot),186-206 (employee source),209-223 (capture server)`
- Gate tests: `internal/rpc/roster_voice_test.go`,
  `internal/daemon/roster_voice_test.go` (committed; names frozen)
Re-verify before editing (line refs drift).

## Interface Contracts (From Parent)

C1 verbatim (authoritative in master):

```go
// internal/rpc/roster.go:
type RosterVoiceLeg struct {
    Leg      string `json:"leg"`
    TTSVoice string `json:"tts_voice,omitempty"`
    Haru     *bool  `json:"haru,omitempty"`
}
// RosterEntry: VoiceLegs []RosterVoiceLeg `json:"voice_legs,omitempty"`
```

Rules: employee rows only; config order preserved; a config row whose
`employee` id is not in the employee snapshot is inert (never surfaces);
nil Config / empty list = no key anywhere.

### What This Leaf Exposes

- `rpc.RosterVoiceLeg` (exported — docs gate picks it up; 02/03/04
  decode `voice_legs`).
- roster JSON rows for voice-bound employees gain the key.

### What This Leaf Consumes

- Gate tests T1-T2 (make green).
- `config.VoiceConfig.EmployeeLeg` (existing, read-only).

## Tasks

### T1: wire type (internal/rpc/roster.go)

1. Add `RosterVoiceLeg` with doc comment (mirrors
   EmployeeLegConfig routing keys; additive per the M11 precedent;
   zero-omitted at the ENTRY level — empty slice = key absent).
2. Add `VoiceLegs []RosterVoiceLeg \`json:"voice_legs,omitempty"\`` to
   RosterEntry after the M11 block, with the same style provenance
   comment citing plans/voice-agent-visibility.
3. Do NOT touch handleRoster (stamp order preserved: only Type is
   overwritten, VoiceLegs rides through).

### T2: snapshot + source (internal/daemon/roster_rpc.go)

1. Extend `rosterEmployeeSnapshot` with
   `voiceLegs map[string][]rpc.RosterVoiceLeg`, built once in
   `takeRosterEmployeeSnapshot` from `c.Config.Voice.EmployeeLeg`:
   group rows by Employee in config order; skip ids not in `snap.ids`
   (the ghost rule); nil-safe on `c.Config == nil`.
2. In `rosterEmployeeEntry` (or the employee source loop), set
   `entry.VoiceLegs = snap.voiceLegs[emp.ID]`.
3. Haru: copy the *bool through (tri-state; nil stays absent on wire).

### T3: green + regression

1. `go test ./internal/rpc/ -count=1` (gate + existing roster tests).
2. `go test ./internal/daemon/ -run Roster -count=1`.
3. `go vet ./internal/rpc/ ./internal/daemon/`.
4. `staticcheck ./internal/rpc/ ./internal/daemon/` (U1000 gate: the new
   type is referenced; no dead helpers).
5. Byte-identity proof: run the pre/post marshal comparison the gate
   test does; paste the golden string in the report.

## Self-Verification Checklist

- [ ] Both gate test files GREEN without edits (or delta-commented).
- [ ] Zero voice_legs leakage onto agent/bot rows.
- [ ] One snapshot read per invocation preserved (no second
      ListEmployees/config walk per row).
- [ ] gofmt clean; doc comments on every exported addition.

## Completion Report Format

```
FILES: <paths touched>
TESTS: exact commands + pass counts (verbatim tails)
BYTE-IDENTITY: baseline vs voice-less row (paste both JSON strings)
DELTAS / DISCOVERED ISSUES: with evidence
```

## Review Checklist (For Review Agent)

- [ ] Wire keys byte-exact vs C1 (`voice_legs`, `leg`, `tts_voice`, `haru`).
- [ ] Ghost config rows inert; config order preserved.
- [ ] Snapshot L12 discipline intact (single employee read).
- [ ] Existing roster_test.go + components tests untouched and green.
- [ ] Docs side: exported type has a doc comment (make docs-check will
      run at integration; fix obvious gaps here).

## Notes

- Live config to test against: `~/.meept/meept.json5` voice.employee_leg
  rows (companion local/vc_nicodemus/haru true; secretary phone/
  vc_secretary). Never edit it from this leaf.
- If Components stores config differently than `c.Config` (name drift),
  adapt the read site — the closure shape, not the field path, is the
  contract.
