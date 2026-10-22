package agent

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// EscalationConfig holds configuration for the escalation manager.
type EscalationConfig struct {
	// Enabled turns on escalation handling
	Enabled bool
	// MaxEscalationLevels is the maximum re-planning levels before human notification (default: 3)
	MaxEscalationLevels int
	// NotificationTopic is the bus topic for human intervention notifications
	NotificationTopic string
}

// DefaultEscalationConfig returns sensible defaults.
func DefaultEscalationConfig() EscalationConfig {
	return EscalationConfig{
		Enabled:             true,
		MaxEscalationLevels: 3,
		NotificationTopic:   "escalation.human_intervention",
	}
}

// FailureContext captures failure details for re-planning.
type FailureContext struct {
	TaskID       string    `json:"task_id"`
	StepID       string    `json:"step_id"`
	AgentID      string    `json:"agent_id"`
	Error        string    `json:"error"`
	Stage        string    `json:"stage"` // which stage failed
	RetryCount   int       `json:"retry_count"`
	PartialState string    `json:"partial_state,omitempty"`
	Timestamp    time.Time `json:"timestamp"`
}

// EscalationLevel tracks escalation history for a task.
type EscalationLevel struct {
	TaskID       string    `json:"task_id"`
	Level        int       `json:"level"`
	Reason       string    `json:"reason"`
	OriginalTask string    `json:"original_task"`
	FirstFailure string    `json:"first_failure,omitempty"`
	ReplanResult string    `json:"replan_result,omitempty"`
	Timestamp    time.Time `json:"timestamp"`
	Seq          uint64    `json:"seq"` // Monotonic ordering tiebreaker (S1-8)
}

// EscalationManager handles task escalation and re-planning when tasks fail.
type EscalationManager struct {
	mu        sync.RWMutex
	config    EscalationConfig
	planner   *StrategicPlanner
	taskStore *task.Store
	stepStore *task.StepStore
	bus       *bus.MessageBus
	logger    *slog.Logger

	// Track escalation levels per task
	escalations map[string]*EscalationLevel // taskID -> current level

	// seq is a monotonic counter providing ordering that survives NTP
	// clock adjustments (S1-8). Accessed atomically.
	seq atomic.Uint64
}

// EscalationManagerConfig holds configuration for creating an EscalationManager.
type EscalationManagerConfig struct {
	Config    EscalationConfig
	Planner   *StrategicPlanner
	TaskStore *task.Store
	// StepStore is optional; when set it supplies the failed-step errors
	// for the failure-aware replan context (issue #58 capability 2).
	StepStore *task.StepStore
	Bus       *bus.MessageBus
	Logger    *slog.Logger
}

// NewEscalationManager creates a new escalation manager.
func NewEscalationManager(cfg EscalationManagerConfig) *EscalationManager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Config.NotificationTopic == "" {
		cfg.Config.NotificationTopic = "escalation.human_intervention"
	}

	return &EscalationManager{
		config:      cfg.Config,
		planner:     cfg.Planner,
		taskStore:   cfg.TaskStore,
		stepStore:   cfg.StepStore,
		bus:         cfg.Bus,
		logger:      cfg.Logger.With("component", "escalation-manager"),
		escalations: make(map[string]*EscalationLevel),
	}
}

// buildReplanFailureContext renders the "## Previous attempt failed" block
// from the task's failed steps (issue #58 capability 2). Each entry carries
// the step description, executing agent, and bounded error text so the
// replan prompt shows the CONCRETE failure — tool/args/error — not just the
// digest's one-line reason. Returns "" when the step store is nil or the
// task has no failed steps, in which case no block is attached.
func (em *EscalationManager) buildReplanFailureContext(taskID string) string {
	if em.stepStore == nil {
		return ""
	}
	steps, err := em.stepStore.ListByTaskID(taskID)
	if err != nil {
		em.logger.Error("Failed to list steps for replan failure context",
			"task_id", taskID,
			"error", err,
		)
		return ""
	}
	var failures []stepFailure
	for _, s := range steps {
		if s == nil || s.State != task.StepFailed {
			continue
		}
		failures = append(failures, stepFailure{
			Description: s.Description,
			Agent:       s.AgentID,
			Error:       s.Result,
		})
	}
	return buildFailureBlock(failures)
}

