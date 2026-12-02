# Voice Opening Prewarm - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 12 documents (2 test gates: 00T, 01T; 10 implementation leaves: 01-10)
- **Scope:** Serve the opening turns of a voice conversation from
  pre-rendered audio instead of live synthesis, without freezing the whole
  conversation. This covers: a per-call scripted or LLM-composed opening,
  a persistent "pickup" line for inbound calls, a bounded inbound answer
  hold, and the clip-store lifecycle (classes + eviction) that makes the
  cached set bounded.
- **Design source:** the design conversation held 2026-11-30 in this repo.
  Decisions and their rationale are in `## Open Questions` and
  `## Requirement Traceability`. The user has NOT ratified the defaults
  yet; the plan records them as design choices, not as spec.

## Goal

A caller must hear the agent's first line in under ~300 ms after the agent
decides what to say. Live filler synthesis costs 0.7-4.8 s per line
(`internal/voice/AGENTS.md:960-964`). The repo already pre-renders
filler-class lines to a content-addressed clip cache and plays them with
zero synthesis. This tree extends that mechanism to the opening exchange:

1. The opening text may be hand-authored or LLM-composed, before the call.
2. The rendered audio is cached, and a cache hit costs one file read.
3. The text stays mutable: a different text is a different clip key, and
   the old clip stays beside the new one until the sweeper removes it.
4. Inbound calls may hold the answer for a bounded number of milliseconds
   to finish compose + render, and play a persistent pickup line first.

## Architecture

The existing clip pipeline is the substrate. Nothing here adds a second
speech path.

- **Store** (`internal/voice/clipstore`): content-addressed PCM under
  `$MEEPT_HOME/voice_clips/`, keyed by
  `sha256("v1" \x1f text \x1f vendor \x1f model \x1f voice \x1f sha256(ref))`
  (`internal/voice/clipstore/key.go:51`, Contract C1, FROZEN). This tree
  adds a lifecycle class to the metadata and a sweeper, and does not touch
  the key.
- **Render** (child, `internal/voicechild/clips.go`): renders a
  `clip_render` frame into the store. Today it requires a live call
  pipeline. This tree adds a prewarm mode keyed by a reserved call id, so
  the daemon can render before a call exists.
- **Playback** (child, same file): a store hit replaces synthesis entirely
  and rides the existing playback lane, so pacing, barge-in, and the
  `played` edge are unchanged (`internal/voice/AGENTS.md:1012-1018`).
- **Talk loop** (`internal/voice/talkloop.go`): stamps `clip_id` on
  filler-class `say` frames only. This tree adds the opening lane, an
  answer-class hook, and a content-clip authorisation.
- **Daemon planner** (`internal/daemon/voice_clip_planner.go`): ships
  `clip_render` for lane pools at call setup. This tree adds a dial-time
  dispatch (`internal/daemon/voice_prewarm.go`) that runs after the
  allowlist/effects/audit gates and before the call.
- **Inbound manager** (`internal/voice/manager.go:405-418`): answers
  immediately on `call.initiated`. This tree adds a bounded, fail-open
  hold before `AnswerCall`.

Data flow, outbound:

```
gate allows dial -> compose (optional) -> normalize -> ClipKey per line
  -> prewarm render (child, reserved call id) -> store .pcm
dial -> answer -> setup -> keys -> talk loop: caller final
  -> ClassifyAnswer -> cached branch line (clip hit, ~0 synth) OR live turn
```

Data flow, inbound with `answer_hold_ms > 0`:

```
call.initiated -> start compose+render (bounded) -> hold min(budget, ms)
  -> AnswerCall -> tier-1 pickup line from the persistent store -> stream
  -> tier-2 personalized line plays as line 2 if its clip is ready
```

## Interface Contracts

Values below are the integration surface. Implement them verbatim. Where a
value is a design choice rather than a spec quote, the Open Questions
section says so.

### CP0: Frozen, do not change

- `clipstore.ClipKey` (`internal/voice/clipstore/key.go:51`) is FROZEN.
  Class, call id, and employee id are NEVER key components.
- The store layout is FROZEN: `<key>.pcm` plus `<key>.json` sidecar
  (`internal/voice/AGENTS.md:982-992`).
- The single-speech-path rule is FROZEN: a clip is an audio attribute of
  an existing `say`, never a second speech path; TEXT stays the transcript
  source (`internal/voice/AGENTS.md:993-1005`).
- C1 frame keys are byte-exact. New event kinds are additive; an old child
  ignores them and the daemon degrades to live synthesis.

### CP1: Clip lifecycle classes + sweeper (`internal/voice/clipstore`)

