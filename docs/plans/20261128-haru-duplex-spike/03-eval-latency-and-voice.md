# 03 — Latency Budget + Voice-Identity Evaluation (Q-C, Q-D) — Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf —
> the measurement pass that turns 02's working rig into numbers and a
> verdict-ready findings document. Do ALL tasks below. Do NOT commit — the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. After writing a file, do NOT read it back — write once and
> stop. Report what you built, files touched, measured tables, and any
> deviations.

## Meta

- **Parent:** ../master.md (Goal table Q-C/Q-D; Contracts CB–CE)
- **Scope:** With the 02 bridge (best mode) running: (1) Q-C — a
  10-scripted-question battery measuring felt end-to-end latency to first
  CONTENT audio, with and without phatic coverage, against the < 2.5 s
  target; (2) Q-D — a perceptual A/B of Haru-with-`vc_ce7d47c6`-clip vs
  qwen3-TTS-with-`vc_ce7d47c6` exported to wav files; (3) collate
  everything into `findings.md` answering Q-A..Q-E.
- **Dependencies:** 02 COMPLETE (02-answers.md names the working mode;
  00/01 artifacts reused)
- **Estimated Context:** ~80K
- **Concurrency Group:** D

## Goal

Deliver `scripts/haru_spike/findings.md` — the spike's primary output, the
document the owner reads to decide GO / HOLD / NO-GO on the
duplex-front architecture (and whether to ever promote the rig to tracked
`scripts/` per Decision D1). Every claim in findings.md cites a measured
artifact from leaves 00–02 or a NEW artifact produced here (03-* files).

## Context

- Q-C chain (master Goal table, verbatim): mic → Haru frame → duck →
  background agent (meept `loopRun` or the 02 probe brain) → qwen3-TTS
  audio → user. Target: **< 2.5 s to first CONTENT audio WITH phatic
  coverage during the wait**. The trace kinds make this mechanical:
  content-latency = `content_first.t − brain_start.t` plus the
  question-end→brain_start gap (the trigger path) — define the exact
  interval in the methodology section and use it consistently.
- Felt latency ≠ pipeline latency: measure both (user-perceived start of
  content = when injected audio reaches the speaker; in `user_stream`
  mode add Haru's re-voicing if it reacts — count that as coverage, not
  content).
- Q-D mechanic: Haru voice = reference clip (3 s–3 min) via
  `--add-voice me=me.wav` — the SAME cloning trick as PersonaPlex; the
  qwen3 clone is the SERVER-side reference behind voice id
  `vc_ce7d47c6` (no reference audio rides the TTS request per CD). If 00
  used a substitute clip (its T3 flag), LOCATE the real `vc_ce7d47c6`
  reference first (ask the orchestrator; it lives in the tts service's
  voice store / `$MEEPT_HOME`), because Q-D is meaningless otherwise.
- The A/B test is perceptual, run by HUMANS (owner + ≥ 2 listeners):
  blind-ish clips, verdict scale same/near-same/distinguishable/
  obviously-different; the implementer PREPARES the clips and the score
  sheet — the orchestrator administers listening (spike: no automated
  speaker-similarity gate; an optional embedding-distance check via any
  speaker-verification model is a bonus row, clearly labeled estimate).

## Verified Anchors

