# Haru local voice leg

**Status**: Implemented
**Date**: 2026-11-29 (plan `docs/plans/20261129-haru-voice-leg/`; spike
`docs/plans/20261128-haru-duplex-spike/`, measurements + findings on the
branch `plan/haru-duplex-spike` under `scripts/haru_spike/`)

The haru leg attaches a local, full-duplex speech model (Haru-4B served
by [speech.cpp](https://github.com/nyosegawa/speech.cpp)) ON TOP of the
existing cascade voice pipeline (speech-to-text + text-to-speech). The
cascade stays authoritative: speech-to-text still turns the caller's
audio into prompts, and the employee's answers still reach the caller as
synthesized speech. Haru adds a natural conversational front end: it
listens to the caller's audio continuously, speaks small social
responses ("phatic" audio: backchannels like "mm-hm" and short deferrals
like "let me think") while the employee's real answer is being produced,
and is ducked — muted and zero-fed — while the answer plays.

This doc is the operator + agent reference. The wire-level contract
lives in `internal/voice/AGENTS.md` (section "Local haru leg"); the
plan tree's `master.md` freezes the contracts (CH1-CH5).

## How it works (one call)

1. The daemon admits the call to the haru leg (see "Admission" below)
   and sends six `haru_*` selectors over the per-call keys line — the
   same C1 keys frame that already carries provider keys. A
   non-admitted call's keys line is byte-identical to the pre-haru
   shape.
2. The voice child sees a non-empty `haru_addr` and attaches a Haru
   duplex session: it dials the engine over loopback websocket, feeds
   every 20 ms mic chunk to Haru asynchronously (the speech-to-text
   path is untouched and never waits on Haru), and starts a duck window
   so Haru's opening audio cannot collide with the call.
3. When the employee's answer plays, the leg ducks Haru (mute model
   audio + zero-feed), plays the answer through the EXISTING output
   lane, emits exactly one `played` frame after the final audio byte
   (the C1 played-edge contract), and resumes Haru.
4. A barge-in (caller talks over the answer) aborts the inject and
   resumes Haru immediately.

Every failure mode — engine pool exhausted, adapter missing, connect
failure, refused codec — degrades THAT call to the plain cascade leg
with a WARN log. A haru-configured employee never loses voice.

## Telemetry kinds

Emitted by the voice child (`internal/voicechild/haru_leg.go`); names
only, never text/paths/card material (C4 discipline). The TUI and the
Flutter GUI render them as lowercase status lines
(`internal/tui/haru_status.go` + `voiceEventLine` in
`ui/flutter_ui/lib/services/voice_service.dart` — string-parity-pinned
both directions).

| Kind | Meaning |
|------|---------|
| `haru_leg_attached` | the session connected; carries call id + loopback addr + duck cap |
| `haru_duck_start` | an inject ducked the window |
| `haru_duck_end` | the window closed and Haru resumed |
| `haru_inject_done` | the answer finished on a natural drain (the played edge) |
| `haru_duck_cap_reengaged` | the duck hit the hard cap; Haru re-engaged (see tuning table) |
| `haru_resume` | resume with the lane that ended the window (reason field) |
| `haru_pool_unavailable` | WARN: no engine lease; the call continues on cascade |

The kinds ride C1 frames to the daemon's per-call
`voice.local.events` ring and surface on every operator feed: the CLI
poller (`meept voice local --live`), the TUI status bar beside the
live voice token (a `/voice` start arms a 500 ms poll chain; a
`haru_leg_attached` row also switches the status token's leg column to
`local haru`), and the Flutter voice page's per-call telemetry feed.
All three render through the same parity-pinned line strings.

## Config reference

All fields live under `voice.haru` in `~/.meept/meept.json5`
(`internal/config/schema.go` `VoiceHaruConfig` / `HaruCardConfig`).
The block is additive and opt-in: an absent or disabled block is
zero-value and the leg never engages — old configs are byte-identical.
The frozen defaults below are applied ONLY when `enabled` is true (at
the config load boundary).

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `enabled` | bool | `false` | master switch; also gates the engine pool mount in `cmd/meept-voice` |
| `binary_path` | string | `"speech"` | speech.cpp binary; resolved on PATH at spawn |
| `model_path` | string | — | GGUF model path; REQUIRED when enabled — the spawn refuses without it |
| `voice_ref` | string | — | clone reference wav (24 kHz mono 16-bit PCM) the session dials with |
| `base_port` | int | `8100` | first engine instance port; chosen to AVOID 8091 (see "Port hygiene") |
| `max_instances` | int | `1` | engine pool cap; each instance holds ~10.2 GB RSS (see "Capacity") |
| `temperature` | float | `0.6` | SERVE-LEVEL flag; REQUIRED (see tuning table) |
| `max_seconds` | int | `600` | per-instance session cap; the instance recycles at the cap (KV cache growth) |
| `max_duck_frames` | int | `130` | HARD cap on consecutive ducked 20 ms frames (see tuning table) |
| `inject_mode` | string | `"speaker_mix"` | `"speaker_mix"` (proven) or `"user_stream"` (research only, see "Limitations") |
| `card.name` | string | — | persona card name (compact JSON to the session start) |
| `card.persona` | string | — | persona card text |
| `card.language` | string | `"en"` | REQUIRED by speech.cpp cards |
| `card.backchannel` | string | — | `low` \| `mid` \| `high` |
| `card.eop_bias` | float | — | end-of-pass bias; `+0.5` recommended (see tuning table) |

Per-employee override: `voice.employee_leg[<employee>].haru` is a
tri-state (`true`/`false`/absent): absent inherits `voice.haru.enabled`,
`true` admits the employee even when the global flag is off, `false`
refuses even when it is on.

Example (values are the spike-frozen numbers):

```json5
{
  voice: {
    haru: {
      enabled: true,
      model_path: "/models/Haru-4B-F16.gguf",   // OUTSIDE the repo — see runbook
      voice_ref: "~/.meept/voice/me.wav",
      temperature: 0.6,
      card: {
        name: "haru",
        persona: "warm, brief radio-host persona",
        language: "en",
        backchannel: "mid",
        eop_bias: 0.5,
      },
    },
  },
}
```

## Tuning table (spike-frozen)

| Knob | Value | Status | Why |
|------|-------|--------|-----|
| `temperature` | `0.6` | **REQUIRED at serve level** | the cold default (~0.15 and below) renders 100% silence; speech.cpp takes sampling flags at serve start only, per-session values are ignored (spike findings, deviation 2) |
| `card.eop_bias` | `+0.5` | recommended | best defer language in the card battery (spike OQ3); also the most topic-drift-prone card — re-check persona fit |
| `max_duck_frames` | `130` | **HARD cap — not a tuning knob** | ducks of >=130 frames (2.6 s) produce repetition loops on resume (spike `02-answers.md` Q-A.2); at the cap the leg re-engages Haru phatically and delivers unmuted |
| phatic ack rate | 40-70% | stochastic, expected | Haru's backchannel between question-end and answer-arrival is probabilistic at sub-second answer latency — it often arrives before Haru can acknowledge; 6/10 coverage in the battery |
| `inject_mode` | `"speaker_mix"` | default, proven | `"user_stream"` makes Haru react to injected audio rather than relay it (react-not-relay); kept for research only, the child WARNs and stays on speaker_mix |
| quantization | F16 | F16 recommended | Q8_0 is faster but DEGRADES speak/not-speak behavior (spike CE) — NOT RECOMMENDED |

Latency context (spike battery, 20 questions): question-end to first
content audio median ~850 ms, p95 ~1.0-1.3 s — well inside the 2.5 s
budget; Haru's own frame loop ran at ~30 ms per 133 ms frame (4.4x
headroom) on the measurement rig.