```go
// meta.go - Meta gains two additive fields (JSON omitempty). Empty Class
// means "written before this tree" and resolves to ClassKeyed. No
// migration, no key change.
const (
    ClassPersistent = "persistent" // agent identity / pickup lines; NEVER swept
    ClassKeyed      = "keyed"      // personalized repeats ("hey {name}"); LRU-bounded
    ClassEphemeral  = "ephemeral"  // campaign / one-call openings; TTL-bounded
)
// Meta.Class string `json:"class,omitempty"`
// Meta.Ref   string `json:"ref,omitempty"`   // employee id or call id, telemetry only
func (m Meta) EffectiveClass() string // "" -> ClassKeyed

// sweeper.go
type SweepPolicy struct {
    MaxKeyed     int           // 0 -> 500
    EphemeralTTL time.Duration // 0 -> 1h
    Protect      func(text string) bool // true = never delete (lane pools, pickup)
}
type SweepStats struct{ Scanned, DeletedKeyed, DeletedEphemeral, Protected, Kept int }
func (s *Store) Sweep(ctx context.Context, p SweepPolicy) (SweepStats, error)
// Touch refreshes the .pcm mtime so LRU reads a real last-used time.
// Called on a cache HIT. No meta rewrite.
func (s *Store) Touch(key string) error
// v1 wiring: the CHILD calls Sweep once per prewarm connection (CP6), with
// Protect nil. Lane-pool lines are protected by being ClassPersistent, which
// is the real guarantee; Protect stays available for a later caller.
// Owner: 01-clip-lifecycle.md
// Consumers: 06-child-render-lane.md (class+ref on Put, Touch on hit, Sweep call)
```

### CP2: Config surface (`internal/config/schema.go`) - leaf 02 is the ONLY owner

```go
// Additive. Zero value = legacy byte-identical. Defaults materialize ONLY
// when the parent block is Enabled (normalize pass, existing pattern).
type VoiceOpeningConfig struct {
    Enabled  bool                `json:"enabled"`   // voice.opening.enabled; default false
    Lines    []string            `json:"lines"`     // hand-authored pool, class-agnostic fallback (R3)
    Branches map[string][]string `json:"branches"`  // class -> lines; keys yes|no|who_is_this|voicemail
    Generate bool                `json:"generate"`  // true = compose when Lines and Branches are empty
    Variants int                 `json:"variants"`  // default 3; clamp 1..5
    BudgetMs int                 `json:"budget_ms"` // compose+render budget; 0 = fire, never wait
    Class    string              `json:"class"`     // store class for rendered opening clips: "ephemeral" (default) | "keyed" | "persistent"
    Persona  string              `json:"persona"`   // optional; compose persona override ("" = none)
    Goal     string              `json:"goal"`      // optional; compose call objective ("" = none)
}
type VoiceInboundConfig struct {
    AnswerHoldMs int      `json:"answer_hold_ms"`        // default 0 = answer immediately (legacy)
    Personalized bool     `json:"personalized_greeting"` // default false; tier-2 "hey {name}"
    KnownLines   []string `json:"known_caller_lines"`    // template pool; "{name}" slot
}
type VoiceClipStoreConfig struct {
    MaxKeyed        int `json:"max_keyed"`         // default 500
    EphemeralTTLMin int `json:"ephemeral_ttl_min"` // default 60
}
// No Enabled field by design: zero values are resolved by the CALLER into
// clipstore.SweepPolicy defaults (CP1); negative values clamp to 0.
// VoiceConfig gains: Opening VoiceOpeningConfig; Inbound VoiceInboundConfig;
//                    ClipStore VoiceClipStoreConfig
// EmployeeLegConfig gains: OpeningLines []string `json:"opening_lines"` (no omitempty:
// the gate asserts both keys encode on a zero row, matching neighbouring
// EmployeeLegConfig tags) and Opening *bool `json:"opening"` (tri-state).
// Lane resolution (GATE-PINNED 2026-12-01): the opening lane does NOT ride
// VoiceLanes(), which returns []LaneLine. It is a separate resolver:
//   const LaneOpening = "opening"
//   func VoiceOpeningLanes(cfg *config.Config, employeeID string) map[string][]string
// Per class: voice.opening.branches[class] > row opening_lines > voice.opening.lines,
// the last held under the "" key as the class-agnostic fallback. Row tri-state
// false disables; nil inherits voice.opening.enabled. THE RESOLVER IS PURE
// (it returns pools even when enabled is false; consumers combine it with the
// resolved enabled flag) - row tri-state false is the one switch it honours.
// "" IS A POOL KEY ONLY:
// a classifier returning "" means "no class" (live turn), never the fallback pool.
// Owner: 02-config-and-lanes.md
// Consumers: 01 (clip store policy), 03 (opening pool), 05 (compose), 07 (dispatch), 08 (hold)
```

### CP3: Opening lane in the talk loop (`internal/voice/talkloop.go`)

