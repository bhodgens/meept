DISPATCH INSTRUCTION: write TESTS ONLY, no implementation. Implement in
/Users/caimlas/git/meept/.hermes/worktrees/godefwork. Do NOT commit. Do NOT modify non-test files.

# 00T — schema split ratchet (RED by design)

**Budget:** wall 15 min, tools 30-60, thinking low. Do NOT commit.

Self-Verification checklist:
- [ ] test compiles; failure is assertion-only (missing-split reason)
- [ ] no non-test file touched

Tests file: internal/config/schema_split_ratchet_test.go (package config_test).

Assertions:
1. `internal/config/schema.go` has <= 200 lines (count via os.ReadFile+bytes.Count).
2. Every `internal/config/schema_*.go` file is <= 1500 lines.
3. `DefaultConfig()` returns a Config whose `ValidateAll()` is nil.
4. Reflection pin: `reflect.TypeOf(Config{})` has exactly 74 fields and every
   json tag name is unique (walk fields, extract the name before the first comma).

These MUST fail today for the missing-split reason (schema.go is 8,076 lines),
not for undefined symbols: compile clean, fail on assertion only.