## Limitations

- **Silence at low temperature.** Serve `temperature <= ~0.15` makes
  Haru silent for whole sessions. Keep `temperature: 0.6`.
- **React-not-relay.** In `"user_stream"` mode Haru reacts to injected
  answers, it never conveys them verbatim. Any design that needs the
  caller to HEAR the answer must use `"speaker_mix"` (the shipped
  default) or the answer text-to-speech path.
- **Duck-length fragility.** Long duck windows (>=130 frames) risk
  repetition loops; the hard cap + re-engage policy bounds this, but
  brain latency past ~2.6 s degrades the experience.
- **Speak/not-speak fragility (spike CE).** Haru occasionally produces
  near-zero output for a whole session, and Q8_0 quantization makes
  this class worse. The front end must tolerate a silent phatic lane —
  the cascade answer path is unaffected.
- **No Haru-audio playback path.** The leg OBSERVES Haru's self-audio
  events but never plays them in this tree (the inject bridge owns the
  output lane); Haru's self-text is telemetry-only (DEBUG).
- **Voice identity unproven (spike Q-D HOLD).** The clone-voice A/B ran
  on a substitute reference clip (the real one was consent-blocked);
  the voice-similarity question is formally open.

## Runbook

### 1. Download the weights — OUTSIDE the repo

