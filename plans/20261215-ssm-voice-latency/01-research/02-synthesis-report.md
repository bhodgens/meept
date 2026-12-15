# Synthesis - SSMs and voice call response latency (02-synthesis-report)

> Research output artifact, not a dispatchable leaf. **Budget:** inherited from its brief. Do NOT commit - the orchestrator handles all git operations.


**Date:** 2026-12-15
**Leaf:** `plans/20261215-ssm-voice-latency/01-research/02-synthesis.md`
**Inputs (all REVIEWED):**

- Report 01 - `plans/20261215-ssm-voice-latency/01-research/01-code-latency-audit-report.md` (cited as "report 01, row N" / "report 01 §2.1")
- Report 02 - `plans/20261215-ssm-voice-latency/01-research/02-ssm-landscape-report.md` (cited as "report 02 §N")
- Report 03 - `plans/20261215-ssm-voice-latency/01-research/03-model-scan-report.md` (cited as "report 03 §N")

Every number below is carried from one of the three reports with its
provenance label (measured / estimate / vendor-claimed). No new numbers
were added in this synthesis.

---

## S1. Owner question: are SSMs useful for meept voice call response latency?

**No - not for response latency.** The cited measurements show SSMs
1.9x slower on TTFT and 1.1x slower on TPOT than tuned transformers at
exactly meept's operating point (short <8K-token turns, batch 1,
consumer GPU; ISPASS 2026, arXiv 2507.12442, report 02 §2a), and
meept's own voice loop is not brain-decode-bound: haru's frame loop has
4.4x headroom and ~850 ms median question-end-to-first-audio with the
CURRENT models (report 02 §2c). The SSM advantage (constant state,
flat TPOT) only materializes at ~32K+ context, which a sub-minute
voice turn never reaches (report 02 §2). **The only SSM experiments
with a plausible payoff are capacity and memory, not speed:** (a) a
Granite-4.0-H-Tiny (7B total, 1B active, Apache-2.0, vLLM 0.10.2)
concurrent-calls trial on socrates/borg, whose hypothesis must be
"more calls per host", not "faster answers" (report 02 §4, cascade
verdict); and (b) long-call state without KV recycling, which meept
already manages by policy (haru recycles at `max_seconds: 600`,
report 02 §2b). This matters because the actual latency budget is
dominated by wait-state plumbing, not model decode - see S2. The one
SSM-adjacent duplex option worth a spike is LFM3-Audio-2B +
llama.cpp `/v1/realtime` (GGUF, tool calling, 73-183 ms first reply
audio on GPU, community-measured) - but it is turn-taking, not true
full-duplex, and it substitutes for STT/TTS legs or a second duplex
engine, not a faster brain (report 02 §3, §4).

---

## S2. Where the latency actually goes

Cascade first-audio critical path (report 01 §2.1, seam rows cited):

| # | Seam | Report 01 row | Cost |
|---|------|---------------|------|
| 1 | Whisper endpoint wait (trailing-silence energy gate) | row 1 | ≥500 ms **measured** |
| 2 | whisper-cli exec per utterance (cold start) | row 2 | ~350 ms **measured** |
| 3 | turn-confirm aggregation window | row 6 | +900 ms **measured** default |
| 4 | mic-hold re-arms (up to 2) | row 7 | +450 per re-arm, up to +900 **estimate** (frequency unmeasured) |
| 5 | LLM TTFT (pinned voice endpoint) | row 17 | 300-600 **estimate** (external-bar) |
| 6 | per-sentence supervisor gate (installed) | row 15 | 400 ms **measured** budget, serializes with TTFT before sentence 1 |
| 7 | TTS first audio (qwen3 pcm-stream) | row 10 | ~370 ms **measured** |

Omni and haru inherit the same shape: omni re-aggregates an
ALREADY-final hosted turn behind the same 900 ms window (+900 stacked,
row 19) plus the router budget (up to +400, row 18); haru stays muted
until the ENTIRE say stream drains (row 23), so it inherits the
cascade TTS first-audio cost plus full utterance duration, with a
2.6 s duck cap (row 22).

**The top terms are wait-state plumbing, not model decode.** The three
wait terms (endpoint 500 + confirm 900 + re-arms up to 900) plus the
supervisor's 400 sum to 1,800-2,700 ms of pure waiting before the LLM
even sees a complete turn, versus roughly 670-970 ms of actual model
work (TTFT estimate + TTS first audio). Consistent with this, the SSM
report independently concludes "the budget slack is not sitting in LLM
decode" (report 02 §2c), and the model-scan shows the biggest model-side
residue is TTS first audio, already at 0.37 s on the shipped pcm-stream
route (report 03 §3). Conclusion: plumbing flips (S3) come before any
model swap (S4).

