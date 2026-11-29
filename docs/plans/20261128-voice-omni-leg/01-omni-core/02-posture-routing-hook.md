# R4: Data-Posture Admission for Omni Selectors — Implementation Leaf

> **For the implementing agent:** Implement ALL tasks below using TDD
> against the committed gate tests (00T T4). Do NOT commit; no git
> add/commit. Do NOT read_file existing sources (search_files/cat only);
> write each file once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Daemon-side: the keys-line emit path (internal/daemon/
  voice_keys.go) resolves an omni provider profile and consults the
  existing llm data_posture chain before populating C-O2 omni fields;
  sensitive turn + non-cleared hosted model ⇒ fields stay zero ⇒ child
  runs the cascade leg.
- **Dependencies:** 00T TESTS_VALIDATED; file-disjoint from 01
- **Estimated Context:** 55K
- **Concurrency Group:** A

## Goal

Make R4 real with NO new config gate: reuse `docs/workflows/
llm-routing-quality.md`'s posture → quality → admission chain exactly as
the text lane does. The omni model is a routable model entry; if its
resolved profile's posture forbids sensitive data, the omni selectors are
simply not emitted.

## Context

- [internal/daemon/voice_keys.go] — keysWire struct (:40) + emit site
  (:192); all voice provider selection funnels through here.
- [internal/llm/posture.go:47] — "no data_posture key anywhere routes
  all-Private"; :147 `AllowsSensitive()`; :156 reason `sensitive_data_posture`.
- [internal/voice/profile.go:90] — ResolveProfile employee_leg > global
  precedence; the omni selectors follow the same resolution shape.
- [internal/config/schema.go:6497] — EmployeeLegConfig: gains additive
  omni selector fields HERE is branch 04/02's job; this leaf reads
  whatever resolver API exists; if the fields don't exist yet at
  dispatch time, root serializes this leaf after 04/02 OR this leaf adds
  them (≤1 extra file) — orchestrator decides, records in tracking notes.
- New-daemon/old-child rule: extra keysWire fields sent always is
  invisible to an old child ONLY for `prompt`/`say` frame parsing — the
  keys decoder is tolerant (json.Unmarshal ignores unknown); pin that
  claim with the existing keys gate tests staying green.

## Verified Anchors

- [internal/daemon/voice_keys.go:40-52] - keysWire - field home
- [internal/daemon/voice_keys.go:192] - kw := keysWire{...} - emit site
- [internal/llm/posture.go:147] - AllowsSensitive - the predicate to call

## Interface Contracts (From Parent)

### What This Leaf Exposes

keysWire gains the seven C-O2 fields (additive; `turn_confirm_ms`
convention — sent always, no omitempty); function

```go
// internal/daemon — resolved omni profile after posture admission
func resolveOmniLeg(cfg config.Config, employeeID string, sensitiveTurn bool) omniLeg // zero-valued .disabled=true when not selected
```

(Exact helper name may differ; the gate tests pin BEHAVIOR not the name.)

### What This Leaf Consumes

- [C-O2 keys fields] - json names verbatim from ../master.md §C-O2
- [internal/llm posture types] - `Posture.AllowsSensitive()`, model entry
  `DataPosture` (internal/llm/models.go:349-356)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the 7 omni fields to keysWire + child-side note (decoder lands in 03/01; this leaf only daemon emit) | Modify: internal/daemon/voice_keys.go:40 region | `go build ./internal/daemon/` | — | builds | Given C-O2; When marshaling; Then keys present always |
| T2 | Posture-gated population in the emit path: resolve the omni model from config via the SAME provider-registry lookup the text lane uses (google provider in models.json5); if sensitive && !AllowsSensitive ⇒ zero ALL omni fields + one slog INFO "omni_leg_skipped_posture" | Modify: internal/daemon/voice_keys.go:192 region | `go test ./internal/daemon/ -run VoiceKeysOmniPosture -count=1` | gate T4 assertions fail | PASS | Given sensitive turn + public_only omni model; When keys line emitted; Then omni_vendor empty, stt/tts selectors intact |
| T3 | Fail-closed default: an omni vendor with NO posture annotation in models.json5 behaves per posture.go:47 (all-Private ⇒ always allowed) — test pins it, mirrors existing posture test table | Test: internal/daemon/voice_keys_omni_posture_gate_test.go — confirm green WITHOUT edits | `go test ./internal/daemon/ -run VoiceKeysOmni -count=1` | — | PASS | Given unannotated google/live model; When sensitive; Then legacy posture.go default governs (do not invent a second default) |

## Self-Verification Checklist

- [ ] Gate tests pass with ZERO diff to gate test files
- [ ] Keys line for a non-omni employee is byte-identical to before (run existing keys goldens: `go test ./internal/daemon/ -run Keys -count=1`)
- [ ] API key material never logged (reuse keysWire's redact pattern, voice_keys.go:302 `stt_key_present`)
- [ ] No new config section invented (R4: existing routing chain only)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. verify outputs (posture tests + keys goldens);
3. Whether EmployeeLegConfig fields were added here or deferred to 04/02 (deviation note).

## Review Checklist (For Review Agent)

- [ ] Posture consulted via internal/llm types, not a re-implemented copy
- [ ] INFO skip line present (telemetry O2) and key-redacted
- [ ] Byte-identity golden evidence included in the report

## Notes

- The "sensitive turn" flag source: the daemon already marks turns
  sensitive for the text lane (llm-routing-quality chain) — reuse that
  exact signal at keys-emit time (voice turns resolve keys once per call).
  AMENDED by A5 (2026-11-28): posture clearance is evaluated AT LEG
  SELECTION (dialing a hosted omni leg at all) and at DIRECTOR model
  selection (C-O7) — NOT per spoken turn: hosted models receive
  continuous realtime_input, so audio cannot be un-streamed once the leg
  is dialed. The per-call keys-emit evaluation is therefore the correct
  and only gate point (R10). MID-CALL sensitive-content escalation is an
  OWNER-OPEN-QUESTION (master §Open Questions: ignore / switch-legs-to-
  cascade [FUTURE leaf] / hangup-with-notice) — do NOT freeze a policy
  in this leaf; audio retention stays OFF hosted-side by default (C-O10)
  as the mitigation of record.
  If call-time sensitivity is later refined mid-call, that lands as the
  escalation decision's implementation, not this leaf — record as
  Discovered issue if found.
