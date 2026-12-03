# voice opening: prewarmed first lines

Status: as-built for plan `docs/plans/20261130-voice-opening-prewarm/`
(leaves 01-08, 08b). Config keys: `internal/config/schema.go`. Code:
`internal/voice/talkloop.go`, `internal/voice/opening/`,
`internal/daemon/voice_prewarm.go`, `internal/daemon/voice_answer_hold.go`,
`internal/voicechild/clips.go`.

## what this does

The first thing a caller hears is usually synthesized live after the agent
decides what to say. Live synthesis costs 0.7-4.8 s per line. This feature
renders the opening lines to the clip store before the call and plays them
from disk on the first turn.

Three properties hold:

- the opening is a cached `say`, not a second speech path. Text still rides
  the `say` frame and stays the transcript source.
- the clip key is untouched. Class, call id, and employee id are never key
  components, so the same text is the same clip regardless of why it was
  rendered.
- absent config is byte-identical to the pre-feature daemon. Nothing below
  happens until `voice.opening.enabled` is true.

The opening lane speaks on the FIRST final of a call only. It sends one
scripted line and starts no turn, so the caller never hears a reply on top of
it. Every later final runs a normal turn with the usual history.

## clip classes

Every stored clip carries a lifecycle class in its `.json` sidecar. A clip
written before this feature has no class and resolves to `keyed`.

| class | what it is for | eviction |
|-------|----------------|----------|
| `persistent` | employee identity and the inbound pickup line (`voice.greeting`) | never swept |
| `keyed` | personalized repeats such as `hey {name}` | LRU, bounded by `voice.clip_store.max_keyed` |
| `ephemeral` | one-call or campaign openings | TTL, bounded by `voice.clip_store.ephemeral_ttl_min` |

Notes:

- rendered opening clips default to `ephemeral` (`voice.opening.class`).
- a cache hit refreshes the clip's file mtime, so the LRU reads a real
  last-used time. The sidecar is not rewritten.
