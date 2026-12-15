# SSM landscape scan - research leaf (web)

> **For the implementing agent:** You are a read-only researcher. You
> write exactly ONE report file. Do NOT commit. You do NOT modify any
> source file, do NOT commit. Working directory: /Users/caimlas/git/meept
> (you may grep the repo for context but your deliverable is the web scan).

## Meta

- **Parent:** ../master.md
- **Scope:** State space models (SSM = a sequence-model family - Mamba,
  Mamba-2, RWKV, xLSTM, and hybrids like Liquid LFM2 - that replace
  transformer attention with a fixed-size recurrent state, giving O(1)
  per-token cost and constant KV memory) - can one serve as the dialogue
  brain of the meept voice sidecar TODAY, and would it cut call response
  latency?
- **Dependencies:** none
- **Estimated Context:** ~70K
- **Budget:** wall 30m | tool calls 60 | thinking full
- **Concurrency Group:** A

## Goal

Produce `REPORT.md` (orchestrator moves it to
`plans/20261215-ssm-voice-latency/01-research/02-ssm-landscape-report.md`):

1. **Family survey**: Mamba/Mamba-2, RWKV (v6/v7), xLSTM, LFM2 (Liquid:
   hybrid conv + gating), any 2025-2026 newcomers. Per family: whether a
   production-servable open-weight model exists, sizes available,
   inference stacks (llama.cpp support status, MLX, vLLM), tool-calling
   support, license.
2. **Latency mechanism analysis**: WHERE an SSM would and would not cut
   voice latency. Distinguish: (a) time-to-first-token on a short voice
   turn (prefill is small anyway - KV cache growth is NOT the voice
   bottleneck for <1 min turns), (b) long-call degradation (KV growth
   over a 10+ min call - this IS where SSM state helps), (c) on-device
   decode speed (M-series + the socrates V100/3060 hosts). State plainly
   if the honest answer is "SSMs do not help the dominant latency terms."
3. **Duplex/streamed speech**: SSM-adjacent speech models (Moshi's
   Mimi/SsocialAmplif..., streaming speech-to-speech with recurrent
   states, Kyutai work, any Mamba-audio). What exists as a runnable
   duplex model today.
4. **Verdict per meept leg class**: hosted omni (SSM irrelevant? the
   brain is hosted), haru duplex (Haru-4B - what is it, could an SSM
   replace it), turn-based cascade (LLM swap candidate - is there an SSM
   with competitive quality + tool calling at <=8B today?).

Every claim carries a URL. Unverifiable claims carry the literal marker
`OPEN QUESTION:`. All dates on release/claim claims.

## Context (meept facts you need)

- meept is a Go agent daemon; voice sidecar is `cmd/meept-voice` (see
  `internal/voice/AGENTS.md`, grep only). Local models serve via
  llama.cpp and an MLX clone server (`:8003`); tool calling goes through
  the daemon's LLM client layer.
- Existing model roster includes Liquid LFM2 variants (the owner already
  picked Liquid d1-3B as the voice supervisor decision model). Local
  voice hardware: Mac Studio class host + socrates (V100, RTX 3060) +
  borg (R9700, Strix Halo iGPU) via the jobd broker.
- The question is LATENCY (call response time), not quality benchmarks.

## Tasks

| Task | Objective | Verify |
|------|-----------|--------|
| W1 | Survey the 4+ families: servable models, stacks, licenses (GPL/AGPL OK as subprocess deps, never linked into shipped binaries - owner rule) | URL per model |
| W2 | Latency mechanism analysis (prefill vs decode vs state growth vs on-device speed); name the dominant voice-latency terms and say whether SSMs touch them | reasoning cites numbers (prefill sizes, ms/token figures with URLs) |
| W3 | Duplex/streamed speech SSM-adjacent scan (Moshi/Kyutai, streaming STT/TTS with recurrent state) | URL per item |
| W4 | Verdict per leg class: SSM useful / not useful / OPEN QUESTION | one paragraph each |
| W5 | Write REPORT.md | structure matches Goal |

## Self-Verification Checklist

- [ ] Every model claim has a URL; every dated claim has a date
- [ ] The "does not help" case is stated plainly if that is the finding
- [ ] Licenses checked (owner rule: no GPL/AGPL linked into shipped binaries)
- [ ] No source file modified

## Completion Report Format

1. REPORT.md absolute path
2. One-line verdict per leg class
3. Deviations: none / list