The GGUF weights are multi-GB binaries. NEVER put them inside the
meept repo (git bloat, LFS accidents, license unclearness). Keep them
under a models directory, e.g. `~/models/` or `~/.cache/haru-gguf/`:

```sh
# F16 (~9.9 GiB) — recommended
hf download sakasegawa/Haru-4B-GGUF Haru-4B-F16.gguf --local-dir ~/models
# Q8_0 exists but is NOT RECOMMENDED (speak/not-speak degradation)
```

Point `voice.haru.model_path` at the downloaded file. Same rule for
the `voice_ref` clone clip: keep it under `$MEEPT_HOME` (e.g.
`~/.meept/voice/me.wav`), not in the repo.

### 2. Build speech.cpp

Follow the upstream README (cmake, macOS arm64 tested): the binary
must expose `speech serve`. Record the path in
`voice.haru.binary_path` (or leave the default `"speech"` if it is on
PATH). Spike build notes: `scripts/haru_spike/BUILD.md` on the
`plan/haru-duplex-spike` branch.

### 3. Start / stop

The daemon owns the engine lifecycle when `voice.haru.enabled` is
true: `cmd/meept-voice` mounts the pool at boot, instances spawn on
first Acquire (loopback bind only), recycle at `max_seconds`, and stop
with the child's shutdown path. Manual (no-daemon) operation for
debugging:

```sh
# start (loopback only — speech.cpp has no auth/TLS)
speech serve ~/models/Haru-4B-F16.gguf \
  --host 127.0.0.1 --port 8100 \
  --add-voice me=~/.meept/voice/me.wav \
  --max-seconds 600 \
  --temperature 0.6        # REQUIRED — see tuning table

# health
curl -s --max-time 3 http://127.0.0.1:8100/health

# stop: kill the serve process; the pool's next Acquire respawns a
# dead instance lazily (spawn guard refuses into a live port).
```

### 4. Port hygiene: 8100 vs 8091

`base_port` defaults to **8100** for one reason: **8091 is taken**.
`127.0.0.1:8091` is the frozen legacy Rumble STT loopback
(`RumbleLoopbackAddr` in `internal/config/schema.go`; the STT
base-URL derivation dials it when `stt_provider: "rumble"` resolves).
Do NOT move the haru pool onto 8091 — a collision silently breaks the
STT derivation, not the haru leg. If you raise the port for any
reason, pick a range that avoids 8091 and any other declared loopback
service. The engine pool binds only loopback (speech.cpp has no
auth/TLS — never expose it off-host).

### 5. Capacity math (RSS per instance)

Measured on the spike rig (M2 Ultra, 64 GB): one F16 instance sits at
**~10.2 GB RSS** (9.9 GiB of that is the F16 weights themselves; KV
cache growth is capped by `max_seconds`), with flat RSS over a 10-minute
run and ~3.5% CPU at 4.4x real-time headroom.

