# Slot API + Rewind-and-Warm — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (kv_tier_test.go: TestRewindAndWarm). Do NOT edit gate
> tests. Do NOT commit. Do NOT use read_file on existing source files —
> search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C9 — SlotInfo/EraseSlot/RewindAndWarm on RuntimeManager +
  publish-trigger wiring + TTFT verification.
- **Dependencies:** branch 04 COMPLETE (publish seam exists)
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Parameterized slot control beside the existing teardown erase, plus
RewindAndWarm: erase the session's slot, then Warm the NEW prefix so the
next turn prefills only its suffix. Config [llm.runtime.kv_rewind]
{enabled, verify_via}; triggered from the progressive-compaction publish
hook when the endpoint is llama-tier; every rewind logs tokens/ttft
before+after.

## Context

- internal/llm/teardown.go:50 — llamaServerEraseRoute = "/slots/0?action=erase"
  (hardcoded slot 0 — the NEW API parameterizes; the legacy route stays
  byte-identical for teardown).
- internal/llm/teardown.go:130 — RuntimeManager.TeardownBaseURL(endpointKey)
  (string, bool): the URL-resolution exemplar (strip /v1, base at root —
  the slot route lives at server root per teardown.go:30-34 comment).
- /slots GET (teardown.go:34 region) returns per-slot state — parse for
  SlotInfo (id, is_processing, prefix_len if present; tolerate absent
  fields — llama.cpp versions vary).
- Warm: internal/llm/warm.go:146 Client.Warm — replace-discard lane,
  zero side effects, plants the prefix through the SAME serialization.
  RewindAndWarm needs the messages to warm: the publish hook carries the
  new prefix render (hook payload from branch 04 — grep SetBlockSink /
  BlockPersist for the seam shape; extend the payload with the rendered
  prefix messages ONLY if the seam lacks them — report the interface
  addition).
- TTFT verification: internal/metrics/store.go AvgTTFTMs (:998 region) —
  RewindAndWarm does NOT compute metrics itself; it logs, and the e2e
  gate asserts via FakeLLM timing. Wire an optional callback
  OnRewind(func(endpointKey string, err error)) for daemon-side logging.
- Config: RuntimeConfig block — grep `type RuntimeConfig struct` or the
  llama spawn config in schema.go; add KVRewindConfig{Enabled bool,
  VerifyVia string} nested where runtime options live; daemon wiring
  sets it on RuntimeManager (SetKVRewindConfig, nil-guarded).

## Verified Anchors

- internal/llm/teardown.go:50/:130 — erase route / TeardownBaseURL
- internal/llm/teardown.go:30-34 — route-at-root comment + /slots docs
- internal/llm/warm.go:146 — Client.Warm
- internal/llm/runtime_manager.go:1153 region — EndpointBaseURL (grep exact)
- internal/metrics/store.go:998 region — AvgTTFTMs

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C9 verbatim (../master.md): SlotInfo/EraseSlot on RuntimeManager;
RewindAndWarm composition; + SetKVRewindConfig (nil-guarded) +
OnRewind callback setter (nil-guarded).
```

### What This Leaf Consumes

- Branch-04 publish seam; Warm lane; endpoint resolution.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | SlotInfo + EraseSlot on RuntimeManager (parameterized slot id; /slots parse tolerant; erase posts /slots/{id}?action=erase; ctx-aware; errors wrapped %w) — NEW file internal/llm/runtime_slots.go (file-disjoint) | Create: internal/llm/runtime_slots.go | `go build ./internal/llm/` | methods undefined (gate) | compiles |
| T2 | RewindAndWarm: resolve endpoint -> SlotInfo (pick idle slot: not processing, LRU heuristic = lowest id among idle; report the heuristic) -> EraseSlot -> Warm(prefix messages) -> OnRewind; disabled => no-op returning nil | Create: internal/llm/runtime_slots.go (same file) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestRewindAndWarm -count=1` | gate RED | GREEN |
| T3 | Config KVRewindConfig + SetKVRewindConfig + OnRewind (nil-guards) + daemon wiring: publish hook -> RewindAndWarm when llama-tier && enabled (hook into the branch-04 sink region in components.go — ONE hunk) | Modify: internal/config/schema.go, internal/llm/runtime_manager.go (setter region only), internal/daemon/components.go | `go build ./internal/daemon/ ./internal/config/` | fields undefined | compiles |
| T4 | Package pin appended to an existing internal/llm test file: legacy teardown route untouched (llamaServerEraseRoute bytes unchanged); EraseSlot error path (server 500) logged not panicked; disabled path makes ZERO HTTP calls | Modify: existing internal/llm/*_test.go (append) | `go test -p 2 ./internal/llm/ -run TestKVRewindDisabledNoHTTP -count=1` | pin absent | green |
| T5 | Docs: KV rewind section (route, idle-slot heuristic, disabled default, TTFT verification how-to) in the runtime workflow doc (docs/workflows/ runtime doc — grep) | Modify: docs/workflows/<runtime doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F17 GREEN; build/vet/gofmt clean; package pins green
- [ ] Legacy teardown byte-identical (pin)
- [ ] Disabled => zero HTTP (pin); enabled => erase BEFORE warm (gate
      records order on the fake upstream)
- [ ] No gate edits; deadcode clean (every exported symbol called)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. any branch-04
seam payload extension); 4. Idle-slot heuristic as landed.

## Review Checklist (For Review Agent)

- [ ] Route at server root (no /v1 prefix — teardown comment rule)
- [ ] No I/O under mutex; ctx honored (no WithoutCancel shapes)
- [ ] Errors wrapped %w; OnRewind fires on error path too
- [ ] components.go hunk single + nil-safe

Output: APPROVED or specific gaps with file + line references.

## Notes

- Multi-session-per-slot reality: if the idle slot serves another session,
  erase destroys ITS cache too — v1 accepts this (documented; single-
  session-per-slot assumption per root Notes) and OnRewind carries the
  slot id so ops can see collisions. Do not silently skip.
