DISPATCH INSTRUCTION: write TESTS ONLY, no implementation. Implement in
/Users/caimlas/git/meept/.hermes/worktrees/godefwork. Do NOT commit. Do NOT modify non-test files.

# 00T — loop split ratchet (RED by design)

**Budget:** wall 15 min, tools 30-60, thinking low. Do NOT commit.

Self-Verification checklist:
- [ ] test compiles; failure is assertion-only (missing-split reason)
- [ ] no non-test file touched

Tests file: internal/agent/loop_split_ratchet_test.go (package agent).

Assertions:
1. `internal/agent/loop.go` has <= 1200 lines (os.ReadFile + bytes.Count).
2. Every `internal/agent/loop_*.go` file is <= 2100 lines.
3. `go doc`-level pin: parse loop.go with go/parser and assert the package still
   declares `AgentLoop` and `NewAgentLoop` (sanity that the file is not emptied
   by an over-eager cut).

MUST fail today only on assertion 1 (13,748 lines), compile clean.
