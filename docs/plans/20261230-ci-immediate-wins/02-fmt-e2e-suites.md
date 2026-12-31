# gofmt: e2e/suites pin tests - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Run `gofmt -w` on the three named files ONLY. No logic edits, no new
> files. Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat/grep. After writing a file, do NOT
> read it back - write once and stop. Report what you changed, files
> touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Make `gofmt` clean for the three `e2e/suites/*` pin tests so
  the `gofmt (make fmt-check)` gate in ci.yml (go-static-analysis) exits 0
  once leaf 01 also lands.
- **Dependencies:** none (leaf 01 is the sibling half of the same gate)
- **Estimated Context:** 25K
- **Budget:** wall [15m] | tool calls [40] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** G1 (file-disjoint from 01/03/04)

## Goal

`bash scripts/fmt-check.sh` (the `make fmt-check` gate, ci.yml:95-96)
reports 5 unformatted files at 6e4853d32. Three are in `e2e/suites`:

- `e2e/suites/task-state/task_state_test.go` - the `//lint:ignore U1000`
  doc comment line above `waitAnyTerminal` needs the blank `//` separator
  gofmt adds when a doc comment carries a directive.
- `e2e/suites/usage-rollup/rollup_contract_test.go` - an inline struct type
  in a slice literal gets expanded to multiple lines (+ comment alignment).
- `e2e/suites/voice-concurrency/fake_telnyx_test.go` - a `//lint:ignore`
  line inside `func` body is indented one tab.

This leaf fixes those three; sibling leaf 01 fixes the two
`internal/agent` files. Together: `make fmt-check` exit 0 (green baseline,
master.md R1 / Rulings R1).

## Context

- The gate is `scripts/fmt-check.sh`, invoked by `make fmt-check`
  (`Makefile:957`) and by ci.yml step `gofmt (make fmt-check)` (:95-96).
- These are `-tags e2e` packages; `go vet -tags e2e <pkg>` is the cheapest
  compile-graph sanity check that no syntax slipped.
- `gofmt -l internal pkg cmd` does NOT list these (they live under e2e/);
  `bash scripts/fmt-check.sh` is the whole-tree gate that does.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `e2e/suites/task-state/task_state_test.go:284-288` - doc comment block before `func waitAnyTerminal(t *testing.T, s *harness.Stack, turnID string, timeout time.Duration)`; gofmt inserts a `//` line at :287 before the `//lint:ignore U1000 ...` line.
- `e2e/suites/usage-rollup/rollup_contract_test.go:129` - `rows := []struct{ task string; sent, recv int64; cost float64 }{` - gofmt expands the struct type to 4 lines and realigns the trailing comments at :132-135.
- `e2e/suites/voice-concurrency/fake_telnyx_test.go:799` - `//lint:ignore U1000 -- named constant documenting the probe path budget` at column 0 inside `func`, gofmt prefixes one tab (the `const maxSunPath = 103` line directly below already carries the tab).
- `scripts/fmt-check.sh` - the gate script (read-only for this leaf).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
e2e/suites/task-state/task_state_test.go          # gofmt -w output only
e2e/suites/usage-rollup/rollup_contract_test.go   # gofmt -w output only
e2e/suites/voice-concurrency/fake_telnyx_test.go  # gofmt -w output only
```

### What This Leaf Consumes

- Nothing from other leaves. [C7] scope envelope: these three files are
  the sanctioned gofmt exception (Rulings R1).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Record the pre-state: all three files listed by `gofmt -l` | (none - read only) | `gofmt -l e2e/suites/task-state/task_state_test.go e2e/suites/usage-rollup/rollup_contract_test.go e2e/suites/voice-concurrency/fake_telnyx_test.go` | n/a | lists all three before the fix | Given 6e4853d32; When `gofmt -l` runs on the three paths; Then all three are printed |
| T2 | Run `gofmt -w` on exactly these three files | Modify: the three paths above | `gofmt -l <same three paths>` | lists all three pre-fix | prints nothing, exit 0 | Given the three files are unformatted; When `gofmt -w <f1> <f2> <f3>` runs; Then `gofmt -l` prints no path |
| T3 | Confirm formatting-only change and the e2e test packages still vet | same | `git diff --stat -- e2e/suites/` then `go vet -tags e2e ./e2e/suites/task-state/ ./e2e/suites/usage-rollup/ ./e2e/suites/voice-concurrency/` | n/a | diff touches only the 3 files; vet exits 0 (or reports only pre-existing failures, quoted) | Given the gofmt output; When the diff is inspected; Then only whitespace/line-wrapping changed and vet exits 0 |

Commands (exact):

```bash
gofmt -w e2e/suites/task-state/task_state_test.go \
         e2e/suites/usage-rollup/rollup_contract_test.go \
         e2e/suites/voice-concurrency/fake_telnyx_test.go
gofmt -l e2e/suites/task-state/task_state_test.go e2e/suites/usage-rollup/rollup_contract_test.go e2e/suites/voice-concurrency/fake_telnyx_test.go   # expect: no output
bash scripts/fmt-check.sh; echo "exit=$?"   # expect exit 0 after leaf 01 has landed too; if leaf 01 is not in yet, expect ONLY the 2 internal/agent files listed
go vet -tags e2e ./e2e/suites/task-state/ ./e2e/suites/usage-rollup/ ./e2e/suites/voice-concurrency/
```

Do NOT run `make fmt` (whole-tree). Use `gofmt -w` with the three explicit
paths. The `//lint:ignore U1000` directives must survive verbatim - in
particular gofmt must not move them off the declaration they guard.

## Self-Verification Checklist

- [ ] `gofmt -l` on the three paths prints nothing
- [ ] `git diff` for the three files is formatting-only; both
      `//lint:ignore U1000` directives are still immediately above their
      declarations (now with the `//` separator / tab gofmt wants)
- [ ] `go vet -tags e2e` on the three packages exits 0
- [ ] Only the three files touched
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** the three paths
2. **Verify command + output:** `gofmt -l <three>` (expect empty),
   `bash scripts/fmt-check.sh` (paste output + exit code), `go vet -tags e2e ...` exit code
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Three files gofmt-clean; diff whitespace/line-wrap only
- [ ] Both `//lint:ignore U1000` directives intact and still guarding their declarations
- [ ] `bash scripts/fmt-check.sh` exits 0 once leaf 01 has also landed (integration check)
- [ ] No other file changed
- [ ] No debug artifacts, no TODO, no line-number corruption
- [ ] No `git add` / `git commit` performed

Output: APPROVED or specific gaps with file + line references.

## Notes

- The `voice-concurrency` package's `fake_telnyx_test.go` is large; a
  `go vet -tags e2e` on it compiles the package, ~30-60s. That is the only
  slow step in this leaf.
- If `go vet -tags e2e` reports failures unrelated to the gofmt change,
  quote them in the report instead of fixing them (out of scope).
