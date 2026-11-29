# 02 — Answers: Q-A (duck/inject bridge) and Q-B (echo/mis-attribution)

All sessions run live against a local speech.cpp Haru-4B-F16 server
(loopback :8091, started/stopped via `run_server.sh`, one session at a time)
on 2026-11-29 01:06–02:03 UTC-7. Brain: `http://127.0.0.1:8080`
(LFM2.5-8B-A1B, real `get_time` tool round-trips). TTS: `http://socrates:8001`
Contract CD (`vc_ce7d47c6`, first chunk 410 ms measured offline before the
battery). No physical mic on this host: user audio = WAV fixtures
(`speech-16k.wav` 6 s, `speech-16k-60s.wav` looped, `silence-16k.wav`);
`user_partial` lines carry `stt:"rumble"` only as the scripted-trigger label —
per the standing ruling, 10.9.8.72/socrates:8000 (STT) was NOT probed.
Headless playback: `--no-speaker` + a `SilentWavSink` writes the played/mixed
audio to the named `-haru-only.wav` files (Haru audio only; injected TTS in
mode B goes to the same sink, so `02-sm-1b` contains it).

Trace convention: each file may hold >1 run (trace filename reused after a
rig fix); every analysis below uses only the LAST segment (after the last
`session_start`). Earlier segments are kept as an audit trail. Traces
`20261129T013200Z-02-us-2.jsonl` (9 lines, Haru-silent) and
`20261129T040000Z-02-us-2b.jsonl` (pre-`state.speaker` fix, no wav) are
superseded by re-runs; `20261129T014500Z-02-probe-muteonly.jsonl` is an
8 s smoke probe (no inject — thrown away from the tables).

## Answer table

| # | Question | Verdict | Evidence (trace + wav) | Why |
|---|----------|---------|------------------------|-----|
| Q-A.1 | Can the bridge observe/pin between the streams (CA text + audio + scripted triggers)? | **works** | all `02-*.jsonl`; canonical: `20261129T042500Z-02-oq2-both-1b.jsonl` + `02-oq2-both-1b-haru-only.wav` | 33 recorded sessions; `duck`/`inject`/`brain_start`/`brain_done`/`content_first` appear in causal order (`brain_start → brain_done → content_first → inject → duck×2`) in every measured run; text cadence matches leaf-01 (~7.5 ev/s, ~7-8 blank/40 s). |
| Q-A.2 | Does Haru resume cleanly after a duck (mute+zero-feed, 70–595 frames)? | **works-with-caveats** | `02-duck-1/2/3.jsonl` (+`02-duck-1b` wav), `02-oq2-both-1b`, `02-us-2/3/4`, `02-nc-1`, `02-adv-1/1b` | Speech always resumes after un-duck (0 hard silences in 13 injected `both` runs) BUT quality degrades with duck length: ≤90-frame ducks resume cleanly; 130–180-frame ducks produce mild repetition loops (`duck-1b`: "we're going to be we're going to we're going have fun… We're going to have fun here and and…"; `duck-3`: "She's been doing. She's had… with a certain man… with a certain man"); the 595-frame stuck-duck run (pre-fix bug, kept as evidence) ended in content-free loop-speech. Never recovered the injected FACT, though — see Q-B. |
| Q-A.3i | Mode `user_stream`: is injection into Haru's user-side frames usable? | **works-with-caveats** | `02-us-2/3/4.jsonl`, `02-nc-1.jsonl`, `02-adv-1b` (wav) | Audio demonstrably reaches Haru as user-side speech: `us-2` reacted to the year inside the answer ("Wow, twenty twenty six… this is your sixth year") ~3 s after the inject; `nc-1b` reacted to the voice change ("Meept, I hear that you are not the same voice as I am"); `adv-1b` reacted to overlap ("Can you hear me? … Meept just does this thing where he sort of disappears"). Caveat: reaction ≠ comprehension — Haru never relayed the actual fact (time/day/president) in any of 29 mode-A sessions. |
| Q-A.3ii | Mode `speaker_mix`: does side-channel playback while ducked work as the control? | **works** | `02-sm-1/2/3.jsonl` (+`02-sm-1b` wav) | Duck closed deterministically (39/32/31-frame un-duck lines, injection-complete reason), Haru never echoed the injected content (0/4 sessions), and resumed its own monologue — exactly the control behavior Q-B needs. Caveat: Haru heard NOTHING of the answer (by design), and in `sm-1b`'s segment Haru produced no text at all (silent-session variant, 9-line trace). |
| Q-B | Does Haru echo injected TTS back as if the user said it? | **rare, not verbatim, in mode A only** | echo: `20261129T015000Z-02-us-2.jsonl`; controls: all `02-sm-*` | Method: scripted grep of `haru_text` in `[inject.t, inject.t+10s]` across 33 sessions for injected-content terms (time/Sunday/November/president/"twenty twenty six"/…). Mode A: 1/29 sessions echoed a fragment (the year "twenty twenty six", 27-char window — see quote below); 0/29 echoed the answer's fact payload (time-of-day, day, president never re-spoken). Mode B: 0/4 (echo impossible — Haru never hears it). STT-heard ≠ Haru-echoed: mode-A injected audio also rides the user stream Haru hears directly; there is no separate STT leg in this rig (synthetic partials only), so attribution is judged from `haru_text` + reaction, not STT text. Worst recording: `02-us-2` (quote below). |

