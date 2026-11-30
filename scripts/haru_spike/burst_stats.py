#!/usr/bin/env python3
"""burst_stats.py — print compute-step percentiles from a burst CSV."""
import csv
import sys

import numpy as np

recvs = []
with open(sys.argv[1]) as f:
    for r in csv.DictReader(f):
        if r["kind"] == "recv":
            recvs.append(float(r["t_send_ms"]))
rg = np.diff(recvs)[20:]
print(f"burst frames recv {len(recvs)}; "
      f"compute step ms: p50 {np.percentile(rg,50):.1f} "
      f"p95 {np.percentile(rg,95):.1f} p99 {np.percentile(rg,99):.1f} "
      f"max {rg.max():.1f}")
