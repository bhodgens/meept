# Campaign 2026-12-18: Final Report

Origin: review of the repo against `meept_agent_review_brief.md` (10 areas),
executed as four plan trees. All trees merged to main. This report closes
scope; issue-level follow-ups live on GitHub (#248-275).

## Merges (chronological, all on main)

| Tree | Merge | Content |
|---|---|---|
| mission-control-foundation | (merged earlier) | projects, goal cost rollups (C2), goal.graph join (C3), goal.reopen + transitions (C4), saved-context verify |
| 20261218-overwatch-tab | bc6a34d34 | Overwatch tab: project.missions + attention.list backends, BoardView/MissionPanes/AttentionPane, composition, verdicts fold-in, option-level resolve |
| 20261218-review-hardening | 79fb5ddea | 5 RED gate suites + 18 units: HI-1 strict completion, HI-2 refuse-boot/degraded status, HI-3 tool timeouts, HI-4 StateBlocked, HI-5 hard claims, HI-6 intake webhook, send_message confirm, AllowedUIDs enforcement, injection quarantine, vllm/llama-server providers, unrated policy, audit retention, CCR tests, transport ctx, contextcheck trial, checkpoint spike, doc-drift sweep |
| 20261219-theme-variants | f6fa24d28 | 9-variant registry + user theme.json5 both clients, /theme command + picker, live swap, Flutter dropdown sync, backgroundTint matte, light sociopath, registry guard |

## Brief areas: verdict at close

1. Mission lifecycle: brief wanted a mission controller. Ruling (closed as
   #249): Goal IS the mission. Shipped: goal-scoped control endpoints,
   graph join, and the Overwatch tab (board -> drill -> panes -> attention
   queue with working approve/reject/reopen/cancel). The suspected gap was
   real and is now the campaign's headline deliverable.
2. Roles/coordination: agent roles already enforced via toolsets/models;
   injection now quarantines at high confidence (security.injection_mode).
3. Durable state: strict completion (agent.completion_strict, default ON),
   evidence-gated CompleteJob, needs_info + unreviewed step states,
   refuse-boot on persistence failure + persistence:"degraded" surfaces;
   checkpoint spike verdict ADOPT-EXISTING (turn journal IS the system;
   3 bugs fixed-path -> issues #257-259).
4. Tool execution/MCP: registry tool timeouts (tools.default_timeout_secs
   + per-tool overrides, MCP-exempt), CCR store now test-covered (#271
   tracks the pre-existing timeout-test hang class found en route).
5. Models/routing: vllm + llama-server first-class (auto-discovery
   included), llm.unrated_policy warn/floor/exclude (revived a silently
   dead quality floor: #265).
6. Independent eval: judge/verdict plumbing existed; Overwatch VERDICTS
   pane now renders real model_review_verdicts rows (fold-in).
7. Budgets/observability: per-goal/task cost rollups + budget-pressure
   attention source (Budget.TaskCostSnapshot); rpc.uid_rejected,
   queue.hardclaim_pinned_waiting, inputs_quarantined metrics added.
8. Reliability/recovery: hard claims (queue.hard_claims), intake webhook
   seam (intake.sources, POST /api/v1/intake/events, event_id dedupe).
9. Security: send_message confirm seed + existing-DB update path; AllowedUIDs
   real accept-stage enforcement (was a dead knob); audit chain bounded
   retention with tamper-preserving checkpoints; #256/#260 track the
   pkg/security two-engine drift class.
10. Go quality: 4 doc-comment stale-list fixes, contextcheck scoped trial
    (make lint-context, 1 real fix, 10 cited API gaps -> #270), registry
    guard test blocks hardcoded variant lists forever.

## Issue ledger dispositions

- Closed as recorded decisions: #248, #249, #250, #269.
- Closed fixed: #253.
- Open follow-ups (revisit conditions on-file): #251 (god-file split —
  prerequisites NOW met, awaiting owner go), #252, #254-268, #271-275.
  Highest priority: #271 (agent timeout-test hang — skip recipe is
  load-bearing in leaf verifies) and #272/#273 (blocked producer +
  kanban arm, paired).

## Known hazards recorded during execution

- Shared-index staging sweeps: retry `git add` re-sweeps sibling hunks
  (3 commits carry provenance NOTEs; content verified intact; no rewrites).
- e2e gate rig class: committed gate tests can be unsatisfiable as
  authored (missing fixture preconditions) — rig-only amendments with
  zero assertion changes are the sanctioned fix (#267 is the same class
  in liveness polling).
- Owner consent gates: children get hardline-blocked on compound shell
  chains and long commands; briefs now carry the tool-first rule.
- Heavy builds/tests concurrent with a child's own sweeps manufacture
  flakes (bitempest) — serialize at merge verify.
- Post-merge verify class (#294): this campaign's post-merge verification
  ran a hand-picked suite subset; the pre-push gate's full affected-suite
  sweep on the same head found 8 red suites. Rule now enforced in tooling:
  run `scripts/post-merge-verify.sh` (the gate's own selector) after every
  tree merge — see docs/workflows/e2e-testing.md "Post-merge verification".

## Remaining owner actions

1. Push: main is ahead of upstream/main (pre-push gate will run the full
   e2e sweep; expect minutes).
2. Cleanup consent: worktrees mcf, omni_fixwork, ovw, rh, theme-variants;
   /private/tmp rh-head-check, rh-baseline-check, rh-b568; /Volumes/tmp
   campaign scratch; /tmp leaf logs.
3. Optional: #251 go signal (god-file split tree) — both its stated
   prerequisites are now satisfied.
