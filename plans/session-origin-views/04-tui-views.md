# TUI Session Views: Origin Filter + Group Modes + Bucket Cap - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks. Parity rule with the
> GUI (leaf 05): the C4 semantics are the contract — bucket names, filter
> cycle, cap behavior must match. Do NOT commit. Explore with
> search_files/terminal cat; write once and stop. Golden test may need a
> regen pass (`UPDATE_GOLDEN=1` or the repo's golden-update mechanism —
> check golden_views_test.go).

## Meta

- **Parent:** ../master.md
- **Scope:** Sessions tab: origin filter toggle, employee/agent group modes, 20-per-bucket cap + show-more, status-line readout.
- **Dependencies:** 01 (row fields), 03 (RPC filter)
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 120 | thinking full | gate exception: golden regen 2 runs (~2m)
- **Concurrency Group:** C

## Goal

Default sessions tab shows human-origin sessions in the existing project
tree; `o` cycles origin filters, `g` cycles group mode (project → employee →
agent); each bucket renders at most 20 sessions with a show-more row.

## Context

- `internal/tui/models/sessions.go` - SessionsModel: fetchSessions :201-212, updateSessionsTable :457-499, keys :330-415, sortSessions :1035-1070
- `internal/tui/models/sessions_tree.go` - bucketFor :13-27, buildSessionTreeRows :39-100, setBucketCollapsed :154-168
- `internal/tui/types/*.go:232-264` - Session mirror (add Origin, Agents)
- `internal/tui/rpc.go:622` - ListSessions nil params (add filter param)
- `internal/tui/config.go:105,173` - keymaps (register new keys there for config override)
- All UI text lowercase (root AGENTS.md).

## Verified Anchors

As Context above (survey 2026-12-07).

## Interface Contracts (From Parent)

### What This Leaf Exposes

TUI behavior per C4 (documented in the golden + sessions_test.go additions
the leaf ships). Consumes:

- C2: `session.list {"origin_any":[...]}` via an extended `RPCClient.ListSessions(originAny []string)` (nil = all)
- C3: row keys `origin`, `agents`
- C4: filter cycle `ALL → human → voice → employee → agent → other`; human = ["tui","cli","gui"], other = everything else; group cycle `project → employee → agent`; cap 20/bucket, show-more extends by 20 (or doubles k); bucket names: employee_id or "unassigned"; agent ids or "unassigned"; sessions repeat across agent buckets.

### What This Leaf Consumes

- Above.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | types + rpc param | Modify: tui types, `internal/tui/rpc.go` | `go build ./internal/tui/...` | fields missing | rows carry origin/agents; filter sent | Given a filtered fetch; Then RPC sends origin_any |
| T2 | model state: filter mode, group mode, showMore map, fetch-on-change | Modify: `internal/tui/models/sessions.go` (+ `app.go` Update wiring, `config.go` keymaps `o`/`g`) | `go test -p 2 ./internal/tui/... -count=1` | keys inert | modes cycle, header shows current | Given sessions tab; When o pressed; Then next origin filter + refetch |
| T3 | tree: origin-aware bucketFor modes + cap + show-more row | Modify: `internal/tui/models/sessions_tree.go` | same + golden regen | flat/unlimited | 3 group modes render, 20-cap, show-more row | Given 25 sessions in bucket; Then 20 + `show more (5)`, right/enter expands |
| T4 | tests + golden | Modify: `sessions_test.go`, `sessions_tree_test.go`; regen `testdata/golden/sessions_view.txt` | `go test -p 2 ./internal/tui/models/ -count=1` | coverage gaps | new cases green | Given voice-only db; When default; Then empty project buckets but o→ALL shows them |

## Self-Verification Checklist

- [ ] Default mode shows human-origin only; status line states filter + group mode (lowercase)
- [ ] Existing keys (n/r/d/D/t/f/Enter/Left/Right) unchanged
- [ ] tableutil sizing still applied both axes
- [ ] No deadcode (every new func called)

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify + output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] C4 semantics exact; parity note for GUI written if any deviation
- [ ] Golden diff reviewed by eye (no corruption)

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master. If `o`/`g` collide with existing bindings, pick
free keys and record the choice as an errata row in your report — do not
silently change documented defaults.
