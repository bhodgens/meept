# Setternil Analyzer (Candidate Test-Invariant Conversion) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate test
> `tools/analyzers/setternil/setternil/analyzer_test.go` is committed with
> `//go:build gate_pending`; your SANCTIONED DIFF deletes ONLY that tag line.
> Do NOT delete, skip, weaken, or rewrite any gate assertion. Do NOT commit.
> Do NOT run git add. Do NOT use read_file on existing source; explore with
> search_files / terminal cat. After writing a file, do NOT read it back - write
> once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `tools/analyzers/setternil` (AST analyzer for the setter
  nil-guard rule), make its gate test pass, and report a measured finding count
  across the 14 packages the `go-setter-tests` CI job runs.
- **Dependencies:** 01T-setternil-gate (TESTS_VALIDATED)
- **Estimated Context:** 85K
- **Budget:** wall [40m] | tool calls [140] | thinking [full]
- **Budget exceptions:** `go run ./tools/analyzers/setternil/ <14 pkgs>` (~30s) declared bounded
- **Concurrency Group:** C (parallel with 02-baseline-ratchet)

## Goal

`go-setter-tests` (`ci.yml:225-257`, ~166s per the baseline brief) executes
reflective nil-guard tests (`TestAllSetters_NilSafe` in 14 packages, e.g.
`internal/lint/setters_test.go:10-36`) for a rule that is static-analysis
shaped. This leaf builds the candidate analyzer so branch 03 can decide — on
MEASURED evidence — whether the test job can be retired or supplemented.

## Context

- Rule (CLAUDE.md, quoted in `.githooks/pre-commit-setters:6-9`): "Every `Set*`
  method on a tool/service struct that accepts an interface or pointer type MUST
  include a nil guard."
- Rule for this analyzer (v1, frozen): a method whose name starts with `Set`,
  whose receiver is a pointer (`*T`), and which has a parameter of pointer,
  interface, slice, map or func type, must contain a guard `if <param> == nil`
  (or `<param> != nil` wrapping the use) BEFORE the first use of `<param>` in the
  body. A parameter never used in the body is not flagged (nothing can deref it).
  Receiver nil-checks are out of scope in v1.
- Diagnostic: `pass.Reportf(fn.Name.Pos(), "setter %s.%s lacks nil guard for parameter %s", recvBase, fn.Name.Name, paramName)`.
- No package filter: run it on `./internal/...` or on the 14 CI packages.
- DO NOT edit `TestAllSetters_NilSafe` or the CI job in this leaf.

## Verified Anchors

- `tools/analyzers/setternil/setternil/analyzer_test.go` - committed gate test (tag line 1 to delete).
- `tools/analyzers/setternil/setternil/testdata/src/setterfix/setterfix.go` - fixture with the 2 expected findings.
- `internal/lint/setters_test.go:10-36` - TestAllSetters_NilSafe example.
- `.github/workflows/ci.yml:243-257` - the 14 packages to measure: internal/agent, internal/services, internal/llm, internal/llm/metrics, internal/rpc, internal/queue, internal/security, internal/skills, internal/selfimprove, internal/comm/telegram, internal/daemon, internal/code/tools, internal/lint, internal/tools/builtin.
- `tools/analyzers/predid/main.go:1-14` - singlechecker layout.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// tools/analyzers/setternil/main.go
package main
func main() { singlechecker.Main(setternil.Analyzer) }

// tools/analyzers/setternil/setternil/analyzer.go
package setternil
var Analyzer = &analysis.Analyzer{Name: "setternil", Doc: doc, Run: run}
// Diagnostic text (frozen; the gate test's // want patterns depend on it):
//   "setter <Type.Method> lacks nil guard for parameter <name>"
```

### What This Leaf Consumes

- [01T gate diagnostic contract] - analyzer name, message text, fixture
  expectations.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement analyzer | Create: `tools/analyzers/setternil/setternil/analyzer.go` | `go build ./tools/analyzers/setternil/...` | n/a | builds | Given the fixture; When analyzed; Then 2 findings at the method declarations |
| T2 | Standalone main | Create: `tools/analyzers/setternil/main.go` | `go run ./tools/analyzers/setternil/ ./internal/lint/ 2>&1 \| head` | n/a | runs and reports | Given a package with violating setters; Then findings print and exit 1 |
| T3 | Lift the gate tag (sanctioned diff) | Modify: `tools/analyzers/setternil/setternil/analyzer_test.go:1` (delete only `//go:build gate_pending`) | `go test ./tools/analyzers/setternil/... -p 2` | n/a | gate test PASSES | Given the fixture; Then the 2 `// want` patterns match exactly |
| T4 | Measure on the 14 CI packages | (no file; report only) | `go run ./tools/analyzers/setternil/ ./internal/agent/ ./internal/services/ ./internal/llm/ ./internal/llm/metrics/ ./internal/rpc/ ./internal/queue/ ./internal/security/ ./internal/skills/ ./internal/selfimprove/ ./internal/comm/telegram/ ./internal/daemon/ ./internal/code/tools/ ./internal/lint/ ./internal/tools/builtin/ 2>&1 \| grep -c 'lacks nil guard'` | n/a | a measured count recorded | Given the 14 packages at branch head; When run; Then print the count and the first 20 findings in the report |

**Implementation hints:** walk `pass.Files`; for each `*ast.FuncDecl` with a
receiver and a name starting `Set`; check receiver type is `*ast.StarExpr`;
collect params whose type is pointer/interface/array/map/func/channel; inspect
the body statements with `ast.Inspect` for the first use of the param ident and
whether a binary `== nil` / `!= nil` condition on that ident precedes it. Flag
when no guard precedes the first use.

## Self-Verification Checklist

- [ ] `go test ./tools/analyzers/setternil/... -p 2` green (gate test un-tagged, passing)
- [ ] `go build ./tools/analyzers/setternil/...` clean
- [ ] Only `main.go`, `analyzer.go` created and `analyzer_test.go:1` tag line deleted
- [ ] Measured count over the 14 packages recorded in the completion report
- [ ] `TestAllSetters_NilSafe` files untouched; `ci.yml` untouched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** gate test output; measured count line
3. **Measurement:** count + first 20 findings on the 14 packages
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Rule matches the frozen v1 text; diagnostic text matches the gate test
- [ ] No false positive on the negative fixtures (value receiver, value param)
- [ ] Gate test diff is exactly the tag-line deletion; assertions untouched
- [ ] No CI/hook wiring added; no tests deleted; gofmt clean

Output: APPROVED or specific gaps with file:line.

## Notes

- Retirement of `go-setter-tests` is NOT decided here: branch 03/02 acts only on
  a census row + a measured extraction decision recorded in 05/02. Report the
  measured count so the decision has evidence.
