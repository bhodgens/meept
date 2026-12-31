package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/repomap"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// Orchestrator coordinates the strategic and tactical layers via bus subscriptions.
type Orchestrator struct {
	strategic           *StrategicPlanner
	tactical            *TacticalScheduler
	pairManager         *PairManager
	busPairOrchestrator *PairOrchestrator // bus-channel-based agent pairing (Option C)
	planManager         *plan.PlanManager // plan system integration for progress tracking
	bus                 *bus.MessageBus
	logger              *slog.Logger
	collaborationEngine *CollaborationEngine      // optional: enables agent collaboration modes
	ralphLoop           *RalphLoop                // optional: Ralph loop for auto-replanning
	reflectionEngine    *ReflectionEngine         // optional: auto-fix reflection loop
	repoMapGen          *repomap.RepoMapGenerator // optional: repository map for context enrichment
	fenceChecker        *intsecurity.FenceChecker // path boundary enforcement

	// Proactive chunking dependencies (Task 4 of Plan C+F).
	// These are nil until wired by the daemon (Task 6).
	// chunkToExecutorCapacity nil-guards all of these and skips chunking when unwired.
	registry    *AgentRegistry         // agent registry for model config + LLM access
	templateReg *plannerTemplateLoader // template loader for split.md rendering
	stepStore   *task.StepStore        // step store for listing + replacing steps

	// Per-task artifact store for phase transition artifact tracking.
	// One store per active task; cleared on task completion.
	// Wired by daemon (Task 6). Nil-gated in startNextPhase.
	artifacts         *artifactStore
	phaseSpecOverride map[string]*PlanPhaseSpec // test override for phase specs

	// onPhaseTransition is invoked (if non-nil) when a task transitions between
	// plan phases. Wired by the daemon layer to advance per-loop budget
	// hierarchies and emit observability events. See startNextPhase.
	onPhaseTransition func(taskID, fromPhase, toPhase string)

	// phaseWorktreeProvisioner is the per-phase worktree provisioning hook
	// (Contract D): invoked from startPhase when parallelPhases is true so
	// concurrently-active phases sharing a project each get an isolated
	// worktree. Wired by the daemon (leaf 04); nil by default. It returns
	// the provisioned path and the project branch the worktree was created
	// from ("" when the project repo is on a detached HEAD or the path was
	// reused), which startPhase records on the owning plan.
	phaseWorktreeProvisioner func(ctx context.Context, taskID, phaseID, phaseName string) (path, branch string, err error)

	// phaseWorktrees caches provisioned worktree paths per phase
	// (Contract D): key taskID+"\x00"+phaseName -> path. sync.Map — no
	// mutex is held across the provisioner call (mutexio). Consumed via
	// PhaseWorktree by the daemon's resolveStepWorkingDir (leaf 04).
	phaseWorktrees sync.Map

	// parallelPhases enables frontier dispatch: on phase completion, all
	// ready phases start together (advancePhasesFrontier) instead of the
	// serial next-in-list-order startNextPhase. Zero value false — serial
	// default; deliberately NOT settable via OrchestratorDeps (Contract B).
	parallelPhases bool

	// frontierInflight is the per-task single-flight guard for
	// advancePhasesFrontier (Contract B): taskID -> *atomic.Bool, guarded
	// by CompareAndSwap so no mutex is held across store I/O (mutexio).
	frontierInflight sync.Map

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// OrchestratorDeps holds dependencies for the orchestrator.
type OrchestratorDeps struct {
	Strategic           *StrategicPlanner
	Tactical            *TacticalScheduler
	PairManager         *PairManager
	BusPairOrchestrator *PairOrchestrator    // optional: enables channel-based pairing (Option C)
	PlanManager         *plan.PlanManager    // optional: plan system integration
	CollaborationEngine *CollaborationEngine // optional: enables agent collaboration modes
	RalphLoop           *RalphLoop           // optional: Ralph loop for auto-replanning
	Bus                 *bus.MessageBus
	Logger              *slog.Logger
	FenceChecker        *intsecurity.FenceChecker // path boundary enforcement

	// Proactive chunking dependencies (Task 6 of Plan C+F).
	// When non-nil, these enable chunkToExecutorCapacity and phase-context isolation.
	Registry    *AgentRegistry         // agent registry for model config + LLM access
	TemplateReg *plannerTemplateLoader // template loader for split.md rendering
	StepStore   *task.StepStore        // step store for listing + replacing steps
}

// SetRepoMapGenerator sets the repo map generator for context enrichment.
func (o *Orchestrator) SetRepoMapGenerator(gen *repomap.RepoMapGenerator) {
	if gen != nil {
		o.repoMapGen = gen
	}
}

// SetPhaseTransitionHook wires a callback invoked on plan phase transitions.
// Used by the daemon to advance budget hierarchies on active AgentLoops.
// Nil-guarded per CLAUDE.md setter convention.
func (o *Orchestrator) SetPhaseTransitionHook(fn func(taskID, fromPhase, toPhase string)) {
	if fn != nil {
		o.onPhaseTransition = fn
	}
}

// SetPhaseWorktreeProvisioner wires the per-phase worktree provisioning hook
// (Contract D): when parallelPhases is enabled, startPhase invokes it for
// each starting phase so concurrently-active phases can execute in isolated
// worktrees. The returned path is cached per (taskID, phaseName) and served
// by PhaseWorktree; the returned branch is recorded on the owning plan
// (plan.WorktreePath/WorktreeBranch) so the GUI can name the plan's branch.
// Nil-guarded per CLAUDE.md setter convention; the provisioner may return
// ("", "", nil) to signal "no worktree needed".
func (o *Orchestrator) SetPhaseWorktreeProvisioner(
	fn func(ctx context.Context, taskID, phaseID, phaseName string) (path, branch string, err error)) {
	if fn != nil {
		o.phaseWorktreeProvisioner = fn
	}
}

// PhaseWorktree returns the provisioned worktree path for a task's phase
// (Contract D), or "" when the phase has none (serial mode, provisioner not
// wired, provisioning failed, or the provisioner decided no worktree was
// needed). Exported: the daemon-side job processor's resolveStepWorkingDir
// precedence (WorktreePath > ProjectPath > session CWD > "") is the
// consumption surface; leaf 04 wires it.
func (o *Orchestrator) PhaseWorktree(taskID, phaseName string) string {
	v, ok := o.phaseWorktrees.Load(taskID + "\x00" + phaseName)
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// SetParallelPhases enables or disables frontier dispatch of plan phases
// (plans.parallel_phases). Default false: serial next-in-list-order
// behavior, byte-identical to the pre-frontier implementation. Plain-bool
// setter — nil-guard convention does not apply (Contract B).
func (o *Orchestrator) SetParallelPhases(enabled bool) {
	o.parallelPhases = enabled
}

// NewOrchestrator creates a new orchestrator.
func NewOrchestrator(deps OrchestratorDeps) *Orchestrator {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}

	return &Orchestrator{
		strategic:           deps.Strategic,
		tactical:            deps.Tactical,
		pairManager:         deps.PairManager,
		busPairOrchestrator: deps.BusPairOrchestrator,
		planManager:         deps.PlanManager,
		collaborationEngine: deps.CollaborationEngine,
		ralphLoop:           deps.RalphLoop,
		bus:                 deps.Bus,
		logger:              deps.Logger,
		fenceChecker:        deps.FenceChecker,

		// Proactive chunking deps (Task 6).
		registry:    deps.Registry,
		templateReg: deps.TemplateReg,
		stepStore:   deps.StepStore,

		// Per-task artifact store; reset on task completion.
		artifacts: newArtifactStore(),
	}
}

// Start subscribes to orchestrator bus topics and begins processing.
func (o *Orchestrator) Start(ctx context.Context) error {
	ctx, o.cancel = context.WithCancel(ctx)

	topics := map[string]func(context.Context, *models.BusMessage){
		"orchestrator.plan":               o.handlePlanRequest,
		"orchestrator.replan":             o.handlePlanRequest,
		"orchestrator.schedule":           o.handleScheduleRequest,
		"orchestrator.handoff":            o.handleHandoff,
		"queue.job.completed":             o.handleJobCompleted,
		"queue.job.failed":                o.handleJobFailed,
		"task.amend.applied":              o.handleAmendmentApplied,
		"task.amend.rejected":             o.handleAmendmentRejected,
		"pair.session_created":            o.handlePairSessionCreated,
		"pair.converged":                  o.handlePairConverged,
		"pair.exhausted":                  o.handlePairExhausted,
		"pair.round_failed":               o.handlePairRoundFailed,
		"collaboration.session_created":   o.handleCollabSessionCreated,
		"collaboration.consensus_reached": o.handleCollabConsensus,
		"collaboration.divergence":        o.handleCollabDivergence,
		"collaboration.result":            o.handleCollabResult,
		"collaboration.error":             o.handleCollabError,
		"collaboration.requested":         o.handleCollabRequested,
		"team.result":                     o.handleTeamResult,
		"team.error":                      o.handleTeamError,
		"tool.execution.complete":         o.handleToolExecutionComplete,
		"llm.context_compressed":          o.handleContextCompressed,
	}

	for topic, handler := range topics {
		sub := o.bus.Subscribe("orchestrator-"+topic, topic)
		o.wg.Add(1)
		go o.runSubscription(ctx, sub, handler)
	}

	o.logger.Info("Orchestrator started",
		"subscriptions", len(topics),
	)

	// Start bus pair orchestrator if configured
	if o.busPairOrchestrator != nil {
		if err := o.busPairOrchestrator.Start(ctx); err != nil {
			o.logger.Error("Failed to start bus pair orchestrator", "error", err)
		} else {
			o.logger.Info("Bus pair orchestrator started")
		}
	}

	return nil
}

// Stop gracefully stops the orchestrator.
func (o *Orchestrator) Stop(ctx context.Context) error {
	if o.cancel != nil {
		o.cancel()
	}

	// Stop bus pair orchestrator if running
	if o.busPairOrchestrator != nil {
		if err := o.busPairOrchestrator.Stop(ctx); err != nil {
			o.logger.Warn("Bus pair orchestrator stop error", "error", err)
		}
	}

	// Wait for all subscription goroutines to finish. Since o.cancel() was
	// called above, goroutines in runSubscription observe ctx.Done() and
	// exit promptly. Calling wg.Wait() directly (instead of in a separate
	// goroutine behind a select) avoids leaking a goroutine when the
	// caller's context has a deadline.
	o.wg.Wait()
	o.logger.Info("Orchestrator stopped")
	return nil
}

// Name returns the component name.
func (o *Orchestrator) Name() string {
	return "orchestrator"
}

// SetPlanManager sets the plan manager for plan system integration.
// This is called by the daemon after the PlanManager is created, since the
// plan system is initialized after the agent components.
func (o *Orchestrator) SetPlanManager(pm *plan.PlanManager) {
	if pm != nil {
		o.planManager = pm
	}
}

// PlanManager returns the plan manager, if configured.
func (o *Orchestrator) PlanManager() *plan.PlanManager {
	return o.planManager
}

// Strategic returns the strategic planner, if configured. Used by the
// daemon to expose the task approval gate (StrategicPlanner.ApprovePlan)
// over RPC, and to wire the metrics store for failure/replan outcome
// capture (classifier-outcome-loop leaf 03).
func (o *Orchestrator) Strategic() *StrategicPlanner {
	return o.strategic
}

// Tactical returns the tactical scheduler, if configured. Used by the
// daemon to wire the metrics store for failure/replan outcome capture
// (classifier-outcome-loop leaf 03, Signal B at the Escalate site).
func (o *Orchestrator) Tactical() *TacticalScheduler {
	return o.tactical
}

// SetReflectionEngine sets the reflection engine for auto-fix loop.
// This is called by the daemon after the ReflectionEngine is created.
func (o *Orchestrator) SetReflectionEngine(reflection *ReflectionEngine) {
	if reflection != nil {
		o.reflectionEngine = reflection
	}
}

// ReflectionEngine returns the reflection engine, if configured.
func (o *Orchestrator) ReflectionEngine() *ReflectionEngine {
	return o.reflectionEngine
}

func (o *Orchestrator) runSubscription(ctx context.Context, sub *bus.Subscriber, handler func(context.Context, *models.BusMessage)) {
	defer o.wg.Done()
	defer o.bus.Unsubscribe(sub)
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			handler(ctx, msg)
		}
	}
}

