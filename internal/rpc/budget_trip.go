package rpc

// budget_trip.go — issue #290: the per-goal budget-cap attention trip.
// The OW-C2 budget source (attention.go source 5) reads the live
// per-TASK cost snapshot; #290 adds the per-GOAL cap (employee_goals
// .budget_cap_usd) as the EIGHTH feed source: a goal whose spent total
// (the goal's llm_calls fold) has crossed its persisted cap renders a
// budget_cap AttentionItem.
//
// DEGRADE + IDEMPOTENCY CONTRACT:
//   - The source is nil-safe per seam: a handler built without
//     GoalBudgetCaps or GoalSpend => no budget_cap items, never an
//     error (the same posture as every live kind).
//   - Items are keyed deterministically (att:budget_cap:<goal_id>) so
//     the feed stays idempotent across polls.
//   - The trip arms through the handler's per-goal tripped set (a keyed
//     map, not an emit-once queue): the first poll where spent >= cap
//     crosses the arm and the item renders; while spent stays >= cap
//     the SAME item keeps rendering (id key stable), and when spend
//     falls back under the cap the arm clears so a later re-crossing
//     publishes again. The re-arm paths are the cap raise surfaces:
//     agents.goals.set_budget_cap (this slice) raises the per-goal cap;
//     goal.budget_continue (#292) raises the per-task cap and resumes
//     the budget-stopped goal — either drops spent back under cap and
//     the trip resets by the same rule, no dedicated reset seam needed.
//
// ORDERING: budget_cap runs BEFORE the existing per-task budget source
// so kinds 1-7 keep their append positions (the header of attention.go
// still names them as the numbered sources; this source inserts ahead
// of the per-task budget block inside handleAttentionList).
//
// AGE BASIS (M4): the item used to be stamped `created_at = now` /
// `age_secs = 0` on every poll, which pinned it at the top of the
// newest-first GUI queue. It is now stamped from the SAME episode clock
// the arm/un-arm rule already implies (trippedAt, owned by the caller
// beside tripped) — see budget_age.go for the full contract.

import (
	"fmt"
	"sort"
	"time"
)

// GoalSpendEntry is one goal's spent row (GoalSpend's element).
type GoalSpendEntry struct {
	GoalID   string
	SpentUSD float64
}

// budgetCapAttentionItems is source 8 (issue #290): the per-goal cap
// trip. Two aggregate reads (caps, spend), no per-goal queries. The
// tripped set is OWNED by the caller (the handler field): a goal id
// enters it on the first crossing and leaves it when spend drops back
// under cap, so the publish edge fires exactly once per crossing
// episode while the item itself stays present (and stable) for the
// whole episode.
func budgetCapAttentionItems(caps map[string]float64, spend []GoalSpendEntry, planByGoal map[string]string, goalProject map[string]string, tripped map[string]struct{}, trippedAt map[string]time.Time, now time.Time) []AttentionItem {
	if len(caps) == 0 {
		return nil
	}
	spentByGoal := make(map[string]float64, len(spend))
	for _, e := range spend {
		spentByGoal[e.GoalID] = e.SpentUSD
	}

	// Deterministic order: goal id asc (the pins compare item sets, not
	// map order).
	ids := make([]string, 0, len(caps))
	for gid := range caps {
		ids = append(ids, gid)
	}
	sort.Strings(ids)

	items := []AttentionItem{}
	live := make(map[string]struct{}, len(ids))
	for _, goalID := range ids {
		capUSD := caps[goalID]
		spent := spentByGoal[goalID]
		if capUSD <= 0 || spent < capUSD {
			// Not tripped (cap unset, or spend back under the cap
			// after a raise): a stale armed key is cleared here so a
			// later re-crossing re-publishes — and the episode clock
			// closes with it, so that re-crossing reports a fresh age
			// instead of the old remainder.
			delete(tripped, goalID)
			delete(trippedAt, goalID)
			continue
		}
		if _, already := tripped[goalID]; !already {
			// The crossing edge: arm the goal (first publish of the
			// episode). Later polls of the same episode keep the arm.
			tripped[goalID] = struct{}{}
		}
		live[goalID] = struct{}{}
		items = append(items, budgetCapItem(goalID, capUSD, spent, planByGoal, goalProject, tripStamp(trippedAt, goalID, now), now))
	}
	// A capped goal that left the map entirely (cap cleared) must not keep
	// its clock alive either.
	pruneTripStamps(trippedAt, live)
	if len(items) == 0 {
		return nil
	}
	return items
}

// budgetCapItem renders one budget_cap AttentionItem for a tripped goal.
// trippedAt is the episode's first-observation instant (see budget_age.go):
// the ask ages from the crossing instead of restarting at 0 per poll.
func budgetCapItem(goalID string, capUSD, spent float64, planByGoal, goalProject map[string]string, trippedAt, now time.Time) AttentionItem {
	proj := goalProject[goalID]
	planID := planByGoal[goalID]
	return AttentionItem{
		ID:        attentionID(AttentionKindBudgetCap, goalID),
		Kind:      AttentionKindBudgetCap,
		ProjectID: proj,
		GoalID:    goalID,
		PlanID:    planID,
		TaskID:    "",
		StepID:    "",
		Question:  fmt.Sprintf("Goal %s has spent $%.2f of its $%.2f budget cap — continue, raise the cap, or stop?", goalID, spent, capUSD),
		Why: fmt.Sprintf("The goal's recorded spend ($%.2f, its llm_calls rollup) crossed the budget cap set on it ($%.2f). Continuing raises the per-task cap and resumes the goal (goal.budget_continue); setting a new cap through agents.goals.set_budget_cap re-arms this ask after the raise.",
			spent, capUSD),
		Options: []AttentionOption{
			{
				Key:       "A",
				Label:     "continue (raise the per-task cap)",
				Rationale: "raises the per-task cost cap (2x current) and resumes the goal through goal.budget_continue",
				Resolve: &AttentionResolve{
					RPC: "goal.budget_continue",
					Params: map[string]any{
						"goal_id":     goalID,
						"task_id":     "",
						"new_cap_usd": capUSD * 2,
						"reason":      "operator continue from the overwatch budget-cap trip",
					},
				},
			},
			{
				Key:       "B",
				Label:     "raise the goal budget cap",
				Rationale: "sets a new per-goal cap through agents.goals.set_budget_cap; the trip re-arms and stays quiet until the new cap is crossed",
				Resolve: &AttentionResolve{
					RPC: "agents.goals.set_budget_cap",
					Params: map[string]any{
						"id":             goalID,
						"budget_cap_usd": capUSD * 2,
					},
				},
			},
			{
				Key:       "C",
				Label:     "stop the goal",
				Rationale: "pauses the goal through goal.pause; spend freezes at the recorded total",
			},
		},
		Recommendation: &AttentionRecommendation{
			Key:       "B",
			Rationale: "raising the per-goal cap keeps the mission running under a bound you choose; the trip re-arms on the new cap",
		},
		Evidence:  []AttentionEvidence{{Kind: "journal", Ref: goalID}},
		CreatedAt: formatAttentionTime(trippedAt),
		AgeSecs:   ageSecsAt(trippedAt, now),
		// Item-level resolve: the raise (option B's shape) — the same
		// posture the per-task budget item carries (resolve = the
		// recommended action).
		Resolve: &AttentionResolve{
			RPC: "agents.goals.set_budget_cap",
			Params: map[string]any{
				"id":             goalID,
				"budget_cap_usd": capUSD * 2,
			},
		},
	}
}
