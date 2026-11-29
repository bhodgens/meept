# Director Lane: Voice Config — Omni Selectors, Mode Default, Per-Turn Override — Implementation Leaf

> **For the implementing agent:** Make gate T2 pass. Config additive only.
> Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** VoiceConfig + EmployeeLegConfig additive omni fields;
  defaults block; resolution helper following the ResolveProfile chain;
  per-turn override plumbing from the loop reply path (router param);
  docs/workflows note.
- **Dependencies:** 00T VALIDATED (file-disjoint from 04/01)
- **Estimated Context:** 60K
- **Concurrency Group:** C (parallel with 01)

## Goal

R3's "per-turn configurable" + owner shape's "mode default + employee_leg
row override like tts_voice" — with zero-values-me-today's-behavior.

## Context

- [internal/config/schema.go:5988] - VoiceConfig block (comment-dense style to match)
- [internal/config/schema.go:6497] - EmployeeLegConfig (pointer-override style: :6292 TurnConfirmMs *int precedent)
- [internal/config/schema.go:5446] - defaults block (TurnConfirmMs: 900)
- [internal/voice/profile.go:85-129] - resolution chain to mirror
- Validation precedent: schema.go:6367 (negative-value rejection) — mirror for mode enum.

## Verified Anchors

- [internal/config/schema.go:6048] - turn_confirm_ms field comment style
- [internal/voice/profile.go:90] - ResolveProfile signature (add ResolveOmni here or a sibling func)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/config (json keys are the C-O2 names minus *_key; AMENDED by
// A2/A3/A6: omni_voice follows tts_voice naming; omni_router +
// omni_router_timeout_ms are the C-O7 router fields; the retention
// fields below are C-O10)
type VoiceConfig struct{ ...
    OmniProvider      string `json:"omni_provider"`        // "" = cascade; "gemini" | "qwen" (A1)
    OmniModel         string `json:"omni_model"`
    OmniInjectMode    string `json:"omni_inject_mode"`     // "paraphrase" (default when omni_provider set) | "verbatim"
    OmniVoice         string `json:"omni_voice"`           // preset or clone voice id (Q-O1 gate on clone)
    OmniRouter        string `json:"omni_router"`          // "native"|"director"|"auto" — default "auto" (A3)
    OmniRouterTimeoutMs int  `json:"omni_router_timeout_ms"` // default 400 (A3)
}
// retention (A6): voice.local.record_audio DEFAULT TRUE (preserves the
// shipped default-on local recording, commit 85bf112bb);
// voice.hosted.record_audio DEFAULT FALSE. Field homes: LocalConfig
// (internal/config/schema.go:6659 — verified struct) and the VoiceConfig
// hosted side; resolution mirrors ResolveProfile row precedence
// (profile.go:90) + AGENT.md frontmatter voice_audio_retention ""|on|off.
type EmployeeLegConfig struct{ ...same set as *string/ptr overrides... }
// internal/voice
func ResolveOmni(cfg config.VoiceConfig, employeeID string) OmniProfile // row > global; zero ⇒ !OK
func ResolveAudioRetention(cfg config.VoiceConfig, employeeID, leg string, agentFrontmatter string) bool // C-O10 chain; "" frontmatter = inherit
```
// tasks T1/T2 include the C-O7 router fields (coordinated with 04/03 —
// if 03 lands first, this leaf only fills gaps; schema.go is the shared
// hot file — root serializes) AND the A6 retention fields + the dashscope
// provider row hookup per 00b Q-O7 (models.json5 "dashscope" row style,
// DASHSCOPE_API_KEY env convention — NO new env invention, same
// ${ENV} expansion as "google" :581 / "openai" :569).

### What This Leaf Consumes

- [C-O2] wire names; [C-O1] mode strings; posture chain (01/02) reads this

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Additive fields + defaults (mode default paraphrase ONLY when omni_provider set; empty elsewhere) + validation (unknown mode ⇒ config error at load, mirror :6367) | Modify: internal/config/schema.go | `go test ./internal/config/ -run Omni -count=1` | fields undefined | PASS | Given JSON5 with omni block; Then round-trips |
| T2 | ResolveOmni chain (row > global; ttsVoiceOverride-style call override) + key resolution hookup: provider/base/apiKey come from the models.json5 registry entry the daemon uses for `omni_provider` (google precedent) — call internal/llm/config resolution helper already used for text lane, NO new env var | Modify: internal/voice/profile.go (+ small daemon glue if needed) | `go test ./internal/voice/ -run ResolveOmni -count=1` | func absent | PASS | Given employee row overrides model; Then resolved |
| T3 | Per-turn override: router param on the inject path (04/01's inject frame build takes mode from a reply-scoped value when the loop provides one — e.g. TurnRunner reply-prefix or TalkDeps func; implement the LEAST invasive shape gate T2 pinned) + doc in workflows/voice-sidecar.md | Modify: internal/voice/talkloop.go ONLY if gate demands (coordinate with 04/01 — if both need talkloop.go, root serializes: this leaf re-dispatches after 01 REVIEWED) | `go test ./internal/voice/ -run OmniMode -count=1` | override ignored | PASS | Given per-turn verbatim marker; Then frame mode=verbatim |

## Self-Verification Checklist

- [ ] Legacy meept.json5 loads unchanged (no new required keys; existing config golden tests green)
- [ ] `make sync-config`/schema docs convention honored
- [ ] Zero values ⇒ cascade leg identical (ResolveOmni !OK path)
- [ ] No secret values in defaults/docs examples (GOOGLE_API_KEY ref only)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. chosen per-turn-override shape + why least-invasive.

## Review Checklist (For Review Agent)

- [ ] Pointer-vs-value choices match the local-leg additive convention
- [ ] Key resolution went through the provider registry (R4 no-new-env litmus)
- [ ] employee_leg override beats global in the table test

## Notes

- If 03/02 branch hasn't landed EventInject yet, T3 stubs on a string
  param; the frame const arrives with 04/01 (same tree, sequenced).
