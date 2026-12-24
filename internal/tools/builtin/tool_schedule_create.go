// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
)

// ScheduleCreateTool creates a new scheduled job.
type ScheduleCreateTool struct {
	tools.ToolDefaults
	sched        *scheduler.Scheduler
	fenceChecker FenceChecker
}

// NewScheduleCreateTool creates a new schedule creation tool.
func NewScheduleCreateTool(sched *scheduler.Scheduler) *ScheduleCreateTool {
	return &ScheduleCreateTool{sched: sched}
}

// SetFenceChecker sets the fence checker for shell command validation.
// SECURITY FIX (2026-07-14): Previously, scheduled shell jobs bypassed
// fence checking entirely, allowing commands to be scheduled that could
// execute outside the workspace when triggered.
func (t *ScheduleCreateTool) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		t.fenceChecker = fc
	}
}

func (t *ScheduleCreateTool) Name() string { return "schedule_create" }

func (t *ScheduleCreateTool) Category() string { return "scheduling" }

func (t *ScheduleCreateTool) Description() string {
	return "Create a new scheduled job. Jobs run on a cron-like schedule and can trigger agent tasks, shell commands, reminders, or other recurring operations."
}

func (t *ScheduleCreateTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropName: {
				Type:        schemaTypeString,
				Description: "Human-readable name for the job.",
			},
			"schedule": {
				Type:        schemaTypeString,
				Description: "Cron expression for when to run the job (e.g., '0 9 * * *' for daily at 9am, '*/5 * * * *' for every 5 minutes). Supports 6-field cron with seconds. Mutually exclusive with timing.",
			},
			"timing": {
				Type:        schemaTypeString,
				Description: "Semantic timing spec for when to run the job, mutually exclusive with schedule. Forms: 'daily HH:mm:ss [TZ]', 'weekly DOW[,DOW...] HH:mm:ss [TZ]', 'at RFC3339', 'every <duration>=60s>', or a two-line 'rrule:\\nDTSTART;TZID=<IANA>:<yyyymmddThhmmss>\\nRRULE:<rule>'.",
			},
			schemaPropJobType: {
				Type:        schemaTypeString,
				Description: "Type of job: agent (runs an agent prompt), shell (executes a shell command), reminder (sends a reminder message).",
				Enum:        []string{"agent", schemaJobTypeShell, "reminder"},
			},
			"prompt": {
				Type:        schemaTypeString,
				Description: "For agent jobs: the prompt/message to send to the agent.",
			},
			schemaPropCommand: {
				Type:        schemaTypeString,
				Description: "For shell jobs: the shell command to execute.",
			},
			schemaPropMessage: {
				Type:        schemaTypeString,
				Description: "For reminder jobs: the reminder message to send.",
			},
			"channels": {
				Type:        "array",
				Description: "For reminder jobs: list of channels to send to (e.g., ['notification', 'telegram']).",
			},
			"working_dir": {
				Type:        schemaTypeString,
				Description: "For shell jobs: working directory for the command.",
			},
			"enabled": {
				Type:        schemaTypeBoolean,
				Description: "Whether the job is enabled immediately (default true).",
			},
			// C1 delivery-target params (master A1 R6, leaf 02-manage-surface/01):
			// empty target_kind keeps the legacy fire-and-forget path
			// byte-identical (D2). Rules are enforced through
			// ValidateJobConfig below (agent-only + session-id).
			"target_kind": {
				Type:        schemaTypeString,
				Description: "For agent jobs: where the run's output goes — 'session' (deliver to target_session_id's inbox), 'new_once' (mint one session at creation and reuse it every run), or 'new' (a fresh session per run). Omit for the legacy broadcast path.",
				Enum:        []string{"session", "new_once", "new"},
			},
			"target_session_id": {
				Type:        schemaTypeString,
				Description: "For target_kind session: the existing session id to deliver to.",
			},
			"workspace_cwd": {
				Type:        schemaTypeString,
				Description: "For target_kind new_once/new: working directory hint for the minted session.",
			},
			// C6 unattended posture (leaf 03-unattended-perms/01): the enum
			// is validated through ValidateJobConfig below — an invalid
			// value refuses in-result, never writes a row. Empty (absent)
			// keeps the job's legacy posture (D2).
			"permission": {
				Type:        schemaTypeString,
				Description: "Permission posture for the unattended run: 'full' (no restriction, default), 'workspace-write' (writes jailed to the creator's session root), or 'read-only'. Enforced for agent jobs; persisted for all types.",
				Enum:        []string{"full", "workspace-write", "read-only"},
			},
		},
		Required: []string{"name", "job_type"},
	}
}