- the sweeper runs in the voice child, once per prewarm render pass over
  the child-owned store, but at most once per 10-minute window per child
  process (a per-process atomic claim; racing passes skip; the claim
  arms only after a COMPLETED sweep - a failed or cancelled pass releases
  the slot for immediate retry, and the sweep runs on its own 30 s
  timeout, immune to the render pass's cancellation). It reports
  counts only.
- a class never enters the clip key. Re-rendering the same text under a
  different class is a store hit, not a second clip.

## config: voice.opening

Defaults below materialize only when `voice.opening.enabled` is true. A
disabled or absent block stays zero-value.

| key | type | default | effect |
|-----|------|---------|--------|
| `enabled` | bool | `false` | opt-in switch for the whole opening lane |
| `lines` | []string | none | hand-authored, class-agnostic pool; fills the fallback bucket used when a class has no pool |
| `branches` | map[string][]string | none | class -> lines, for the classes `yes`, `no`, `who_is_this`, `voicemail` |
| `generate` | bool | `false` | compose opening text with the LLM when `lines` and `branches` are both empty |
| `variants` | int | `3` | how many compose variants to keep per class; clamped to 1-5 |
| `budget_ms` | int | `0` | compose + render budget; `0` fires and never waits |
| `class` | string | `ephemeral` | store class for rendered opening clips: `ephemeral`, `keyed`, or `persistent` |
| `persona` | string | none | compose persona override; never logged |
| `goal` | string | none | compose call objective, for example the purpose of the call |

Pool resolution, per answer class:

```
voice.opening.branches[class] > employee_leg[].opening_lines > voice.opening.lines
```

The last pool is held under the empty-class bucket and is the class-agnostic
fallback. A classifier that returns no class runs the live turn; the fallback
bucket is not consulted for it, because "no class" and "fallback pool" are
different meanings.

## config: voice.inbound

| key | type | default | effect |
|-----|------|---------|--------|
| `answer_hold_ms` | int | `0` | hold the answer this long at most while the pickup clip becomes ready; `0` answers immediately |
| `personalized_greeting` | bool | `false` | enable the tier-2 known-caller line |
| `known_caller_lines` | []string | none | templates carrying a `{name}` slot; templates without `{name}` are ignored |

`answer_hold_ms` is clamped by the manager to a hard ceiling of 3500 ms. A
larger configured value is never sat out: the wait is the smaller of the
configured value and the ceiling.

## config: voice.clip_store

| key | type | default | effect |
|-----|------|---------|--------|
| `max_keyed` | int | `0` | LRU cap on `keyed` clips; a negative value clamps to 0 |
| `ephemeral_ttl_min` | int | `0` | TTL in minutes for `ephemeral` clips; a negative value clamps to 0 |

There is no `enabled` key by design, and the sweep is never off: every
prewarm render pass runs the sweep unless one ran within the last 10
minutes (per child process). These two values are only the policy the
pass passes to the store. A value left at 0 takes the store default: 500
keyed clips, or 60 minutes of TTL. A negative value clamps to 0 at load,
which is the same default - there is no way to express "keep nothing"
(0 is the sentinel, not a zero cap; bughunt 2026-11-30 MED-2 confirmed
this is a documented sentinel, and the sweeper's 0-resolution is the
single seam that would change if a true zero cap is ever shipped).

## per-employee switches

| key | type | default | effect |
|-----|------|---------|--------|
| `employee_leg[].opening_lines` | []string | none | this employee's opening pool for every class it does not override |
| `employee_leg[].opening` | bool or absent | absent | tri-state: `true` or `false` overrides the global switch for this employee, absent inherits it |

A row value of `false` is a hard per-employee off, even when the global
switch is on.

## the answer-class branch pool

The `no` classifier matches a bare-word negation anywhere in the
utterance (`answer_class.go`), so "no, the router is down since Tuesday"
classifies `AnswerNo`: the branch speaks one canned line and starts no
turn. This is the contracted v1 scope. Mitigation rule: the `no` pool
must be written as a RECOVERY line ("sorry - let me get you to someone
who can help"), never as content - the caller's actual words are already
in the transcript/history and the next final runs a normal turn, but a
content-answering `no` line would talk over an unheard incident report.

## the greeting and the child's echo window (issue #215)

The child's echo window records every say frame's text and drops mic
finals that fuzzy-match it (the self-answer guard). A greeting that
contains the affirmative vocabulary - the previous shipped default
"Hello, I'm here. What can I do for you?" - made the guard drop the
caller's "Yeah, I'm here." (provenance ratio 0.625 >= the 0.6 floor),
so the branch never saw its most common input. Two-layer fix:

1. the shipped default is collision-free
   (`config.DefaultVoiceGreeting`: "Hello, this line is live. How can
   I help?"), pinned by `internal/config/voice_greeting_215_test.go`;
2. when the lane is armed the daemon's keys line carries the additive
   `opening_armed` selector (emit gate = the exact branch gate:
   enabled AND non-empty pools). The child then rescues a SHORT final
   (<= 2 provenance tokens) whose echo match is supported only by the
   greeting itself: it dispatches instead of dropping. The greeting
   entry stays in the window - its own verbatim echo and every
   non-greeting match still drop, so the self-answer posture holds.
   Lane off = today's bytes exactly (the absent-invariant keys pin:
   `internal/daemon/voice_keys_opening_215_test.go`; rescue pins:
   `internal/voicechild/pipeline_greeting_echo_215_test.go`).

## the reserved prewarm call id

Prewarm renders happen before a call exists, so they cannot use a real call
id. The reserved prefix is `prewarm:` and the call id used for a prewarm pass
is:

```
prewarm:<employee-id>
```

The constant lives in `internal/voiceframe/prewarm.go` as
`PrewarmCallIDPrefix` and is re-exported as `voice.PrewarmCallIDPrefix` for
daemon callers. The voice child uses the `voiceframe` constant directly.

A `clip_render` frame whose call id carries the prefix renders into the store
with no audio pipeline attached, then answers `clip_ready` for each clip. The
daemon treats a missing `clip_ready` as "not ready" and never waits on it, so
an older child degrades silently to live synthesis.

Prewarm produces files only. It is not a second speech path and it never
speaks.

### one render per clip key (cross-render single-flight)

The child renders each clip key AT MOST ONCE, no matter which render path
claims it first (bughunt 2026-12-02 CI: a warm call's live pipeline render
and the next call's prewarm pass overlapped on the same key and the same
text was synthesized twice). `internal/voicechild` keeps a keyed
single-flight map on the Child shared by BOTH render paths — the live
pipeline's `renderClip` and the prewarm lane's `renderPrewarmClipFlighted`:
the first claimant owns the render and releases the flight on every exit; a
later claimant waits (ctx-cancellable), then re-checks the store — a landed
Put answers the hit (touch + `clip_ready ok:true`, zero synth); a failed or
cancelled owner releases the waiter to render the key itself. The
haru-leg/opening capacity math (one render per clip) depends on this. Pinned
by `internal/voicechild/prewarm_singleflight_pin_test.go`.

## the outbound dial fire point (`voice.dial`, issue #208)

CP7's dial-time fire point is reached from two external surfaces, both wired
to the daemon's single dial seam (`VoiceWiring.dialSeam`, the same closure the
`voice_call` agent tool uses):

- RPC `voice.dial` — req `{employee_id, target, request_id?}` ->
  `{call_control_id}` (`internal/rpc/voice_dial.go`).
- CLI `meept voice dial --employee ID --to E164 [--request-id X]`
  (`cmd/meept/voice.go`), a thin caller of that method.

The prewarm dispatch fires only after every outbound gate admitted the dial
(allowlist + daily cap -> audit row -> effects reservation -> registry), so a
denied dial renders nothing; the e2e suite's `TestOpeningGateOrder` drives
BOTH cases through the real RPC against a fake carrier and asserts the
zero-frame / post-gate-frame pair on the bound text socket. The lane is
fire-and-forget and runs detached from the requesting RPC's context: the
render warms the call, not the request (the request ctx dies the moment the
dial returns).

## inbound opening: two tiers

Inbound calls can use the ring window to get the pickup line ready.

Tier 1 is the existing `voice.greeting` line, rendered with class
`persistent`. There is no separate pickup key. It is served from the store
when present and is never gated on an LLM call.

Tier 2 is the personalized line: `voice.inbound.known_caller_lines` with the
caller name substituted into `{name}`, rendered with class `keyed`, and
spoken as the line right after the greeting. It is best effort and bounded:

- it is fired only when `personalized_greeting` is true and at least one
  template carries `{name}`;
- the caller name resolves on its own goroutine with a 2 s budget, so the
  answer never waits on the contact store;
- the line is spoken only when its clip is already in the store at setup
  time; a miss is dropped silently, with no retry and no hold extension;
- no resolved name means tier 2 is skipped entirely.

## the bounded inbound hold

Before answering, the manager may wait for the tier-1 pickup clip. The wait
is fail-open, and the order below is the contract:

1. `answer_hold_ms` is 0, or the call has no greeting line, or the TTS
   identity is incomplete: answer now, log `reason=off`.
2. the pickup clip is already in the store: answer now, log `reason=ready`,
   and still fire tier 2.
3. the pickup clip is missing: fire the tier-1 render, hold for the budget,
   log `reason=budget`.
4. no `StreamURL`: the existing refusal path is unchanged and runs before the
   hold is ever consulted.
5. the budget expires, the call hangs up mid-hold, or any error occurs:
   answer now, or skip the answer for a dead leg.

The hold is capped at 3500 ms by the manager regardless of the configured
value. A hook fault can never strand a caller. The budget itself is
reload-live (bughunt 2026-11-30 MED-4): the manager's construction value
is only the safety ceiling, and the hook reads `answer_hold_ms` from the
live `[voice]` snapshot at hold-arm time, so a `daemon.reloaded` change
applies to the NEXT inbound call without a restart.

## status surface

`voice.local.status` carries the opening cache counts as
`opening_cached` / `opening_total` (bughunt 2026-11-30 P1-2): every
daemon prewarm pass bumps them with its store hits (cached) and its
total needed clips after dedup (total). Zero until the first pass runs;
the TUI/flutter opening element reads them from the daemon snapshot
instead of rendering a permanent 0/0.

## telemetry

Log lines only. No new event-ring kinds. Names and counts, never clip text,
never paths, never key material.

```
INFO voice opening compose employee=<id> variants=<n> ms=<n>
INFO voice opening render employee=<id> hits=<n> misses=<n> ms=<n>
INFO voice clipstore sweep scanned=<n> keyed=<n> ephemeral=<n> protected=<n>
INFO voice inbound hold ms=<n> reason=off|ready|budget
INFO voice opening branch ccid=<id> class=<class> chars=<n> lane=opening clip=true
```

`voice opening compose` is daemon-side, once per compose call. `voice opening
render` is emitted by the daemon after a prewarm pass and again by the child
after it renders, so a single pass can produce both lines. The sweep line is
child-side and appears only when a sweep pass ran. Downgrades are `WARN` lines
with an `err` field and never fail a call.

The branch record carries names and counts only (`chars=` is the spoken
line's character count, CP9). The spoken text itself never reaches a log.

The child persists these lines to `$MEEPT_HOME/voice/child.log`.

## what to tune first

| symptom | knob | guidance |
|---------|------|----------|
| first line still synthesizes on outbound calls | `voice.opening.budget_ms` | raise it above the measured render time, or leave 0 and accept fire-and-forget ordering |
| caller hears dead air before the pickup | `voice.inbound.answer_hold_ms` | 3000 is a common ring-window value; the ceiling is 3500 |
| opening feels repetitive across calls | `voice.opening.variants` | raise toward 5, then re-render |
| store keeps growing | `voice.clip_store.max_keyed` and `ephemeral_ttl_min` | set both; a zero leaves its own class unbounded within a sweep pass |
| openings keep regenerating | `voice.opening.lines` or `voice.opening.branches` | authored lines skip compose entirely, and a stable text is a stable key |
| one employee should stay silent on openings | `employee_leg[].opening` | set `false` on that row |

## failure modes

- a compose failure falls through to whatever authored lines exist, then to
  the live turn.
- a supervisor denial of the opening line runs the live turn.
- a store miss on the opening line still sends the same `say`; the child
  synthesizes it live with no extra code.
- an old child ignores the new keys-line selectors and never sends
  `clip_ready`, so nothing is cached and everything is synthesized live.
