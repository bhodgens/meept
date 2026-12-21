package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// RalphLoopConfig holds configuration for the Ralph loop.
type RalphLoopConfig struct {
	Enabled             bool `json:"enabled"`
	MaxIterations       int  `json:"max_iterations"`        // Maximum replan cycles per task
	MaxReplanExtensions int  `json:"max_replan_extensions"` // Hard ceiling on progress-based budget extensions per task (default 2; <=0 treated as 0)
	EvidenceRequired    bool `json:"evidence_required"`     // Require evidence for completion claims
	ChecklistRequired   bool `json:"checklist_required"`    // Require checklist completion
}

// DefaultRalphLoopConfig returns default Ralph loop configuration.
func DefaultRalphLoopConfig() RalphLoopConfig {
	return RalphLoopConfig{
		Enabled:             true,
		MaxIterations:       3,
		MaxReplanExtensions: 2,
		EvidenceRequired:    true,
		ChecklistRequired:   true,
	}
}

// RalphLoop manages self-referential plan execution with automatic replanning.
type RalphLoop struct {
	config       RalphLoopConfig
	orchestrator *Orchestrator
	taskStore    *task.Store
	stepStore    *task.StepStore
	planManager  *plan.PlanManager
	bus          *bus.MessageBus
	logger       slog.Logger

	// Iteration tracking: task_id -> iteration count
	iterations map[string]int
	// progressSeen tracks the highest completed-step count observed for a
	// task across its replan cycle (task_id -> completed steps). The cap
	// decision consults it: a task whose completed-step count GREW since
	// the last attempt is making forward progress, and the hard cap —
	// calibrated for a STALLED task — must not kill it (chain-stability
	// phase-2 run, 2026-09-20: replay-04/08/18/43 all died at the cap
	// mid-progress, e.g. "1/8 steps completed" → "4/7" on replay-04).
	progressSeen map[string]int
	// extensionsGranted counts progress-based budget extensions consumed
	// per task (task_id -> grants). HARD ceiling (F-NEW-10 replan storm):
	// madeForwardProgress used to grant an UNBOUNDED extension every cycle
	// the completed-step count grew -- and each replan adds completed
	// steps, so the storm task extended 144 times. The counter never
	// resets mid-task; at MaxReplanExtensions the cap sticks.
	extensionsGranted map[string]int
	// failedLatched marks tasks that hit failTaskAtCap: a terminal-failed
	// task NEVER replans again, even when replan-created steps complete
	// late and grow taskProgress (the shape that bypassed TaskIsTerminal
	// in the live storm). Reset() clears it for a genuinely new run.
	failedLatched map[string]bool
	mu            sync.Mutex
}

// NewRalphLoop creates a new Ralph loop manager.
func NewRalphLoop(config RalphLoopConfig, orchestrator *Orchestrator, taskStore *task.Store, stepStore *task.StepStore, planManager *plan.PlanManager, bus *bus.MessageBus, logger *slog.Logger) *RalphLoop {
	if logger == nil {
		logger = slog.Default()
	}
	if config.MaxReplanExtensions < 0 {
		config.MaxReplanExtensions = 0
	}
	return &RalphLoop{
		config:            config,
		orchestrator:      orchestrator,
		taskStore:         taskStore,
		stepStore:         stepStore,
		planManager:       planManager,
		bus:               bus,
		logger:            *logger,
		iterations:        make(map[string]int),
		progressSeen:      make(map[string]int),
		extensionsGranted: make(map[string]int),
		failedLatched:     make(map[string]bool),
	}
}

// SetPlanManager sets the plan manager. This is called by the daemon after
// the PlanManager is created (the plan system is initialized after agent
// components in NewComponents, so the value passed to NewRalphLoop is nil).
func (rl *RalphLoop) SetPlanManager(pm *plan.PlanManager) {
	if pm != nil {
		rl.planManager = pm
	}
}

// PlanManager returns the plan manager, if configured.
func (rl *RalphLoop) PlanManager() *plan.PlanManager {
	return rl.planManager
}