func (o *Orchestrator) handlePlanRequest(ctx context.Context, msg *models.BusMessage) {
	// orchestrator.replan carries the Ralph loop's replan envelope
	// {"task_id","iteration","context"} — NOT a PlanRequest. Unmarshaling it
	// as PlanRequest left every field empty (Input="" → fallback step with
	// empty description → chat agent deflects → replan of the replan, ×11 in
	// e2e run 3 until every socket timed out). Route it to the structured
	// re-plan entry point, which rebuilds input from the task's own history.
	if msg.Topic == "orchestrator.replan" {
		var replan struct {
			TaskID    string `json:"task_id"`
			Iteration int    `json:"iteration"`
			Context   string `json:"context"`
		}
		if err := json.Unmarshal(msg.Payload, &replan); err != nil || replan.TaskID == "" {
			o.logger.Error("Failed to parse replan envelope",
				"error", err,
				"payload_len", len(msg.Payload),
			)
			return
		}
		o.logger.Info("Received replan request",
			"task_id", replan.TaskID,
			"iteration", replan.Iteration,
		)
		if err := o.strategic.ReplanFailedTask(ctx, replan.TaskID, replan.Context); err != nil {
			o.logger.Error("Re-planning failed",
				"task_id", replan.TaskID,
				"error", err,
			)
		}
		return
	}

	var req PlanRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		o.logger.Error("Failed to parse plan request", "error", err)
		return
	}

	o.logger.Info("Received plan request",
		"task_id", req.TaskID,
		"session_id", req.SessionID,
	)

	if err := o.strategic.Plan(ctx, req); err != nil {
		o.logger.Error("Strategic planning failed",
			"task_id", req.TaskID,
			"error", err,
		)
		// Gate T8 (01-safety/05): log-and-return left the task in
		// planning forever and the user's turn never terminalized.
		// Fail the task loudly with the actionable planning error;
		// failTaskWithReason persists StateFailed and publishes
		// task.failed (the ChatHandler relay emits the failed terminal).
		if req.TaskID != "" {
			o.strategic.failTaskWithReason(req.TaskID,
				"planning failed: "+err.Error()+"; revise the request or retry")
		}
		return
	}

	// Proactively chunk oversized steps to fit executor context budgets
	// before tactical scheduling kicks in. Advisory: nil-guards all
	// dependencies (tactical/registry/stepStore/templateReg) and skips
	// silently when unwired. Caps at 5 splits per task.
	if req.TaskID != "" {
		if err := o.chunkToExecutorCapacity(ctx, req.TaskID); err != nil {
			o.logger.Warn("chunkToExecutorCapacity failed; steps remain unsplitted",
				"task_id", req.TaskID, "error", err)
		}
	}
}

