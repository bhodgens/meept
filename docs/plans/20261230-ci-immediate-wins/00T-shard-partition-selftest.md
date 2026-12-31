# Shard Partition Self-Test (00T gate) - Implementation Leaf

> **For the implementing agent:** You are the test implementer for this leaf.
> Write the TEST SCRIPT ONLY - do NOT create `scripts/ci-shard.py`, do NOT
> create `scripts/ci-shard-weights.json`, do NOT touch the Makefile or any
> workflow. The script must fail RED today for the documented reason
> (`scripts/ci-shard.py` does not exist yet). Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file
> on existing source files - explore with search_files or terminal
> cat/grep. After writing a file, do NOT read it back - write once and
> stop. Report what you wrote, the RED output, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Write `scripts/ci-shard-selftest.sh`, the pure-bash + python3
  stdlib gate test proving the shard partition is total, disjoint,
  deterministic and non-trivial, that the weights file is well-formed and
  non-stale, and that `select` and `partition` agree.
- **Dependencies:** none (contract-only on master.md C1, C2, C5 S1-S6)
- **Estimated Context:** 40K
- **Budget:** wall [35m] | tool calls [90] | thinking [full]
- **Budget exceptions:** none (real-tree `go list` calls ~10s total)
- **Concurrency Group:** G0 (with the other two 00T leaves; disjoint files)

## Goal

Three CI jobs are about to be split across matrices (e2e-fast 6 shards,
go-test 4, go-test-race 3) by one partition helper,
`scripts/ci-shard.py` (leaf 04) driven from Makefile targets (leaf 05).
If the partition drops a package, runs one twice, or reshuffles from run
to run, CI silently stops testing code (or tests it twice). This leaf
ships the gate that makes those three failure modes impossible to merge:
coverage, disjointness, determinism/order-independence, balance, CLI exit
codes, weights schema + staleness, and select/partition agreement.

## Context

- Partition helper contract: master.md ### C1 (subcommands `select` and
  `partition`, args `--total/--index/--packages/--weights`, exit codes 0
  ok / 2 usage / 4 empty shard, LPT algorithm).
- Weights file contract: master.md ### C2 (`scripts/ci-shard-weights.json`,
  keys are full Go import paths `github.com/bhodgens/meept/...`).
- Assertion inventory S1-S6: master.md ### C5 (frozen IDs and semantics).
- Real-tree universes are computed at run time, never hardcoded:
  e2e = `go list -tags e2e ./e2e/...` (149 paths measured at 6e4853d32),
  unit = `go list ./...` (216 paths), race =
  `go list $(RACE_PACKAGE_PATTERNS)` where `RACE_PACKAGE_PATTERNS` is read
  from the Makefile line `^RACE_PACKAGE_PATTERNS :=` (leaf 05 owns it).
- This script runs in the ci.yml job `ci-shard-selftest` with
  `MEEPT_SELFTEST_REQUIRE_GO: "1"` and Go on PATH.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `Makefile:195-203` - `TEST_PACKAGE_PARALLELISM` / `GO_TEST_PACKAGE_FLAGS` (unchanged by this tree).
- `Makefile:1889-1890` - `e2e-fast:` target recipe `go test -tags e2e -count=1 ./e2e/... -p 2` (must survive).
- `Makefile:704` - `test:` target; `Makefile:732` - `test-toolprov:` target.
- `Makefile` has NO `RACE_PACKAGE_PATTERNS` today (leaf 05 adds it; S3 race tier fails until then - expected RED).
- `scripts/ci-shard.py` does NOT exist today (S1-S6 all fail via missing script - the documented RED).
- `scripts/ci-shard-weights.json` does NOT exist today.
- `scripts/e2e-census-selftest.sh` - precedent for a pure-bash selftest script (style reference only).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/ci-shard-selftest.sh   # executable, #!/usr/bin/env bash, set -euo pipefail
  assertions S1..S6 per master.md ### C5
  env: MEEPT_SELFTEST_REQUIRE_GO=1 -> fail (not skip) when `go` is missing
  prints "PASS: S<n> <text>" / "FAIL: S<n> <text>" (one per assertion),
  plus "[skip] S3 ..." lines when go is absent and the env var is unset
  exit 0 iff every assertion passed (skips allowed only when REQUIRE_GO unset)