// Escalate triggers re-planning for a failed task.
// It checks the current escalation level and either re-plans into smaller tasks
// or notifies for human intervention if the max level has been reached.
func (em *EscalationManager) Escalate(ctx context.Context, failure FailureContext) error {
	if !em.config.Enabled {
		em.logger.Debug("Escalation disabled, ignoring failure",
			"task_id", failure.TaskID,
			"error", failure.Error,
		)
		return nil
	}

	// Fast path: check map under lock
	em.mu.Lock()
	level, exists := em.escalations[failure.TaskID]
	em.mu.Unlock()

	if !exists {
		// Query task store WITHOUT holding the lock
		originalTaskDesc := ""
		var originalTask *task.Task
		if em.taskStore != nil {
			if t, err := em.taskStore.GetByID(failure.TaskID); err == nil && t != nil {
				originalTaskDesc = t.Description
				originalTask = t
			}
		}

		// Re-acquire lock and handle TOCTOU (another goroutine may have inserted first)
		em.mu.Lock()
		if existing, ok := em.escalations[failure.TaskID]; ok {
			level = existing
		} else {
			level = &EscalationLevel{
				TaskID:       failure.TaskID,
				Level:        0,
				OriginalTask: originalTaskDesc,
				FirstFailure: failure.Error,
				Timestamp:    time.Now(),
				Seq:          em.seq.Add(1),
			}
			em.escalations[failure.TaskID] = level
		}
		level.Level++
		level.Reason = failure.Error
		level.Timestamp = time.Now()
		currentLevel := level.Level
		em.mu.Unlock()

		// Tiered-iteration leaf 01: record the level on task metadata so
		// replan sites (triggerReplan here, ReplanFailedTask in the
		// orchestrator path) read the same single source of truth — the
		// in-memory map does not survive a daemon restart.
		if originalTask != nil {
			if err := writeEscalationLevelToTask(em.taskStore, originalTask, currentLevel); err != nil {
				em.logger.Warn("Failed to persist escalation level on task metadata",
					"task_id", failure.TaskID, "level", currentLevel, "error", err,
				)
			}
		}

		em.logger.Info("Escalating task",
			"task_id", failure.TaskID,
			"step_id", failure.StepID,
			"agent_id", failure.AgentID,
			"level", currentLevel,
			"max_levels", em.config.MaxEscalationLevels,
			"error", failure.Error,
		)

		// Check if max escalation reached
		if currentLevel >= em.config.MaxEscalationLevels {
			em.logger.Warn("Max escalation level reached, requesting human intervention",
				"task_id", failure.TaskID,
				"level", currentLevel,
			)
			return em.notifyHumanIntervention(ctx, failure, currentLevel)
		}

		// Attempt re-planning
		return em.triggerReplan(ctx, failure, currentLevel)
	}

	// Existing entry: take lock, increment, release
	em.mu.Lock()
	level.Level++
	level.Reason = failure.Error
	level.Timestamp = time.Now()
	currentLevel := level.Level
	em.mu.Unlock()

	// Tiered-iteration leaf 01: keep the task-metadata level current in
	// this branch too — a daemon restart between escalations must not
	// reset the count (single source of truth decision).
	if em.taskStore != nil {
		if t, err := em.taskStore.GetByID(failure.TaskID); err == nil && t != nil {
			if err := writeEscalationLevelToTask(em.taskStore, t, currentLevel); err != nil {
				em.logger.Warn("Failed to persist escalation level on task metadata",
					"task_id", failure.TaskID, "level", currentLevel, "error", err,
				)
			}
		}
	}

	em.logger.Info("Escalating task",
		"task_id", failure.TaskID,
		"step_id", failure.StepID,
		"agent_id", failure.AgentID,
		"level", currentLevel,
		"max_levels", em.config.MaxEscalationLevels,
		"error", failure.Error,
	)

	// Check if max escalation reached
	if currentLevel >= em.config.MaxEscalationLevels {
		em.logger.Warn("Max escalation level reached, requesting human intervention",
			"task_id", failure.TaskID,
			"level", currentLevel,
		)
		return em.notifyHumanIntervention(ctx, failure, currentLevel)
	}

	// Attempt re-planning
	return em.triggerReplan(ctx, failure, currentLevel)
}

// EscalateForValidation triggers escalation specifically for validation failures.
// Validation failures get a dedicated escalation path with more context.
func (em *EscalationManager) EscalateForValidation(ctx context.Context, failure FailureContext, validationLoops int) error {
	if !em.config.Enabled {
		return nil
	}

	em.logger.Info("Escalating validation failure",
		"task_id", failure.TaskID,
		"step_id", failure.StepID,
		"validation_loops", validationLoops,
		"error", failure.Error,
	)

	// For validation failures, we always try re-planning first
	// since the work was partially done but didn't meet validation criteria
	return em.Escalate(ctx, failure)
}

// GetEscalationLevel returns the current escalation level for a task.
func (em *EscalationManager) GetEscalationLevel(taskID string) int {
	em.mu.RLock()
	defer em.mu.RUnlock()

	if level, ok := em.escalations[taskID]; ok {
		return level.Level
	}
	return 0
}

