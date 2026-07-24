// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"log/slog"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
)

// ScheduleDeleteTool deletes a scheduled job.
type ScheduleDeleteTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewScheduleDeleteTool creates a new schedule deletion tool.
func NewScheduleDeleteTool(sched *scheduler.Scheduler) *ScheduleDeleteTool {
	return &ScheduleDeleteTool{sched: sched}
}

func (t *ScheduleDeleteTool) Name() string { return "schedule_delete" }

func (t *ScheduleDeleteTool) Category() string { return "scheduling" }

func (t *ScheduleDeleteTool) Description() string {
	return "Delete a scheduled job by its ID. This removes the job from the scheduler permanently."
}

func (t *ScheduleDeleteTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID to delete.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// ScheduleDeleteResult is the result of deleting a scheduled job.
type ScheduleDeleteResult struct {
	Success bool   `json:"success"`
	JobID   string `json:"job_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (t *ScheduleDeleteTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleDeleteResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return ScheduleDeleteResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	err := t.sched.Unschedule(jobID)
	if err != nil {
		slog.Error("failed to delete scheduled job", "error", err, "job_id", jobID)
		return ScheduleDeleteResult{
			Success: false,
			JobID:   jobID,
			Error:   "failed to delete scheduled job",
		}, nil
	}

	return ScheduleDeleteResult{
		Success: true,
		JobID:   jobID,
	}, nil
}

// SchedulePauseTool pauses a scheduled job without deleting it.
type SchedulePauseTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewSchedulePauseTool creates a new schedule pause tool.
func NewSchedulePauseTool(sched *scheduler.Scheduler) *SchedulePauseTool {
	return &SchedulePauseTool{sched: sched}
}

func (t *SchedulePauseTool) Name() string { return "schedule_pause" }

func (t *SchedulePauseTool) Category() string { return "scheduling" }

func (t *SchedulePauseTool) Description() string {
	return "Pause a scheduled job. The job remains configured but won't run until resumed."
}

func (t *SchedulePauseTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID to pause.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// SchedulePauseResult is the result of pausing a scheduled job.
type SchedulePauseResult struct {
	Success bool   `json:"success"`
	JobID   string `json:"job_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (t *SchedulePauseTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return SchedulePauseResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return SchedulePauseResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	err := t.sched.PauseJob(jobID)
	if err != nil {
		slog.Error("failed to pause scheduled job", "error", err, "job_id", jobID)
		return SchedulePauseResult{
			Success: false,
			JobID:   jobID,
			Error:   "failed to pause scheduled job",
		}, nil
	}

	return SchedulePauseResult{
		Success: true,
		JobID:   jobID,
	}, nil
}

// ScheduleResumeTool resumes a paused scheduled job.
type ScheduleResumeTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewScheduleResumeTool creates a new schedule resume tool.
func NewScheduleResumeTool(sched *scheduler.Scheduler) *ScheduleResumeTool {
	return &ScheduleResumeTool{sched: sched}
}

func (t *ScheduleResumeTool) Name() string { return "schedule_resume" }

func (t *ScheduleResumeTool) Category() string { return "scheduling" }

func (t *ScheduleResumeTool) Description() string {
	return "Resume a previously paused scheduled job."
}

func (t *ScheduleResumeTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID to resume.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// ScheduleResumeResult is the result of resuming a scheduled job.
type ScheduleResumeResult struct {
	Success bool   `json:"success"`
	JobID   string `json:"job_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (t *ScheduleResumeTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleResumeResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return ScheduleResumeResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	err := t.sched.ResumeJob(jobID)
	if err != nil {
		slog.Error("failed to resume scheduled job", "error", err, "job_id", jobID)
		return ScheduleResumeResult{
			Success: false,
			JobID:   jobID,
			Error:   "failed to resume scheduled job",
		}, nil
	}

	return ScheduleResumeResult{
		Success: true,
		JobID:   jobID,
	}, nil
}

// ScheduleRunNowTool triggers immediate execution of a scheduled job.
type ScheduleRunNowTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewScheduleRunNowTool creates a new schedule run-now tool.
func NewScheduleRunNowTool(sched *scheduler.Scheduler) *ScheduleRunNowTool {
	return &ScheduleRunNowTool{sched: sched}
}

func (t *ScheduleRunNowTool) Name() string { return "schedule_run_now" }

func (t *ScheduleRunNowTool) Category() string { return "scheduling" }

func (t *ScheduleRunNowTool) Description() string {
	return "Trigger immediate execution of a scheduled job, independent of its schedule."
}

func (t *ScheduleRunNowTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID to run immediately.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// ScheduleRunNowResult is the result of running a job immediately.
type ScheduleRunNowResult struct {
	Success bool   `json:"success"`
	JobID   string `json:"job_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (t *ScheduleRunNowTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleRunNowResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return ScheduleRunNowResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	err := t.sched.RunNow(jobID)
	if err != nil {
		slog.Error("failed to trigger scheduled job", "error", err, "job_id", jobID)
		return ScheduleRunNowResult{
			Success: false,
			JobID:   jobID,
			Error:   "failed to trigger scheduled job",
		}, nil
	}

	return ScheduleRunNowResult{
		Success: true,
		JobID:   jobID,
	}, nil
}

// TerminateHint implements tools.TerminatingTool -- schedule operations return
// confirmations that do not need LLM follow-up processing.
func (t *ScheduleDeleteTool) TerminateHint(args map[string]any) bool { return true }

// TerminateHint implements tools.TerminatingTool.
func (t *SchedulePauseTool) TerminateHint(args map[string]any) bool { return true }

// TerminateHint implements tools.TerminatingTool.
func (t *ScheduleResumeTool) TerminateHint(args map[string]any) bool { return true }

// TerminateHint implements tools.TerminatingTool.
func (t *ScheduleRunNowTool) TerminateHint(args map[string]any) bool { return true }

// Ensure tools implement the Tool interface
var (
	_ tools.Tool = (*ScheduleDeleteTool)(nil)
	_ tools.Tool = (*SchedulePauseTool)(nil)
	_ tools.Tool = (*ScheduleResumeTool)(nil)
	_ tools.Tool = (*ScheduleRunNowTool)(nil)

	// Ensure schedule management tools implement TerminatingTool
	_ tools.TerminatingTool = (*ScheduleDeleteTool)(nil)
	_ tools.TerminatingTool = (*SchedulePauseTool)(nil)
	_ tools.TerminatingTool = (*ScheduleResumeTool)(nil)
	_ tools.TerminatingTool = (*ScheduleRunNowTool)(nil)
)
