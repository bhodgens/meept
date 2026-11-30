# Haru Child Leg - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests ALREADY EXIST and are committed (internal/voicechild/
> haru_e2e_test.go: e2e_haru_leg_duck:1, e2e_haru_duck_cap:1,
> e2e_haru_bargein:1, e2e_cascade_regression:1, e2e_keysline_haru:1-2).
> Your job: make them pass. Do NOT delete, skip, weaken, or rewrite any
> gate test. Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat. After writing a file, do NOT read it
> back - write once and stop.

## Meta

- **Parent:** ../master.md (Contracts CH2, CH3, CH5)
- **Scope:** the construction switch + pipeline attach (haru_leg.go) + cmd mount
- **Dependencies:** 01 (selectors), 02 (adapter), 03 (pool) — all landed
- **Estimated Context:** ~85K
- **Concurrency Group:** C

## Goal

The heart: a keys frame with a non-empty haru_addr attaches a Haru
session to the EXISTING cascade pipeline. The cascade stays authoritative
(STT dispatch, say synthesis, barge-in latch all unchanged); Haru adds
phatic audio, duck/inject choreography, and resume. This mirrors the
omni leg's one-construction-site switch (O1-style invariant) and ports
the spike bridge's PROVEN semantics to Go.

## Context

- internal/voicechild/omni_leg.go - THE template: read fully. Its
  one-construction-site switch, byte-identical cascade fallback, and
  telemetry-name discipline are the pattern. Do NOT modify omni files.
- internal/voicechild/child.go - Child struct: omniFactory mount at 76,
  SetOmniSessionFactory at 267 (COPY the shape for
  SetHaruEngineFactory); pipeline registry (getPipeline/registerPipeline/
  dropPipeline) is where per-call attach lives
- internal/voicechild/pipeline.go - the say-stream worker + played-edge
  emission (the spike's inject path replaces the OUTPUT leg only; STT
  dispatch upstream is untouched)
- Spike semantics (frozen, all PROVEN): duck = mute model audio + ZERO-
  FEED (stopping feed alone does not silence Haru - OQ2); hard cap 130
  frames with phatic re-engage on cap; speaker_mix injection (audio to
  the .out socket directly; Haru never hears content); played edge after
  the FINAL injected byte; barge-in clear aborts inject and resumes Haru
  immediately; Haru's own text stream is OBSERVED (telemetry only).
- The engine pool is mounted from cmd/meept-voice (A2 - child cannot
  import providers): SetHaruEngineFactory(func(cfg) (haruSessionSource,
  error)) where haruSessionSource.Acquire matches CH4.

## Verified Anchors

- internal/voicechild/omni_leg.go:1-115 (placement + mapping table), :112 (factory type), :872 (session capability probe pattern)
- internal/voicechild/child.go:76,267-275 (factory mount + getter pattern)
- internal/voicechild/keys.go - CH2 selectors (landed by 01)
- internal/voice/AGENTS.md C1 - played-edge contract: exactly ONE played frame after the FINAL byte of a last:true stream; NEVER for aborted streams
- gate tests (committed): internal/voicechild/haru_e2e_test.go - the executable spec for every CH5 semantic

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/voicechild/haru_leg.go:
  // Switch (mirrors omni O1): keys frame with non-empty HaruAddr AND a
  // mounted engine factory -> attach; otherwise cascade byte-identically.
  type HaruEngineSource interface { // cmd mounts the providers pool behind this
      Acquire(ctx) (addr string, release func(), err error)
  }
  Child.SetHaruEngineSource(src HaruEngineSource)   // nil-safe setter (typed-nil rule)
  // Per-call attach on pipeline registration when selectors present:
  //   Acquire -> haru.Lookup("speechcpp").NewSession(addr) -> Connect
  //   mic fan-out: existing STT path UNCHANGED + session.Feed(chunk)
  //   say handling: duck (cap = HaruMaxDuckFrames or 130) -> existing TTS
  //     synth -> inject to .out -> played after final byte -> Resume
  //   duck-cap policy: cap+grace exceeded -> Resume (phatic re-engage),
  //     delivery continues unmuted; telemetry haru_duck_cap_reengaged
  //   clear (barge-in): abort inject ctx (no played for aborted stream)
  //     + immediate Resume
  //   call end: session Close + release (pool lease back)
  // Telemetry (names only, C4): haru_leg_attached, haru_duck_start,
  //   haru_duck_end, haru_inject_done, haru_duck_cap_reengaged, haru_resume
cmd/meept-voice/main.go:
  // mount: engine pool (03) behind HaruEngineSource + adapter registration
  // (haru.Register(speechcppAdapter{})), mirroring the omni factory block
  // at main.go:129-140. Mount is conditional on voice.haru.enabled.
