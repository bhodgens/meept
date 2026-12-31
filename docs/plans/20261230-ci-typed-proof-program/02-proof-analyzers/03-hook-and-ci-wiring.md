# Mapany Hook + CI Wiring - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add `.githooks/pre-commit-mapany`, register it as one entry in the
  `.githooks/pre-commit` parallel hook table, and add one `mapany` step to the
  `go-static-analysis` job in `.github/workflows/ci.yml`.
- **Dependencies:** 01-mapany-analyzer (analyzer runs); 02-baseline-ratchet
  (baseline file + growth check script exist, called from CI/hook)
- **Estimated Context:** 45K
- **Budget:** wall [15m] | tool calls [50] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Make the ratchet unbypassable: the commit-time hook runs the analyzer on staged
Go files (or the whole tree in CI mode), and a CI step runs it in
`go-static-analysis` beside the existing project analyzers so a push cannot land
with new findings. The hook also runs the baseline growth refusal so a grown
baseline cannot slip in.

## Context

- Hook entry table format (`.githooks/pre-commit:236-260`):
  `idx|name|blocking|snapshot|label`, last entry is `23|pre-commit-devbuild-install-pin|...`.
  Add `24|pre-commit-mapany|1|1|Checking for new map[string]any in seam packages...`
  and update the header comment's `[n/23]` count to `[n/24]`
  (`.githooks/pre-commit:2-28`). Snapshot=1: the analyzer is a Go tool and must
  run on the prepared-commit tree like mutexio (`pre-commit:241`).
- Hook template: `.githooks/pre-commit-mutexio` (bash 3.2-compatible header,
  `repo_root=$(git rev-parse --show-toplevel ...)`, staged-file collection,
  exclude nested modules such as `sdk/go`).
- CI step placement: `.github/workflows/ci.yml:103-112` (mutexio + predid
  steps) inside job `go-static-analysis` (`:31`).
- Growth check CLI (leaf 02): `scripts/mapany-baseline-growth-check.sh --base-ref <ref>`
  exit 0 ok, 1 growth, 2 bad input. In CI use the PR base / previous commit; in
  the hook use `HEAD` (staged baseline is not committed yet — run against `HEAD`
  and if the baseline file is staged, compare the staged blob; keep it simple:
  only run the growth check when the baseline file is staged).

## Verified Anchors

- `.githooks/pre-commit:236-260` - `ENTRIES="..."` hook table (entry 23 last).
- `.githooks/pre-commit:2-3` - header comment "numbered as [n/23]".
- `.githooks/pre-commit-mutexio:1-35` - hook script template.
- `.github/workflows/ci.yml:103-112` - project analyzer steps in `go-static-analysis`.
- `.githooks/pre-commit-deadcode:1-60` - baseline ratchet hook shape (blocks NEW findings vs baseline).
- `scripts/mapany-baseline-growth-check.sh` - called by hook/CI.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
.githooks/pre-commit-mapany    executable (chmod +x); exit 1 blocks the commit
.githooks/pre-commit           one added entry 24|pre-commit-mapany|1|1|<label>
.github/workflows/ci.yml       one added step "mapany analyzer" running
                               go run ./tools/analyzers/mapany/ ./internal/... ./pkg/... ./cmd/...
                               plus the growth check step
```

### What This Leaf Consumes

- [C3 mapany] - analyzer CLI + baseline path `tools/analyzers/mapany/baseline.txt`.
- [B2-2 gate registration] - entry numbering, snapshot flag, file paths.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write the hook script | Create: `.githooks/pre-commit-mapany` (+ `chmod +x`) | `bash -n .githooks/pre-commit-mapany && bash .githooks/pre-commit-mapany` | n/a | exits 0 on a clean tree; nonzero when a seeded new `map[string]any` is present in a seam package (seed then revert) | Given no new findings; When run; Then exit 0 with a short pass line; Given a grown baseline staged; Then exit 1 |
| T2 | Register in the hook table | Modify: `.githooks/pre-commit` (one ENTRIES line + header count) | `bash -n .githooks/pre-commit` | n/a | entry 24 present exactly once; header says 24 | Given a commit in a repo with the hooks path; When the chain runs; Then the mapany hook output appears in numbered order |
| T3 | Add CI steps | Modify: `.github/workflows/ci.yml` (go-static-analysis job, after predid step) | diff review + `grep -n mapany .github/workflows/ci.yml` | n/a | analyzer step + growth-check step present; job name unchanged | Given a PR; When CI runs; Then the step fails on a new finding in a seam package |

**Hook behavior:** collect staged `.go` files (like `pre-commit-mutexio`);
exclude nested modules; if none are in the seam packages, skip with exit 0
(fast path); otherwise run `go run ./tools/analyzers/mapany/ -baseline <root>/tools/analyzers/mapany/baseline.txt ./internal/rpc/... ./internal/comm/http/... ./internal/config/...`
(snapshot mode: run against `$REPO_ROOT`/the snapshot dir the dispatcher passes,
matching how `pre-commit-mutexio` resolves its tree). If
`tools/analyzers/mapany/baseline.txt` is staged, also run
`scripts/mapany-baseline-growth-check.sh --base-ref HEAD` and block on exit 1.

**CI steps:**
- `- name: mapany analyzer` / `run: go run ./tools/analyzers/mapany/ ./internal/... ./pkg/... ./cmd/...`
- `- name: mapany baseline growth check` / `run: scripts/mapany-baseline-growth-check.sh --base-ref "${{ github.event.pull_request.base.sha || github.event.before }}"` (empty/zero sha -> ``HEAD~1``).

## Self-Verification Checklist

- [ ] `bash -n .githooks/pre-commit .githooks/pre-commit-mapany` clean
- [ ] `.githooks/pre-commit-mapany` is executable; skips cleanly when no seam Go files staged
- [ ] Entry 24 present exactly once; header count updated; no duplicate numbers
- [ ] `ci.yml` analyzer step added once in `go-static-analysis`; no job rename
- [ ] Only the three files edited
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** `bash -n`, hook run, `grep -n mapany ci.yml`
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Hook blocks on new finding AND on staged baseline growth; fast-path skip harmless
- [ ] Snapshot flag/behavior consistent with `pre-commit-dispatch-lib`
- [ ] Hook table entry syntax matches neighbours; no double numbering
- [ ] CI step only in `go-static-analysis`; base-ref expression safe when empty
- [ ] No debug artifacts; no unrelated ci.yml edits (no sharding/dedupe)

Output: APPROVED or specific gaps with file:line.

## Notes

- Do NOT touch `code-quality.yml` or any job structure — the short-term tree
  `docs/plans/20261230-ci-immediate-wins/` owns dedupe/sharding.
- YAML check: the repo's `python-audits` job has bash syntax checks for
  `.githooks/*`; your hook is included automatically if its shebang is bash.