func (o *Orchestrator) handleScheduleRequest(ctx context.Context, msg *models.BusMessage) {
	var req struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		o.logger.Error("Failed to parse schedule request", "error", err)
		return
	}

	o.logger.Info("Received schedule request", "task_id", req.TaskID)

	if err := o.tactical.ScheduleReadySteps(ctx, req.TaskID); err != nil {
		o.logger.Error("Tactical scheduling failed",
			"task_id", req.TaskID,
			"error", err,
		)
	}
}

func (o *Orchestrator) handleHandoff(ctx context.Context, msg *models.BusMessage) {
	if err := o.tactical.HandleHandoff(ctx, msg); err != nil {
		o.logger.Error("Failed to handle handoff request", "error", err)
	}
}

func (o *Orchestrator) handleJobCompleted(ctx context.Context, msg *models.BusMessage) {
	var event struct {
		JobID  string          `json:"job_id"`
		Result json.RawMessage `json:"result"`
		// ClaimToken is the attempt that produced this completion (bughunt H2).
		// Empty on the token-less legacy shape, which the guard handles.
		ClaimToken string `json:"claim_token"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse job completed event", "error", err)
		return
	}

	o.logger.Info("Job completed event received", "job_id", event.JobID)

	// Always record the step completion first. Skipping OnJobCompleted (the
	// previous ralph-replan early return) left the task non-terminal, so
	// waitForTaskCompletion blocked until its 10-minute cap — meept-bench
	// timed out even after answer.txt was written.
	//
	// Gate T4a (04-clutter/01, F-ORCH-6): a completion whose job maps to NO
	// step row is a side job (memory.l1_extract, ambient capture) - an
	// expected visitor, not an incident. The step-not-found miss logs at
	// Debug and emits no user-facing event; every other completion failure
	// stays at ERROR (real step failures keep flowing through
	// handleJobFailed -> task.error, pinned by the gate).
	if err := o.tactical.OnJobCompleted(ctx, event.JobID, event.Result, event.ClaimToken); err != nil {
		if errors.Is(err, task.ErrStepNotFound) {
			o.logger.Debug("Side-job completion (no step mapping); nothing to record",
				"job_id", event.JobID,
			)
		} else {
			o.logger.Error("Failed to handle job completion",
				"job_id", event.JobID,
				"error", err,
			)
		}
	}

	// Check if this was the last active step for the task; if so, release
	// per-task agent loops to free conversation state. Also, if the step
	// belonged to a phase and that phase is now fully complete (all steps
	// successful), transition to the next phase via startNextPhase so the
	// next phase's steps get fresh conversationIDs + structured startup
	// context (produces/consumes gating + artifact injection).
	stepID, taskID := o.extractTaskIDFromJob(ctx, event.JobID)
	if taskID != "" {
		o.releaseTaskLoopsIfComplete(taskID)
		o.maybeTransitionPhase(ctx, stepID, taskID)

		if o.ralphLoop != nil {
			if o.ralphLoop.TaskIsTerminal(taskID) {
				// E2E run 3 (2026-09-10): resetting the replan counter on
				// EVERY task-completed event let a mid-flight batch of steps
				// zero it repeatedly (daemon.log shows iteration=1 three
				// times for one task) — the MaxIterations cap never held.
				// Only reset when the task truly achieved its goal; capped
				// tasks keep their counter so TriggerReplan's cap fires and
				// terminalizes the task instead of re-enqueueing forever.
				isComplete, _ := o.ralphLoop.TaskOutcome(taskID)
				if isComplete {
					o.ralphLoop.Reset(taskID)
					o.artifacts = newArtifactStore()
				}
			} else {
				// F-NEW-10: a failed-terminal task NEVER replans, even
				// if replan-created steps keep it looking non-terminal.
				// TriggerReplan itself latches, but skip the check too so
				// no evidence evaluation runs against a dead task.
				if completed, terminal := o.ralphLoop.TaskOutcome(taskID); terminal && !completed {
					o.logger.Info("Ralph loop: task terminal-failed; replanning refused",
						"task_id", taskID)
				} else {
					isComplete, evidence, needsReplan := o.ralphLoop.CheckCompletion(ctx, taskID, event.Result)
					if needsReplan && !isComplete {
						o.logger.Info("Ralph loop: task still running, triggering replan",
							"task_id", taskID,
							"step_id", stepID,
							"iteration", o.ralphLoop.GetIterationCount(taskID))
						if err := o.ralphLoop.TriggerReplan(ctx, taskID, evidence); err != nil {
							o.logger.Error("Failed to trigger replan", "error", err)
						}
					} else if isComplete {
						o.ralphLoop.Reset(taskID)
						o.artifacts = newArtifactStore()
					}
				}
			}
		}
	}
}

// maybeTransitionPhase checks whether the just-completed step's phase is now
// complete, and if so kicks off startNextPhase to advance to the next phase.
// Errors are logged, not propagated — phase transitions are best-effort and
// must not break the bus event flow. Tasks without phase decomposition (single
// phase, or step.Phase == "") short-circuit.
func (o *Orchestrator) maybeTransitionPhase(ctx context.Context, stepID, taskID string) {
	if o.planManager == nil || o.stepStore == nil || stepID == "" {
		return
	}
	step, err := o.stepStore.GetByID(stepID)
	if err != nil || step == nil {
		if err != nil {
			o.logger.Debug("maybeTransitionPhase: step lookup failed",
				"step_id", stepID, "error", err)
		}
		return
	}
	if step.Phase == "" {
		return // single-phase plan or no phase assigned
	}
	complete, err := o.stepStore.IsPhaseComplete(taskID, step.Phase)
	if err != nil {
		o.logger.Warn("maybeTransitionPhase: IsPhaseComplete failed",
			"task_id", taskID, "phase", step.Phase, "error", err)
		return
	}
	if !complete {
		return // more steps remain in the current phase
	}
	if !o.parallelPhases {
		// Legacy serial path: next phase in list order.
		if err := o.startNextPhase(ctx, taskID, step.Phase); err != nil {
			o.logger.Warn("phase transition failed",
				"task_id", taskID, "from_phase", step.Phase, "error", err)
		}
		return
	}
	o.advancePhasesFrontier(ctx, taskID)
}

// extractTaskIDFromJob extracts the task ID from a job ID by looking up the job.
// Jobs created for task steps have the task_id embedded in their payload.
func (o *Orchestrator) extractTaskIDFromJob(ctx context.Context, jobID string) (stepID string, taskID string) {
	// Get the job from the queue to extract task_id
	// The tactical scheduler has access to the queue
	if o.tactical == nil {
		return "", ""
	}

	// Look up job by ID - the queue interface has Get method
	job, err := o.tactical.GetJobByID(ctx, jobID)
	if err != nil || job == nil {
		o.logger.Debug("Job not found for task extraction", "job_id", jobID, "error", err)
		return "", ""
	}

	// Job has task_id directly if it was created as part of a task
	if job.TaskID != "" {
		// Also extract step_id from the payload if present
		var payload StepJobPayload
		if err := json.Unmarshal(job.Payload, &payload); err == nil && payload.StepID != "" {
			stepID = payload.StepID
		}
		return stepID, job.TaskID
	}

	return "", ""
}

func (o *Orchestrator) handleJobFailed(ctx context.Context, msg *models.BusMessage) {
	var event struct {
		JobID string `json:"job_id"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse job failed event", "error", err)
		return
	}

	o.logger.Info("Job failed event received",
		"job_id", event.JobID,
		"error", event.Error,
	)

	if err := o.tactical.OnJobFailed(ctx, event.JobID, event.Error); err != nil {
		o.logger.Error("Failed to handle job failure",
			"job_id", event.JobID,
			"error", err,
		)
	}

	// A job failure may have been the last active step for the task; if so,
	// release per-task agent loops to free conversation state.
	if _, taskID := o.extractTaskIDFromJob(ctx, event.JobID); taskID != "" {
		o.releaseTaskLoopsIfComplete(taskID)
	}
}