// taskProgress counts the task's successfully-terminal steps (its forward
// movement). A store error or absent step store reports 0 — progress
// tracking is best-effort and must never gate the completion check.
func (rl *RalphLoop) taskProgress(taskID string) int {
	if rl.stepStore == nil {
		return 0
	}
	counts, err := rl.stepStore.CountByState(taskID)
	if err != nil {
		return 0
	}
	return counts[task.StepCompleted] + counts[task.StepApproved]
}

// madeForwardProgress reports whether the task's completed-step count has
// grown past the highest count previously observed for it. The FIRST
// observation (prev == 0 with real steps present) does NOT count as
// progress: a task that completed its initial steps before the first
// evidence failure has not yet proven forward movement ACROSS attempts —
// only an increase over a previously-seen nonzero baseline is.
// Callers must NOT hold rl.mu.
func (rl *RalphLoop) madeForwardProgress(taskID string, current int) bool {
	if current <= 0 {
		return false
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	prev := rl.progressSeen[taskID]
	if prev > 0 && current > prev {
		rl.progressSeen[taskID] = current
		return true
	}
	if prev == 0 {
		// First observation: record the baseline, no extension granted.
		rl.progressSeen[taskID] = current
	}
	return false
}

// extensionBudgetLeft reports whether the task may consume one more
// progress-based budget extension. HARD ceiling (F-NEW-10): the grant
// counter never resets mid-task, so total replans stay bounded by
// MaxIterations + MaxReplanExtensions no matter how much the completed-
// step count grows. Callers must NOT hold rl.mu.
func (rl *RalphLoop) extensionBudgetLeft(taskID string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.extensionsGranted[taskID] < rl.config.MaxReplanExtensions
}

// grantExtension consumes one extension from the hard budget and rolls
// the iteration counter back below the cap so ordinary replanning
// continues for one more cycle. Callers must NOT hold rl.mu.
func (rl *RalphLoop) grantExtension(taskID string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.extensionsGranted[taskID]++
	rl.iterations[taskID] = rl.config.MaxIterations - 1
}

// extensionsGrantedCount returns the extensions consumed for a task
// (mutex-guarded read for log fields).
func (rl *RalphLoop) extensionsGrantedCount(taskID string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.extensionsGranted[taskID]
}

// taskFailedLatched reports whether failTaskAtCap has terminalized this
// task as failed. The latch survives replan-created steps completing
// late (the storm shape) and is only cleared by Reset.
func (rl *RalphLoop) taskFailedLatched(taskID string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.failedLatched[taskID]
}

// CheckCompletion verifies if a completed task actually achieved its goal.
// Returns (isComplete bool, evidence []string, needsReplan bool).
func (rl *RalphLoop) CheckCompletion(ctx context.Context, taskID string, result json.RawMessage) (bool, []string, bool) {
	if !rl.config.Enabled {
		return true, nil, false
	}

	// Terminal-failed latch (F-NEW-10): a task that hit failTaskAtCap
	// never replans again, even when late replan-created steps grow the
	// completed-step count. No completion claim, no replan request.
	if rl.taskFailedLatched(taskID) {
		return false, nil, false
	}

	// Get task details
	t, err := rl.taskStore.GetByID(taskID)
	if err != nil {
		rl.logger.Warn("Failed to get task for completion check", "task_id", taskID, "error", err)
		return true, nil, false
	}
	_ = ctx // context not needed for store lookup

	// Issue #293(b) (owner ruling): a task parked at awaiting_approval is
	// waiting on a HUMAN, not on the model — the strict-completion park is
	// its honest terminal outcome. Evaluating evidence here re-read
	// "evidence insufficient", spent the replan budget and failed the task
	// with "could not verify the work after 3 attempts", pushing a failure
	// answer for work whose real state is "approve or reject this". Stand
	// down for parked tasks only: return (not complete, no evidence, no
	// replan) so the orchestrator neither resets nor replans; the C7 turn
	// exemption (turn_watchdog exemptFromReap) already keeps the turn alive
	// and the attention feed's task_approval source surfaces the park.
	if t.State == task.StateAwaitingApproval {
		rl.logger.Info("Ralph loop standing down: task is parked at the approval gate",
			"task_id", taskID,
			"state", t.State.String(),
			"reason", "awaiting_approval park owns the outcome (no replan, no evidence re-run)",
		)
		return false, nil, false
	}

	// Track iteration count
	rl.mu.Lock()
	iteration := rl.iterations[taskID]
	rl.mu.Unlock()

	// Parse result to extract completion evidence BEFORE the cap check
	// (F5, e2e run 3/8): the cap branch used to return first, so the last
	// granted attempt's evidence was never evaluated and a task that
	// finally succeeded on attempt MaxIterations+1 was terminalized
	// StateFailed with the reason "without sufficient evidence" — a claim
	// the code had not checked.
	var resultData struct {
		Success  bool     `json:"success,omitempty"`
		Result   string   `json:"result,omitempty"`
		Evidence []string `json:"evidence,omitempty"`
		// ToolEvidence is the independently observed proof the tools
		// emitted, projected by the daemon under the SEPARATE key
		// "tool_evidence" (internal/daemon/components.go). The "evidence"
		// key above is the daemon's own job-completion stamp, whose text is
		// the model's own narration — the very claim under review. The cap
		// gate must prefer ToolEvidence; reading only Evidence made
		// hasIndependentRalphEvidence unconditionally false for daemon step
		// jobs, so a capped task failed even when the final attempt carried
		// real tool-issued proof.
		ToolEvidence []models.Evidence `json:"tool_evidence,omitempty"`
	}
	if err := json.Unmarshal(result, &resultData); err != nil {
		rl.logger.Warn("Failed to parse task result", "task_id", taskID, "error", err)
		if iteration >= rl.config.MaxIterations {
			// Cap reached and the final attempt's result cannot be
			// parsed: nothing verifies the work, so the task fails.
			rl.logger.Warn("Max Ralph loop iterations reached with an unparseable final result, failing task",
				"task_id", taskID, "iterations", iteration)
			rl.failTaskAtCap(taskID, capFailureUserCopy(rl.config.MaxIterations))
			return false, nil, false
		}
		return false, nil, true // Needs replan due to parse failure
	}

	// Evaluate this attempt's evidence and checklists exactly once, so the
	// cap decision below judges the attempt it is about to kill.
	//
	// Tool-issued proof OUTRANKS the narration gate (wave-3 regression review
	// of 9af23f86). "evidence" is the daemon's synthetic job-completion stamp,
	// whose text is the MODEL'S narration; "tool_evidence" is the proof a tool
	// actually produced. The previous order tested the narration first and
	// short-circuited with &&, so a real tool record was never consulted once
	// the narration failed validateEvidence: "done. task finished
	// successfully." or "the requested artifact is now present" alongside a
	// recorded file-exists proof still terminalized the task StateFailed at
	// the cap. Only the narration heuristic is skipped — the checklist gate
	// below still applies.
	toolEvidenceObserved := hasMeaningfulEvidence(resultData.ToolEvidence)
	evidenceSufficient := true
	if !toolEvidenceObserved && rl.config.EvidenceRequired && len(resultData.Evidence) == 0 {
		rl.logger.Info("Task completed without evidence",
			"task_id", taskID, "description", t.Description)
		evidenceSufficient = false
	}
	if evidenceSufficient && !toolEvidenceObserved && !rl.validateEvidence(t.Description, resultData.Evidence) {
		rl.logger.Info("Evidence insufficient",
			"task_id", taskID, "evidence_count", len(resultData.Evidence))
		evidenceSufficient = false
	}
	if evidenceSufficient && rl.config.ChecklistRequired {
		allComplete, total, completed, incomplete := rl.validateChecklists(taskID)
		if !allComplete && total > 0 {
			rl.logger.Info("Checklist incomplete",
				"task_id", taskID, "completed", completed, "total", total,
				"incomplete_count", len(incomplete))
			evidenceSufficient = false
		}
	}

	// Progress accounting happens BEFORE the cap check so the cap decision
	// judges the progress this attempt has produced (chain-stability
	// phase-2, 2026-09-20).
	progressed := rl.madeForwardProgress(taskID, rl.taskProgress(taskID))

	if iteration >= rl.config.MaxIterations {
		if evidenceSufficient && hasIndependentCapEvidence(resultData.ToolEvidence, resultData.Evidence) {
			// The final granted attempt DID produce independently
			// observed, verifiable evidence: report completion instead of
			// discarding the result (F5).
			rl.logger.Info("Max Ralph loop iterations reached but the final attempt produced sufficient evidence; completing",
				"task_id", taskID, "iterations", iteration)
			return true, resultData.Evidence, false
		}
		// Progress-aware cap (chain-stability phase-2, 2026-09-20): the
		// hard cap is calibrated for a STALLED task — one whose replans
		// produce no forward movement. A task whose completed-step count
		// GREW across attempts (replay-04: "1/8 steps completed" → "4/7"
		// before the cap hit) is executing, just slowly; killing it
		// discards real progress and surfaces a chain failure to the
		// user. Grant one extension cycle per observed progress increase
		// instead: the counter rolls back below the cap so ordinary
		// replanning continues, and the NEXT attempt with no further
		// progress still fails at the cap.
		if progressed && rl.extensionBudgetLeft(taskID) {
			completed := rl.taskProgress(taskID)
			rl.grantExtension(taskID)
			rl.logger.Info("Max Ralph loop iterations reached but the task is making forward progress; extending the replan budget",
				"task_id", taskID,
				"iterations", iteration,
				"completed_steps", completed,
				"extensions_granted", rl.extensionsGrantedCount(taskID),
			)
			return false, resultData.Evidence, true
		}
		// Cap reached (e2e run 3/8, 2026-09-11): the previous contract
		// returned (true, nil, false) — "complete" — so the orchestrator
		// reset the counter via TaskOutcome and the NEXT evidence failure
		// replanned from iteration 1 again (MiKsNh daemon.log: 3→1→2→1).
		// At the cap the task must terminalize as FAILED instead; the
		// orchestrator's TaskOutcome-gated Reset then never fires and the
		// counter stays armed.
		rl.logger.Warn("Max Ralph loop iterations reached, failing task",
			"task_id", taskID, "iterations", iteration)
		rl.failTaskAtCap(taskID, capFailureUserCopy(rl.config.MaxIterations))
		return false, nil, false
	}

	if !evidenceSufficient {
		return false, resultData.Evidence, true
	}

	return true, resultData.Evidence, false
}

// validateEvidence checks if evidence supports the task completion claim.
func (rl *RalphLoop) validateEvidence(taskDescription string, evidence []string) bool {
	// Simple heuristic: at least one evidence item should mention key terms from the task
	// In production, this would use LLM-based validation
	if len(evidence) == 0 {
		return false
	}

	// Extract key terms from task description (simple word extraction)
	keyTerms := extractKeyTerms(taskDescription)
	if len(keyTerms) == 0 {
		return len(evidence) > 0 // Accept any evidence if no key terms extracted
	}

	// Check if any evidence mentions at least one key term
	for _, ev := range evidence {
		matches := 0
		for _, term := range keyTerms {
			if strings.Contains(strings.ToLower(ev), strings.ToLower(term)) {
				matches++
			}
		}
		if matches > 0 {
			return true
		}
	}

	return false
}

// hasIndependentCapEvidence reports whether the FINAL attempt at the replan cap
// carries independently observed proof. It prefers the tool-issued evidence
// (ToolEvidence, decoded from the daemon's sibling "tool_evidence" key) because
// that is the only per-entry proof a tool actually produced — every entry has a
// non-zero Type/Subject/Value (hasMeaningfulEvidence). The string slice
// (Evidence) is the daemon's synthetic job-completion stamp for step jobs, so
// on its own it can never clear the cap; the string heuristic remains only as a
// fallback for non-daemon producers that put real proof in that array.
func hasIndependentCapEvidence(toolEvidence []models.Evidence, evidence []string) bool {
	if hasMeaningfulEvidence(toolEvidence) {
		return true
	}
	return hasIndependentRalphEvidence(evidence)
}

// hasIndependentRalphEvidence reports whether the evidence list carries at
// least one entry that is NOT the daemon's own job-completion stamp. That
// stamp — internal/daemon/components.go emits
// "job <id> completed by agent <x>: <narration>" for every step job — embeds
// the MODEL'S OWN narration, so validateEvidence can be satisfied by the
// claim being checked rather than by independently observed proof. At the
// replan cap that is the difference between the cap staying armed and the
// model talking itself back to complete: the cap's whole point is that
// repeated attempts have NOT produced verifiable work, so a completion
// granted on the synthetic stamp alone resets the counter (via the
// orchestrator's TaskOutcome) on the model's say-so. Non-cap passes are
// unaffected — this guard applies only to the cap decision (see
// hasIndependentCapEvidence for the daemon path, which prefers tool_evidence).
//
// Matching is case-INSENSITIVE and requires only the frame, not a non-empty job
// id: the stamp's identity comes from the "job … completed by agent …" shape,
// so "Job 42 completed by agent coder: …" and "job  completed by agent coder:
// …" (empty id) are the same synthetic narration and must not be read as
// independent. The earlier `idx > 0` / case-sensitive prefix let both evade the
// filter and grant the cap.
func hasIndependentRalphEvidence(evidence []string) bool {
	for _, ev := range evidence {
		trimmed := strings.TrimSpace(ev)
		lower := strings.ToLower(trimmed)
		if !strings.HasPrefix(lower, "job ") {
			return true
		}
		// The stamp's marker must sit anywhere after the "job " prefix; an
		// empty id slot still leaves the frame intact.
		if strings.Contains(lower[len("job "):], " completed by agent ") {
			continue // synthetic stamp: the model's narration, not proof
		}
		return true
	}
	return false
}

// validateChecklists checks if all step checklists are complete for a task.
// Returns (allComplete bool, totalItems int, completedItems int, incompleteSteps []string).
func (rl *RalphLoop) validateChecklists(taskID string) (bool, int, int, []string) {
	if rl.stepStore == nil {
		// If no step store, consider checklists as satisfied
		return true, 0, 0, nil
	}

	steps, err := rl.stepStore.ListByTaskID(taskID)
	if err != nil {
		rl.logger.Warn("Failed to list steps for checklist validation", "task_id", taskID, "error", err)
		return true, 0, 0, nil // Don't block on error
	}

	if len(steps) == 0 {
		return true, 0, 0, nil // No steps, checklists satisfied
	}

	totalItems := 0
	completedItems := 0
	var incompleteSteps []string

	for _, step := range steps {
		if step.Checklist == nil || len(step.Checklist.Items) == 0 {
			// No checklist for this step, skip
			continue
		}

		for _, item := range step.Checklist.Items {
			totalItems++
			if item.Completed {
				completedItems++
			} else {
				incompleteSteps = append(incompleteSteps, fmt.Sprintf("%s:%s", step.ID, item.Text))
			}
		}
	}

	allComplete := totalItems == 0 || completedItems == totalItems
	return allComplete, totalItems, completedItems, incompleteSteps
}

// TriggerReplan creates a new planning step for incomplete tasks.
// E2E run 3 (2026-09-10): an eager Reset(taskID) on task-completed events
// kept zeroing the iteration counter mid-flight (log shows iteration=1
// three separate times for one task), so the MaxIterations cap never held
// and the task replan-looped until the CLI's 120s socket read died. The cap
// is now enforced HERE — at the single point that increments the counter —
// so once iterations reaches MaxIterations the task is marked failed and
// no further replan request is published.
func (rl *RalphLoop) TriggerReplan(ctx context.Context, taskID string, previousEvidence []string) error {
	// Terminal-failed latch (F-NEW-10): once failTaskAtCap has failed the
	// task, NO replan ever fires again -- even when replan-created steps
	// complete late and grow taskProgress (the shape that bypassed the
	// orchestrator's TaskIsTerminal guard in the live storm). Also refuse
	// any task the store already reports failed-terminal.
	if rl.taskFailedLatched(taskID) {
		rl.logger.Info("Replan refused: task is terminal-failed (latched)", "task_id", taskID)
		return nil
	}
	if t, terr := rl.taskStore.GetByID(taskID); terr == nil && t != nil && t.State == task.StateFailed {
		rl.mu.Lock()
		rl.failedLatched[taskID] = true
		rl.mu.Unlock()
		rl.logger.Info("Replan refused: task already failed-terminal", "task_id", taskID)
		return nil
	} else if terr == nil && t != nil && t.State == task.StateAwaitingApproval {
		// Issue #293(b): the same stand-down CheckCompletion applies, held
		// here too so a park that lands between the completion check and
		// this call can never burn a replan attempt or fail the task.
		rl.logger.Info("Replan refused: task is parked at the approval gate",
			"task_id", taskID,
			"state", t.State.String(),
		)
		return nil
	}

	rl.mu.Lock()
	iteration := rl.iterations[taskID] + 1
	rl.mu.Unlock()

	if iteration > rl.config.MaxIterations {
		// Progress-aware cap (chain-stability phase-2, 2026-09-20): a
		// task whose completed-step count grew since the last check is
		// not a ralph loop — extend the budget instead of failing it.
		// Mirrors the CheckCompletion extension so BOTH cap sites agree.
		// madeForwardProgress takes rl.mu itself, so the outer lock is
		// released before the store read + progress update.
		// HARD ceiling (F-NEW-10): extensions are bounded by
		// MaxReplanExtensions; past the budget the cap sticks and the
		// task terminalizes failed (latched).
		if rl.extensionBudgetLeft(taskID) && rl.madeForwardProgress(taskID, rl.taskProgress(taskID)) {
			rl.grantExtension(taskID)
			rl.logger.Info("Replan cap reached but the task is making forward progress; extending the replan budget",
				"task_id", taskID,
				"completed_steps", rl.taskProgress(taskID),
				"extensions_granted", rl.extensionsGrantedCount(taskID),
			)
			iteration = rl.config.MaxIterations
		} else {
			rl.mu.Lock()
			iterations := rl.iterations[taskID]
			rl.mu.Unlock()
			rl.logger.Warn("Replan cap reached, failing task instead of re-enqueueing",
				"task_id", taskID,
				"iterations", iterations,
				"max_iterations", rl.config.MaxIterations)
			rl.failTaskAtCap(taskID, capFailureUserCopy(iterations))
			return nil
		}
	}
	rl.mu.Lock()
	rl.iterations[taskID] = iteration
	rl.mu.Unlock()

	_, err := rl.taskStore.GetByID(taskID)
	if err != nil {
		return fmt.Errorf("failed to get task: %w", err)
	}

	// Create replan context with previous attempt info. F-B4 (2026-09-18
	// e2e): previousEvidence carried full evidence strings — each replan
	// replayed the prior conversation into the fresh loop, growing context
	// to llama.cpp 500 "Context size has been exceeded" after 3+ replans.
	// Bound each evidence line to its first line so the envelope stays
	// compact; the replanning planner only needs the failure's shape.
	replanContext := fmt.Sprintf("Previous attempt (iteration %d/%d) completed without sufficient evidence.\n",
		iteration-1, rl.config.MaxIterations)
	if len(previousEvidence) > 0 {
		var sb strings.Builder
		replanContext += "Evidence from previous attempt (summarized):\n"
		for i, ev := range previousEvidence {
			fmt.Fprintf(&sb, "  %d. %s\n", i+1, truncateRunes(firstLine(ev), 200, "…"))
		}
		replanContext += sb.String()
	}
	replanContext += "\nPlease revise the approach to ensure verifiable completion."

	// Publish replan request to bus. Nil-guarded (e2e-fix loop 2026-09-11):
	// TriggerReplan is invoked from orchestrator event handlers, and a
	// RalphLoop constructed without a bus (unit harnesses, degraded wiring)
	// must not SIGSEGV the handler goroutine.
	replanMsg := &models.BusMessage{
		Source:  "ralph_loop",
		Topic:   "orchestrator.replan",
		Payload: json.RawMessage(fmt.Sprintf(`{"task_id": "%s", "iteration": %d, "context": %q}`, taskID, iteration, replanContext)),
	}

	if rl.bus == nil {
		rl.logger.Warn("Replan request not published: no bus wired", "task_id", taskID)
	} else if n := rl.bus.Publish("orchestrator.replan", replanMsg); n == 0 {
		rl.logger.Warn("Replan request published but no subscribers", "task_id", taskID)
	}

	rl.logger.Info("Triggered replan",
		"task_id", taskID,
		"iteration", iteration,
		"max_iterations", rl.config.MaxIterations)

	return nil
}

// TaskIsTerminal reports whether the named task is in a terminal state.
// Used by the orchestrator so ralph-loop replanning cannot run after
// OnJobCompleted has already finished the task.
func (rl *RalphLoop) TaskIsTerminal(taskID string) bool {
	if rl == nil || rl.taskStore == nil || taskID == "" {
		return false
	}
	t, err := rl.taskStore.GetByID(taskID)
	return err == nil && t != nil && t.State.IsTerminal()
}

// TaskOutcome reports whether a terminal task completed successfully
// (vs failed/cancelled/rejected). Used by the orchestrator's
// job-completed handler to distinguish "goal achieved — reset the replan
// counter" from "capped-out — keep the counter so the cap stays armed"
// (e2e run 3, 2026-09-10: the eager Reset let the counter restart from
// zero mid-task and the replan loop never terminated). A non-terminal or
// unknown task reports (false, false).
func (rl *RalphLoop) TaskOutcome(taskID string) (completed bool, terminal bool) {
	if rl == nil || rl.taskStore == nil || taskID == "" {
		return false, false
	}
	t, err := rl.taskStore.GetByID(taskID)
	if err != nil || t == nil || !t.State.IsTerminal() {
		return false, false
	}
	return t.State == task.StateCompleted, true
}

// GetIterationCount returns the current iteration count for a task.
func (rl *RalphLoop) GetIterationCount(taskID string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.iterations[taskID]
}

// Reset clears iteration tracking for a task.
func (rl *RalphLoop) Reset(taskID string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.iterations, taskID)
	delete(rl.progressSeen, taskID)
	delete(rl.extensionsGranted, taskID)
	delete(rl.failedLatched, taskID)
}

