# Voice Turn-Boundary Fix + LLM→TTS Sentence Streaming - Implementation Orchestrator (Root)

> **RECONCILED 2026-12-02 (closer R-C):** this tree LANDED and is CLOSED.
> Tree base ce7517413 merged to main (branch `plan/20261128-voice-turn-streaming`
> verified merged); the streaming-say/omni interplay fix 624d9d372 landed
> post-merge. Both branches' tracking tables below are closed against landed
> evidence: `streamSayTurn` live (internal/voice/talkloop.go:3082, dispatched
> :2284), caller-hot hold config `caller_hot_hold_ms` (internal/config/schema.go:6095,
> default 300 :5455), StreamSink seam (internal/voice/stream.go:23/:146/:157),
> delta sink (internal/agent/loop.go:3033 SetVoiceDeltaSink), frame fields
> StreamSeq/LLMMs (internal/voiceframe/frame.go:73-74, cadence echo
> internal/voicechild/pipeline.go:2543-2545), gate tests
> internal/voicechild/callerhot_gate_test.go + internal/voice/stream_test.go +
> internal/voice/talkloop_stream_test.go, e2e
> e2e/suites/voice-local/voice_stream_test.go + voice_hesitation_test.go.
> DELIBERATELY LEFT OPEN (dated): (1) H14c agent-bridge early-commit —
> first-sentence-early is not produced mid-generation by internal/agent; the
> landed seam is inert-but-correct, recorded in .hermes/audits/2026-11-30-fixwave.md:120,
> recommendation (a) sequenced after the streaming merge stabilizes. OPEN 2026-12-02.
> (2) Open Question 3: `stream_reply` employee_leg row override — deferred-unless-asked
> per the tree's own pin. OPEN 2026-12-02. (3) Open Question 1's pinned answer
> stands (interrupt unchanged, dispatch held); no live validation failure recorded.