// releaseTaskLoopsIfComplete checks whether all steps for the given taskID
// are in a terminal state (completed, approved, failed, skipped, or rejected).
// If so, it calls registry.ReleaseTaskLoops(taskID) to free per-task agent
// loops and their conversation state.
func (o *Orchestrator) releaseTaskLoopsIfComplete(taskID string) {
	if taskID == "" || o.registry == nil || o.stepStore == nil {
		return
	}
	steps, err := o.stepStore.ListByTaskID(taskID)
	if err != nil {
		o.logger.Warn("releaseTaskLoopsIfComplete: ListByTaskID failed",
			"task_id", taskID, "error", err)
		return
	}
	if len(steps) == 0 {
		return
	}
	for _, s := range steps {
		if !s.State.IsTerminal() {
			return // at least one step still active
		}
	}
	o.registry.ReleaseTaskLoops(taskID)
	o.logger.Info("Released per-task agent loops after task completion",
		"task_id", taskID, "step_count", len(steps))
}

// handleAmendmentApplied handles events when an amendment is successfully applied.
func (o *Orchestrator) handleAmendmentApplied(ctx context.Context, msg *models.BusMessage) {
	var req struct {
		ID     string `json:"id"`
		TaskID string `json:"task_id"`
		Type   string `json:"type"`
		StepID string `json:"step_id,omitempty"`
		Result string `json:"result,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		o.logger.Error("Failed to parse amendment applied event", "error", err)
		return
	}

	o.logger.Info("Amendment applied",
		"request_id", req.ID,
		"task_id", req.TaskID,
		"type", req.Type,
		"step_id", req.StepID,
	)

	// If the amendment affects steps, trigger re-scheduling of ready steps
	if req.StepID != "" || req.Type == "add_step" || req.Type == "skip_step" || req.Type == "reprioritize" {
		if err := o.tactical.ScheduleReadySteps(ctx, req.TaskID); err != nil {
			o.logger.Error("Failed to re-schedule steps after amendment",
				"task_id", req.TaskID,
				"error", err,
			)
		}
	}
}

// handleAmendmentRejected handles events when an amendment is rejected.
func (o *Orchestrator) handleAmendmentRejected(_ context.Context, msg *models.BusMessage) {
	var req struct {
		ID     string `json:"id"`
		TaskID string `json:"task_id"`
		Type   string `json:"type"`
		Reason string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		o.logger.Error("Failed to parse amendment rejected event", "error", err)
		return
	}

	o.logger.Warn("Amendment rejected",
		"request_id", req.ID,
		"task_id", req.TaskID,
		"type", req.Type,
		"reason", req.Reason,
	)
}

// handlePairSessionCreated is called when a new pair session is created.
// It logs the event and prepares for the pair-driven scheduling loop.
func (o *Orchestrator) handlePairSessionCreated(_ context.Context, msg *models.BusMessage) {
	var event struct {
		TaskID    string   `json:"task_id"`
		SessionID string   `json:"session_id"`
		Actor     string   `json:"actor"`
		Reviewer  string   `json:"reviewer"`
		MaxRounds int      `json:"max_rounds"`
		Criteria  []string `json:"criteria"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse pair session created event", "error", err)
		return
	}

	o.logger.Info("Pair session created",
		KeyTaskID, event.TaskID,
		"session_id", event.SessionID,
		"actor", event.Actor,
		"reviewer", event.Reviewer,
		"max_rounds", event.MaxRounds,
		"criteria_count", len(event.Criteria),
	)
}

