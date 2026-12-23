# Audit CLI (C4) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks using TDD. Gate
> tests exist (committed). Do NOT commit. Do NOT use read_file on
> existing sources. Write once, never read back.

## Meta

- **Parent:** orchestrator.md (03-closeout-enforcement)
- **Scope:** `meept worktree audit` command
- **Dependencies:** 00T-closeout-gates TESTS_VALIDATED
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B (file-disjoint from 01-config-schema)

## Goal

`meept worktree audit [--json]` classifies every linked worktree into
the four classes with the ruled exit-code postures. It is the logic the
closeout hook shells out to.

## Context

- cmd/meept/ - command registration; follow the existing command tree style
- git plumbing: `git worktree list --porcelain`, `git merge-base
  --is-ancestor`, `git status --porcelain` - exec git directly, plain
  fixtures
- Liveness: a process cwd scan; keep it behind a seam so tests inject it

## Verified Anchors

- .githooks/pre-commit-worktree-closeout:20-54 - the porcelain parsing
  loop this supersedes (grep-confirmed; reuse its block-parse shape)

## Interface Contracts (From Parent)

- [C4] verbatim: classes, exit postures (off/warn/push), --json lines,
  repo resolution from --repo flag or Getwd (CLI may Getwd), hook shells
  out to this command, hook never parses config.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Audit command + classification | Create: cmd/meept/worktree.go (or the package's command file per local style); core logic file as local style dictates | `go test ./cmd/meept/ -run TestWorktreeAuditClassifiesViolations` | command undefined | classification green | Given temp repo, four worktree classes; audit reports each class exactly |
| T2 | Exit-code postures + closeout_gate read | Modify: the same files; the command reads hygiene.closeout_gate for its posture (CLI may load user config directly - it runs on the user's shell) | `go test ./cmd/meept/ -run TestWorktreeAuditExitCodes` | undefined | postures green | Given each mode; exit codes per [C4] |
| T3 | JSON mode | Modify: same | `go test ./cmd/meept/ -run TestWorktreeAuditJSON` | undefined | JSON green | one object per violation, stdout |

## Self-Verification Checklist

- [ ] Gate tests pass unmodified
- [ ] Liveness behind an injectable seam
- [ ] go build ./... clean
- [ ] No daemon dependency: the command works standalone against any repo

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] Exit postures exact
- [ ] --repo flag or Getwd, never daemon state
- [ ] No scope creep

## Notes

The command reads hygiene.closeout_gate to decide its exit posture, but
the HOOK passes the mode explicitly as an argument (the hook gets it
from `meept config get hygiene.closeout_gate` output at hook runtime, or
the audit command supports a --mode override flag the hook uses). Pick
one mechanism, document it in the command's help text, and keep the
hook side dumb. --mode override is the simpler contract: prefer it.
