package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// TaskService handles task operations.
type TaskService struct {
	registry *task.Registry
	// planLister is the optional IC2 goal_id -> plan join seam (same shape
	// task.Handler uses for task.list_extended). Nil leaves plan_id/
	// plan_name empty on every row.
	planLister task.PlanLister
	// sessionStore backs include_lineage ancestor expansion (session-
	// fidelity C-E2). Nil leaves include_lineage equivalent to false.
	sessionStore session.Store
	logger       *slog.Logger
}

// SetSessionStore wires the session store used by List's include_lineage
// ancestor walk. Nil is ignored.
func (s *TaskService) SetSessionStore(st session.Store) {
	if st != nil {
		s.sessionStore = st
	}
}

// NewTaskService creates a new task service.
func NewTaskService(reg *task.Registry) *TaskService {
	return &TaskService{registry: reg, logger: slog.Default()}
}

// SetLogger replaces the default logger. Nil is ignored (typed-nil guard per
// CLAUDE.md setter rules).
func (s *TaskService) SetLogger(l *slog.Logger) {
	if l == nil {
		return
	}
	s.logger = l
}

// SetPlanLister wires the batched plan lookup used to populate plan_id and
// plan_name on listed tasks (IC2, HTTP task list). Nil is ignored.
func (s *TaskService) SetPlanLister(lister task.PlanLister) {
	if lister != nil {
		s.planLister = lister
	}
}

// CreateTaskRequest contains task creation parameters.
type CreateTaskRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
}

// Create creates a new task.
func (s *TaskService) Create(ctx context.Context, req CreateTaskRequest) (*task.Task, error) {
	if req.Name == "" {
		return nil, wrapError("task", "Create", ErrInvalidInput)
	}
	if s.registry == nil {
		return nil, wrapError("task", "Create", ErrUnavailable)
	}
	t, err := s.registry.Create(ctx, req.Name, req.Description)
	if err != nil {
		return nil, wrapError("task", "Create", err)
	}
	if req.SessionID != "" {
		// Link session to task; error is non-fatal — task already exists
		_ = s.registry.LinkSession(ctx, t.ID, req.SessionID)
	}
	return t, nil
}

// GetTaskRequest contains get parameters.
type GetTaskRequest struct {
	ID string `json:"id"`
}

// Get retrieves a task by ID.
func (s *TaskService) Get(ctx context.Context, req GetTaskRequest) (*task.Task, error) {
	if req.ID == "" {
		return nil, wrapError("task", "Get", ErrInvalidInput)
	}
	if s.registry == nil {
		return nil, wrapError("task", "Get", ErrUnavailable)
	}
	t, err := s.registry.Get(ctx, req.ID)
	if err != nil {
		return nil, wrapError("task", "Get", err)
	}
	if t == nil {
		return nil, wrapError("task", "Get", ErrNotFound)
	}
	return t, nil
}

