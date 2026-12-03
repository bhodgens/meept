# Action Executors + Observability — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T3-T5
> rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.
> HOT FILE: you are the SOLO supervisor-file writer this wave (01
> REVIEWED before you dispatch).

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-RS5: disclose/surface executors, one_hop DELEGATION to
  handleRefusal, the additive `supervisor_category` event payload key,
  and wiring the executors into the branch-01 hook return path.
- **Dependencies:** 01 (this branch) REVIEWED; 01/03 hook exported
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B-seq (after 01)

## Goal

The hook's resolved action executes with exact, observable semantics:
disclose annotates, one_hop re-dispatches through the EXISTING policy,
surface gives up as today. Every escalation event names the category.

## Context

- [internal/agent/loop_refusal.go:77] - handleRefusal: one_hop DELEGATES
  here (applier + hop budget + stream epoch live inside it — reuse, do
  not duplicate)
- [internal/agent/loop_refusal.go:245] - refusalFallbackDisclosure: the
  existing code-appended suffix this feature extends
- [internal/agent/verification_escalation.go:37] -
  TopicAgentModelEscalated; the refusal publisher already posts
  {agent_id, from_model, to_model, reason, fix_loops} (loop_refusal.go:211-220)
- [internal/agent/loop_refusal.go:345] - streamAccumulator: the preview
  reset one_hop must trigger (handleRefusal already bumps the epoch —
  verify, don't re-bump)

## Verified Anchors

- [internal/agent/loop_refusal.go:213] - publisher(TopicAgentModelEscalated, ...)
- [internal/agent/loop_refusal.go:31] - maxRefusalFallbackHops

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (new file supervisor_actions.go):
// func (l *AgentLoop) applySupervisorAction(ctx, action SupervisorAction,
//     v SupervisorVerdict, userPrompt, reply string) string
//   disclose: reply + C-RS5 suffix "\n\n[supervisor: <category>]" (idempotent)
//   one_hop:  call handleRefusal(synthesized RefusalError{ProviderID:
//             "supervisor", ModelID: judged model, Source:
//             "supervisor_judge", FinishReason: string(category)}); on
//             applier-nil or refusal => degrade to disclose + Warn
//   surface:  return reply unchanged (category already logged by hook)
//   sanitize_retry (A1/D3): call the DEDICATED SanitizeModel (never the
//             judge or serving model) to strip the flagged content class
//             from the user prompt; then re-dispatch the SANITIZED work
//             per SanitizeTarget: "fallback" (default) resolves the
//             refusal-fallback model chain (the refusal_model slot /
//             spec.RefusalModel precedence) and re-runs the turn;
//             "same" re-dispatches to the current serving model.
//             Consumes the supervisor retry budget (D1). Not-sanitizable
//             (sanitizer declines / errors) => degrade to disclose +
//             Warn (fail-open). Budget exhausted => disclose + Warn.
// Event: every supervisor escalation publishes TopicAgentModelEscalated
//   with additive "supervisor_category": string(category) — no new topic.
```

### What This Leaf Consumes

- [C-RS3] resolveSupervisorAction (01 this branch)
- [01/03] hook seam + epoch-bump export

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|--------|----------------|------------|------------|-----------------|
| T1 | Disclose executor: exact suffix append, idempotence check (suffix already present => no-op), wired into hook return | Create: internal/agent/supervisor_actions.go; Modify: supervisor_hook.go return path | `go test ./internal/agent/ -run TestSupervisorDisclose -count=1` | executor absent | gate T3 GREEN | Given declined reply; Then suffix once; Given pre-suffixed reply; Then unchanged |
| T2 | One_hop delegation: synthesize the RefusalError and call handleRefusal; handle its (bool, error) — false => degrade to disclose + Warn (fail-open); verify NO double epoch bump (handleRefusal owns it) | Modify: supervisor_actions.go | `go test ./internal/agent/ -run TestSupervisorOneHop -count=1` | delegation absent | gate T4 GREEN | Given one_hop; Then handleRefusal once, hops +1, epoch moved once, event payload carries supervisor_category |
| T3 | Event emission: supervisor-sourced escalations carry the additive key; non-supervisor escalations byte-identical payloads (no key) | Modify: supervisor_actions.go | `go test ./internal/agent/ -run TestSupervisorEventPayload -count=1` | key absent | payload rows GREEN | Given supervisor escalation; Then key present; Given normal escalation; Then payload unchanged |
| T4 | Surface executor: pure pass-through + category log line | Modify: supervisor_actions.go | `go test ./internal/agent/ -run TestSupervisorSurface -count=1` | executor absent | gate T5 GREEN | Given surface; Then reply bytes identical |
| T6 | Sanitize executor (A1/D3): dedicated SanitizeModel strips flagged content from the prompt; re-dispatch per SanitizeTarget ("fallback" = refusal-fallback chain via the refusal_model precedence, "same" = current serving model); budget consumed; not-sanitizable or budget-exhausted => disclose + Warn (fail-open) | Modify: supervisor_actions.go | `go test ./internal/agent/ -run TestSupervisorSanitize -count=1` | executor absent | gate T7 GREEN | Given sanitize config + partial_boundary; Then one sanitize call + one target re-dispatch, budget -1; Given sanitizer declines; Then disclose + Warn |
| T5 | Wire applySupervisorAction into the hook return: resolution (01) -> application (here) -> stored verdict remains for post-turn inspection | Modify: supervisor_hook.go | `go test ./internal/agent/ -run 'Supervisor' -count=1` | wiring absent | full supervisor suite GREEN | Given enabled turn; Then exactly one action applied; Given action=one_hop and fallback refuses again; Then original refusal surfaces (loop policy owns give-up) |

## Self-Verification Checklist

- [ ] one_hop consumes the EXISTING hop budget (no new counter)
- [ ] sanitize_retry consumes the supervisor retry budget (D1), and its
      SanitizeModel is the DEDICATED slot (never judge/serving model)
- [ ] Degradation paths (applier nil, fallback refuses, sanitizer
      declines, budget exhausted) land on disclose or surface — never a
      lost turn
- [ ] Non-supervisor escalation payloads byte-identical
- [ ] Suffix code-appended only; no model-generated annotation

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate tail; 3. deviations (synthesized
   RefusalError field choices).

## Review Checklist (For Review Agent)

- [ ] Synthesized RefusalError does NOT carry Usage (no budget
      double-count — the judge call's usage is the caller's, if any)
- [ ] Degradation path logs Warn naming the degraded-from action
- [ ] Hook wiring: resolution happens AFTER the judge call, application
      before reply return; zero actions applied when resolveSupervisorAction
      returns the no-op

## Notes

- The synthesized RefusalError.Source value "supervisor_judge" is
  NEW — grep errors_refusal.go Source sites to confirm no switch
  statement matches on existing source strings (additive safety).
- D1 note: one_hop through handleRefusal DOES spend maxRefusalFallbackHops
  (by design — delegation, not duplication). The separate supervisor
  judge-call budget (01/03) limits how often this path can ARM.
