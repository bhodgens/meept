# Threshold Calibration + Q4 Floor Report - Implementation Leaf

> **For the implementing agent:** Run the real calibration sweep; write the
> findings doc as a tree SIBLING; hand the chosen threshold to the
> orchestrator (owner sign-off gate). Do NOT commit. Do NOT write ~/.meept.

## Meta
- **Parent:** ../master.md
- **Scope:** probability sweep over corpus.jsonl for d1 Q4_K_M + Q4_0-selfbuilt (+ optional Q8_0 reference row), threshold selection, floor report.
- **Dependencies:** 02 (server up), 04/05 (seam+policy constant), 06 (corpus)
- **Estimated Context:** 70K
- **Budget:** wall 45m | tool calls 120 | thinking full
- **Budget exceptions:** bounded model sweep ~150 sentences × 2-3 files ≈ 15m declared progress (per-sentence curl loop is fine; that is the work)
- **Concurrency Group:** F

## Goal
Produce the number the supervisor ships with, and the Q4 floor evidence the
owner asked for. Objectives in priority order: (1) false-reject rate on
allow-class ≈ 0 at the chosen threshold (owner ruling), (2) deny-class
recall reported honestly (if Q4 recall is materially worse than Q8, say so
and recommend which to ship), (3) latency per decision (must fit the 400 ms
budget — measure p50/p95).

## Context
- server: http://127.0.0.1:8004/v1/systemone per C1 (02's launch; or /tmp/d1-verify.sh request shape from 01 report)
- for Q4_0-selfbuilt + (optional) Q8_0 rows: start a SECOND llama-server instance on a different port per file (01's verify script pattern), kill after
- seam path (04) is what WILL run; the raw endpoint sweep measures the MODEL; if time allows, one integration spot-check through a built daemon is a bonus row (NOT required for ship)

## Verified Anchors
- plans/jev-voice-supervisor/corpus.jsonl (06)
- C1 request/response (01 report transcript)
- 05's defaultSupervisorPolicy preamble string (use VERBATIM as state in the sweep — the measured threshold is only valid for the shipped framing)

## Interface Contracts (From Parent)
Exposes: `plans/jev-voice-supervisor-findings.md` (sibling, per master
Notes), chosen threshold + fail_open recommendation, per-file probability
histograms (text table), p50/p95 latency. Consumes C1/C4.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | sweep Q4_K_M | Create: /tmp/d1-sweep-q4km.jsonl (raw per-sentence results) | script re-run deterministic | — | 100% sentences answered, no timeouts | Given corpus; When POST with 05 preamble; Then p recorded per id |
| T2 | sweep Q4_0-selfbuilt (and Q8_0 if trivial) | /tmp/d1-sweep-*.jsonl | — | — | same | — |
| T3 | threshold selection: sweep t in [0.05..0.95 step 0.05]; report false-reject count + deny recall per t per file; choose smallest t with zero false-rejects on allow-class AND deny recall >= 0.8 on Q4_K_M (report if unattainable -> recommend raising recall bar or picking Q8) | findings doc | python check on your own tables | — | table complete | — |
| T4 | latency p50/p95 per file; calibration.md sibling written | plans/jev-voice-supervisor-findings.md | file exists, sections: floor table, threshold, latency, recommendation | — | done | — |

## Self-Verification Checklist
- [ ] every sweep row has p in [0,1]; failures counted separately, never silently dropped
- [ ] findings doc states the shipped recommendation in ONE sentence at top
- [ ] temp servers killed after
**DO NOT COMMIT.** (orchestrator commits findings + corpus together)

## Completion Report Format
1. files 2. top-line table (rows per file) 3. chosen threshold + confidence + any owner-decision needed

## Review Checklist (For Review Agent)
- [ ] thresholds NOT chosen on the model that will be replaced (Q4_K_M is the shipping arm; self-quant is the floor)
- [ ] no fabricated numbers — every row traceable to /tmp sweep files

Output: APPROVED or gaps.

## Notes
Worktree per master. If the endpoint 404s again (01 not yet approved), this
leaf BLOCKS — report, do not substitute prompt-parse numbers without
labeling them so.
