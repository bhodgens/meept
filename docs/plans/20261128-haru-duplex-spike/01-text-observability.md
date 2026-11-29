# 01 — Text Observability Bridge / Turn-Trace Logger (Q-A.1) — Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Do ALL tasks below. Do NOT commit — the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. After writing a file, do NOT
> read it back — write once and stop. Report what you built, files touched,
> and any deviations. This is spike rig code: acceptance is a produced
> trace artifact, not a unit test.

## Meta

- **Parent:** ../master.md (Contracts CA, CB, CC; Decision D1)
- **Scope:** Extend the 00 rig into a persistent bridge process that
  observes BOTH text streams — Haru's own text events from `/v1/dialogue`
  and the user's STT partials (Rumble :8000, the stream the daemon already
  has) — and writes the CC turn-trace JSON-lines per session. This is the
  "monitor the text stream" evidence layer every later leaf parses.
- **Dependencies:** 00-feasibility-haru-local.md COMPLETE (Q-E GO); uses
  00's CA appendix (observed wire shapes) verbatim
- **Estimated Context:** ~60K
- **Concurrency Group:** B

## Goal

Deliver `scripts/haru_spike/bridge.py`: run a full mic↔speaker Haru
session while simultaneously transcribing the mic via the existing local
Rumble STT service, and emit a timestamped trace file (schema CC) that
later answers: what did Haru say and when, what did the user say and when,
and how do the two streams align. Success = ≥ 3 five-minute recorded
sessions whose traces reconstruct the conversation from both perspectives,
with clock skew between the two streams quantified.

## Context

- Q-A.1 (master.md Goal table): the pin-in-between bridge must first prove
  it can *see* both streams before it can duck or inject. This leaf is
  that first leg.
- Haru text events: per CA, each frame's `{"type":"text","text":"…"}` is
  "the text the model began to say in the frame that comes next" — a ~133
  ms lookahead to account for when aligning against audio.
- User partials: the meept local leg already runs Rumble STT on socrates
  `:8000` (1.7 GB, live today). Call it the same way `internal/voicechild`
  does (streaming websocket/HTTP — the implementer confirms the exact
  transport from the child's provider factory `cmd/meept-voice` +
  `internal/voicechild/keys.go`, READ-ONLY reference; the spike client is
  independent Python). If Rumble's local API proves awkward from Python,
  a fallback whisper.cpp server (`WHISPER EMITS FINALS ONLY` per
  internal/voice/AGENTS.md) is acceptable but must be recorded as a
  downgrade — partials are the point of this leaf.
- Resample facts (CB): the bridge taps ONE mic stream and fans it to Haru
  (24k) and STT (its native rate); the 00 CA appendix + OQ1 answer decide
  whether one or two resampler hops are needed.

## Verified Anchors

- `internal/voicechild/keys.go` - stt selector keys incl. `stt_base_url`
  (proves Rumble dial pattern; read-only)
- `cmd/meept-voice` - provider factory where the child builds STT from the
  keys line (read-only reference for the Rumble wire shape)
- `scripts/haru_spike/mic_probe.py` - leaf 00 artifact to refactor into
  `bridge.py` (exists at dispatch time — 00 is COMPLETE)
- `scripts/haru_spike/measures-00.md` - leaf 00 CA appendix: verbatim
  started/text/end samples + OQ1 answer

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/haru_spike/bridge.py       # persistent dual-stream observer (rig, grows in 02)
scripts/haru_spike/trace.py        # CC JSONL writer + monotonic-ms clock helper
sessions/01-*.jsonl                # turn-trace artifacts (schema CC kinds
                                   # haru_text, user_partial; plus kind
                                   # "session_start" with device/rate config)
