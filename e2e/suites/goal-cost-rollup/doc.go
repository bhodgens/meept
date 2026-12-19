// Package goal_cost_rollup is the mission-control-foundation integration
// scenario for master.md Integration Test Plan item 3: cost recorded
// against a task under a goal must survive a daemon restart and still be
// visible in the goal.graph rollup block (C2 fold, C3 shape).
//
// The scenario boots the harness scratch daemon, seeds the join inputs
// through the same surfaces the mission-goals gate suite uses
// (agents.goals.create RPC for the goal, direct SQL into the sandbox
// plans.db / tasks.db / metrics.db for plan/task/steps/llm_calls/verdicts),
// pauses the goal, restarts the daemon against the SAME state dir (the
// state-restart suite's stop + fresh-boot idiom), and asserts the
// restarted process answers goal.graph with the seeded ground truth —
// proving R1 durability (llm_calls cost/task/goal columns) and the C3
// goal.pause persistence end-to-end, never from pre-restart memory.
package goal_cost_rollup
