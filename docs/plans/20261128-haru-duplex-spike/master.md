# Haru-4B Duplex-Front PoC (Pin-In-Between Bridge) — Spike Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation/research agents, (2) review their
> work, (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All work happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.
>
> **This is a RESEARCH-GATED SPIKE tree**, not a production feature tree.
> The deliverable is findings + a throwaway demo rig, not voice code merged
> into `internal/`. Pattern: `references/research-gated-plan-trees.md` —
> leaf `00` is a hard feasibility gate; a NO-GO at gate 00 stops the whole
> tree before any bridge code exists.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 4 leaf documents (00, 01, 02, 03)
- **Scope:** Prove or disprove that Haru-4B full-duplex speech can sit in
  front of a tool-capable background brain, with a bridge pinned *between*
  Haru and the user that can observe, duck, and inject audio — and measure
  latency + voice identity.
- **Tree type:** spike / proof-of-concept. Owner directive (2026-11-28,
  verbatim): *"let's implement this as a proof of concept so we can
  determine whether it works… We want to know if we can pin inbetween the
  haru streams and use another model w/ tools for thinking/conversational
  direction/content."* Secondary goal (same conversation): test whether
  Haru's voice can be pinned to the same reference clip as the existing
  qwen3 clone voice `vc_ce7d47c6` so Haru's phatic layer and the qwen3-TTS
  content layer sound like one person.

## Goal

Haru-4B (higurashi-ai, released 2026-11-12, Apache-2.0, HF
`higurashi-ai/Haru-4B`) is a full-duplex continuous spoken-dialogue base
model: a 7.5 Hz frame loop where every 133 ms (3200 samples @ 24 kHz) it
consumes one user-audio frame and emits one model-audio frame **plus one
text token**. It is charming and interruptible but, per its own HF card,
"not a reliable source of facts and does not follow instructions the way an
assistant does", and it has **no tool calling**. The landscape pattern this
spike validates — *foreground duplex model + background tool brain* — is the
GPT-Live-1 / MOSS-Live / Nuplex architecture (Bluejay voice-landscape,
2026-11-15).

This tree answers five questions with measured evidence (defined in
Interface Contracts, one question per gate):

| Q | Question | Answered by |
|---|----------|-------------|
| Q-A | Can a bridge sit between Haru and the user, (1) observe both text streams, (2) duck Haru cleanly, (3) inject content despite Haru having no context-append API — via (i) feeding pre-synthesized qwen3-TTS audio into the *user-side* stream so Haru "hears" the answer, or (ii) a phatic-only persona card that defers content to the injected voice? | 02 |
| Q-B | Does injected qwen3-TTS audio in Haru's "user" stream get mis-attributed (Haru echoing it back as if the user said it)? | 02 |
| Q-C | End-to-end latency: mic → Haru frame → duck → background agent (meept `loopRun` or a probe LLM w/ tools) → qwen3-TTS audio → user. Is there < 2.5 s to first **content** audio, with phatic coverage during the wait? | 03 |
| Q-D | Voice identity: Haru speaking with the `vc_ce7d47c6` reference clip vs qwen3-TTS speaking the same clone — perceptually one voice? | 03 |
| Q-E | Does the owner's Mac (M2 Ultra 64 GB) sustain the 133 ms frame loop with headroom? | 00 |

The output is a `findings.md` report with a GO / HOLD / NO-GO verdict and a
working demo rig — nothing merged into production voice paths.

## Architecture

Two candidate implementations exist for Haru: the official PyTorch repo
(`higurashi-ai/Haru`) and the MLX package `haru_mlx` (`pip install -e
haru_mlx`; Python API: `HaruModel.from_pretrained` /
`DuplexSession(model, system_prompt, reference, DuplexConfig(seed))
.start()` / `step(user_frame) -> frame.audio + frame.text`;
`session.feed(block)` + `session.frames_ready` for live-mic pacing; custom
Metal kernels; 8-bit via `--quantize 8`), plus a **speech.cpp port**
(`nyosegawa/speech.cpp`, GGUF weights at HF `sakasegawa/Haru-4B-GGUF`
F16/Q8…). The spike standardizes on speech.cpp's WebSocket server because
it gives a language-agnostic seam:

```
speech serve haru-4b --add-voice me=me.wav --port 8091   # exposes GET /v1/dialogue
```

Topology (spike rig, all loopback):

```
mac mic (16k) ─► [bridge: resample 16k→24k] ─► Haru /v1/dialogue WS (24k s16le frames)
mac speaker ◄─ [bridge: resample 24k→16k, duck/mute] ◄── Haru model-audio + text events
                    │  ▲
                    │  └── inject: qwen3-TTS audio (socrates :8001) into USER-side stream (Q-A.3i)
                    ▼
              turn-trace JSON ─► probe brain (OpenAI-compatible w/ tools) ─► answer text ─► qwen3-TTS
```

The bridge is a standalone script — **`scripts/haru_spike.py`**
(RECOMMENDED default, Decision D1 below). It does NOT touch
`internal/voicechild` or the daemon. meept's existing local-leg pieces
(Rumble STT partials on `:8000`, qwen3-TTS on socrates `:8001`,
`vc_ce7d47c6` clone voice) are consumed as external services. Hosts today:
socrates has a V100 32 GB (~28 GB used by Bonsai-27B llama-server) and an
RTX 3060 12 GB (qwen3-TTS :8001 using 6.9 GB + Rumble STT :8000 using
1.7 GB) — Haru runs on the **Mac** (M2 Ultra 64 GB), not socrates (no
GPU headroom; the 3060 is 12 GB and fully allocated).

**Haru voice mechanic (pin target):** voice = a reference clip (3 s–3 min)
supplied on the model's audio stream — the SAME voice-cloning trick as
PersonaPlex — set via `--add-voice me=me.wav` and selectable per session.
Character card = the system turn (name / persona / gender / backchannel
(`low|mid|high`) / other_name / relationship / situation; language
required). Text runs ahead in CHUNKS with PAD (tok 248076) / EOP (tok
248071) tokens; EOP = the "start speaking" decision, tunable via
`eop_bias` (>0 starts sooner).

## Interface Contracts

### CA: Haru `/v1/dialogue` WebSocket protocol (speech.cpp)

Source of truth: `nyosegawa/speech.cpp` `docs/server.md` — the leaf-00
implementer must re-read the shipped docs and record any delta in its
report (two-level API verification: field-level shapes confirmed against
the live server at implementation time, not from memory).

```
Client → server:
  {"type":"start", "sample_rate": <input rate, optional>, "options": {...}}
  binary frames: s16le mono PCM @ 24 kHz, 3200 samples/frame (frame loop 7.5 Hz, 133 ms)
  {"type":"hang_up"}
Server → client:
  {"type":"started", "sample_rate": 24000, "frame_samples": 3200}
  per frame:   binary model audio  +  {"type":"text","text":"..."}
               ('the text the model began to say in the frame that comes next')
  {"type":"end", "frames": N, "samples": M}
Constraints: one conversation at a time (409 conversation_in_progress);
KV cache grows ~1.7 GB / 60 min (run with --max-seconds 600);
NO auth/TLS — loopback only.
// Owner: 00-feasibility-haru-local.md (records the observed shapes verbatim)
// Consumers: 01-text-observability.md, 02-duck-inject-bridge.md, 03-eval-latency-and-voice.md
```

### CB: Audio-rate / resample contract

```
Haru wire audio:      24 kHz s16le mono, 3200 samples (6400 bytes) per frame
meept local pair sockets: L16@16k, 640-byte chunks (20 ms) — child chunks
                      are ALWAYS L16@16k (contract in internal/voice/AGENTS.md)
=> The bridge resamples BOTH directions (16k→24k mic, 24k→16k speaker).
   speech.cpp's start message carries a `sample_rate` option for INPUT;
   OUTPUT is always the model rate 24k. Resampler precedent exists in
   meept: internal/voicechild/providers/resample.go (24k→16k, injected
   via Child.SetResampler) — the spike may copy the algorithm but lives
   OUTSIDE internal/ (Decision D1).
// Owner: 00 (verifies empirically); Consumers: 01, 02, 03
```

### CC: Turn-trace JSON schema (the evidence layer)

One JSON-lines file per session, written by the bridge; every later leaf
appends event kinds. Timestamps are wall-clock ms since session start.

```
{"t":<ms>,"kind":"haru_text","text":"..."}          # from CA text events
{"t":<ms>,"kind":"user_partial","text":"...","stt":"rumble"}  # from :8000
{"t":<ms>,"kind":"duck","frames":N,"reason":"..."}
{"t":<ms>,"kind":"inject","src":"qwen3-tts","into":"user_stream|speaker_mix","chars":N}
{"t":<ms>,"kind":"brain_start","q":"..."} / {"kind":"brain_done","a_chars":N,"ms":N}
{"t":<ms>,"kind":"content_first","ms_since_brain_start":N}
// Owner: 01-text-observability.md; Consumers: 02, 03 (03 parses these for Q-C numbers)
```

### CD: qwen3-TTS content-voice client

```
POST http://<socrates>:8001/v1/audio/speech/pcm-stream
body: {"text": str, "voice": "vc_ce7d47c6", "chunk_size": 4}   # NO stream/response_format fields
resp: length-prefixed frames [4-byte BE uint32 len][s16le PCM], zero-length = EOF
Output rate: 24 kHz (resample per CB). Clone reference resolves server-side by voice id.
(Shape documented in internal/voice/AGENTS.md QWEN3 TTS WIRE CONTRACT.)
// Owner: 02 (first caller); Consumers: 02, 03
```

### CE: Known Haru limitations (frozen facts — cite, do not re-derive)

```
From HF higurashi-ai/Haru-4B card (verbatim): "not a reliable source of
facts and does not follow instructions the way an assistant does"; NO
tool calling. speech.cpp docs: breaks easily (language drift, repeats,
silence); Q8_0 and below degrade the speak/not-speak decision (SNR
table) => F16 recommended on GPU.
Backbone Qwen3.5-4B; audio = 64-dim continuous latents via VibeVoice
causal codec; MLP MeanFlow head, 1 sampling step.
// Owner: master (this document); Consumers: all leaves (behavioral expectations)
```

### Decision D1: bridge home (pinned here, revisited only at GO)

| Candidate | Pro | Con | Verdict |
|---|---|---|---|
| (a) standalone `scripts/haru_spike.py` (Python + websockets + sounddevice) | fastest PoC; zero risk to daemon/child; trivially deletable | duplicated resample/TTS code | **RECOMMENDED default — the spike uses (a)** |
| (b) new voice-child provider kind in `internal/voicechild` | real integration path | violates spike isolation; only justified if verdict is GO | deferred to a possible future production tree |

If the verdict is GO, promotion of the rig to tracked `scripts/` (or a
production tree for (b)) is a master-level decision recorded in the
Implementation Record — criteria: **all of Q-A..Q-E answered with evidence
and verdict GO**.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00-feasibility-haru-local.md | leaf (research gate) | none | ~90K | A |
| 01 | 01-text-observability.md | leaf | 00 (GO) | ~60K | B |
| 02 | 02-duck-inject-bridge.md | leaf | 00 (GO), 01 | ~110K | C |
| 03 | 03-eval-latency-and-voice.md | leaf | 02 | ~80K | D |

Fully sequential: each leaf consumes the previous leaf's recorded artifacts
(live server → trace schema → working bridge → measurements). No parallel
wave exists here; that is expected for a research-gated spike, not a
sizing error (Pitfall 1: split only along real seams — here the seam IS the
gate chain).

## Dispatch Protocol

**DEVIATION FROM STANDARD PROTOCOL (explicit, deliberate):** this tree
ships **no `00T-`/`01T-` test-gate leaves**. Throwaway spike rig code does
not get a unit/e2e test suite; instead **every leaf carries measurable
acceptance criteria** — latency numbers, frames/s tables, transcript
files, wav exports — that the orchestrator verifies by re-reading the
produced artifacts (research-gated pattern rule 7: research leaves swap
TDD for verification steps; the reviewer recomputes ONE number by hand).
`## Test Gate` below records this substitution. No `make test`/`make build`
gate applies to `scripts/haru_spike.py`; do not wire it into any Makefile.

### Phase 0: Isolation worktree (FIRST step, before any leaf dispatch)

```
git worktree add .hermes/worktrees/haru-duplex-spike -b plan/haru-duplex-spike
```

All leaf dispatches run against the absolute worktree path
`/Users/caimlas/git/meept/.hermes/worktrees/haru-duplex-spike`. Confirm
`.hermes/worktrees/` is gitignored in the primary checkout; if not, add it
(path-scoped `docs:`-adjacent fix, own commit).

**Branch policy (deviation from the standard merge-at-completion rule):**
this is a standalone spike — the tree **stays on `plan/haru-duplex-spike`
permanently**. There is NO merge gate to `main` and NO
`git merge plan/haru-duplex-spike` step. Only the *findings document*
(marked GO) and, at the owner's discretion, promoted `scripts/` assets
ever cross to main, and that promotion is a separate human decision
recorded in the Implementation Record, not an automatic tree completion
step. Do not delete the worktree until the owner says so.

### Phase 1: Gate leaf 00 (Q-E feasibility)

Dispatch 00 alone. **HARD USER GATE after 00** (research-gated rule 1):
present the frame-time table (p50/p95), memory curve, and pass/fail of the
133 ms budget for 10 min continuous to the owner; WAIT for explicit GO
before dispatching 01. If F16 cannot sustain the loop and Q8_0 is trialed:
Q8_0 degrades the speak/not-speak decision (Contract CE), so a Q8_0-only
"pass" escalates to the owner as a HOLD with the SNR caveat, not a GO.

### Phase 2: Leaf 01 (observability)

Dispatch via `delegate_task`; context = full leaf text + Contracts CA/CB/CC
verbatim + "Do NOT commit. Do NOT run git add. Write the rig, run it,
report artifacts. The orchestrator handles all git operations." Review
in-session against the leaf's measurable acceptance list (trace file
exists, both kinds present, monotonic timestamps).

