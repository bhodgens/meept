# Cache Seeding on Main + Measurement-Gated Runner Decision - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add cache seeding for the rebuilt tool binaries on `push: main`
  (golangci-lint, deadcode) in `ci.yml`, and write
  `docs/ci/runner-decision.md` from the measured timing report with an explicit
  GO/NO-GO and revisit condition.
- **Dependencies:** 04/01-ci-timing-report (report numbers in `docs/ci/ci-timing.md`)
- **Estimated Context:** 60K
- **Budget:** wall [25m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C1

## Goal

`ci.yml` already uses `actions/setup-go` with `cache: true` for module/build
caches, but it rebuilds tool binaries from source every run: golangci-lint
(`ci.yml:60-86`, comment: "build from source; prebuilt binaries lag the
toolchain") inside the 367s static-analysis job, and deadcode
(`ci.yml:361-362`, `go install golang.org/x/tools/cmd/deadcode@v0.52.0`). Seed
those tool caches on `main` so PRs restore them. Then, using the 04/01 report,
write the runner paydown decision as a measured table — a NO-GO is a valid
outcome.

## Context

- Cache scope rules: GitHub Actions caches are writable on the default branch
  (`push: main`) and readable by PRs. Seed on `main` with
  `if: github.event_name == 'push' && github.ref == 'refs/heads/main'` for the
  save; restore on all events (`actions/cache@v4` with the same `key` does both,
  so use `restore-keys` plus a `save` guard or a two-step restore/save).
- Keys must include the tool version / Go version so a toolchain change
  invalidates: e.g. `golangci-lint-${{ runner.os }}-<golangci-version>` and
  `deadcode-${{ runner.os }}-v0.52.0`.
- Do NOT cache e2e binaries or fixtures (stale-test false greens).
- Runner decision: no runner change lands in this leaf without a measured table;
  the table columns are frozen in ../orchestrator.md B4-1.
- `docs/ci/ci-timing.md` (leaf 01) holds baseline numbers: e2e-fast 1994s
  critical path, go-test 841s, race 620s, static analysis 367s, deadcode 188s,
  code-quality analyzers 420s + unit tests 428s (brief baseline). Use the
  numbers actually recorded in `docs/ci/ci-timing.md`, quoting the run id.

## Verified Anchors

- `.github/workflows/ci.yml:60-86` - golangci-lint built from source (`go install .../golangci-lint/v2/cmd/golangci-lint@latest`).
- `.github/workflows/ci.yml:361-362` - deadcode pinned `v0.52.0` install.
- `.github/workflows/ci.yml:42-46` - setup-go with `cache: true` (module/build cache already on).
- `.github/workflows/ci.yml:404-415` - `ci-success` needs set (critical path set).
- `docs/ci/ci-timing.md` - baseline report from leaf 01 (run id + numbers).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
.github/workflows/ci.yml           # cache restore/save steps for tool binaries (main seeds, PR restores)
docs/ci/runner-decision.md         # measured decision table: | option | PR critical path (measured) |
                                   # queue wait (measured) | cost/month | verdict | revisit condition |
```

### What This Leaf Consumes

- [C5 timing report] - numbers from `docs/ci/ci-timing.md`.
- [B4-1 decision columns] - table header and verdict vocabulary (GO / NO-GO).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add tool-binary cache restore/save steps | Modify: `.github/workflows/ci.yml` (go-static-analysis job: golangci-lint step; deadcode job: install step) | diff review + `grep -n 'actions/cache' .github/workflows/ci.yml` | n/a | cache steps present; save guarded to `push` on `main`; keyed by tool version + OS | Given a PR; When the job runs; Then cache restores without writing; Given a push to main; Then cache saves |
| T2 | Write the runner decision doc | Create: `docs/ci/runner-decision.md` | `grep -n 'GO\|NO-GO\|revisit' docs/ci/runner-decision.md` | n/a | table with options: (a) status quo ubuntu-latest 2-core, (b) larger GitHub runner, (c) self-hosted; each has measured PR critical path and queue wait from `docs/ci/ci-timing.md`, cost/month estimate labelled as estimate, verdict GO/NO-GO, revisit condition | Given the measured table; When read; Then no option is marked GO without measured numbers; NO-GO rows name the threshold that would flip them (e.g. e2e-fast critical path > 1800s after sharding) |
| T3 | Measure the cache effect expectation | (in the doc) | `python3 scripts/ci-timing-report.py --run <next-run-id>` after the change lands (or state UNMEASURED if not yet run) | n/a | doc states the expected saving with the command to verify; no claimed saving without a post-change run id | Given no post-change run yet; Then the doc records `UNMEASURED — post-change run pending` |

## Self-Verification Checklist

- [ ] `ci.yml` cache steps present; save guarded to `push` on `main`; keys versioned
- [ ] No e2e fixture/binary caching; no other ci.yml edits (no renames, no matrix)
- [ ] `docs/ci/runner-decision.md` follows the B4-1 table columns and has GO/NO-GO + revisit per option
- [ ] Numbers quoted from `docs/ci/ci-timing.md` with run id; estimates labelled
- [ ] Only the two files edited/created
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** both paths
2. **Verify command + output:** grep output + doc table
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Cache save is main-only; PR cannot poison the cache
- [ ] Cache keys include tool version; invalidation on toolchain change
- [ ] Decision table: measured numbers, GO/NO-GO, revisit condition; no runner swap staged
- [ ] No YAML key duplication; no job structure change (short-term tree owns that)
- [ ] No debug artifacts

Output: APPROVED or specific gaps with file:line.

## Notes

- If the golangci-lint step's `@latest` ref makes a stable cache key impossible,
  pin the version in the step command as part of T1 and record the pin in the
  report (the ci.yml comment at :60 already says prebuilt binaries lag the
  toolchain, so build-from-source stays).
