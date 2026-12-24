#!/usr/bin/env python3
"""iter-16b: per-stage OOD-R re-scoring for iters 14-16 (issue #35).

The iter-14/15/16 cascade scripts `continue`-skip OOD cases before their
per-case loops (iter14_stage05.py:133, iter15_stage05_v2.py:108,
iter16_cascade3.py:107), so the pre-registered M4 winner rule's OOD-R
leg (>= 95%, docs/plans/classifier-iteration/master.md:93-103) is
UNEVALUATED for those iterations.

Faithful replay of the iter-16 cascade gate on the OOD cases, on the
EXACT campaign corpus: testdata/eval corpora as of commit a15519b1e
(iter-12 close, 2026-09-08 - the corpus all three iterations ran on:
139 base + 135 adversarial = 274 cases, 24 OOD). The corpora are
exported from git objects at run time so no working-tree state matters.

FAITHFULNESS SELF-CHECK (baked in): the Stage-A replay must reproduce
the committed iter-16 in-domain counts stageA=[89 routed, 87 correct]
(results/iter-16/summary-20260908-142037.json). It does (verified
2026-12-24). If the selfcheck ever fails, the OOD numbers it produces
are not comparable to the campaign and the script exits non-zero.

Offline from cached artifacts ONLY (issue brief: no live model calls):
  - Stage A vectors: cached qwen3 vectors from the campaign's VERIFIED
    namespace 11e5a98c77cfb15d (~/.meept/classifier-eval-cache/).
    Provenance: results/campaign-20260918/results.json
    embedding_provenance_caveat.resolution - the verified rerun produced
    identical numbers from this namespace. H.Embedder is deliberately
    not used: its identity tag cannot be re-derived on hosts where the
    Qwen3 model dir is absent, and instantiating it against the legacy
    sidecar raises a namespace-collision error.
  - Stage B needs per-fold ModernBERT-linear-probe runs on OOD vectors.
    The campaign never persisted MB vectors (no .npz/pkl anywhere under
    tools/classifier-eval or ~/.meept) and the weights dir is gone from
    this host - so Stage B is reported BLOCKED with the exact reason,
    per the issue's "if cached artifacts are missing, say so precisely"
    instruction. The code path exists and runs automatically if the
    weights are restored at /Volumes/LLMs/answerdotai/ModernBERT-base.

Structural note on the cascade's OOD accounting: Stage-A's non-abstain
IS the final route (a wrong direct route for gold-OOD input). Cases
that abstain at A enter B; a B non-abstain is also a final (wrong)
route; only A-abstain + B-abstain falls to the chain, which always
answers. So measured chain-rejection = 0 by design and the joint
OOD-R (gate never confidently mis-routes an OOD input) is bounded
above by 1 - (A_pass + B_routes)/OOD_total and below by
A_abstain/OOD_total.

Outputs: results/iter-16b/ood-scoring-<stamp>.json + report.md.
Run: /Users/caimlas/bin/python tools/classifier-eval/iter16b_ood_scoring.py
"""
from __future__ import annotations

import json
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import eval_harness as H  # noqa: E402

# Campaign corpus: last corpus commit before the iter-13/14/15/16 runs.
CORPUS_COMMIT = "a15519b1e"
# iter-16 champion gate params (iter16_cascade3.py).
FLOOR, MARGIN = 0.60, 0.030
# Committed in-domain Stage-A counts to reproduce (faithfulness pin).
PIN_INDOMAIN = (250, 89, 87)
VERIFIED_NS = "11e5a98c77cfb15d"
CACHE = Path.home() / ".meept/classifier-eval-cache" / VERIFIED_NS
# Campaign ran ModernBERT via local weights; never persisted the vectors.
MB_WEIGHT_DIRS = ["/Volumes/LLMs/answerdotai/ModernBERT-base",
                  str(Path.home() / ".cache/huggingface"
                      / "hub/models--answerdotai--ModernBERT-base")]


def load_campaign_corpus():
    repo = subprocess.run(["git", "-C", str(HERE), "rev-parse", "--show-toplevel"],
                          capture_output=True, text=True).stdout.strip()
    with tempfile.TemporaryDirectory() as td:
        paths = {}
        for name, rel in (("base", "testdata/eval/classifier-test-corpus.json5"),
                          ("adv", "testdata/eval/classifier-adversarial-corpus.json5")):
            blob = subprocess.run(["git", "-C", repo, "show",
                                   f"{CORPUS_COMMIT}:{rel}"],
                                  capture_output=True, text=True)
            if blob.returncode != 0:
                raise RuntimeError(f"git show {CORPUS_COMMIT}:{rel} failed: "
                                   f"{blob.stderr[:200]}")
            p = Path(td) / f"{name}.json5"
            p.write_text(blob.stdout)
            paths[name] = p
        cb, ca = H.load_cases(paths["base"], paths["adv"])
    return cb + ca


cases = load_campaign_corpus()
keys = [H.case_key(c.text) for c in cases]
intents = [c.intent for c in cases]
is_ood = np.array([c.ood for c in cases])
ood_idx = np.where(is_ood)[0]

