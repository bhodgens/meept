# 01-daemon: wire fields + tool-calls route

> Parent: plans/tasks-visualization-fidelity/master.md. Do NOT commit — the
> orchestrator commits after review. Wall 25m, tool calls 60-100, thinking full.
> Named gate exception: `go test -count=1 ./internal/comm/http` takes ~100s.

## Scope

Server side of IC1 (step tool-call attribution), IC2 (plan join), IC3
(step started_at). Files: internal/comm/http/api_handlers.go (+route),
internal/comm/http/server.go (+route registration), internal/task/ (steps
payload + started_at transition), internal/rpc/ or internal/services/
(task.list_extended plan fields — follow where task.list_extended is
served today, grep first), test files per package.

## Tasks

### T1: expose step conversation_id + phase in task.steps payload (IC1, IC2)

1. Grep where task.steps rows are serialized for the wire (the handler
   behind `GET /api/v1/tasks/{id}/steps` / RPC task.steps).
2. Add `conversation_id` and `phase` to the wire shape (additive JSON
   fields; empty string stays empty for legacy rows — no migration).
3. Test: steps payload carries both fields for a step with known values.

### T2: started_at transition (IC3)

1. Find the step state transition to running (internal/task/ or
   internal/services/ task execution).
2. Set `StartedAt` (RFC3339 nullable, like completed_at) in the same
   write. Column exists? `grep started_at internal/task/step.go` — if the
   schema lacks it, add an additive column + migration following the
   file's existing migration pattern.
3. Test: transition sets started_at; pending steps leave it null.

### T3: task.list_extended plan fields (IC2)

1. Grep the task.list_extended serving path.
2. For each task row, resolve plan via goal_id (plan.goal_id) and add
   `plan_id` + `plan_name` (empty when unresolvable). One lookup per
   response, not per row (batch).
3. Test: rows carry plan_id/plan_name; unbound tasks carry empty.

### T4: tool-calls route (IC1)

1. New handler `GET /api/v1/tasks/steps/{step_id}/tool-calls` beside
   handleProjectRebind in api_handlers.go; register in server.go.
2. Resolve the step -> its conversation_id -> query the messages store
   for that conversation's tool-call rows (the same store/reader
   `GET /api/v1/sessions/{id}/messages` uses with include_tool_calls).
3. Response per master IC1: calls[] with
   tool/args_summary/result_size/duration_ms/error/timestamp. duration_ms:
   derive from adjacent message timestamps when available, else null.
   error: non-empty result prefix heuristic or message error flag —
   follow how the messages reader classifies errors; document in a comment.
4. Auth: behind the same middleware chain as sibling project routes.
5. Tests: happy path returns calls for a step conversation; unknown
   step_id -> 404; step without conversation -> empty calls with
   source "step-conversation".

### T5: docs

If the http route additions touch generated docs (docs-check names
http-routes.json): run the regen target (make docs-generate) and include
the regenerated files.

## Interface Contract compliance

- IC1/IC2/IC3 field names EXACTLY as the master defines — the GUI leaf
  (02-gui) codes against these names without reading your code.

## Self-verification checklist

- [ ] gofmt -l clean on touched files
- [ ] go vet ./internal/comm/http ./internal/task (and your touched packages)
- [ ] go test -count=1 on touched packages green
- [ ] new route registered + authed like siblings
- [ ] additive JSON only (no renamed/removed fields)
- [ ] make docs-check green

## Review checklist (orchestrator)

- Contracts IC1-IC3 field names match master verbatim
- No new storage (transcript query reuses the messages store)
- started_at set in the running transition, not elsewhere
- Route auth chain matches sibling project routes