// handlePairConverged is called when a pair session converges (all criteria satisfied).
func (o *Orchestrator) handlePairConverged(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		TaskID    string `json:"task_id"`
		Rounds    int    `json:"rounds"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse pair converged event", "error", err)
		return
	}

	o.logger.Info("Pair session converged",
		"session_id", event.SessionID,
		KeyTaskID, event.TaskID,
		"rounds", event.Rounds,
	)
}

// handlePairExhausted is called when a pair session reaches max rounds without convergence.
func (o *Orchestrator) handlePairExhausted(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		TaskID    string `json:"task_id"`
		Rounds    int    `json:"rounds"`
		MaxRounds int    `json:"max_rounds"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse pair exhausted event", "error", err)
		return
	}

	o.logger.Warn("Pair session exhausted without convergence",
		"session_id", event.SessionID,
		KeyTaskID, event.TaskID,
		"rounds", event.Rounds,
		"max_rounds", event.MaxRounds,
	)
}

// handlePairRoundFailed is called when a pair session round fails.
func (o *Orchestrator) handlePairRoundFailed(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		TaskID    string `json:"task_id"`
		Round     int    `json:"round"`
		Phase     string `json:"phase"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse pair round failed event", "error", err)
		return
	}

	o.logger.Error("Pair session round failed",
		"session_id", event.SessionID,
		KeyTaskID, event.TaskID,
		"round", event.Round,
		"phase", event.Phase,
		"error", event.Error,
	)
}

// handleCollabSessionCreated handles collaboration session creation events.
func (o *Orchestrator) handleCollabSessionCreated(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID    string   `json:"session_id"`
		Mode         string   `json:"mode"`
		Participants []string `json:"participants"`
		TaskID       string   `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration session created event", "error", err)
		return
	}
	if o.collaborationEngine != nil {
		o.logger.Info("Collaboration session created",
			"session_id", event.SessionID,
			"mode", event.Mode,
			"participants", event.Participants,
			KeyTaskID, event.TaskID,
		)
	}
}

// handleCollabConsensus handles collaboration consensus reached events.
func (o *Orchestrator) handleCollabConsensus(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		Turns     int    `json:"turns"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration consensus event", "error", err)
		return
	}
	o.logger.Info("Collaboration consensus reached",
		"session_id", event.SessionID,
		"turns", event.Turns,
	)
}

// handleCollabDivergence handles collaboration divergence events.
func (o *Orchestrator) handleCollabDivergence(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration divergence event", "error", err)
		return
	}
	o.logger.Warn("Collaboration divergence detected",
		"session_id", event.SessionID,
	)
}

// handleCollabResult handles collaboration result events.
func (o *Orchestrator) handleCollabResult(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		State     string `json:"state"`
		TurnCount int    `json:"turn_count"`
		Workspace string `json:"workspace,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration result event", "error", err)
		return
	}
	o.logger.Info("Collaboration result",
		"session_id", event.SessionID,
		"state", event.State,
		"turns", event.TurnCount,
	)
}

// handleCollabError handles collaboration error events.
func (o *Orchestrator) handleCollabError(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		Error     string `json:"error"`
		Phase     string `json:"phase,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration error event", "error", err)
		return
	}
	o.logger.Error("Collaboration error",
		"session_id", event.SessionID,
		"phase", event.Phase,
		"error", event.Error,
	)
}

// handleCollabRequested handles agent-initiated collaboration request events.
func (o *Orchestrator) handleCollabRequested(_ context.Context, msg *models.BusMessage) {
	var event struct {
		ParentSessionID string   `json:"parent_session_id"`
		SessionID       string   `json:"session_id"`
		Mode            string   `json:"mode"`
		TaskDescription string   `json:"task_description"`
		PreferredAgents []string `json:"preferred_agents"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse collaboration requested event", "error", err)
		return
	}
	o.logger.Info("Collaboration requested by agent",
		"parent_session_id", event.ParentSessionID,
		"session_id", event.SessionID,
		"mode", event.Mode,
		"preferred_agents", event.PreferredAgents,
	)
}

// handleTeamResult handles team completion events published by the TeamOrchestrator.
func (o *Orchestrator) handleTeamResult(_ context.Context, msg *models.BusMessage) {
	var event TeamSessionState
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse team result event", "error", err)
		return
	}

	o.logger.Info("Team session completed",
		"session_id", event.SessionID,
		KeyTaskID, event.TaskID,
		"lead", event.LeadAgent,
		"phase", event.Phase,
		"members", len(event.Roster),
	)
}

