# gofmt: internal/agent pin tests - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Run `gofmt -w` on the two named files ONLY. No logic edits, no renames,
> no new files. Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat/grep. After writing a file, do NOT
> read it back - write once and stop. Report what you changed, files
> touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Make `gofmt` clean for the two `internal/agent` pin tests so
  the `gofmt (make fmt-check)` gate in ci.yml (go-static-analysis) stops
  failing on them.
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall [15m] | tool calls [40] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** G1 (file-disjoint from 02/03/04)

## Goal

`bash scripts/fmt-check.sh` (the `make fmt-check` gate, ci.yml:95-96)
reports 5 unformatted files at 6e4853d32. Two are in `internal/agent`:

- `internal/agent/turn_lease_heartbeat_pin_test.go` - struct-method
  alignment on the `leaseLaneFake` fake (one line loses a space).
- `internal/agent/turn_lease_resume_pin_test.go` - `countingChatter.Config()`
  one-liner gets wrapped to three lines.

This leaf fixes those two. Sibling leaf 02 fixes the three
`e2e/suites/*` files. Together they make `make fmt-check` exit 0 - the
first half of the green baseline (master.md R1 / Rulings R1).

## Context

- The gate is `scripts/fmt-check.sh`, invoked by `make fmt-check`
  (`Makefile:957`) and by ci.yml step `gofmt (make fmt-check)` (:95-96).
  It runs `gofmt -l` over the tree (excluding worktrees) and fails when
  the list is non-empty.
- The ci.yml comment at :88-94 says this gate is EXPECTED TO FAIL until
  the sweep lands; after this tree it must stay green (do NOT edit the
  comment - it is out of this leaf's write set; leaf 06 owns ci.yml).
- `gofmt -l internal pkg cmd` reports exactly these two files today.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `internal/agent/turn_lease_heartbeat_pin_test.go:29` - `func (f *leaseLaneFake) Get(string) *session.Session                  { return nil }` - extra space before `{`; gofmt wants single-space alignment per the `GetByConversationID` line at :30.
- `internal/agent/turn_lease_resume_pin_test.go:67` - `func (c *countingChatter) Config() *llm.ModelConfig { return &llm.ModelConfig{ModelID: "counting-chatter"} }` - gofmt wraps the body onto its own lines.
- `scripts/fmt-check.sh` - the gate script (read-only for this leaf).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/agent/turn_lease_heartbeat_pin_test.go   # gofmt -w output only
internal/agent/turn_lease_resume_pin_test.go      # gofmt -w output only
```

### What This Leaf Consumes

- Nothing from other leaves. [C7] scope envelope: these two files are the
  sanctioned gofmt exception (Rulings R1).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Record the pre-state: both files listed by `gofmt -l` | (none - read only) | `gofmt -l internal/agent/turn_lease_heartbeat_pin_test.go internal/agent/turn_lease_resume_pin_test.go` | n/a | lists both files before the fix | Given 6e4853d32; When `gofmt -l` runs on the two paths; Then both are printed |
| T2 | Run `gofmt -w` on exactly these two files | Modify: `internal/agent/turn_lease_heartbeat_pin_test.go`, `internal/agent/turn_lease_resume_pin_test.go` | `gofmt -l internal/agent/turn_lease_heartbeat_pin_test.go internal/agent/turn_lease_resume_pin_test.go` | lists both files pre-fix | prints nothing, exit 0 | Given the two files are unformatted; When `gofmt -w <file1> <file2>` runs; Then `gofmt -l` prints no path |
| T3 | Confirm the change is formatting-only and the package still vets | same | `git diff --stat -- internal/agent/` then `go vet ./internal/agent/` | n/a | diff touches only the 2 files; vet exits 0 | Given the gofmt output; When the diff is inspected; Then only whitespace/line-wrapping changed (no tokens added/removed) and `go vet ./internal/agent/` exits 0 |

Commands (exact):

```bash
gofmt -w internal/agent/turn_lease_heartbeat_pin_test.go internal/agent/turn_lease_resume_pin_test.go
gofmt -l internal/agent/turn_lease_heartbeat_pin_test.go internal/agent/turn_lease_resume_pin_test.go   # expect: no output
bash scripts/fmt-check.sh || true     # expect: list shrinks to the 3 e2e/suites files (leaf 02 owns them)
go vet ./internal/agent/
```

Do NOT run `make fmt` (whole-tree) - it would reformat files outside this
leaf's write set. Use `gofmt -w` with the two explicit paths.

## Self-Verification Checklist

- [ ] `gofmt -l internal/agent/turn_lease_heartbeat_pin_test.go internal/agent/turn_lease_resume_pin_test.go` prints nothing
- [ ] `git diff` for these two files is formatting-only (no token changes)
- [ ] `go vet ./internal/agent/` exits 0
- [ ] Only the two files touched; nothing else in the tree modified
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `internal/agent/turn_lease_heartbeat_pin_test.go`,
   `internal/agent/turn_lease_resume_pin_test.go`
2. **Verify command + output:** `gofmt -l <both>` (expect empty) and
   `git diff --stat -- internal/agent/` output
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Both files are gofmt-clean and the diff is whitespace/line-wrap only
- [ ] `scripts/fmt-check.sh` no longer lists these two files
- [ ] No other file changed (`git status --short` shows only the two)
- [ ] No debug artifacts, no TODO, no line-number corruption
- [ ] No `git add` / `git commit` performed

Output: APPROVED or specific gaps with file + line references.

## Notes

- The remaining 3 fmt-check offenders are leaf 02's; if this leaf lands
  alone `make fmt-check` still exits 1 listing those 3 - expected.
- `go vet ./internal/agent/` may take ~30-60s (large package); that is the
  only slow step in this leaf.
