# Affected-Only PR E2E Policy - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add `scripts/e2e-pr-scope.sh` (merge-base diff -> `scripts/e2e-affected.sh`)
  with an offline selftest, and change the `e2e-fast` job step in
  `.github/workflows/ci.yml` so PRs run affected suites and `main` runs full
  `make e2e-fast`.
- **Dependencies:** none functionally (dispatched parallel with 03/02)
- **Estimated Context:** 55K
- **Budget:** wall [25m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C2

## Goal

`e2e-fast` (1,994s critical path, 144 packages) runs on every PR.
`scripts/e2e-affected.sh` already maps changed paths through
`e2e/manifest.json` to affected suites and accepts paths on stdin
(`scripts/e2e-affected.sh:1-35`). This leaf computes the PR's changed paths
against the merge-base with the base branch and pipes them into the existing
script; `push` to `main` keeps the full `make e2e-fast`. No sharding, no job
restructuring (short-term tree owns those).

## Context

- `ci.yml` e2e-fast job: `:290-320`; checkout `:299` (default shallow clone),
  setup `:301-310`, run step `:312-320` -> `run: make e2e-fast`.
- `scripts/e2e-affected.sh` usage: paths on stdin (no `--list`) run the suites;
  `--list` prints names. Env `MEEPT_E2E_GO_TEST_CMD` is a stub seam (offline
  tests), see `scripts/e2e-affected.sh:30-35`.
- GitHub PR context: `github.event_name == 'pull_request'`,
  `github.base_ref` (branch name). The step must fetch the base explicitly
  because the default checkout is depth 1:
  `git fetch --no-tags --depth=1 origin "${{ github.base_ref }}"` then
  `git merge-base HEAD FETCH_HEAD`.
- Fallback rule (safe): if the merge-base cannot be resolved (fork PR / fetch
  failure), run the full `make e2e-fast` and print a loud notice. Never run
  zero suites silently.

## Verified Anchors

- `.github/workflows/ci.yml:290-320` - `e2e-fast` job; `:299` checkout; `:312-320` run step (`run: make e2e-fast`).
- `.github/workflows/ci.yml:404-418` - `ci-success` aggregate gate (must keep needing `e2e-fast`).
- `scripts/e2e-affected.sh:1-35` - stdin path input, `--list`, `MEEPT_E2E_GO_TEST_CMD` stub seam.
- `Makefile:1899-1900` - `e2e-affected: bash scripts/e2e-affected.sh --from-diff`.
- `scripts/e2e-census-selftest.sh:1-40` - bash selftest battery conventions (mktemp, MIN_CASES, FAIL counter).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/e2e-pr-scope.sh [--base-ref <ref>] [--list]
  --base-ref default: origin/main
  Resolves merge-base(HEAD, base-ref); pipes `git diff --name-only <base> HEAD`
  into scripts/e2e-affected.sh [--list]. Exit 2 when merge-base is unresolvable
  (caller falls back to full suite).
scripts/e2e-pr-scope-selftest.sh   # offline battery; MIN_CASES >= 4
```

`ci.yml` e2e-fast run step (replaces `run: make e2e-fast`):
```yaml
      - name: Run hermetic e2e suites
        run: |
          if [ "${{ github.event_name }}" = "pull_request" ]; then
            git fetch --no-tags --depth=1 origin "${{ github.base_ref }}"
            if bash scripts/e2e-pr-scope.sh --base-ref FETCH_HEAD; then
              exit 0
            elif [ $? -eq 2 ]; then
              echo "::warning::merge-base unavailable; running the full e2e suite"
              make e2e-fast
            else
              exit 1
            fi
          else
            make e2e-fast
          fi
```

### What This Leaf Consumes

- [B3-2 helper contract] - CLI names and exit codes.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write the scope helper | Create: `scripts/e2e-pr-scope.sh` (+chmod +x) | `bash -n scripts/e2e-pr-scope.sh` | n/a | syntax clean | Given a repo with a feature branch change in `internal/agent/x.go`; When run with `--base-ref main --list`; Then it prints the suites `e2e-affected.sh --list` selects for that path |
| T2 | Offline selftest | Create: `scripts/e2e-pr-scope-selftest.sh` | `bash scripts/e2e-pr-scope-selftest.sh` | battery written before helper is finalized | exit 0; prints case count >= 4 | Given a scratch git repo with main + branch commits touching (a) `internal/agent/x.go`, (b) `docs/x.md`, (c) an unmapped new package; When helper runs with `--list`; Then (a) selects agent suites, (b) selects none/smoke per `e2e-affected.sh` default, (c) smoke fallback; Given an unresolvable base; Then exit 2 |
| T3 | Wire the CI step | Modify: `.github/workflows/ci.yml:312-320` (single step body) | diff review + `grep -n 'e2e-pr-scope\|make e2e-fast' .github/workflows/ci.yml` | n/a | PR branch uses helper; push main uses `make e2e-fast`; `ci-success` untouched | Given a PR event; When the job runs; Then only affected suites execute; Given push to main; Then full `make e2e-fast` executes |

**Selftest cases (minimum):**
1. mapped go change -> expected suite list from `e2e-affected.sh --list`
2. doc-only change -> empty or smoke per script default (assert the current
   documented behavior, do not invent)
3. unmapped new package -> smoke fallback
4. unresolvable base ref -> exit 2

Use `git init` scratch repos under `mktemp -d` (mirror
`scripts/e2e-census-selftest.sh` fixture style); set
`MEEPT_E2E_GO_TEST_CMD` to a stub for the non-`--list` case if you execute one.

## Self-Verification Checklist

- [ ] `bash -n scripts/e2e-pr-scope.sh scripts/e2e-pr-scope-selftest.sh` clean
- [ ] `bash scripts/e2e-pr-scope-selftest.sh` exits 0 with case count ≥ 4
- [ ] `ci.yml` change is confined to the e2e-fast run step; `ci-success` still needs `e2e-fast`
- [ ] `make e2e-fast` path preserved for push to main; fallback to full suite on exit 2
- [ ] Only the three files touched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** selftest output + ci.yml diff
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] No silent zero-suite run: merge-base failure -> full suite
- [ ] `e2e-affected.sh` and `e2e/manifest.json` unmodified
- [ ] `ci.yml` YAML valid; no job rename; no sharding/matrix changes
- [ ] Selftest offline (no network/daemon), bash 3.2 compatible, non-vacuity floor
- [ ] No debug artifacts

Output: APPROVED or specific gaps with file:line.

## Notes

- Short-term tree `docs/plans/20261230-ci-immediate-wins/` may edit the same
  `ci.yml` (sharding/dedupe); this leaf's diff is the single run-step body so a
  rebase is mechanical. After sharding, `e2e-fast` becomes a matrix and the same
  run-step body executes per shard: pass the shard's affected-suite subset
  through unchanged (the helper takes changed paths on stdin, so a shard simply
  runs its share of the selected suites — do NOT add shard filtering in this leaf).
- Do not change `timeout-minutes` on the job in this leaf.