sessions/01-skew.md                # clock-skew measurement vs Haru audio
```

### What This Leaf Consumes

- [CA /v1/dialogue protocol] - start / binary frames / started,text,end - master.md
- [CB resample contract] - 16k local vs 24k Haru wire, OQ1 outcome - master.md + 00 appendix
- [CC turn-trace schema] - exact JSON keys (`t`,`kind`,`text`,…) - master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write `trace.py`: CC writer (append-only JSONL, ms-since-start `t`, flush-per-line so a crash keeps evidence) | Create: `scripts/haru_spike/trace.py` | `python3 -c "import trace;…"` unit-of-one: write 3 kinds, re-read, keys byte-exact vs CC | module absent | file parses as JSONL; every line has `t`,`kind` | Given CC; When a writer call; Then the line matches schema exactly |
| T2 | Refactor `mic_probe.py` into `bridge.py`: same audio path (T4 of 00) plus pluggable observers; keep loopback-only binding | Create: `scripts/haru_spike/bridge.py` | `python3 scripts/haru_spike/bridge.py --duration 120 --trace sessions/01-smoke.jsonl` completes | bridge absent | 120 s session, trace written, audio in/out worked | Given server :8091; When running bridge; Then session completes with trace |
| T3 | Add the Rumble STT tap: fan the mic stream to a second resample (as needed) + Rumble client; log every partial as CC `user_partial` (stt:"rumble") | Modify: `scripts/haru_spike/bridge.py` | grep trace: `user_partial` lines interleave during speech | STT tap absent | ≥ 10 partials in a 2-min spoken session | Given user speaks; When partials arrive; Then each rides the trace with ms timestamp |
| T4 | Log Haru text events verbatim as `haru_text` with the frame index they arrived on (CA lookahead: text describes the NEXT frame's audio) | Modify: `scripts/haru_spike/bridge.py`, `trace.py` | sample lines show `frame` field added (additive key allowed by CC) | unlogged | every text event → trace line | Given Haru talks; When text events arrive; Then trace records them + frame idx |
| T5 | Record 3 × ≥5-min real sessions (free conversation); export paired audio (`sessions/01-*.wav` mic + model) so traces can be A/V-checked | Create: `sessions/01-session-*.jsonl` + wavs | `wc -l` each trace > 100; wav durations ≥ 300 s | no data | three complete session bundles | Given the rig; When conversing naturally; Then evidence supports reconstructing the dialogue both ways |
| T6 | Clock-skew measurement: for ≥ 5 utterances, compare `user_partial` timestamp of a word vs the mic-wav sample position of that word; report median/|max| skew | Create: `scripts/haru_spike/01-skew.md` (under scripts if preferred — artifact either way) | analysis script + table | skew table present with method stated | Given traces + wavs; When aligning; Then Q-A.1's "timestamps are trustworthy" claim is quantified |

## Self-Verification Checklist

- [ ] Every task done; all three session traces contain BOTH `haru_text` and `user_partial` kinds interleaved
- [ ] CC schema respected (exact key names; any added key is documented in the completion report)
- [ ] Lookahead semantics of Haru text noted in 01-skew.md or trace (frame idx recorded)
- [ ] Bridge stayed loopback; nothing touches the daemon's unix sockets or `internal/`
- [ ] Rumble-vs-fallback decision recorded (if whisper finals-only fallback used, flagged as downgrade for 02/03)
- [ ] No secrets, no debug litter beyond deliberate rig logging
- [ ] Deviations documented in the completion report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** one sample trace file's first/last 10 lines (secrets redacted — there should be none)
3. **Skew numbers:** median/max from T6
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Trace files open and parse; kinds match CC exactly; timestamps monotonic per file
- [ ] Both streams genuinely observed (spot-check one utterance in mic wav vs `user_partial`, one Haru reply in model wav vs `haru_text`)
- [ ] Skew method sound; number recomputed by hand for ONE utterance (math-oracle rule)
- [ ] No changes under `internal/` or `cmd/`; no daemon socket interference
- [ ] No debug artifacts or line-number corruption
- [ ] Q-A.1 markable VALIDATED in the master Test Gate matrix

Output: APPROVED or specific gaps with file + line references.

## Notes

- Keep `bridge.py` structured for leaf 02 to extend (single `--mode
  observe|duckinject` flag seam); do not build ducking here — scope
  discipline, 02 owns it.
- 133 ms cadence means the trace grows fast (~7.5 lines/s/stream in busy
  talk); flush-per-line is cheap, do it.
- If Rumble partials prove far noisier than Deepgram-style partials,
  record observed partial latency + error rate — that feeds 03's Q-C
  budget, not just 01's evidence.
