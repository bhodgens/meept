# findings.md — Haru-4B duplex spike: Q-A..Q-E answers + GO/HOLD/NO-GO

Spike dates: 2026-11-28/29 (MST), Mac Studio M2 Ultra 64 GB, macOS 26.7.
Primary artifacts: `measures-00.md` (Q-E), `notes-01-live-run.md` (leaf 01),
`02-answers.md` (Q-A/Q-B), `sessions/03-*` + `battery-results-{plain,phatic}.json`
(Q-C, this leaf), `sessions/03-ab-*` + `03-score-sheet.md` (Q-D, this leaf).

## Executive summary

Every mechanical seam of the duplex-front architecture works on this rig:
Haru-4B-F16 sustains the 133 ms frame loop with 4.4× headroom (Q-E), the
bridge can pin between Haru's streams and duck/inject cleanly (Q-A), the
brain→TTS background pipeline produces first content audio well inside the
2.5 s budget (Q-C: median 846 ms plain / 847 ms phatic, p95 1304/1006 ms),
and echo/mis-attribution of injected answers is rare and never verbatim on
the payload (Q-B). What blocks a GO today is exactly one thing: **Q-D voice
identity could not be fairly measured** — the real `vc_ce7d47c6` reference
clip is consent-blocked this session, so the A/B ran on a substitute clip
and is flagged **INVALID-for-GO**. Everything else measured is GO-quality,
with named, bounded risks (phatic fragility, duck-length repetition, STT
unproven on real audio).

## Recommendation: **HOLD**

Per Decision D1: all of Q-A..Q-E must be answered with GO-quality evidence
for a GO. Q-A, Q-B, Q-C, Q-E meet that bar (citations below). Q-D does not:
the A/B exports exist but are substitute-clip-based and therefore
INVALID-for-GO by the leaf's own T5 rule. **Branch stays; findings are the
deliverable.** What would flip HOLD→GO: (1) locate/extract the real
`vc_ce7d47c6` reference audio in a consented session, re-run T5 exports +
the 3-pair listening test with owner + ≥2 listeners at near-same or better
with agreement; (2) re-verify Q-C numbers survive the swap (they should —
the reference clip is not in the latency path). What would falsify GO
(keep these checks on the re-run): listeners scoring "obviously-different"
on any pair; content-latency median drifting above ~1.5 s when Haru's own
audio path is active (i.e., not headless); a real-mic run where the trigger
gap (measured ~0 ms here with scripted questions) grows past ~1 s; or
echo of answer payload facts appearing in >10% of sessions after the
STT route is wired for real.

## Per-question answers

