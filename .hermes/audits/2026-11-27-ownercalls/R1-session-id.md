# Owner ruling 1a — employee clone fence seam keyed on session id (R2)

Commit: `c9d700bf3` on main (parent `6b55b3569`). One commit, owned paths only.

## Re-verification at HEAD

Finding R2 (`.hermes/audits/2026-11-27-regression/01-plan-agent-fence.md`) was
still live at `6b55b3569`: `employeeTurnClone` composed the fence with
`conversationID` (`voice_employee.go:506` pre-fix), so
`agent.NewSessionFenceStage` derived the per-session scratch root from a
conversation-named key — a second, parallel scratch namespace nothing else
reads or cleans, diverging from the voice lane (`loopTurnRunner.Run` composes
at `sess.ID`, voice_employee.go:709) and the chat lane
(`sessionIDForFence` returns `sess.ID`, fence_stage.go:150).

## Change

- `voice_employee.go` — `employeeTurnClone` gains a `fenceSessionID string`
  parameter; `ComposeSessionFence` is now called with it instead of
  `conversationID`. Doc comment records the ruling: conversationID is the
  LOOP identity and never scopes the fence.
- `employee_service_adapter.go` — the employee-bound executor resolves the
  fence scope from the standing session ROW's primary id:
  `sessions.Get(conversationID).ID` after `ensureEmployeeChatSession` has
  Ensured the row. Nil store / missing row / empty id falls back to the
  conversation id (legacy posture, byte-identical on gate rigs). The clone's
  loop identity is untouched: `clone.RunOnce(ctx, userMessage, conversationID)`
  and `persistEmployeeExchange(..., conversationID, ...)` unchanged.
- No components.go change needed: the fence factory closure already takes the
  id as a parameter; only the value threaded at the call site changed.
- Test callers (3 files) updated to the new signature, session id passed
  explicitly.

## Pins — `internal/daemon/rg1_session_fence_test.go` (new)

- `TestEmployeeTurnClone_FenceScopeIsSessionID` — splits the identity axes by
  construction (template id ≠ conversation id ≠ session id) and asserts the
  mint is invoked with the SESSION id through the real `employeeTurnClone`
  fence arm, plus an explicit not-equal-to-conversation guard.
- `TestEmployeeTurnClone_FenceScopeArmsSessionScratchUnderSessionID` —
  consequence-level: with the real `NewSessionFenceStage` mint and a
  pre-created `$MEEPT_HOME/scratch/<sessionID>`, a write into the session
  scratch root is admitted and a conversation-named sibling scratch root is
  denied; the worktree jail stays armed and the template stays un-fenced.

Non-vacuity probe: with the fix reverted to the `conversationID` compose,
both pins FAIL (mint keyed on the conversation id; session-scratch write
denied as outside the jail). Restored → green. Existing loop-identity pins
(`TestACPExecutor...` standing-session RunOnce id, `persistEmployeeExchange`
pins) stayed green throughout.

## Gates

- `go test -count=1 ./internal/daemon/ ./internal/agent/` — ok (82s / 119s)
  pre-commit; daemon re-run green post-commit at the new HEAD.
- `gofmt -l` clean, `go vet` clean, pre-commit hook chain passed (no
  --no-verify).

## Notes

- Shared-tree contention: two sibling commits were landing during my commit
  window (index.lock contention); waited for the lock and committed only the
  six owned paths. `git status -- internal/daemon/` clean at HEAD.