Planning numbers for a **64 GB host**:

| Residents | RSS | Verdict |
|-----------|-----|---------|
| meept daemon + voice child + misc | ~2-3 GB | baseline |
| 1 haru instance | ~10.2 GB | comfortable (the default `max_instances: 1`) |
| 3-4 instances | ~31-41 GB | the MAXIMUM on 64 GB alongside the daemon — and only with the LLM residents counted first |
| daemon + local llama-server(s) + 4 instances | — | NOT safe: count each model server's RSS before raising `max_instances` |

Rule of thumb from the spike: keep >=40 GB free before starting one
instance; every additional instance costs another ~10.2 GB. Raising
`max_instances` is a host-capacity decision, not a config whim.
Q8_0 halves the weights (~5 GB RSS) but is NOT RECOMMENDED for
quality reasons (see tuning table) — do not size capacity on it.

### 6. Consent and secrets posture

- The engine binds loopback only; it has no auth or TLS.
- The clone reference wav is biometric-adjacent material: keep it in
  `$MEEPT_HOME`, never in the repo, never in logs (the keys line
  carries its PATH once, redacted in display; the daemon never logs
  the card blob at INFO).
- Telemetry is names-only (C4): the loopback addr is the one permitted
  surface on any log line.

## TUI / GUI status surface

- TUI: `internal/tui/haru_status.go` — lowercase status lines per
  kind, HH:MM:SS stamp, unknown-kind fallback; `HaruStatusToken` pins
  the eventual `voice:` status-bar shape for a haru call. The two
  payload kinds (`haru_said`, `stt_deaf` — wave2 fix W2-A-5) render the
  CLI's exact lines (`[haru] said:` / `STT UNAVAILABLE (deaf call):`)
  and arm the TUI status path like the seven engine kinds
  (`models.isHaruVoiceEventKind`).
- Flutter GUI: `voiceEventLine` cases in
  `ui/flutter_ui/lib/services/voice_service.dart` — byte-identical
  strings, pinned by tests in both directions
  (`internal/tui/haru_status_test.go` greps the Dart source; the Dart
  test pins the rendered lines).
- Deviation note (documented per the parity rule): the seven kinds
  ride the CHILD process log today; the daemon's
  `voice.local.events` ring does not append them yet, so the live
  feeds show them once they cross a ring row. The render layer +
  parity pins landed first (the quota_status.go posture) so the wire
  flip is a one-line daemon append, not a UI project. bubblezone is
  not wired in this bubbletea-v2 tree; the element follows the
  established plain-string status token shape (see
  `internal/tui/haru_status.go` header for the full deviation note).

## Spike citations

Primary evidence, all on branch `plan/haru-duplex-spike` under
`scripts/haru_spike/` (plan docs:
`docs/plans/20261128-haru-duplex-spike/`):

- `measures-00.md` — frame-loop budget (Q-E): F16 p50 30.2 ms vs
  133 ms, RSS ~10.2 GB flat, Q8_0 comparison, capacity constraints.
- `02-answers.md` — duck/inject semantics (Q-A: duck = mute +
  ZERO-feed; >=130-frame repetition), echo/mis-attribution (Q-B:
  rare, never verbatim, 0 in speaker_mix), react-not-relay.
- `findings.md` — per-question verdicts, the 20-question latency
  battery (Q-C: median ~850 ms both arms, p95 1006-1304 ms), phatic
  ack 40-70% stochastic, temperature serve-level constraint, HOLD
  rationale (Q-D voice identity consent-blocked), risks list.
- `run_server.sh`, `BUILD.md` — the exact serve invocation this
  runbook section 3 mirrors.
- Implementation plan: `docs/plans/20261129-haru-voice-leg/master.md`
  (contracts CH1 config, CH3 adapter, CH4 pool, CH5 leg semantics).