```

### What This Leaf Consumes

- [C1] `scripts/ci-shard.py select|partition --total N --index I --packages FILE [--weights FILE]`
- [C2] `scripts/ci-shard-weights.json`
- [C3] `RACE_PACKAGE_PATTERNS` in `Makefile` (grep `^RACE_PACKAGE_PATTERNS :=`)
- [C5 S1-S6] assertion list and semantics

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Harness: repo-root cd, tmp dir, run-all-then-exit, PASS/FAIL helpers, helper to run `scripts/ci-shard.py` capturing exit code | Create: `scripts/ci-shard-selftest.sh` (chmod +x) | `bash scripts/ci-shard-selftest.sh; echo "exit=$?"` | Script reports FAIL for S1-S6 (missing `scripts/ci-shard.py`), exits non-zero | exit 0 with all PASS | Given the harness; When the script runs; Then every assertion prints one PASS/FAIL line and the exit code is 0 iff none failed |
| T2 | S1: embedded 12-path fixture, total 3 - union == input, pairwise disjoint, all shards non-empty, two runs byte-identical, reversed input identical, max shard weight <= 1.5 x (total/3) | same file | `bash scripts/ci-shard-selftest.sh 2>&1 \| grep -E '^(PASS\|FAIL): S1'` | `scripts/ci-shard.py` missing -> FAIL | `PASS: S1` | Given fixture `/tmp/.../fixture-packages.txt` (12 paths) and `/tmp/.../fixture-weights.json` (4 weighted packages); When `partition --total 3 --packages ... --weights ...` runs twice, and again on a reversed copy of the packages file; Then the four outputs are identical, union == 12 paths, disjoint, no empty shard, max weight <= 1.5 x ideal |
| T3 | S2: CLI exit codes - `--index 0` -> 2; `--index 4 --total 3` -> 2; `--total 0` -> 2; missing `--packages` -> 2; 2-package input `--total 6 --index 6` -> 4 with empty stdout | same file | `bash scripts/ci-shard-selftest.sh 2>&1 \| grep -E '^(PASS\|FAIL): S2'` | missing script (exit 2 from python "No such file") is NOT the same as the contract: record exact codes | `PASS: S2` | Given the fixture inputs; When `select` runs with each invalid argument set; Then the exit code is the pinned 2 or 4 and the empty-shard case prints nothing on stdout |
| T4 | S3: real-tree partition per tier (e2e/6, unit/4, race/3) - cover, disjoint, non-empty, deterministic repeat, weights keys all present in the union of the three universes; honour `MEEPT_SELFTEST_REQUIRE_GO` | same file | `bash scripts/ci-shard-selftest.sh 2>&1 \| grep -E '^(PASS\|FAIL\|\[skip\]): S3'` | missing script + missing `RACE_PACKAGE_PATTERNS` line | `PASS: S3` | Given `go` on PATH; When S3 runs `go list` for each tier and partitions with the real weights file; Then union == universe, pairwise disjoint, every shard non-empty, repeat identical, and every weights key appears in `e2e U unit U race` |
| T5 | S4: weights schema (JSON, version==1, default numeric>0, weights positive numbers with `github.com/bhodgens/meept/` prefix, non-empty `source`) and S5: `scripts/ci-shard.py` py_compile clean + stdlib-only imports | same file | `bash scripts/ci-shard-selftest.sh 2>&1 \| grep -E '^(PASS\|FAIL): S(4\|5)'` | weights file and script missing | `PASS: S4`, `PASS: S5` | Given `scripts/ci-shard.py` + `scripts/ci-shard-weights.json`; When S4/S5 parse them; Then schema passes and imports are within the stdlib allowlist (argparse, json, sys, pathlib, typing, os, io, collections) |
| T6 | S6: select == partition - for e2e total 6, `select --index I` output equals `partition.shards[I-1].packages` (sorted) for every I in 1..6 | same file | `bash scripts/ci-shard-selftest.sh 2>&1 \| grep -E '^(PASS\|FAIL): S6'` | missing script | `PASS: S6` | Given the e2e universe; When both subcommands run with total 6; Then shard I's select lines equal the partition JSON packages list for every I |

Implementation notes (pinned details so leaf 04 and this script agree):
1. Put the embedded S1 fixture in a single-quoted bash heredoc written to
   `$tmp/fixture-packages.txt`; paths like `example.com/m/pkg01` ..
   `example.com/m/pkg12`; `$tmp/fixture-weights.json` sets
   `pkg01: 30, pkg02: 28, pkg03: 25, pkg04: 20` and `default: 1`. Total
   weight = 30+28+25+20+8 = 111, ideal = 37, bound = 55.5; LPT ends at
   shards 33 / 33 / 45 (shard 3 holds 25+20), so the 1.5x balance
   assertion has margin and never sits on a floating-point equality
   boundary.
2. Parse `partition` output with `python3 -c 'import json,sys; ...'`
   (stdlib). Do NOT assume key order; read `shards`, `index`, `packages`,
   `weight`.
3. For S3 race tier: extract the pattern list with
   `sed -n 's/^RACE_PACKAGE_PATTERNS *:= *//p' Makefile`; if empty, FAIL S3
   with the message `RACE_PACKAGE_PATTERNS missing from Makefile`.
4. `go list` without tags on a module whose go.sum is incomplete fails; on
   CI the job has setup-go + checked-in go.sum, same as other jobs. Do not
   add `go mod download` here.
5. Keep the script under ~200 lines. Temp dir cleaned on exit via
   `trap 'rm -rf "$tmp"' EXIT`.

## Self-Verification Checklist

- [ ] `scripts/ci-shard-selftest.sh` exists at the exact path, executable,
      `#!/usr/bin/env bash`, `set -euo pipefail`