- `scripts/haru_spike/02-answers.md` - names the mode(s) that worked (evaluate those)
- `scripts/haru_spike/bridge.py` - extension point: scripted-question mode + `content_first` emit (01 exposed the kind in CC; wire it here if 02 left it stubbed)
- `sessions/01-skew.md` + `sessions/02-*.jsonl` - clock/trace validity for latency math
- `scripts/haru_spike/measures-00.md` - frame-time p50/p95 (headroom feeds Q-C total)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/haru_spike/questions.txt        # 10 scripted questions (factual/tool-requiring)
scripts/haru_spike/battery.py           # runs battery over bridge, exports clips
sessions/03-battery-{phatic,plain}-*.jsonl/wav   # 2 × 10 runs
sessions/03-ab-*.wav                    # Q-D clip exports (haru vs qwen3, same sentences, same ref voice)
scripts/haru_spike/03-score-sheet.md    # Q-D listener verdicts template + filled results
scripts/haru_spike/findings.md          # THE deliverable: Q-A..Q-E answers + GO/HOLD/NO-GO recommendation
```

### What This Leaf Consumes

- [CC turn-trace schema] - `brain_start`/`content_first` timestamps - master.md
- [CD qwen3-TTS client] - same voice id `vc_ce7d47c6` for both A/B sides - master.md
- [CB resample contract] - exported wavs normalized to 24k mono s16 for fair A/B
- [CE limitations] - Q-C interpretation must account for phatic fragility findings from 02

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Author 10 scripted questions: varied length, all requiring the background brain (facts/tools/time), 2 with multi-sentence answers to stress TTS streaming | Create: `scripts/haru_spike/questions.txt` | file has 10 numbered lines | absent | questions pass the "brain can't answer from Haru alone" sniff test | Given the phatic card; When asked; Then content MUST come from injection |
| T2 | Battery harness: for each question — speak/read it into the rig, mark question-end in trace, run brain → inject (best mode from 02) → record; emit `content_first` at first content byte to speaker; save per-question wav | Create: `scripts/haru_spike/battery.py` | dry run 1 question completes bundle | absent | 10 bundles `03-battery-<mode>-N.*` in the chosen mode | Given a question; When battery runs; Then timestamps let you compute the full chain |
| T3 | Run battery in BOTH arms: (a) with phatic card active (coverage during wait), (b) plain (brain only, Haru silent/ducked) — 10 × 2 runs; log whether phatic felt like coverage or interruption (subjective column, from listening) | Create: `sessions/03-battery-phatic-*`, `sessions/03-battery-plain-*` | two 10-row tables: q-end→brain_start, brain_start→content_first, q-end→content_first totals; medians + p95 | runs absent | Q-C numbers exist per arm; verdict vs 2.5 s target stated per arm | Given 20 runs; When tabulated; Then Q-C is a table, not an impression |
| T4 | Segment-latency breakdown: 00 frame p50/p95 + trigger gap + brain tTFB/total (T2's brain_done) + TTS first-chunk (02 T1's number re-measured under battery load) + duck/queue overhead — waterfall table for the median question; identify the dominant term | Modify: `findings.md` (Q-C section) | waterfall sums to within 10% of measured total | absent | table + named bottleneck + which term a production path could cut | Given the median run; When decomposed; Then the 2.5 s budget has an owner per slice |
| T5 | Q-D exports: with Haru's `--add-voice` = the SAME reference clip behind `vc_ce7d47c6` (locate per Context; if not extractable, STOP and report — substitute clip only with orchestrator sign-off, flagged INVALID-for-GO), record Haru speaking 3 fixed sentences and qwen3-TTS speaking the same 3 sentences (CD), normalize to 24k s16 wavs, plus 3 interleave pairs (haru→qwen3 same utterance style) | Create: `sessions/03-ab-*.wav` (6 minimum + 3 pairs) | `afinfo` uniform rate/format; files non-silent | clips absent | 9 clean clips, source config (eop_bias, card, seed if any) recorded alongside | Given same reference; When both voices speak; Then a listener can A/B them fairly |
| T6 | Score sheet + perceptual test: `03-score-sheet.md` with utterance pairs, 4-point scale + free note; results filled from owner + ≥ 2 listeners (orchestrator administers; if fewer than 2 extra listeners available, owner-only + note) | Create: `scripts/haru_spike/03-score-sheet.md` | sheet complete, each pair scored | absent | Q-D verdict + agreement level recorded | Given clips; When listened blind; Then "sounds like one person?" has a cited human answer |
| T7 | findings.md: executive summary; per-question table Q-A..Q-E each with verdict/citation; GO/HOLD/NO-GO recommendation vs D1 criteria (all of Q-A..Q-E answered + GO); risks (CE fragility observed); what production integration WOULD require (D1(b) child-provider sketch, 1 paragraph, explicitly out of scope) | Create: `scripts/haru_spike/findings.md` | every claim's cited artifact exists on disk (`ls` check) | absent | standalone 2–4 page doc | Given the owner reads ONLY this; When deciding; Then no other doc is needed |
| T8 | Reproducibility footer in findings.md: exact server command, card hash, model file + sha256, git commit of the branch tip, venv/pip freeze of `scripts/haru_spike/` | Modify: `scripts/haru_spike/findings.md` | sha256 of model + commit hash present | absent | another session could rerun the battery | Given findings; When reproduced; Then numbers are re-derivable |

## Self-Verification Checklist

- [ ] 20 battery bundles complete (10 × 2 arms), no missing `content_first`
- [ ] Q-C medians recomputed by hand for TWO questions from raw trace timestamps
- [ ] Q-D clips verified: same reference source on both sides (or flagged invalid)
- [ ] findings.md cites only files that exist (ran the `ls` check)
- [ ] Recommendation matches D1 criteria — "HOLD/NO-GO" allowed and explained if numbers disappoint
- [ ] Nothing under `internal/`, `cmd/`, or daemon config modified
- [ ] Deviations documented in the completion report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** the two 10-row latency tables (medians bolded) + Q-D score summary
3. **Recommendation:** GO / HOLD / NO-GO one-liner mirroring findings.md
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; artifacts on disk match T7's citations
- [ ] RECOMPUTE CHECK (orchestrator, in-session): median content-latency recomputed from raw JSONL independently before findings.md numbers are trusted (master Phase 4)
- [ ] LISTEN CHECK: play 2 battery wavs (phatic + plain) and 3 A/B pairs — do the numbers smell right (no content_first before brain_done, phatic actually audible during wait)?
- [ ] Q-D validity: same-clip claim true (evidence: 00 T3 note + server command in T8 footer)
- [ ] findings.md separates measured fact from estimate (label rule) and names what would falsify GO
- [ ] No debug artifacts or line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- If Q-C misses 2.5 s: report WHICH term dominates (T4 waterfall) — that
  converts a miss into an actionable finding (e.g. brain tTFB, not Haru).
- The battery's trigger gap (question-end → brain_start) depends on 01's
  partial-latency + the dispatch heuristic — use the SAME heuristic the
  02 bridge used so numbers are comparable; record it in T4.
- Subjective columns are legitimate here (it's a perception spike) but
  must be labeled as subjective and attributed ("owner judged X").
- Keep raw session files even if aggregated tables supersede them —
  findings.md is the summary, `sessions/03-*` is the evidence.
