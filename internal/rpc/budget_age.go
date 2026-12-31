package rpc

// budget_age.go — the budget asks' AGE BASIS (M4).
//
// THE DEFECT: both budget kinds (per-task `budget`, source 5, and per-goal
// `budget_cap`, source 8) used to stamp every poll with
//
//	CreatedAt: formatAttentionTime(time.Now().UTC()), AgeSecs: 0
//
// so a budget ask was re-born at age 0 on every poll. The GUI queue is
// newest-first (age_secs drives the order — the live snapshot says so for
// feed items), therefore a budget ask sat at the top of the queue FOREVER and
// starved every other ask behind it. The item's id was stable, so it never
// looked like a duplicate; only its age lied.
//
// THE FIX — TRIP EPISODE CLOCK. Each budget ask's age is now derived from the
// instant the handler FIRST OBSERVED that trip, kept per subject id in
// taskTripAt / budgetCapTripAt:
//
//   - first poll that sees the task over cap (or the goal over its cap) stamps
//     the id with that poll's clock reading;
//   - every later poll of the same episode re-reads the SAME stamp, so
//     created_at is byte-identical across polls and age_secs grows honestly;
//   - when the trip clears (spend back under the cap, cap raised, task gone
//     from the snapshot) the stamp is dropped, so a later re-crossing opens a
//     new episode with a fresh age. This mirrors the #290 arm/un-arm rule the
//     budget_cap publication edge already uses — one age basis, one episode.
//
// WHAT THE DAEMON CANNOT KNOW (documented, per the leaf): the true crossing
// instant. llm.Budget keeps the per-task cost total only (taskCosts map, no
// per-record timestamps, and perTaskCostLimit is rewritable at runtime through
// SetTaskCostCap), so there is no historical "when did this cross" value to
// read. The first-observation stamp is the honest stand-in: it is stable for
// the whole episode and never resets with the poll. It shares the source's own
// non-durability — a daemon restart re-observes and re-stamps, exactly like
// the in-memory cost snapshot the ask is derived from (stated in the why text).

import (
	"fmt"
	"sort"
	"time"
)

// nowClk reads the handler clock (UTC). The handler's zero value reads
// time.Now; tests install a fixed clock through nowFn.
func (h *AttentionHandler) nowClk() time.Time {
	if h.nowFn != nil {
		return h.nowFn().UTC()
	}
	return time.Now().UTC()
}

// tripStamp returns the episode clock for subjectID, opening the episode at
// [now] when this is the first poll to observe it. The caller holds
// budgetTripMu.
func tripStamp(clock map[string]time.Time, subjectID string, now time.Time) time.Time {
	if at, seen := clock[subjectID]; seen {
		return at
	}
	clock[subjectID] = now
	return now
}

// pruneTripStamps drops clock entries whose subject is not in [live], so the
// maps only ever hold the episodes that are actually open (a cleared trip
// re-arms with a fresh age on its next crossing). The caller holds
// budgetTripMu.
func pruneTripStamps(clock map[string]time.Time, live map[string]struct{}) {
	for id := range clock {
		if _, ok := live[id]; !ok {
			delete(clock, id)
		}
	}
}