```go
// TalkLoopConfig gains:
OpeningLines  map[string][]string // class -> pool, "" = fallback; empty = disabled (legacy)
ContentClipOK bool     // true = a content-lane say may carry clip_id (tree amendment)
// TalkDeps gains (both optional, nil = legacy byte-identical):
ClassifyAnswer func(transcript string) string // "" = no class -> live turn
// Behaviour, FIRST final of a call only:
//   1. class := ClassifyAnswer(transcript); "" -> live turn, nothing changes.
//   2. pool := OpeningLines[class]; if empty, pool = OpeningLines[""];
//      line := PickLine(pool, class, cursor); "" -> live turn.
//   3. no clip identity -> live turn (no clip_id is possible).
//   4. say{text: line} through the EXISTING sayClip helper (which stamps
//      clip_id), after the SAME supervisor allowance a content sentence uses;
//      denial -> live turn.
//   5. the turn is NOT started for that final: the caller's words are
//      recorded by the existing heard path, the branch line by the existing
//      RecordSpokenLine. Next final runs a normal turn with that history.
//   6. a miss in the store still sends the same say, and the child falls
//      through to live synth byte-identically (no new fallback code).
// Owner: 03-talkloop-opening.md
// Consumers: 04 (provides ClassifyAnswer), 07 (wiring), 08 (uses the same say path)
```

### CP4: Answer classification (`internal/voice/answer_class.go`)

```go
// Pure, no I/O, no allocation growth on the hot path.
const (
    AnswerYes         = "yes"
    AnswerNo          = "no"
    AnswerWhoIsThis   = "who_is_this"
    AnswerVoicemail   = "voicemail"
    AnswerUncertain   = "uncertain" // -> "" from Classify: live turn
)
// Classify returns AnswerUncertain for anything it cannot place. The talk
// loop treats AnswerUncertain exactly like "" (live turn).
func Classify(transcript string) string
// Owner: 04-answer-class.md
// Consumers: 03 (seam), 07 (wiring)
```

### CP5: Compose seam (`internal/voice/opening`)

```go
package opening

type Caller struct{ Name string; Known bool; LastCallSummary string }

type Input struct {
    EmployeeID string
    Persona    string // employee persona text; NEVER logged
    Goal       string // call objective
    Caller     Caller
    Variants   int    // capped at 5 by the caller
    MaxChars   int    // per-line cap; 0 -> 160
}

type Composer interface{ Compose(ctx context.Context, in Input) ([]string, error) }

// LLMComposer performs ONE non-streaming completion. It is not a turn: no
// transcript rows, no tools, no budget consumer beyond the call itself, no
// metrics row, no semantic-cache put. llm.Chatter.Chat carries NO tools
// parameter (tools live on the client), so "tools off" means "a chatter with
// no tools attached" and the testable pin is exactly one Chat call.
// Completion encoding (2026-12-01): one line per variant, newline-separated.
type LLMComposer struct{ Chatter llm.Chatter }

// NormalizeLine is applied ONCE, inside the composer, before the text
// reaches the render path AND the say path. ClipKey hashes text verbatim,
// so a normalize mismatch is a permanent cache miss.
func NormalizeLine(s string) string
// Owner: 05-compose.md
// Consumers: 07 (invokes), 06 (renders the returned text verbatim)
```

### CP6: Prewarm render lane (child, no live call)

```
// Reserved call id prefix; additive C1 usage, no new frame event needed.
// SOURCE OF TRUTH (2026-12-01): voiceframe.PrewarmCallIDPrefix (shared,
// stdlib-only, imported by both sides). internal/voice re-exports it as
// voice.PrewarmCallIDPrefix for daemon callers; voicechild uses the
// voiceframe constant directly (voicechild must NOT import internal/voice).

daemon -> child (existing text socket):
  keys line (identity complete, as today, PLUS the new optional selectors)
    clip_class: "ephemeral" | "keyed" | "persistent"  (omitempty; absent = "keyed")
    clip_sweep_max_keyed, clip_sweep_ttl_min           (omitempty ints; absent = no sweep)
  {"event":"clip_render","call_id":"prewarm:<employee>","clips":[{"key":..,"text":..}]}
child:
  a clip_render whose call_id carries the prefix renders into the store with
  NO audio pipeline, then answers
  {"event":"clip_ready","call_id":"prewarm:<employee>","key":..,"ok":true}
  Meta.Class = the keys-line clip_class (default "keyed"); Meta.Ref = the
  employee id from the call-id suffix.
  After the render pass, ONE Store.Sweep with the keys-line policy
  (Protect nil), child-side: the store dir is child-owned.
Old child: unknown/queued shape -> no clip_ready -> the daemon treats the
render as not-ready and never waits on it. Degradation is silent and legal.
// Owner: 06-child-render-lane.md (child decode + render + sweep), 07 (daemon encode)
// Consumers: 07 (sends the frames), 08 (checks readiness)
```

### CP7: Dial-time dispatch (`internal/daemon/voice_prewarm.go`)