> **For the executing agent:** You are the root orchestrator for this tree.
> Your job: (1) dispatch implementation agents per branch, (2) review their
> work in-session, (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 2 branches (`01-turn-boundary/`, `02-sentence-streaming/`), 8 leaf docs
- **Scope:** Stop the agent from answering mid-sentence breath fragments
  (evidence-gated C1 dispatch, zero added turn-taking latency), and stream
  the LLM reply sentence-by-sentence into TTS instead of waiting for the
  full completion (config `voice.stream_reply`, default on).
- **Origin:** Measurement session 2026-11-28, live call `local-9b2b7e4bdcf29778`.

## Goal

Branch 01 fixes a turn-boundary bug: the Rumble STT server self-segments on
a ~0.8–1 s cadence and emits a FINAL for words "stable" across decodes, so
a ~1 s mid-sentence breath produces a premature final — and the child's C1
aggregation rule dispatches any final IMMEDIATELY (bypassing the
`turn_confirm_ms` window) when playback is live or the barge-in latch is
tripped. Evidence: user spoke "Hey, I'm here…"; silence-nudge dispatched
23:03:35.489, barge-in latched 23:03:35.507, and the 2-word fragment
"Hey, I" was dispatched at 23:03:35.839 while the user was still speaking.
The daemon-side nudge collision is ALREADY FIXED (silenceCallerLookback
1 s→2 s, commit cfafe453e; internal/voice/talkloop.go:718-732) — this branch
closes the child-side half.

Branch 02 removes the post-dispatch dead time: today the voice turn waits
for the COMPLETE LLM reply before any TTS starts (call
local-9b2b7e4bdcf29778: text done at 23:03:36.644 = 804 ms, first reply
audio at ~23:03:41 ≈ 4.4 s later, qwen3-TTS serializes on socrates:8001).
The streaming seam already exists for the chat GUI (`ChatWithDeltaCallback`
→ `chatWithFailoverRaw` → `publishStreamDelta`); the voice lane does not
subscribe. When `voice.stream_reply` is on, the voice turn registers a
per-turn delta sink and each completed sentence is dispatched as a say
frame while the rest generates — first sentence ~0.8–1.5 s after dispatch.

## Architecture

Two independent Go-only branches over three seams: (a) the child pipeline's
C1 dispatch decision (branch 01 adds an evidence gate — "was the mic hot
within ~300 ms before the final?" — using the child's OWN per-chunk RMS
signal, so no daemon↔child wire change is needed for the signal; one
additive keys field carries the config), and (b) the daemon talk-loop /
turn-runner path (branch 02 adds a delta-sink seam bridged daemon-side, so
`internal/voice` still never imports `internal/agent`). Owner-approved hard
constraint for branch 01: ZERO added turn-taking latency — no confirm-window
widening; when the mic is cold the dispatch is byte-identical to today, and
`caller_hot_hold_ms = 0` restores full legacy behavior.

## Interface Contracts

<!-- Frozen symbols. Quote-verified against main at authoring time
     (2026-11-28). Leaves list consumed IDs + exact signatures only. -->

### CT1: C1 aggregation rule (behavior target, branch 01)

```go
// internal/voicechild/pipeline.go ~1495-1530 (inside the
// `if p.confirmWindow() > 0` block of the final-transcript path):
//   A final that lands while playback is live (or the barge-in latch is
//   tripped) dispatches immediately, merged with any pending buffer:
if speaking || interruptedLatched {
    agg, parts := p.mergeAndTakeFinal(trimmed)
    p.dispatchAggregated(p.ctx, agg, parts, "barge-in-final")
} else if tr.Endpoint && p.endpointEnabled() { /* ... accumulateFinal / flushPendingFinal ... */
} else if agg, parts, flushed := p.accumulateFinal(trimmed); flushed {
    // 8 s age cap: dispatch the aggregated buffer NOW
    p.dispatchAggregated(p.ctx, agg, parts, "aggregation-cap")
}
// Owner: 01-turn-boundary/01-child-caller-hot-hold.md (behavior)
// Consumers: 01-turn-boundary/00T-gate-tests.md
```

### CT2: child-side caller-hot signal (already exists, branch 01)

```go
// internal/voicechild/pipeline.go
func (p *pipeline) noteMicEnergy(chunk []byte)  // ~line 1325; floor = p.bargeInRms/4
// lastMicLoudAt time.Time  // ~line 210 (playMu-guarded), STAMPED at :1335
//   whenever a mic chunk clears the floor — the caller-hot signal ALREADY
//   EXISTS; the 01 leaf only READS it (mic-hold precedent: :1161
//   `time.Since(p.lastMicLoudAt) < micLoudHoldWindow`).
// Harness precedent: internal/voicechild/bargein_rms_test.go
//   (TestRMSChunk / TestRMSBargeIn: fake PCM energy + fake STT frames)
// Daemon-side analogue (reference only, NO wire use):
//   internal/voice/localsplice.go:1474
//   func (s *runLocalSplice) CallerSpeaking(window time.Duration) bool
// Owner: 01-turn-boundary/01-child-caller-hot-hold.md (adds a reader:
//   func (p *pipeline) callerHotLocked(now time.Time) bool)
// Consumers: 01-turn-boundary/00T-gate-tests.md
```

### CT3: keys wire (branch 01, additive)

```go
// internal/daemon/voice_keys.go keysWire (~line 40) — daemon->child C1 line:
//   new field:  CallerHotMs int `json:"caller_hot_ms,omitempty"`
// internal/voicechild/keys.go KeysFrame (~line 31) — child decoder:
//   new field:  CallerHotMs int   // absent/0 = gate OFF = legacy, byte-identical
// Convention: additive + backward compatible; an old child ignores the
// extra field, an old daemon line leaves the child on 0 (legacy).
// Owner: 01-turn-boundary/02-config-keys-wire.md
// Consumers: 01-turn-boundary/01-child-caller-hot-hold.md (reads p.callerHotMs)
```

### CT4: config schema sites (both branches)

```go
// internal/config/schema.go
type VoiceConfig struct { ... }   // ~line 5988
// new fields:
//   CallerHotHoldMs int `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"` // branch 01, default 300
//   StreamReply     *bool `json:"stream_reply"     toml:"stream_reply"`       // branch 02, default ON (nil resolves true; explicit false = legacy)
// DefaultConfig turn defaults block: ~line 5446 (TurnConfirmMs: 900 lives here).
// Employee-row overrides ride the per-agent selector structs (~lines 6367, 6524 shape precedent: *int with <0 clamp).
// Owner: 01/02 (branch 01 half), 02/01 (branch 02 half — disjoint fields,
//   same file: SERIALIZE per the file-ownership rule in Dispatch Protocol)
```

### CT5: TurnRunner seam (branch 02)

```go
// internal/voice/binding.go:110 — UNCHANGED interface (do not widen):
type TurnRunner interface {
    Run(ctx context.Context, sess SessionHandle, prompt string) (reply string, err error)
}
// internal/daemon/voice_wiring.go ~2332 returns bindingTurnRunner{...};
// internal/daemon/voice_employee.go:247/703 loopTurnRunner.Run adapts
// agent.Manager.GetOrCreateWired + loop.RunOnce (loop.go:3719) onto it.
// Streaming rides the CONTEXT, not the interface:
// internal/voice (new stream.go):
//   type StreamSink struct { /* mutex, accumulated string, pending chan */ }
//   func NewStreamSink() *StreamSink
//   func (s *StreamSink) OnDelta(text string)
//   func (s *StreamSink) NextSentence(ctx context.Context) (string, bool) // split-at-complete-sentence over accumulated text
//   func (s *StreamSink) Close()
//   func WithStreamSink(ctx context.Context, s *StreamSink) context.Context
//   func StreamSinkFrom(ctx context.Context) *StreamSink
// Owner: 02-sentence-streaming/01-turn-runner-delta-sink.md
// Consumers: 02/02-talkloop-stream-dispatch.md, 02/03-cancel-guard-interplay.md
```

### CT6: agent-loop delta emit point (branch 02)

```go
// internal/agent/loop.go
func (l *AgentLoop) chatWithFailoverRaw(ctx, messages, onDelta llm.DeltaCallback, opts...) // ~7684
// streamOnDelta closure ~6245-6251 already calls:
//   l.publishStreamDelta(conversationID, iteration, &streamAccumulated) // ~10504
//   sc.ChatWithDeltaCallback(ctx, messages, wrappedOnDelta, ...)        // llm/client.go:2992
// New per-loop sink (set on the PER-SESSION clone by loopTurnRunner, same
// pattern as the reasoning-capture sink at voice_employee.go ~885):
//   func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string))
// Called inside streamOnDelta with ASSISTANT TEXT DELTAS ONLY — never
// tool-call args (exactly what publishStreamDelta already receives).
// Owner: 02-sentence-streaming/01-turn-runner-delta-sink.md
```

### CT7: say dispatch + sentence machinery (branch 02)

```go
// internal/voice/talkloop.go
func (t *TalkLoop) sayScripted(ccid, text, clipID string, last bool) error // :817
func (t *TalkLoop) sayClip(ccid, text, clipID string, last bool) error     // :837 — the SINGLE audible choke for all agent speech (CROSS-CALL ECHO CONTRACT 2026-11-11); every streamed say MUST route here
func SplitSentences(draft string) []string                                  // internal/voice/supervisor.go:457
// Turn completion: t.deps.Turns.Run at :1671; verdicts flow through
// p.checks (`type verdict` — sentence/allowed/final/fallback) and Run
// plays them; t.checkStale(p, turnCtx) guards gen/interrupt races;
// ConnectSentences block ~1690-1760 (wired for supervisor-disabled;
// ConnectSentences == !SupervisorEnabled unifies connected utterances,
// with fast-first-audio splitFirstSentence).
// OWNER-APPROVED STREAMING POSTURE (pinned; branch 02 leaves implement this):
//   (P1) stream_reply ON applies ONLY on the supervisor-off /
//        ConnectSentences branch; supervisor_enabled=true keeps today's
//        per-sentence-gated post-completion flow UNCHANGED.
//   (P2) revocation posture: each streamed sentence is pre-checked with
//        the guard predicate (daemon-bridged hook, see 03-cancel-guard
//        leaf — internal/voice may not import internal/agent, so the
//        check rides a callback installed by loopTurnRunner;
//        agent.SpokenReplyViolation(reply) lives at
//        internal/agent/voice_spoken_guard.go:109 area, invoked from
//        internal/daemon/voice_employee.go:873). A sentence that trips
//        the predicate STOPS streaming; the remainder falls back to the
//        existing completion-then-guard path. A final-reply violation
//        after partial speech = risk accepted: the existing rewrite/
//        fallback-line machinery speaks the correction (clear/gen
//        machinery already handles mid-turn replacement); no new revoke
//        path is invented.
//   (P3) ctx cancel (barge-in/interrupt): the sink drain selects on
//        turnCtx.Done() and the runner stops emitting new sentences;
//        remaining says are cancelled by the EXISTING clear/gen machinery
//        (child handles mid-turn clear today).
//   (P4) transcript rows unchanged: binding.Run appends the FULL reply
//        once (streaming only affects SAY dispatch); persistExchange /
//        session history (voice_employee.go:925) record the complete
//        reply, never fragments.
// Owner: 02-sentence-streaming/02-talkloop-stream-dispatch.md
```

### CT8: Frame wire shape (both branches read; branch 02 writes additively)

```go
// internal/voiceframe/frame.go:25
type Frame struct {
    CallID string `json:"call_id"`
    Event  string `json:"event"` // setup|prompt|interrupt|end|say|clear|played|open
    Text   string `json:"text,omitempty"`
    Last   *bool  `json:"last,omitempty"`
    // ... existing fields (From/To/Direction/Codec/SampleRate/Reason/
    //     Local/Stt*/Tts*/BargeInRms/ClipID/Clips/...) — additive only.
    // NEW (branch 02, additive omitempty, old-child-safe):
    //   StreamSeq int   `json:"stream_seq,omitempty"` // sentence ordinal on say frames
    //   LLMMs     int64 `json:"llm_ms,omitempty"`     // dispatch->this sentence complete (first sentence carries llm_stream_ms meaning)
}
// Child cadence line: internal/voicechild/pipeline.go ~2292 (synth_ms /
// write_ms per stream) — echo stream_seq + llm_ms there when present.
// Owner: 02-sentence-streaming/02-talkloop-stream-dispatch.md (fields)
// Consumers: 02/04-e2e-stream-suite.md (cadence echo + assertions)
```

### Conventions (all leaves)

- Wire/config changes are ALWAYS additive + omitempty/absent=legacy: old
  child / old daemon / `caller_hot_hold_ms=0` / `stream_reply=false`
  reproduce today's bytes exactly.
- IDs: `pkg/id.Generate()`; never `time.Now().UnixNano()` or `math/rand`.
- Every feature ships ≥1 user surface + tests; all new feature tests go in
  the hermetic e2e tier (AGENTS.md); branch-01 unit gate tests follow the
  existing voicechild precedent (bargein_rms_test.go harness) as the
  measurement rule for turn_confirm-class changes requires.
- Telemetry via child.log (persists at $MEEPT_HOME/voice/child.log since
  85bf112bb) and daemon slog INFO lines; never log keys or caller audio text
  beyond short fragment previews.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01-turn-boundary/ | orchestrator.md | branch | none | — | — |
| 01/00T | 01-turn-boundary/00T-gate-tests.md | leaf (tests) | none | ~60K | A |
| 01/01 | 01-turn-boundary/01-child-caller-hot-hold.md | leaf | 01/02 | ~75K | C (serial after B) |
| 01/02 | 01-turn-boundary/02-config-keys-wire.md | leaf | 01/00T | ~65K | B |
| 01/03 | 01-turn-boundary/03-e2e-hesitation-fixtures.md | leaf | 01/01 | ~70K | D |
| 02-sentence-streaming/ | orchestrator.md | branch | none | — | — |
| 02/00T | 02-sentence-streaming/00T-gate-tests.md | leaf (tests) | none | ~70K | A |
| 02/01 | 02-sentence-streaming/01-turn-runner-delta-sink.md | leaf | 02/00T | ~85K | B |
| 02/02 | 02-sentence-streaming/02-talkloop-stream-dispatch.md | leaf | 02/01 | ~95K | C |
| 02/03 | 02-sentence-streaming/03-cancel-guard-interplay.md | leaf | 02/02 | ~80K | C' (after C) |
| 02/04 | 02-sentence-streaming/04-e2e-stream-suite.md | leaf | 02/02 | ~75K | D |

Groups: A = both gate leaves in parallel (test-only, disjoint files).
Then each branch runs its own serial chain (shared hot files inside the
branch: 01/pipeline.go, 02/talkloop.go). Cross-branch: both branches'
chains are otherwise independent and run in parallel, EXCEPT the pinned
file-serialization override below.

## Dispatch Protocol

Execution runs in the isolation worktree:
`git worktree add .hermes/worktrees/20261128-voice-turn-streaming -b plan/20261128-voice-turn-streaming`
before wave 1; merge to main only at top-level completion (skill
hierarchical-planning §Isolation Worktree).

### File-serialization override (hard)

- `internal/voicechild/pipeline.go` is written by 01/01 (C1 rule) and by
  02/04 (cadence echo). Do NOT dispatch these concurrently.
- `internal/config/schema.go` + `internal/daemon/voice_keys.go`-adjacent
  wiring: 01/02 and 02/01 both touch VoiceConfig defaults area — serialize
  (01/02 first; 02/01 rebases on it).
- `internal/voice/talkloop.go`: 02/02 and 02/03 serialize (02/02 first).

### Phase 0: Test Gate (both branches, before ANY implementation dispatch)

Dispatch 00T leaves per branch (parallel across branches — disjoint files).
Brief: "Write tests ONLY, no implementation. Tests must fail RED for
missing-implementation reasons (missing symbol/behavior, never syntax).
Do NOT commit. Do NOT git add." Validate in-session against each branch
orchestrator's Test Gate matrix (never delegate review); on any delta, the
LESSER artifact updates to reflect the GREATER; commit gate tests with
`--no-verify` if RED-by-design trips compile hooks (state justification in
the commit body); set branch TESTS_VALIDATED. See skill reference
`tests-first-gate.md`.

### Phase 1+: Implementation (gated per branch)

Within a branch: strict chain per the Child Index dependencies (each impl
leaf brief adds: "The gate tests exist and are committed; make them pass;
do NOT delete, skip, weaken, or rewrite any gate test"). Dispatch via
`delegate_task`: goal = "Implement all tasks from <leaf>"; context = full
leaf text + consumed CT signatures + conventions + relevant source INLINED;
include the no-commit / no-git-add / no-read_file / write-once rules.

### Phase 2: Review and Commit Each Child

Review in-session (main model, never delegated): leaf spec, CT contracts,
Review Checklist; run the leaf's verify commands; `git diff` must show no
gate-test modification. Pass: stage the leaf's exact files, commit
`feat(voice): <leaf>` / `test(voice): <gate>`. Gaps: re-dispatch with
findings, max 3 cycles, then escalate.

### Phase 3: Integration Review (root)

After both branches COMPLETE: run the full e2e gates
(`e2e/suites/voice-local`, `e2e/suites/voice-bargein`, `-p 2` on macOS),
`make build`, `make test -p 2` (package sweeps), verify the off-switches:
`caller_hot_hold_ms=0` and `stream_reply=false` reproduce today's
behavior (byte-identical posture assertions in the gate suites). Update
`docs/workflows/voice-sidecar.md` + `docs/agents/configuration.md` with
the two new config fields (feature-code doc rule, AGENTS.md). Then merge
`plan/20261128-voice-turn-streaming` to main, re-run the gate set scoped to
the merged diff, remove the worktree.

### Discovered issues

Every leaf brief carries: "List every NEW problem found during
implementation (flakes, foreign-code regression risk, out-of-scope defects)
with evidence in your report." The orchestrator files each as a GitHub
issue at discovery (standing user rule 2026-11-25).

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied exactly (CT signatures, paths, wire JSON keys)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification (any diff = automatic NEEDS_FIXES)
- [ ] Additive-change rule honored: absent/zero config = today's bytes
- [ ] Code follows project conventions (gofmt, pkg/id, no I/O under mutex, two-value map asserts)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (prints, TODOs, placeholders, commented-out code)
- [ ] No line-number corruption (`     N|` prefixes) in source files

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language:** Go (repo monorepo, current toolchain; `make build`).
- **Naming:** exported only across package boundaries; wire JSON keys are
  snake_case and FROZEN once shipped (`caller_hot_ms`, `stream_seq`,
  `llm_ms`, `stream_reply`, `caller_hot_hold_ms`).
- **Imports:** `internal/voice` never imports `internal/agent` (import pin
  at voice_employee.go ~860 comment); bridging happens in `internal/daemon`.
- **Errors:** wrap with `fmt.Errorf("...: %w", err)`; never panic on the
  voice path; a failed frame send degrades to today's non-streamed behavior,
  it never wedges the turn.
- **Concurrency:** existing lock discipline for hot-path state (lastMicLoudAt
  rides playMu; atomics only where an existing field already uses one);
  no I/O under mutex; every drain/recv selects on ctx.Done().
- **Testing:** gate suites are hermetic e2e (`//go:build e2e`, fixtures in
  `e2e/suites/voice-*`); child unit tests follow `bargein_rms_test.go`
  fake-audio precedent. Full sweeps with `-p 2` on macOS (port exhaustion).