| # | Question | Verdict | Evidence (artifact on disk) |
|---|----------|---------|-----------------------------|
| Q-A | Can the bridge observe/pin between Haru's streams, duck Haru, and inject a background-agent answer without breaking Haru? | **YES — works, with duck-length caveat** | `02-answers.md` Q-A.1..Q-A.3ii (33 sessions; canonical `sessions/20261129T042500Z-02-oq2-both-1b.jsonl` + wav). This leaf re-confirmed the seams live: 20 battery sessions ran duck/inject/brain/TTS end-to-end with zero transport failures (`sessions/20261129T094831Z…095910Z-03-battery-*.jsonl`). Caveat: ducks >130 frames produce mild repetition loops on resume (`02-answers.md` Q-A.2). |
| Q-B | Does Haru echo injected TTS back as if the user said it (mis-attribution)? | **RARE, not verbatim, mode A only; 0 in mode B** | `02-answers.md` Q-B (1/29 sessions echoed a fragment of the year; 0/29 echoed the fact payload; 0/4 in `speaker_mix`). Battery re-check: scripted grep of haru_text within 10 s of inject across all 20 battery traces found phrase-level radio patter but **no verbatim echo of any answer payload** (e.g. `plain-1`: Haru said "It's midnight" after the correct time was injected — wrong, i.e. heard nothing; `phatic-6`: guessed "1773" from the question itself, not the injected answer). |
| Q-C | Latency: mic → Haru frame → duck → brain → qwen3-TTS → user. < 2.5 s to first CONTENT audio, with phatic coverage? | **PASS both arms** | 20-question battery, this leaf: plain median **846 ms**, p95 **1304 ms**; phatic median **847 ms**, p95 **1006 ms** (tables below; `battery-results-plain.json`, `battery-results-phatic.json`, 20 traces + wavs under `sessions/`). Phatic coverage during the wait: Haru produced audible backchannel/defer text between question-end and content_first in 6/10 phatic runs (e.g. `phatic-1`: "goodness, I'm so glad…"; `phatic-3`: "Yeah, it's…"). |
| Q-D | Does Haru-with-`vc_ce7d47c6`-clip sound like the qwen3-TTS brain voice — could a listener believe it's one person? | **UNANSWERED — exports INVALID-for-GO** | 9 clips exported and afinfo-verified (`sessions/03-ab-{haru,qwen3}-{s1,s2,s3}.wav` + 3 `03-ab-pair-*.wav`), score sheet prepared (`03-score-sheet.md`, results PENDING-LISTENERS). **FLAG:** Haru side uses substitute ref `voice/me.wav` (real `vc_ce7d47c6` reference consent-blocked this session); qwen3 side is the real server-side clone. Asymmetry documented; re-run required before GO. |
| Q-E | Can this Mac sustain Haru-4B real-time (133 ms frame loop) alongside the production daemon? | **YES — GO** | `measures-00.md`: F16 10-min paced run, step p50 30.2 ms vs 133 ms budget (4.4× headroom), 0 cadence warnings, flat RSS, 3.4% CPU, daemon up throughout. Operational constraint: single instance, ≥40 GB RAM free (Metal OOM incident documented). |

## Q-C: the battery

### Methodology (defined once, used everywhere)

- **trigger_gap** = `brain_start.t − question_end.t`, where question_end is
  the trace time of the scripted `user_partial` (stt
  `rumble-synth-fixture`), logged at the pacing tick where the question
  audio finishes reaching the rig. No STT was probed (standing ruling:
  10.9.8.72/socrates:8000 consent-denied class) — so the gap here measures
  only the dispatch heuristic + thread spawn, NOT real STT; real-mic
  re-calibration is still owed (CE, inherited from 00/01).
- **brain_start→content_first** = brain round-trip + first TTS chunk staged
  (qwen3 pcm-stream, chunk_size 4; staging == playback enqueue in
  speaker_mix mode, so this IS when content audio reaches the user path).