// TaskListRequest contains list parameters.
type TaskListRequest struct {
	Limit          int    `json:"limit,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	IncludeLineage bool   `json:"include_lineage,omitempty"`
}

// List returns tasks.
func (s *TaskService) List(ctx context.Context, req TaskListRequest) ([]*task.Task, error) {
	if s.registry == nil {
		return nil, wrapError("task", "List", ErrUnavailable)
	}
	// Use default limit
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	// Filter by session if provided. include_lineage unions tasks linked to
	// the session and its ancestor sessions (deduped); default false keeps
	// the own-session-only listing.
	var tasks []*task.Task
	if req.SessionID != "" {
		var err error
		if req.IncludeLineage && s.sessionStore != nil {
			ids, lerr := session.LineageSessionIDs(ctx, s.sessionStore, req.SessionID)
			if lerr != nil {
				return nil, wrapError("task", "List", lerr)
			}
			tasks, err = s.registry.GetTasksForSessions(ctx, ids)
		} else {
			tasks, err = s.registry.GetTasksForSession(ctx, req.SessionID)
		}
		if err != nil {
			return nil, wrapError("task", "List", err)
		}
	} else {
		var err error
		tasks, err = s.registry.List(ctx, nil, limit)
		if err != nil {
			return nil, wrapError("task", "List", err)
		}
	}
	// IC2 plan join: ONE batched plan lookup per response, mirroring the
	// RPC task.list_extended join. A lookup failure leaves plan fields
	// empty and never fails the list, but it IS logged (Warn, same as the
	// RPC path — DM-8) so a broken plans store is not silent on the HTTP
	// route the GUI consumes.
	if s.planLister != nil && len(tasks) > 0 {
		plans, perr := s.planLister(ctx)
		if perr != nil {
			if s.logger != nil {
				s.logger.Warn("task list plan lookup failed", "error", perr)
			}
		} else {
			byGoal := make(map[string]task.PlanSummary, len(plans))
			for _, p := range plans {
				if p.GoalID == "" {
					continue
				}
				if _, exists := byGoal[p.GoalID]; !exists {
					byGoal[p.GoalID] = p
				}
			}
			for _, t := range tasks {
				if t == nil || t.GoalID == "" {
					continue
				}
				if p, ok := byGoal[t.GoalID]; ok {
					t.PlanID = p.ID
					t.PlanName = p.Title
				}
			}
		}
	}
	return tasks, nil
}

// UpdateTaskRequest contains update parameters.
type UpdateTaskRequest struct {
	ID    string `json:"id"`
	State string `json:"state,omitempty"`
	Name  string `json:"name,omitempty"`
}

// Update updates a task.
//
// The state field is a WRITE surface with untrusted input (RPC task.update ->
// bus task.update; HTTP PUT /api/v1/tasks/{id}), so it is gated in two steps
// (issue #135): the enum value is validated FIRST (an unknown string like "done"
// is a parameter error, never a state), then the edge is enforced by
// SetStateChecked. Errors mirror the agent task-update tool's shape and name the
// allowed transitions; both wrap task sentinels that the transport layer already
// classifies, and both are wrapped as ErrInvalidInput so a bad state renders as
// 400 rather than 500.
func (s *TaskService) Update(ctx context.Context, req UpdateTaskRequest) (*task.Task, error) {
	if req.ID == "" {
		return nil, wrapError("task", "Update", ErrInvalidInput)
	}
	if s.registry == nil {
		return nil, wrapError("task", "Update", ErrUnavailable)
	}
	t, err := s.registry.Get(ctx, req.ID)
	if err != nil {
		return nil, wrapError("task", "Update", err)
	}
	if t == nil {
		return nil, wrapError("task", "Update", ErrNotFound)
	}
	// Update name if provided
	if req.Name != "" {
		t.Name = req.Name
	}
	// Update state if provided
	if req.State != "" {
		if !task.ValidTaskState(task.TaskState(req.State)) {
			return nil, wrapError("task", "Update", fmt.Errorf(
				"%w: %w: invalid task state %q: must be one of pending, planning, awaiting_approval, executing, testing, blocked, completed, failed, rejected, cancelled",
				ErrInvalidInput, task.ErrInvalidTaskState, req.State))
		}
		if err := t.SetStateChecked(task.TaskState(req.State)); err != nil {
			// Classified as a parameter error (400) while keeping the
			// transition sentinel reachable for errors.Is.
			return nil, wrapError("task", "Update", fmt.Errorf("%w: %w (%s)",
				ErrInvalidInput, err, task.AllowedTransitionsText()))
		}
	}
	// Persist changes if either field was modified
	if req.Name != "" || req.State != "" {
		if err := s.registry.Update(ctx, t); err != nil {
			return nil, wrapError("task", "Update", err)
		}
		// Reload task to get fresh view
		t, err = s.registry.Get(ctx, req.ID)
		if err != nil {
			return nil, wrapError("task", "Update", err)
		}
	}
	return t, nil
}

// DeleteTaskRequest contains delete parameters.
type DeleteTaskRequest struct {
	ID string `json:"id"`
}

// Delete removes a task.
func (s *TaskService) Delete(ctx context.Context, req DeleteTaskRequest) error {
	if req.ID == "" {
		return wrapError("task", "Delete", ErrInvalidInput)
	}
	if s.registry == nil {
		return wrapError("task", "Delete", ErrUnavailable)
	}
	return s.registry.Delete(ctx, req.ID)
}

// CancelTaskRequest contains cancel parameters.
type CancelTaskRequest struct {
	ID string `json:"id"`
}

// Cancel marks a task as cancelled.
//
// Routes through Registry.CancelTask (M-4, bughunt 2026-11-14 round 2) so
// the service path shares the registry's terminal-refusal semantics: a task
// already in a terminal state is a no-op success, not a resurrection flip
// (the raw UpdateState path previously flipped a completed/failed/rejected
// task into cancelled). CancelTask also triggers the interrupt token so
// in-flight work observes the cancellation, matching the bus handler path.
func (s *TaskService) Cancel(ctx context.Context, req CancelTaskRequest) error {
	if req.ID == "" {
		return wrapError("task", "Cancel", ErrInvalidInput)
	}
	if s.registry == nil {
		return wrapError("task", "Cancel", ErrUnavailable)
	}
	return s.registry.CancelTask(ctx, req.ID, "")
}

// LinkSessionRequest contains parameters for linking a session to a task.
type LinkSessionRequest struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
}

// LinkSession links a session to a task.
func (s *TaskService) LinkSession(ctx context.Context, req LinkSessionRequest) error {
	if req.TaskID == "" || req.SessionID == "" {
		return wrapError("task", "LinkSession", ErrInvalidInput)
	}
	if s.registry == nil {
		return wrapError("task", "LinkSession", ErrUnavailable)
	}
	return s.registry.LinkSession(ctx, req.TaskID, req.SessionID)
}

// UnlinkSessionRequest contains parameters for unlinking a session from a task.
type UnlinkSessionRequest struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
}

// UnlinkSession unlinks a session from a task.
func (s *TaskService) UnlinkSession(ctx context.Context, req UnlinkSessionRequest) error {
	if req.TaskID == "" || req.SessionID == "" {
		return wrapError("task", "UnlinkSession", ErrInvalidInput)
	}
	if s.registry == nil {
		return wrapError("task", "UnlinkSession", ErrUnavailable)
	}
	return s.registry.UnlinkSession(ctx, req.TaskID, req.SessionID)
}

// GetTaskStepsRequest contains get steps parameters.
type GetTaskStepsRequest struct {
	ID string `json:"id"`
}

// GetSteps retrieves steps for a task.
func (s *TaskService) GetSteps(ctx context.Context, req GetTaskStepsRequest) ([]*task.TaskStep, error) {
	if req.ID == "" {
		return nil, wrapError("task", "GetSteps", ErrInvalidInput)
	}
	if s.registry == nil {
		return nil, wrapError("task", "GetSteps", ErrUnavailable)
	}
	// Verify task exists first
	t, err := s.registry.Get(ctx, req.ID)
	if err != nil {
		return nil, wrapError("task", "GetSteps", err)
	}
	if t == nil {
		return nil, wrapError("task", "GetSteps", ErrNotFound)
	}
	// Get steps from the step store
	return s.registry.StepStore().ListByTaskID(req.ID)
}

// GetStepByIDRequest contains get-step-by-id parameters.
type GetStepByIDRequest struct {
	ID string `json:"id"`
}

// GetStepByID retrieves a single task step by its step id (IC1 route
// lookup). Unknown step ids map to ErrNotFound; a missing step store is
// treated as unavailable.
func (s *TaskService) GetStepByID(ctx context.Context, req GetStepByIDRequest) (*task.TaskStep, error) {
	if req.ID == "" {
		return nil, wrapError("task", "GetStepByID", ErrInvalidInput)
	}
	if s.registry == nil {
		return nil, wrapError("task", "GetStepByID", ErrUnavailable)
	}
	stepStore := s.registry.StepStore()
	if stepStore == nil {
		return nil, wrapError("task", "GetStepByID", ErrUnavailable)
	}
	step, err := stepStore.GetByID(req.ID)
	if err != nil {
		if errors.Is(err, task.ErrStepNotFound) {
			return nil, wrapError("task", "GetStepByID", ErrNotFound)
		}
		return nil, wrapError("task", "GetStepByID", err)
	}
	if step == nil {
		return nil, wrapError("task", "GetStepByID", ErrNotFound)
	}
	return step, nil
}
