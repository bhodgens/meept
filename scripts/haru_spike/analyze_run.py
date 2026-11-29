#!/usr/bin/env python3
"""analyze_run.py — recompute percentiles for measures-00.md from CSVs.
Usage: analyze_run.py <probe.csv> <sys.csv> <wall_seconds>"""
import csv
import sys

import numpy as np

probe_csv, sys_csv, wall = sys.argv[1], sys.argv[2], float(sys.argv[3])
sends, recvs = [], []
with open(probe_csv) as f:
    for row in csv.DictReader(f):
        t = float(row["t_send_ms"])
        (sends if row["kind"] == "send" else recvs).append(t)
sg = np.diff(sends)
rg = np.diff(recvs)[20:]
print(f"frames sent {len(sends)} recv {len(recvs)}")
print(f"send cadence ms: p50 {np.percentile(sg,50):.1f} "
      f"p95 {np.percentile(sg,95):.1f} max {sg.max():.1f}")
print(f"recv step  ms : p50 {np.percentile(rg,50):.1f} "
      f"p95 {np.percentile(rg,95):.1f} p99 {np.percentile(rg,99):.1f} "
      f"max {rg.max():.1f} mean {rg.mean():.2f}")
print(f"achieved frames/s (recv): {len(recvs)/wall:.2f}")
print(f"csv span s: {(sends[-1]-sends[0])/1000:.1f}")
rows = list(csv.DictReader(open(sys_csv)))
cpu = [float(r["server_cpu_pct"]) for r in rows if r["server_cpu_pct"]]
rss = [float(r["server_rss_mb"]) for r in rows if r["server_rss_mb"]]
dcpu = [float(r["daemon_cpu_pct"]) for r in rows if r["daemon_cpu_pct"]]
print(f"sys samples n={len(rows)} "
      f"span_s={(int(rows[-1]['epoch_ms'])-int(rows[0]['epoch_ms']))/1000:.0f}")
print(f"server cpu%: p50 {np.percentile(cpu,50):.1f} max {max(cpu):.1f}")
print(f"server rss MB: first {rss[0]:.0f} last {rss[-1]:.0f} "
      f"delta {rss[-1]-rss[0]:+.0f} min {min(rss):.0f} max {max(rss):.0f}")
print(f"daemon cpu% samples: n={len(dcpu)} p50 {np.percentile(dcpu,50):.1f} "
      f"max {max(dcpu):.1f}")