// capFailureUserCopy is the user-facing failure copy for a task the
// replan cap terminalized (T4, leaf 06-planning/03 contract: names the
// attempt count, tells the user what to do, never leaks the internal
// loop vocabulary -- "ralph"/"replan iteration" trip the gate's
// gateInternalVocab assertion in plan_failure_copy_test.go).
func capFailureUserCopy(attempts int) string {
	return fmt.Sprintf("could not verify the work after %d attempts - review the task", attempts)
}

// failTaskAtCap marks a task failed after TriggerReplan hit MaxIterations
// without sufficient evidence. Every failure path is best-effort: a store
// error or absent bus must not panic the orchestrator's event handler —
// the Warn above is the durable record. Without the terminal state the
// sync chat reply (waitForTaskCompletion) would hold its full 10-minute
// wait against the CLI's ~120s socket read (e2e run 3 T2/T3/T4).
func (rl *RalphLoop) failTaskAtCap(taskID, reason string) {
	t, err := rl.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return
	}
	// F6: never re-terminalize. Another path — tactical's finalize block,
	// cancellation, startup recovery — may already have put the task in a
	// terminal state. Overwriting StateCompleted with StateFailed (or the
	// reverse) would emit a second task event and hand the orchestrator's
	// TaskOutcome a terminal task it then Resets, disarming the cap.
	if t.State.IsTerminal() {
		return
	}
	t.State = task.StateFailed
	if err := rl.taskStore.Update(t); err != nil {
		rl.logger.Warn("Failed to mark task failed at replan cap",
			"task_id", taskID, "error", err)
		return
	}
	// Latch (F-NEW-10): the failure terminalized -- this task never
	// replans again and the failure is relayed exactly once.
	rl.mu.Lock()
	rl.failedLatched[taskID] = true
	rl.mu.Unlock()
	if rl.bus == nil {
		return
	}
	// The payload key set is the subscriber's (handler.ChatHandler
	// handleTaskFailed decodes name/error/failed_jobs/completed_jobs/
	// total_jobs/linked_sessions). The early keys (task_id/reason/source)
	// are kept for existing consumers, but on their own they rendered the
	// user-facing failure as "## task failed: \n**error:**" — empty name,
	// empty error (F39).
	failedJobs := 0
	if rl.stepStore != nil {
		if steps, serr := rl.stepStore.ListByTaskID(taskID); serr == nil {
			for _, s := range steps {
				if s.State == task.StepFailed {
					failedJobs++
				}
			}
		}
	}
	payload, err := json.Marshal(map[string]any{
		"task_id":         taskID,
		"name":            t.Name,
		"error":           reason,
		"reason":          reason,
		"source":          "ralph_loop",
		"failed_jobs":     failedJobs,
		"completed_jobs":  t.CompletedJobs,
		"total_jobs":      t.TotalJobs,
		"linked_sessions": t.LinkedSessions,
	})
	if err != nil {
		return
	}
	msg := &models.BusMessage{
		Source:  "ralph_loop",
		Topic:   "task.failed",
		Payload: payload,
	}
	// C6 (01-safety/03): task.failed is a per-task-once terminal - it
	// publishes blocking so a full subscriber buffer cannot silently
	// lose it (bounded 5s wait; the bus Error-logs on timeout).
	rl.bus.PublishBlocking("task.failed", msg)
}