---

## S3. Ranked merged action list

Merged from report 01 §3 ranks + report 03 §6 cross-leg table.
Config-only free wins first. Type = config / code / ops.

| Rank | Action | Legs | Expected ms | Risk | Config-vs-code | Evidence |
|------|--------|------|-------------|------|----------------|----------|
| 1 | Flip `whisper_server_addr` to a resident whisper.cpp server (dead-but-built, wired end-to-end) | cascade | ~350 per utterance **measured** saving | low (exec path untouched, opt-in) | config (plus running the server) | report 01 rows 2-3, rank 1 |
| 2 | Wire `deepgram_endpoint_ms` (>0) + Deepgram Flux eager EOT on phone legs; stage paired fixtures first | cascade (phone) | up to the confirm window per turn, 0-500 **estimate**; vendor-claimed ~260 ms EOT p50, independent Speko 773 ms | medium (needs fixtures; Nova-3→Flux WER regression must be A/B'd, 12.8% vs 11.0% streaming) | config | report 01 row 4 + rank 4; report 03 §2.3 pick 1, §6 |
| 3 | Flip `smart_turn_mode: 2` (ONNX analyzer already in tree; paired hesitation fixtures are the gap) | cascade | replaces part of the confirm wait with a real verdict; bounded to one defer re-arm | medium (fixtures before production; startup cost for ONNX load) | config | report 01 rows 5+8, rank 3 |
| 4 | Enable `context_warm: true` | cascade | LLM TTFT reduction **estimate**, provider-dependent, unmeasured in-repo | low (fail-silent, never starts a turn) | config | report 01 row 26, rank 7 |
| 5 | Lower `omni_router_timeout_ms` or pin `omni_router: native` for low-risk employees | omni (director/auto) | up to 400 worst case **measured** budget | low (fail-open already bounds it) | config | report 01 row 18, rank 6 |
| 6 | Verify supervisor-gate posture: keep the gate off where ConnectSentences is wanted, or accept the 400 ms deliberately | cascade | 0-400 per turn | low | config (verify) | report 01 rows 15-16, rank 9 |
| 7 | Keep one haru engine instance warm (pool already supports MaxInstances>1) | haru | avoids in-call model boot (seconds-scale **estimate**) | low | config/ops | report 01 row 24 + §3.1 |
| 8 | Shrink `turn_confirm_ms` (900 → 300-400) ONLY after rank 2 or rank 3 provides a turn-completeness backstop | cascade + omni (S19 stacking) | up to 500-600 per turn | medium - shrinking blind re-fragments breath-pause turns | config | report 01 row 6, rank 2 |
| 9 | Skip re-aggregation of hosted finals that are already turn-confirmed (`omni_final` out of `accumulateFinal`) | omni | ~900 stacked wait per hosted turn **estimate** | medium - touches C-O4 parity pin, needs a completeness flag | code | report 01 row 19, rank 5 |
| 10 | Sentence-1 prefetch / first-clause split synth | cascade | kills the largest single term when cloud TTS is active (TTFB 1,610-2,770 ms **measured**, row 11); ~0 on qwen3 route | medium (clause prosody) | code | report 01 rows 11+14, rank 8 |
| 11 | Haru resume before full drain (closeDuck on first-audio start + short tail) | haru | unmute earlier by (utterance duration - first audio) **estimate** | high - breaks the C1 played-edge posture; risks talking over the caller | code | report 01 rows 22-23, rank 10 |

Sequencing note: rank 8 is deliberately gated behind ranks 2-3; ranks
9-11 are code and out of the config-flip probe plan in S6.

---

## S4. Model-swap menu per leg (for owner selection, not auto-approved)

From report 03 (§2.3, §3.2, §4.1, §5.1, §6). Each row: candidate,
expected delta, integration cost.

| Leg | Candidate | Expected delta vs current | Integration cost | Notes |
|-----|-----------|---------------------------|------------------|-------|
| STT (hosted) | Deepgram Flux eager EOT on the existing seam | 0 to -500 ms/turn (vendor-claimed ~260 ms EOT vs 500 ms fixed) | lowest (selector `deepgram_endpoint_ms` already exists, default 0) | accuracy A/B required (report 03 §2.3) |
| STT (local streaming) | Nemotron 0.6B en via `nemo-speech serve` | kills cold start (~0.5-2 s) + adds partials (feeds context_warm, partial-driven barge-in) | medium (Go WS client + sidecar) | endpointing still external; VRAM coexistence on 3060 untested (report 03 §2.3) |
| TTS | Stay on qwen3 pcm-stream + reference-latent caching + idle-box `chunk_size` A/B | 0.37 s → ~0.15-0.25 s plausible (vendor-claimed upper bounds) | near-zero | keeps `vc_ce7d47c6`, zero re-clone (report 03 §3.2) |
| TTS (alternate) | ZONOS3-Mini MLX on the owner Mac | <150 ms TTFC vendor-claimed, unproven locally (~2-3x vs current) | medium + re-clone + fidelity A/B | thin adapter; re-clone identity is an open question (report 03 §3.2) |
| TTS (fallback) | Kyutai Pocket TTS | ~35 ms first chunk, independent, CPU-only | same cost class as ZONOS3 (re-clone + adapter) | best *measured* sub-100 ms (report 03 §3.2) |
| Omni (hosted) | OpenAI gpt-realtime as third vendor | unknown until probed | low-medium (wire family matches frozen adapter contract) | hedge vs Gemini/Qwen outage; no official latency number (report 03 §4.1) |
| Omni (self-host hedge) | Ultravox Realtime | unknown | medium | only hosted+open-weight candidate; Inworld acquisition continuity risk (report 03 §4.1) |
| Duplex (local) | Sophon-Realtime v2 on the owner Mac (MLX) as *evaluation* | ~1.1 s first answer on Mac vendor-quoted; strictly more capable than phatic-only Haru | high (29B serving, new leg semantics) | else keep Haru-4B and borrow its backchannel-suppression ideas at zero cost (report 03 §5.1) |
| Duplex (SSM-adjacent, from report 02) | LFM3-Audio-2B + llama.cpp `/v1/realtime` | 73-183 ms end-of-question to first reply audio (community-measured, GPU) | spike-class | turn-taking, NOT full-duplex; whether it reproduces Haru's backchannel behavior is open (report 02 §3-§4) |

Excluded by evidence: local Qwen3-Omni (145.7 s TTFA repo-measured,
report 03 §4); Higgs Audio v2 (~650 ms TTFB, worse than current 0.37 s,
report 03 §3.1); Moshi/Unmute/MiniCPM-o/GLM-4-Voice/Step-Audio 2
(report 03 §4-§5 "not picked"); any SSM brain swap (report 02 §4
verdicts).

---

## S5. Consolidated OPEN QUESTIONs (21, from all three reports)

| # | Open question | Source | Measurement/probe that closes it |
|---|---------------|--------|----------------------------------|
| 1 | Haru engine cold-boot wall time (~10.2 GB GGUF) - no ms number in-repo | report 01 §4 | timed boot on the spike rig: kill engine, Acquire, stopwatch to first frame loop |
| 2 | LLM TTFT on the pinned voice endpoint (300-600 is an external-bar estimate) | report 01 §4, row 17 | instrument dispatch→first-token in the talk loop over N live turns; report median/p95 |
| 3 | Context-warm TTFT saving - no before/after measurement exists | report 01 §4, row 26 | A/B `voice.context_warm` on/off in scratch, same prompt set, delta TTFT |
| 4 | Qwen3 pcm-stream first audio on the CURRENT server state (0.37 s is from the 2026-11-18 probe; chunk-size probe ran under contention) | report 01 §4, row 12 | re-run the first-audio + chunk_size 1/2/4 probe on an idle socrates server |
| 5 | Actual frequency of mic-hold re-arms in live calls (constants in code, no telemetry aggregate) | report 01 §4, row 7 | add a counter log line, aggregate over N calls (log-only, no behavior change) |
| 6 | Any community RWKV-7 fine-tune doing reliable tool calls at ≤3B | report 02 §1.2 | periodic HF sweep; deprioritize unless the capacity trial needs a pure-SSM fallback |
| 7 | LFM3-Audio-2B can reproduce Haru's continuous listen-and-backchannel behavior | report 02 §4 | spike: run `/v1/realtime` against a barge-in script; score backchannel/stop behavior vs Haru |
| 8 | Flux EagerEndOfTurn gap on meept telephony audio + Nova-3→Flux WER regression acceptability (Speko 12.8% vs 11.0%) | report 03 §2.3 | paired-fixture replay: recorded telephony audio through Flux with eager EOT; WER + EOT-gap histograms vs Nova-3 |
| 9 | Nemotron VRAM coexistence with qwen3-tts on the 3060 never load-tested | report 03 §2.3 | load both on the 3060, run concurrent synthetic load, watch VRAM/latency |
| 10 | Azure MAI-Transcribe-2 EOT row missing from Speko | report 03 §2.2 | skip unless hosted-STT A/B fails; then probe Azure directly or wait for Speko row |
| 11 | ZONOS3-Mini independent first-audio on Apple Silicon (M2 Ultra unmeasured; <150 ms is M3-Air vendor-claimed) | report 03 §3.2 | install the MLX server on the Mac :8003 box, measure TTFC on the standard prompt set |
| 12 | ZONOS3/Pocket re-clone reproduces `vc_ce7d47c6` speaker identity | report 03 §3.2 | locate the preserved reference WAV (repo doc §2.2), re-clone, blind A/B fidelity |
| 13 | gpt-realtime voice-to-first-audio on a US-West → Denver path | report 03 §4.1 | probe: OpenAI realtime WS from the owner network, 50-turn TTFA histogram |
| 14 | Ultravox: independent hosted latency number, per-checkpoint license, and self-host VRAM for v0.7 | report 03 §4 + §4.1 | hosted probe: Ultravox realtime WS from the owner network, 50-turn TTFA histogram; read HF card licenses; dry-run the checkpoint on the V100 32G |
| 15 | Step-Audio 2 mini measured VRAM + TTFA | report 03 §4 | deprioritized - not picked; only if hosted omni A/Bs all fail |
| 16 | GLM-4-Voice current license terms | report 03 §4 | read current HF card; deprioritized (2024-era, no realtime wire) |
| 17 | MiniCPM-o current license | report 03 §4 | read current card; deprioritized (duplex TTFS unresolved upstream) |
| 18 | Moshi/moshika per-checkpoint licenses | report 03 §5 | read each checkpoint card; deprioritized (not picked) |
| 19 | Haru-4B checkpoint license | report 03 §5 | read the higurashi-ai card; needed only if Haru ships beyond owner use |
| 20 | borg R9700 VRAM size (gates the 32 GB 4-bit Sophon build) | report 03 §5 | `rocm-smi`/lspci on borg, one command |
| 21 | Sophon-Realtime v2 latency on the owner's M2 Ultra + RSS headroom next to the MLX :8003 server | report 03 §5.1 | offline MLX build pilot on the Mac; measure stop→first-word and co-residency RSS |

---

## S6. Recommended next step: a measurement/probe plan (NOT implementation)

Goal: put measured numbers on the S2 chain and de-risk the S3 config
ranks before any dispatch. Order matters - fixtures and baselines
first.

**Phase A - baselines (no config flips):**
1. Instrument first-audio latency end-to-end: log question-end →
   first PCM per leg with per-seam stamps matching report 01 §2.1
   (endpoint wait, exec/decode, confirm expiry, TTFT, supervisor,
   TTS first audio). Metric: median + p95, N≥20 calls. This closes
   open questions 2 and 5 and gives the A/B yardstick for everything
   below.
2. Re-probe qwen3 first audio + `chunk_size` on an idle server
   (closes OQ 4; report 01 row 12 says keep 4 unless the idle probe
   says otherwise).

**Phase B - scratch config flips (one at a time, A/B against Phase A):**
3. `whisper_server_addr` flip in a scratch config; A/B the ~350 ms
   saving claim (report 01 rank 1). Accept if p95 first-audio drops by
   ≥300 ms with no accuracy regression on the fixture set.
4. Paired fixtures for Deepgram Flux eager EOT + smart-turn mode 2
   (the fixtures gap in report 01 ranks 3-4; closes OQ 8). Replay
   recorded telephony audio before touching any live config.
5. `context_warm: true` A/B (closes OQ 3). Accept only on measured
   TTFT delta; it is fail-silent so "no crash" proves nothing.
6. `omni_router_timeout_ms` shrink A/B on omni (report 01 rank 6).

**Phase C - hardware probes (parallel, cheap):**
7. Haru cold-boot timing (OQ 1) and a warm-instance trial (S3 rank 7).
8. borg VRAM one-liner (OQ 20) and the Nemotron-on-3060 coexistence
   load test (OQ 9) - both gate later model-swap choices in S4.

**Explicitly NOT in this step:** any code change (S3 ranks 9-11), any
model download/swap (S4), any live-traffic config change on production
configs. The SSM capacity trial (Granite-4.0-H-Tiny concurrency, S1)
is a separate follow-on probe plan and is explicitly a
calls-per-host experiment, not a latency one.

---

## Self-verification

- One file written: `02-synthesis-report.md` in this directory; no
  commits, no source modifications.
- Every number carries provenance (measured / estimate /
  vendor-claimed) and a report row/section pointer; no new numbers
  introduced.
- S1 verdict is an honest negative (NO for latency) per report 02 §2
  and §4; NO-GO on the SSM brain swap stands.
- OPEN QUESTION table consolidates 5 (report 01 §4) + 2 (report 02
  §1.2, §4) + 14 (report 03 §§2-5) = 21 rows, each with a closing
  probe.
