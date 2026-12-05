# G-00T Wire Probe — Diagnostic Leaf

> **For the implementing agent:** add three probe logs, run the F6 gate
> once, read the kept daemon.log, and report the decision-table row.
> This is DIAGNOSTIC ONLY — do not fix anything. Do NOT commit. Do NOT
> use read_file on existing source files — search_files or terminal cat.
> Write once, never read back.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** instrument the mask-rewrite path to identify the hop where
  `<<<masked:` bytes are lost before the fake LLM records them.
- **Dependencies:** none (worktree already has branches 01-06 + fixture fixes).
- **Estimated Context:** 40K
- **Budget:** wall 15m | calls 40 | thinking low
- **Budget exceptions:** none

## Goal

Produce a one-row decision table naming the failing hop:
S1 firewall rebuild | S2 provider passthrough | S3 slice mismatch.

## Context

- Rewrite site: internal/agent/loop_masking.go:196-201 — the loop sets
  msgs[c.index].Content = rewriteMaskedFence(...). Legacy lane reaches it
  via maybeMaskObservations (:215) -> runPromptMaskingPass(*messages) (:268).
- Call order per iteration in internal/agent/loop.go (reasoningCycle):
  :6579 maybeMaskObservations -> :6599 prefill append -> :6666/:6668 hook
  pending append -> :6674 few-shot -> :6716 cloneMessagesForTransform ->
  transform pass -> :6783 PII MaskOutboundScoped -> :6823 overflow
  fallback re-render (legacy only) -> :7097 chatWithFailoverRaw(messages).
- Firewall entry: internal/llm/context_firewall.go processMessages,
  called from Chat/ChatWithProgress/ChatWithDeltaCallback (:543/:566/:589);
  returns a slice that MAY be rebuilt.
- Provider passthrough: internal/llm/provider_manager.go:760
  entry.Chatter.Chat(attemptCtx, messages, opts...).
- Fake records bodies at e2e/harness/fakellm.go:586 (handleCompletions,
  f.requests = append(f.requests, body)) — verbatim off the wire.
- Gate run command (KEEP the workdir):
  MEEPT_E2E_KEEP=1 go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence' -count=1 -v
  The test prints "harness: MEEPT_E2E_KEEP=1 — keeping workdir <dir>";
  daemon.log lives at <dir>/daemon.log.

## Tasks

### Task 1: probe the rewrite site

Modify internal/agent/loop_masking.go, inside the rewrite loop in
runPromptMaskingPass (immediately after masked++), add for the FIRST
candidate only:

```go
if masked == 1 {
    head := msgs[c.index].Content
    if len(head) > 80 {
        head = head[:80]
    }
    l.logger.Info("MASKWIRE rewritten", "idx", c.index,
        "head", head, "frozen", frozenMode)
}
```

Note: runPromptMaskingPass does not currently receive frozenMode; pass
it in from maybeMaskObservations (add a parameter) or read a loop field.
Minimal churn wins — a parameter is fine.

### Task 2: probe the firewall

Modify internal/llm/context_firewall.go processMessages: at function
entry and at each return path, log:

```go
f.logger.Info("MASKWIRE fw", "in", len(messages), "out", len(result))
```

(use the actual in/out variable names at each return). Also, inside the
loop over messages, if a message Role == RoleTool and
strings.Contains(msg.Content, "<<<masked:") increment a counter and log
it in the exit line ("masked_seen", count). This tells us whether the
firewall sees and preserves the bytes.

### Task 3: probe the pre-dispatch state

Modify internal/agent/loop.go at the chatWithFailoverRaw call
(around :7097): immediately before the call, log:

```go
for i, m := range messages {
    if m.Role == llm.RoleTool && strings.Contains(m.Content, "<<<masked:") {
        l.logger.Info("MASKWIRE predispatch", "i", i)
    }
}
```

(Use i < 3 to cap the log volume.)

> **Orchestrator amendment (2026-12-04, post-G-00T):** the `i < 3` cap is
> an index cap and is a false-S3b trap - the masked messages live at
> idx>=4 in this fixture, so a literal implementation never logs. Cap by
> COUNT of matched messages (log the first 3 matches) instead. The
> dispatched probe used the count-cap form and fired correctly.

### Task 4: run and report

1. `gofmt -w internal/agent/loop_masking.go internal/llm/context_firewall.go internal/agent/loop.go && go build ./...`
2. Run the gate command from Context (one run, -count=1).
3. `grep -c MASKWIRE <kept-dir>/daemon.log` and read each MASKWIRE line.
4. Fill the decision table:

| rewritten shows | fw masked_seen | predispatch shows | hop |
|---|---|---|---|
| placeholder | 0 | placeholder | S1 firewall rebuild (bytes dropped inside fw) |
| placeholder | >0 | placeholder | S2 provider/serialization loss |
| placeholder | >0 | none | S3b pre-dispatch re-source (loop.go 6599-6823) |
| original | any | any | S3 wrong slice masked (masking target != dispatch slice) |

5. Report: the table row that matches, the exact evidence line(s) quoted
   from daemon.log, and your one-sentence root-cause hypothesis.
6. Leave the probes in place (G-01 removes them). Do NOT commit.

## Self-Verification Checklist

- [ ] go build ./... green after probes
- [ ] One gate run executed with MEEPT_E2E_KEEP=1
- [ ] daemon.log read; all three probe sites confirmed emitting
- [ ] Decision-table row named with quoted evidence
- [ ] No commits made

## Review Checklist (orchestrator)

- [ ] Probes cover all three suspect hops (rewrite site, firewall, pre-dispatch)
- [ ] Decision-table row is backed by quoted daemon.log lines
- [ ] No fix attempted in this leaf
- [ ] Probes still present (G-01 removes them)
