# voice-omni Hermetic Suite — Implementation Leaf

> **For the implementing agent:** Make the committed skeleton tests pass:
> fill scenario bodies, fake-server scripting, timing. Do NOT delete,
> skip, weaken, or rewrite skeleton assertions — if one contradicts the
> frozen contracts or reality, STOP and report to the orchestrator.
> Do NOT commit.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** e2e/suites/voice-omni full implementation S1-S5 + fake Live
  server promotion + flake pass.
- **Dependencies:** 06/00T VALIDATED
- **Estimated Context:** 90K
- **Concurrency Group:** D

## Goal

The owner-facing acceptance proof: "a full call runs on a hosted omni
leg: hosted-turn dispatch → loop reply → paraphrase AND verbatim
injection → transcript rows both roles + event ring kinds → barge-in via
fake VAD interruption → posture denial falls back to cascade."

## Context

- The committed skeletons (00T) ARE the spec; fake fixture from
  internal/voice/omni/gemini (promoted geminitest or copy — per 02/00T note).
- [e2e/suites/voice-local/*] - bring-up, piper shim (cascade fallback needs a working local TTS in S5), event client dial pattern.

## Verified Anchors

- [e2e/suites/voice-local/voice_bargein_ev_test.go] - ev_path dial + clear-line assert shape
- [internal/voice/events.go:33-69] - EventKind names S1/S4 assert

## Interface Contracts (From Parent)

### What This Leaf Exposes

Green suite `voice-omni` + fake parity evidence (t.Log tx/rx dumps on
failure — built in, repo rule).

### What This Leaf Consumes

- [C-O2..C-O6]; [master Integration Test Plan] command set

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | S1 happy call fleshed: fake script (setup ok, vad turn, audio out), asserts: dispatch happened (event ring `heard`+`prompt_dispatch`), inject received by fake, assistant transcript row, `.raw` recording exists non-zero — A8 SCOPING: the S1 harness config sets `voice.hosted.record_audio: true` for this scenario (C-O10 default is false; the no-.raw default case is S9's TestOmniRetentionOff) | Modify: e2e/suites/voice-omni/*_test.go | `go test -p 2 -tags e2e ./e2e/suites/voice-omni/ -run TestOmniCall -count=1` | skeleton RED | PASS | Given full stack (record_audio=true); Then all four asserts |
| T2 | S2+S3: paraphrase vs verbatim wire evidence (fake-side captured frames decoded + asserted; verbatim per C-O5: tool round-trip OR duck+splice sequence incl. child.log INFO) | same | `-run TestOmniInject` | — | PASS | Given each mode; Then mechanism-specific proof |
| T3 | S4: interrupt latency assert bounded (< generous ms), clear event on the dialed listener, ONE interrupt (R5 no-double-fire across fake mic loudness) | same | `-run TestOmniBargeIn` | — | PASS | Given mid-output barge; Then clear + single interrupt |
| T4 | S5: posture-denied omni config ⇒ cascade ran (piper shim speaks; fake Live connection count == 0) | same | `-run TestOmniPostureFallback` | — | PASS | Given sensitive; Then cascade proven |
| T5 | Flake pass: `-count=2` twice + `-p 2` full-suite co-run with voice-local (port exhaustion rule); tighten budgets ONLY with evidence | same | `go test -p 2 -tags e2e ./e2e/suites/voice-omni/... ./e2e/suites/voice-local/... -count=1` | — | both PASS | Given co-run; Then green |

## Self-Verification Checklist

- [ ] Zero skeleton assertion edits (git diff shows only body fills)
- [ ] Failure paths dump fake tx/rx parity logs (rule pre-loaded)
- [ ] No real GOOGLE_API_KEY touched; fake-only, hermetic env
- [ ] Suite added wherever the manifest registers voice-local (grep-verified location)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. two green run outputs; 3. any contract-vs-reality
mismatch found (STOPPED cases listed).

## Review Checklist (For Review Agent)

- [ ] S1 covers BOTH transcript roles + event kinds (owner's explicit list)
- [ ] Verbatim evidence matches the frozen C-O5 amendment exactly
- [ ] Suite green in master Phase-4 sweep without edits

## Notes

- Telemetry INFO lines asserted via child.log at $MEEPT_HOME/voice/
  child.log (childproc.go:196 childLogPath) — the existing persist path,
  not a new sink.
