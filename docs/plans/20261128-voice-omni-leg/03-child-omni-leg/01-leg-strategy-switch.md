# Child Leg: Strategy Switch + Additive Keys Decoding — Implementation Leaf

> **For the implementing agent:** Make gate T1/T2 pass. Do NOT weaken gate
> tests. Do NOT commit. Explore via search_files/cat; write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** keys decoder gains C-O2 omni fields; pipeline constructs an
  audio-leg strategy (cascade default | omni via omni.Lookup); omni audio
  IN path (mic chunks → SendAudio) wired; docs updates for the leg.
- **Dependencies:** 00T VALIDATED (incl. turn-streaming rebase)
- **Estimated Context:** 80K
- **Concurrency Group:** A-seq (first)

## Goal

The seam: one switch point selects the leg; the child's frame loop and
every cascade code path stay as they are (R1 composability with the
sibling tree; O1 byte-identity).

## Context

- [internal/voicechild/keys.go:15-33,228] - decoder struct + apply site (add fields here)
- [internal/voicechild/pipeline.go] - construction site (New/open-frame handler) — locate the exact strategy hook at dispatch: search `func NewPipeline|openLocal|setup`
- [internal/voicechild/clips.go:84-88] - Resampler seam (for 03/03, not here)
- [internal/voice/AGENTS.md "Sockets (C2)"] - chunk invariants; add an omni-leg bullet (task T3)

## Verified Anchors

- [internal/voicechild/keys.go:135] - String() redact line — extend with omni_vendor + redacted omni_key presence
- [internal/voicechild/providers/providers.go:50] - vendor const naming precedent

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voicechild
type audioLegStrategy int // or a small interface; ONE construction site
const (legCascade audioLegStrategy = iota; legOmni)
// keys struct fields: OmniKey, OmniVendor, OmniModel, OmniBaseURL,
// OmniVoice, OmniInjectMode, OmniRecordAudio, OmniSystemInstruction
// (json names byte-exact per C-O2 amended: omni_key rides the stt_key/
//  tts_key pattern internal/daemon/voice_keys.go:43-44; omni_voice
//  follows tts_voice naming — A2; omni_record_audio bool default false
//  on the wire — A6)
```

### What This Leaf Consumes

- [C-O1] omni.Lookup/Session/SendAudio; [C-O2] wire names; [C-O6] framing

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Decoder additive fields + String()/redact extension; absent ⇒ zero values (old-daemon line) | Modify: internal/voicechild/keys.go | `go test ./internal/voicechild/ -run TestOmniKeys -count=1` | fields undefined | PASS | Given line without omni keys; Then legCascade |
| T2 | Strategy switch at construction: omni_vendor!="" && omni.Lookup ok ⇒ build session (SessionConfig from keys + provider-registry-resolved key passed daemon-side already; vendor values "gemini" OR "qwen" — both mount through the SAME registry seam, amendment A1; construction happens CHILD-SIDE per the A2 placement pin — providers factory or cmd/meept-voice closure, matching 01/01's finalized home), start, pump mic chunks to SendAudio; lookup fail ⇒ slog WARN + cascade fallback (never dead call) | Modify: internal/voicechild/pipeline.go (minimal hooks) + Create: internal/voicechild/omni_leg.go (event pump skeleton) | `go test ./internal/voicechild/ -run TestOmniLegSelect -count=1` | switch absent | PASS | Given omni keys + fake Live; Then setup reached, STT path never dialed |
| T3 | Docs: voice AGENTS.md omni-leg bullet under Sockets/Media + docs/workflows/voice-sidecar.md short section | Modify: internal/voice/AGENTS.md, docs/workflows/voice-sidecar.md | `make agents-check` | — | PASS | Given new leg; Then invariant docs describe the seam |

## Self-Verification Checklist

- [ ] Existing voicechild suite green UNMODIFIED (zero diffs to pre-existing test files)
- [ ] keys golden byte-identity for legacy lines (gate T1)
- [ ] No new goroutine leak (session pump tied to pipeline ctx)
- [ ] WARN-fallback path tested in report (vendor typo ⇒ cascade, call lives)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test outputs; 3. exact switch-site diff summary for
reviewer; 4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] pipeline.go diff is seam-only (a reviewer counts non-omni lines touched — target ≤10)
- [ ] Failure of ANY omni prerequisite degrades to cascade silently-but-loudly (WARN), never fails the call
- [ ] AGENTS.md ≤16 KiB after bullet (agents-check)

## Notes

- System-instruction content (greeting persona) is branch 04's config
  work; here it's a passthrough string.
