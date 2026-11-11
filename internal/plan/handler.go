package plan

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

// PlanHandler subscribes to task events and routes progress to PlanManager.
type PlanHandler struct {
	manager *PlanManager
	bus     *bus.MessageBus
	logger  *slog.Logger
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewPlanHandler creates a new PlanHandler.
func NewPlanHandler(manager *PlanManager, bus *bus.MessageBus, logger *slog.Logger) *PlanHandler {
	return &PlanHandler{
		manager: manager,
		bus:     bus,
		logger:  logger,
	}
}

// Start subscribes to task events and begins routing progress to PlanManager.
func (h *PlanHandler) Start(ctx context.Context) error {
	ctx, h.cancel = context.WithCancel(ctx)

	topics := map[string]func(context.Context, *models.BusMessage){
		"task.step_completed": h.handleStepCompleted,
		"task.step_failed":    h.handleStepFailed,
		"task.completed":      h.handleTaskCompleted,
	}

	for topic, handler := range topics {
		sub := h.bus.Subscribe("plan-handler-"+topic, topic)
		h.wg.Add(1)
		go h.runSubscription(ctx, sub, handler)
	}

	h.logger.Info("plan handler started")
	return nil
}

// Stop cancels all subscriptions and waits for goroutines to finish.
func (h *PlanHandler) Stop() {
	if h.cancel != nil {
		h.cancel()
	}
	h.wg.Wait()
}

// runSubscription drains a subscriber channel, dispatching each message to the
// provided handler until the context is cancelled or the channel is closed.
func (h *PlanHandler) runSubscription(ctx context.Context, sub *bus.Subscriber, handler func(context.Context, *models.BusMessage)) {
	defer h.wg.Done()
	defer h.bus.Unsubscribe(sub)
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

func (h *PlanHandler) handleStepCompleted(ctx context.Context, msg *models.BusMessage) {
	var payload struct {
		TaskID string `json:"task_id"`
		StepID string `json:"step_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("plan handler: failed to parse step completed event", "error", err)
		return
	}
	// Retry transient (SQLite busy/locked) errors with exponential backoff
	// before giving up and logging (S2-16).
	h.retryOnTransientDBError(ctx, "step completed", payload.TaskID, func() error {
		return h.manager.OnStepCompleted(ctx, payload.TaskID, payload.StepID)
	})
}

// handleStepFailed routes a task.step_failed event (the tactical scheduler's
// per-step terminal-failure publish — statemachine-remediation follow-on to
// a94995c8) to PlanManager.OnStepFailed, the PhaseFailed writer (audit M-6).
// Same payload decode and same transient-DB retry shape as
// handleStepCompleted.
func (h *PlanHandler) handleStepFailed(ctx context.Context, msg *models.BusMessage) {
	var payload struct {
		TaskID string `json:"task_id"`
		StepID string `json:"step_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("plan handler: failed to parse step failed event", "error", err)
		return
	}
	h.retryOnTransientDBError(ctx, "step failed", payload.TaskID, func() error {
		return h.manager.OnStepFailed(ctx, payload.TaskID, payload.StepID)
	})
}

// retryOnTransientDBError runs op with the S2-16 exponential backoff
// (50/100/200ms) on transient SQLite errors, logging the final error under
// the given description once it gives up. Shared by the step-completed and
// step-failed handlers so both seam halves keep the identical retry shape.
func (h *PlanHandler) retryOnTransientDBError(ctx context.Context, desc, taskID string, op func() error) {
	backoffs := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond}
	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		err := op()
		if err == nil {
			return
		}
		lastErr = err
		if !isTransientDBError(err) {
			break
		}
		if attempt < len(backoffs) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoffs[attempt]):
			}
		}
	}
	if lastErr != nil {
		h.logger.Error("plan handler: failed to process "+desc,
			"task_id", taskID, "error", lastErr)
	}
}

// isTransientDBError reports whether err is a transient SQLite error worth retrying.
func isTransientDBError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "SQLITE_BUSY")
}

func (h *PlanHandler) handleTaskCompleted(ctx context.Context, msg *models.BusMessage) {
	var payload struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("plan handler: failed to parse task completed event", "error", err)
		return
	}
	// Status-aware completion (bughunt 2026-11-10 B1): the tactical
	// scheduler's honest-completion payload stamps status "failed" on a
	// task whose steps errored; passing it through lets OnTaskCompleted
	// fail the phase instead of stamping a false PhaseCompleted over it.
	if err := h.manager.OnTaskCompleted(ctx, payload.TaskID, payload.Status); err != nil {
		h.logger.Error("plan handler: failed to process task completed", "task_id", payload.TaskID, "error", err)
	}
}
