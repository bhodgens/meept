# RPC Seam: dev + attention + queue - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing
> source; explore with search_files / terminal cat. After writing a file, do NOT
> read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Convert `internal/rpc/dev.go` (17 map sites), `internal/rpc/queue.go`
  (9 map sites) and `internal/rpc/attention.go` (12 map sites, 1 param decode) to
  strictjson decode + typed response structs; the one protocol-shaped
  `AttentionResolve.Params` map stays and is recorded as a documented exception.
- **Dependencies:** 03-rpc-kanban-skills (same package serial: rpc chain)
- **Estimated Context:** 90K
- **Budget:** wall [30m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C4

## Goal

Seams `rpc.dev`, `rpc.queue`, `rpc.attention`. Param decodes:
`dev.go:214`, `dev.go:277`; `queue.go:115, :152, :187, :275`;
`attention.go:328`. Response maps: `dev.go:153, :162, :175, :196, :227, :233`;
`queue.go:134, :171, :213, :223, :238`; `attention.go:543` and the item literals
around `:412-620`.

## Context

- `attention.go:147` is `Params map[string]any \`json:"params"\`` inside
  `AttentionResolve` — a UI action descriptor that carries a different RPC's
  params per action (`:412` `agents.goals.approve_gate` with `goal_id`, `:517`
  `task.cancel` with `task_id`). This is a protocol-shaped dynamic bag: LEAVE it
  as `map[string]any` with a comment saying why, and list it in the report so
  the branch-02 baseline absorbs it. Do not invent a union type here.
- `attention.go:328` decodes `raw` into list params — route through
  `strictjson.Policy("rpc.attention")`.
- `dev.go` reads the model registry files (`loadModels`, `:46`); do not change
  load semantics, only the RPC response construction.
- Error prefix `invalid params:` preserved everywhere.

## Verified Anchors

- `internal/rpc/dev.go:214, :277` - `json.Unmarshal(params, &req)` (switch-model, test-llm).
- `internal/rpc/dev.go:153, :162, :175, :196, :227, :233` - `map[string]any` response literals.
- `internal/rpc/queue.go:104, :141, :178, :266` - handlers with param decodes at `:115, :152, :187, :275`.
- `internal/rpc/queue.go:134, :171, :213, :223, :238` - response maps; `:238` `func sessionParkedTaskStates(...) []map[string]any`.
- `internal/rpc/attention.go:147` - `Params map[string]any` (documented exception).
- `internal/rpc/attention.go:328` - param decode in `handleAttentionList`.
- `internal/rpc/attention.go:543` - `return map[string]any{"items": items}, nil`.
- `internal/strictjson/strictjson.go` - C1 helper.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/rpc/dev.go, queue.go, attention.go (new, unexported)
type devListModelsResult struct { ... }        // keys from :153-181
type queueStatusResult struct { ... }          // keys from :213-235
type attentionListResult struct { Items []AttentionItem `json:"items"` }
// remaining response structs per replaced literal, keys unchanged
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Policy`; seam ids `rpc.dev`, `rpc.queue`, `rpc.attention`.
- [B1-2 seam map] - this leaf owns `internal/rpc/dev.go`, `internal/rpc/attention.go`, `internal/rpc/queue.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin dev/queue/attention response wire keys | Create: `internal/rpc/surfaces_typed_pin_test.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Surfaces' -p 2` | n/a (pin green against current payloads) | PASS before/after | Given each converted handler's return marshalled; When key sets compared; Then identical to the pre-change keys |
| T2 | Convert dev.go decodes + response maps | Modify: `internal/rpc/dev.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Surfaces\|TestDev' -p 2` | n/a (pin) | PASS; `grep -c 'map\[string\]any' internal/rpc/dev.go` == 0 | Given the dev models list RPC; When called; Then payload keys equal the pin |
| T3 | Convert queue.go decodes + response maps | Modify: `internal/rpc/queue.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Surfaces\|TestQueue' -p 2` | n/a | PASS; `grep -c 'map\[string\]any' internal/rpc/queue.go` == 0 | Given `queue.status`; When called; Then payload keys equal the pin; Given strict env + unknown key; Then `unknown fields` error |
| T4 | Convert attention.go decode + envelope; keep the documented exception | Modify: `internal/rpc/attention.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Surfaces\|TestAttention' -p 2` | n/a | PASS; only `AttentionResolve.Params` remains `map[string]any` (1 site) | Given `attention.list`; When called; Then payload `{"items":[...]}` unchanged |

Strict-decode test: add one `TestStrictSeam_QueueSteerUnknownKey` (or nearest
handler with a cheap dependency) using `t.Setenv("MEEPT_STRICT_DECODE","strict")`
and a params object with an extra key; assert the error mentions `unknown fields`.

## Self-Verification Checklist

- [ ] `go test ./internal/rpc/ -run 'TestTypedPin|TestDev|TestQueue|TestAttention' -p 2` green
- [ ] `go test ./internal/rpc/ -p 2` green
- [ ] `grep -c 'map\[string\]any' internal/rpc/dev.go internal/rpc/queue.go` == 0; `attention.go` == 1 (documented `AttentionResolve.Params`)
- [ ] Only the three files + the new pin test file touched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale (include the attention exception line)

## Review Checklist (For Review Agent)

- [ ] All param decodes go through `strictjson.Decode` + `Policy("<seam>")`
- [ ] Response struct tags match old map keys exactly (pin test)
- [ ] `AttentionResolve.Params` exception documented in a code comment and report
- [ ] No exported type changes; no behavior change outside decode/response shape
- [ ] gofmt clean; no debug artifacts; no gate test edited

Output: APPROVED or specific gaps with file:line.

## Notes

- Leaves 02-04 serialized on package `internal/rpc`; do not touch sibling files.
- If a response literal embeds dynamic user keys, leave that literal, comment
  why, and report it for the baseline instead of forcing a struct.
