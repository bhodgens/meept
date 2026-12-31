# Mapany Analyzer Test Gate - Implementation Leaf (Test Gate)

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY - do NOT write or modify implementation files. Analyzer test
> files carry `//go:build gate_pending` so HEAD compiles; implementation leaf
> 02/01 deletes that line. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Author the `mapany` analyzer test (build-tagged) and its
  `analysistest` fixtures + fixture baseline pinning B2-1 counting and C3
  diagnostic format.
- **Dependencies:** none (dispatched in Parallel Phase 0 with 01T)
- **Estimated Context:** 55K
- **Budget:** wall [20m] | tool calls [60] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the `mapany` analyzer contract before it exists: which `map[string]any`
shapes count, how owners are named (`pkgvar`, `Func`, `Type.Method`), and that
only excess-over-baseline occurrences are reported, with the exact C3
diagnostic text.

## Context

- `analysistest` fixture layout precedent: `tools/analyzers/mutexio/mutexio/testdata/src/github.com/...`
  and `:.../prodsink`; test precedent
  `tools/analyzers/fieldguard/fieldguard/analyzer_test.go`.
- Fixtures under `testdata/src/` are not compiled until the test runs and the
  analyzer exists, so they can reference arbitrary package paths.
- The analyzer under test is `tools/analyzers/mapany/mapany` package `mapany`,
  symbol `Analyzer` with flags `-seampkgs` and `-baseline` (C3).

## Verified Anchors

- `tools/analyzers/fieldguard/fieldguard/analyzer_test.go:9-16` - `analysistest.Run` pattern.
- `tools/analyzers/fieldguard/main.go:14` - `singlechecker.Main(...)`.
- `tools/analyzers/mutexio/mutexio/testdata/src/github.com` - GOPATH-style fixture path precedent.
- `docs/plans/20261230-ci-typed-proof-program/02-proof-analyzers/orchestrator.md` - B2-1 owner keys + diagnostic text.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `tools/analyzers/mapany/mapany/analyzer_test.go` (line 1 `//go:build gate_pending`)
- `tools/analyzers/mapany/mapany/testdata/src/github.com/bhodgens/meept/internal/rpc/rpc.go`
- `tools/analyzers/mapany/mapany/testdata/baseline.txt`

### What This Leaf Consumes

- [C3 mapany] - analyzer name `mapany`; diagnostic
  `new map[string]any in seam package <import-path>: <owner> baseline <n>, now <m>`.
- [B2-1 owner rule] - owners `pkgvar`, `FuncName`, `Type.Method`; counted type
  `map[string]any` and `map[string]interface{}` (zero-method interface).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Author the fixture package with 4 owners | Create: `.../testdata/src/github.com/bhodgens/meept/internal/rpc/rpc.go` | `gofmt -l <fixture>` | n/a (data) | fixture is valid Go (after tag removed it compiles under analyzistest) | Given the fixture; When analyzed; Then it has: `baselinedFn` (1 occurrence, baseline 1 -> no finding), `grownFn` (2 occurrences, baseline 1 -> 1 finding at the second), `newFn` (1 occurrence, absent from baseline -> 1 finding), a `type Holder struct { Extra map[string]any }` (owner `pkgvar`, absent -> 1 finding), and a method `(h *Holder) Method() map[string]interface{}` (owner `Holder.Method`, absent -> 1 finding) |
| T2 | Author the fixture baseline | Create: `.../testdata/baseline.txt` | `cat` review | n/a (data) | contains exactly `github.com/bhodgens/meept/internal/rpc baselinedFn 1` and `github.com/bhodgens/meept/internal/rpc grownFn 1` | Given baseline + fixture; When the analyzer runs; Then only the expected excess/new findings fire |
| T3 | Author the analyzer test | Create: `.../mapany/analyzer_test.go` (line 1 `//go:build gate_pending`) | `go vet -tags gate_pending ./tools/analyzers/mapany/... 2>&1 \| head` | with the tag removed: `undefined: mapany.Analyzer`; with the tag: excluded | valid Go; sets both flags; runs analysistest on the rpc fixture | Given `Analyzer.Flags.Set("seampkgs", "github.com/bhodgens/meept/internal/rpc")` and `-baseline <testdata>/baseline.txt`; When `analysistest.Run(t, analysistest.TestData(), Analyzer, "github.com/bhodgens/meept/internal/rpc")`; Then `// want` comments match the 3 findings exactly |

**Test shape:**

```go
//go:build gate_pending

package mapany_test

import (
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/tools/analyzers/mapany/mapany"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestMapany_RatchetBaseline(t *testing.T) {
	_ = mapany.Analyzer.Flags.Set("seampkgs", "github.com/bhodgens/meept/internal/rpc")
	baseline := filepath.Join(analysistest.TestData(), "baseline.txt")
	_ = mapany.Analyzer.Flags.Set("baseline", baseline)
	analysistest.Run(t, analysistest.TestData(), mapany.Analyzer, "github.com/bhodgens/meept/internal/rpc")
}
```

`// want` comment text: `// want "new map\\[string\\]any in seam package github.com/bhodgens/meept/internal/rpc: grownFn baseline 1, now 2"`
for the excess occurrence, and matching `now 1` diagnostics for `newFn`, `pkgvar`,
`Holder.Method`.

## Self-Verification Checklist

- [ ] Three files created exactly at the paths above
- [ ] Line 1 of analyzer_test.go is `//go:build gate_pending`
- [ ] Fixture + baseline encode the B2-1 rule with zero ambiguity
- [ ] No implementation files created
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** `go vet -tags gate_pending ...` output
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] `// want` diagnostics match C3 text and B2-1 owners exactly
- [ ] Baseline fixture covers at-baseline (silent), over-baseline (excess only), new-owner
- [ ] Test sets both flags; no import of not-yet-existing symbols outside `mapany`
- [ ] No implementation written; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- Do not add a fixture under a PRIVATE path like `testdata/src/seamfix`: the
  analyzer's `-seampkgs` matches the real import path, so fixtures live under
  `testdata/src/github.com/bhodgens/meept/internal/rpc`.
