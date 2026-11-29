# StreamSink + Agent Delta Wiring - Implementation Leaf (02-sentence-streaming)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests exist and are committed — make the F5/F6 rows pass.
> Do NOT delete, skip, weaken, or rewrite any gate test. Implement ALL
> tasks with TDD. **Do NOT commit** — the orchestrator handles git. Do NOT
> read_file existing source — search_files/cat. Write once, don't read
> back. Report files, verify output, deviations, discovered issues.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** The sink type (internal/voice) + the delta bridge (agent seam,
  daemon wiring): streamed assistant text reaches a per-turn StreamSink.
- **Dependencies:** 00T-gate-tests.md (TESTS_VALIDATED)
- **Estimated Context:** ~85K
- **Concurrency Group:** B (files disjoint from 01-turn-boundary except the
  config-serialization note below)

## Goal

Three edits, one seam each:

1. **internal/voice/stream.go (new):** StreamSink exactly per CT5 —
   mutex-guarded accumulation of OnDelta text, NextSentence returns text
   up to the next sentence terminator (match SplitSentences' terminator
   set, supervisor.go:457; also emit on Close() for the tail at a bounded
   flush), ctx-cancellable, Remainder() = accumulated-not-yet-returned.
2. **internal/agent/loop.go (seam):** SetVoiceDeltaSink on AgentLoop +
   call from the existing streamOnDelta closure (~6245-6251) with the raw
   assistant text delta — AFTER whatever publishStreamDelta consumes,
   nil-guarded, error-swallowing (a dead sink never fails the LLM call),
   never tool-args.
3. **internal/daemon/voice_employee.go (bridge):** in loopTurnRunner.Run
   (:703), when streaming resolves on for this call's config: create
   StreamSink, loop.SetVoiceDeltaSink(sink.OnDelta) on the per-session
   clone (mirror the reasoning-sink lifecycle: set before RunOnce, clear
   after — cached clones must not leak sinks across turns/sessions), wrap
   ctx with voice.WithStreamSink(ctx, sink) before calling Turns.Run,
   Close() the sink when RunOnce returns. TurnRunner interface stays
   UNCHANGED (compile-shape test pins it).

## Context

Config resolution: `voice.stream_reply` (*bool, nil = default ON) lives on
VoiceConfig (CT4). loopTurnRunner already holds config access via its
wiring (bindingTurnRunner, voice_wiring.go ~2332) — thread a resolved
`streamReply bool` onto the runner struct at construction (same place the
fenceFactory/momentResolver are set) rather than re-resolving per turn.
Employee-row overrides: OUT of scope (root OQ3).

## Verified Anchors

- internal/voice/supervisor.go:457 — SplitSentences (terminator set to match)
- internal/agent/loop.go:6245-6251 — streamOnDelta closure + chatWithFailoverRaw call
- internal/agent/loop.go:10504 — publishStreamDelta (what the sink piggybacks alongside)
- internal/daemon/voice_employee.go:703 — loopTurnRunner.Run; ~855-895 reasoning sink lifecycle precedent
- internal/voice/binding.go:110 — TurnRunner (do not change)
- internal/config/schema.go:5988 — VoiceConfig block (CT4 StreamReply field — coordinate: branch 01's leaf 02 edits the SAME struct; land yours after or merge both field adds in one pass per root serialization)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voice/stream.go — CT5 verbatim:
type StreamSink struct{ /* mu sync.Mutex; buf strings.Builder; closed bool; wake chan struct{} (cap 1) */ }
func NewStreamSink() *StreamSink
func (s *StreamSink) OnDelta(text string)
func (s *StreamSink) NextSentence(ctx context.Context) (string, bool)
func (s *StreamSink) Remainder() string
func (s *StreamSink) Close()
func WithStreamSink(ctx context.Context, s *StreamSink) context.Context
func StreamSinkFrom(ctx context.Context) *StreamSink
// internal/agent/loop.go:
func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string))
```

### What This Leaf Consumes

- CT5/CT6 as above; CT4 `StreamReply *bool`; SplitSentences terminator semantics

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | stream.go full impl | Create: internal/voice/stream.go | `go test ./internal/voice/ -run TestStreamSink -count=1` | compile RED | F5 GREEN | sink tests incl. cancel + remainder + close-flush |
| T2 | SetVoiceDeltaSink + streamOnDelta call | Modify: internal/agent/loop.go (~6245 closure, field on AgentLoop struct) | `go test ./internal/agent/ -run VoiceDelta -count=1` (add minimal test in loop_test.go area if none) | RED: method missing | PASS | Given sink fn set; When streaming reply with tool calls; Then fn receives assistant text deltas only, nil-safe when unset |
| T3 | loopTurnRunner bridge + config field | Modify: internal/daemon/voice_employee.go (:247 struct, :703 Run), internal/config/schema.go (StreamReply field + DefaultConfig ON + *nil default resolution) | `go test ./internal/daemon/ ./internal/config/ -run 'Stream|Sink' -count=1` | RED | F6-rows + TestStreamReplyDefault + TestSinkIsPerTurnFresh GREEN | Given stream on; When Run; Then ctx carries sink, clone's delta sink == sink.OnDelta, cleared after; next Run gets a FRESH sink; transcript/persistExchange untouched (F11 pin stays) |
| T4 | Doc line | Modify: docs/workflows/voice-sidecar.md (stream_reply paragraph; note supervisor matrix P1) | `make agents-check` | n/a | PASS | — |

## Self-Verification Checklist

- [ ] F5/F6 matrix rows GREEN; F7+ rows may stay RED (02 not merged)
- [ ] CT5 signatures match exactly (talkloop leaf codes against them)
- [ ] No mutex held across channel ops; wake channel never blocks (cap 1, drain-on-send)
- [ ] Delta sink nil-guarded; swallowed errors; TurnRunner interface untouched
- [ ] gofmt; no artifacts

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]
4. **Discovered issues:** [evidence]

## Review Checklist (For Review Agent)

- [ ] Sink lifecycle on cached clones proven leak-free (two sequential Runs, second sees fresh sink)
- [ ] streamOnDelta insertion cannot error the LLM path
- [ ] Terminator set == SplitSentences (no divergence bug)

## Notes

- If OMO/tests reveal deltas arrive mid-word (they will), that is fine —
  the sink splits on the accumulated buffer, never per-delta.
- Keep stream.go under ~150 lines; no generics needed.
