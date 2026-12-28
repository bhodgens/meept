# 02-gui: drawer tasks pane fidelity

> Parent: plans/tasks-visualization-fidelity/master.md. Do NOT commit.
> Wall 25m, tool calls 50-90, thinking full. Named gate exception: targeted
> flutter suites ~120s. DEPENDS ON 01-daemon REVIEWED (IC1-IC3 wire fields
> must exist; code defensively for legacy rows missing them).

## Scope

Update the drawer Tasks tab to render the closed gaps. Files:
ui/flutter_ui/lib/models/task_step_detail.dart (wire fields),
ui/flutter_ui/lib/models/api_models.dart (Task plan fields),
ui/flutter_ui/lib/features/home/widgets/drawer_tasks_tab.dart (render),
ui/flutter_ui/lib/services/sdk_client.dart (tool-calls method),
test/features/home/drawer_tasks_tree_test.dart (+cases). freezed regen if
Task model changes.

## Tasks

### T1: wire fields (IC1-IC3 consumers)

1. TaskStepDetail gains conversation_id, phase, started_at (nullable,
   RFC3339); Task gains plan_id, plan_name (nullable). Mirror 01-daemon's
   exact JSON names. Legacy rows: null-safe decoders (existing pattern).
2. sdk_client gains getStepToolCalls(stepId) ->
   GET /api/v1/tasks/steps/{step_id}/tool-calls (typed response).
3. freezed regen if Task changed.

### T2: tree fidelity (IC2, R2)

1. Plan-group heads render plan_name (fall back to goal_id when empty).
2. Phase sub-groups appear under a plan ONLY when its tasks' steps carry
   >1 distinct phase; phase label as the group head, tasks nested.
3. Test: fixture with 2 phases groups correctly; single-phase renders
   without a phase level.

### T3: live durations (IC3, R3)

1. Step rows render duration = completed_at - started_at for terminal
   steps; now - started_at (ticking, 1s ticker only while the pane is
   visible — reuse the drawer's activation-timer idiom) for running
   steps; '-' for pending.
2. Test: running step with started_at renders a duration; pending
   renders '-'.

### T4: per-step tool-call timeline (IC1, R1/R4)

1. Step detail view gains a TOOL CALLS section: fetch getStepToolCalls
   on step open (bounded, C-3 generation-guarded like the trace fetch),
   render the vertical timeline (tool, args_summary, result_size,
   duration, error-red) matching the mockup's L3.
2. Remove the session-wide 'tool calls' section and its
   'unavailable: no linked session' note (superseded — attribution is
   now per-step). Keep linked_sessions listing (still real data).
3. Empty calls / fetch failure: explicit unavailable line, never blank.
4. Tests: timeline renders from fixture; fetch failure renders the
   unavailable line.

### T5: gap-note sweep

Remove the now-false gap notes: plan_id null comment, phase-unavailable
comment, duration-nullability comment (update to reflect started_at).
Keep the goal-titles gap note (still true).

## Self-verification checklist

- [ ] flutter analyze --no-pub: 0 issues in touched files
- [ ] flutter test test/features/home/drawer_tasks_tree_test.dart + sibling
      drawer suites green
- [ ] dart format clean
- [ ] legacy rows (missing new fields) decode without error
- [ ] no new hex; palette roles only; POL-05 activation idiom preserved

## Review checklist (orchestrator)

- JSON field names match IC1-IC3 verbatim
- Live duration ticker stops when the pane is not visible
- Timeline is per-step (fetched by step_id), session-wide section gone
- Gap notes removed only where the gap actually closed
