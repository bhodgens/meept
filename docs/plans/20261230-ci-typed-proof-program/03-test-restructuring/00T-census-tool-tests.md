# Shape-Test Census Tool Test Gate - Implementation Leaf (Test Gate)

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY - do NOT write or modify implementation files. Tests must
> FAIL RED because `scripts/shape-test-census.py` does not exist yet. Do NOT
> commit. Do NOT run git add. Do NOT use read_file on existing source; explore
> with search_files / terminal cat. After writing a file, do NOT read it back -
> write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Author `scripts/test_shape_test_census.py` (python `unittest`,
  subprocess-driven against `scripts/shape-test-census.py` on a temp fixture
  tree) pinning C4 schema and the B3-1 classification/proof rules.
- **Dependencies:** none (Phase 0; 03/01 is gated on this leaf)
- **Estimated Context:** 55K
- **Budget:** wall [20m] | tool calls [60] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the census contract before the tool exists: CLI (`--root`, `--out`), the C4
JSON schema, class assignment, conservative proof attribution, and `retirable`
semantics.

## Context

- Python test precedent: `scripts/test_e2e_chat_harness.py` (stdlib `unittest`,
  no third-party deps, run as `python3 scripts/test_e2e_chat_harness.py -v`;
  Makefile:1252 shows the invocation style).
- The census tool will parse `_test.go` files under `<root>/internal`,
  `<root>/pkg`, `<root>/cmd`; the test fixture builds such a tree in
  `tempfile.TemporaryDirectory()`.
- C4 schema (../master.md): keys `schema_version`, `scope`, `totals`
  (`test_files`, `tests`), `classes` (`roundtrip`, `defaults`, `enum-names`,
  `behavioral`, `other`), `rows[]` (`id`, `file`, `line`, `test`, `class`,
  `proof`, `retirable`). B3-1 rules live in ../orchestrator.md.

## Verified Anchors

- `scripts/test_e2e_chat_harness.py:1-30` - unittest + subprocess fixture pattern.
- `Makefile:1252` - `python3 scripts/test_e2e_chat_harness.py -v` invocation style.
- `docs/plans/20261230-ci-typed-proof-program/master.md` C4 - frozen JSON schema.
- `docs/plans/20261230-ci-typed-proof-program/03-test-restructuring/orchestrator.md` B3-1 - class + proof rules.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `scripts/test_shape_test_census.py` — unittest suite; `python3 scripts/test_shape_test_census.py -v`.

### What This Leaf Consumes

- [C4 census] - JSON schema.
- [B3-1 rules] - class values, proof values, retirable rule.
- CLI contract (frozen here for 03/01):
  `python3 scripts/shape-test-census.py --root <dir> --out <path>` exits 0 and
  writes the JSON; `--root` defaults to the repo root; missing script -> exit 2
  from python, which is the RED state.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Fixture builder + schema test | Create: `scripts/test_shape_test_census.py` | `python3 scripts/test_shape_test_census.py -v` | FAIL: subprocess exits non-zero (`can't open file '.../shape-test-census.py'`) | all tests pass after 03/01 | Given fixture `internal/fix/a_test.go` with 4 tests (a JSON round-trip `TestX_JSONRoundTrip`, a `TestDefaultConfig_X` asserting `DefaultConfig()` values, an enum-name `TestEnumConstants` listing constants, and `TestHandleWidget_Persists` calling a handler) plus `pkg/fix/b_test.go` with 1 behavioral test; When the script runs; Then `schema_version==1`, `scope==["internal","pkg","cmd"]`, `totals.tests==5`, `totals.test_files==2`, `classes` sums to 5 with the expected per-class counts, every row has all 7 keys, and row `file` is repo-relative |
| T2 | Proof attribution + retirable | (same file) | `python3 scripts/test_shape_test_census.py -v` | same RED | same | Given a round-trip row in a non-seam package; Then `proof=="none"` and `retirable==false`; Given an enum-name test in a package containing `//exhaustive:enforce` asserting only the member set; Then `proof=="exhaustive-linter"` and `retirable==true`; Given a behavioral test; Then `class=="behavioral"` and `retirable==false` regardless of other markers |
| T3 | Determinism + summary line | (same file) | `python3 scripts/test_shape_test_census.py -v` | same RED | same | Given two runs on the same fixture; Then output JSON is byte-identical; stdout prints one summary line containing the total test count |

Use `subprocess.run([sys.executable, str(SCRIPT), "--root", str(root), "--out", str(out)], capture_output=True, text=True)`.
Do not import the script as a module. Keep assertions on parsed JSON, not on
text formatting except the summary line.

## Self-Verification Checklist

- [ ] `python3 scripts/test_shape_test_census.py -v` runs and fails RED with the missing-script reason
- [ ] Test file is valid Python (`python3 -m py_compile scripts/test_shape_test_census.py`)
- [ ] Only `scripts/test_shape_test_census.py` created; no implementation files
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/test_shape_test_census.py`
2. **Verify command + output:** last 20 lines (showing RED)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Tests drive the real script via subprocess and assert C4 schema keys
- [ ] Class + proof + retirable cases match B3-1 (conservative default `none`)
- [ ] No import of missing modules; RED is for the missing script only
- [ ] No implementation written; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- Keep fixtures small and self-contained; no reference to real repo files, so
  the test stays green as the repo evolves.
