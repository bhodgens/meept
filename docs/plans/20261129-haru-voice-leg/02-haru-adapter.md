# Haru Duplex Adapter - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests ALREADY EXIST and are committed (internal/voicechild/
> haru_e2e_test.go e2e_haru_adapter:1 + the fake server). Your job: make
> them pass. Do NOT delete, skip, weaken, or rewrite any gate test. Do
> NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with
> search_files or terminal cat. After writing a file, do NOT read it back
> - write once and stop.

## Meta

- **Parent:** ../master.md (Contract CH3)
- **Scope:** internal/voice/haru seam package + speechcpp WS adapter
- **Dependencies:** 01T gate (committed; fake server exists)
- **Estimated Context:** ~70K
- **Concurrency Group:** B

## Goal

Build the provider-agnostic duplex-engine seam (CH3) mirroring
internal/voice/omni structurally, plus the concrete speechcpp WS adapter
that speaks Contract CA. This package owns NO goroutines beyond the
session's read pump; lifecycle ownership (process spawn) belongs to leaf
03.

## Context

- internal/voice/omni/omni.go - the C-O1 seam shape to mirror (Session,
  Adapter, EventKind, ErrUnsupported-style discipline, registry in
  omni/registry.go with init-time panic on duplicates)
- internal/voicechild/omni_leg.go:1-115 - the A2 placement statement
  (why the seam lives in internal/voice, adapters mount in cmd) - read
  for DESIGN, do not modify
- Spike wire truth (frozen): CA in master.md; start fields FLAT (no
  nested options - the live server REJECTS nested); 16k input accepted
  natively (server resamples; OQ1); text events describe the NEXT frame;
  end.frames counts OUTPUT frames; one conversation per server (409)
- coder/websocket v1.8.15 is in go.mod (line 17) - use it, not gorilla

## Verified Anchors

- internal/voice/omni/omni.go:60-190 - EventKind/Event/Session/Adapter shapes to mirror
- internal/voice/omni/registry.go:16-40 - Register/Lookup with init-time panic
- internal/voicechild/omni_leg.go:112 - omniSessionFactory func shape (the mount contract)
- go.mod:17 - coder/websocket dependency
- internal/voicechild/haru_fake_test.go (committed gate infra) - the CA
  wire your adapter must satisfy; read it as the executable spec

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package haru (internal/voice/haru/):
  haru.go      - EventKind constants (CH3 verbatim), Event struct,
                 SessionConfig, Session interface, Adapter interface
  registry.go  - Register (init-time panic on dup), Lookup
  speechcpp.go - speechcppAdapter (Name() "speechcpp") + its session:
                 Connect: dial ws://addr/v1/dialogue, send FLAT start
                 {"type":"start","sample_rate":16000,"voice":ref,
                  "language":lang,"temperature":temp,...} (omit empty
                  optional fields; NEVER a nested options object),
                 await {"type":"started"}; start read pump
                 Feed: binary frame write (L16@16k chunks accepted;
                 server resamples natively); paced by CALLER
                 Duck: atomically (a) suppress EventModelAudio delivery
                 and (b) switch feed to zero-payload frames (frame loop
                 must keep pacing - spike OQ2: stopping feed alone does
                 not silence Haru)
                 Resume: restore (a)+(b)
                 Events: buffered chan (>=64; drop-oldest on overflow
                 with a WARN counter, monitor-tap discipline)
                 Close: polite {"type":"hang_up"} then socket close;
                 EventClosed emitted exactly once
  doc.go       - A2-style placement statement (mirror omni/doc.go)
```

### What This Leaf Consumes

- [Gate e2e_haru_adapter:1] - the executable CA spec - committed
- [coder/websocket] - go.mod:17

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Seam: haru.go + registry.go + doc.go with CH3-verbatim types (comment citations: omni parallels + spike facts) | Create: internal/voice/haru/haru.go, registry.go, doc.go | `go build ./internal/voice/haru/ && go vet ./internal/voice/haru/` | package absent | builds clean | Given CH3; When read; Then every type/const matches verbatim |
| T2 | speechcpp adapter session: Connect/Feed/Duck/Resume/Events/Close per CA against the committed fake | Create: internal/voice/haru/speechcpp.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruAdapter` | adapter unregistered | e2e GREEN | Given the fake server; When full dialogue; Then event sequence per CH3 |
| T3 | Duck/Resume semantics: audio suppression + zero-feed switching, atomic under concurrent Feed | Modify: internal/voice/haru/speechcpp.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruLegDuck` (04's harness; if the leg leaf is not landed, test the SESSION-level duck directly against the fake) | adapter absent | duck observable at fake | Given Duck; When fake inspects feed; Then zero-payload frames while loop continues |
| T4 | Wire-shape pins: unit test asserting the start JSON is flat (rejects regression to nested options) and 16k sample_rate is sent | Create: internal/voice/haru/speechcpp_test.go | `go test ./internal/voice/haru/` | adapter absent | unit GREEN | Given SessionConfig; When Connect; Then recorded start has flat keys incl. sample_rate:16000 |
| T5 | cmd-side registration stub compliance: adapter constructible with NewSession(addr) (the factory shape); NO cmd wiring here | Verify only | `go vet ./cmd/meept-voice/` (unchanged) | n/a | no cmd changes; vet clean | Given leaf scope; When git diff; Then cmd/ untouched |

## Self-Verification Checklist

- [ ] e2e_haru_adapter:1 GREEN against the committed fake
- [ ] Session-level duck/Resume GREEN (T3)
- [ ] Start-JSON flat-field + 16k unit pins GREEN
- [ ] Registry init-time-panic test present (duplicate Register)
- [ ] gofmt; go vet clean; no goroutine leaks (Close joins the pump; use goleak-style check or explicit done-channels)
- [ ] No TODOs; comments cite omni parallels + spike facts
- [ ] Gate tests untouched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** e2e + unit runs (last 20 lines each)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] CH3 types verbatim; omni-mirror structure (registry inversion, A2 doc)
- [ ] CA wire: FLAT start, 16k feed, text->next-frame semantics documented
- [ ] Duck = suppress + zero-feed (both halves), atomic vs Feed
- [ ] Events channel: buffered, drop-oldest + WARN counter, no blocking on slow consumer
- [ ] Close: hang_up then close, single EventClosed, pump joined
- [ ] Gate tests untouched; no cmd/ changes

Output: APPROVED or specific gaps with file + line references.

## Notes

- The session must be safe for ONE driver goroutine (the pipeline) plus
  the read pump - document the concurrency contract on the Session type.
- Barge-in sensing (EventInterrupted) is a LATER refinement: the duplex
  stream keeps listening during Haru speech (spike OQ4); emit the event
  when the server's text/audio pattern indicates user takeover, but the
  gate does not pin it - do not over-engineer.
