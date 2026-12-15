# SSM voice latency — research + optimization plan (master)

Status: ACTIVE (research phase dispatched 2026-12-15)
Owner ask (2026-12-15): research state space models (SSMs) for the meept
voice sidecar; are they useful for call response latency? Review the code
for optimizations, look online for options and better models, across all
three leg classes: hosted omni (gemini/qwen speech-to-speech), local
duplex (Haru-4B), turn-based cascade (STT -> LLM -> TTS). Use subagents.

## Approach

Research-gated shape (hierarchical-planning skill, research leaves swap
TDD for verification). Phase 0 = three parallel read-only research
leaves. Their reports synthesize into a decision doc. NO-GO on SSMs is a
valid completion (owner accepts honest negatives). NO implementation
dispatch before the owner reads the synthesis. Any adoption work later
gets its own tree.

## Architecture / leg classes (frozen terms)

- **hosted omni**: gemini live / qwen omni realtime speech-to-speech;
  brain is hosted; `omni_router_timeout_ms` 400 ms fail-open selector.
- **local duplex (haru)**: Haru-4B via speech.cpp engine pool riding the
  cascade pipeline (duck/inject choreography, L16@16k only).
- **turn-based cascade**: STT (deepgram cloud / whisper.cpp local,
  finals-only) -> employee LLM -> TTS (qwen3 pcm-stream local clone /
  openai cloud), gated by `voice.turn_confirm_ms` aggregation.

## Interface contracts between leaves

- Each research leaf writes exactly ONE file: its `-report.md` in
  `plans/20261215-ssm-voice-latency/01-research/` (see per-leaf names).
- Report contract: every latency/model claim carries `file:line` (code
  leaf) or URL (web leaves); estimates labeled `estimate`; vendor
  numbers labeled `vendor-claimed`; unverifiable facts carry the literal
  string `OPEN QUESTION:`; no source file modified by any leaf.
- 02-synthesis consumes all three reports; it must NOT re-derive facts
  the reports already grounded.

## Child document index

| Doc | Type | Est. context | Dependencies | Group |
|-----|------|--------------|--------------|-------|
| 01-research/01-code-latency-audit.md | research leaf (code) | 60K | none | A |
| 01-research/02-ssm-landscape.md | research leaf (web) | 70K | none | A |
| 01-research/03-model-scan.md | research leaf (web) | 70K | none | A |
| 02-synthesis.md | research leaf (docs) | 40K | all three reports | B |

## Execution Budgets

| Leaf | wall | tool calls | thinking | gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-code-latency-audit | 25m | 80 | full | none |
| 02-ssm-landscape | 30m | 60 | full | none |
| 03-model-scan | 30m | 60 | full | none |
| 02-synthesis | 15m | 20 | full | none |

Children run under the no-progress stall watchdog; wall budgets are p50
sizing, orchestrator stall-steers at 1.5x. No embedded long sweeps.

## Dispatch protocol

1. Dispatch Group A: all three research leaves in ONE parallel
   delegate_task wave (read-only; each writes only its report).
2. Digest each report in-session as it returns; verify spot claims
   (re-grep one file:line per report, re-open one URL per web report).
3. Hard owner gate: present the synthesis verdicts to the owner. STOP.
   No build/adopt dispatch without owner approval.
4. On approval, author implementation leaves for the approved subset
   (this master gains those branches THEN; test-gate leaves added only
   if code work is approved).

## Completion Tracking Table

| Doc | Status |
|-----|--------|
| 01-research/01-code-latency-audit | COMPLETE (report committed) |
| 01-research/02-ssm-landscape | COMPLETE (report committed) |
| 01-research/03-model-scan | COMPLETE (report committed) |
| 02-synthesis | REVIEWED (2026-12-15; verdict NO for SSM response latency; awaiting owner gate on S6 probe plan) |

## Integration Test Plan

Research tree: no code gates. Verification = citation resolution
(every file:line greps, every URL opens), plus the orchestrator
recomputing ONE number per report by hand (math oracle at research
scale). The synthesis doc's per-leg verdict tables must cite report
rows, never new unsourced numbers.

## Coding Conventions

Docs-only tree: plain markdown; claims cite `file:line` or URL; estimate
/ vendor-claimed / OPEN QUESTION labels as defined in Interface
Contracts.

## Review Checklist

- [ ] Each report exists at its contract path and spot-verified claims
      resolve (one grep per code claim, one URL open per web claim)
- [ ] Synthesis cites report rows, never new unsourced numbers
- [ ] No source file modified by any leaf (git status clean of edits)

## Test Gate

Research tree - no code, no test-gate leaves. Verification per
Integration Test Plan below.

## Open Questions

- Does any servable SSM today beat a transformer LLM on time-to-first-
  token for short voice turns, or only on long-call state growth?
  (02-synthesis answers from 02-ssm-landscape-report.)
- Are repo-documented verdicts (parakeet/qwen3-asr/nemotron reviews)
  still current against the latest streaming model releases?
  (03-model-scan re-dates them.)

## Notes

- Repo latency docs already on disk (01 and 03 must cite, not
  re-litigate): docs/research/parakeet-tdt-v3-seam-review.md,
  qwen3-asr-06b-review.md, nemotron-35-asr-review.md,
  rumble2flash-review.md, realtime-tts-options.md,
  qwen-omni-realtime-wire.md, gemini-live-wire.md,
  voice-audio-path-standards.md.
- Known dead-but-built seams (candidates for free wins): SmartTurn
  verdict (mode 0 = no production caller), DeepgramEndpointMs (default
  0), WhisperServerAddr (persistent server off), ClipPrewarmDelayMs /
  ContextWarmWindowMs (legacy defaults), cloud TTS keep-alive split.
