# Gate: Decision-Client Tests (TEST GATE)

> **For the implementing agent:** Tests only — no production code. RED for
> missing-implementation reasons only (fake httptest server; no live model).
> Do NOT commit. Write once.

## Meta
- **Parent:** ../master.md
- **Scope:** Gate the C2 systemone transport branch against a fake server.
- **Dependencies:** none (authored from pinned C1/C2)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** T

## Goal
Pin, before implementation: noul request body shape (C1 verbatim), response
mapping (`answers.<name>.noul` -> DecisionResult.Confidence/Answer by
threshold), error paths (bad status -> error, malformed JSON -> error,
`ErrDecisionUnavailable` when model config lacks decision_type), and that
the EXISTING prompt-parse path is untouched when `decision_type` is absent.

## Context
- `internal/llm/decision_client.go` — existing Ask/DecisionQuestion/DecisionResult/ErrDecisionUnavailable (READ it; extend test file, not the client)
- existing test file for the client: grep `internal/llm/decision*test*` — extend IN PLACE
- fake server pattern: `internal/testhttp/` or httptest (grep repo precedent)

## Verified Anchors
- `internal/llm/decision_client.go:1-110` — current shapes
- master C1 wire body/response verbatim

## Interface Contracts (From Parent)
Consumes C1, C2; exposes test names `TestSystemOneNoulRequestShape`,
`TestSystemOneNoulAnswerMapping`, `TestSystemOneErrorPaths`,
`TestPromptParseFallbackUnchanged`.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | shape + mapping tests | Modify: existing decision_client test file | `go test ./internal/llm/ -run 'TestSystemOne' -count=1` | FAIL: no systemone branch (ErrUnknownTransport or wrong body) | green after 03 | Given model cfg decision_type:"systemone"; When Ask(noul); Then POST body has questions.speak.type=="noul", Confidence==P(yes) |
| T2 | error + fallback pins | same file | same | as above | green | Given 500/404/bad-json; Then error, never panic; Given no decision_type; Then prompt-parse code path (assert via injected chatter) |

## Self-Verification Checklist
- [ ] Compiles against CURRENT tree (absent keys tolerated), fails at assertion level
- [ ] No production edits; existing test functions unchanged (append only)
**DO NOT COMMIT.**

## Completion Report Format
1. Files touched 2. RED output tail 3. Deviations

## Review Checklist (For Review Agent)
- [ ] RED reasons match pinned contracts; assertions not weakened

Output: APPROVED or gaps with file:line.

## Notes
Worktree: /Users/caimlas/git/meept/.hermes/worktrees/jev-voice-supervisor
If `decision_type` key name changes (Q3), orchestrator rides the dated addendum.