```go
// Fire points:
//   outbound: the real call site is internal/voice/dial.go
//             (outboundPolicyGate, then DialOut). Fire AFTER the gate
//             returns allow and BEFORE DialOut, in parallel with it; a
//             denied dial must render nothing. Leaf 07 owns dial.go too.
//   inbound:  leaf 08 owns the inbound call site; it calls PrewarmAsync on
//             call.initiated when voice.inbound.answer_hold_ms > 0.
// Budget: voice.opening.budget_ms. 0 = fire and forget, never wait.
// Concurrency: one render lane per employee, latest request wins.
// Failure: WARN, never fails the dial and never fails the call.
type PrewarmRequest struct {
    EmployeeID string
    CallID     string // "" for a pre-dial request
    Lines      []string
    Class      string // CP1 class for the rendered clips
}
func (w *VoiceWiring) PrewarmAsync(ctx context.Context, req PrewarmRequest)
// Owner: 07-daemon-prewarm-dispatch.md
// Consumers: 08 (inbound path), 09 (docs)
```

### CP8: Inbound answer hold (`internal/voice/manager.go`)

```go
// ManagerConfig gains (gate-pinned): AnswerHoldMs int, Personalized bool,
// KnownLines []string - values plumbed from VoiceConfig by the daemon.
// Optional readiness seam: SetAnswerHoldHook(func(ctx, ev) time.Duration).
// Before m.tel.AnswerCall in HandleCallEvent:
//   hold = 0 when AnswerHoldMs == 0; else min(AnswerHoldMs, hook readiness)
// Tier 1 source (2026-12-01): the EXISTING voice.greeting line, rendered with
// class persistent. No new pickup key.
// Tier 1 = the persistent pickup line: ALWAYS served from the store, never
// gated on the LLM. Tier 2 = the personalized line: rendered in parallel,
// plays as line 2 if ready, dropped otherwise, never blocking.
// Fail-open, in this order: hold 0 -> answer now; no StreamURL -> the
// existing refusal path is unchanged; hold budget expires -> answer now;
// any error -> answer now.
// Owner: 08-inbound-hold.md
// Consumers: 09 (docs + TUI)
```

### CP9: Telemetry (log lines only, no new event-ring kinds)

```
INFO voice opening compose employee=<id> variants=<n> ms=<n>
INFO voice opening render employee=<id> hits=<n> misses=<n> ms=<n>
INFO voice opening branch class=<class> clip=<bool>
INFO voice inbound hold ms=<n> reason=budget|ready|off
INFO voice clipstore sweep scanned=<n> keyed=<n> ephemeral=<n> protected=<n>
```
Names and counts only. Never text, never paths, never key material.

## Child Document Index

| # | Document | Type | Write targets | Dependencies | Est. Context | Group |
|---|----------|------|---------------|--------------|--------------|-------|
| 00T | 00T-unit-tests.md | test leaf | new `*_test.go` files only | none | ~50K | A |
| 01T | 01T-e2e-tests.md | test leaf | new e2e suite files only | none | ~55K | A |
| 01 | 01-clip-lifecycle.md | leaf | `internal/voice/clipstore/*` | gate | ~65K | B |
| 02 | 02-config-and-lanes.md | leaf | `internal/config/schema.go`, `internal/voice/lanes.go` | gate | ~60K | B |
| 03 | 03-talkloop-opening.md | leaf | `internal/voice/talkloop.go` | 02, 04 | ~70K | D |
| 04 | 04-answer-class.md | leaf | `internal/voice/answer_class.go` (new) | none (new file; shape pinned by CP4) | ~45K | C |
| 05 | 05-compose.md | leaf | `internal/voice/opening/*` (new package) | gate | ~65K | B |
| 06 | 06-child-render-lane.md | leaf | `internal/voicechild/clips.go`, `internal/voicechild/child.go` | 01 | ~65K | C |
| 07 | 07-daemon-prewarm-dispatch.md | leaf | `internal/daemon/voice_prewarm.go` (new), `internal/daemon/voice_clip_planner.go` | 01, 02, 05, 06 | ~70K | D |
| 08 | 08-inbound-hold.md | leaf | `internal/voice/manager.go`, `internal/daemon/voice_answer_hold.go`, talk-loop construction site | 02, 03, 04, 07 | ~60K | E |
| 09 | 09-surface-docs.md | leaf | `docs/workflows/voice-opening.md`, `docs/workflows/voice-sidecar.md`, `docs/agents/configuration.md`, `internal/voice/AGENTS.md` | 03, 07, 08 | ~45K | F |
| 10 | 10-tui-parity.md | leaf | `internal/tui/voice_opening_status*.go`, `ui/flutter_ui` voice status strings | 07, 08 | ~45K | F |

Group A: both gate leaves, parallel.
Group B: 01, 02, 05 in parallel. File-disjoint: clipstore package / config schema
plus lanes / new `internal/voice/opening` package.
Group C: 04 and 06 in parallel after 02 and 01. 04 owns a new file only; 06
owns the child clips surface.
Group D: 03 and 07 in parallel after B and C. 03 owns `talkloop.go`; 07 owns
two daemon files. No overlap.
Group E: 08 alone (`manager.go`).
Group F: 09 and 10 in parallel after 08 (docs and TUI read the final
telemetry names; docs and display files are disjoint).