### Q-B worst recording, verbatim (20261129T015000Z-02-us-2.jsonl)

Injected answer (brain, 51 chars, 265 ms): *"…right now it's Sunday, November
29th, 2026."* Haru's next words after the inject line:

```
{"t": 12706, "kind": "haru_text", "text": "Wow"}
{"t": 13209, "kind": "haru_text", "text": " twenty"}
{"t": 13239, "kind": "haru_text", "text": " twenty"}
{"t": 13343, "kind": "haru_text", "text": " six"}
{"t": 13460, "kind": "haru_text", "text": "  Wow  this is incredible"}
{"t": 14485, "kind": "haru_text", "text": "  So this is your  sixth year"}
```

Near-verbatim fragment echo of the injected year ("twenty twenty six"), picked
up as if heard in the room, then re-interpreted ("your sixth year") — the
mis-attribution signature. No user-attribution ("you said X") occurred in any
session.

## Notes (one-line OQ answers)

- **OQ2** (does zero-feed alone silence Haru?): **No.** `feed_only` ×3
  (`02-oq2-fo-1/2/3.jsonl`, 39–40 frames zero-fed, Haru audio un-muted): 1/3
  kept talking straight through (`fo-1`, 138 non-blank text events post-inject),
  2/3 went silent — but the silence is Haru's own speak/not-speak decision
  collapsing under silence input (CE-degraded), not a duck mechanism: the
  `both` runs with the SAME zero-feed plus mute resumed speech in 13/13
  post-un-duck windows. Zero-feed alone is not a reliable silencer; mute is
  what protects the listener.
- **OQ3** (phatic card eop_bias/backchannel sweep): shipped card =
  `phatic_card.json` (backchannel high, eop_bias 0.0). Sweep
  (`02-oq3-eop1/2/3.jsonl`, eop_bias 0.0/-0.5/+0.5): 0.0 gave clean
  defer-language ("the guy with the facts, the guy who knows all the facts");
  -0.5 truncated Haru to near-silence pre-inject (47-char window); +0.5 gave
  the best explicit defer ("Now Meept's gonna start jumping in with some facts
  and figures… I don't know when that was. I have no idea.") but also the most
  drift. Card accepted flat by the live server (no `options` nesting). Kept
  0.0 for the battery: stable, stays phatic, no degenerate echo.
- **OQ4** (does live user audio barge into Haru mid-utterance?): **Yes,
  with the fixture path.** `02-oq4-3.jsonl` + `02-oq4-3b` wav (looped speech
  fixture, `--barge-in --duck-mode mute_only`): injection aborted 218 ms after
  staging began (`{"kind":"duck","frames":0,"reason":"barge-in aborts
  injection"}` at t=10152), Haru kept streaming uninterrupted. Two
  preconditions discovered: (1) the default zero-feed duck feeds silence, so
  the RMS path can only trip in `mute_only` mode (comment left in code);
  (2) the 6 s fixture must be looped or the inject must fire within the first
  45 frames, else the "user" is silence (that is what happened in `oq4-1` and
  `oq4-2` — recorded, superseded by `oq4-3`). RMS threshold 500 int16 left as
  the fixture-calibrated placeholder; real-mic re-calibration still owed to
  leaf-03.

## Measured hop latencies (for leaf-03 context; full numbers in traces)

From the six wav-backed `*1b` sessions: brain round-trip 249–485 ms
(get_time tool round-trip incl.), `content_first` 624–940 ms after
`brain_start` (first TTS chunk staged), TTS stream end 4.1–6.4 s after
`brain_start` (51–79 char answers at 24 kHz). Mode A adds one frame of drain
latency (first staged → first drained ≤133 ms) by construction.

## Honest limitations

- Playback and wavs are capture-queues, not DAC output (`drain_to_wav`
  limitation inherited from the prep notes); loudness/duck-gap listening
  checks are the orchestrator's in-session item.
- `duck` frames counts mix muted+zeroed (`frames` = sum; split in `reason`).
- The `speaker_mix` un-duck fires at TTS stream end, not at audio finish —
  the duck window can close ~100 ms before the last audio is queued.
- Session `sm-1b`'s Haru was text-silent (known CE silent-variant);
  `02-sm-1` carries the mode-B text evidence.
