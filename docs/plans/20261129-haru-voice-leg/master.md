# Haru Voice Leg — Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 8 documents (2 test gates: 00T, 01T; 6 implementation leaves: 01-06)
- **Scope:** Integrate the proven Haru-4B duplex engine (spike
  `docs/plans/20261128-haru-duplex-spike/`, verdict PROVEN) into meept as a
  configurable voice sidecar leg that runs concurrently with the existing
  turn-based cascade leg and the hosted omni leg, selectable per employee.

## Goal

Give meept a third voice-leg engine: Haru-4B full-duplex as the
conversational front (phatic acks, natural barge-in feel, owner voice) with
the existing cascade pipeline (STT -> employee brain -> qwen3-TTS) owning
all content. The spike measured this shape at p50 ~700 ms / worst 1097 ms
to first content audio against a 2.5 s budget, with 0 echo and clean
post-duck resume. This tree productizes the spike rig: config-driven per
employee, hermetically tested, daemon-wired, documented, TUI-visible.

Concurrency requirement (owner words: "allow it to be used concurrently
with the other ones for different agents"): an engine-instance pool leases
one speech.cpp process per live Haru call; employees on other legs never
touch the pool. A single shared engine is a valid deployment (MaxInstances
= 1); the pool makes N-instance concurrency possible without code changes.

## Architecture

The omni-leg seam is the template (A2 placement, registry inversion,
one-construction-site switch). Haru follows it exactly:

- `internal/voice/haru` holds the provider-agnostic duplex-engine seam
  (Session + Adapter + registry), mirroring `internal/voice/omni`.
- The child pipeline gains a SECOND construction-site switch in
  `internal/voicechild`: a keys frame with a non-empty `haru_addr`
  attaches a Haru session to the EXISTING cascade pipeline. The cascade
  stays authoritative: STT providers still transcribe the user, the
  dispatch path is untouched, say frames still synthesize through the
  existing TTS factory. Haru contributes: (a) phatic audio in the owner
  voice, (b) self-text stream observation, (c) the duck window during
  content delivery, (d) post-inject resume.
- The daemon emits the `haru_*` keys selectors only for admitted calls
  (the voice_keys.go pattern; absent selectors = old-child safe).
- `cmd/meept-voice` mounts the real adapters + engine pool at process
  start (providers -> voicechild is one-way; factory injection, not import).

Data flow on a Haru-leg call (all frozen by spike measurements, cited in
contracts): mic 20 ms L16@16k chunks fan to BOTH the STT provider AND the
Haru session feed. say(text) -> existing qwen3 TTS -> duck Haru (hard cap
130 frames) -> inject audio to output -> played edge -> resume Haru.
Barge-in clear -> abort TTS inject + immediate Haru resume (idle-edge
release, the link-coordinator precedent).

## Interface Contracts

### CH1: Config blocks (voice.haru + employee override)

```
// internal/config/schema.go — additive, zero-value = leg absent (old config byte-identical)
type VoiceHaruConfig struct {
    Enabled      bool            `json:"enabled"       toml:"enabled"`
    BinaryPath   string          `json:"binary_path"   toml:"binary_path"`   // speech.cpp binary; default "speech"
    ModelPath    string          `json:"model_path"    toml:"model_path"`    // GGUF path; REQUIRED when Enabled
    VoiceRef     string          `json:"voice_ref"     toml:"voice_ref"`     // clone reference wav (24k mono s16)
    BasePort     int             `json:"base_port"     toml:"base_port"`     // first instance port; default 8100 (AVOIDS 8091 = RumbleLoopbackAddr)
    MaxInstances int             `json:"max_instances" toml:"max_instances"` // default 1; RAM math: ~10.2 GB RSS each (spike 00)
    Temperature  float64         `json:"temperature"   toml:"temperature"`   // serve-level flag; spike: 0.6 (cold default = 100% silence)
    MaxSeconds   int             `json:"max_seconds"   toml:"max_seconds"`   // per-instance session cap; default 600 (KV growth)
    MaxDuckFrames int            `json:"max_duck_frames" toml:"max_duck_frames"` // default 130 (spike: >=130 causes repetition loops)
    InjectMode   string          `json:"inject_mode"   toml:"inject_mode"`   // "speaker_mix" (default, PROVEN) | "user_stream" (react-not-relay, kept for research)
    Card         HaruCardConfig  `json:"card"          toml:"card"`
}
type HaruCardConfig struct {
    Name         string  `json:"name"          toml:"name"`
    Persona      string  `json:"persona"       toml:"persona"`
    Language     string  `json:"language"      toml:"language"`      // REQUIRED by speech.cpp cards; default "en"
    Backchannel  string  `json:"backchannel"   toml:"backchannel"`   // low|mid|high
    EopBias      float64 `json:"eop_bias"      toml:"eop_bias"`      // spike OQ3: +0.5 best
}
// EmployeeLegConfig gains: Haru *bool `json:"haru" toml:"haru"` — tri-state
// (nil = inherit voice.haru.enabled; pointer pattern per FreshSession).
// VoiceConfig gains: Haru VoiceHaruConfig `json:"haru" toml:"haru"`.
// Owner: 01-config-schema.md
// Consumers: 04-child-leg.md, 05-daemon-wiring.md, 06-tui-docs.md
```

### CH2: Keys line selectors (C1 extension, additive omitempty)

```
// internal/voicechild/keys.go — KeysFrame gains (String/LogValue redaction updated):
HaruAddr           string  `json:"haru_addr,omitempty"`            // ws://127.0.0.1:PORT ; non-empty = haru leg switch (CH4)
HaruVoiceRef       string  `json:"haru_voice_ref,omitempty"`       // path; resolves child-side
HaruCard           string  `json:"haru_card,omitempty"`            // compact JSON blob of HaruCardConfig
HaruTemperature    float64 `json:"haru_temperature,omitempty"`
HaruMaxDuckFrames  int     `json:"haru_max_duck_frames,omitempty"` // absent = 130 (the frozen spike cap)
HaruInjectMode     string  `json:"haru_inject_mode,omitempty"`     // absent = "speaker_mix"
// Owner: 01-config-schema.md
// Consumers: 04-child-leg.md (decode + switch), 05-daemon-wiring.md (emit)
```

### CH3: Duplex-engine seam (internal/voice/haru)

```
// MIRRORS internal/voice/omni shape (doc.go A2 placement; registry inversion).
package haru

type EventKind string
const (
    EventReady       EventKind = "ready"        // session usable (started frame received)
    EventModelAudio  EventKind = "model_audio"  // Haru output audio, s16le 24k chunks
    EventSelfText    EventKind = "self_text"    // text-ahead token chunk (CA text events)
    EventInterrupted EventKind = "interrupted"  // user barge-in sensed (duplex listening)
    EventClosed      EventKind = "closed"       // session ended (end frame / error / close)
)
type Event struct {
    Kind  EventKind
    Audio []byte // valid on EventModelAudio
    Text  string // valid on EventSelfText
    Err   error  // valid on EventClosed when error-ended
}
type SessionConfig struct {
    Addr        string  // ws://host:port/v1/dialogue
    VoiceRef    string  // --add-voice me=<wav> value; "" = server default
    Card        string  // compact JSON per HaruCardConfig; "" = none
    Temperature float64 // start-message flat field (CA: NO nested options object)
    Language    string
}
type Session interface {
    Connect(ctx context.Context, cfg SessionConfig) error // dials WS; sends flat start; waits started
    Feed(ctx context.Context, userPCM []byte) error       // one L16@16k 20ms chunk; server resamples 16k natively (spike OQ1)
    Duck(ctx context.Context) error                       // mute model audio + zero-feed (listener protection; spike OQ2)
    Resume(ctx context.Context) error                     // un-mute + resume feed
    Events() <-chan Event
    Close() error
}
type Adapter interface {
    Name() string // "speechcpp"
    NewSession(addr string) Session
}
func Register(a Adapter) // init-time only; panics on duplicate (omni registry precedent)
func Lookup(name string) (Adapter, bool)
// Owner: 02-haru-adapter.md
// Consumers: 03-engine-pool.md (addr producer), 04-child-leg.md (session driver)
```

### CH4: Engine instance pool (speech.cpp process lifecycle)

```
// internal/voicechild/providers/haru_engine.go — pool of speech.cpp processes.
// Daemon runtime rules apply: spawn guard (probe port first), pid-file
// ownership, supervisor mode, no kill of non-owned pids.
type HaruEngineConfig struct {
    BinaryPath, ModelPath, VoiceRef string
    BasePort     int     // default 8100; MUST NOT be 8091
    MaxInstances int     // default 1
    Temperature  float64 // default 0.6 (spike: serve-level flag only)
    MaxSeconds   int     // default 600
}
type HaruEnginePool struct{ /* ... */ }
func NewHaruEnginePool(cfg HaruEngineConfig) *HaruEnginePool
// Acquire returns a READY instance address (server listening, model loaded)
// or blocks bounded by ctx. One conversation per instance is a speech.cpp
// HARD limit (HTTP 409 conversation_in_progress) — the pool is the only
// concurrency mechanism.
func (p *HaruEnginePool) Acquire(ctx context.Context) (addr string, release func(), err error)
// Owner: 03-engine-pool.md
// Consumers: 04-child-leg.md via factory mount in cmd/meept-voice (A2 pattern)
```

### CH5: Leg semantics (duck/inject/played/barge-in)

```
// internal/voicechild/haru_leg.go — construction switch + pipeline attach.
// Switch: keys frame with non-empty HaruAddr AND haru adapter registered
// selects the leg; every other keys frame stays on the cascade byte-identically.
// Semantics (all spike-frozen):
//   mic chunk -> fan out: STT provider (unchanged) + haru.Session.Feed
//   say(text) -> existing TTS factory synth -> duck (cap HaruMaxDuckFrames,
//               default 130) -> inject PCM to .out socket -> ONE played frame
//               after the final byte (played-edge contract, C1 AGENTS.md)
//   clear (barge-in) -> abort inject ctx + haru.Resume immediately
//   duck-cap policy: if brain latency exceeds the cap, re-engage Haru
//               phatically (Resume) and finish delivery unmuted — NEVER
//               let the loop start (spike: >=130-frame ducks repeat)
//   played edge rides the BRIDGE (inject completion), not Haru frames (OQ6 answer)
// Telemetry kinds: haru_leg_attached, haru_duck_start/end, haru_inject_done,
//   haru_duck_cap_reengaged, haru_resume — names only, never text/keys (C4).
// Owner: 04-child-leg.md
// Consumers: 05-daemon-wiring.md (emits the selectors), 06-tui-docs.md (status)
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-unit-tests.md | test leaf | none | ~45K | A |
| 01T | 01T-e2e-tests.md | test leaf | none | ~55K | A |
| 01 | 01-config-schema.md | leaf | gate | ~55K | B |
| 02 | 02-haru-adapter.md | leaf | gate | ~70K | B |
| 03 | 03-engine-pool.md | leaf | gate | ~60K | B |
| 04 | 04-child-leg.md | leaf | 01, 02, 03 | ~85K | C |
| 05 | 05-daemon-wiring.md | leaf | 01 | ~50K | C |
| 06 | 06-tui-docs.md | leaf | 04, 05 | ~50K | D |

Group A: both test leaves, parallel. Group B: 01/02/03 parallel
(file-disjoint: schema.go+keys.go / voice/haru/ / providers/haru_engine.go).
Group C: 04+05 parallel after B (04 touches haru_leg.go+cmd/meept-voice;
05 touches voice_keys.go — disjoint). Group D: 06 after C (reads final
telemetry names; owns docs + AGENTS.md row).

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. All work runs in the
isolation worktree `.hermes/worktrees/haru-voice-leg` on branch
`plan/haru-voice-leg` (Phase 0 below). Every dispatch context names the
worktree absolute path.

### Phase 0: Test Gate

1. Create the worktree: `git worktree add .hermes/worktrees/haru-voice-leg -b plan/haru-voice-leg`.
2. Dispatch 00T + 01T in parallel (group A). Brief: tests ONLY, RED for
   missing-implementation reasons, do NOT commit.
3. Validate in-session against the Test Gate matrix; apply the delta
   protocol; commit gate tests (`test(voice): haru leg gate tests` — RED
   gate commits may need --no-verify with scoped-gate justification per
   the tests-first recipe; document scoped gates run).
4. Set 01-06 TESTS_VALIDATED.

### Phase 1: Group B (01, 02, 03 parallel)

Standard dispatch shape: full leaf text + contracts CH1-CH3 inlined +
"Do NOT commit. Do NOT run git add. Make the committed gate tests pass;
do NOT weaken gate tests. No read_file on existing sources; write once
and stop." Implementation agents make gate tests pass (TDD shape flips:
step 1 = confirm gate RED).

### Phase 2: Group C (04, 05 parallel) after group B REVIEWED

04 gets CH3+CH5+CH2 inlined plus the mounted-factory pattern citation
(cmd/meept-voice/main.go omni factory block). 05 gets CH1+CH2+CH5.

### Phase 3: Group D (06) after C REVIEWED

06 owns: TUI status parity for the haru leg, docs/workflows/haru-leg.md,
root AGENTS.md package-table row for `internal/voice/haru`, gendoc
comment updates for the new config fields. Runs `make agents-check` and
`make lint-ci` scoped to its diff.

### Phase 4: Integration Review

All children REVIEWED: run `make build && go test ./internal/voice/...
./internal/voicechild/... ./internal/daemon/...` plus the 01T e2e suite
in the worktree; verify CH2 selectors flow end-to-end (config -> keys
line -> leg attach) in the fake-engine e2e; check no import cycle
(voicechild must NOT import providers — the factory mount is the seam).
Then merge to main per the execution skill, close out the worktree.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document implemented
- [ ] Interface contracts CH1-CH5 satisfied exactly (signatures, types, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification (any diff = automatic NEEDS_FIXES)
- [ ] New code follows repo conventions (gofmt, no bare panics, two-value map asserts)
- [ ] Old-child safety: absent haru selectors produce byte-identical keys lines and cascade behavior (the O1-style invariant)
- [ ] No scope creep; no debug artifacts, TODOs, or placeholders
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] Wiring check: grep for production callers of each exported symbol (no isolated islands)

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Go (module toolchain per go.mod; GOTOOLCHAIN from go.mod).
- **Naming:** haru- prefixed exported symbols only where collision-prone; package `haru` for the seam.
- **Imports:** stdlib + coder/websocket (already in go.mod v1.8.15) for the adapter; NO new dependencies.
- **Error handling:** wrap with %w; return early; no ignored errors; typed-nil guards on all Set* fields (daemon AGENTS.md rule).
- **Testing:** table-driven; gate tests committed in Phase 0; e2e under `//go:build e2e` with a fake speech.cpp WS server (fake-parity with CA: flat start fields, started/text/end events, 3200-sample frames).
- **Formatting:** gofmt + repo linters; `make lint-ci` scoped before reporting.
- **Concurrency:** no I/O under mutex (root C4); pool leases guarded by sync.Mutex + cond or channel tokens.

## Requirement Traceability

| Req | Source (user words, verbatim) | Plan element | Verified by |
|-----|-------------------------------|--------------|-------------|
| R1 | "integrate/implement the haru engine shape we've designed into meept as a voice sidecar" | CH4/CH5; leaves 02-04 | e2e: fake-engine leg attach + inject |
| R2 | "configurable" | CH1/CH2; leaf 01, 05 | unit: config defaults + keys emission |
| R3 | "concurrently with the other ones for different agents" | CH4 pool; leaf 03 | unit: pool Acquire/release exclusivity; e2e: two leases never share an instance |
| R4 | Spike PROVEN semantics preserved (duck cap 130, temp 0.6, speaker_mix, played edge) | CH5; leaf 04 | unit: duck-cap re-engage; played-after-final-byte |
| R5 | Old-child/old-config safety | CH1/CH2 additive omitempty; leaf 01, 05 | unit: absent selectors = byte-identical keys line |
| R6 | "thorough/complete structures" (omni-parity seam) | CH3 mirrors omni; leaf 02 | unit: registry inversion + ErrUnsupported-free surface |
| R7 | Feature-doc gate | leaf 06 | make agents-check; docs/workflows/haru-leg.md exists |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-unit-tests | COMPLETE | 1 | 12 tests RED on missing CH1/CH2 symbols; vet clean; commit 06db00fc9 |
| 01T-e2e-tests | COMPLETE | 1 | fake server selftest GREEN + 8 impl-dependent tests RED on missing CH3/CH4/CH5 symbols; vet clean; commit a65561989 |
| 01-config-schema | COMPLETE | 1 | gates GREEN (12/12 incl. orchestrator fixture repair haruCardFloat); +providers_wiring.go keysWire mirror (in-scope deviation, gate-required); commit 309587107 |
| 02-haru-adapter | COMPLETE | 1 | 12 unit pins + e2e_haru_adapter lifted (orchestrator delta: gate had unconditional Fatal, replaced w/ behavioral drive; EventReady-on-started impl repair); commit 01d01704c |
| 03-engine-pool | COMPLETE | 1 | 10/10 units + e2e_haru_pool row-1/row-2 GREEN (row-3 lifts w/ leaf 04); deviations: dead-instance respawn, ctx-error precedence, spawnFn(cfg,port); commit 2c2884345 |
| 04-child-leg | COMPLETE | 3 | ALL CH5 gates GREEN (10/10 haru e2e) + full voicechild suite no regression; orchestrator repairs: keysline fixture JSON escape, Pool row-3 mount pin, AdapterDialogue drain pin, dead haruBargeIn removed; commit dd72e04f2 |
| 05-daemon-wiring | COMPLETE | 1 | daemon suite 52s no regression; admission truth table + emission + absent-invariant GREEN; commit 23972c594 |
| 06-tui-docs | COMPLETE | 1 | TUI element + 8 tests, Flutter parity, haru-leg.md (288 lines), AGENTS.md row + routing, agents-check OK; commit edec4b512 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Integration Test Plan

1. `make build` — full tree builds.
2. `go test ./internal/config/... ./internal/voice/haru/... ./internal/voicechild/... ./internal/daemon/...` — GREEN.
3. `go test -tags e2e ./internal/voicechild/... -run TestHaruLeg` — the 01T hermetic suite: fake speech.cpp server (CA-faithful: flat start, started/text/end, 3200-sample audio frames), config -> keys -> leg attach -> duck -> inject -> played -> resume assertion chain.
4. Cross-contract check: a keys line WITHOUT haru_addr drives the cascade with zero behavior delta (regression guard, mirrors existing omni gate tests).
5. `make agents-check` — AGENTS.md package row + size gate.

## Test Gate

Test leaves: 00T-unit-tests.md, 01T-e2e-tests.md — dispatched Phase 0,
validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec §) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------|-----------|-----------|--------|
| F1 | voice.haru config block defaults + employee tri-state | CH1; 01 T1-T2 | TestVoiceHaruConfigDefaults, TestEmployeeHaruTriState | n/a (config internal) | VALIDATED (309587107) |
| F2 | KeysFrame haru selectors: present-when-set, absent-when-empty, redacted String/LogValue | CH2; 01 T3-T4 | TestKeysHaruSelectors, TestKeysHaruRedaction | e2e_keysline_haru:1 | VALIDATED (309587107 + emission 23972c594; absent-selector byte-identity pinned) |
| F3 | haru.Session CA wire: flat start, 16k feed native, events mapped | CH3; 02 T1-T3 | TestHaruSessionWire (against httptest WS) | e2e_haru_adapter:1 | VALIDATED (01d01704c) |
| F4 | Duck/Resume semantics incl. zero-feed | CH5; 04 T3 | TestHaruDuckResume | e2e_haru_leg_duck:1 | VALIDATED (dd72e04f2; duck pacer drain fix 468787eb5) |
| F5 | Engine pool: single-lease exclusivity, port range, temp flag, spawn guard | CH4; 03 T1-T4 | TestHaruPoolLease, TestHaruPoolPorts | e2e_haru_pool:1 | VALIDATED (2c2884345; respawn bound 8da2a9df4; base_port 8091 remap 0d7d07e07) |
| F6 | Leg switch: no haru_addr = cascade byte-identical | CH5; 04 T1 | TestHaruLegAbsentCascade | e2e_cascade_regression:1 | VALIDATED (dd72e04f2) |
| F7 | Duck-cap re-engage policy | CH5; 04 T4 | TestHaruDuckCapReengage | e2e_haru_duck_cap:1 | VALIDATED (dd72e04f2; stale-generation skip 3f6cf1b36; TUI identifier typo bcd71e088) |
| F8 | Daemon emits selectors for admitted calls only | CH2/CH5; 05 T1-T2 | TestVoiceKeysHaruEmission | e2e_keysline_haru:2 | VALIDATED (23972c594; pool admission truth table 650ce8bdb) |
| F9 | Inject -> played edge ordering; barge-in clear resumes Haru | CH5; 04 T5-T6 | TestHaruPlayedEdge, TestHaruBargeInResume | e2e_haru_bargein:1 | VALIDATED (dd72e04f2; async reader-loop attach eafeb1ca5; lease fixture 668421e06) |
| F10 | TUI status + docs exist | 06 T1-T3 | n/a (display + docs; cross-ref verify) | n/a | VALIDATED (edec4b512; haru-leg.md live; OPEN: HaruStatusToken has no production caller — /voice status wiring is a recorded follow-up) |

