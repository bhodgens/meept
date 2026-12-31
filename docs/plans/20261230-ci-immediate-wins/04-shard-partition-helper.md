# Shard Partition Helper + Weights - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate script
> `scripts/ci-shard-selftest.sh` ALREADY EXISTS and is committed - your job
> is to make it pass (S1-S6); do NOT delete, skip, weaken, or rewrite it,
> and do NOT touch the Makefile or any workflow. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file
> on existing source files - explore with search_files or terminal
> cat/grep. After writing a file, do NOT read it back - write once and
> stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Create `scripts/ci-shard.py` (deterministic LPT shard
  partitioner, `select`/`partition` CLI per C1) and
  `scripts/ci-shard-weights.json` (per-package weights per C2).
- **Dependencies:** 00T-shard-partition-selftest validated (gate committed)
- **Estimated Context:** 45K
- **Budget:** wall [35m] | tool calls [90] | thinking [full]
- **Budget exceptions:** none (`go list -tags e2e ./e2e/...` ~10s per call)
- **Concurrency Group:** G1 (file-disjoint from 01/02/03)

## Goal

One helper partitions any Go package list into N deterministic, time-balanced
shards. Three CI jobs consume it (e2e-fast 6 shards, go-test 4, go-test-race
3 - Makefile targets in leaf 05, workflow matrices in leaves 06/07).

`select` prints the packages of shard I; `partition` prints the full
assignment as JSON for inspection/gates. Balance comes from a checked-in
per-package weights table seeded from the measured 2026-12-27..29 timings;
unknown packages take `default: 1.0`.

## Context

- Stdlib-only Python 3 (the gate asserts the import allowlist: argparse,
  json, sys, pathlib, typing, os, io, collections).
- Package lists arrive as newline-separated full import paths from
  `go list` on stdin (`--packages -`) or a file.
- Contract master.md ### C1 (CLI + algorithm + invariants), ### C2
  (weights file), ### C5 S1-S6 (gate assertions).
- `go list -tags e2e ./e2e/...` returns 149 paths at 6e4853d32;
  `go list ./...` returns 216. The helper never hardcodes counts.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `scripts/ci-shard.py` - does NOT exist (created here).
- `scripts/ci-shard-weights.json` - does NOT exist (created here).
- `scripts/ci-shard-selftest.sh` - committed gate (S1-S6), read-only.
- `scripts/e2e-affected.sh` - in-repo precedent for a python3-stdlib helper script style (header comment + `--help`).
- Measured top package seconds (used to seed C2): e2e/harness 212,
  e2e/suites/sovereign-parity 201, e2e/suites/session-affinity 191,
  e2e/suites/approval-wait 143, e2e/suites/delegate-seam 135,
  e2e/suites/turn-journal 129, e2e/suites/voice-omni 128,
  internal/daemon 117, internal/voicechild 117, internal/agent 107,
  internal/comm/http 99, internal/voice 95, internal/llm 85.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/ci-shard.py                 # executable; subcommands `select`, `partition` per C1