// ScheduleCreateResult is the result of creating a scheduled job.
type ScheduleCreateResult struct {
	Success bool   `json:"success"`
	JobID   string `json:"job_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (t *ScheduleCreateTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleCreateResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	name, _ := args[schemaPropName].(string)
	schedule, _ := args["schedule"].(string)
	timing, _ := args["timing"].(string)
	jobType, _ := args["job_type"].(string)

	if name == "" {
		return ScheduleCreateResult{
			Success: false,
			Error:   "name is required",
		}, nil
	}
	if schedule == "" && timing == "" {
		return ScheduleCreateResult{
			Success: false,
			Error:   "schedule or timing is required",
		}, nil
	}
	if schedule != "" && timing != "" {
		return ScheduleCreateResult{
			Success: false,
			Error:   "schedule and timing are mutually exclusive",
		}, nil
	}
	if jobType == "" {
		return ScheduleCreateResult{
			Success: false,
			Error:   "job_type is required",
		}, nil
	}

	// Generate job ID
	jobID := id.Generate("sched-")

	// Build job config based on type
	cfg := scheduler.JobConfig{
		ID:        jobID,
		Name:      name,
		Schedule:  schedule,
		Type:      scheduler.JobType(jobType),
		Enabled:   true,
		CreatedAt: time.Now().UTC(),
	}

	// Set enabled flag if provided
	if enabled, ok := args["enabled"].(bool); ok {
		cfg.Enabled = enabled
	}

	// C6 posture (leaf 03/01): persisted for every job type (master A1
	// R14); an invalid value fails through ValidateJobConfig below with
	// the enum error, in-result. Absent/empty keeps the legacy posture
	// (D2 — no payload key ever rides for such a job).
	if p, _ := args["permission"].(string); p != "" {
		cfg.Permission = p
	}

	// C1 target assembly (master A1 R6): built whenever target_kind is
	// present; ValidateJobConfig below enforces the agent-only rule, so a
	// shell/reminder job with a target fails visibly rather than silently
	// dropping the intent. Empty target_kind keeps cfg.Target nil (D2).
	if kind, _ := args["target_kind"].(string); kind != "" {
		target := &scheduler.ScheduleTarget{Kind: kind}
		if sid, _ := args["target_session_id"].(string); sid != "" {
			target.SessionID = sid
		}
		if cwd, _ := args["workspace_cwd"].(string); cwd != "" {
			target.WorkspaceCwd = cwd
		}
		cfg.Target = target
	}

	// Parse the semantic timing spec when given (mutually exclusive with a
	// cron schedule; ValidJobConfig below enforces Schedule-OR-Timing).
	if timing != "" {
		ts, err := scheduler.ParseTiming(timing)
		if err != nil {
			return ScheduleCreateResult{
				Success: false,
				Error:   fmt.Sprintf("invalid timing: %v", err),
			}, nil
		}
		cfg.Timing = ts
	}

	// Type-specific configuration
	switch scheduler.JobType(jobType) {
	case scheduler.JobTypeAgent:
		prompt, _ := args["prompt"].(string)
		if prompt == "" {
			return ScheduleCreateResult{
				Success: false,
				Error:   "prompt is required for agent jobs",
			}, nil
		}
		cfg.AgentConfig = &scheduler.AgentJobConfig{
			Prompt: prompt,
		}
		// C6 (leaf 03/01): mirror the shell-case creator-root stamp (owner
		// ruling 3b) for agent jobs — deliver() carries it to the handler
		// when the posture is workspace-write and leaf 02 jails the turn
		// to it. Empty (no session binding) keeps the legacy posture
		// byte-identical (D2).
		cfg.AgentConfig.SessionRoot = tools.WorkingDirFromContext(ctx)

	case scheduler.JobTypeShell:
		command, _ := args["command"].(string)
		if command == "" {
			return ScheduleCreateResult{
				Success: false,
				Error:   "command is required for shell jobs",
			}, nil
		}
		// SECURITY FIX (2026-07-14): Validate shell command through fence checker
		// before allowing the job to be scheduled. This prevents scheduling
		// commands that would execute outside the workspace fence.
		if t.fenceChecker != nil {
			workDir, _ := args["working_dir"].(string)
			if workDir == "" {
				// Will use scheduler's default working directory
				workDir = "."
			}
			if err := t.fenceChecker.CheckCommand(command, workDir); err != nil {
				return ScheduleCreateResult{
					Success: false,
					Error:   fmt.Sprintf("shell command rejected by fence: %v", err),
				}, nil
			}
		}
		// Wrap the user's shell line the way tool_job_start does
		// (bughunt 2026-11-24 P2): exec.CommandContext treats
		// Command as a binary NAME, so a raw multi-word line here
		// failed every fire with "exec: not found".
		shellCfg := &scheduler.ShellJobConfig{
			Command:    "/bin/sh",
			Args:       []string{"-c", command},
			CaptureOut: true,
		}
		if workDir, ok := args["working_dir"].(string); ok {
			shellCfg.WorkDir = workDir
		}
		// Owner ruling 3b: persist the CREATOR's session working directory
		// (the same context-injected root the creation-time fence arm in
		// internal/agent/executor.go judges — 06fb3b657). The daemon's
		// JobDependencies.FenceFactory arms the execution-time fence from
		// this root at fire time, so the job stays jailed to the session
		// that created it, not the daemon CWD. Empty (no session binding)
		// keeps the legacy unfenced posture byte-identical.
		shellCfg.SessionRoot = tools.WorkingDirFromContext(ctx)
		cfg.ShellConfig = shellCfg

	case scheduler.JobTypeReminder:
		message, _ := args["message"].(string)
		if message == "" {
			return ScheduleCreateResult{
				Success: false,
				Error:   "message is required for reminder jobs",
			}, nil
		}
		reminderCfg := &scheduler.ReminderJobConfig{
			Message:  message,
			Priority: "normal",
		}
		if channels, ok := args["channels"].([]any); ok && len(channels) > 0 {
			chs := make([]string, 0, len(channels))
			for _, c := range channels {
				if cs, ok := c.(string); ok {
					chs = append(chs, cs)
				}
			}
			if len(chs) > 0 {
				reminderCfg.Channels = chs
			}
		}
		cfg.ReminderConfig = reminderCfg

	default:
		return ScheduleCreateResult{
			Success: false,
			Error:   fmt.Sprintf("unsupported job type: %s", jobType),
		}, nil
	}

	// Validate and schedule
	if err := scheduler.ValidateJobConfig(cfg); err != nil {
		return ScheduleCreateResult{ //nolint:nilerr // tool contract: validation failures are reported via the result Error field, not as execute error
			Success: false,
			Error:   err.Error(),
		}, nil
	}

	scheduledID, err := t.sched.ScheduleConfig(cfg)
	if err != nil {
		slog.Error("failed to create scheduled job", "error", err, "job_id", jobID, "name", name)
		return ScheduleCreateResult{
			Success: false,
			Error:   "failed to create scheduled job",
		}, nil
	}

	return ScheduleCreateResult{
		Success: true,
		JobID:   scheduledID,
		Name:    name,
	}, nil
}

// Ensure ScheduleCreateTool implements the Tool interface
var _ tools.Tool = (*ScheduleCreateTool)(nil)

// TerminateHint implements tools.TerminatingTool -- schedule creation returns
// a confirmation that does not need LLM follow-up processing.
func (t *ScheduleCreateTool) TerminateHint(args map[string]any) bool { return true }

// Ensure ScheduleCreateTool implements TerminatingTool.
var _ tools.TerminatingTool = (*ScheduleCreateTool)(nil)