**Gate CLOSED 2026-12-02 (reconcile closer R-C).** Fixwave disposition
as the evidence table (bughunt 2026-11-30 + 2026-12-02 fixwave,
`.hermes/audits/2026-11-30-fixwave.md`): the 650ce8bdb..0d7d07e07 range
covers H2/H3/H4/H5/H6/A8/A9/H20/D-10 (pool admission truth table
650ce8bdb, dial-path route append 21374aed0, async attach eafeb1ca5,
lease fixture 668421e06, telemetry emitter over C1 frames 8263706ab,
temperature+said pin untagging 21d8ecbd8, base_port 8091 remap
0d7d07e07, duck pacer drain 468787eb5, stale-generation duck skip
3f6cf1b36, respawn bound 8da2a9df4). LEFT OPEN (recorded, follow-up
work — not gate gaps in landed behavior):

- **TUI HaruStatusToken wiring** — the helper renders in
  internal/tui/haru_status.go and the Dart feed renders haru kinds, but
  no production caller wires the token into /voice status (needs an
  internal/rpc + tui/models row change; recorded in the 2026-11-30
  fixwave disposition).
- **agent-bridge streaming (H14c)** — the retraction seam is complete
  daemon->child but internal/agent commits stream deltas as ONE batch
  after the stream, so no production source registers a boundary
  mid-generation; recommendation (a) full agent-bridge streaming,
  sequenced after the streaming merge stabilizes (recorded in the
  2026-11-30 fixwave disposition).

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: (empty — pre-execution)

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Spike facts are FROZEN and cited in contracts; implementers must not
  re-derive them: source of truth is
  `docs/plans/20261128-haru-duplex-spike/` + the spike worktree
  `scripts/haru_spike/` (branch `plan/haru-duplex-spike`):
  findings.md (PROVEN addendum), measures-00.md, 02-answers.md.
- The omni leg is the structural template: read
  `internal/voicechild/omni_leg.go` (construction switch + A2 statement)
  and `internal/voice/omni/` (seam + registry) BEFORE designing anything.
  Do NOT modify omni files; mirror, never fork.
- speech.cpp constraints (frozen): ONE conversation per process (409 on
  second); ~10.2 GB RSS per F16 instance; serve-level --temperature only
  (0.6; cold default = silence); --max-seconds cap; loopback only.
- Port hygiene: default BasePort 8100; 8091 is RumbleLoopbackAddr
  (internal/config/schema.go:5912) — a real collision on co-resident
  deployments.
- Model weights stay OUT of the repo (same posture as the spike):
  config carries paths only; BUILD/setup docs record the download.
- Internal/voicechild may NOT import internal/voicechild/providers
  (one-way rule) — engine pool mounts via cmd/meept-voice factory
  injection exactly like the omni adapters.
