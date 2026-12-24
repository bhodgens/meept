// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
)

// ScheduleUpdateTool patches a scheduled job (contract C3, leaf
// 02-manage-surface/01): field-level edits with optimistic concurrency via
// the optional expected_updated_at precondition (master A1 R4). Conflicts
// surface the verbatim "schedule_conflict" token so the model can re-get
// and retry instead of guessing.
type ScheduleUpdateTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewScheduleUpdateTool creates a new schedule update tool.
func NewScheduleUpdateTool(sched *scheduler.Scheduler) *ScheduleUpdateTool {
	return &ScheduleUpdateTool{sched: sched}
}

func (t *ScheduleUpdateTool) Name() string { return "schedule_update" }

func (t *ScheduleUpdateTool) Category() string { return "scheduling" }

func (t *ScheduleUpdateTool) Description() string {
	return "Update a scheduled job with a field-level patch: name, schedule/timing (mutually exclusive), enabled, prompt (agent jobs), command/working_dir (shell jobs), delivery target, and floor_seconds. Optional expected_updated_at (RFC3339 from schedule_get/list) makes the edit fail with 'schedule_conflict' if the job changed since you read it."
}

func (t *ScheduleUpdateTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID to update.",
			},
			schemaPropName: {
				Type:        schemaTypeString,
				Description: "New human-readable name for the job.",
			},
			"schedule": {
				Type:        schemaTypeString,
				Description: "New cron expression. Mutually exclusive with timing; setting it clears the job's timing spec.",
			},
			"timing": {
				Type:        schemaTypeString,
				Description: "New semantic timing spec, mutually exclusive with schedule. Forms: 'daily HH:mm:ss [TZ]', 'weekly DOW[,DOW...] HH:mm:ss [TZ]', 'at RFC3339', 'every <duration>=60s>', or a two-line 'rrule:\\nDTSTART;TZID=<IANA>:<yyyymmddThhmmss>\\nRRULE:<rule>'. Setting it clears the raw schedule.",
			},
			"enabled": {
				Type:        schemaTypeBoolean,
				Description: "Enable (re-register on cron) or disable (pause: entry removed, row kept) the job.",
			},
			schemaPropPrompt: {
				Type:        schemaTypeString,
				Description: "For agent jobs: the new prompt/message.",
			},
			schemaPropCommand: {
				Type:        schemaTypeString,
				Description: "For shell jobs: the new shell command line.",
			},
			"working_dir": {
				Type:        schemaTypeString,
				Description: "For shell jobs: new working directory for the command.",
			},
			"target_kind": {
				Type:        schemaTypeString,
				Description: "Agent jobs: where output goes — 'session' (existing session inbox), 'new_once' (one minted session, reused), 'new' (fresh session per run). Requires the session target fields to be consistent; empty target values reset to the legacy fire-and-forget path.",
				Enum:        []string{"session", "new_once", "new"},
			},
			"target_session_id": {
				Type:        schemaTypeString,
				Description: "For target_kind session: the existing session id to deliver to.",
			},
			"floor_seconds": {
				Type:        schemaTypeNumber,
				Description: "Per-job delivery floor in seconds (0 = default). Deliveries inside the floor window are refused.",
			},
			// C6 posture patch (leaf 03/02 sanctioned deviation): mirrors
			// schedule_create's enum; UpdateJob re-runs ValidateJobConfig, so
			// an invalid value refuses in-result and never persists.
			"permission": {
				Type:        schemaTypeString,
				Description: "New unattended permission posture: 'full' (no restriction), 'workspace-write' (writes jailed to the creator's session root), or 'read-only'. Enforced for agent jobs; persisted for all types.",
				Enum:        []string{"full", "workspace-write", "read-only"},
			},
			"expected_updated_at": {
				Type:        schemaTypeString,
				Description: "RFC3339 revision from a prior schedule_get/list read. If the job was edited since, the update fails with error 'schedule_conflict'. Empty/absent skips the precondition.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// ScheduleUpdateResult is the result of updating a scheduled job. The job
// mirrors the schedule_get ScheduledJobInfo shape; the envelope matches the
// sibling tools' {success, ..., error} shape. UpdatedAt echoes the row's
// new full-precision revision (RFC3339Nano) so the caller can chain the
// next expected_updated_at precondition.
type ScheduleUpdateResult struct {
	Success   bool              `json:"success"`
	Job       *ScheduledJobInfo `json:"job,omitempty"`
	UpdatedAt *string           `json:"updated_at,omitempty"`
	Error     string            `json:"error,omitempty"`
}

// errScheduleConflictToken is the verbatim C3 conflict token the model is
// told to react to (re-get + retry).
const errScheduleConflictToken = "schedule_conflict"

func (t *ScheduleUpdateTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleUpdateResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return ScheduleUpdateResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	// expected_updated_at: RFC3339 precondition (master A1 R4). Present but
	// unparsable is a VISIBLE error — a silent nil expectation would defeat
	// C3's optimistic lock (fail-open ban, leaf review checklist).
	var expected *time.Time
	if raw, _ := args["expected_updated_at"].(string); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return ScheduleUpdateResult{
				Success: false,
				Error:   fmt.Sprintf("invalid expected_updated_at: not a valid RFC3339 timestamp: %s", raw),
			}, nil
		}
		expected = &parsed
	}

	patch := scheduler.JobPatch{}
	if v, ok := args[schemaPropName].(string); ok && v != "" {
		patch.Name = &v
	}
	if v, ok := args["schedule"].(string); ok && v != "" {
		patch.Schedule = &v
	}
	if v, ok := args["timing"].(string); ok && v != "" {
		ts, err := scheduler.ParseTiming(v)
		if err != nil {
			return ScheduleUpdateResult{
				Success: false,
				Error:   fmt.Sprintf("invalid timing: %v", err),
			}, nil
		}
		patch.Timing = ts
	}
	if v, ok := args["enabled"].(bool); ok {
		patch.Enabled = &v
	}
	if v, ok := args[schemaPropPrompt].(string); ok && v != "" {
		patch.Prompt = &v
	}
	if v, ok := args[schemaPropCommand].(string); ok && v != "" {
		patch.Command = &v
	}
	if v, ok := args["working_dir"].(string); ok && v != "" {
		patch.WorkingDir = &v
	}
	// C1 target: assembled exactly like the create path — only when
	// target_kind is present. ValidateJobConfig (re-run by UpdateJob)
	// enforces the agent-only + session-id rules.
	if kind, ok := args["target_kind"].(string); ok && kind != "" {
		target := &scheduler.ScheduleTarget{Kind: kind}
		if sid, ok := args["target_session_id"].(string); ok && sid != "" {
			target.SessionID = sid
		}
		patch.Target = target
	}
	if v, ok := args["floor_seconds"].(float64); ok {
		secs := int(v)
		patch.FloorSeconds = &secs
	}
	// C6 posture patch (leaf 03/02): an explicit non-empty value only.
	// UpdateJob's ValidateJobConfig pass rejects out-of-enum values before
	// the write, mirroring schedule_create's enum refusal shape.
	if v, ok := args["permission"].(string); ok && v != "" {
		patch.Permission = &v
	}

	res, err := t.sched.UpdateJob(jobID, patch, expected)
	if err != nil {
		if errors.Is(err, scheduler.ErrScheduleConflict) {
			return ScheduleUpdateResult{
				Success: false,
				Error:   errScheduleConflictToken,
			}, nil
		}
		slog.Error("failed to update scheduled job", "error", err, "job_id", jobID)
		return ScheduleUpdateResult{
			Success: false,
			Error:   err.Error(),
		}, nil
	}

	info := scheduledJobInfoFromUpdate(t.sched, res)
	out := ScheduleUpdateResult{Success: true, Job: &info}
	if res.UpdatedAt != nil {
		rev := res.UpdatedAt.Format(time.RFC3339Nano)
		out.UpdatedAt = &rev
	}
	return out, nil
}