// handleTeamError handles team error events published by the TeamOrchestrator.
func (o *Orchestrator) handleTeamError(_ context.Context, msg *models.BusMessage) {
	var event struct {
		SessionID string `json:"session_id"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Error("Failed to parse team error event", "error", err)
		return
	}

	o.logger.Error("Team session error",
		"session_id", event.SessionID,
		"error", event.Error,
	)
}

// handleToolExecutionComplete handles tool execution complete events to trigger reflection.
// When the reflection engine is configured and a file edit was executed, this handler
// runs the reflection loop to automatically fix lint/test errors.
func (o *Orchestrator) handleToolExecutionComplete(ctx context.Context, msg *models.BusMessage) {
	if o.reflectionEngine == nil {
		return
	}

	var event struct {
		ToolCallID string `json:"tool_call_id"`
		ToolName   string `json:"tool_name"`
		Success    bool   `json:"success"`
		// ConversationID is the accounting session id carried by
		// tool.execution.complete (executor.go publishToolComplete); it
		// threads the reflection LLM call's task scope (bughunt 2026-10-19
		// M6: the engine is a daemon singleton, so scope must ride the
		// call, never a wired provider).
		ConversationID string `json:"conversation_id,omitempty"`
		// EditedFiles contains file paths that were modified by the tool
		EditedFiles []string `json:"edited_files,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		o.logger.Debug("Failed to parse tool execution complete event", "error", err)
		return
	}

	// Only trigger reflection for file edit operations
	if event.ToolName != "file_edit" || !event.Success {
		return
	}

	o.logger.Info("File edit completed, running reflection loop",
		"tool_call_id", event.ToolCallID,
		"edited_files", len(event.EditedFiles),
	)

	// Run reflection in a goroutine to not block the message bus.
	// Detach from the orchestrator's cancel context so reflection is not
	// aborted by orchestrator shutdown (S1-11).
	o.wg.Go(func() {
		reflectCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		// Thread the event's accounting session id as the reflection
		// call's task scope (bughunt 2026-10-19 M6): resolveCallScope
		// inside ReflectionEngine prefers these per-call options over any
		// wired provider, so the singleton engine's LLM calls carry the
		// right affinity header + budget scope. Empty id = no scope (the
		// engine falls back to its provider, normally nil).
		if event.ConversationID != "" {
			reflectCtx = WithScopeOptions(reflectCtx, []llm.ChatOption{llm.WithTaskScope("", event.ConversationID)})
		}
		result, err := o.reflectionEngine.RunReflection(reflectCtx, event.EditedFiles)
		if err != nil {
			o.logger.Error("Reflection failed",
				"tool_call_id", event.ToolCallID,
				"error", err,
			)
			return
		}

		// If a pending fix was generated, apply it to the files and re-run reflection
		if result.PendingFix != nil {
			o.logger.Info("Applying pending reflection fix",
				"tool_call_id", event.ToolCallID,
				"files", len(result.PendingFix.Files),
				"fix_length", len(result.PendingFix.FixText),
			)

			// Apply the fix to the target files
			appliedFiles := o.applyFix(reflectCtx, result.PendingFix)
			if len(appliedFiles) > 0 {
				o.logger.Info("Fix applied, re-running reflection",
					"tool_call_id", event.ToolCallID,
					"applied_to", len(appliedFiles),
				)

				// Re-run reflection on the applied fix to check for remaining errors
				retryResult, err := o.reflectionEngine.RunReflection(reflectCtx, appliedFiles)
				if err != nil {
					o.logger.Warn("Reflection re-check failed",
						"tool_call_id", event.ToolCallID,
						"error", err,
					)
				} else {
					// Merge retry results into the main result
					result.LintErrors = append(result.LintErrors, retryResult.LintErrors...)
					result.TestFailures = append(result.TestFailures, retryResult.TestFailures...)
					if retryResult.PendingFix != nil {
						// Still has issues - apply again (single retry pass to avoid infinite loop)
						o.logger.Info("Second fix pending, applying fix attempt",
							"tool_call_id", event.ToolCallID,
							"iteration", result.Iterations+1,
						)
						appliedFiles = o.applyFix(reflectCtx, retryResult.PendingFix)
						result.PendingFix = retryResult.PendingFix
						if len(appliedFiles) > 0 {
							o.logger.Info("Second fix applied",
								"tool_call_id", event.ToolCallID,
								"files", len(appliedFiles),
							)
						}
					}
					result.Fixed = retryResult.Fixed
					result.Iterations += retryResult.Iterations
					result.FinalMessage = retryResult.FinalMessage
					if retryResult.GaveUp {
						result.GaveUp = retryResult.GaveUp
					}
				}
			} else {
				o.logger.Warn("Failed to apply reflection fix to any files",
					"tool_call_id", event.ToolCallID,
				)
			}
		}

		// Log the outcomes
		if result.Fixed {
			o.logger.Info("Reflection completed successfully",
				"tool_call_id", event.ToolCallID,
				"iterations", result.Iterations,
				"message", result.FinalMessage,
			)
		} else if result.GaveUp {
			o.logger.Warn("Reflection gave up after applying fixes",
				"tool_call_id", event.ToolCallID,
				"iterations", result.Iterations,
				"lint_errors", len(result.LintErrors),
				"test_failures", len(result.TestFailures),
				"message", result.FinalMessage,
			)
			// Publish a notification event so other components know about the reflection outcome
			o.publishReflectionEvent(reflectCtx, event.ToolCallID, "reflection_gave_up", result)
		} else {
			o.logger.Debug("Reflection completed with no errors",
				"tool_call_id", event.ToolCallID,
				"iterations", result.Iterations,
			)
		}
	})
}

// handleContextCompressed handles llm.context_compressed bus events.
//
// This is the reactive re-chunking hook (Plan C+F Task 8, Piece 5). When the
// ContextFirewall compresses a step's context, this handler logs the event so
// that future iterations can use it as a signal to pre-split similar steps via
// chunkToExecutorCapacity.
//
// MVP behavior: log only. Actual re-chunking is deferred — the proactive
// chunking implemented in Task 4 covers the common case. The subscription is
// forward-looking: no component currently publishes to "llm.context_compressed"
// (ContextFirewall.Stats exposes counters but does not emit bus events yet).
// When a publisher is added, this handler will activate automatically.
//
// The handler is nil-safe against malformed payloads and missing fields.
func (o *Orchestrator) handleContextCompressed(_ context.Context, msg *models.BusMessage) {
	var data struct {
		TaskID string `json:"task_id"`
		StepID string `json:"step_id"`
	}
	if err := json.Unmarshal(msg.Payload, &data); err != nil {
		o.logger.Debug("Failed to parse context_compressed event", "error", err)
		return
	}
	if data.TaskID == "" {
		// No task context — nothing actionable.
		return
	}
	o.logger.Info("Context compressed for step; flagging for potential re-chunking",
		"task_id", data.TaskID,
		"step_id", data.StepID,
	)
	// Future: re-run chunkToExecutorCapacity for subsequent steps.
	// For now: log only — chunking is proactive in Task 4.
}

