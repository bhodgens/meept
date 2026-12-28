# Host-Side Eval Runner and Verified Promotion - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch runs a tests-first gate:
> the failing tests ALREADY EXIST and are committed - your job is to make
> them pass; do NOT delete, skip, weaken, or rewrite any gate test (report
> suspected-wrong gate tests to the orchestrator instead). Do NOT commit -
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or terminal
> cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** internal/swarm/eval.go: the Runner that evaluates a candidate directory on a clean throwaway copy and promotes only host-verified improvements.
- **Dependencies:** leaf 01 (consumes C1 Plan + C2 Store via the promote callback - coded against the contract, not the sibling's diff)
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Issues:** bhodgens/meept#482 (epic #480)
- **Audit references:** master.md contract C3

## Goal

Workers must never score themselves. This leaf builds the trust boundary:
the host copies a candidate into a fresh scratch tree, runs the plan's eval
command there, parses the score, and only when the score beats the incumbent
calls the promote callback. Same-package sibling leaf 03 owns referee.go -
do not create or edit that file.

## Context

The eval command is user-authored (e.g. `python3 eval.py`). It runs with
cwd = the scratch copy. The candidate's keep files (contract C1 Plan.Keep)
are copied over the base tree before the run. Score extraction: a line
`SWARM_SCORE: <number>` wins; otherwise the LAST finite float on stdout is
the score; no parse = error, never a silent 0.

- internal/swarm/plan.go (leaf 01) - Plan.Keep, Plan.EvalCommand
- nanoclimb reference semantics (do NOT open the clone; semantics here):
  evaluate_clean runs against a fresh tree per call, out-of-tree candidate
  paths are supported non-destructively. Out-of-tree candidates are a v2
  seam - v1 evaluates whole candidate directories only.

## Verified Anchors

- internal/swarm/plan.go - [Plan struct fields Keep []string, EvalCommand string, EvalTimeoutSecs int] - your inputs (grep-confirmed contract C1)
- plans/20261227-swarm-agent/master.md - contract C3 - exact signatures

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
type EvalResult struct{ Score float64; Output string; Duration time.Duration }
type Runner struct{...}
func NewRunner(plan *Plan) *Runner
func (r *Runner) EvaluateDir(dir string) (*EvalResult, error)
func (r *Runner) VerifyCandidate(candidateDir string, incumbent float64, promote func(map[string][]byte, float64) error) (bool, *EvalResult)
```

### What This Leaf Consumes

- C1 Plan - `ParsePlan` / fields per master.md - owning leaf 01
- C2 Store.LoadBest/PromoteBest semantics - via the injected promote callback only (no Store import dependency beyond the callback signature)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Score parser | Create: internal/swarm/eval.go (parser section) | `go test ./internal/swarm/ -run TestScoreParse -count=1` | TestScoreParse fails: parser missing | SWARM_SCORE: 880 wins over a later float; bare stdout `880\n` parses as last-finite-float; `no score` errors; non-finite/NaN lines skipped | Given stdout "SWARM_SCORE: 880\ngarbage 999"; When parse; Then score==880 |
| T2 | EvaluateDir clean-tree run | Create: internal/swarm/eval.go | `go test ./internal/swarm/ -run TestEvaluateDir -count=1` | EvaluateDir undefined | copies dir to throwaway scratch (t.TempDir), overlays keep files, runs EvalCommand with cwd=scratch + timeout, returns EvalResult; command exceeding EvalTimeoutSecs errors and the process is killed | Given a dir with eval printing SWARM_SCORE: 100 and timeout 5s; When EvaluateDir; Then Score==100, scratch removed after return |
| T3 | VerifyCandidate promotion gate | Create: internal/swarm/eval.go | `go test ./internal/swarm/ -run TestVerifyCandidate -count=1` | VerifyCandidate undefined | promote callback fires ONLY when IsBetter(score, incumbent); callback receives keep-file bytes keyed by relative keep path + score; worse/equal scores return (false, result) with no callback | Given candidate score 899 vs incumbent 900 (minimize); When VerifyCandidate; Then promoted==true and callback got score 899 |
| T4 | Kill-on-timeout process group | Modify: internal/swarm/eval.go | `go test ./internal/swarm/ -run TestEvalTimeout -count=1` | no timeout test | eval cmd sleeping past timeout returns error within timeout+2s, no orphan process (`pgrep`-style check via the test's own cmd.Process state) | Given eval `sleep 30` timeout=1; When EvaluateDir; Then error "timeout" and wall time < 5s |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] Interface contracts satisfied exactly (C3 signatures)
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - no referee.go, no loop.go in this leaf

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched and GREEN
- [ ] Contract C3 signatures match exactly
- [ ] Scratch trees always cleaned up (even on eval error/timeout)
- [ ] promote callback NEVER fires on worse/equal/parse-error scores
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Eval runs arbitrary user commands - keep cwd pinned to the scratch tree,
  never the workspace root, and never let output grow unbounded (bound the
  captured output to a tail, contract C3 Output field).
- Go float determinism pitfall: score comparisons go through
  Plan.IsBetter (epsilon), never raw `!=`.