// ClearEscalation removes escalation tracking for a completed task.
func (em *EscalationManager) ClearEscalation(taskID string) {
	em.mu.Lock()
	defer em.mu.Unlock()
	delete(em.escalations, taskID)
}

// Cleanup removes escalation entries whose Timestamp is older than maxAge
// (S1-12). This prevents unbounded growth of the escalations map for
// abandoned or long-completed tasks. Callers should invoke this periodically
// (e.g. from a scheduler job); it is not auto-scheduled.
func (em *EscalationManager) Cleanup(maxAge time.Duration) {
	em.mu.Lock()
	defer em.mu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	for id, level := range em.escalations {
		if level.Timestamp.Before(cutoff) {
			delete(em.escalations, id)
		}
	}
}

// triggerReplan attempts to re-plan a failed task into smaller, more manageable steps.
func (em *EscalationManager) triggerReplan(ctx context.Context, failure FailureContext, level int) error {
	// Publish escalation event on the bus
	em.publishEscalationEvent(ctx, failure, level, "replan")

	// If we have a planner, attempt re-planning
	if em.planner == nil {
		em.logger.Warn("No planner available for re-planning, requesting human intervention",
			"task_id", failure.TaskID,
		)
		return em.notifyHumanIntervention(ctx, failure, level)
	}

	// Get original task description
	t, err := em.taskStore.GetByID(failure.TaskID)
	if err != nil || t == nil {
		return fmt.Errorf("failed to get task for re-planning: %w", err)
	}

	// Build a more constrained plan request. F-B4 (2026-09-18 e2e): the
	// raw failure.Error (the failing step's full result) used to be
	// interpolated here verbatim, growing each replan's prompt toward the
	// context limit across escalation levels. The bounded digest keeps the
	// planner's required shape — task, steps, one-line failure — under
	// replanDigestMaxChars.
	replanDescription := buildReplanDigest(
		t.Description,
		nil,
		nil,
		fmt.Sprintf("step '%s' failed: %s", failure.StepID, failure.Error),
	) + "\nPlease break this into smaller, more focused steps that avoid the previous failure."

	// Tiered-iteration leaf 01: the escalation level recorded on task
	// metadata is the single source of truth for the replan count.
	// triggerReplan also takes the `level` param, but the metadata read
	// keeps both replan sites symmetrical; on any mismatch the metadata
	// (freshly written by Escalate above) governs. 0 = unknown, never a
	// guessed count.
	req := PlanRequest{
		TaskID:        failure.TaskID,
		SessionID:     "",
		Input:         replanDescription,
		Intent:        string(IntentPlan),
		ReplanAttempt: replanAttemptFromTask(t),
		// Complexity signal (issue #58): a replan is never trivial — the
		// first attempt already failed, so downstream routing must treat
		// the request as at least TierStandard.
		IsReplan: true,
	}

	// Failure-aware replan context (issue #58 capability 2): the failing
	// step's concrete error text rides in SessionContext, which the
	// planner prompt already appends — no template changes. The step
	// store is the source of truth for failed steps (description, agent,
	// Result/error), bounded per step; empty when the store is nil or
	// lists nothing failed.
	req.SessionContext = em.buildReplanFailureContext(failure.TaskID)

	if err := em.planner.Plan(ctx, req); err != nil {
		em.logger.Error("Re-planning failed",
			"task_id", failure.TaskID,
			"level", level,
			"error", err,
		)
		return fmt.Errorf("re-planning failed: %w", err)
	}

	em.logger.Info("Re-planning succeeded",
		"task_id", failure.TaskID,
		"level", level,
	)

	return nil
}

// notifyHumanIntervention publishes a notification requesting human intervention.
func (em *EscalationManager) notifyHumanIntervention(ctx context.Context, failure FailureContext, level int) error {
	em.logger.Warn("Notifying for human intervention",
		"task_id", failure.TaskID,
		"level", level,
	)

	// Publish escalation event on the bus
	em.publishEscalationEvent(ctx, failure, level, "human_intervention")

	return nil
}

// publishEscalationEvent publishes an escalation event to the message bus.
func (em *EscalationManager) publishEscalationEvent(_ context.Context, failure FailureContext, level int, action string) {
	if em.bus == nil {
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "escalation-manager", map[string]any{
		KeyTaskID:                failure.TaskID,
		KeyStepID:                failure.StepID,
		KeyAgentID:               failure.AgentID,
		"level":                  level,
		"action":                 action,
		string(MessageTypeError): failure.Error,
		"timestamp":              time.Now().UTC(),
	})
	if err != nil {
		em.logger.Error("Failed to create escalation event", "error", err)
		return
	}

	topic := "escalation.event"
	em.bus.Publish(topic, msg)
	em.logger.Debug("Published escalation event",
		"topic", topic,
		"task_id", failure.TaskID,
		"level", level,
		"action", action,
	)
}
