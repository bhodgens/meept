# Haru Daemon Wiring - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests ALREADY EXIST and are committed (internal/daemon/
> voice_haru_keys_test.go). Your job: make them pass. Do NOT delete, skip,
> weaken, or rewrite any gate test. Do NOT commit - the orchestrator
> handles all git operations after review. Do NOT use read_file on
> existing source files - explore with search_files or terminal cat.
> After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../master.md (Contracts CH1, CH2, CH5)
- **Scope:** daemon-side keys emission for admitted haru-leg calls
- **Dependencies:** 01 (selectors + config)
- **Estimated Context:** ~50K
- **Concurrency Group:** C

## Goal

The daemon emits the six haru selectors on a call's C1 keys line exactly
when the call admits to the haru leg: employee tri-state admits AND
voice.haru.enabled AND the pool is configured. Every other call's keys
line is byte-identical to today. This mirrors the omni emission block
(voice_keys.go:425-445, kw.OmniVendor pattern).

## Context

- internal/daemon/voice_keys.go - the emitter: cascade selectors built
  first; omni admission block at ~425 (omniLegAdmitted + kw.OmniVendor).
  The haru block follows the same shape AFTER the omni block with its own
  admission guard. NOTE the mutual-exclusion question (see Notes).
- internal/daemon/AGENTS.md - typed-nil rule, telemetry discipline
- Admission order per CL4 precedence: employeeLeg row haru tri-state >
  voice.haru.enabled; the omni admission uses its own model-choice chain
  (ResolveOmni) - haru admission is INDEPENDENT of omni admission: a
  call admits to haru leg when haru says yes and omni does NOT (omni
  wins ties; haru is the local-duplex alternative, not a stacking)

## Verified Anchors

- internal/daemon/voice_keys.go:143-152 - omni vendor comment block + selector fields
- internal/daemon/voice_keys.go:425-445 - omniLegAdmitted + kw.OmniVendor emission block (the shape to mirror)
- internal/voice/profile.go:91 - ResolveProfile (leg resolution feeding the keys builder)
- internal/config/schema.go - VoiceHaruConfig + EmployeeLegConfig.Haru (landed by 01)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/daemon/voice_haru.go:
  func (w *VoiceWiring) haruLegAdmitted(cfg config.VoiceConfig,
      employeeID, leg string) bool
  // true when: voice.haru.Enabled AND (employee row Haru == true OR
  // row nil AND global enabled) AND BinaryPath+ModelPath non-empty.
  // Omits when omni already admitted for the same call (omni precedence).
internal/daemon/voice_keys.go (modify):
  // after the omni block: if haruLegAdmitted -> kw.HaruAddr =
  // "ws://127.0.0.1:<port>" (port = BasePort; the POOL decides the
  // concrete instance at child-attach time - the daemon names the
  // RANGE head only), kw.HaruVoiceRef, kw.HaruCard (compact JSON of
  // HaruCardConfig), kw.HaruTemperature, kw.HaruMaxDuckFrames,
  // kw.HaruInjectMode - all from resolved config, all omitted when not
  // admitted (CH2 omitempty).
internal/daemon/voice_haru_keys_test.go (gate, committed)
```

### What This Leaf Consumes

- [CH1 config] - landed by 01
- [CH2 selectors] - landed by 01
- [Gate test] - committed

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Admission predicate: haruLegAdmitted with tri-state resolution, enabled+paths guard, omni-precedence exclusion | Create: internal/daemon/voice_haru.go | `go test ./internal/daemon/ -run TestHaruLegAdmitted` | fn absent | gate GREEN | Given (config, employee, leg, omni-admitted); When predicate; Then exact truth table per CH5 |
| T2 | Emission block: keys line carries the six selectors for admitted calls, all omitempty-honest for everyone else | Modify: internal/daemon/voice_keys.go | `go test ./internal/daemon/ -run TestVoiceKeysHaruEmission` | block absent | gate GREEN | Given admitted call; When keys built; Then six selectors present with resolved values |
| T3 | Absent-invariant: non-admitted call keys line byte-identical to pre-haru emission (marshal-shape pin mirroring the child T5) | Modify: internal/daemon/voice_haru_keys_test.go additions NOT allowed (gate file); write internal/daemon/voice_haru_invariant_test.go | `go test ./internal/daemon/ -run TestVoiceKeysHaruAbsent` | n/a (new file) | pin GREEN | Given non-admitted call; When keys JSON; Then zero haru_* keys |
| T4 | Card blob: HaruCard marshaled compact from resolved config (name/persona/language/backchannel/eop_bias); defaults applied (language en, eop 0.5? NO - default 0.0 unless config; the 0.5 was a spike TUNING result, config default stays 0.0) | Modify: internal/daemon/voice_haru.go | `go test ./internal/daemon/ -run TestHaruCardBlob` | n/a | unit GREEN | Given card config; When marshaled; Then compact JSON keys exactly match HaruCardConfig tags |

## Self-Verification Checklist

- [ ] Gate test GREEN; gate file untouched (new invariant file is additive)
- [ ] Non-admitted emission byte-identical (the pin)
- [ ] Omni precedence: omni-admitted call NEVER carries haru selectors
- [ ] No key/path material in logs (the keys String() redaction covers display; do not log the card blob at INFO)
- [ ] gofmt; go vet; `go build ./...`; grep production callers of haruLegAdmitted (the keys builder)
- [ ] gendoc comment added for the emission behavior per repo convention

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** daemon gate runs (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Truth table exact: tri-state x enabled x paths x omni-precedence
- [ ] Absent-invariant pin present and GREEN
- [ ] Values flow from resolved config (employee row > global), matching ResolveProfile precedence style
- [ ] No secrets/log leakage; telemetry names only
- [ ] Gate tests untouched

Output: APPROVED or specific gaps with file + line references.

## Notes

- The addr the daemon emits is the RANGE HEAD (BasePort); the child's
  pool Acquire picks the concrete instance. This keeps the daemon
  instance-agnostic and the keys line stable.
- EopBias config default is 0.0; the spike's +0.5 is a RECOMMENDED
  tuning value recorded in docs (06), not a code default.