**File-serialization rule:** leaf 02 is the ONLY writer of
`internal/config/schema.go` for the whole tree. Every other leaf consumes the
keys. If a leaf needs a new key, it reports the gap to the orchestrator; the
orchestrator amends 02 with a dated addendum.

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. All work runs in the
isolation worktree `.hermes/worktrees/voice-opening-prewarm` on branch
`plan/voice-opening-prewarm` (Phase 0 below). Every dispatch context names
the worktree absolute path.

### Phase 0: Test Gate

1. Create the worktree: `git worktree add .hermes/worktrees/voice-opening-prewarm -b plan/voice-opening-prewarm`.
2. Dispatch 00T + 01T in parallel (group A). Brief: tests ONLY, RED for
   missing-implementation reasons, do NOT commit.
3. Validate in-session against the Test Gate matrix. Apply the delta
   protocol. Commit the gate tests and document which scoped gates ran.
4. Set 01-09 to TESTS_VALIDATED.

### Phase 1: Group B (01, 02, 05 parallel)

Standard dispatch shape: full leaf text plus CP0-CP9 inlined, plus "Do NOT
commit. Do NOT run git add. Make the committed gate tests pass; do NOT weaken
gate tests. No read_file on existing sources; write once and stop."

### Phase 2: Group C (04, 06 parallel) after 01 and 02 are REVIEWED

04 gets CP3 plus CP4. 06 gets CP1, CP6, and the C1 socket contract citation
(`internal/voice/AGENTS.md` Sockets section).

### Phase 3: Group D (03, 07 parallel) after C is REVIEWED

03 gets CP3 plus CP4's class constants. 07 gets CP1, CP5, CP6, CP7.

### Phase 4: Group E (08) after 07 is REVIEWED

08 gets CP8 plus CP3, CP4, the `manager.go:405-418` anchors, and the
fail-open ordering. It also owns the one place that wires `OpeningLines` and
`ClassifyAnswer` into the talk loop, so no other leaf touches that site.

### Phase 5: Group F (09, 10 parallel) after 03, 07, 08 are REVIEWED

09 owns the docs: `docs/workflows/voice-opening.md`, the config reference
rows, the `internal/voice/AGENTS.md` section, and the root `AGENTS.md`
package row only if `internal/voice/opening` is new. Runs `make agents-check`.

10 owns the display surface: one lowercase TUI status element, its Dart
mirror, and the parity test. It writes its own tests (display is out of the
CP9 gate scope; matrix row F13 marks it cross-reference verified).

### Phase 6: Integration Review

All children REVIEWED: run `make build`, then
`go test ./internal/voice/... ./internal/voicechild/... ./internal/config/... ./internal/daemon/...`
in the worktree, then the 01T e2e suite. Verify: absent config produces
byte-identical keys lines and talk-loop behavior; a denied dial renders
nothing; an inbound call with hold 0 answers exactly as today. Then merge to
main per the execution skill and remove the worktree.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document implemented
- [ ] Contracts CP1-CP9 satisfied exactly (names, tags, defaults, ordering)
- [ ] `clipstore.ClipKey` and the store layout are untouched (CP0)
- [ ] Gate tests GREEN; `git diff` shows no gate-test modification (any diff = NEEDS_FIXES)
- [ ] Zero-value behavior is byte-identical: absent config, absent selectors, absent seams
- [ ] A clip is still an audio attribute of a `say`; no second speech path (CP0)
- [ ] Text normalization happens once, in the composer (CP5), so the key matches
- [ ] No store growth path is left unbounded (sweeper wired, not just written)
- [ ] Wiring check: every new exported symbol has a production caller (grep, not by memory)
- [ ] No scope creep, no TODOs, no debug artifacts, no line-number corruption

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language:** Go, toolchain from `go.mod` (GOTOOLCHAIN from go.mod).
- **Naming:** package `opening` for the compose seam; `answer_class.go` keeps
  classification free of imports beyond stdlib.
- **Imports:** stdlib plus packages already in `go.mod`. No new dependency.
- **Error handling:** wrap with `%w`; return early; no ignored errors; every
  `Set*` nil-guards; guard typed-nil interfaces (daemon AGENTS.md rule).
- **Concurrency:** no I/O under a mutex (root C4). The prewarm lane is one
  goroutine per employee, latest request wins, bounded by ctx.
- **Testing:** table-driven. Gate tests are committed in Phase 0 and are
  never edited by an implementation leaf. e2e tests use `//go:build e2e`.
- **Formatting:** gofmt; `make lint-ci` scoped to the leaf diff before reporting.

## Requirement Traceability

