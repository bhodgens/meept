# UTF-8 Audit Rule Narrowing - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate script
> `scripts/utf8-audit-selftest.sh` ALREADY EXISTS and is committed - your
> job is to make it pass; do NOT delete, skip, weaken, or rewrite it, and
> do NOT edit `.github/workflows/`, `ui/`, or any Dart/Go file. Do NOT
> commit - the orchestrator handles all git operations after review. Do NOT
> use read_file on existing source files - explore with search_files or
> terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Narrow the ASCII range-check rule in
  `scripts/audit-utf8-byte-arithmetic.py` so a range check is reported only
  when its enclosing function carries case-conversion evidence. One file.
- **Dependencies:** 00T-utf8-audit-selftest validated (gate already committed)
- **Estimated Context:** 35K
- **Budget:** wall [30m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** G1 (file-disjoint from 01/02/04)

## Goal

`python3 scripts/audit-utf8-byte-arithmetic.py` exits 1 on the tree, red-ing
the ci.yml `Python audit scripts` job:

```
ui/flutter_ui/lib/core/json5_ish.dart
  :206  [ASCII range check (potential manual case conversion)]
  |    return (code >= 0x41 && code <= 0x5A) ||
  :207  [ASCII range check (potential manual case conversion)]
  |        (code >= 0x61 && code <= 0x7A) ||
```

`_isIdentStart` is an ASCII identifier-charset check - no byte arithmetic,
no case conversion, not a hazard. The script's own docstring says range
checks are flagged "followed by arithmetic"; `RANGE_CHECK_PATTERNS`
(:53-61) currently fires with NO evidence check. This leaf adds the
evidence requirement (master.md Rulings R2), so the gate goes green while
still catching genuine hand-rolled case conversion (gate assertions U2/U4/U5
in scripts/utf8-audit-selftest.sh).

## Context

- `scripts/audit-utf8-byte-arithmetic.py` is stdlib Python 3:
  - `BYTE_ARITH_PATTERNS` :38-52 - direct byte-arithmetic regexes.
  - `RANGE_CHECK_PATTERNS` :53-61 - six ASCII range-check regexes.
  - `FUNC_NAME_PATTERNS` :63-77 - case-conversion-suggesting function names,
    already gated by `_body_has_unsafe_caseconv` (:224-231).
  - `_extract_function_body(lines, start_idx)` :137-175 - brace-depth body
    extractor; returns the body up to the matching close brace.
  - `_body_has_unsafe_caseconv(body)` :177-190 - True when body matches any
    `_UNSAFE_CASE_BODY_PATTERNS` (:126-135); returns True for an EMPTY body
    (conservative).
  - `scan_file` :192-236 - the range-check loop at :232-236 appends
    findings unconditionally today.
  - `main()` :236-260 - prints findings, returns 1 if any.
- The gate script `scripts/utf8-audit-selftest.sh` (committed by 00T-a)
  asserts U1..U5 exactly as pinned in master.md ### C5. It is FROZEN.
- `json5_ish.dart:204-209` is the current finding; it must NOT be edited
  (outside C7's scope envelope; the fix is in the audit's rule).

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `scripts/audit-utf8-byte-arithmetic.py:38-52` - `BYTE_ARITH_PATTERNS`.
- `scripts/audit-utf8-byte-arithmetic.py:53-61` - `RANGE_CHECK_PATTERNS`.
- `scripts/audit-utf8-byte-arithmetic.py:63-77` - `FUNC_NAME_PATTERNS`.
- `scripts/audit-utf8-byte-arithmetic.py:126-135` - `_UNSAFE_CASE_BODY_PATTERNS`.
- `scripts/audit-utf8-byte-arithmetic.py:137-175` - `_extract_function_body`.
- `scripts/audit-utf8-byte-arithmetic.py:177-190` - `_body_has_unsafe_caseconv`.
- `scripts/audit-utf8-byte-arithmetic.py:192-236` - `scan_file`; range-check loop :232-236.
- `scripts/audit-utf8-byte-arithmetic.py:236-260` - `main()`; returns `1 if all_findings else 0`.
- `ui/flutter_ui/lib/core/json5_ish.dart:204-209` - `bool _isIdentStart(String c) { final code = c.codeUnitAt(0); return (code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A) || c == '_' || c == r'$'; }` - the only finding in the tree.
- `scripts/utf8-audit-selftest.sh` - committed gate script (U1-U5), read-only.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/audit-utf8-byte-arithmetic.py   # modified: evidence-gated RANGE_CHECK findings
  new: CASE_NAME_PATTERN  (case-conversion function-name regex)
  new: _enclosing_function(lines, line_idx) -> (signature_text, body_text)
  behaviour: a RANGE_CHECK_PATTERNS hit emits a finding ONLY IF
      (a) enclosing body matches any _UNSAFE_CASE_BODY_PATTERNS or
          any BYTE_ARITH_PATTERNS, OR
      (b) the enclosing function name matches CASE_NAME_PATTERN.
    Otherwise the hit is suppressed (counted; no finding).
  CLI, exit codes, output format, and all other detection groups unchanged.
```

### What This Leaf Consumes

- [C5 U1-U5] - the frozen gate assertions that define "done" for this leaf.
- None of the other leaves' work; no contract overlap.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Confirm the gate is RED before touching anything | (read only) | `bash scripts/utf8-audit-selftest.sh; echo "exit=$?"` | U1 and U3 FAIL (audit exits 1 on the tree) | RED baseline recorded in the report | Given the committed gate script; When run on 6e4853d32; Then exit != 0 with FAIL lines for U1 and U3 |
| T2 | Add `CASE_NAME_PATTERN` and `_enclosing_function(lines, line_idx)` | Modify: `scripts/audit-utf8-byte-arithmetic.py` (near :53-77 and :137-190) | `python3 -m py_compile scripts/audit-utf8-byte-arithmetic.py` | n/a | compiles | Given a flagged line index; When `_enclosing_function` runs; Then it returns the nearest enclosing `{`-line signature text and its body via `_extract_function_body`, or `("", "")` when no enclosing brace line exists |
| T3 | Gate the RANGE_CHECK finding on evidence in `scan_file` (:232-236) and count suppressions | Modify: same file (:232-236 and `main()` :236-260) | `python3 scripts/audit-utf8-byte-arithmetic.py; echo "exit=$?"` | exits 1 before T3 | exits 0, prints `[OK]` | Given the tree; When the audit runs with no path arg; Then exit 0 and `[OK]` in stdout |
| T4 | Prove the gate is green and detection still fires | same | `bash scripts/utf8-audit-selftest.sh; echo "exit=$?"` | RED at T1 | exit 0, `PASS: U1..U5` | Given the narrowed rule; When the gate runs; Then U1-U5 all PASS (genuine hazards U2/U4/U5 still exit 1, clean identifier check U3 exits 0) |
| T5 | Print a suppression summary line when range checks were skipped (not gate-asserted; review-checked) | same file (`main()`) | `python3 scripts/audit-utf8-byte-arithmetic.py \| tail -5` | no suppressed line today | stdout carries one line containing `suppressed` with the count (e.g. `[INFO] 2 ASCII range check(s) suppressed (no case-conversion evidence)`) | Given the tree scan; When it completes with 0 findings; Then the suppressed-count line appears before the `[OK]` line, or is absent when the count is 0 |

Pinned implementation details:

```python
# near RANGE_CHECK_PATTERNS (after :61)
CASE_NAME_PATTERN = re.compile(
    r"(?i)(to_?lower|to_?upper|lower_?ascii|upper_?ascii|casefold|ignore_?case)"
)


def _enclosing_function(lines, line_idx):
    """Return (signature_text, body_text) of the function enclosing lines[line_idx].

    Scans upward for the nearest line that (a) has strictly smaller leading
    whitespace than the flagged line and (b) whose stripped text ends with '{'.
    Uses _extract_function_body for the body. Returns ("", "") when none found.
    """
```

- Indentation width = `len(line) - len(line.lstrip())`. Tab counts as one
  character (consistent enough for Go/Dart source).
- `signature_text`: the found signature line, PLUS the immediately preceding
  line if that preceding line has the same indentation and does not end in
  `{`, `;`, or `}` (wrapped multi-line signatures such as Dart
  `bool _isIdentStart(` / `    String c) {` - cheap upward join is enough;
  `CASE_NAME_PATTERN` only needs the name).
- Evidence test used in the range-check loop:
  ```python
  sig, body = _enclosing_function(lines, i - 1)
  evidence = (
      _body_has_unsafe_caseconv(body)          # conservative: empty body -> True
      or bool(CASE_NAME_PATTERN.search(sig))
      or any(p.search(body) for p, _ in BYTE_ARITH_PATTERNS)
  )
  if evidence:
      findings.append((i, "ASCII range check (potential manual case conversion)", line.rstrip()))
      break
  else:
      suppressed += 1
  ```
  Keep the existing "one finding per line" `break` semantics; add a
  `suppressed` counter local to `scan_file` returned to the caller (change
  its return to `(findings, suppressed)` and update `scan_directory` and
  `main()` accordingly - keep the existing print layout for findings
  unchanged so the other two call sites stay simple).
- Do NOT change `BYTE_ARITH_PATTERNS`, `FUNC_NAME_PATTERNS`,
  `_UNSAFE_CASE_BODY_PATTERNS`, `SKIP_DIRS`, `SCAN_EXTENSIONS`, or the
  exit-code logic (`return 1 if all_findings else 0`).
- Do NOT add an allowlist keyed on file path: the fix is the rule, not a
  suppression list (Rulings R2). Reverting this rule to "flag everything"
  is the regression the gate exists to prevent.

## Self-Verification Checklist

- [ ] `python3 scripts/audit-utf8-byte-arithmetic.py` exits 0 and prints `[OK]`
- [ ] `bash scripts/utf8-audit-selftest.sh` exits 0 with `PASS: U1..U5`
- [ ] `python3 -m py_compile scripts/audit-utf8-byte-arithmetic.py` clean
- [ ] Only `scripts/audit-utf8-byte-arithmetic.py` modified; the gate script
      `scripts/utf8-audit-selftest.sh` diff is EMPTY
- [ ] No allowlist, no file-path special case for `json5_ish.dart`
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/audit-utf8-byte-arithmetic.py`
2. **Verify command + output:** `python3 scripts/audit-utf8-byte-arithmetic.py`
   (full stdout, exit code) and `bash scripts/utf8-audit-selftest.sh`
   (full PASS/FAIL block, exit code)
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Rule narrowed by EVIDENCE, not by path allowlist; `grep -n "json5_ish" scripts/audit-utf8-byte-arithmetic.py` is empty
- [ ] `_enclosing_function` handles the `_isIdentStart` shape (indent 0 signature, indent 4 flagged lines) and returns `("", "")` at top level (which keeps top-level range checks reported via the conservative empty-body path)
- [ ] The three other detection groups and the exit-code logic are unchanged
- [ ] `git diff -- scripts/utf8-audit-selftest.sh` is empty (gate frozen)
- [ ] Suppressed-count line present when the count > 0, absent when 0
- [ ] No debug artifacts, no TODO, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Why allowlist-free: an allowlist keyed on `(path, line)` rots silently and
  hides a future hazard added to the same function; the evidence rule fixes
  the false-positive class (identifier charset checks) while keeping
  arithmetic-bearing or case-named functions flagged.
- `main()`'s output ordering contract for S7(b) is only "exit 0"; the
  suppressed-count line is informational.
