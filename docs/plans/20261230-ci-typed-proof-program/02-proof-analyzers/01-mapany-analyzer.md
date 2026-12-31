# Mapany Ratchet Analyzer - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate test
> `tools/analyzers/mapany/mapany/analyzer_test.go` is committed with
> `//go:build gate_pending`; your SANCTIONED DIFF deletes ONLY that tag line.
> Do NOT delete, skip, weaken, or rewrite any gate assertion. Do NOT commit.
> Do NOT run git add. Do NOT use read_file on existing source; explore with
> search_files / terminal cat. After writing a file, do NOT read it back - write
> once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `tools/analyzers/mapany` (`main.go` + `mapany/analyzer.go`
  + `mapany/baseline.go`): new-findings-only `map[string]any` ratchet in named
  seam packages with per-owner count baseline.
- **Dependencies:** 00T-mapany-analyzer-gate (TESTS_VALIDATED)
- **Estimated Context:** 85K
- **Budget:** wall [40m] | tool calls [130] | thinking [full]
- **Budget exceptions:** `go run ./tools/analyzers/mapany/ ./...` (~30s) declared bounded
- **Concurrency Group:** B

## Goal

A `go/analysis` analyzer that keeps the seam packages clean: existing
`map[string]any` stock is tolerated through a committed baseline of per-owner
counts; any NEW occurrence (new owner, or count above baseline) is reported and
`singlechecker` exits 1. Same policy as the deadcode gate: new findings block,
re-baselining is shrink-or-equal only (enforced in 02/02).

## Context

- Analyzer precedent to copy: `tools/analyzers/predid/main.go` (singlechecker),
  `tools/analyzers/predid/predid/analyzer.go` (doc, `inspect.Analyzer`, `run`),
  `tools/analyzers/fieldguard/fieldguard/analyzer_test.go` (analysistest).
- Flags are declared on `Analyzer.Flags` in `analyzer.go`:
  `baseline` (default `tools/analyzers/mapany/baseline.txt`) and `seampkgs`
  (default `github.com/bhodgens/meept/internal/rpc,github.com/bhodgens/meept/internal/comm/http,github.com/bhodgens/meept/internal/config`).
- Counting rule: B2-1 in ../orchestrator.md (owner keys `pkgvar`, `Func`,
  `Type.Method`; count `map[string]any` and zero-method `map[string]interface{}`).
- Baseline file format: C3 in ../../master.md
  (`<import-path> <owner> <count>`, `#` comments allowed).
- When run via `go run ./tools/analyzers/mapany/ ./...` the working dir is the
  module root, so the default baseline path resolves.

## Verified Anchors

- `tools/analyzers/predid/main.go:1-14` - singlechecker main layout.
- `tools/analyzers/predid/predid/analyzer.go:33-43` - `var Analyzer = &analysis.Analyzer{Name, Doc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run}`.
- `tools/analyzers/fieldguard/fieldguard/analyzer_test.go:1-16` - gate test that will run against your Analyzer.
- `tools/analyzers/mapany/mapany/testdata/baseline.txt` - fixture baseline the gate test sets via `-baseline`.
- `tools/analyzers/mapany/mapany/testdata/src/github.com/bhodgens/meept/internal/rpc/rpc.go` - fixture with the 4 owners.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// tools/analyzers/mapany/main.go
package main
func main() { singlechecker.Main(mapany.Analyzer) }

// tools/analyzers/mapany/mapany/analyzer.go
package mapany
var SeamPackages = []string{
	"github.com/bhodgens/meept/internal/rpc",
	"github.com/bhodgens/meept/internal/comm/http",
	"github.com/bhodgens/meept/internal/config",
}
var Analyzer = &analysis.Analyzer{
	Name: "mapany", Doc: doc,
	Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: run,
}
// Flags: baseline (string), seampkgs (comma-separated string)

// tools/analyzers/mapany/mapany/baseline.go
type Baseline map[string]int // key: "<import-path> <owner>" -> allowed count
func LoadBaseline(path string) (Baseline, error)
```

### What This Leaf Consumes

- [C3 mapany] - CLI flags, diagnostic text, baseline line format.
- [B2-1 owner rule] - owner keys and counted type expressions.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Baseline parser | Create: `tools/analyzers/mapany/mapany/baseline.go` | `go build ./tools/analyzers/mapany/mapany/` | n/a | builds | Given a baseline line `<pkg> <owner> <count>`; When parsed; Then map contains key `<pkg> <owner>` = count; comments/blank lines ignored; malformed lines return an error |
| T2 | Analyzer counting + excess reporting | Create: `tools/analyzers/mapany/mapany/analyzer.go` | `go test -tags gate_pending ./tools/analyzers/mapany/... -run TestMapany -p 2` | gate test excluded by tag until T4 | with tag removed test passes | Given a package not in `seampkgs`; Then no findings; Given each seam package; Then per-owner counts vs baseline produce findings only for excess/new owners at positions `positions[baseline:]` |
| T3 | Standalone main | Create: `tools/analyzers/mapany/main.go` | `go run ./tools/analyzers/mapany/ ./internal/rpc/ 2>&1 \| head` | n/a | runs; exit 1 while findings exist (no baseline yet) | Given `-baseline` missing; Then `LoadBaseline` error (fail closed: do NOT silently treat missing baseline as empty) |
| T4 | Lift the gate tag (sanctioned diff) | Modify: `tools/analyzers/mapany/mapany/analyzer_test.go:1` (delete only `//go:build gate_pending`) | `go test ./tools/analyzers/mapany/... -p 2` | n/a | TestMapany passes | Given the fixture; Then 3 findings match the `// want` comments |

**Behavior details (frozen):**
- Missing baseline file: `run` returns an error (fail-closed) — an agent must not
  be able to disable the gate by deleting the baseline.
- Empty baseline (0 entries) with a seam package that contains occurrences:
  every occurrence is a finding (non-vacuous).
- Report uses `pass.Reportf(pos, "new map[string]any in seam package %s: %s baseline %d, now %d", pkgPath, owner, allowed, count)`.
- Owner for top-level declarations: `pkgvar`; for methods: receiver base type
  name + `.` + method name; free functions: function name.
- Follow `inspect` order; findings sorted by token.Pos for determinism.

## Self-Verification Checklist

- [ ] `go test ./tools/analyzers/mapany/... -p 2` green (gate test un-tagged, passing)
- [ ] `go build ./tools/analyzers/...` clean
- [ ] Only `main.go`, `analyzer.go`, `baseline.go` created and `analyzer_test.go:1` tag line deleted
- [ ] Missing baseline fails closed; malformed baseline line errors
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Counting rule B2-1 exact (both map value spellings, all 3 owner kinds)
- [ ] Diagnostic text matches C3 verbatim; exit 1 through singlechecker
- [ ] Missing baseline = error; empty baseline = all findings
- [ ] Gate test diff is exactly the tag-line deletion; assertions untouched
- [ ] Deterministic output; gofmt clean; no debug artifacts; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- `-seampkgs` default must equal master C2 packages exactly (the ratchet scope).
- No `map[string]any` struct-field counting exception: `pkgvar` covers struct
  fields; baseline them, do not special-case.