| Req | Source (user words, verbatim) | Plan element | Verified by |
|-----|-------------------------------|--------------|-------------|
| R1 | "before a number is dialed, that the server has cached the principal audio for a conversation" | CP7 dial-time dispatch; leaves 05, 06, 07 | e2e: render before dial, store hit at first say |
| R2 | "The audio shouldn't be immutable ... may need to be repeated multiple times, but it may also need to be different" | CP1 classes; CP2 lines/variants; lane pools round-robin | unit: variant pick; unit: text change flips the key |
| R3 | "could be textually defined ... or LLM generated, but in most cases they'll be generated" | CP2 `Lines` vs `Generate`; CP5 compose | unit: Lines wins; e2e: fake LLM compose path |
| R4 | "have the 'pickup' phrase cached so it could just be replayed" | CP1 `persistent` class; CP8 tier 1 | e2e: pickup plays with zero synth |
| R5 | "use the time between the first ring and pickup (eg. default to 3s)" | CP2 `answer_hold_ms`; CP8 | unit: hold bounded; e2e: hold honored, fail-open |
| R6 | "for eg. a known caller if so configured" | CP2 `personalized_greeting` + `known_caller_lines`; CP8 tier 2 | e2e: tier 2 plays when ready, dropped when not |
| R7 | "For this class, it would be a persistent cache" | CP1 `persistent` never swept | unit: sweeper skips persistent |
| R8 | "give the feel of a faster response" | CP6 prewarm lane; CP3 clip-bearing opening say | e2e: first response has zero synthesis |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-unit-tests | COMPLETE | 1 | 9 files, all RED missing-symbol, repo gates green; commit c481e8ce8 |
| 01T-e2e-tests | COMPLETE | 1 | 7-file suite + manifest rows; needed an untagged doc.go so the staged-package build and U1000 load the package while RED; commit c481e8ce8 |
| 01-clip-lifecycle | COMPLETE | 1 | 36 tests PASS incl. pre-existing suites; accepted deviation: protected keyed entries are excluded from the MaxKeyed cap accounting (gate-forced); commit 59a975201 |
| 02-config-and-lanes | COMPLETE | 1 | VoiceOpeningLanes takes *config.Config (gate-pinned, wider than the addendum); resolver is pure, consumers own the enabled gate; commit 3bbf8fbe6 |
| 03-talkloop-opening | COMPLETE | 1 | pickPoolLine reproduces PickLine (which takes []LaneLine); branch sits after the farewell rule; rearmSilence on the branch return; commit 3ddff94ef |
| 04-answer-class | COMPLETE | 1 | Gate had a real compile defect (got used outside its if); the implementer hoisted only the declaration, assertions unchanged and reviewer-verified; commit 00b91d913 |
| 05-compose | COMPLETE | 1 | 5 gate tests PASS; Variants 0 -> 1 defensive clamp (config supplies 3); commit f77173b8d |
| 06-child-render-lane | COMPLETE | 1 | Also needed providers_wiring.go (keysWire decode lives there) and the new docs/workflows/voiceframe.md that the feature-doc gate demands; commit b203cee8a |
| 07-daemon-prewarm-dispatch | COMPLETE | 1 | DialConfig.Prewarm hook (voice cannot call daemon), goroutine fire, always prewarm:<employee>, prewarmNoteReady in routeFrame; composer left unwired -> T7 in leaf 08; commit 70e0bd618 |
| 08-inbound-hold | COMPLETE | 1 | landed with the tree merge (d27851cc0) + leaf-08b tier-2 line (bedab0d49) + the 3500 ms ceiling delta (1235a5ff5); gates green at HEAD |
| 09-surface-docs | COMPLETE | 1 | docs/workflows/voice-opening.md + sidecar link + 16 config rows + AGENTS section; agents-check OK; commit 50c18842d |
| 10-tui-parity | COMPLETE | 1 | element + Dart mirror + literal pins both ways; dart format clean; commit 96b5cd065 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Integration Test Plan

1. `make build` - the full tree builds with golangci-lint clean on the diff.
2. `go test ./internal/voice/... ./internal/voicechild/... ./internal/config/... ./internal/daemon/...` - GREEN.
3. `go test -tags e2e ./e2e/suites/voice_clips/... ./e2e/suites/voice_opening/...` - the 01T suite: prewarm render before a call, store hit at first say, branch line on the expected answer class, live turn on an unexpected class, inbound hold honored and fail-open.
4. Regression: a config with no `voice.opening` and no `voice.inbound` blocks produces a byte-identical keys line and a byte-identical first turn (the flag-off golden test).
5. Store growth: run the sweeper over a fixture store carrying all three classes and confirm persistent entries survive, keyed entries are LRU-bounded, and protected texts are never deleted.
6. `make agents-check` - AGENTS.md size and pointer gate.

## Test Gate

