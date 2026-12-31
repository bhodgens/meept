# UTF-8 Audit Self-Test (00T gate) - Implementation Leaf

> **For the implementing agent:** You are the test implementer for this leaf.
> Write the TEST SCRIPT ONLY - no implementation changes, no edits to
> `scripts/audit-utf8-byte-arithmetic.py`, no edits to any Dart/Go file.
> The script must fail RED today for the documented reason (the audit exits
> 1 on the current tree). Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat/grep. After writing a file, do
> NOT read it back - write once and stop. Report what you wrote, the RED
> output, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Write `scripts/utf8-audit-selftest.sh`, the pure-bash gate test
  that pins the UTF-8 byte-arithmetic audit's behaviour: green on the
  current tree AND still red on genuine hand-rolled case-conversion
  hazards.
- **Dependencies:** none (contract-only on C5 U1-U5)
- **Estimated Context:** 35K
- **Budget:** wall [25m] | tool calls [70] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** G0 (with the other two 00T leaves; disjoint files)

## Goal

The audit `scripts/audit-utf8-byte-arithmetic.py` currently exits 1 on
`ui/flutter_ui/lib/core/json5_ish.dart` lines 206-207 because
`_isIdentStart` contains an ASCII range check
(`(code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A)`). The
fix (leaf 03) narrows the range-check rule to fire only when the enclosing
function carries case-conversion evidence. This leaf ships the gate that
proves (a) the audit is green on the tree, and (b) it still catches real
hand-rolled case conversion - so the fix cannot degenerate into a blanket
suppression.

## Context

- `scripts/audit-utf8-byte-arithmetic.py` is stdlib Python 3. It scans a
  path argument (file or directory) and exits 0 with `[OK] ...` on a clean
  scan, 1 with `[FOUND] ...` on findings, and prints findings with
  `:[line]  [pattern-type]` blocks.
- `SCAN_EXTENSIONS` covers `.go`, `.dart`, `.js`, `.ts`, `.py`, `.java`,
  `.c`, `.cpp`, `.h`, `.hpp`, `.rs`. `should_scan()` skips paths with a
  `SKIP_DIRS` component (`.git`, `node_modules`, `build`, `dist`, `bin`,
  `.hermes`, ...) - keep temp fixtures OUT of directories whose name
  collides with that list.
- Existing detect groups in the script: `BYTE_ARITH_PATTERNS` (e.g.
  `c | 0x20`, `c += 32`, `c + 'a' - 'A'`), `FUNC_NAME_PATTERNS` (functions
  named toLower*/toUpper*/containsIgnoreCase* gated on a body check), and
  `RANGE_CHECK_PATTERNS` (lines 53-61: `>= 0x41 && <= 0x5A`, `>= 'A' &&
  <= 'Z'`, and numeric forms). The range-check group currently fires with
  NO evidence check - that is the defect leaf 03 narrows.
- Gate scripts are FROZEN after Phase 0: the implementation leaves (03)
  must not modify this file.

## Verified Anchors

Grep/run-confirmed at 6e4853d32 on 2026-12-30:

- `scripts/audit-utf8-byte-arithmetic.py:53-61` - `RANGE_CHECK_PATTERNS` list (the rule leaf 03 narrows).
- `scripts/audit-utf8-byte-arithmetic.py:63-77` - `FUNC_NAME_PATTERNS` list.
- `scripts/audit-utf8-byte-arithmetic.py:126-135` - `_UNSAFE_CASE_BODY_PATTERNS` list.
- `scripts/audit-utf8-byte-arithmetic.py:137-175` - `_extract_function_body(lines, start_idx)` helper.
- `scripts/audit-utf8-byte-arithmetic.py:177-190` - `_body_has_unsafe_caseconv(body)` helper.
- `scripts/audit-utf8-byte-arithmetic.py:192-236` - `scan_file` (range-check loop at :232-236).
- `scripts/audit-utf8-byte-arithmetic.py:236-260` - `main()` exit code: 1 when findings exist, 0 otherwise.
- `ui/flutter_ui/lib/core/json5_ish.dart:204-209` - `_isIdentStart` (the only current finding; lines 206-207).
- `scripts/fmt-check.sh` exists (used by 00T-c, not this leaf).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/utf8-audit-selftest.sh   # executable, #!/usr/bin/env bash, set -euo pipefail
  assertions U1..U5 per master.md ### C5:
  prints "PASS: U<n> <text>" or "FAIL: U<n> <text>" for each; exit 0 iff all pass
  runs from the repo root (cd "$(dirname "$0")/.." internally)
  temp fixtures under $(mktemp -d), removed on exit (trap)
