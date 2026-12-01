# Child Prewarm Render Lane - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voicechild/prewarm_gate_test.go`). Your job: make them pass. Do
> NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contracts CP0, CP1, CP6)
- **Scope:** render clips into the store with no live call pipeline
- **Dependencies:** 01 (store classes), 02 reviewed
- **Estimated Context:** ~65K
- **Concurrency Group:** C

## Goal

Today a `clip_render` frame only renders inside a live call pipeline, so
nothing can be cached before a call exists
(`internal/voice/AGENTS.md:1024-1044`). Add a prewarm mode: a frame whose
call id carries the reserved prefix renders into the store with no pipeline,
no audio socket, and no call registration.

## Context

- `internal/voicechild/clips.go` - the clip planner's child side: the
  `clip_render` handler, `renderClip`, the store hit path, and `clip_ready`
  emission. This is the main file.
- `internal/voicechild/child.go` - the text-socket frame loop and dispatch.
- `internal/voicechild/keys.go` - `KeysFrame` decode. Add one optional field.
- `internal/voiceframe/frame.go` - the byte-exact frame keys. Do NOT change it.
- Store writes happen ONLY child-side (`internal/voice/AGENTS.md:982-992`).

## Verified Anchors

- `internal/voice/AGENTS.md:1006-1023` - clip_render handling, store hit replaces synth, miss falls through.
- `internal/voice/AGENTS.md:1018-1023` - clip_render before keys queues (cap 256), drains when providers exist.
- `internal/voice/clipstore/store.go:150` - `Put(key string, meta Meta, pcm io.Reader) error`.
- `internal/voice/AGENTS.md:982-992` - canonical 16000 Hz render rate for stored clips.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// clips.go
const PrewarmCallIDPrefix = "prewarm:"

// A clip_render whose call_id starts with the prefix:
//   - builds the provider from the keys-line identity (same construction as a
//     live render, canonical 16000 Hz output rate)
//   - synthesises each {key,text} that the store does not already have
//   - puts each with Meta.Class from the keys-line clip_class ("" -> "keyed")
//     and Meta.Ref = the call-id suffix (the employee id)
//   - writes NO audio to any socket and registers NOTHING in any call map
//   - answers one clip_ready per key, echoing the same call_id
// Store hit: answers ok:true with zero synthesis and calls Store.Touch(key).

// keys.go
// KeysFrame gains: ClipClass string `json:"clip_class,omitempty"`
// String()/LogValue() unchanged for this field (not secret material).
```

### What This Leaf Consumes

- [Gate tests] `internal/voicechild/prewarm_gate_test.go`, committed by the orchestrator
- CP1 `Store.Put` with `Meta.Class`, `Store.Touch`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add `ClipClass` to `KeysFrame` (omitempty, byte-exact tag) and thread it to the clip renderer. Absent means "keyed". | Modify: internal/voicechild/keys.go | `go test ./internal/voicechild/ -run TestPrewarm` | field missing | GREEN |
| T2 | Add the prewarm branch in the `clip_render` handler: detect the prefix, render with no pipeline, canonical 16k, bounded concurrency (the existing render worker limit), ctx from the connection lifetime. | Modify: internal/voicechild/clips.go | `go test ./internal/voicechild/ -run TestPrewarm` | branch missing | GREEN |
| T3 | Emit `clip_ready` per key with the echoing call id and `ok` as `*bool`; a store hit answers `ok:true` with zero synth and calls `Touch`. | Modify: internal/voicechild/clips.go | `go test ./internal/voicechild/ -run TestPrewarmClipReadyEcho` | emission missing | GREEN |
| T4 | Verify the live-call path is untouched: run the existing clip suites and confirm a call-scoped `clip_render` behaves byte-identically (queue-before-keys, hit/miss, clip_id playback). | Verify only | `go test ./internal/voicechild/ -run 'TestClip'` | n/a | GREEN |
| T5 | After the prewarm render pass, call `Store.Sweep` ONCE with the keys-line policy (`clip_sweep_max_keyed`, `clip_sweep_ttl_min`; `Protect` nil) and log the CP9 sweep line. Absent policy fields mean no sweep. | Modify: internal/voicechild/clips.go | `go test ./internal/voicechild/ -run TestPrewarmSweep` | no sweep | GREEN |
| T6 | Verify no new socket write and no registry insert on the prewarm path (grep the changed handler for `audioOut` and call map use). | Verify only | `grep -n 'audioOut\|calls\[' internal/voicechild/clips.go` | n/a | only live-call sites remain |

## Self-Verification Checklist

- [ ] `go test ./internal/voicechild/` GREEN, existing clip suites included
- [ ] `internal/voiceframe/frame.go` untouched
- [ ] The prewarm path writes no PCM to any socket and opens no call entry
- [ ] Stored clip rate is 16000 regardless of any negotiated wire codec
- [ ] `clip_ready` carries the same call id it received
- [ ] An unknown event or an absent `clip_class` still behaves (default keyed)
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/voicechild/{clips.go,keys.go}
2. **Verify command + output:** the voicechild runs (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP6 wire shape exact: prefix, frame keys, `ok` as `*bool`
- [ ] Old-child degradation still true: no clip_ready means the daemon proceeds
- [ ] No second speech path; the prewarm path produces files, never audio
- [ ] Class and Ref land in `Meta` (assert by test, not by eye)
- [ ] `clip_id` playback path unchanged (`internal/voicechild/clips.go` hit branch)
- [ ] Gate tests untouched and GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- The prewarm path exists because R1 requires audio before the dial. Do not
  "simplify" it back into the setup path; that is the behaviour being added.
- One render lane per connection. Concurrent prewarm connections are bounded
  by the daemon (CP7), not by this leaf.
- Never log clip text or the identity beyond the existing redacted log fields.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A6: the reserved prefix constant lives in `internal/voiceframe` as
   `PrewarmCallIDPrefix`. `internal/voice` re-exports it (leaf 07 owns that
   file); the child uses the voiceframe constant directly. voicechild must
   NOT import `internal/voice` (verified today: it does not).
2. Gate-pinned symbols to satisfy: `clipstore.Meta.Class`, `Meta.Ref`,
   `clipstore.ClassKeyed`, child `PrewarmRender` behaviour, and `clip_ready`
   echoing the same call id.