// applyFix writes the LLM's proposed fix text to the target files.
// It extracts code from markdown code blocks if present, or writes the
// raw content. Returns the list of files that were successfully written.
func (o *Orchestrator) applyFix(ctx context.Context, fix *FixAttempt) []string {
	if fix == nil || fix.FixText == "" {
		return nil
	}

	// Extract per-file code blocks from markdown.
	blocks := extractCodeBlocksFromMarkdown(fix.FixText)

	var applied []string
	for _, file := range fix.Files {
		// Resolve relative paths
		resolved := file
		if !filepath.IsAbs(file) {
			// Try current working directory first
			if abs, err := filepath.Abs(file); err == nil {
				if _, err2 := os.Stat(abs); err2 == nil {
					resolved = abs
				}
			}
		}

		// Check path against fence before writing
		if o.fenceChecker != nil {
			if err := o.fenceChecker.CheckPath(resolved, "write"); err != nil {
				o.logger.Warn("reflection fix blocked by path fence", "path", resolved, "error", err)
				continue
			}
		}

		// Verify file exists before writing
		if _, err := os.Stat(resolved); err != nil {
			o.logger.Debug("Skipping fix application - file not found",
				"file", resolved,
			)
			continue
		}

		// Look up content for this file.
		var content string
		if len(blocks) > 0 {
			// Try full path match first, then basename.
			if c, ok := blocks[file]; ok {
				content = c
			} else if c, ok := blocks[filepath.Base(file)]; ok {
				content = c
			} else if c, ok := blocks[resolved]; ok {
				content = c
			} else if c, ok := blocks[""]; ok {
				// Fallback: unannotated single block.
				content = c
			}
		}
		if content == "" {
			// No matching code block — skip this file rather than
			// overwriting it with raw LLM prose.
			o.logger.Warn("Skipping fix — no matching code block for file",
				"file", resolved,
				"blocks_available", len(blocks),
			)
			continue
		}

		// Write atomically: write to temp file first, then rename
		dir := filepath.Dir(resolved)
		tmpFile, err := os.CreateTemp(dir, ".meept-fix-*.tmp")
		if err != nil {
			o.logger.Warn("Failed to create temp file for atomic write",
				"file", resolved,
				"error", err,
			)
			continue
		}
		tmpPath := tmpFile.Name()
		if _, err := tmpFile.WriteString(content); err != nil {
			tmpFile.Close()
			os.Remove(tmpPath)
			o.logger.Warn("Failed to write content to temp file",
				"file", resolved,
				"error", err,
			)
			continue
		}
		if err := tmpFile.Chmod(0644); err != nil {
			tmpFile.Close()
			os.Remove(tmpPath)
			o.logger.Warn("Failed to set permissions on temp file",
				"file", resolved,
				"error", err,
			)
			continue
		}
		if err := tmpFile.Close(); err != nil {
			os.Remove(tmpPath)
			o.logger.Warn("Failed to close temp file",
				"file", resolved,
				"error", err,
			)
			continue
		}
		if err := os.Rename(tmpPath, resolved); err != nil {
			os.Remove(tmpPath)
			o.logger.Warn("Failed to rename temp file to target",
				"file", resolved,
				"error", err,
			)
			continue
		}

		o.logger.Info("Applied fix to file",
			"file", resolved,
			"content_length", len(content),
		)
		applied = append(applied, resolved)
	}

	return applied
}

// extractCodeBlocksFromMarkdown parses ALL ``` code blocks from markdown.
// It looks for file path annotations preceding each block:
//   - "// File: path/to/file.go"
//   - "## path/to/file.go"
//   - "path/to/file.go:"
//
// Blocks with no annotation are stored under the empty key "".
// Returns a map of filepath -> code content.
func extractCodeBlocksFromMarkdown(markdown string) map[string]string {
	blocks := make(map[string]string)

	// Pattern matches an optional file annotation line, followed by ```...```.
	// Captures: (1) optional file path, (2) optional language specifier, (3) code content.
	re := regexp.MustCompile("(?m)(?:^(?://|##)\\s*[Ff]ile:?\\s*([^\\n]+)\\n|^(\\S[^:]+):\\n)?```(?:\\w+)?\\n(.*?)\\n?```")

	matches := re.FindAllStringSubmatch(markdown, -1)
	if matches == nil {
		return blocks
	}

	for _, match := range matches {
		var filePath string
		var code string

		// match[1] = file path from "// File: ..." or "## File: ..."
		// match[2] = file path from "path/to/file.go:" pattern
		// match[3] = code content
		if len(match) > 1 && strings.TrimSpace(match[1]) != "" {
			filePath = strings.TrimSpace(match[1])
		} else if len(match) > 2 && strings.TrimSpace(match[2]) != "" {
			filePath = strings.TrimSpace(match[2])
		}
		if len(match) > 3 {
			code = match[3]
		}

		if code == "" {
			continue
		}

		if filePath == "" {
			blocks[""] = code
		} else {
			blocks[filePath] = code
		}
	}

	return blocks
}

// publishReflectionEvent publishes a bus event about reflection results
// so other components (like the agent loop) are aware of the outcome.
func (o *Orchestrator) publishReflectionEvent(ctx context.Context, toolCallID, phase string, result *ReflectionResult) {
	if o.bus == nil {
		return
	}

	payload := map[string]any{
		"tool_call_id":  toolCallID,
		"phase":         phase,
		"fixed":         result.Fixed,
		"gave_up":       result.GaveUp,
		"iterations":    result.Iterations,
		"message":       result.FinalMessage,
		"lint_errors":   len(result.LintErrors),
		"test_failures": len(result.TestFailures),
	}

	if result.PendingFix != nil {
		payload["pending_fix"] = map[string]any{
			"prompt":     result.PendingFix.Prompt,
			"fix_length": len(result.PendingFix.FixText),
			"files":      result.PendingFix.Files,
		}
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "orchestrator", payload)
	if err != nil {
		o.logger.Warn("Failed to create reflection event", "error", err)
		return
	}
	o.bus.Publish("reflection.complete", msg)
}

// GenerateRepoMap creates a repository map for context enrichment.
// chatFiles are the files actively being discussed in the conversation.
// mentionedIdentifiers are identifiers (functions, types, etc.) from the conversation.
func (o *Orchestrator) GenerateRepoMap(ctx context.Context, chatFiles, mentionedIdentifiers []string) (*repomap.RenderedMap, error) {
	if o.repoMapGen == nil {
		// Documented contract: no repo-map generator wired (config off)
		// means "feature unavailable", not an error — callers treat
		// (nil, nil) as enrichment skipped.
		return nil, nil //nolint:nilnil // nil result is the documented "generator not wired" contract
	}
	return o.repoMapGen.Generate(ctx, chatFiles, mentionedIdentifiers)
}