```

### What This Leaf Consumes

- [C5 U1-U5] - the exact assertion list for this script (master.md ### C5).
- `python3 scripts/audit-utf8-byte-arithmetic.py [path]` - existing CLI;
  exit code semantics only. Do not modify it.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write the selftest harness skeleton: repo-root cd, tmp dir + cleanup trap, PASS/FAIL counters, run-all-then-exit | Create: `scripts/utf8-audit-selftest.sh` (chmod +x) | `bash scripts/utf8-audit-selftest.sh; echo "exit=$?"` | Script reports FAIL: U1 (audit exits 1 on the tree today) and exits non-zero | exit 0, all `PASS: U1..U5` | Given the script is run from the repo root; When executed; Then every assertion prints one PASS/FAIL line and the exit code is 0 iff none failed |
| T2 | Implement U1 (repo-root scan is clean) | same file | `python3 scripts/audit-utf8-byte-arithmetic.py >/dev/null; echo $?` | `1` today - the audit reports json5_ish.dart:206-207 | `0`, stdout contains `[OK]` | Given the current tree; When the audit runs with no path arg; Then it exits 0 and prints `[OK]` |
| T3 | Implement U2 (genuine byte arithmetic still red) | same file | `bash scripts/utf8-audit-selftest.sh` | n/a (already red today) | `PASS: U2` | Given a temp `.go` fixture `func toLowerASCII(c byte) byte { if c >= 'A' && c <= 'Z' { c = c + 'a' - 'A' }; return c }`; When the audit scans that file path; Then exit 1 |
| T4 | Implement U3 (clean identifier range check is green after leaf 03) | same file | `bash scripts/utf8-audit-selftest.sh` | FAIL today: audit flags the pure `_isIdentStart` shape | `PASS: U3` | Given a temp `.dart` fixture with `bool _isIdentStart(String c) { final code = c.codeUnitAt(0); return (code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A); }`; When the audit scans it; Then exit 0 |
| T5 | Implement U4 (range check + arithmetic evidence is red) and U5 (case-conversion-named function with range check and no arithmetic is red) | same file | `bash scripts/utf8-audit-selftest.sh` | FAIL today for U4/U5 shape after U3? No - today both are already red (range checks always fire); record the observed state | `PASS: U4`, `PASS: U5` | Given U4 fixture `int lower(int code) { if (code >= 0x41 && code <= 0x5A) { return code \| 0x20; } return code; }`; When scanned; Then exit 1. Given U5 fixture with a range check inside `func toLowerAscii(c byte) byte { ... }` (no arithmetic); When scanned; Then exit 1 |

**T1 worked expansion (the harness shape):**

```bash
#!/usr/bin/env bash
# utf8-audit-selftest.sh - gate test for scripts/audit-utf8-byte-arithmetic.py.
# Assertions U1..U5 are frozen in master.md (docs/plans/20261230-ci-immediate-wins).
set -euo pipefail
cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail=0
pass() { echo "PASS: $1 $2"; }
bad()  { echo "FAIL: $1 $2"; fail=1; }

# run_audit <path>; captures exit code without tripping set -e
run_audit() {
  set +e
  python3 scripts/audit-utf8-byte-arithmetic.py "$1" >/dev/null 2>&1
  local rc=$?
  set -e
  echo "$rc"
}

audit_out="$(python3 scripts/audit-utf8-byte-arithmetic.py || true)"
# U1 ...
```

Notes for the implementer:
1. Assert on EXIT CODES and (for U1) the literal `[OK]` marker. Do not
   assert on finding wording, indentation, or summary counts - leaf 03
   changes the range-check message path.
2. U3's fixture MUST NOT contain any arithmetic (`| 0x20`, `+ 'a' - 'A'`,
   `+= 32`) and its function name must NOT match a case-conversion name;
   it is literally the `_isIdentStart` shape. U5's fixture must have NO
   arithmetic but a case-conversion name (`toLowerAscii`), because leaf 03
   adds name evidence.
3. U4 gets an un-ambiguous byte-arith signal (`return code | 0x20;`) so
   the BYTE_ARITH pattern fires regardless of the range-check rule.
4. Fixtures live under `$tmp` (a mktemp dir such as
   `/tmp/tmp.XXXXXX`) - never under a directory named `build`, `bin`,
   `dist`, or `.hermes` (those are `SKIP_DIRS` in the audit script).
5. Keep the script under ~120 lines; run all five assertions even when an
   earlier one fails.

## Self-Verification Checklist

- [ ] `scripts/utf8-audit-selftest.sh` exists at the exact path, is
      executable (`chmod +x`), starts with `#!/usr/bin/env bash` and
      `set -euo pipefail`
- [ ] Prints one `PASS: U<n>` / `FAIL: U<n>` line per assertion U1-U5
- [ ] Runs ALL assertions before exiting; exit code is 0 iff all pass
- [ ] RED today, for the documented reason: U1 (and U3) fail because the
      audit exits 1 on the current tree
- [ ] No changes to any file other than the new script
- [ ] No scope creep - no implementation, no edits to the audit script,
      no edits to Dart/Go files, no edits to master.md or sibling leaves
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/utf8-audit-selftest.sh` (created)
2. **Verify command + output:** `bash scripts/utf8-audit-selftest.sh; echo "exit=$?"` - paste the full PASS/FAIL block and the exit code (expected RED today: non-zero exit with `FAIL: U1` and `FAIL: U3`)
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Script is test-only: it does not touch `scripts/audit-utf8-byte-arithmetic.py` or any other file
- [ ] U1-U5 match master.md ### C5 exactly (fixture shapes, exit-code expectations)
- [ ] Fixtures avoid path components in the audit's `SKIP_DIRS`
- [ ] No tautological assertions (every assertion asserts an exit code from a real audit run, not a re-implemented regex)
- [ ] No debug artifacts, no TODO, no line-number corruption (`     N|` prefixes)
- [ ] RED reason is recorded in the report (U1/U3 failing because audit exits 1 today)
- [ ] `git status --short` shows only `scripts/utf8-audit-selftest.sh`

Output: APPROVED or specific gaps with file + line references.

## Notes

- Leaf 03 (03-utf8-audit-rule.md) owns the fix: narrow `RANGE_CHECK_PATTERNS`
  emission to require case-conversion evidence in the enclosing function
  (behavioural contract U3/U4/U5). Do not implement any of it here.
- `python3 scripts/audit-utf8-byte-arithmetic.py` run with no argument scans
  the repo root `'.'` (`args = sys.argv[1:] or ['.']`).