```

### What This Leaf Consumes

- [CH3 Session/Adapter] - landed by 02
- [CH4 pool via HaruEngineSource] - landed by 03, mounted in cmd
- [CH2 selectors] - landed by 01
- [Gate e2e tests] - committed (the executable spec)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Switch + setter: SetHaruEngineSource (nil-safe) + attach gate on keys selectors; e2e_keysline_haru:1-2 + e2e_cascade_regression:1 GREEN | Create: internal/voicechild/haru_leg.go | `go test -tags e2e ./internal/voicechild/ -run 'TestE2EKeysLineHaru|TestE2ECascadeNoHaru'` | leg absent | gates GREEN: attach only with haru_addr+source | Given both keys shapes; When pipeline registers; Then haru dials only for selector frames |
| T2 | Mic fan-out: existing chunk path UNCHANGED + session.Feed on attached calls (no paced-loop regression: fan-out must not add latency to the STT path - async handoff) | Modify: internal/voicechild/haru_leg.go (+ minimal pipeline hook point) | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruAdapter` (still GREEN) + `go test ./internal/voicechild/` | n/a | full child suite GREEN | Given attached call; When mic chunks flow; Then STT timing unchanged, fake server sees 16k feed |
| T3 | Duck/Resume on say: e2e_haru_leg_duck:1 GREEN (mute+zero-feed; model audio suppressed; resume restores) | Modify: internal/voicechild/haru_leg.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruLegDuck` | gate RED | gate GREEN | Given say on attached call; When duck+inject; Then fake observes zero-feed window then restore |
| T4 | Duck-cap re-engage: e2e_haru_duck_cap:1 GREEN (cap from selector, default 130; re-engage within cap+grace; telemetry name exact) | Modify: internal/voicechild/haru_leg.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruDuckCap` | gate RED | gate GREEN | Given cap=130 and a 200-frame inject; When inject runs; Then resume lands <= cap+grace |
| T5 | Inject + played edge: inject audio to .out during duck; ONE played after FINAL byte of last:true; aborted (clear) inject emits NO played; e2e_haru_bargein:1 GREEN | Modify: internal/voicechild/haru_leg.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruBargeIn` | gate RED | gate GREEN | Given inject in flight; When clear; Then no played + immediate Resume |
| T6 | cmd mount: pool + adapter registration conditional on voice.haru.enabled; register Pool.Stop on shutdown path | Modify: cmd/meept-voice/main.go | `go build ./... && go vet ./cmd/meept-voice/` | n/a | builds; mount wired (grep-verified caller) | Given enabled config; When child starts; Then source mounted; disabled = no mount |
| T7 | Session lifecycle: Close + release on call end (dropPipeline hook); error-ended session releases lease and logs (never leaks a lease) | Modify: internal/voicechild/haru_leg.go | `go test ./internal/voicechild/ -run TestHaruLegLifecycle` (new unit test in haru_leg_lifecycle_test.go) | n/a | unit GREEN: no lease leak on error paths | Given call end or session error; When pipeline drops; Then Close+release exactly once |

## Self-Verification Checklist

- [ ] ALL committed haru e2e gates GREEN (run the full -tags e2e suite)
- [ ] Cascade regression pin GREEN (no-haru keys = zero haru activity)
- [ ] Played-edge contract honored exactly (one frame, final byte, never aborted)
- [ ] STT path latency unchanged (fan-out async; no new locks on the chunk path)
- [ ] Typed-nil guard on SetHaruEngineSource; no I/O under mutex (C4)
- [ ] gofmt; go vet; full `go test ./internal/voicechild/` GREEN; gate files untouched
- [ ] grep production callers: SetHaruEngineSource called from cmd mount; telemetry kinds emitted

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** full e2e + unit runs (last 20 lines each)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] O1-style switch: byte-identical cascade fallback proven by pin
- [ ] CH5 semantics all present (duck/mute+zero-feed, cap re-engage, speaker_mix inject, played, barge-in resume, lifecycle)
- [ ] omni files untouched; patterns mirrored not forked
- [ ] Telemetry names exact, no text/keys in logs (C4)
- [ ] cmd mount conditional + shutdown-registered
- [ ] Gate tests untouched; repo builds; child suite GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- user_stream inject mode exists in config (CH1) but the PROVEN default
  is speaker_mix; implement the mode field as a selector only where it
  changes the inject destination, and log a WARN when user_stream is
  selected (react-not-relay finding, spike 02-answers.md).
- The Haru self-text stream is telemetry-only in this tree (observed,
  logged at DEBUG, never dispatched) - brain content comes from STT
  finals via the existing path. Keep it that way.
- If pool Acquire fails at attach: fall back to cascade for that call
  with a WARN (haru_pool_unavailable) - a haru-configured employee must
  not lose voice because the pool is exhausted.
