# SystemOne Transport in DecisionClient - Implementation Leaf

> **For the implementing agent:** Implement all tasks TDD. Gate tests
> (00T-gate-client) are committed — make them green; never edit them.
> Do NOT commit. Write once per file; grep/sed exploration.

## Meta
- **Parent:** ../master.md
- **Scope:** `decision_type:"systemone"` transport branch in the existing DecisionClient + config field.
- **Dependencies:** 00T-gate-client TESTS_VALIDATED; 01 live C1 transcript (schema truth)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B

## Goal
C2: when the decision-model ModelConfig declares decision_type systemone,
`Ask` POSTs {state, questions:{name:{type,instructions,criteria}}} to
`<baseURL dir>/systemone` (NOTE: baseURL is /v1 — the endpoint is
`/v1/systemone`; build the URL by joining per 01's REAL transcript, not
guesswork) and maps `answers[name].noul` -> DecisionResult (Confidence=P,
Answer = true/false label by Threshold, Raw from criteria). All other
behavior (prompt-parse default, ErrDecisionUnavailable, Available) byte-identical.

## Context
- `internal/llm/decision_client.go` — Ask, DecisionQuestion{State,Type,Prompt,Options,Threshold}, DecisionResult{Answer,Confidence,Raw}; lazy chatter resolution — systemone branch bypasses chatter entirely (own http client, ctx-bounded)
- `internal/config/config.go:629-640` — decision_model slot config; ModelConfig fields pattern (capabilities/transient_retries) for adding `DecisionType string` to models.json5 ModelConfig (locate the struct; grep ModelsConfig)
- transport timeouts: reuse the classifier's client posture (fresh dial + bounded timeout); NO retry loop (infra call, caller owns budget via ctx)
- zero-side-effect rule (internal/llm/AGENTS.md Warm/canary precedent): no ledger, no alias health, no slot gate

## Verified Anchors
- `internal/llm/decision_client.go:11-110`
- `internal/config/config.go:629` (slot exists)
- 01 report: live request/response (the ONLY schema source)

## Interface Contracts (From Parent)
Exposes: `ModelConfig.DecisionType`, Ask systemone branch behavior.
Consumes: C1 verbatim (+ 01 addendum if schema differed).

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | config field | Modify: internal/config models struct (+ config test file if existing) | go build ./internal/config/ | unknown field | parses decision_type | Given models.json5 decision_type:"systemone"; When load; Then ModelConfig.DecisionType set |
| T2 | systemone transport | Modify: internal/llm/decision_client.go | go test ./internal/llm/ -run 'TestSystemOne' -count=1 | gate RED | gate GREEN | per gate |
| T3 | noul mapping + threshold | same | same | — | Answer/Raw exact | p>=Threshold -> answer true-label |
| T4 | full regression | go test -p 2 ./internal/llm/ ./internal/config/ -count=1 | — | — | ok | existing decision tests untouched-green |

## Self-Verification Checklist
- [ ] prompt-parse path unchanged when DecisionType==""
- [ ] ctx honored end-to-end; single attempt
- [ ] no new exported symbol without consumer (deadcode gate) — DecisionType read in client = consumer
**DO NOT COMMIT.**

## Completion Report Format
1. files 2. RED->GREEN tails 3. deviations

## Review Checklist (For Review Agent)
- [ ] URL built per 01 transcript, not assumption; criteria true/false mapped per C1
- [ ] gate diff untouched

Output: APPROVED or gaps.

## Notes
Worktree per master. If 01 found the response shape differs (Q1), C1 addendum
rides this brief — follow the addendum, not the original card.
