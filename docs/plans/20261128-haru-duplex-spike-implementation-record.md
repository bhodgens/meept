# Haru-4B Duplex-Front Spike — Implementation Record

Tree: `docs/plans/20261128-haru-duplex-spike/` (4 leaves, sequential).
Executed 2026-11-28 → 2026-11-29 on branch `plan/haru-duplex-spike`
(worktree `.hermes/worktrees/haru-duplex-spike`). Branch policy per the
plan: NO merge to main; findings are the deliverable; worktree kept until
the owner says otherwise.

## Per-question answers

| Q | Question | Verdict | Evidence (verified by orchestrator) |
|---|----------|---------|--------------------------------------|
| Q-E | M2 Ultra sustains 133 ms loop | YES — GO | F16 paced p50 133.3 / p95 134.7 ms over 600 s (n=4480, recomputed from `sessions/00-f16-10min.csv`); burst compute p50 29.7 ms = 4.4x headroom; RSS flat; commit 8d84b3695 |
| Q-A.1 | Observe both text streams | YES | 33 live traces; CC schema byte-exact; commit 3c45efdc4 |
| Q-A.2 | Duck Haru cleanly | YES with caveat | speech resumed 13/13; ducks ≥130 frames cause repetition loops (recorded, not fixed) |
| Q-A.3 | Inject content | YES (mode B) | speaker_mix deterministic, 31–45-frame un-duck; user_stream reacts-but-never-relays (0/29 relayed the fact) |
| Q-B | Injected audio echoed? | Rare, mode A only | 1/29 echoed the year fragment; 0 fact payload; 0 attribution ("you said X"); mode B 0/4 |
| Q-C | < 2.5 s to first content audio | PASS | plain p50 847 ms / phatic p50 899 ms (p95 1438/1039) — recomputed from the 20 raw bundle JSONLs; waterfall: brain 467 + TTS first chunk 432 = 899 exactly; dominant term = brain round-trip; phatic coverage audible in 6/10 phatic runs |
| Q-D | One-voice identity | UNANSWERED this session | A/B exports prepared (9 clips) but INVALID-for-GO: Haru side used substitute ref `voice/me.wav` (real `vc_ce7d47c6` reference audio consent-blocked on socrates); score sheet `03-score-sheet.md` PENDING-LISTENERS |
| OQ2 | Zero-feed silences Haru? | NO | 1/3 kept talking; mute is required |
| OQ3 | eop_bias / backchannel | +0.5 best | shipped 0.0 defers language; −0.5 truncates |
| OQ4 | Barge-in against Haru | works | `oq4-3`: injection aborted 218 ms in; preconditions: mute_only duck mode + looped fixture |

## Overall verdict: HOLD

D1 criteria require ALL of Q-A..Q-E answered GO. Q-A, Q-B, Q-C, Q-E are
answered with GO-quality evidence; Q-D is unanswerable until the real
`vc_ce7d47c6` reference clip is locally available. HOLD is therefore the
correct tree outcome. findings.md names exactly what flips HOLD→GO
(drop the reference wav, re-run T5/T6 listening) and what would falsify
GO (Haru fragility: temperature ≤0.15 collapses to silence; long ducks
cause repeat loops; phatic drift into radio-show patter mid-question).

## Completion tracking

| Leaf | Status | Commit |
|---|---|---|
| 00 feasibility | REVIEWED (gate GO, user-approved 2026-11-28) | 8d84b3695 |
| 01 observability | REVIEWED | 3c45efdc4 |
| 02 duck/inject bridge | REVIEWED | 4a287b500 |
| 03 eval + findings | REVIEWED | bdc4f0876 |
| Implementation record (this doc) | COMPLETE | (this commit, on plan branch) |

Completion: 100% of leaf work executed and reviewed; tree verdict HOLD
recorded in `scripts/haru_spike/findings.md`.

## Orchestrator recomputes (Phase 4 math-oracle rule)

- Leaf 00: paced p50/p95/p99 from raw CSV — matched report exactly.
- Leaf 02: content_first 624 ms, brain 249 ms from canonical trace — exact.
- Leaf 03: totals p50 847 (plain) / 899 (phatic) from 20 raw bundles — matched
  (report used interpolated median; both definitions pass 2.5 s by >2.5x).

## Deviations and rulings (all recorded in PREP-FINDINGS.md)

- No physical mic on this Mac Studio: WAV/synthetic sources throughout;
  real-mic run needs only `--mic-device N`.
- Rumble STT host ruled out of probe scope (consent); user_partial
  synthesized (`rumble-synth-fixture`), flagged in every trace.
- `vc_ce7d47c6` reference clip not extractable (consent) → Q-D substitute
  clip, INVALID-for-GO flag.
- Q-D Haru-side mechanism invented (repeat-exactly dialogue card; ~15 takes
  for 3 clean verbatims — CE fragility documented).

## Discovered issues worth filing (owner decision)

1. Haru temperature ≤0.15 = deterministic full silence (CE collapse class).
2. ≥130-frame duck → repetition loop (limits how long the brain may think).
3. user_stream injection: Haru reacts to paralinguistic cues but never
   relays facts — content must ride speaker_mix (or the fact is lost).
4. `RumbleLoopbackAddr` (127.0.0.1:8091, internal/config/schema.go:5912)
   collides with the spike's Haru port on any future co-resident setup.

## Reproducibility

`scripts/haru_spike/findings.md` §reproducibility footer: server command,
card hashes, model sha256, branch tip, pip freeze. Weights:
`~/.cache/haru-gguf/{Haru-4B-F16.gguf, Haru-4B-Q8_0.gguf}` (outside repo).