Test leaves: 00T-unit-tests.md, 01T-e2e-tests.md. Dispatched in Phase 0 and
validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec) | Unit tests | E2E tests | Status |
|---|---------------------|--------------------|-----------|-----------|--------|
| F1 | Clip lifecycle classes: default, effective class, persistent never swept | CP1; 01 T1-T3 | TestMetaClassDefault, TestSweepPersistentSurvives, TestSweepProtected | e2e_clip_sweep:1 | VALIDATED |
| F2 | Keyed LRU bound and ephemeral TTL | CP1; 01 T2 | TestSweepKeyedLRU, TestSweepEphemeralTTL | e2e_clip_sweep:2 | VALIDATED |
| F3 | Touch updates mtime on hit | CP1; 06 T4 | TestStoreTouch | n/a (fs-level) | VALIDATED |
| F4 | Config keys: defaults only when enabled, zero = legacy | CP2; 02 T1-T2 | TestVoiceOpeningDefaults, TestVoiceInboundDefaults, TestVoiceClipStoreDefaults | e2e_opening_absent_legacy:1 | VALIDATED |
| F5 | Opening lane resolution ladder | CP2; 02 T3 | TestVoiceLanesOpeningLadder | n/a (resolver) | VALIDATED |
| F6 | Opening say carries clip_id; supervisor denial falls through to the live turn | CP3; 03 T1-T2 | TestTalkLoopOpeningClip, TestTalkLoopOpeningSupervisorDenied | e2e_opening_branch:1 | VALIDATED |
| F7 | Branch replaces the turn for that final; transcript rows stay correct | CP3; 03 T3 | TestTalkLoopOpeningNoTurn, TestTalkLoopOpeningSpokenLine | e2e_opening_transcript:1 | VALIDATED |
| F8 | Answer classification: five classes, uncertain falls back | CP4; 04 T1-T2 | TestClassifyTable | e2e_opening_unknown_class:1 | VALIDATED |
| F9 | Compose: variants cap, line cap, single completion, tools off, normalize once | CP5; 05 T1-T4 | TestComposeVariants, TestComposeMaxChars, TestNormalizeLineStable, TestComposerNoTools | e2e_opening_compose:1 | VALIDATED |
| F10 | Child renders a prewarm frame with no pipeline and answers clip_ready | CP6; 06 T1-T3 | TestPrewarmRenderNoPipeline, TestPrewarmClipReadyEcho | e2e_prewarm_render:1 | VALIDATED |
| F11 | Daemon dispatches after the gates only; denied dial renders nothing | CP7; 07 T1-T3 | TestPrewarmAfterGates, TestPrewarmDeniedDialNoRender, TestPrewarmBudgetZeroNoWait | e2e_prewarm_gates:1 | VALIDATED |
| F12 | Inbound hold: bounded, fail-open, tier 1 always, tier 2 best effort | CP8; 08 T1-T3 | TestInboundHoldBudget, TestInboundHoldFailOpen, TestInboundTierTwoDropped | e2e_inbound_hold:1 | VALIDATED |
| F13 | Docs and TUI parity exist; agents-check passes | 09 T1-T3, 10 T1-T4 | n/a (docs + display; cross-reference verify) | n/a | VALIDATED |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log:

- 2026-12-01 (orchestrator): the manager's hard ceiling on
  `voice.inbound.answer_hold_ms` is 3500 ms, not 1500 ms. The gate's
  "answer error surfaces" case bounded the wait at 2 s with a 5 s budget,
  which forced a ceiling under 2000 ms and would silently disable the ~3 s
  ring window the feature exists for. The gate assertion now bounds at 4 s
  (ceiling + slack) and the intent (a 5 s budget is clamped, never sat out)
  is unchanged.
- 2026-12-01 (orchestrator): tier-2 "line 2" playback is not deliverable
  without a talk-loop seam; folded into leaf 08b (post-greeting line).


## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride the dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Tree-Level Consistency Checklist

- [ ] Every leaf's declared write targets are disjoint inside a concurrency group
- [ ] Every contract value used by two leaves appears identically in both leaf documents
- [ ] Every gate row maps to a leaf task
- [ ] No leaf assumes a mechanism that another leaf does not build

## Open Questions

These are design choices made during authoring, not ratified spec. The user
gates them by review. Each row states the default the leaves assume.

| # | Question | Default assumed | Impact if changed |
|---|----------|-----------------|-------------------|
| Q1 | Should the inbound hold default to 0 (off) or 3000 ms? | 0 = off; opt-in per deployment | Leaf 08 default constant |
| Q2 | Should `personalized_greeting` default off? | off | Leaf 07/08 tier-2 path is inert until set |
| Q3 | Variants per composed opening | 3, clamp 1..5 | Synth cost per call |
| Q4 | Ephemeral TTL | 60 minutes | Sweeper cadence |
| Q5 | May compose read `LastCallSummary` (caller history)? | yes, but never logged | Privacy posture; leaf 05 input |
| Q6 | Does v1 include the prewarm render lane, or render at setup only? | include: R1 says before the dial | Leafs 06/07 scope |
| Q7 | Is the answer-class set (yes/no/who/voicemail) enough? | yes for v1; extend by config later | Leaf 04 table |
| Q8 | Should the branch line also still start a turn (model told "you already said X")? | no; the turn is skipped for that final (CP3) | Leaf 03 behaviour |

