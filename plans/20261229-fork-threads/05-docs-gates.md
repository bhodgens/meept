# Docs + Gates + Branches Issue Handover - Top-Level Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. This is a docs/gates leaf - no product code.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files to copy line-numbered
> content. After writing a file, do NOT read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Update hand-written docs for the post-thread world, regenerate generated docs, run the full gate sweep, write the branches-review issue draft.
- **Dependencies:** 01-fork-core, 02-fork-surfaces, 03-threads-backend-removal, 04-gui-fork
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking low
- **Budget exceptions:** `make test -p 2` (~20m), `make docs-check` (~3m) - declared bounded sweeps.
- **Concurrency Group:** A
- **Audit references:** ruling 1a, 6c, R4 (branches review issue)

## Goal

Close the tree: docs match the new reality (`meept session fork`, no threads, fork action in GUI/TUI), generated docs are regenerated and clean, all gates pass, and the branches-review GitHub issue is ready to file as a paste-ready command.

## Context

- Hand-written docs mentioning threads: search `rg -n -i "thread" README.md docs --glob '!docs/generated/**' --glob '!docs/reference/generated/**'` and update/remove only true thread-feature text (session topic partitions). Leave unrelated "thread" words (e.g. OS threads, Go goroutine threads) alone.
- Docs that mention `meept branch fork` or the fork API: `docs/reference/http-api.md`, `docs/reference/http-api-complete.md`, `docs/reference/http-api/openapi.yaml` (fork endpoint docs stay valid; branch CLI docs change).
- Generated docs: `make docs-generate` and `go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt` (meept-development skill: both must be regenerated after any exported-surface or hand-doc change).
- AGENTS.md files: check `internal/session/AGENTS.md` and `internal/agent/AGENTS.md` for thread references and update.
- Branches code retained: internal/session/branch.go, cmd/meept/branch.go (list/navigate/tree), session_messages.parent_id/branch_id, sessions.leaf_message_id.

## Verified Anchors

- [docs/reference/http-api.md:305,355] - fork endpoint docs
- [docs/reference/http-api/openapi.yaml:4151] - fork path spec
- [docs/reference/http-api-complete.md:124] - fork endpoint table row
- [e2e/manifest.json] - suite manifest (session-fork registered by 02/00T)
- [internal/session/branch.go:20-65] - BranchManager (retained; issue anchor)
- [cmd/meept/branch.go:13-45] - branch CLI family (retained; issue anchor)
- [internal/session/store_sqlite.go:3059-3348] - ForkSession (realized fork contract)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
plans/20261229-fork-threads-branches-issue.md   // sibling file outside the tree dir
// paste-ready `gh issue create --title "review: branches concept and code (retained after thread removal)" --body-file ...` content
// docs regenerated: docs/generated/llms-readme-full.txt, docs/reference/generated/*
```

### What This Leaf Consumes

- C6 Threads removal end state (all removal leaves)
- C7 Branch handover doc (root orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Scrub hand-written thread docs | Modify README.md/docs files that describe the thread feature or `meept thread` | `rg -n -i "session\\.thread|meept thread|thread_selector|threads_enabled" README.md docs --glob '!docs/generated/**' --glob '!docs/reference/generated/**'` | thread feature text remains | zero matches | Given docs; Then no thread feature references |
| T2 | Update fork docs for session CLI/GUI | Modify docs that list fork commands/menus | `rg -n "branch fork" docs README.md` | stale command documented | zero matches (use `meept session fork`) | Given docs; Then session fork documented |
| T3 | Regenerate generated docs | Run `make docs-generate`; `go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt` | `make docs-check` | generated drift | docs-check green | Given regen; Then gate passes |
| T4 | Write branches issue draft | Create plans/20261229-fork-threads-branches-issue.md | `test -s plans/20261229-fork-threads-branches-issue.md` | file missing | file exists with title/body/command | Given file; Then contains ready `gh issue create` command + anchors |
| T5 | Full gate sweep | (no edits expected) | `go build ./... && go test ./internal/session/... ./internal/agent/... ./internal/services/... ./internal/comm/http/... ./internal/rpc/... ./cmd/meept/... && make docs-check` | failures | all green | Given tree; Then gates green |

## Self-Verification Checklist

- [ ] T1/T2 grep-zero verified
- [ ] `make docs-check` green
- [ ] Sibling issue file exists and is paste-ready
- [ ] No product code touched in this leaf
- [ ] No line-number corruption in docs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** docs paths + sibling issue file
2. **Verify command + output:** docs-check output + grep-zero output
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] Only thread-feature doc text removed (no unrelated thread words damaged)
- [ ] Generated doc diff is order-only plus removed thread symbols (no removed documented symbols other than threads)
- [ ] Issue draft has title, body with anchors, and a copy-paste `gh issue create` command
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- `gh issue create` is blocked for agents in this repo; the sibling file is the handover artifact for the owner to run.
- If `make test -p 2` is run, treat the ~20m runtime as a declared gate exception.