scripts/ci-shard-weights.json       # verbatim C2 content
```

### What This Leaf Consumes

- [C1] exact CLI surface: `--total N`, `--index I` (select only, 1-based),
  `--packages FILE` (`-` = stdin), `--weights FILE` (default
  `scripts/ci-shard-weights.json`), exit codes 0/2/4.
- [C2] exact weights JSON content (13 keys, `default: 1.0`, `version: 1`).
- [C5 S1-S6] the gate assertions that define done.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Create the weights file verbatim per C2 | Create: `scripts/ci-shard-weights.json` | `python3 -m json.tool scripts/ci-shard-weights.json >/dev/null && echo ok` | file absent | `ok`; 13 keys | Given the C2 JSON block; When written; Then it parses and carries version 1, default 1.0, source string, 13 weight keys |
| T2 | Write argument parsing + input reading (dedupe, strip blanks/CR, sort) + weights loading | Create: `scripts/ci-shard.py` | `python3 -m py_compile scripts/ci-shard.py` | file absent | compiles | Given `--packages -` with 12 lines incl. blanks; When loaded; Then the package list is deduped, blank-free, byte-sorted |
| T3 | Implement the LPT assignment (sort by (-weight, path); assign to least-loaded shard, ties -> lowest index) and `select` output | same file | `printf 'example.com/m/a\nexample.com/m/b\n' \| python3 scripts/ci-shard.py select --total 2 --index 1 --packages -` | file absent | prints one path, exit 0 | Given 2 packages and total 2; When select --index 1 runs; Then stdout has exactly the shard-1 package line and exit 0 |
| T4 | Implement `partition` JSON output, empty-shard exit 4, usage-error exit 2 paths, and the default weights path | same file | `go list -tags e2e ./e2e/... \| python3 scripts/ci-shard.py partition --total 6 --packages - \| python3 -m json.tool \| head -20` | file absent | valid JSON with 6 shards, indices 1..6 | Given the e2e universe; When partition --total 6 runs; Then JSON has total 6, default_weight 1.0, shards[0..5] with index/weight/packages and the union of packages equals the input |
| T5 | Run the committed gate; confirm S1, S2, S4, S5, S6 pass | same | `bash scripts/ci-shard-selftest.sh; echo "exit=$?"` | all FAIL (missing script) | S1,S2,S4,S5,S6 PASS; S3 may still FAIL on the race arm only (leaf 05 adds `RACE_PACKAGE_PATTERNS`) | Given the helper + weights; When the gate runs; Then five of six assertions PASS and the only remaining FAIL names `RACE_PACKAGE_PATTERNS missing from Makefile` |

Pinned implementation details (contract-level, so leaf 05 and the gate agree):

1. `argparse` with `subparsers(dest="cmd", required=True)`; a bad or
   missing flag exits 2 by argparse default - that is the contract's exit 2.
2. Validate manually and `sys.exit(2)` (message to stderr) when:
   `--total < 1`; `--index` missing/outside `1..total` (select); the
   packages file cannot be opened; the weights file cannot be opened or
   does not parse as JSON.
3. `--packages -` reads `sys.stdin` (all lines).
4. Package normalisation: strip whitespace + trailing `\r`, drop empty
   lines, `sorted(set(...))`.
5. Weight lookup: `weights.get(pkg, default)` where `default =
   float(raw.get("default", 1.0))`; values cast with `float(...)`.
   Malformed weights (non-numeric value) -> `sys.exit(2)`.
6. Assignment: `order = sorted(pkgs, key=lambda p: (-weight(p), p))`;
   `load = [0.0] * total`; for each pkg pick `min(range(total),
   key=lambda k: (load[k], k))`; append pkg to `shards[k]`; `load[k] += w`.
   Before emitting, `sorted()` each shard's package list (byte order).
7. `select`: if the shard list is empty -> `sys.exit(4)` with empty stdout.
8. `partition`: `json.dumps({...}, indent=2)` plus newline; `weight` rounded
   with `round(load[i], 3)`; `default_weight` echoed as the float used.
9. `select` writes ONLY the package lines on stdout (no header), so
   `go test ... $(go list ... | ci-shard.py select ...)` works.

## Self-Verification Checklist

- [ ] `scripts/ci-shard.py` and `scripts/ci-shard-weights.json` exist at the exact paths
- [ ] `python3 -m py_compile scripts/ci-shard.py` clean; stdlib-only imports (no third-party)
- [ ] `bash scripts/ci-shard-selftest.sh` shows `PASS: S1`, `S2`, `S4`, `S5`, `S6` (S3 may fail only on `RACE_PACKAGE_PATTERNS missing` until leaf 05)
- [ ] Exit codes verified by hand: bad flag -> 2, `--total 0` -> 2, `--index` out of range -> 2, empty shard -> 4
- [ ] Only the two files created; the gate script and every other file untouched
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/ci-shard.py` (created), `scripts/ci-shard-weights.json` (created)
2. **Verify command + output:** `bash scripts/ci-shard-selftest.sh` full PASS/FAIL block + exit code; plus one `partition --total 6` JSON sample (first 20 lines)
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] CLI flags/exit codes/JSON keys match C1 character-for-character
- [ ] Algorithm is the pinned LPT: `sorted(key=(-w, path))`, assign to
      `min(range(total), key=(load, idx))`, shards sorted before output
- [ ] Weights file equals the C2 JSON (13 keys, `version: 1`, `default: 1.0`, `source` present)
- [ ] No hardcoded package counts or path special cases
- [ ] `git diff -- scripts/ci-shard-selftest.sh` empty (gate frozen)
- [ ] No debug artifacts (`print` debugging), no TODO, no line-number corruption
- [ ] Determinism: running `partition` twice on the same input yields byte-identical output

Output: APPROVED or specific gaps with file + line references.

## Notes

- Leaf 05 (Makefile) consumes `scripts/ci-shard.py select` with `--packages -`
  piped from `go list`; that is why `-` must read stdin.
- S3's race arm reads `RACE_PACKAGE_PATTERNS` from the Makefile; leaf 05
  adds that line. Do not add it yourself (Makefile is out of this leaf's
  write set).