// budgetAttentionItems is source 5: the per-task cost trip. One item per
// (goal, task) whose live cost crossed the configured per-task USD cap.
//
// Determinism: goals in the OW-C1 join order, tasks sorted by id (the old
// body iterated the cost map, so item order was map-random — with a stable
// age basis the order has to be stable too, or two polls of one episode
// shuffle each other).
//
// taskCosts is NON-DURABLE in-memory state (llm.Budget): a task that drops out
// of the snapshot or under the cap prunes its stamp here, which is also what
// re-arms the age for a later crossing.
func (h *AttentionHandler) budgetAttentionItems(
	costs map[string]float64,
	perTaskCap float64,
	goalOrder []string,
	taskGoal, goalProject, planByGoal map[string]string,
	now time.Time,
) []AttentionItem {
	if perTaskCap <= 0 {
		// No cap configured (or the cap was cleared at runtime): nothing can
		// be over it, so every open episode closes.
		clear(h.taskTripAt)
		return nil
	}

	overCap := make(map[string]struct{}, len(costs))
	for taskID, cost := range costs {
		if cost >= perTaskCap {
			overCap[taskID] = struct{}{}
		}
	}
	if len(overCap) == 0 {
		clear(h.taskTripAt)
		return nil
	}

	taskIDs := make([]string, 0, len(overCap))
	for id := range overCap {
		taskIDs = append(taskIDs, id)
	}
	sort.Strings(taskIDs)

	items := []AttentionItem{}
	live := make(map[string]struct{}, len(taskIDs))
	for _, goalID := range goalOrder {
		for _, taskID := range taskIDs {
			if taskGoal[taskID] != goalID {
				continue
			}
			live[taskID] = struct{}{}
			items = append(items, budgetAttentionItem(
				taskID, goalID, costs[taskID], perTaskCap,
				goalProject[goalID], planByGoal[goalID],
				tripStamp(h.taskTripAt, taskID, now), now,
			))
		}
	}
	// A task in the snapshot but attributed to no goal in this scope never
	// emits; its stamp must not linger either (the scoped call would
	// otherwise keep another project's clock alive).
	pruneTripStamps(h.taskTripAt, live)
	if len(items) == 0 {
		return nil
	}
	return items
}

// budgetAttentionItem renders one per-task budget ask. trippedAt is the
// episode's first-observation instant; created_at/age_secs are derived from it
// so the ask ages instead of resetting (see the file header).
func budgetAttentionItem(
	taskID, goalID string,
	cost, perTaskCap float64,
	projectID, planID string,
	trippedAt, now time.Time,
) AttentionItem {
	return AttentionItem{
		ID:        attentionID(AttentionKindBudget, taskID),
		Kind:      AttentionKindBudget,
		ProjectID: projectID,
		GoalID:    goalID,
		PlanID:    planID,
		TaskID:    taskID,
		Question:  fmt.Sprintf("Task %s is over its cost cap — keep it running?", taskID),
		Why:       fmt.Sprintf("Live in-memory budget snapshot: $%.4f spent vs the $%.4f per-task cap. The snapshot is advisory — it resets on daemon restart and evicts idle tasks — so treat it as pressure, not a ledger. Continuing only clears the ask by raising the cap (out of scope here).", cost, perTaskCap),
		Options: []AttentionOption{
			// #288 pro/con fold-in: one-line rationale per option, derived
			// from the live snapshot the why text already names (continue
			// keeps spending up to the cap; stop freezes it). Additive
			// omitempty keys — older clients never see them change.
			//
			// Issue #292: option A carries its own resolve —
			// goal.budget_continue IS a registered RPC, so the continue
			// button dispatches the cap-raise (2x the current cap, past the
			// spent amount) and resumes the budget-stopped goal.
			{
				Key:       "A",
				Label:     "continue",
				Rationale: "keeps the task running; future calls stay allowed until the (unchanged) cap stops it again",
				Resolve: &AttentionResolve{
					RPC: "goal.budget_continue",
					Params: map[string]any{
						"goal_id":     goalID,
						"task_id":     taskID,
						"new_cap_usd": perTaskCap * 2,
						"reason":      "operator continue from the overwatch attention feed",
					},
				},
			},
			{
				Key:       "B",
				Label:     "stop task",
				Rationale: "cancels the task now; spend freezes at the amount already recorded",
			},
		},
		Recommendation: &AttentionRecommendation{Key: "B", Rationale: "the task already crossed its configured cost cap"},
		// Evidence: the ask has no persisted record id (in-memory source);
		// the task ledger scope is the ref.
		Evidence:  []AttentionEvidence{{Kind: "journal", Ref: taskID}},
		CreatedAt: formatAttentionTime(trippedAt),
		AgeSecs:   ageSecsAt(trippedAt, now),
		Resolve:   &AttentionResolve{RPC: "task.cancel", Params: map[string]any{"task_id": taskID}},
	}
}

// ageSecsAt is attentionAgeSecs against an explicit poll clock: the same
// clamp (zero time / future stamps => 0) and the same truncation to whole
// seconds, so a stamped item measures exactly like a stored-time item.
func ageSecsAt(t time.Time, now time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	age := int64(now.UTC().Sub(t.UTC()).Seconds())
	if age < 0 {
		return 0
	}
	return age
}
