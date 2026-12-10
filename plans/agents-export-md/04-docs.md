# Leaf 04: employees.md docs — export/share section

> DISPATCH INSTRUCTION: implement every task below in the assigned worktree,
> run the verify commands, report results. Do NOT run git commit. Do NOT run
> git add. The orchestrator handles all git operations.

- Parent: plans/agents-export-md/master.md
- Scope: edit `docs/workflows/employees.md` only
- Dependencies: contracts C-1/C-2 pinned in master.md
- Estimated context: ~20K
- **Budget:** wall 10 min | tool calls 10-25 | thinking low

## Interface Contract (exposes to siblings — frozen)

Docs-only. Surface being documented (exact commands):

- `meept agents export <id> [path]` — writes the hired employee's definition
  + constitution as an EMPLOYEE.md (stdout when path omitted or `-`).
- Share flow: export -> send the .md -> recipient runs
  `meept agents validate <file>.md` then `meept agents create <file>.md`.
- Source-of-truth statement: the sqlite store stays authoritative at
  runtime; amendments go through `agents amend`; editing an exported file
  and re-creating is operator intent, not sync.

## Tasks

1. Read `docs/workflows/employees.md` (find the markdown-authoring /
   create-update section; match heading levels and tone).
2. Add a short "Sharing employees as markdown" section covering the
   contract above, with the three commands in a fenced block. Note the
   round-trip guarantee: exported files re-parse through the existing
   `agents create <file>.md` path.
3. Verify: `make agents-check` in the worktree passes (AGENTS.md pointer
   gate unaffected); no other docs touched.

## Self-Verification Checklist

- [ ] One new section; heading style matches the file.
- [ ] Commands byte-match the C-2 surface.
- [ ] `make agents-check` passes.
- [ ] No git add / git commit run.

## Review Checklist (orchestrator)

- [ ] Doc update exists (repo rule: feature code changes need a doc update).
- [ ] No invented flags (`--print` etc.) beyond the pinned surface.