- **Formatting:** gofmt before reporting; `make agents-check` unchanged
  (no new packages in this tree).

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "agent answers speech fragments… a 2-word fragment 'Hey, I' dispatched at 23:03:35.839 — while the user was still speaking" | 01/01 CT1 caller-hot hold | TestCallerHot* (00T 01) + e2e hesitation suite (01/03) |
| R2 | "OWNER-APPROVED CONSTRAINT: add ZERO turn-taking latency — no window widening" | 01/01: mic-cold dispatch is byte-identical immediate; only hot-mic finals defer to the EXISTING window | TestCallerColdDispatchUnchanged (00T 01) |
| R3 | "Config: voice.caller_hot_hold_ms, default 300 (0 = off = legacy byte-identical)" | 01/02 CT4 + CT3 | TestCallerHotHoldConfig* (00T 01), keys wire round-trip (01/02) |
| R4 | "Keep exempt_phrases + energy_gate gates intact; a final that is ALSO a whole-residue exempt phrase or exceeds the hot window cap still dispatches fast" | 01/01 short-circuits (exempt residue, silenceCallerDeferralCap-style hold bound) | TestCallerHotExempt/ Cap (00T 01) |
| R5 | "Make it so that it's configurable (on by default)" (streaming) | CT4 `stream_reply` default ON; 02/01+02/02 | TestStreamReplyDefault (00T 02), e2e first-sentence-early (02/04) |
| R6 | "false = today's byte-identical completion-then-say path" | 02/02 gate on cfg; off = CT7 flow untouched | TestStreamOffLegacyShape (00T 02) |
| R7 | "supervisor path (supervisor_enabled=true) stays per-sentence-gated… pin the matrix in master" | CT7 P1 + matrix below | TestSupervisorPathUnchanged (00T 02) |
| R8 | "a streamed sentence can be REVOKED by the guard/rewrite after it started playing; document the posture… choose and pin in Interface Contracts" | CT7 P2 (per-sentence pre-check via daemon-bridged hook; stop-and-fallback; partial-speech-then-rewrite risk accepted) | 02/03 + TestGuardViolationStopsStream (00T 02) |
| R9 | "barge-in cancels remaining says via existing clear/gen machinery… the RUNNER must stop emitting new sentences on ctx cancel" | CT7 P3; 02/03 | TestCancelStopsStreamEmission (00T 02) |
| R10 | "reuse exactly what publishStreamDelta gets (assistant text deltas only, never tool args)" | CT6 SetVoiceDeltaSink at streamOnDelta site | TestDeltaSinkReceivesTextOnly (00T 02) |
| R11 | "transcript rows unchanged… persistExchange/session history must record the complete reply, not fragments" | CT7 P4 | TestTranscriptFullReplyOnce (00T 02) |
| R12 | "add per-say llm_stream_ms… and stream_seq… and for branch 01 a caller_hot_hold INFO line with fragment preview + age" | CT8 fields + 01/01 INFO log; cadence echo in 02/04 | TestCadenceCarriesStreamFields (02/04), INFO assertion (01/03) |
| R13 | "Test fixtures REQUIRED (AGENTS.md rule)… paired hesitation recordings (breath-mid-sentence vs true-stop)… hermetic e2e in the new gate suite style… -p 2 on macOS" | 01/00T + 01/03 fixtures; 02/04 stream suite | suite runs in Integration Test Plan |