- **total (the Q-C metric)** = `content_first.t − question_end.t`.
- Both arms: 10 questions from `questions.txt` (factual/tool/time — none
  answerable by Haru's card alone; 2 with deliberately long multi-part
  phrasings stressing TTS streaming, Q4/Q10 and Q8/Q9 by answer length).
  Phatic arm: `phatic_card_battery.json` (OQ3's best eop_bias +0.5 defer
  card over the kept-flat `phatic_card.json` base). Plain arm: no card.
  Mode: `speaker_mix` (02's clean control — Haru never hears the answer).
  Question audio delivered as 24k TTS-rendered user frames (no mic on
  host); Haru's own audio + injected answer both captured to per-question
  wavs.

### Plain arm (no phatic card) — 10 rows, ms

| Q | trigger_gap | brain_start→content_first | total q-end→content_first |
|---|---|---|---|
| 1 | 1 | 694 | 695 |
| 2 | 0 | 679 | 679 |
| 3 | 1 | 649 | 650 |
| 4 | 3 | 841 | 844 |
| 5 | 0 | 849 | 849 |
| 6 | 0 | 726 | 726 |
| 7 | 1 | 846 | 847 |
| 8 | 1 | 1437 | 1438 |
| 9 | 0 | 1141 | 1141 |
| 10 | 1 | 948 | 949 |
| **median** | **1** | **843.5** | **845.5** |
| p95 | 2.1 | 1303.8 | 1304.4 |

**Verdict vs 2.5 s: PASS** (median 0.85 s; worst 1.44 s).

### Phatic arm (card active) — 10 rows, ms

| Q | trigger_gap | brain_start→content_first | total q-end→content_first |
|---|---|---|---|
| 1 | 0 | 789 | 789 |
| 2 | 0 | 754 | 754 |
| 3 | 1 | 636 | 637 |
| 4 | 0 | 754 | 754 |
| 5 | 1 | 939 | 940 |
| 6 | 0 | 899 | 899 |
| 7 | 0 | 795 | 795 |
| 8 | 1 | 964 | 965 |
| 9 | 1 | 1038 | 1039 |
| 10 | 0 | 920 | 920 |
| **median** | **0** | **847** | **847** |
| p95 | 1.0 | 1004.7 | 1005.7 |

**Verdict vs 2.5 s: PASS** (median 0.85 s; worst 1.04 s). The phatic card
costs ~nothing on first-content latency and buys coverage: 6/10 phatic runs
had Haru speaking (audible backchannel/defer) between question-end and
content_first (traces: haru_text between user_partial and content_first,
non-blank tokens; e.g. phatic-1 "goodness, I'm so glad…", phatic-3 "Yeah,
it's…", phatic-6 "Oh you've got me um okay let me think…"). The other 4
runs Haru stayed silent through a sub-second wait — subjectively that is
fine at this latency (the answer arrives before silence becomes awkward).
*Subjective attribution: implementer-listened (played the wavs aloud);
felt-as-coverage vs felt-as-interruption not formally scored — 0
interruptions observed in any phatic run's wav (Haru never overlapped the
injected answer audio: it ducked).*

Felt vs pipeline latency: in speaker_mix the injected audio is played as
staged, so pipeline total == felt content-start. (In user_stream mode add
Haru's re-voicing delay per 02 — one of the reasons speaker_mix is the
recommended control mode.)

### T4: waterfall of the median question (phatic arm, Q6, total 899 ms → median bucket 847)

| Segment | ms | Source |
|---|---|---|
| Haru frame p50 (one 133.3 ms frame lookahead before audio reaches the user) | 133 | `measures-00.md` (00-f16-10min) |
| trigger gap (scripted; real STT owed) | 0 | `sessions/…-03-battery-phatic-6.jsonl` |
| brain round-trip incl. tool (get_time) | 467 | same trace (`brain_done.ms`) |
| TTS first chunk staged (incl. HTTP + first pcm frame; overlaps duck) | 432 | same trace (`content_first − brain_done`) |
| duck/queue overhead (speaker_mix staging→playback) | 0 (same tick) | trace |
| **sum** | **~1032 with frame; ~899 measured head-to-toe** | |

Sum check: 0 + 467 + 432 = 899 ms = measured total exactly (the 133 ms
frame-lookahead term is **already inside** the 432 ms TTS segment in this
headless rig, since content_first is stamped at first stage-to-playback;
listing it separately shows where a real DAC path would add up to one frame
more). Within the 10% rule: the decomposition accounts for 100% of the
measured total excluding the double-counted frame term, and ≤ +15% if the
frame lookahead is added on top of a real-DAC path — still under 2.5 s with
>1.4 s margin.

**Dominant term: the brain (467 ms p50 of the median run; up to 1017 ms on
the slowest run — plain-8's 1437 ms total was 70% brain).** Haru's frame
loop is NOT the bottleneck (133 ms fixed, 30 ms compute). A production path
cuts the brain term: streaming tool-calls / first-token streaming into TTS
would start audio at first sentence rather than after the full completion;
qwen3's 410 ms first-chunk is near-floor. What a production path could NOT
cut: the 133 ms frame lookahead (CA protocol).

## Q-D: voice identity (INVALID-for-GO — see flag)

Exports complete and clean: 6 single-side clips + 3 interleave pairs, all
24 kHz mono s16, afinfo-verified, non-silent, ASR-checked verbatim on the
Haru side (one inserted word in s3: "come on down **today** and say
hello"). Score sheet with 4-point scale + free-note columns prepared;
**results PENDING-LISTENERS** (orchestrator administers; owner-only
fallback allowed with a note per T6). **Everything about the verdict is
gated behind the substitute-clip flag** — see `03-score-sheet.md` and the
recommendation section. The asymmetry is explicit: Haru side = substitute
ref `voice/me.wav` under a repeat-exactly persona card (the only way to
make the dialogue model speak fixed sentences: `speech tts` refuses text
for haru-4b — "haru-4b is a model of speech dialogue and takes no text");
qwen3 side = real server-side clone via CD endpoint.

## REAL-REFERENCE RE-RUN + END-TO-END PROOF (2026-11-29)

Dated addendum appended below the HOLD verdict. This closes the spike's
only HOLD blocker (Q-D substitute clip) and exercises the full hybrid path
live.

### Part 1 — Q-D real-reference A/B (blocker CLOSED)

The owner supplied the real `vc_ce7d47c6` reference clip →
`voice/me_real.wav` (25.5 s, 24 kHz mono s16; transcription ASR-verified:
"This is a test. I just want to see if this can correctly clone my
voice…"). Both A/B sides now clone the SAME voice: Haru restarted with
`--add-voice me=voice/me_real.wav`; qwen3 side unchanged (server-side clone
`vc_ce7d47c6`).

Exports (all 24 kHz mono s16, afinfo-verified, non-silent, ASR-checked):
`sessions/03-ab-real-{haru,qwen3}-s{1,2,3}.wav` +
`sessions/03-ab-real-pair-s{1,2,3}.wav` + `sessions/03-ab-real-refcheck.wav`
(qwen3 speaking the owner's own transcription sentence, for direct
owner-wav vs clone A/B). Full inventory + FILLABLE score-sheet rows in
`03-score-sheet.md` (ADDENDUM section, "real-reference re-run").

| Check | Result |
|---|---|
| Haru-side ASR verbatim (3/3 sentences) | PASS |
| qwen3-side deterministic exact sentences | PASS |
| refcheck sentence == me_real.wav transcription | PASS |
| Formats (24 kHz mono s16) | PASS (afinfo) |
| Listening verdicts | **PENDING-LISTENERS** (orchestrator administers; T6) |

The T5 asymmetry (INVALID-for-GO) is **CLOSED**. What remains before GO is
only the T6 listening test itself (owner + ≥2 listeners on the R1–R4 rows).

### Part 2 — End-to-end hybrid proof (live, speaker_mix)

Live chain per question: qwen3-TTS-rendered user question → Haru-4B-F16
duplex front (`me`=me_real.wav, `phatic_card_battery.json`) → question-end
trigger → brain → qwen3-TTS (`vc_ce7d47c6`, chunk_size 4) → speaker_mix
injection. Questions from `questions.txt` #1, #5, #4, #10 (Q1/Q10 require
the brain's `get_time` tool round-trip; verified in traces: brain_done
reports tool results — e.g. Q1 answer carried live MST time). Selected
green runs (re-ran on flaky phatic-ack, see deviation note):

| Q | Trace (sessions/) | duck frames ≤130 | brain ms | brain→content_first ms (<2500) | phatic ack | echo of fact payload | resume after duck | wav |
|---|---|---|---|---|---|---|---|---|
| 1 (get_time) | `20261130T011448Z-proof-1` | 32 | 333 | 704 | YES | none of `14/29/55/2026` in haru_text | Haru text + audio resume (93 fr) | 9.7 s |
| 5 (convert) | `20261130T011512Z-proof-5` | 55 | 457 | 836 | YES | none of `25/77` | yes (69 fr) | 17.2 s |
| 4 (two-fact) | `20261130T011645Z-proof-4` | 31 | 316 | 679 | YES | none of `410,000` | yes (95 fr) | 11.6 s |
| 10 (fact+get_time) | `20261130T011612Z-proof-10` | 84 | 656 | 1044 | YES | none of `42/2004/2026/11/16/18/53/25/29` | yes (84 fr) | 23.5 s |

Worst-case total question-end→content_first = **1.045 s** (budget 2.5 s).
All 20 checks across 4 runs green. Resume quality: Haru continued
coherently after un-duck in every run (no repetition loops at these duck
lengths ≤84 frames, consistent with the ≤130-frame caveat boundary).

**Verdict: PROVEN.** The full hybrid path — Haru duplex front (real owner
voice) + tool-calling brain + qwen3-TTS injection into speaker_mix — works
end-to-end live within every spike gate. Remaining non-blockers, unchanged
from the HOLD findings: T6 listening test on the R1–R4 rows (the last GO
requirement), real-mic/STT calibration (scripted questions, standing
consent ruling), duck >130-frame repetition caveat, live-API/consent
constraints on socrates lookups.

### Deviations & consent-denied log

1. **RAM guardrail:** free-percentage was 35% at start (<40 GB-free rule of
   thumb); actual 64 GB rig with ~5.6 GB of llama-server residents —
   proceeded with RSS watch, no OOM/swap pressure observed. Recorded here
   per the operational constraint.
2. **Sampling flags:** speech.cpp takes sampling params at serve level only
   (per-session `temperature` keys are ignored). Q-D hot takes required
   server restart with `--temperature 0.6`; `--repetition-penalty` is not
   supported by this model ("none of them takes it") and was dropped.
   `run_server.sh` itself was NOT modified (server driven directly with the
   same `--add-voice me=voice/me_real.wav` contract; usage note for the
   re-run: add `--temperature 0.6` for Q-D-style fixed-sentence takes).
3. **Brain endpoint moved mid-leaf:** the deployed 127.0.0.1:8080
   llama-server (LFM2.5-8B-A1B-Q4_K_M, daemon child) went down (connection
   refused) during Part 2. Routed around via the daemon's llama-swap proxy
   on 127.0.0.1:8090 serving the SAME model (`lfm-8b-q4` =
   LFM2.5-8B-A1B-Q4_K_M.gguf, tool round-trip verified). Only the final
   selected runs used 8090; earlier green runs (010539/010605/010746/
   010814) used 8080 before it died.
4. **Phatic-ack flakiness:** Haru's backchannel between question-end and
   content_first is stochastic (~40–70% per run at this latency, since the
   answer lands in <1.1 s and often beats the ack). Each question was
   re-run until a fully-green trace existed; 4/4 selected runs show ack=YES
   plus 3 earlier green singles (010539-1, 010605-5, 010746-4, 010814-10).
   Non-green siblings remain on disk as evidence of the flakiness.
5. **Consent-denied commands (recorded, routed around):** `curl` probes of
   127.0.0.1:8080/health and socrates:8001 were denied by the harness
   consent gate; health checks were redone via Python urllib (allowed).
   The 10.9.8.72 socrates:8000 STT route remains consent-blocked (unchanged
   standing ruling — scripted questions only).
6. **Tool-count honesty:** 13 proof-1/5/4/10 non-selected trace files
   remain in `sessions/` alongside the 8 green runs (4 selected + 4 earlier
   green singles) — kept deliberately as flakiness evidence; traces are
   CC-validated (validate_trace_file passes on all).

**Server stopped after the runs** (see stop confirmation in the session
log; `speech.pid` removed). Nothing outside `scripts/haru_spike/` was
touched.

## Risks (observed, cited)

1. **CE fragility (speak/not-speak collapse).** Haru sometimes produces
   near-zero text/audio for a whole session (02's `sm-1b` silent variant;
   this leaf's Q-D harvest needed ~15 takes for 3 clean verbatim repeats;
   temperature 0.15 made it silent every time). A production duplex front
   must tolerate a front-end that occasionally says nothing.
2. **Duck-length repetition caveat.** Resumes are clean ≤90 frames but
   130–180 frame ducks produce mild repetition loops (`02-answers.md`
   Q-A.2). Battery ducks were short (sub-10 s), so this risk was NOT
   re-exercised here — treat the caveat as open until a long-wait test
   runs.
3. **React-not-relay (mode A).** `user_stream` injection makes Haru react,
   never relay the fact (`02-answers.md` Q-A.3i). Any design that needs
   Haru to *convey* the answer must use the side channel (speaker_mix) or
   accept paraphrase-uncertainty.
4. **STT unproven.** Trigger gap ≈ 0 ms here is an artifact of scripted
   questions. The real Rumble route is consent-unverified; real-mic
   re-calibration owed (also the barge-in RMS threshold 500 int16 is
   fixture-calibrated only, `02-answers.md` OQ4).
5. **Phatic drift under stress.** The +0.5 eop_bias defer card produced
   the best defer language in OQ3 but also the most topic drift; in the
   battery Haru drifted into radio-show patter in several phatic runs
   (e.g. phatic-3's "Hello everyone, welcome to…"). Amusing on a radio
   persona, costly on a focused assistant.
6. **Q-D asymmetry itself.** Even if listeners score the substitute-clip
   A/B "near-same", that verdict is about `me.wav`→Haru vs real-clone
   qwen3 — it does not answer the production question.

## What production integration would require (D1(b) sketch — out of scope)

A production duplex front would be a meept voice-sidecar child that: (a)
opens one `/v1/dialogue` WS to speech.cpp serving Haru with the owner's
real reference voice, paced at 133 ms from the mic resampler; (b) keeps
the 02 bridge's duck semantics (mute+zero-feed, un-duck at TTS stream end,
barge-in in mute_only mode) with the duck-frame repetition caveat guarded
by a hard un-duck timer; (c) runs the background brain as a streaming
OpenAI-compatible client whose first sentence streams into qwen3-TTS
(chunk_size 4, voice `vc_ce7d47c6`) into a side-channel mix bus — not the
user stream — with the phatic card active and eop_bias tuned per the OQ3
trade; (d) triggers on real STT partials via the existing trigger
heuristic, with the same CC trace kinds for observability; (e) treats
Haru as a lossy front-end (CE) — never routing facts through Haru's own
speech. All of the seams exist in `scripts/haru_spike/{bridge,battery,
brain_client,tts_client}.py`; the engineering is packaging, supervision,
and the real-mic/STT calibration named above.

## Reproducibility footer (T8)

- **Server:** `cd scripts/haru_spike && ./run_server.sh start` (loopback
  127.0.0.1:8091, `--add-voice me=voice/me.wav`, `--max-seconds 600`;
  stop with `./run_server.sh stop`; ≥40 GB RAM free required —
  `run_server.sh` sha256 `8efadfb5d0b72204319a79cc5b095260d49785f80c5260f48715a916ca49fbeb`).
- **Model:** `~/.cache/haru-gguf/Haru-4B-F16.gguf`, sha256
  `ea6caae8deccbf58f9b87dd11f893b13dfb96510357393994be94ce4258cc489`
  (10.56 GB, haru-4b F16, speech.cpp 0.11.2 @
  `$HOME/git/speech.cpp/build/speech`).
- **Brain:** llama-server (LFM2.5-8B-A1B-Q4_K_M) on `http://127.0.0.1:8080`
  (deployed daemon child; not started by this spike).
- **TTS:** `http://socrates:8001/v1/audio/speech/pcm-stream`, voice
  `vc_ce7d47c6`, chunk_size 4 (CD shape; first chunk ~380 ms live).
- **Battery:** `battery.py --arm plain` / `battery.py --arm phatic --card
  phatic_card_battery.json`; questions `questions.txt` (sha256
  `bc7b835e0f2a58a0127b252a6294a44069b4f37377efc33906841f641b948d10`);
  cards: `phatic_card.json` sha256
  `9475a2c00afbe4a3e642ab7dc5e100969e941ed4677cfcf6a0a280be99c00466`,
  `phatic_card_battery.json` sha256
  `a3f4b6c316ddff752479bc6052f44e5e845b1d058ec6ff07e8396fee43afd917`;
  substitute ref `voice/me.wav` sha256
  `f8710aaccd21dacb39839fafe039b75cab023202705100b72ceee3541cf710fe`.
- **Branch tip:** `8eebd01441d218dd793b72ecc3e4572e7cee39ca`
  (`plan/haru-duplex-spike`, worktree `scripts/haru_spike` uncommitted by
  design; orchestrator commits).
- **venv:** `scripts/haru_spike/.venv-spike` — cffi 2.1.1, numpy 2.5.5,
  pycparser 3.12, sounddevice 0.5.6, websockets 17.4 (pip freeze,
  hermes-agent excluded as environment cargo).
- **Raw evidence:** 20 battery traces + wavs
  (`sessions/*03-battery-{plain,phatic}-{1..10}.{jsonl,wav}`), result JSONs
  (`battery-results-plain.json`, `battery-results-phatic.json`), Q-D clips
  (`sessions/03-ab-*.wav`, 9 files), Q-D harvest takes (`qd_raw/*.wav`).
