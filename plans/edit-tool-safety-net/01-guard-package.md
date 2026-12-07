# EditGuard Package - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests from leaf 01T ALREADY EXIST and are committed — your job
> is to make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test (report suspected-wrong gate tests to the orchestrator instead).
> Do NOT commit — the orchestrator handles all git operations after
> review. Do NOT use read_file on existing source files - explore with
> search_files or terminal cat. After writing a file, do NOT read it
> back — write once and stop. Report what you built, files touched, and
> any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** Implement `internal/tools/guard` package per master contract C1.
- **Dependencies:** 01T (gate tests committed)
- **Estimated Context:** ~30K
- **Budget:** wall 20m | tool calls 40 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** serial
- **Audit references:** master.md R1, R3, R6
- **COMMIT POSTURE (dated addendum 2026-12-07, post-gate-validation):**
  gate tests land TOGETHER with this leaf's implementation in ONE commit
  (meept pre-commit-u1000 blocks a test-only RED gate commit; sanctioned
  co-commit shape from red-gate-test-parking). RED was proven in-session
  before implementation dispatch: both suites fail on undefined C1
  symbols only. Orchestrator commits; you still must NOT commit.

## Goal

Deliver the snapshot/verify/list library with the exact C1 surface.
Pure file I/O, no tool dependencies, no config dependencies.

## Context

- meept Go monorepo, module `github.com/bhodgens/meept`.
- Style: stdlib only where possible; existing helpers live in
  `internal/tools/builtin` (hashing patterns: `crypto/sha256` +
  `encoding/hex` — see pending_changes.go sha256Hex). Write your own
  small sha256 helper; do not import the builtin package (import cycle).
- Journal path precedent: `~/.meept` state dir (change_journal.go:23).

## Verified Anchors

- Gate tests: `internal/tools/guard/guard_test.go` — the spec to satisfy.
- `internal/tools/builtin/change_journal.go:23` — state-dir convention.
- No existing `internal/tools/guard` directory — create it.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Master contract C1 verbatim:

```go
package guard // import "github.com/bhodgens/meept/internal/tools/guard"

var Default *Guard
func InitGuard(dir string)
func (g *Guard) Snapshot(path string, pre []byte) (string, error)
func (g *Guard) Verify(path string, want []byte) error
func (g *Guard) BackupsFor(path string) ([]string, error)
```

Plus the nil-safe wrapper functions the tools actually call (gate T2
pins them): `DefaultSnapshot(path string, pre []byte) (string, error)`
and `DefaultVerify(path string, want []byte) error` — both no-op when
Default is nil.

### What This Leaf Consumes

- None (leaf is a leaf of the dependency graph).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Guard struct + InitGuard + DefaultSnapshot/DefaultVerify nil-no-op wrappers | Create: internal/tools/guard/guard.go | `go test ./internal/tools/guard/ -count=1 -run 'TestNilDefault|TestInitGuard'` | T1/T2 gate tests undefined | gate subtests pass | Given Default nil; When DefaultSnapshot; Then ("", nil), no dir touched |
| T2 | Snapshot: write pre bytes to `<dir>/<basename>.<unixnano>.bak`, MkdirAll dir, prune to keep 20 newest per basename | same file | `-run TestSnapshot` | undefined | gate passes | Given file `/x/y/main.go` pre "abc"; When Snapshot; Then backup file exists with bytes "abc" |
| T3 | Verify: SHA256 read-back compare, error names path + short hashes | same file | `-run TestVerify` | undefined | gate passes | Given path on disk "zzz", want "abc"; When Verify; Then error contains path and "editguard" |
| T4 | BackupsFor: newest-first listing per basename | same file | `-run TestBackupsFor` | undefined | gate passes | Given 3 backups; When BackupsFor; Then len 3, [0] is newest timestamp |
| T5 | Full gate suite green | — | `go test ./internal/tools/guard/ -count=1` | — | `ok` | — |

## Self-Verification Checklist

- [ ] Gate tests untouched and passing
- [ ] C1 signatures exact
- [ ] gofmt clean, no new deps
- [ ] No scope creep

**DO NOT COMMIT.**

## Completion Report Format

1. **Files touched**
2. **Verify command + output** (last 20 lines)
3. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Gate tests unmodified (`git diff` on test files empty)
- [ ] Contracts exact; prune logic keeps newest 20
- [ ] No bugs, no security issues (path traversal: basename only, never
      keep directories from path — sanitize basename)
- [ ] No artifacts

Output: APPROVED or gaps with file:line.

## Notes

- Prune ordering: filenames embed unixnano; parse or sort lexically —
  same-length fixed-width timestamps sort correctly as strings. Use
  zero-padded `%020d` format to keep lexical == numeric.
- Snapshot must not follow symlinks for the BACKUP NAME (basename of the
  logical path), but must write real bytes read by the caller (caller
  passes `pre` bytes; guard does no reading — that keeps Snapshot O(1)).
- Keep the package free of slog; return errors, let callers log. Except:
  no logging at all here — builtin callers wrap.