Streaming × supervisor matrix (pinned, R7):

| supervisor_enabled | stream_reply | Behavior |
|---|---|---|
| true | any | today's per-sentence-gated post-completion flow (UNCHANGED; stream inert) |
| false | false | today's connected-utterance completion-then-say (byte-identical) |
| false | true (default) | streamed sentences via CT7 P1-P4, remainder connected per CT7 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-turn-boundary (branch) | COMPLETE | 1 | CLOSED 2026-12-02: caller-hot hold landed — `caller_hot_hold_ms` internal/config/schema.go:6095 (default 300, :5455; per-employee row :5454); child decode CallerHotMs internal/voicechild/keys.go:73 (mounted :348); gate tests callerhot_gate_test.go (TestCallerHotHoldsFinal :221, TestCallerHotHoldOffByteIdentical :296, TestCallerHotExemptPhrase :326, TestCallerHotCapForcesDispatch :349) |
| 01/00T-gate-tests | COMPLETE | 1 | CLOSED 2026-12-02: internal/voicechild/callerhot_gate_test.go + keys_callerhot_test.go present and green at HEAD |
| 01/02-config-keys-wire | COMPLETE | 1 | CLOSED 2026-12-02: keysWire CallerHotMs internal/daemon/voice_keys.go:70; additive omitempty; legacy byte-identity pinned by TestCallerHotHoldOffByteIdentical |
| 01/01-child-caller-hot-hold | COMPLETE | 1 | CLOSED 2026-12-02: C1 behavior in internal/voicechild/pipeline.go (callerHotMs consumed :348); gate rows above green |
| 01/03-e2e-hesitation-fixtures | COMPLETE | 1 | CLOSED 2026-12-02: e2e/suites/voice-local/voice_hesitation_test.go landed |
| 02-sentence-streaming (branch) | COMPLETE | 1 | CLOSED 2026-12-02: streamSayTurn live — internal/voice/talkloop.go:3082 (dispatch :2284); tree base ce7517413 merged; post-merge fix 624d9d372 (streamed say × omni inject routing) |
| 02/00T-gate-tests | COMPLETE | 1 | CLOSED 2026-12-02: internal/voice/stream_test.go (TestStreamSinkSplitsSentences :32, TestStreamSinkCancel :70) |
| 02/01-turn-runner-delta-sink | COMPLETE | 1 | CLOSED 2026-12-02: StreamSink seam internal/voice/stream.go:23 (WithStreamSink :146, StreamSinkFrom :157); TurnRunner interface unchanged (TestTurnRunnerInterfaceUnchanged stream_test.go:152); SetVoiceDeltaSink internal/agent/loop.go:3033 |
| 02/02-talkloop-stream-dispatch | COMPLETE | 1 | CLOSED 2026-12-02: talkloop_stream_test.go (TestStreamSaySequence :114, TestStreamNoDroppedText :158, TestStreamOffLegacyShape :203, TestSupervisorPathUnchanged :235, TestSayFramesCarryStreamFields :277) |
| 02/03-cancel-guard-interplay | COMPLETE | 1 | CLOSED 2026-12-02: TestCancelStopsStreamEmission talkloop_stream_test.go:328; TestGuardViolationStopsStream :366 (TestGuardHandoffNoRespeakPrefix :423) |
| 02/04-e2e-stream-suite | COMPLETE | 1 | CLOSED 2026-12-02: e2e/suites/voice-local/voice_stream_test.go (stream_seq/llm_ms + stream_reply coverage); cadence echo internal/voicechild/pipeline.go:2543-2545 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their branch's
test-gate leaf reaches TESTS_VALIDATED.

