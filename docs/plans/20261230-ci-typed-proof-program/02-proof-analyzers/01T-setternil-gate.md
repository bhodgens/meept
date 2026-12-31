# Setternil Analyzer Test Gate - Implementation Leaf (Test Gate)

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY - do NOT write or modify implementation files. The analyzer
> test file carries `//go:build gate_pending` so HEAD compiles; implementation
> leaf 02/04 deletes that line. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Author the `setternil` analyzer test (build-tagged) and its
  `analysistest` fixtures pinning the Setter nil-guard rule from CLAUDE.md.
- **Dependencies:** none (dispatched in Parallel Phase 0 with 00T)
- **Estimated Context:** 55K
- **Budget:** wall [20m] | tool calls [60] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the candidate conversion of `TestAllSetters_NilSafe`
(`internal/lint/setters_test.go:10`) into a static check: every `Set*` method
with a pointer receiver that accepts a pointer/interface/slice/map/func
parameter must test each such parameter against nil before using it. The rule
text is the repo's CLAUDE.md coding practice quoted in
`.githooks/pre-commit-setters:6-9`: "Every Set* method on a tool/service struct
that accepts an interface or pointer type MUST include a nil guard."

## Context

- Analyzer under test: package `setternil` at
  `tools/analyzers/setternil/setternil`, symbol `Analyzer` (no required flags;
  it analyzes whatever packages it is run on).
- Test precedent: `tools/analyzers/fieldguard/fieldguard/analyzer_test.go`
  (`analysistest.Run(t, analysistest.TestData(), Analyzer, "<pkg>")`).
- Fixtures live under `testdata/src/...`; they compile only when the test runs.

## Verified Anchors

- `internal/lint/setters_test.go:10-36` - `TestAllSetters_NilSafe` reflective test (the invariant being converted).
- `.githooks/pre-commit-setters:1-20` - rule text and hook preamble.
- `.github/workflows/ci.yml:225-257` - `go-setter-tests` job and its 14 packages (`:243-257`).
- `tools/analyzers/fieldguard/fieldguard/analyzer_test.go:1-16` - analysistest pattern.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `tools/analyzers/setternil/setternil/analyzer_test.go` (line 1 `//go:build gate_pending`)
- `tools/analyzers/setternil/setternil/testdata/src/setterfix/setterfix.go` (fixtures)

### What This Leaf Consumes

- Diagnostic contract (frozen here, implemented by 02/04):
  analyzer name `setternil`; message
  `setter <Type.Method> lacks nil guard for parameter <name>`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Author fixtures | Create: `.../setternil/testdata/src/setterfix/setterfix.go` | `gofmt -l <fixture>` | n/a (data) | valid Go | Given `type Svc struct{}` with `func (s *Svc) SetHook(h Hook) { s.h = h }` (unguarded interface param -> 1 finding), `func (s *Svc) SetPtr(p *Thing) { s.p = p }` (unguarded pointer param -> 1 finding), `func (s *Svc) SetGuarded(h Hook) { if h == nil { return }; s.h = h }` (no finding), `func (s *Svc) SetPlain(n int) { s.n = n }` (value param, no finding), `func (x Svc) SetValue(h Hook) {}` (value receiver, out of scope, no finding); When analyzed; Then exactly 2 findings |
| T2 | Author the test | Create: `.../setternil/analyzer_test.go` (line 1 `//go:build gate_pending`) | `go vet -tags gate_pending ./tools/analyzers/setternil/... 2>&1 \| head` | with tag removed: `undefined: setternil.Analyzer`; with tag: excluded | valid Go; analysistest on `setterfix` | Given `analysistest.Run(t, analysistest.TestData(), setternil.Analyzer, "setterfix")`; When run after 02/04; Then the two `// want` comments match |

`// want "setter \\*Svc\\.SetHook lacks nil guard for parameter h"` on the
`SetHook` declaration line and the analogous one for `SetPtr`. Method name in
the message: receiver type name WITHOUT the pointer marker (`Svc.SetHook`), so
the `// want` patterns need regex escaping exactly as shown.

## Self-Verification Checklist

- [ ] Two files created at the exact paths
- [ ] Line 1 of analyzer_test.go is `//go:build gate_pending`
- [ ] Fixture covers: unguarded interface, unguarded pointer, guarded, value param, value receiver
- [ ] No implementation files created
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** both paths
2. **Verify command + output:** `go vet -tags gate_pending ...` output
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] `// want` messages match the frozen diagnostic text
- [ ] Fixture has zero ambiguity (value receiver and value param are negative cases)
- [ ] Test imports only `setternil` and analysistest; no impl files written

Output: APPROVED or specific gaps with file:line.

## Notes

- The analyzer has no package filter; the CI job's 14 packages
  (`ci.yml:243-257`) are passed on the command line, so fixtures can live in a
  synthetic package (`setterfix`).