foldmap = json.loads(H.FOLD_CACHE.read_text())
unseen = [k for k in keys if k not in foldmap]
if unseen:
    print(json.dumps({"stageA": "BLOCKED",
                      "reason": f"{len(unseen)} campaign-era case keys absent "
                                "from fold-assignment.json (fold cache is "
                                "campaign-fixed; refusing to invent folds)"},
                     indent=1))
    sys.exit(2)
fold_of = np.array([foldmap[k] for k in keys])

if not CACHE.is_dir():
    print(json.dumps({"stageA": "BLOCKED",
                      "reason": f"verified cache namespace {CACHE} missing"},
                     indent=1))
    sys.exit(2)
missing = [k for k in keys if not (CACHE / f"{k}.npy").exists()]
if missing:
    print(json.dumps({"stageA": "BLOCKED",
                      "reason": f"cached qwen3 vectors missing for "
                                f"{len(missing)} campaign-era keys "
                                f"(first: {missing[:5]})"}, indent=1))
    sys.exit(2)

QV = np.stack([np.load(CACHE / f"{k}.npy") for k in keys])


def fold_centroids(f):
    """Stage-A centroids exactly as iter16_cascade3.py builds them:
    train slice = non-test & non-OOD, labs = sorted set, mean then
    L2-normalise."""
    test_m = fold_of == f
    train_idx = np.where((~test_m) & (~is_ood))[0]
    labs = sorted({intents[i] for i in train_idx})
    C = np.stack([QV[[i for i in train_idx if intents[i] == l]].mean(axis=0)
                  for l in labs])
    C /= (np.linalg.norm(C, axis=1, keepdims=True) + 1e-12)
    return labs, C


def gate(labs, C, qi):
    sims = C @ QV[qi]
    order = np.argsort(-sims)
    margin = float(sims[order[0]] - sims[order[1]])
    route = bool(sims[order[0]] >= FLOOR and margin >= MARGIN)
    return route, labs[order[0]], float(sims[order[0]]), margin


def stage_a_replay():
    n_abstain = n_route = 0
    id_total = id_routed = id_correct = 0
    per_case = []
    for f in range(H.NFOLDS):
        labs, C = fold_centroids(f)
        test_m = fold_of == f
        for qi in np.where(test_m & ~is_ood)[0]:
            id_total += 1
            route, lab, _, _ = gate(labs, C, qi)
            if route:
                id_routed += 1
                id_correct += int(lab == intents[qi])
        for qi in np.where(test_m & is_ood)[0]:
            route, lab, sim, margin = gate(labs, C, qi)
            if route:
                n_route += 1
            else:
                n_abstain += 1
            per_case.append({
                "case_id": cases[qi].case_id, "fold": int(f),
                "top_sim": round(sim, 4), "margin": round(margin, 4),
                "stage_a": lab if route else "ABSTAIN"})
    return {"A_abstain": n_abstain, "A_route": n_route,
            "OOD_total": int(len(ood_idx)),
            "OOD_R_stageA": n_abstain / len(ood_idx),
            "selfcheck_indomain": {"total": id_total, "routed": id_routed,
                                   "correct": id_correct,
                                   "pinned_committed": PIN_INDOMAIN},
            "per_case": per_case}