### Phase 3: Leaf 02 (the pin-in-between bridge — Q-A, Q-B)

Same dispatch shape, plus the recorded sessions from 00/01 as reference
artifacts. This is the heart of the owner's question; the review must
confirm each of Q-A.(1,2,3i,3ii) and Q-B has a NAMED recording + trace
file behind it. Bridge home is Decision D1(a): `scripts/haru_spike.py`
inside the worktree branch only.

### Phase 4: Leaf 03 (measurements — Q-C, Q-D)

Dispatch after 02 passes review. Orchestrator independently re-computes
the median content-latency from the raw trace JSON (math-oracle rule)
before accepting findings.md numbers.

### Phase 5: Verdict and close-out

Orchestrator writes the verdict into `docs/plans/20261128-haru-duplex-spike-implementation-record.md`
(a SIBLING doc outside the tree dir, per compliance-headings rule on
non-leaf files), including: per-question answers, GO/HOLD/NO-GO, and the
merge-decision record per D1's criteria (all of Q-A..Q-E answered + GO =>
candidate for promotion; anything else => branch stays, findings are the
deliverable). Commit findings artifacts on the plan branch as
`docs(spike): …`. Report to owner. No merge to main.

### Concurrency rules

Sequential chain 00→01→02→03; never dispatch two leaves at once (each
consumes the previous leaf's live-server session; speech.cpp allows only
ONE conversation at a time — 409 `conversation_in_progress` — so
concurrent leaves would physically collide).

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document implemented
- [ ] Contracts CA–CE respected (protocol fields, rates, trace schema byte-checked against one sample line)
- [ ] Every acceptance criterion is a MEASURED artifact on disk (json/wav/trace/table), not a prose claim — open the artifact and look
- [ ] One headline number recomputed by hand (frame-time median or content-latency median) matches the report
- [ ] Spike code stayed in `scripts/` or the worktree scratch dir — NO changes under `internal/`, `cmd/meept-voice/`, or daemon paths
- [ ] No secrets/keys in trace files or scripts (Rumble/TTS are keyless local services; speech.cpp has no auth — loopback bound respected)
- [ ] No debug artifacts beyond deliberate rig prints; no TODOs in spike code (throwaway is fine, half-finished is not)
- [ ] Deviations documented in the leaf's completion report

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Python 3.12 stdlib + `websockets` + `sounddevice`/`numpy` for the bridge; a bash/python snippet set for the 00 probe. Nothing goes into Go packages.
- **Naming:** snake_case functions; trace files `sessions/<utc-stamp>-<leaf>-<n>.jsonl`; audio exports `sessions/*.wav` (24k mono s16).
- **Imports:** no new repo-wide deps; `pip install` into a per-branch venv under the worktree (`.venv-spike/`, gitignored) — never touch the repo's Go toolchain or `pyproject`/lockfiles.
- **Error handling:** the rig must survive WS disconnects cleanly (print, reconnect, log to trace); never let a keyboard-interrupt kill the speech.cpp server process it spawned (supervise PID, kill on exit).
- **Testing:** N/A for the spike — replaced by measurable acceptance per leaf (see Dispatch Protocol deviation).
- **Formatting tool:** `ruff format` on spike scripts before reporting.
- **Git:** leaf agents do NOT commit. Orchestrator commits leaf artifacts on `plan/haru-duplex-spike` only.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "let's implement this as a proof of concept so we can determine whether it works" | Whole tree; gate 00 | findings verdict in implementation record |
| R2 | "We want to know if we can pin inbetween the haru streams and use another model w/ tools for thinking/conversational direction/content." | Q-A → 02 T2/T3/T4 + probe-brain wiring; CA/CB contracts | named duck+inject recordings, trace JSON, Q-A answer table in findings |
| R3 | Secondary goal: Haru voice pinned to same reference clip as qwen3 clone `vc_ce7d47c6` so both layers sound like one person | Q-D → 03 T3 (A/B voice identity clips) | exported wav pairs + perceptual A/B result recorded in findings.md |
| R4 | Does injected TTS audio get mis-attributed / echoed by Haru? (Q-B, derived from R2's injection mechanism) | 02 T4 (echo observation protocol) | recorded sessions where injection happens; haru_text trace lines showing echo or absence |
| R5 | Latency viability: < 2.5 s to first content audio with phatic coverage (Q-C, implied by "determine whether it works") | 03 T1/T2 (10 scripted questions, with/without phatic) | content_first timestamps in CC traces; median table in findings |
| R6 | Mac (M2 Ultra) can sustain the 133 ms frame loop (Q-E, hardware precondition) | 00 (gate) | p50/p95 step-time table + 10-min continuous run |
| R7 | Plan only — implement nothing now; execution happens later on its own branch/worktree | This tree + Phase 0 worktree protocol | tree committed on main (docs only); zero code changes in this authoring commit |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00-feasibility-haru-local | COMPLETE | 1 | Q-E GO user-approved 2026-11-28; verified + commit 8d84b3695 |
| 01-text-observability | REVIEWED | 2 | trace 20261129T080155Z-01-1.jsonl verified (131 haru_text live + 5 user_partial synth, monotonic, schema OK); STT downgrade flagged; commit 3c45efdc4 |
| 02-duck-inject-bridge | REVIEWED | 1 | 33 live sessions; Q-A.1 works, Q-A.2 works-w-caveats (>130-frame ducks repeat), Q-A.3i works-w-caveats (react-not-relay 0/29), Q-A.3ii works, Q-B rare mode-A-only; content_first 624ms recomputed exact; commit 4a287b500 |
| 03-eval-latency-and-voice | REVIEWED | 1 | Q-C PASS (p50 847/899ms, recomputed from raw bundles), Q-D INVALID-for-GO (substitute clip), findings.md HOLD; commit bdc4f0876 |

Status values: PENDING | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE |
BLOCKED (TESTS_* unused — no test-gate leaves, see Test Gate).
The PARENT (this orchestrator) determines completion — never the child.

## Integration Test Plan

No automated suite (spike). The integration proof is an **end-to-end demo
run** the orchestrator executes after 02 passes:

1. `speech serve haru-4b --add-voice me=<vc-clip>.wav --port 8091 --max-seconds 600`
2. `python3 scripts/haru_spike.py --brain <openai-compatible endpoint> --tts http://<socrates>:8001` — mic + speaker on the Mac, live conversation.
3. Ask ≥ 3 factual/tool questions; observe: Haru acks phatically (duck),
   content arrives in injected voice, no echo mis-attribution in the trace.
4. **Expected evidence:** one `sessions/*.jsonl` containing all CC kinds
   in causal order (user_partial → brain_start → duck → inject →
   content_first), duck gaps ≤ 30 frames (~4 s) without post-duck
   silence-loop or language-drift artifacts (CE caveat: breaks easily —
   a failure here IS an answer to Q-A.2, not a rig bug to hide), and
   total wall time to first content audio < 2.5 s (Q-C target).
5. Then 03 runs the 10-question battery twice (with / without phatic) and
   the voice A/B export; findings.md collates.

Pass criteria per leaf are in each leaf's Tasks table ("PASS state" column
= measurable output, not a test name).

