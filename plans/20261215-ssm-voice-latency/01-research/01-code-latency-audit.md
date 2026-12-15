# Code latency audit - research leaf (read-only)

> **For the implementing agent:** You are a read-only auditor. You write
> exactly ONE report file. Do NOT commit. You do NOT modify any source
> file, do NOT run builds. Use grep/cat/search to read the repo.
> Working directory: /Users/caimlas/git/meept

## Meta

- **Parent:** ../master.md (02-synthesis consumes your report)
- **Scope:** Map every latency-contributing seam in the meept voice
  sidecar and list optimization candidates with evidence.
- **Dependencies:** none
- **Estimated Context:** ~60K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Concurrency Group:** A

## Goal

Produce `REPORT.md` (in your dispatch working dir; the orchestrator moves
it to `plans/20261215-ssm-voice-latency/01-research/01-code-latency-audit-report.md`)
containing:

1. **Measured-seam table**: one row per latency seam with
   file:line, current behavior, measured/estimated cost in ms
   (label `measured` only if a number appears in repo docs/logs/comments;
   otherwise `estimate` + the reasoning).
2. **Optimization candidates**: ranked list. For each: what to change,
   which leg(s) benefit (omni hosted / haru duplex / turn-based cascade),
   expected ms saved, risk, whether it is config-only (a default flip) or
   code work. Include the currently-dead-but-built seams as candidates
   (they may be free wins).
3. **No-SSM-needed wins**: a subsection explicitly separating pure
   plumbing wins from anything requiring a model swap.

## Context (anchor facts - verify each by grep, do not trust blindly)

- Repo layout: `internal/voice/` (daemon side), `internal/voicechild/`
  (child process; `keys.go` decodes the keys frame, `providers/` holds
  STT/TTS providers), `internal/voiceframe/` (frame codec),
  `cmd/meept-voice/` (child main; C3 provider factories),
  `internal/daemon/voice_keys.go` + `voice_wiring.go` (daemon side),
  `internal/voice/haru/` (duplex adapter).
- The full as-built contract is `internal/voice/AGENTS.md` (103K chars -
  grep it for sections, do not read whole). Latency-relevant facts from
  it: SmartTurnMode default 0 = analyzer installed+fed but verdict has NO
  production caller; mode 2 consults verdict at confirm-window expiry.
  DeepgramEndpointMs default 0 = legacy fixed `voice.turn_confirm_ms`
  timer (default 900 ms child-side). Whisper STT legacy path =
  `whisper-cli` exec per utterance, ~350 ms cold start (per docs);
  WhisperServerAddr enables a persistent server. Qwen3 TTS posts to
  `/v1/audio/speech/pcm-stream` with `chunk_size:4` (cloud OpenAI route
  buffers whole utterance, ~1.2 s first byte). ClipPrewarmDelayMs and
  ContextWarmWindowMs exist as deferral/warm knobs (defaults legacy).
  Omni router: `omni_router_timeout_ms` default 400 ms, fails open to
  native. Turn-confirm aggregation: final transcripts within
  turn_confirm_ms aggregate into ONE turn.
- Latency docs that may hold measured numbers:
  `docs/workflows/voice-sidecar.md`, `docs/workflows/haru-leg.md`,
  `docs/workflows/voice.md`, `docs/research/realtime-tts-options.md`,
  `docs/research/voice-audio-path-standards.md`,
  `docs/research/qwen-omni-realtime-wire.md`,
  `docs/research/gemini-live-wire.md`, and the meept-development skill
  reference `voice-latency-live-probing` lives OUTSIDE the repo (skip it).
- Also check `voice.turn_confirm_ms` resolution chain
  (`voice.ResolveProfile`), filler clip cache warm path, and the
  played-edge drain watch (deliberately NOT a latency seam - it gates
  floor release, not first audio).

## Tasks

| Task | Objective | Verify |
|------|-----------|--------|
| R1 | Grep-confirm each anchor above; record file:line for: SmartTurn verdict non-call, DeepgramEndpointMs legacy branch, whisper-cli exec spawn, qwen3 pcm-stream chunk handoff, omni router timeout, turn_confirm_ms aggregation | each row cites `path:line` grepped TODAY |
| R2 | Trace first-audio critical path per leg class: cascade (mic->STT final->dispatch->LLM first token->say synth->first PCM), omni hosted (mic->child->hosted session->audio back), haru (duck/inject choreography). Note every serialization point | path diagram in report |
| R3 | Read the latency docs listed; extract every MEASURED ms number with its source file + date context | number -> source table |
| R4 | Write REPORT.md per Goal structure | file exists, every claim has file:line or URL, OPEN QUESTION: markers for unverifiable items |

## Self-Verification Checklist

- [ ] Every table row has a grep-confirmed file:line (grep them again
      before finishing; do not trust your first pass)
- [ ] No source file modified (`git status --short` shows only REPORT.md untracked)
- [ ] Estimates labeled estimate; measured labeled with source
- [ ] OPEN QUESTION: used where a number could not be grounded

## Completion Report Format

1. REPORT.md absolute path
2. Seam count + top-3 candidates one line each
3. Deviations: none / list