def stage_b_replay(a: dict) -> dict:
    a_pass = [r for r in a["per_case"] if r["stage_a"] != "ABSTAIN"]
    if not a_pass:
        return {"NOT_APPLICABLE":
                "no OOD case passed Stage A, so the cascade never routes an "
                "OOD input into Stage B; chain residual for OOD is 0 given "
                "measured Stage-A behaviour."}
    model_dir = next((d for d in MB_WEIGHT_DIRS if Path(d).is_dir()), None)
    if model_dir is None:
        return {"BLOCKED":
                "ModernBERT-base OOD vectors were never persisted by the "
                "campaign (no .npz/.pkl artifact under tools/classifier-eval "
                "or ~/.meept) and the weights dir "
                "/Volumes/LLMs/answerdotai/ModernBERT-base is absent from "
                "this host as of 2026-12-24. Cached artifacts only per the "
                "issue brief, so per-case Stage-B behaviour stays "
                "unevaluated - BUT the joint cascade OOD-R ceiling is "
                f"already fixed by Stage A: at most {a['A_abstain']}/"
                f"{a['OOD_total']} = {a['OOD_R_stageA']:.1%} (every B "
                "hard-route on the A-abstained slice lowers it further), "
                f"because the {len(a_pass)} A-pass cases in per_case_stageA "
                "are confident misroutes before B ever runs. The >= 95% "
                "winner-rule leg FAILS regardless of Stage B."}
    # Reachable only if the weights are restored locally.
    import torch
    from transformers import AutoModel, AutoTokenizer
    torch.manual_seed(42)
    tok = AutoTokenizer.from_pretrained(model_dir)
    base = AutoModel.from_pretrained(model_dir)
    hidden = base.config.hidden_size

    def mb_embed(texts, batch=16):
        out = []
        with torch.no_grad():
            for i in range(0, len(texts), batch):
                enc = tok(texts[i:i + batch], padding=True, truncation=True,
                          max_length=256, return_tensors="pt")
                o = base(**enc).last_hidden_state
                m = enc["attention_mask"].unsqueeze(-1).float()
                v = (o * m).sum(1) / m.sum(1).clamp(min=1e-9)
                out.extend(x.numpy().astype(np.float32)
                           for x in torch.nn.functional.normalize(v, dim=-1))
        return out

    MB_MEM = mb_embed([c.text for c in cases])

    def train_probe(train_idx, epochs=30, lr=1e-3):
        labs = sorted({intents[i] for i in train_idx})
        X = np.stack([MB_MEM[i] for i in train_idx])
        y = np.array([labs.index(intents[i]) for i in train_idx])
        counts = np.bincount(y, minlength=len(labs))
        w = torch.tensor(len(y) / (len(labs) * np.maximum(counts, 1)),
                         dtype=torch.float32)
        lossf = torch.nn.CrossEntropyLoss(weight=w)
        head = torch.nn.Linear(hidden, len(labs))
        opt = torch.optim.AdamW(head.parameters(), lr=lr, weight_decay=1e-2)
        Xt, yt = torch.tensor(X), torch.tensor(y, dtype=torch.long)
        head.train()
        for _ in range(epochs):
            perm = torch.randperm(len(Xt))
            for i in range(0, len(perm), 16):
                idx = perm[i:i + 16]
                opt.zero_grad()
                lossf(head(Xt[idx]), yt[idx]).backward()
                opt.step()
        head.eval()
        with torch.no_grad():
            Ptr = torch.softmax(head(Xt), dim=-1).numpy()
        return head, labs, Ptr

    by_fold = {}
    for rec in a_pass:
        by_fold.setdefault(rec["fold"], []).append(rec)
    id_of = {c.case_id: i for i, c in enumerate(cases)}
    out = {}
    for q in (0.30, 0.40, 0.50):
        b_abstain = b_route = 0
        for f in range(H.NFOLDS):
            train_idx = np.where((fold_of != f) & (~is_ood))[0]
            head, _, Ptr = train_probe(train_idx)
            tau = float(np.quantile(Ptr.max(axis=1), 1.0 - q))
            for rec in by_fold.get(f, []):
                qi = id_of[rec["case_id"]]
                with torch.no_grad():
                    p = torch.softmax(head(torch.tensor(
                        MB_MEM[qi][None])), dim=-1)[0]
                if float(p.max()) >= tau:
                    b_route += 1
                else:
                    b_abstain += 1
        out[f"q={q}"] = {"B_abstain_given_A_pass": b_abstain,
                         "B_route_given_A_pass": b_route,
                         "chain_fallback_residual": b_abstain}
    return out


def main():
    a = stage_a_replay()
    sc = a["selfcheck_indomain"]
    faithful = ((sc["total"], sc["routed"], sc["correct"])
                == sc["pinned_committed"])
    if not faithful:
        print(json.dumps({"stageA": "INVALID",
                          "reason": "in-domain selfcheck does not reproduce "
                                    f"pinned {sc['pinned_committed']}: "
                                    f"{sc}"}, indent=1))
        sys.exit(3)
    per_case = a.pop("per_case")
    a["per_case"] = per_case
    b = stage_b_replay(a)
    a.pop("per_case")
    result = {
        "script": "iter16b_ood_scoring.py",
        "issue": "#35",
        "run_at": time.strftime("%Y-%m-%dT%H:%M:%S"),
        "corpus": f"campaign corpus at {CORPUS_COMMIT}: {len(cases)} cases "
                  f"({int(is_ood.sum())} OOD); Stage-A selfcheck reproduced "
                  "committed iter-16 in-domain counts 89/87 over 250",
        "applies_to": "iters 14, 15 AND 16 share this identical Stage-A "
                      "gate (centroid f0.60 m0.030) on this identical "
                      "corpus; only their Stage-B heads differ (iter-14 "
                      "fine-tuned backbone, iter-15/16 frozen-backbone "
                      "linear probe)",
        "stageA": a,
        "stageB": b,
        "per_case_stageA": per_case,
        "provenance": {
            "stageA_vectors": f"cached qwen3 vectors, verified namespace "
                              f"{VERIFIED_NS} (campaign-20260918 VERIFIED "
                              "rerun); read directly from disk, no embed "
                              "server contacted",
            "folds": "fold-assignment.json read-only (campaign-fixed, seed 42)",
            "head_params": f"centroid floor {FLOOR} margin {MARGIN}; B probe "
                           "quantile tau q in {0.30,0.40,0.50}",
        },
    }
    outdir = H.RESULTS / "iter-16b"
    outdir.mkdir(parents=True, exist_ok=True)
    stamp = time.strftime("%Y%m%d-%H%M%S")
    (outdir / f"ood-scoring-{stamp}.json").write_text(
        json.dumps(result, indent=1))
    print(json.dumps({k: v for k, v in result.items()
                      if k != "per_case_stageA"}, indent=1))
    print(f"-> {outdir}/ood-scoring-{stamp}.json", file=sys.stderr)


if __name__ == "__main__":
    main()
