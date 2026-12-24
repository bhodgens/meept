# Iteration 16b — measured per-stage OOD-R for the iter-14/15/16 cascade (issue #35)

Date: 2026-12-24. Script: `tools/classifier-eval/iter16b_ood_scoring.py`.
Artifact: `ood-scoring-20261224-015412.json` (same directory).
Pure offline re-scoring from cached artifacts — no live model calls, per
the issue brief.

## What was unevaluated

The M4 winner rule (master.md:37-38, 93-103) requires OOD-R >= 95%. The
iter-14/15/16 scripts `continue`-skip OOD cases (`if is_ood[qi]:
continue`), and the campaign-era harness *also* short-circuited OOD
before the gate (`results.append(None)`, removed from OOD accounting by
9be8e0cbd 2026-09-17, which made OOD cases reach `decide()`). So the
committed `OOD_R 1.0` rows in the iter-2..13 summaries were measured on
a path that never consulted the gate: they are an artifact of the skip,
not a measurement (re-confirmed on this date by replaying the
a15519b1e-era harness on the campaign corpus: OOD_R=1.0, 24/24
"abstain", while the identical gate in the current harness abstains on
only 17/24).

## Replay fidelity

Stage-A gate replayed exactly as `iter16_cascade3.py` builds it
(centroid floor 0.60, margin 0.030, per-fold centroids over the
non-OOD train slice, campaign-fixed folds), on the **campaign corpus as
of commit a15519b1e** (139 base + 135 adversarial = 274 cases, 24 OOD),
using the **verified** cached qwen3 vectors (namespace
`11e5a98c77cfb15d`; provenance: campaign-20260918 VERIFIED rerun).

Selfcheck (pin in the script): in-domain Stage-A = **89 routed / 87
correct over 250** — byte-equal to the committed
`results/iter-16/summary-20260908-142037.json` `stageA` field. The
replay is faithful.

## Result: OOD-R for iters 14/15/16 (shared Stage A)

All three iterations share this identical Stage-A gate, corpus, and fold
assignment; only their Stage-B heads differ.

| stage | value |
|---|---|
| Stage-A abstain | 17/24 |
| **Stage-A OOD-R** | **70.8%** |
| Stage-A confident misroutes | 7/24 (ood-003, ood-009, ood-011, ood-013, ood-016, ood-017 -> chat; comp-002 -> analyze) |
| Stage-B OOD-R | UNEVALUATED — see blocker |
| Chain rejection | 0% by construction (the chain always answers) |

**Verdict: the OOD-R >= 95% leg of the pre-registered M4 winner rule
FAILS for the iter-14/15/16 cascade architecture — and FAILS at the
ceiling.** 7/24 OOD inputs already exit Stage A confidently routed
(each one is a wrong-direct route under the campaign's own scoring
rule). Stage B can only rescue cases that *abstained* at A; it cannot
un-route the 7. Whatever Stage B does on the 17 A-abstained cases
(abstain -> chain -> answered; or route -> likely wrong), the joint
"gate never confidently mis-routes OOD" OOD-R cannot exceed 17/24 =
70.8%. No Stage-B measurement can rescue this iteration's winner-rule
leg; Stage-B per-case numbers are needed only to state the exact joint
figure.

### Stage-B blocker (precise)

The campaign computed ModernBERT embeddings in-memory per run and
persisted NOTHING: no `.npz`/`.pkl` MB artifact exists under
`tools/classifier-eval/` or `~/.meept/`, and the weights dir
`/Volumes/LLMs/answerdotai/ModernBERT-base` is absent from this host as
of 2026-12-24. The cached qwen3 namespaces cover all 24 campaign-era
OOD texts (verified), but only the Stage-A embedder. Closing the Stage-B
half requires restoring the ModernBERT weights (then the script runs
the full B replay automatically — the code path ships in
`iter16b_ood_scoring.py`). The 4 iteration-18 OOD cases (400-case
corpus) are outside the iter-14/16 replay scope and remain unmeasured.

## Correction note for ITERATION-LOG.md (for the docs task)

Append to the iter-2..13 rows' OOD-R claims: "OOD_R 1.0 rows were
produced by the pre-9be8e0cbd harness, which appended `None` for OOD
queries without consulting the gate; the campaign-era champion gate
(centroid f0.60/m0.030) actually abstains on 17/24 = 70.8% of OOD
(measured 2026-12-24, results/iter-16b). The OOD-R >= 95% winner-rule
leg FAILS for the M1 champion head and for the iter-14/15/16 cascade at
its ceiling." For iters 14-16 record: "iter16b: Stage-A OOD-R 70.8%
(17/24, cached-vector replay, in-domain selfcheck 89/87 reproduced);
Stage-B unevaluated (MB vectors never persisted, weights absent); joint
OOD-R ceiling 70.8% -> gate leg FAILS regardless of Stage B."