// Cleanup removes iteration entries that haven't been touched within maxAge
// (S1-18). This prevents unbounded growth of the iterations map from
// abandoned or long-completed tasks. Callers should invoke this periodically
// (e.g. from a scheduler job); it is not auto-scheduled.
func (rl *RalphLoop) Cleanup(maxAge time.Duration, lastTouched func(string) time.Time) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	for taskID := range rl.iterations {
		ts := lastTouched(taskID)
		if ts.IsZero() {
			continue // unknown — skip
		}
		if now.Sub(ts) > maxAge {
			delete(rl.iterations, taskID)
		}
	}
}

// extractKeyTerms extracts important terms from a task description.
func extractKeyTerms(desc string) []string {
	// Remove common stop words and extract meaningful terms
	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true,
		"but": true, "in": true, "on": true, "at": true, "to": true,
		"for": true, "of": true, "with": true, "by": true, "from": true,
		"is": true, "are": true, "was": true, "were": true, "be": true,
		"been": true, "being": true, "have": true, "has": true, "had": true,
		"do": true, "does": true, "did": true, "will": true, "would": true,
		"could": true, "should": true, "may": true, "might": true, "must": true,
	}

	words := strings.Fields(strings.ToLower(desc))
	var terms []string
	seen := make(map[string]bool)

	for _, word := range words {
		word = strings.Trim(word, ".,!?;:\"'()[]{}")
		if len(word) > 3 && !stopWords[word] && !seen[word] {
			terms = append(terms, word)
			seen[word] = true
		}
	}

	return terms
}
