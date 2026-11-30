# Haru Leg E2E Gate Tests - Test Leaf

> **For the implementing agent:** You are the TEST implementer for this
> leaf. Write tests ONLY. Do NOT write or modify implementation files.
> Tests must fail RED for missing-implementation reasons. Do NOT commit -
> the orchestrator handles all git operations. Do NOT use read_file on
> existing source files - explore with search_files or terminal cat.
> After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../master.md (Contracts CH3-CH5; Test Gate matrix e2e rows)
- **Scope:** Hermetic e2e suite: fake speech.cpp WS server + leg-attach,
  duck/inject/played/barge-in/pool assertion chains
- **Dependencies:** none (RED by design until 02-05 land)
- **Estimated Context:** ~55K
- **Concurrency Group:** A

## Goal

Build the hermetic proof that the Haru leg works end-to-end WITHOUT a
real speech.cpp process: a fake server faithful to Contract CA (flat
start fields, started/text/binary-audio/end events, 3200-sample frames),
an engine-pool fake (TCP listeners on leased ports), and assertion chains
for every CH5 semantic. These tests are the integration gate; the spike's
live measurements remain the reality anchor.

## Context

- internal/voicechild/ has a fake-live-child precedent:
  fakelive_child_test.go - copy its harness shape
- e2e tier rules: internal/voice/AGENTS.md + docs/workflows/e2e-testing.md;
  fixtures are _test.go files with `//go:build e2e` tags; run with
  `go test -tags e2e`
- The omni gate tests (omni_leg_gate_test.go) show how a leg is exercised
  through its registry seam without real vendor wiring - mirror that
  (test-binary adapters register under real registry names)
- Contract CA wire truth (frozen, from spike): client sends
  {"type":"start", ...FLAT fields...} then binary L16@24k (server-side
  resample accepts 16k) 3200-sample frames; server replies {"type":
  "started",...}, per-frame binary audio + {"type":"text","text":...},
  {"type":"end","frames":N,"samples":M}

## Verified Anchors

- internal/voicechild/fakelive_child_test.go - fake child harness precedent
- internal/voicechild/omni_leg_gate_test.go - registry-seam test shape
- internal/voicechild/keys.go:48-53 - omni_vendor switch precedent (haru_addr mirrors it)
- go.mod:17 - coder/websocket v1.8.15 (use this, NOT gorilla, for the fake server)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/voicechild/haru_e2e_test.go      //go:build e2e - the suite:
  fakeHaruServer(t) addr      - CA-faithful fake (records start JSON verbatim)
  e2e_haru_adapter:1          - Connect+Feed+Events round-trip vs fake
  e2e_haru_leg_duck:1         - duck -> fake receives zero-feed; resume restores
  e2e_haru_duck_cap:1         - cap policy re-engages (no >cap duck window)
  e2e_haru_pool:1             - two Acquire() calls never return the same addr
  e2e_haru_bargein:1          - clear aborts inject; Haru resumed
  e2e_cascade_regression:1    - keys WITHOUT haru_addr: zero haru activity
  e2e_keysline_haru:1,2       - daemon-emitted selectors reach the child switch
internal/voicechild/haru_fake_test.go     //go:build e2e - fake server + pool fake
```

### What This Leaf Consumes

- [CH3 Session/Adapter/Event] - internal/voice/haru - master.md
- [CH4 HaruEnginePool] - internal/voicechild/providers - master.md
- [CH5 leg switch + semantics] - internal/voicechild/haru_leg.go - master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Fake CA server: accepts WS, validates start JSON has FLAT fields (fails a nested "options"), replies started, echoes text+audio frames, replies end | Create: internal/voicechild/haru_fake_test.go | `go test -tags e2e ./internal/voicechild/ -run TestFakeHaruServerSelf` | n/a (self-test passes standalone) | self-test GREEN (server is test infra, not impl) | Given the fake; When a probe client connects; Then CA dialogue completes and the recorded start shape is flat |
| T2 | Adapter e2e: Session.Connect/Feed/Events against the fake; assert EventReady, EventModelAudio (3200-sample chunk), EventSelfText, EventClosed ordering | Create: internal/voicechild/haru_e2e_test.go (e2e_haru_adapter:1) | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruAdapter` | haru package undefined | GREEN after 02 | Given CH3; When full dialogue; Then event sequence matches CH3 kinds |
| T3 | Duck e2e: after Duck(), the fake observes silence-feed; Resume() restores feed; model audio suppressed to the pipeline meanwhile | e2e_haru_leg_duck:1 | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruLegDuck` | haru_leg.go undefined | GREEN after 04 | Given a live leg; When Duck then Resume; Then zero-feed observed then feed restored |
| T4 | Duck-cap e2e: an inject exceeding MaxDuckFrames triggers re-engage (duck window never exceeds cap in the trace of fake events) | e2e_haru_duck_cap:1 | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruDuckCap` | haru_leg.go undefined | GREEN after 04 | Given cap=130; When inject runs 200 frames; Then a re-engage lands within cap+grace |
| T5 | Pool e2e: pool fake leases distinct ports; release returns lease; Acquire after release reuses | e2e_haru_pool:1 | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruPool` | HaruEnginePool undefined | GREEN after 03 | Given MaxInstances=2; When 2 concurrent Acquire; Then distinct addrs; after release, reuse |
| T6 | Cascade regression: keys frame WITHOUT haru_addr drives the legacy pipeline; fake haru server records ZERO connections | e2e_cascade_regression:1 | `go test -tags e2e ./internal/voicechild/ -run TestE2ECascadeNoHaru` | switch undefined | GREEN after 04 (trivially green before; the fake-server zero-conn assert is the pin) | Given cascade keys; When full call; Then no haru dial, cascade audio identical |
| T7 | Barge-in e2e: clear during inject aborts TTS (no played frame for aborted stream per C1) and Haru resumes immediately | e2e_haru_bargein:1 | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruBargeIn` | haru_leg.go undefined | GREEN after 04 | Given inject in flight; When clear arrives; Then inject aborted + haru resume logged |
| T8 | Keys-line e2e: daemon-shaped keys frame with haru selectors attaches the leg (e2e_keysline_haru:1); frame without them does not (:2) | Modify: internal/voicechild/haru_e2e_test.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EKeysLineHaru` | selectors undefined | GREEN after 01+04 | Given both key-line shapes; When child processes; Then attach only for haru_addr frames |

## Self-Verification Checklist

- [ ] Suite compiles with `go vet -tags e2e ./internal/voicechild/`
- [ ] RED run recorded: impl-dependent tests fail on undefined symbols; T1 self-test may pass (it is infra)
- [ ] Fake server rejects nested "options" start (the CA flat-fields pin from the spike)
- [ ] No implementation files touched; no gate-weakening surface
- [ ] `grep -oE '\*{4}'` over new files returns 0 (redaction-corruption check)
- [ ] Fixtures carry no secrets; loopback addresses only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** the RED run (last 20 lines) + T1 GREEN self-test
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Fake server CA-faithful: flat start, 3200-sample frames, started/text/end sequence
- [ ] Every Test Gate e2e row has a named test; no invented features
- [ ] Assertions behavioral; no tautologies; cascade-regression pin present
- [ ] RED for missing-implementation reasons only

Output: APPROVED or specific gaps with file + line references.

## Notes

- The fake server is TEST INFRASTRUCTURE and may be committed green; every
  implementation-dependent test must be RED now.
- Keep the fake minimal: no auth, loopback, one conversation (a second
  concurrent dial must get a 409-shaped refusal - pin that too; it is the
  pool's reason to exist).