## Integration Test Plan

```bash
# per-branch, after TESTS_VALIDATED (RED -> GREEN transition is the proof):
go test ./internal/voicechild/ -run 'CallerHot' -count=1
go test ./internal/voice/ ./internal/daemon/ ./internal/agent/ -run 'Stream|DeltaSink' -count=1
# hermetic e2e tiers (-p 2 on macOS, AGENTS.md hard rule):
go test -tags e2e -p 2 ./e2e/suites/voice-local/ -count=1
go test -tags e2e -p 2 ./e2e/suites/voice-bargein/ -count=1
# root gates after both branches:
make build && make test   # full sweep honors -p 2
```

Expected: all GREEN with `voice.stream_reply` default on AND the two
off-switches (`caller_hot_hold_ms=0`, `stream_reply=false`) passing the
legacy-shape assertions. Cross-boundary: a streamed turn with a mid-turn
barge-in must (a) stop sentence emission, (b) let the existing clear/gen
machinery mute remaining says, and the transcript must still hold exactly
one full-reply row (CT7 P3/P4).

## Test Gate

Test leaves: `01-turn-boundary/00T-gate-tests.md`,
`02-sentence-streaming/00T-gate-tests.md` — dispatched in Phase 0 (parallel
across branches, disjoint files), validated by the control agent
(orchestrator, in-session) against the matrices in each branch
orchestrator.md. Delta protocol: update the LESSER artifact; deletion needs
written rationale.

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | caller-hot hold defers hot final | 01/01 CT1/CT2 | 01/00T matrix rows | 01/03 hesitation e2e | VALIDATED — callerhot_gate_test.go TestCallerHotHoldsFinal :221 + voice_hesitation_test.go |
| F2 | cold mic / hold off = immediate legacy dispatch | 01/01 | 01/00T | 01/03 | VALIDATED — TestCallerHotHoldOffByteIdentical :296 |
| F3 | caller_hot_hold_ms config + keys wire round-trip | 01/02 CT3/CT4 | 01/00T | n/a (wire) — covered by F1 e2e | VALIDATED — schema.go:6095 / keys.go:73 / voice_keys.go:70 + keys_callerhot_test.go |
| F4 | exempt-phrase + cap fast paths intact | 01/01 | 01/00T | 01/03 | VALIDATED — TestCallerHotExemptPhrase :326, TestCallerHotCapForcesDispatch :349 |
| F5 | delta sink seam (text-only, per-turn) | 02/01 CT5/CT6 | 02/00T | 02/04 | VALIDATED — stream.go:23/:146/:157, SetVoiceDeltaSink loop.go:3033 |
| F6 | streamed sentence dispatch (first-sentence-early) | 02/02 CT7 | 02/00T | 02/04 | VALIDATED — streamSayTurn talkloop.go:3082; TestStreamSaySequence :114. NOTE (OPEN 2026-12-02): first-sentence-early mid-GENERATION (H14c agent-bridge early-commit) remains open — see header |
| F7 | stream off = byte-identical; supervisor matrix | 02/02 CT7 P1 | 02/00T | 02/04 | VALIDATED — TestStreamOffLegacyShape :203, TestSupervisorPathUnchanged :235 |
| F8 | cancel stops emission; guard stop/fallback | 02/03 CT7 P2/P3 | 02/00T | 02/04 barge-in stream test | VALIDATED — TestCancelStopsStreamEmission :328, TestGuardViolationStopsStream :366 |
| F9 | transcript/history record full reply once | CT7 P4 | 02/00T | 02/04 | VALIDATED — TestStreamNoDroppedText :158 + TestGuardHandoffNoRespeakPrefix :423 |
| F10 | telemetry llm_stream_ms/stream_seq + caller_hot_hold INFO | CT8 | 02/00T cadence | 02/04 + 01/03 | VALIDATED — StreamSeq/LLMMs frame.go:73-74, cadence echo pipeline.go:2543-2545, TestSayFramesCarryStreamFields :277 |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (none yet).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda (appended to the dispatch brief). Never edit a dispatched
leaf document mid-execution.

