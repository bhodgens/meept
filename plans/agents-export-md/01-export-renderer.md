# Leaf 01: employeemd.Render (export renderer)

> DISPATCH INSTRUCTION: implement every task below in the assigned worktree,
> run the verify commands, report results. Do NOT run git commit. Do NOT run
> git add. The orchestrator handles all git operations.

- Parent: plans/agents-export-md/master.md
- Scope: one new file `internal/employeemd/export.go` (no edits elsewhere)
- Dependencies: none (contract C-1 below is frozen)
- Estimated context: ~45K
- **Budget:** wall 25 min | tool calls 40-80 | thinking full

## Interface Contract (exposes to siblings — frozen)

Per master.md C-1, exact signature:

```go
// Render produces an EMPLOYEE.md (YAML frontmatter + markdown body) from an
// employee definition map shaped like the agents.get RPC result (json of
// employee.Employee). Byte-compatible inverse of Parse: employeemd.Parse(
// Render(def)) reproduces the definition map for every Parse-supported key.
func Render(def map[string]any) ([]byte, error)
```

Rules (all from C-1):
1. Input keys: id (required, non-blank string), name, description, model,
   memory_scope, tools, constraints, triggers, enabled, executor_agent,
   constitution, goals, prompt (string -> body). Missing keys are omitted.
2. Output layout: `---\n<yaml frontmatter>\n---\n\n<prompt>\n`. Blank prompt
   -> no body lines after the closing delimiter.
3. `constraints.timeout` (JSON int nanoseconds from time.Duration) becomes
   frontmatter `constraints.timeout_seconds` = ns / 1_000_000_000 (integer).
   Drop zero-valued constraint keys entirely.
4. `constitution` and `goals` pass through as decoded nested maps/lists
   verbatim (autonomy_tier arrives already stringified: "tier_2_propose").
5. Never emit a top-level `prompt` key; the body carries it.
6. Errors: nil map, empty map, missing/blank/non-string id -> error with
   prefix "employeemd: render: ".

## Tasks

1. Read `internal/employeemd/md.go` (Parse + buildConstraints) — the map
   shapes and folding rules Render must invert. Read
   `internal/employee/types.go:27-33` for the Employee json shape
   (embedded BotDefinition + "constitution").
2. Write `internal/employeemd/export.go`: package doc comment, the Render
   func above, deterministic key order (marshal an ordered structure or
   yaml.MapSlice equivalent — gopkg.in/yaml.v3 emits Go map iteration order
   which is RANDOM, so build the frontmatter with an ordered
   yaml.Node tree or write keys in explicit order via a small ordered-map
   type; verify output is stable across 10 runs).
3. Round-trip guarantee, implement as a self-check inside tests you run
   locally (do NOT commit test files — repo rule says e2e only; for
   in-package confidence run `go run` scratch scripts from
   /Volumes/tmp and delete them):
   - fixture-style map (mirroring config/employees/example-employee.md via
     Parse) -> Render -> Parse -> semantic diff empty for all Parse keys.
   - timeout: constraints.timeout = 300000000000 -> timeout_seconds: 300.
4. Run: `cd /Users/caimlas/git/meept/.hermes/worktrees/agents-export-md &&
   go build ./... && go vet ./internal/employeemd/ && gofmt -l internal/employeemd/`
   (gofmt must print nothing).

## Self-Verification Checklist

- [ ] Render exists with the exact C-1 signature and doc comment.
- [ ] Deterministic frontmatter key order (run twice, bytes equal).
- [ ] Parse(Render(exampleEmployeeLikeMap)) round-trips (scratch script proof).
- [ ] No edits outside internal/employeemd/export.go; no new deps.
- [ ] go build / go vet / gofmt clean.
- [ ] No git add / git commit run.

## Review Checklist (orchestrator)

- [ ] Contract C-1 byte-exact; no invented extra exports.
- [ ] Ordered YAML output (random map order = REVIEW FAIL).
- [ ] Zero-value constraint keys dropped; timeout converted to seconds.
- [ ] Error strings prefixed "employeemd: render: ".