// generateHandoff calls the classifier LLM with the handoff.md template,
// passing a conversation excerpt from the completed step. Returns a structured
// StepHandoff that downstream steps can consume without seeing the full
// conversation history.
func (o *Orchestrator) generateHandoff(ctx context.Context, step *task.TaskStep, conv *Conversation) (*StepHandoff, error) {
	if o.templateReg == nil {
		return nil, fmt.Errorf("template registry not wired")
	}
	var messages []llm.ChatMessage
	if conv != nil {
		messages = conv.GetMessages()
	}
	excerpt := buildConversationExcerpt(messages)
	prompt, err := o.templateReg.render("orchestrator/handoff.md", map[string]any{
		"StepDescription":     step.Description,
		"ToolHint":            step.ToolHint,
		"ConversationExcerpt": excerpt,
	})
	if err != nil {
		return nil, fmt.Errorf("render handoff template: %w", err)
	}
	if o.registry == nil {
		return nil, fmt.Errorf("agent registry not wired")
	}
	classifier, err := o.registry.Get(config.AgentIDChat)
	if err != nil {
		return nil, fmt.Errorf("classifier agent unavailable: %w", err)
	}
	handoffCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conversationID := fmt.Sprintf("handoff-%s-%s", step.TaskID, step.ID)
	output, err := classifier.RunOnce(handoffCtx, prompt, conversationID)
	if err != nil {
		return nil, fmt.Errorf("handoff LLM call failed: %w", err)
	}
	return parseHandoffJSON(output)
}

// buildConversationExcerpt extracts assistant + tool messages and returns a
// markdown-formatted string suitable for the handoff LLM prompt. User and
// system messages are excluded — they don't contribute to the step-completion
// summary.
func buildConversationExcerpt(messages []llm.ChatMessage) string {
	if len(messages) == 0 {
		return ""
	}
	var sb strings.Builder
	const maxMsgLen = 500
	for _, m := range messages {
		content := m.Content
		if len(content) > maxMsgLen {
			content = content[:maxMsgLen] + "..."
		}
		switch m.Role {
		case llm.RoleAssistant:
			sb.WriteString("ASSISTANT: " + content + "\n")
		case llm.RoleTool:
			toolName := m.Name
			if toolName == "" {
				toolName = "unknown"
			}
			fmt.Fprintf(&sb, "TOOL[%s]: %s\n", toolName, content)
		}
	}
	return sb.String()
}

// HandoffPropagator returns the callback that the TacticalScheduler invokes
// on step completion. When non-nil, it replaces the legacy 500-char
// truncation path with structured handoff propagation. Exposed so the daemon
// can wire it via `tactical.SetHandoffPropagator(orchestrator.HandoffPropagator())`.
// Returns nil if the orchestrator was not constructed with the handoff
// dependencies (templateReg, registry) — callers should nil-check.
func (o *Orchestrator) HandoffPropagator() func(ctx context.Context, completedStep *task.TaskStep) error {
	if o.templateReg == nil || o.registry == nil {
		return nil
	}
	return o.propagateHandoffToDependents
}

// propagateHandoffToDependents generates a structured StepHandoff for the
// completed step and injects its markdown rendering into dependent (ready)
// steps' AccumulatedContext. Falls back to the legacy truncation path when
// the handoff LLM call fails or required deps are missing.
func (o *Orchestrator) propagateHandoffToDependents(ctx context.Context, completedStep *task.TaskStep) error {
	if o.stepStore == nil {
		return nil
	}
	readySteps, err := o.stepStore.GetReadySteps(completedStep.TaskID)
	if err != nil {
		return fmt.Errorf("get ready steps: %w", err)
	}
	if len(readySteps) == 0 {
		return nil
	}

	// If handoff dependencies are not wired, fall back to legacy.
	if o.templateReg == nil || o.registry == nil || o.tactical == nil {
		return o.legacyPropagate(ctx, completedStep)
	}

	// Look up the conversation from the task-scoped loop that ran the step.
	// Must use GetForTask with the step's TaskID, not the default Get()
	// shim, because the step was executed by a per-task agent loop created
	// via GetForTask(agentID, step.TaskID).
	loop, err := o.registry.GetForTask(completedStep.AgentID, completedStep.TaskID)
	if err != nil {
		o.logger.Warn("Handoff: agent loop unavailable; falling back to legacy",
			"step_id", completedStep.ID, "agent_id", completedStep.AgentID, "error", err)
		return o.legacyPropagate(ctx, completedStep)
	}
	var conv *Conversation
	if completedStep.ConversationID != "" {
		conv = loop.GetConversation(completedStep.ConversationID)
	}

	// Generate handoff
	h, err := o.generateHandoff(ctx, completedStep, conv)
	if err != nil {
		o.logger.Warn("Handoff generation failed; falling back to legacy truncation",
			"step_id", completedStep.ID, "error", err)
		return o.legacyPropagate(ctx, completedStep)
	}

	// Render as markdown and inject into each ready step. Context isolation
	// (leaf 10): dependents receive the structured handoff brief produced
	// through BuildSpawnContext under the artifact_only default — never the
	// completed step's raw conversation transcript.
	handoffMD := h.RenderMarkdown()
	spawn := BuildSpawnContext(IsolationArtifactOnly, handoffMD, nil, nil, nil)
	for _, dep := range readySteps {
		dep.AppendToContext(RenderSpawnContext(spawn))
		for _, ref := range completedStep.MemoryRefs {
			dep.AddMemoryRef(ref)
		}
		if err := o.stepStore.Update(dep); err != nil {
			o.logger.Error("Failed to update dependent step",
				"step_id", dep.ID, "error", err)
		}
	}

	// Record produced artifacts (phase-level gating comes from
	// Plan C+F's checkPhaseReady).
	if o.artifacts != nil {
		for _, a := range h.Artifacts {
			o.artifacts.Add(a, completedStep.ID)
		}
	}

	o.logger.Info("Propagated structured handoff to ready steps",
		"step_id", completedStep.ID,
		"ready_steps", len(readySteps),
	)
	return nil
}

// legacyPropagate delegates to the deprecated legacy truncation path on the
// tactical scheduler. It is a no-op (returns nil) when tactical is nil.
func (o *Orchestrator) legacyPropagate(ctx context.Context, completedStep *task.TaskStep) error {
	if o.tactical == nil {
		return nil
	}
	return o.tactical.propagateContextToNextStepsLegacy(ctx, completedStep)
}