- [ ] Assertion IDs and semantics match master.md ### C5 S1-S6 exactly
- [ ] Prints one PASS/FAIL line per assertion; runs all assertions; exits
      non-zero if any failed
- [ ] Honours `MEEPT_SELFTEST_REQUIRE_GO=1` for S3
- [ ] RED today: script has no `scripts/ci-shard.py` to exercise - report the
      actual failure lines
- [ ] Only the new script is created; nothing else touched
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/ci-shard-selftest.sh` (created)
2. **Verify command + output:** `bash scripts/ci-shard-selftest.sh; echo "exit=$?"` - paste the PASS/FAIL block (expected RED: S1-S6 FAIL because `scripts/ci-shard.py` is absent)
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Test-only: no implementation files created or modified
      (`scripts/ci-shard.py`, `scripts/ci-shard-weights.json`, Makefile,
      workflows all untouched)
- [ ] S1-S6 match master.md ### C5 semantics (fixture cardinality, balance
      bound 1.5, exit codes 2/4, require-go behaviour)
- [ ] Determinism assertions compare full outputs across runs AND across a
      reversed input file (not merely "no error")
- [ ] The script would fail if a package were dropped or duplicated (spot
      check: does S1/S3 compare sorted lists with `sort`/`unique` counting,
      not set-membership only?)
- [ ] No debug artifacts, no TODO, no line-number corruption
- [ ] `git status --short` shows only `scripts/ci-shard-selftest.sh`

Output: APPROVED or specific gaps with file + line references.

## Notes

- Leaf 04 is responsible for `scripts/ci-shard.py` + the weights file
  matching C1/C2; leaf 05 for `RACE_PACKAGE_PATTERNS` in the Makefile.
  Nothing here may implement them.
- The `select` empty-shard exit code (4) is deliberately distinct from the
  usage error (2) so the Makefile recipe can tell "bad config" from "this
  shard has nothing to run".