## Verified Anchors

Cited so no implementer re-derives them. Re-verify with `search_files` if a
line has moved.

- `internal/voice/clipstore/key.go:51` - ClipKey, FROZEN formula.
- `internal/voice/clipstore/store.go:70,87,150,223` - Has, Get, Put, ListKeys. No eviction exists.
- `internal/voice/AGENTS.md:960-964` - filler synthesis costs 0.7-4.8 s per line.
- `internal/voice/AGENTS.md:982-992` - store layout and the only cache-hit condition.
- `internal/voice/AGENTS.md:993-1005` - single-speech-path rule; clip is an audio attribute of a say.
- `internal/voice/AGENTS.md:1006-1023` - talk loop clip_id gating and the child miss fallback.
- `internal/voice/AGENTS.md:1024-1044` - daemon planner gate (live child, complete identity, voice employee).
- `internal/voice/talkloop.go:100-106` - GreetingLine and FillerLines are config-driven.
- `internal/voice/talkloop.go:1110` - `ClipID: clipID` on the say frame.
- `internal/voice/manager.go:405-418` - inbound answers immediately on call.initiated.
- `internal/voice/telnyx/client.go:127-131` - AnswerCall, inbound legs only.
- `docs/agents/voice-invariants.md:31-34` - one live call per employee; audit-before-dial.
- `internal/llm/warm.go:146` - Warm discards the completion, so compose cannot use it.

## Notes

- Model weights and reference audio stay outside the repo. Config carries
  paths only.
- `internal/voicechild` must not import `internal/daemon`, and the store is
  written only by the child (the daemon path is read-only plus frame sends).
- The reserved prewarm call id never registers in the call registry, never
  takes an employee slot, and never touches effects or audit.
- Sibling trees that own adjacent surface: `docs/plans/20261113-filler-clips-and-context-warm`
  (clip cache + lanes), `docs/plans/20261118-voice-tts-stt-optimizations`
  (prewarm deferral, turn taking). Do not duplicate their contracts.

## Post-Leaf Fix Wave (2026-12-01, orchestrator)

Work discovered during review and execution, landed after the plan leaves.
Commits on branch `plan/voice-opening-prewarm` (merged as `d27851cc0`).

| Item | Commit | Why |
|------|--------|-----|
| Inbound hold ceiling 1500 -> 3500 ms | 1235a5ff5 | A gate assertion bounded a 5 s budget at 2 s, forcing a ceiling below the 3 s ring window the feature exists for. Delta recorded above. |
| Tier-2 line + caller name (leaf 08b) | bedab0d49 | CP8 tier 2 never played (no post-greeting seam) and `{name}` was never substituted. |
| Prewarm lane FIFO merge | d08594a14 | Latest-wins dropped the tier-1 persistent render when tier 2 queued behind it. |
| e2e suite greening + inbound opening fire point | 1f7d093e1 | Six scenarios encoded wrong premises (the legacy filler cache renders clips; the branch say is the second clip-bearing say). One product defect: the inbound opening prewarm fired only on a cold tier 1 (CP7). |
| Opening line reaches next-turn history | ccfe4bc79 | CP3 step 5 was unimplemented: `RecordSpokenLine` writes the call transcript, the next prompt reads the employee session. New `RecordOpeningHistory` seam + `binding.RecordHeardLine`. |
| Pickup affirmations + uncertain-latch fix | a306dff3c | Live verification: "Here." classified uncertain, and an unplaceable first final spent the branch latch (fallback line mid-call, real answer delayed behind a turn). Classify gained here/im here/still here/present/thats me/its me; AnswerUncertain now keeps the latch open (a classified attempt still consumes it). |
| CP9 log + default sweep | d76b7b098 | The branch line logged spoken text (CP9 violation) and a default policy never swept. |
| Issue #208 closed: `voice.dial` RPC + `meept voice dial` CLI | (this wave) | The tree's only dial trigger was the unexported `VoiceWiring.dialForTool` inside an agent turn, so the gate-order e2e modeled the CP7 fire point instead of driving it. New seam-based RPC (`internal/rpc/voice_dial.go`, wired to the shared `VoiceWiring.dialSeam` - one gate-order call site), a CLI surface (`cmd/meept/voice.go`), and `TestOpeningGateOrder` rewritten to drive BOTH the denied and allowed dial through the real RPC + real Dialer + fake carrier. |

Filed issues from this tree: #208 (no externally reachable dial trigger - CLOSED, see the fix-wave row above),
#209 (manifest narrow catch-all), #210 (prewarm keys WARN noise).

Known residual: `internal/voice` flakes under heavy load (3 failures in ~12
runs, never in a `-count=3` batch); correlation is with concurrent builds and,
for one episode, a full disk, not with this tree.

