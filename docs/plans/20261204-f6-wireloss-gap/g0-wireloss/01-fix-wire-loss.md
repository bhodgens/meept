# G-01 Fix the Wire-Loss — Implementation Leaf

> **For the implementing agent:** the probe leaf (00T-wire-probe) named
> the failing hop. Apply the minimal fix for that hop, run the gates, and
> report. Do NOT commit. Do NOT use read_file on existing source files —
> search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** make every post-mask dispatch carry `<<<masked:` bytes on
  the wire so TestBatchedMaskingCadence and TestMaskedPlaceholderShape
  pass, without weakening any assertion and without regressing the
  flag-off byte-identity pin.
- **Dependencies:** G-00T COMPLETE (hop named; brief pinned with its row).
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 80 | thinking full
- **Budget exceptions:** e2e gate suite run takes 5-8 minutes (named;
  not a stall).

## Goal

Root-cause the wire-loss hop named by G-00T and fix it so the rewrite
made at loop_masking.go:197 is byte-visible to the HTTP wire for every
subsequent dispatch.

## Context (hop playbook — apply the row G-00T reported)

### Row S1 — firewall rebuild (context_firewall.go)

- processMessages (internal/llm/context_firewall.go:654) receives the
  caller's slice. If any path inside it re-sources messages from
  conversation state, compaction, or a fresh render, it discards the
  rewritten view. Fix: operate ONLY on the caller's slice; if compaction
  needs a different render, it must compact the CALLER's list in place
  (filter/rewrite elements), never substitute a re-render.
- Callers: Chat :543, ChatWithProgress :566, ChatWithDeltaCallback :589 —
  all pass chatOpts.frozenPrompt; the legacy lane passes frozenPrompt=false,
  so the full reducer pipeline runs. Check the compaction/compression
  branches for `result := append([]ChatMessage{}, ...)` style rebuilds and
  for any call into conv/GetWindowedMessages. The firewall has no
  conversation reference, so a re-render would have to arrive via config —
  inspect for closure captures.
- Constraint: firewall behavior when masking is DISABLED must remain
  byte-identical (flag-off pin TestMaskingFlagOffInert).

### Row S2 — provider passthrough (provider_manager.go)

- ProviderManager.Chat (:630) -> entry.Chatter.Chat (:760). Verify
  messages flows by reference with no re-render, admission truncation,
  or alias-resolution substitution that rebuilds the slice. If any
  attempt-level copy drops the tail, pass the rewritten slice through
  unchanged. Also check ChatWithDeltaCallback (:3222) wraps and forwards
  the same slice.

### Row S3 — slice mismatch (loop.go)

- maybeMaskObservations runs at :6579 on `messages`. Between :6579 and
  dispatch (:7097) these re-assign `messages`: :6599 prefill append
  (append on same array — safe), :6666/:6668 hook pending append (safe),
  :6674 few-shot inject (check return), :6716 cloneMessagesForTransform
  (NEW slice — but a copy PRESERVES Content strings, safe), :6734
  tr.Messages (hook may substitute — inspect the registered security
  transform), :6783 PII MaskOutboundScoped (in-place, safe),
  :6823 overflow fallback re-render (calls conv.GetWindowedMessages —
  DISCARDS the rewritten view; only fires on overflow, unlikely in this
  fixture).
- If the probe shows "rewritten shows original": the masked slice is not
  the dispatched slice. Fix: move maybeMaskObservations to AFTER the last
  re-assignment (immediately before :7097), or make the last re-assigning
  lane re-run the mask pass. Prefer moving the call — one site, and it
  keeps flag-off semantics (Enabled=false -> return immediately).
  Note the PII lane (:6783) and transform lane (:6716) intentionally
  run after assembly; masking after them is fine (masked spans are not
  PII and not security-relevant — the placeholder replaces tool output).

### Constraint (applies to every row)

- Flag-off path stays byte-identical: TestMaskingFlagOffInert +
  TestFlagOffByteIdentical must stay green.
- Gate assertions must NOT be weakened (floor=100, batch n<1, stability
  check in masking_test.go are the committed intent).
- No --no-verify (Go files will be staged later by the orchestrator).

## Tasks

### Task 1: implement the fix for the reported hop

Apply the playbook entry for G-00T's row. Minimal diff. If the row is S3
and the fix is moving maybeMaskObservations, remove the :6579 call and
add the call immediately before the chat dispatch (after the PII lane,
before :7097), passing frozenMode as computed at :6505.

### Task 2: gates

```bash
go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence|TestMaskedPlaceholderShape' -count=1 -v
```
Expected: both PASS.

### Task 3: unit pins

```bash
go test -p 2 -count=1 -run 'TestMaskedSpanStability|TestMaskingFlagOffInert' ./internal/agent/
go test -p 2 -count=1 -run 'TestKVRewind|TestAKV|TestSlotInfo' ./internal/llm/
```
Expected: ok.

### Task 4: full gate suite + cleanup

1. Remove ALL probes from G-00T (grep -rn MASKWIRE internal/ -> 0 hits).
2. `gofmt -w internal/ e2e/ && go build ./...`
3. `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1` — ok.

### Task 5: report

Report: root cause (one sentence), the hop row, files changed with
line counts, every gate output verbatim, and confirmation
`grep -rn MASKWIRE internal/` returns nothing.

## Self-Verification Checklist

- [ ] Root cause named; fix matches the G-00T row
- [ ] F6 gate pair PASS (real output quoted)
- [ ] Full gate suite ok
- [ ] Flag-off pins green
- [ ] Zero MASKWIRE hits; gofmt clean; build green
- [ ] No commits made

## Review Checklist (orchestrator)

- [ ] Root cause plausible and matches the G-00T evidence row
- [ ] Diff is minimal (no drive-by refactors)
- [ ] Gate assertions unchanged (floor 100, n<1, stability check intact)
- [ ] Probe logs fully removed
- [ ] All five integration gates from ../master.md re-run and green