## Test Gate

**N/A — research-gated spike tree.** Per the Dispatch Protocol deviation:
no `00T-`/`01T-` leaves for throwaway rig code. Substitute verification =
each leaf's Tasks table carries a *Verify command* and a *PASS state* of
measured artifacts (latency numbers, transcript/trace files, wav exports),
and the orchestrator's in-session review (Review Checklist) re-opens those
artifacts and recomputes one headline number by hand. The coverage matrix
below tracks the five research questions instead of test coverage:

| # | Question (from plan) | Source | Rig surface | Evidence artifact | Status |
|---|----------------------|--------|-------------|-------------------|--------|
| Q-E | M2 Ultra sustains 133 ms loop | 00 | probe harness | step-time table + memory log | VALIDATED (GO) |
| Q-A.1 | Observe both text streams | 01 | trace logger | `sessions/*.jsonl` w/ both kinds | VALIDATED (live haru_text + synth user_partial, flagged) |
| Q-A.2 | Duck Haru cleanly, resume without state damage | 02 | mute+zero-feed | named duck recordings + trace | VALIDATED (works w/ caveat: >=130-frame ducks cause repetition loops) |
| Q-A.3 | Inject content (user-stream audio vs speaker mix; phatic-card defer) | 02 | injection modes | named recordings, mode A/B traces | VALIDATED (A: reacts-not-relays 0/29; B: clean) |
| Q-B | No mis-attribution/echo of injected TTS | 02 | echo protocol | haru_text lines around injects | VALIDATED (rare, mode A only: 1/29 fragment, 0 fact payload; B: 0/4) |
| Q-C | < 2.5 s to content audio w/ phatic | 03 | 10-question battery | content_first medians table | VALIDATED (plain 847ms / phatic 899ms p50; brain round-trip dominant) |
| Q-D | One-voice identity w/ vc_ce7d47c6 | 03 | A/B clip export | `sessions/ab-*.wav` + verdict | CLOSED-SPIKE (2026-12-02) |

