# CHAIN_BASELINE re-measurement (issue #36)

Date: 2026-12-24. Script: `tools/classifier-eval/chain_baseline_remeasure.py`.
Raw per-case verdicts: `measurement-20261224-021110.json` (this dir).
Impact recompute: `tools/classifier-eval/m3_bar_recompute.py`.

## What was measured

The LLM chain (LFM2.5-8B-A1B **MLX 4bit** — the same model the
2026-09-06 A/B measured at 0.868; commit 31b7ff28f,
docs/plans/classifier-observability/HANDOFF.md) run over every non-OOD
case of the CURRENT 400-case corpus (372 cases, testdata/eval @
debd9065c), with the production classifier prompt + JSON parse path
ported 1:1 from internal/agent/llm_classifier.go (temperature 0.1,
1024-token cap).

Runtime delta (disclosed, not hidden): the 2026-09-06 A/B drove the
model through the daemon classifier alias (mlx_lm :8083). No chain
endpoint is running on this host on 2026-12-24 and this task must not
start long-running servers, so the model runs **in-process via mlx_lm**
— same weights, same runtime library. The production Go path sends
reasoning-disabled; mlx_lm cannot disable the LFM2.5 think block, so the
`<think>…</think>` span is stripped before JSON extraction. Zero runtime
errors across 372 calls (~15.5 min wall, ~2.5 s/case).

## Results

| slice | n | correct | accuracy |
|---|---|---|---|
| **current corpus, all non-OOD** | **372** | **244** | **0.6559** |
| campaign-era slice (a15519b1e; iter-16's in-domain denominator) | 250 | 201 | 0.8040 |
| campaign-era base corpus only (139 ≈ the old 136-case mix) | 139 | 118 | 0.8489 |
| harvest/boundary slices (the high-risk slice the issue flagged) | 88 | 59 | 0.6705 |
| iteration-18 (file/report-shape adversarial) | 34 | 9 | 0.2647 |
| iteration-19/20 (quickplan adversarial) | 56 | 19 | 0.3393 |

Per-case failure detail: 33/372 chain outputs produced **no valid lane
JSON** (`no_json`: reasoning bled past the token cap or the model
answered in prose) — counted as misses, the production-faithful
treatment (the Go `parseResponse` returns an error; the chain falls
back). Largest wrong-route confusions: code->write (12),
quickplan->code/debug/plan (23), chat->clarify (6).

The staleness hypothesis is CONFIRMED and worse than feared: the drift
is not uniform — the constant roughly transferred to base-like traffic
(0.8489 vs 0.868) but collapses on the adversarial/harvest growth the
campaign added after iter-2 (0.25-0.67).

## Pinned values (eval_harness.CHAIN_BASELINE_VERSIONS)

- `2026-09-06/136-case`: **0.868** — stays the module default so every
  committed historical E2E stays byte-reproducible.
- `2026-12-24/372-nonood`: **0.6559** — current-corpus measurement.
- `2026-12-24/250-campaign-era`: **0.8040** — the constant that makes
  iter-14/15/16's committed in-domain counts honest.
- `2026-12-24/139-base-era`: **0.8489** — closest analog of the original
  A/B mix, on today's prompt/parse port.

New harness runs record their constant via
`eval_harness.py --chain-baseline X` (stamped as
`chain_baseline`/`chain_baseline_source` into every summary written).

## M3 bar (91.78%) impact — iter-16's numbers under corrected credit

From the committed per-stage counts
(results/iter-16/summary-20260908-142037.json; E2E is exactly linear in
the chain constant; `/250` in-domain denominator, matching the values
the 2026-09-08 correction printed — see ITERATION-LOG CORRECTION
2026-09-13 on the /274-vs-/250 ambiguity):

| q | E2E @0.868 (as recorded) | E2E @0.8040 (era slice) | E2E @0.6559 (full corpus) |
|---|---|---|---|
| 0.30 | 91.22% | 87.74% | 79.68% |
| 0.40 | 91.45% | 88.28% | 80.93% |
| 0.50 | 91.44% | 88.65% | 82.20% |

- The recorded FAIL verdict stands and gets WORSE: under the era-slice
  constant the champion misses the pre-registered 91.78% M3 bar by
  **3.13pt** (not 0.34pt); under the full-corpus constant, by **9.58pt**.
- Clearing the bar at q=0.50 would need chain accuracy >= **0.8757** on
  the same 250-case denominator — the measured era-slice accuracy is
  0.8040. The M3 entry bar is not close under any measured constant.
- Cross-check: reconstructing iter-15's two-stage rows from their
  committed C/P under the same formula reproduces their printed E2E
  (0.9122/0.9145/0.9144) exactly — the linear-recompute method is sound.
- The 91.78% bar itself was DERIVED from the stale constant (M1 champion
  90.78% + 1pt at 0.868). A bar re-registration should recompute it from
  the corrected baseline (e.g. era-slice: 90.78% + 1.0 with chain
  credit ~0.804 -> the bar and every E2E move together; this is a
  campaign-record decision, flagged for the docs task, NOT made here).

## Caveats for the docs task (do not over-claim)

1. Today's prompt carries lane descriptions hardened during iters 17-20
   (few-shot examples, quickplan/recall descriptions). The 0.8040 era
   figure therefore mixes the 2026-12-24 prompt with the 2026-09-08
   corpus; the campaign's original 0.868 used the 2026-09-06 prompt.
2. The iter-19/20 quickplan slices measure the model against lanes
   (quickplan) that only entered the classifier after iter-16; low
   accuracy there is partly description-drift, partly real.
3. mlx_lm in-process vs daemon alias: same weights/runtime; the
   think-block strip replaces production's reasoning-disabled request.
   A daemon-rig rerun (scratch MEEPT_HOME) would remove this caveat.