## Open Questions

1. Branch 01: does the barge-in-latched case still need the FAST interrupt
   (it does — interrupt stays on arrival; only the prompt DISPATCH is
   held)? Pinned answer: yes, interrupt unchanged, dispatch held; if live
   validation shows the held dispatch races the daemon's clear-for-barge-in
   and DROPS the caller's utterance (the original reason for the immediate
   path), the 01/01 leaf must merge the held fragment into the pending
   buffer WITHOUT losing it on clear — flagged for Phase-2 review focus.
2. Branch 02: should streamed sentences ride the filler-clip path
   (clip_id) when pre-rendered? Default: no — live synth only; revisit if
   first-sentence audio target (<0.8 s) is missed.
3. Should `stream_reply` get an employee_leg row override like
   turn_confirm_ms? Deferred (not in this tree) unless the owner asks.

## Notes

- Known constraints: qwen3-TTS serializes on socrates:8001 (measured TTS
  ttfb ~0.4 s idle); the win is dispatching each sentence as soon as the
  LLM completes it, not parallel TTS.
- The daemon-side half of the fragment bug (silence-nudge collision) is
  already fixed: cfafe453e (silenceCallerLookback 2 s,
  internal/voice/talkloop.go:718-732) — do not re-fix.
- Rumble STT self-segmentation is a server-side property
  (docs/research + /home/caimlas/rumble-server on socrates); this plan
  deliberately does NOT chase server endpointing — the child-side evidence
  gate is the fix surface.
- Risky integration areas: the p.checks verdict channel (double-speak or
  dropped tails if the final reconciliation is wrong — 02/02 carries the
  explicit invariant), and the barge-in-final merge path interacting with
  the held buffer (F1/R1 edge).
- Deviations from the expected shape: none. 02-config-keys-wire IS kept —
  the child-side signal avoids a signal wire change, but the
  `caller_hot_hold_ms` config still must reach the child, so one additive
  keys field is required.
- Shape decision recorded: branch-01 chain runs 00T → 02 (inert wire) →
  01 (behavior) → 03; numbering stays per the expected shape, dependencies
  are declared in the Child Index.