**Spike closed 2026-12-02 (reconcile closer R-C):** the spike concluded
with its verdict recorded in-tree (findings.md HOLD @ bdc4f0876) — the
research deliverable is complete. Q-D's DELTA carries no further action:
its substitute-clip caveat cites the spike's own verdict line
("Q-D INVALID-for-GO: substitute ref clip; score sheet PENDING-LISTENERS",
leaf 03 review note) — the A/B question was never answerable with the
clips the rig had, and the production leg that superseded the spike is
the 20261129 haru-voice-leg tree (landed + campaign-fixed; see its
master.md gate closure). No merge to main, per the spike's branch
policy.

Statuses: PENDING | DELTA | VALIDATED. Delta protocol unchanged: the
lesser artifact is updated to reflect the greater.

## Open Questions

- OQ1: Does speech.cpp's `start` `sample_rate` option accept 16000 input
  natively (would remove one resample hop)? `OPEN QUESTION:` verify at 00
  against the live server, record in CA appendix.
- OQ2: Frame-level granularity of ducking — does stopping user-audio feed
  alone (without mute) silence Haru, or does it keep talking from its
  internal text-ahead chunks? `OPEN QUESTION:` measure at 02 T2.
- OQ3: Can `eop_bias` + `backchannel: high` card make Haru mostly phatic
  without degenerating into pure echo? `OPEN QUESTION:` sweep at 02 T3.