// scheduledJobInfoFromUpdate builds the get-shape ScheduledJobInfo from the
// updated config plus the live scheduler entry (next_run / is_running come
// from the engine, not the row). The mapping replicates
// tool_schedule_list.go's list/get mapping deliberately — those tools stay
// untouched (leaf boundary).
func scheduledJobInfoFromUpdate(sched *scheduler.Scheduler, cfg scheduler.JobConfig) ScheduledJobInfo {
	info := ScheduledJobInfo{
		ID:        cfg.ID,
		Name:      cfg.Name,
		Type:      string(cfg.Type),
		Schedule:  cfg.Schedule,
		Enabled:   cfg.Enabled,
		LastError: cfg.LastError,
		RunCount:  cfg.RunCount,
	}
	if cfg.LastRunAt != nil {
		lastRun := cfg.LastRunAt.Format(time.RFC3339)
		info.LastRun = &lastRun
	}
	if next, err := sched.NextRun(cfg.ID); err == nil && !next.IsZero() {
		n := next.Format(time.RFC3339)
		info.NextRun = &n
	}
	if job, ok := sched.GetJob(cfg.ID); ok {
		info.IsRunning = job.IsRunning
	}
	return info
}

// Ensure ScheduleUpdateTool implements the Tool interface
var _ tools.Tool = (*ScheduleUpdateTool)(nil)

// TerminateHint implements tools.TerminatingTool -- schedule updates return
// a confirmation that does not need LLM follow-up processing.
func (t *ScheduleUpdateTool) TerminateHint(args map[string]any) bool { return true }

// Ensure ScheduleUpdateTool implements TerminatingTool.
var _ tools.TerminatingTool = (*ScheduleUpdateTool)(nil)
