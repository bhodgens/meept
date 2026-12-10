# Leaf 02: agents export CLI command

> DISPATCH INSTRUCTION: implement every task below in the assigned worktree,
> run the verify commands, report results. Do NOT run git commit. Do NOT run
> git add. The orchestrator handles all git operations.

- Parent: plans/agents-export-md/master.md
- Scope: new file `cmd/meept/agents_export.go` + one-line registration in
  `cmd/meept/agents_cmd.go` (`newAgentsCmd`) + examples block in `agentsLong`
- Dependencies: leaf 01 REVIEWED (uses `employeemd.Render`, contract C-1)
- Estimated context: ~35K
- **Budget:** wall 20 min | tool calls 30-60 | thinking low

## Interface Contract (exposes to siblings — frozen)

Per master.md C-2:

```go
func newAgentsExportCmd() *cobra.Command
```

- `Use: "export <id> [path]"`, `Short: "export an employee as an EMPLOYEE.md"`,
  `Args: cobra.RangeArgs(1, 2)`.
- Flow: `connectDaemon()` -> `client.Call("agents.get",
  map[string]any{"id": id})` -> `json.Unmarshal` to map -> `rpcError(resultMap)`
  check -> `employeemd.Render(resultMap)`.
- `[path]` omitted or equal to `-`: print the markdown bytes to stdout and
  nothing else. Otherwise `os.WriteFile(path, out, 0o644)` then print
  `exported agent <id> -> <path>` (lowercase).
- Register: add `cmd.AddCommand(newAgentsExportCmd())` in `newAgentsCmd()`
  next to the other AddCommand lines (agents_cmd.go ~line 63-82).
- `agentsLong`: add one Example line
  `  meept agents export <id> employee.md             # share as markdown`.

## Tasks

1. Read `cmd/meept/agents_cmd.go` lines 260-470 (list/show commands: the
   connectDaemon + Call + unmarshal + rpcError idiom to copy) and line 60-85
   (AddCommand block).
2. Write `cmd/meept/agents_export.go` per the contract. Mirror the file
   header comment style of the neighbouring command files (package main,
   doc comment naming the surface).
3. Wire the AddCommand registration + agentsLong example.
4. Run: `cd /Users/caimlas/git/meept/.hermes/worktrees/agents-export-md &&
   go build ./... && go vet ./cmd/meept/ && gofmt -l cmd/meept/` then
   `go run ./cmd/meept agents export --help` (prints usage, exit 0).

## Self-Verification Checklist

- [ ] Exact Use/Short/Args strings from the contract.
- [ ] stdout mode emits ONLY the markdown (test: pipe through Parse offline).
- [ ] Error paths return wrapped errors (daemon down, rpc error, render
      error) — no silent exit.
- [ ] go build / go vet / gofmt clean; --help renders.
- [ ] No git add / git commit run.

## Review Checklist (orchestrator)

- [ ] Contract C-2 byte-exact (flags, strings, registration line).
- [ ] Lowercase UI text.
- [ ] No logic in agents_cmd.go beyond the one AddCommand line + Long edit.
