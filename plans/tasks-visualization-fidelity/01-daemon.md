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

### T4: per-step tool-call ledger + route (IC1 + IC1 amendment)

1. Capture: in internal/agent/executor.go extend the `tool.execution.complete`
   payload publish (publishToolComplete) with `args_summary` (bounded, reuse
   the existing summarizeArgs helper), `result_size`, `error`, `duration_ms`
   (measure elapsed around the tool invocation in Execute), `timestamp`.
2. Collect: extend the daemon AgentJobProcessor's per-conversation collector
   (internal/daemon/components_surfaces.go toolEvidenceCollector) to keep an
   ordered list of call records per conversation and drain it in Process into
   result["tool_calls"] (bounded: cap list length, truncate args_summary).
3. Persist: TaskStep gains `ToolCalls []StepToolCall json:"tool_calls,omitempty"`
   (StepToolCall per master IC1 fields); add additive `task_steps.tool_calls`
   JSON column via the ColumnSteps migration pattern (internal/task/migrations.go
   — note the existing step-count comments and keep fresh-DB CREATE in step.go
   in sync); add StepStore.SetToolCalls and call it from
   TacticalScheduler.OnJobCompleted (internal/agent/tactical.go) when the job
   result carries tool_calls.
4. Route: new handler `GET /api/v1/tasks/steps/{step_id}/tool-calls` beside
   handleProjectRebind in api_handlers.go; register in server.go beside the
   tasks routes. Resolve step by id (StepStore.GetByID; unknown -> 404).
   Response per master; primary source = step.ToolCalls; fallback when empty
   and step.ConversationID resolves to a session: query the session messages
   store tool calls (same data GET /api/v1/sessions/{id}/messages
   include_tool_calls reads). Always return calls as [] not null; source
   "step-conversation"; conversation_id = step.ConversationID.
5. Auth: behind the same middleware chain as sibling task/project routes
   (the mux registration is the auth boundary — verify with a sibling test).
6. Tests: happy path returns calls from a seeded step; unknown step_id -> 404;
   step without conversation and no calls -> empty calls with source
   "step-conversation"; executor event carries the new fields; processor
   drains into result; OnJobCompleted persists tool_calls roundtrip.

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
