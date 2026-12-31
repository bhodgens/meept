# RPC Seam: kanban + skills - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing
> source; explore with search_files / terminal cat. After writing a file, do NOT
> read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Convert `internal/rpc/kanban.go` (15 `map[string]any` sites, one
  central `decodeParams` helper) and `internal/rpc/skills.go` (12 map sites, 6
  inline param decodes) to strictjson decode + typed DTO/response structs.
- **Dependencies:** 02-rpc-epistemic-reasoning (same package serial: rpc chain)
- **Estimated Context:** 85K
- **Budget:** wall [30m] | tool calls [110] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C2

## Goal

Seams `rpc.kanban` and `rpc.skills`. In `kanban.go`, `decodeParams` at `:251`
wraps `json.Unmarshal` for every handler — route it through
`strictjson.Decode(params, dst, strictjson.Policy("rpc.kanban"))` so one edit
covers all kanban param decodes, then convert the DTO helpers
(`kanbanOK`, `boardDTO`, `columnDTO`, `cardDTO`, `cardEventDTO`, `cardDTOs`) and
their call sites to typed structs. In `skills.go`, convert the 6 inline decodes
and the response maps.

## Context

- Handler signature unchanged (`internal/rpc/server.go:84`).
- kanban includes a custom flexible-int unmarshaler `kanbanFlexInt`
  (`kanban.go:99`) — keep it; strictjson.Strict calls `DisallowUnknownFields`
  which does not affect custom unmarshalers.
- `decodeParams` is called with `json.RawMessage` from RPC handlers;
  `kanbanParamsErr` (`:243`) is the error mapper — return
  `&strictjson.UnknownFieldsError` through it unchanged (it is an
  `errcls.RegisterParameterSentinels` parameter error, `:78`).
- skills handlers are closures in `RegisterSkillsHandlers` (`skills.go:17`);
  decode sites at `:49, :83, :125, :158, :182, :226`.

## Verified Anchors

- `internal/rpc/kanban.go:251-257` - `func decodeParams(params json.RawMessage, dst any) error` - single choke point for param decode.
- `internal/rpc/kanban.go:241` - `func kanbanOK() map[string]any` - becomes a typed `kanbanOKResult` (key `ok`).
- `internal/rpc/kanban.go:267, :271, :278, :299, :307` - `boardDTO`, `columnDTO`, `cardDTO`, `cardEventDTO`, `cardDTOs` - DTO helpers to type.
- `internal/rpc/kanban.go:78` - `errcls.RegisterParameterSentinels(ErrKanbanInvalidParams)`.
- `internal/rpc/skills.go:25-27, :38, :62, :106, :143` - skills response map literals.
- `internal/rpc/skills.go:49, :83, :125, :158, :182, :226` - inline `json.Unmarshal(params, &p)` sites.
- `internal/strictjson/strictjson.go` - C1 helper.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/rpc/kanban.go (new, unexported)
type kanbanOKResult struct{ OK bool `json:"ok"` }
type kanbanBoardDTO struct { ID string `json:"id"`; Name string `json:"name"` }
// column/card/event DTO structs with the exact keys of :271-322
// internal/rpc/skills.go (new, unexported)
// response structs per map literal, keys unchanged
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Policy`; seam ids `rpc.kanban`, `rpc.skills`.
- [B1-2 seam map] - this leaf owns only `internal/rpc/kanban.go` and
  `internal/rpc/skills.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin kanban DTO wire keys | Create: `internal/rpc/kanban_typed_pin_test.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Kanban' -p 2` | n/a (pin green against current payloads) | PASS before/after | Given board/column/card/event DTOs marshalled; When compared; Then key sets match the pin (`id`,`name`, ... exactly as today) |
| T2 | Route decodeParams through strictjson | Modify: `internal/rpc/kanban.go:251-257` | `go test ./internal/rpc/ -run 'TestTypedPin_Kanban\|TestKanban' -p 2` + a new strict test `TestKanban_UnknownKeyStrict` | new strict test fails before T2 | strict test passes; existing kanban tests unchanged | Given `MEEPT_STRICT_DECODE=strict` and an unknown key in a kanban params object; When `decodeParams` runs; Then error is `*strictjson.UnknownFieldsError` mapped by `kanbanParamsErr`; Given default env; Then ignored (Warn) |
| T3 | Type kanban DTOs + response sites | Modify: `internal/rpc/kanban.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Kanban\|TestKanban' -p 2` | n/a | PASS; `grep -c 'map\[string\]any' internal/rpc/kanban.go` == 0 | Given `handleBoardList`; When called; Then response marshals to `{"boards":[...]}` etc. identical to before |
| T4 | Type skills decodes + responses | Modify: `internal/rpc/skills.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Skills\|TestSkills' -p 2` | new skills pin written RED first | PASS; `grep -c 'map\[string\]any' internal/rpc/skills.go` == 0 | Given a skills list call; When marshalled; Then keys match the pin from `:25-38` |

Before task work: `grep -n 'map\[string\]any\|json.Unmarshal' internal/rpc/kanban.go internal/rpc/skills.go`
and list every site; the report must account for each (converted or documented
exception).

## Self-Verification Checklist

- [ ] `go test ./internal/rpc/ -run 'TestTypedPin|TestKanban|TestSkills' -p 2` green
- [ ] `go test ./internal/rpc/ -p 2` green
- [ ] `grep -c 'map\[string\]any' internal/rpc/kanban.go internal/rpc/skills.go` == 0 each
- [ ] Only `internal/rpc/kanban.go`, `internal/rpc/skills.go`, and the new pin test file touched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] `decodeParams` is the single kanban decode path; every handler benefits (grep callers)
- [ ] DTO struct tags reproduce every key of the old map literals (pin test)
- [ ] `kanbanFlexInt` behavior untouched; kanban tests unchanged and green
- [ ] skills response keys unchanged; strict/tolerant behavior matches `Policy`
- [ ] `map[string]any` count 0 in both files; no debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file:line.

## Notes

- `cardDTOs` returning `[]map[string]any` becomes `[]kanbanCardDTO`; check
  consumers inside `internal/rpc/kanban.go` only (do not change exported types).
- If `kanbanParamsErr` must recognize `UnknownFieldsError`, do it by
  `errors.As`; do not string-match.
