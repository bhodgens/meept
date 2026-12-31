# Shape-Test Census Tool - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests `scripts/test_shape_test_census.py` are committed and FAIL
> RED; make them pass without editing them. Do NOT commit. Do NOT run git add.
> Do NOT use read_file on existing source; explore with search_files / terminal
> cat. After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `scripts/shape-test-census.py` (stdlib only, C4 output,
  B3-1 classification) and commit the measured snapshot
  `docs/ci/shape-test-census.json` for the real tree.
- **Dependencies:** 00T-census-tool-tests (TESTS_VALIDATED)
- **Estimated Context:** 75K
- **Budget:** wall [35m] | tool calls [110] | thinking [full]
- **Budget exceptions:** `grep -rn` census sweep (~2m) declared bounded
- **Concurrency Group:** B

## Goal

A repeatable, offline census over `internal/ pkg/ cmd/` `_test.go` files: counts
tests per class, attributes a conservative proof gate per B3-1, and writes the
C4 JSON. The committed snapshot (`docs/ci/shape-test-census.json`) is the only
authority leaf 02 may use for retirement decisions — measured counts, not
guesses.

## Context

- CLI: `python3 scripts/shape-test-census.py --root <dir> --out <path>`
  (`--root` default: repo root; `--out` required). Prints one summary line with
  the total test count. Deterministic byte-identical output across runs.
- Discovery: walk `<root>/internal`, `<root>/pkg`, `<root>/cmd`; files ending
  `_test.go`. Tests = top-level `func Test...(` declarations (use `re` on lines:
  `^func (Test\w+)\(`), line number recorded.
- Class heuristics (B3-1; conservative, deterministic; behavioral wins):
  - behavioral if the test body (brace-matched function text) contains any of:
    `New(&Config`, `httptest.`, `exec.Command`, `net.Listen`, `t.TempDir()` +
    `Start(`, `e2e`, `daemon.`, `handle` (case-insensitive on identifiers is too
    loose — use these literal markers only: `httptest`, `exec.Command`,
    `CallMethod`, `.Start(ctx`, `daemon`, `e2e/`).
  - roundtrip if not behavioral and body contains both `json.Marshal` and
    `json.Unmarshal` (or `MarshalJSON`/`UnmarshalJSON`), or a `Save`+`Load` pair
    in a `RoundTrip`-named test.
  - defaults if not behavioral and test name contains `Default` or body
    contains `DefaultConfig()` and asserts only field values.
  - enum-names if not behavioral and name contains `Enum` or `Constants`, or
    body enumerates string constants of a type.
  - other otherwise.
- Proof attribution per B3-1 (`strictjson`, `exhaustive-linter`,
  `mapany-ratchet`, `none`); `retirable` per C4. `strictjson` attribution needs
  the converted-seam file list: read it from the branch-01 report — encode the
  list as a module-level constant in the script (the C2 packages plus a comment
  naming the converted files from branch 01), and require a `TestTypedPin_`
  symbol to exist in the same package directory (grep the `_test.go` files in
  that dir).
- `exhaustive-linter` attribution: the package directory contains the literal
  `//exhaustive:enforce` in a non-test `.go` file AND the test body has no string
  literal matching `^[a-z_]+$` wire tokens (conservative: asserts member set only).
- `id`: `shape-%04d` in stable sort order (file path, line).

## Verified Anchors

- `scripts/test_shape_test_census.py` - committed gate tests (must pass).
- `docs/plans/20261230-ci-typed-proof-program/master.md` C4 - schema.
- `docs/plans/20261230-ci-typed-proof-program/03-test-restructuring/orchestrator.md` B3-1 - rules.
- `scripts/audit-utf8-byte-arithmetic.py:1-25` - stdlib python script style.
- `docs/ci/` - output directory (create with `docs/ci/.gitkeep`? the JSON file itself creates the dir in git).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/shape-test-census.py --root <dir> --out <path>
docs/ci/shape-test-census.json   # committed snapshot for the real tree
```

JSON exactly per C4; extra keys are NOT allowed.

### What This Leaf Consumes

- [C4 census] - schema.
- [B3-1 rules] - class + proof + retirable.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement the census script | Create: `scripts/shape-test-census.py` | `python3 scripts/test_shape_test_census.py -v` | gate tests fail before T1 | gate tests PASS | Given the fixture tree; When run; Then C4 JSON matches expectations |
| T2 | Commit the real snapshot | Create via run: `docs/ci/shape-test-census.json` | `python3 scripts/shape-test-census.py --out docs/ci/shape-test-census.json` | n/a | file exists; totals.tests > 0; equals a second run byte-for-byte | Given the real repo; When run twice; Then output identical |
| T3 | Record class counts in the report | (report only) | `python3 -c "import json;d=json.load(open('docs/ci/shape-test-census.json'));print(d['totals'],d['classes']);print(sum(1 for r in d['rows'] if r['retirable']))"` | n/a | numbers printed | Given the snapshot; When summarized; Then totals, classes and retirable count are in the completion report |

## Self-Verification Checklist

- [ ] `python3 scripts/test_shape_test_census.py -v` green (gate tests untouched)
- [ ] `python3 -m py_compile scripts/shape-test-census.py` clean
- [ ] `sum(classes.values()) == totals.tests > 0`; snapshot idempotent
- [ ] Only `scripts/shape-test-census.py` + `docs/ci/shape-test-census.json` created
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** both paths
2. **Verify command + output:** gate test output; totals/classes/retirable line
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] C4 schema exact (no extra/missing keys; value sets respected)
- [ ] B3-1 conservative: behavioral wins; default proof `none`
- [ ] Deterministic (two runs identical); ids stable across runs
- [ ] Gate tests untouched and green; no debug artifacts

Output: APPROVED or specific gaps with file:line.

## Notes

- The census is a measurement tool; it must not modify Go files.
- If the real-tree sweep is slow (>60s), cache per-file regex compilation but do
  not parallelize nondeterministically.
