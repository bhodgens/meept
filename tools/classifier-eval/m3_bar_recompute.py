#!/usr/bin/env python3
"""M3-bar impact recompute under a new CHAIN_BASELINE (issue #36).

No inference: E2E is an exact linear function of the committed per-stage
counts in results/iter-16/summary-20260908-142037.json. Re-reads them and
prints the deterministic E2E per q under both the stale 0.868 constant
and the new measurement, plus the bar margin.

  E2E(q) = (A_ok + B_ok + CHAIN * C_n) / total      (total = 250 in-domain)

Note on the denominator: master.md's 2026-09-08 correction wrote /274;
the 2026-09-13 fix-wave note showed the printed 91.44% value is only
reproducible with /250 (in-domain cases; 24 OOD are not E2E-scored).
This script reports BOTH denominators, as the campaign record leaves the
intended one open (ITERATION-LOG.md CORRECTION 2026-09-13).

Run: /Users/caimlas/bin/python tools/classifier-eval/m3_bar_recompute.py [--chain X]
"""
import argparse
import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import eval_harness as H  # noqa: E402

SUMMARY = H.RESULTS / "iter-16" / "summary-20260908-142037.json"
BAR = 0.9178


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--chain", type=float, default=None,
                    help="new chain accuracy; default = the 2026-12-24 "
                         "measurement in results/chain-baseline/ if present")
    args = ap.parse_args()

    rows = json.loads(SUMMARY.read_text())
    new_chain = args.chain
    if new_chain is None:
        cands = sorted((H.RESULTS / "chain-baseline").glob("measurement-*.json"))
        if cands:
            m = json.loads(cands[-1].read_text())
            new_chain = m["accuracy_overall"]
            print(f"using measured chain accuracy {new_chain:.4f} "
                  f"({cands[-1].name}, n={m['corpus']['graded']})",
                  file=sys.stderr)

    print(f"{'q':>5} {'A_ok':>4} {'B_ok':>4} {'C_n':>4} "
          f"{'E2E@0.868/250':>14} {'E2E@new/250':>12} {'bar margin(new)':>16}")
    for r in rows:
        (a_n, a_ok), (b_n, b_ok), c_n = r["stageA"], r["stageB"], r["stageC"]
        total = a_n + b_n + c_n  # 250 in-domain
        # Pinned provenance constant, NOT the mutable module default:
        # the "old" column must keep meaning the 2026-09-06 measurement
        # even if CHAIN_BASELINE is ever repointed (#36 review).
        e_old = (a_ok + b_ok
                 + H.CHAIN_BASELINE_VERSIONS["2026-09-06/136-case"] * c_n) / total
        line = (f"{r['q']:>5} {a_ok:>4} {b_ok:>4} {c_n:>4} "
                f"{e_old:>13.2%} ")
        if new_chain is not None:
            e_new = (a_ok + b_ok + new_chain * c_n) / total
            margin = (e_new - BAR) * 100.0
            line += f"{e_new:>11.2%} {margin:>+14.2f}pt "
            line += "PASS" if e_new >= BAR else "FAIL"
        print(line)

    # sensitivity: chain accuracy needed for q=0.50 to clear the bar
    r = [x for x in rows if abs(x["q"] - 0.5) < 1e-6][0]
    (a_n, a_ok), (b_n, b_ok), c_n = r["stageA"], r["stageB"], r["stageC"]
    need = (BAR * (a_n + b_n + c_n) - a_ok - b_ok) / c_n
    print(f"\nchain accuracy needed for q=0.50 to clear the {BAR:.2%} bar "
          f"at /250: {need:.4f}  (stale constant {H.CHAIN_BASELINE}, "
          f"new {new_chain if new_chain is not None else 'n/a'})")


if __name__ == "__main__":
    main()
