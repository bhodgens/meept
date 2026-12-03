# Attention Proxy — Branch Orchestrator (Spike-Gated)

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch (research-gated)
- **Parent:** ../master.md
- **Children:** up to 3 leaves (00-spike.md mandatory; 01-importance-feed.md
  and 02-edge-feed.md conditional on spike PASS)
- **Scope:** M4 tier-2 — a small local proxy model (target Qwen3-0.6B per
  ReCAP; D6 open question) replays each completed turn to harvest
  attention-derived importance + dependency signals, feeding the
  selection importance channel and edge derivation.

## Goal

ReCAP (report section 3) shows a 0.6B proxy recovers 8.6-12 points of
selection accuracy over the lexical-only approximation on
conversation-heavy tasks, with graph updates at 3.7ms CPU and the proxy
at 2-3% of the agent's parameters. Meept streams responses and never sees
attention — but a background goroutine can replay the rendered turn
through a local GGUF model and harvest per-block attention statistics
from layer hooks. SPIKE FIRST (research-gated tree pattern): llama.cpp
does not expose per-block attention over an HTTP API; the spike must
prove a harvesting path (llama.cpp with attention-output enabled + a
 patched build? a direct ggml/Go binding? MLX on the Mac?) before any
implementation leaf dispatches. A FAIL verdict BLOCKS the branch with
the spike artifact as the record — that is completion of the branch's
scope, not deferral (user R3: nothing left for later; the spike IS the
work when the answer is no).

## Architecture

Spike (00): local-only experiment on this machine (/Volumes/LLMs has
models; the Mac M2 Ultra runs llama.cpp/MLX). Prove: given a rendered
turn (system + messages), a 0.6-1B model run LOCAL produces per-message-
block mean attention over a middle-to-late layer band, mapped back to
block boundaries, in a bounded harness script. Deliverable: a spike
report + a minimal harness (script or throwaway test) in /tmp — NOT
committed to the repo (repo cleanliness: intermediates park in /tmp per
user convention). On PASS: 01 feeds importance (the C8 seam from 05-01:
importance map param), 02 feeds edge weights (blockscore edges).

## Interface Contracts

Consumes C8's importance seam (05-01) and blockscore edges (05-03).
Exposes (on PASS): an internal/agent/proxyattention package behind
[agent.attention_proxy] {enabled false, model_path, layer_fraction_band,
max_turn_tokens}; production wiring mirrors the replace-discard lane.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00-spike.md | leaf (research) | branch 05 COMPLETE | 70K + local runs | A |
| 01 | 01-importance-feed.md | leaf | 00 PASS | 60K | B |
| 02 | 02-edge-feed.md | leaf | 00 PASS, 01 | 60K | C |

## Dispatch Protocol

1. Wave A: dispatch 00-spike.md. Review the spike IN-SESSION: run the
   harness yourself (or review its recorded output files in /tmp);
   verdict PASS/FAIL per the leaf's criteria. Record the verdict + one
   paragraph of evidence in this table and in
   ../../20261202-context-engineering-OPEN-QUESTIONS.md (sibling doc).
2. PASS only: dispatch 01, then 02 (02 consumes 01's harvest format).
   FAIL: branch COMPLETE-BLOCKED-VERDICT; no 01/02; report to root with
   the artifact path.
3. Any local model runs: NEVER install software (user rule); use
   existing llama.cpp/MLX binaries on the machine; models from
   /Volumes/LLMs; download NOTHING without explicit user OK. If the
   needed model is absent: STOP, ask the user (download needs explicit
   OK).

## Review Checklist

- [ ] Spike verdict recorded with evidence (file paths, numbers)
- [ ] On PASS: importance feeds C8 seam (no re-plumbing; 05-01 seam used
      as-is); edge feed upgrades DeriveEdges weights (advisory, capped)
- [ ] Production path opt-in, disabled default, flag-off byte-identical
- [ ] Local-only inference; no cloud calls in the harvest path
- [ ] Harvester failures degrade to lexical-only (never fail the turn)
- [ ] Gate F21 tracked (docs artifact)

## Coding Conventions

Verbatim from ../master.md Coding Conventions. Spike code lives in /tmp
(throwaway); production leaves write Go into internal/agent/proxyattention/
+ wiring, stdlib + existing repo deps ONLY (no new Go module deps without
root approval — a GGUF reader exists in the ecosystem already? check the
repo's vendored/deps first; adding a dependency needs explicit user OK).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R3 | do not omit | spike-gated proxy per D2 | spike verdict artifact |
| R1 | low/no resolution loss | +8.6-12pts selection quality when PASS | 01/02 gates (new rows on PASS) |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00-spike | PENDING | 0 | verdict: |
| 01-importance-feed | PENDING (conditional) | 0 | |
| 02-edge-feed | PENDING (conditional) | 0 | |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00-spike | 40m | 150 | full | local model runs (~10m bounded per run; declare per run in report) |
| 01-importance-feed | 25m | 110 | full | sweeps |
| 02-edge-feed | 25m | 110 | full | sweeps |

Dispatch policy per root master.md.

## Integration Test Plan

On PASS: importance channel demonstrably non-empty on a real turn
(pin), lexical-only flag-off unchanged; edge weights advisory-only.
On FAIL: nothing lands; OPEN-QUESTIONS records the blocker.

## Test Gate

Root row F21 (spike verdict artifact). On PASS, this branch adds rows
F22 (importance feed) + F23 (edge feed) to the root matrix via the delta
protocol. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- Attention harvesting paths to evaluate in the spike, in order: (1)
  llama.cpp server with --attention-output or equivalent (check the
  LOCAL llama.cpp build's flags — do not fetch a new one); (2) MLX with
  an attention-hook script (the Mac has MLX per local-models profile);
  (3) a tiny pure-Go GGUF forward pass (likely too big for one leaf —
  note cost if chosen). The spike report ranks what WORKS on this
  machine today; "works only after installing X" is a FAIL verdict with
  the install named (user decides separately).
- Layer band: ReCAP used middle-to-late feedback layers (16/24/32/40 of
  48 Qwen; 11/15/19/23 of 24 gpt-oss) — a ~fraction band 0.33-0.83 of
  depth is the portable rule (report section, methodology 1c).
- Never route harvest traffic through the resolver/ledger (Warm-lane
  discipline: it is instrumentation, not a turn).