- OQ4: Is Haru's model-audio sample stream interruptible mid-utterance by
  the *user* (barge-in against Haru itself, not our duck)? speech.cpp's
  duplex design says it keeps listening every frame; confirm at 02.
- OQ5: M2 Ultra has no NVIDIA; speech.cpp GPU path on Apple Silicon vs
  haru_mlx bf16 (~86 ms measured on M5) — which is faster on M2 Ultra is
  exactly 00's comparison table; no prior assumption.
- OQ6 (post-GO, out of scope here): if integration proceeds, does the
  child-provider home D1(b) require the played-edge C1 marker to ride
  Haru frames — deferred to any future production tree.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Do not re-derive the facts in Contract CE / this Architecture section —
  they were researched 2026-11-28 from: HF `higurashi-ai/Haru-4B` model
  card, `nyosegawa/speech.cpp` docs (`docs/server.md`), HF
  `sakasegawa/Haru-4B-GGUF`, the `haru_mlx` README, and the Bluejay
  voice-landscape note (2026-11-15). Cite them; verify field-level shapes
  live at implementation time (research-gated rule: sources are
  ground truth, plans are sketches).
- meept architecture anchors (read-only context for leaves):
  `internal/voiceframe/frame.go` (C1 JSON frames), `internal/voicechild/
  keys.go` + `cmd/meept-voice` (provider factory from the keys line),
  `internal/voicechild/providers/resample.go` + `Child.SetResampler`
  (existing 24k→16k seam), `internal/voice/AGENTS.md` (QWEN3 TTS WIRE
  CONTRACT, L16@16k pair-socket rule), background brain candidates:
  `loopRun` in `internal/voice` or any OpenAI-compatible endpoint with
  tool calling.
- Host inventory (2026-11-28): socrates V100 32 GB (~28 GB used by
  Bonsai-27B llama-server) — no room for Haru; RTX 3060 12 GB — qwen3-TTS
  :8001 (6.9 GB) + Rumble STT :8000 (1.7 GB). The Mac already runs Silero
  VAD + Smart-Turn ONNX for the voice child
  (`voice.onnx_runtime_lib=/opt/homebrew/lib/libonnxruntime.dylib`) —
  budget CPU headroom in 00's load measurements.
- Expect Haru to be fragile (CE): language drift / repeats / silence
  during duck windows is a *finding about the architecture*, record it
  verbatim with timestamps; do not paper over it.
- The 133 ms budget numbers to beat: speech.cpp measured 60–89 ms/frame on
  M5 GPU; haru_mlx bf16 ~86 ms. M2 Ultra is the unknown → 00's job.
