// Package types provides shared types for the TUI package.
package types

import (
	"encoding/json"
	"fmt"
	"time"

	"charm.land/lipgloss/v2"
)

// DaemonStatusResponse represents the status RPC response.
type DaemonStatusResponse struct {
	Status              string   `json:"status"`
	UptimeSeconds       float64  `json:"uptime_seconds"`
	Model               string   `json:"model"`
	DefaultModel        string   `json:"default_model"`
	RegisteredMethods   []string `json:"registered_methods"`
	BusSubscribers      int      `json:"bus_subscribers"`
	TokensUsed          int      `json:"tokens_used"`
	TokensRemaining     int      `json:"tokens_remaining"`
	HourlyTokenLimit    int      `json:"hourly_token_limit"`
	DailyTokenLimit     int      `json:"daily_token_limit"`
	BudgetUsed          float64  `json:"budget_used"`
	BudgetRemaining     float64  `json:"budget_remaining"`
	DailyCostUsed       float64  `json:"daily_cost_used"`
	DailyCostLimit      float64  `json:"daily_cost_limit"`
	DailyCostRemaining  float64  `json:"daily_cost_remaining"`
	HourlyCostUsed      float64  `json:"hourly_cost_used"`
	HourlyCostLimit     float64  `json:"hourly_cost_limit"`
	HourlyCostRemaining float64  `json:"hourly_cost_remaining"`
	WithinCostBudget    bool     `json:"within_cost_budget"`
}

// JobListResponse represents the job list RPC response.
type JobListResponse struct {
	Jobs []Job `json:"jobs"`
}

// Job represents a scheduled job.
type Job struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Schedule    string `json:"schedule"`
	Trigger     string `json:"trigger"`
	NextRunTime string `json:"next_run_time"`
	LastResult  string `json:"last_result"`
	Paused      bool   `json:"paused"`
	Action      string `json:"action"`
}

// MemoryQueryResponse represents the memory query RPC response.
type MemoryQueryResponse struct {
	Results  []MemoryItem `json:"results"`
	Items    []MemoryItem `json:"items"`
	Memories []MemoryItem `json:"memories"`
}

// GetItems returns the memory items from whichever field is populated.
func (r *MemoryQueryResponse) GetItems() []MemoryItem {
	if len(r.Results) > 0 {
		return r.Results
	}
	if len(r.Items) > 0 {
		return r.Items
	}
	return r.Memories
}

// MemoryItem represents a single memory item.
type MemoryItem struct {
	ID             string         `json:"id"`
	Content        string         `json:"content"`
	MemoryType     string         `json:"memory_type"`
	Type           string         `json:"type"`
	Category       string         `json:"category"`
	RelevanceScore float64        `json:"relevance_score"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
	Metadata       map[string]any `json:"metadata"`
}

// GetType returns the memory type from whichever field is populated.
func (m *MemoryItem) GetType() string {
	if m.MemoryType != "" {
		return m.MemoryType
	}
	return m.Type
}

// FormatUptime formats seconds into a human-readable uptime string.
func FormatUptime(seconds float64) string {
	if seconds < 0 {
		return "n/a"
	}

	total := int(seconds)
	days := total / 86400
	hours := (total % 86400) / 3600
	minutes := (total % 3600) / 60
	secs := total % 60

	if days > 0 {
		return lipgloss.NewStyle().Render(
			lipgloss.JoinHorizontal(lipgloss.Left,
				formatTimeUnit(days, "d"),
				formatTimeUnit(hours, "h"),
				formatTimeUnit(minutes, "m"),
				formatTimeUnit(secs, "s"),
			),
		)
	}
	if hours > 0 {
		return lipgloss.JoinHorizontal(lipgloss.Left,
			formatTimeUnit(hours, "h"),
			formatTimeUnit(minutes, "m"),
			formatTimeUnit(secs, "s"),
		)
	}
	if minutes > 0 {
		return lipgloss.JoinHorizontal(lipgloss.Left,
			formatTimeUnit(minutes, "m"),
			formatTimeUnit(secs, "s"),
		)
	}
	// Always show seconds, even if 0
	return lipgloss.NewStyle().Bold(true).Render(fmt.Sprintf("%02d", secs)) + "s"
}

func formatTimeUnit(value int, unit string) string {
	if value == 0 {
		return ""
	}
	return lipgloss.NewStyle().Render(
		lipgloss.JoinHorizontal(lipgloss.Left,
			lipgloss.NewStyle().Bold(true).Render(fmt.Sprintf("%02d", value)),
			unit+" ",
		),
	)
}

// TokenBudget is the display-ready view of a token budget line (the "token
// budget" block in `meept daemon status`, the TUI status dashboard, and the
// lite /usage surface).
//
// The percentage is always derived from the CONFIGURED limit. A limit of 0
// (or an absent limit field) means the budget is disabled: the caller gets the
// used count with a short "no limit" note and no percentage at all. Deriving
// the total as used+remaining instead is what produced the historical bug
// where a disabled limit printed "100.0%" because the daemon reports
// remaining=0 while usage keeps counting.
type TokenBudget struct {
	// Used is the tokens consumed in the current window.
	Used int
	// Limit is the configured token cap for the window; <= 0 means disabled.
	Limit int
	// Percent is usage as a percentage of Limit; always 0 when Limit <= 0.
	Percent float64
}

// NewTokenBudget builds a display view from a used count and the configured
// limit. When limit <= 0 the budget is disabled and no percentage is computed.
func NewTokenBudget(used, limit int) TokenBudget {
	tb := TokenBudget{Used: used, Limit: limit}
	if limit > 0 {
		tb.Percent = float64(used) / float64(limit) * 100
	}
	return tb
}

// Limited reports whether a real token limit is configured.
func (t TokenBudget) Limited() bool { return t.Limit > 0 }

// Ratio returns the fraction of the limit consumed, clamped to [0, 1]. It is 0
// for a disabled (unlimited) budget so progress bars never imply a cap.
func (t TokenBudget) Ratio() float64 {
	if !t.Limited() {
		return 0
	}
	ratio := float64(t.Used) / float64(t.Limit)
	if ratio < 0 {
		return 0
	}
	if ratio > 1 {
		return 1
	}
	return ratio
}

// Text renders the budget in one line:
//
//	limit configured:  "12345 / 50000 (24.7%)"
//	limit disabled:    "12345 (no limit)"
//
// A disabled budget never contains a percent sign.
func (t TokenBudget) Text() string {
	if !t.Limited() {
		return fmt.Sprintf("%d (no limit)", t.Used)
	}
	return fmt.Sprintf("%d / %d (%.1f%%)", t.Used, t.Limit, t.Percent)
}

// TruncateString truncates a string to the given length with ellipsis.
func TruncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

// WorkerListResponse represents the agent workers list response.
type WorkerListResponse struct {
	Workers []Worker `json:"workers"`
	Count   int      `json:"count"`
}

// Worker represents an active agent worker.
type Worker struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	RequestID      string `json:"request_id"`
	State          string `json:"state"` // "processing", "executing_tool", "completed", "error"
	StartTime      string `json:"start_time"`
	LastActivity   string `json:"last_activity"`
	CurrentTool    string `json:"current_tool,omitempty"`
}

// Session represents a conversation session that can be shared by multiple clients.
type Session struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// DescriptionUserSet mirrors the daemon's user-rename marker: true when
	// the description was authored by the user (rename), so auto-naming
	// results must not overwrite it. Additive; absent = false = legacy.
	DescriptionUserSet bool     `json:"description_user_set,omitempty"`
	ConversationID     string   `json:"conversation_id"`
	CreatedAt          string   `json:"created_at"`
	LastActivity       string   `json:"last_activity"`
	AttachedClients    []string `json:"attached_clients"`
	WorkerIDs          []string `json:"worker_ids,omitempty"`
	LeafMessageID      *int64   `json:"leaf_message_id,omitempty"`

	// Thread-based context partitioning (NEW)
	Threads        map[string]Thread `json:"threads,omitempty"`
	ActiveThreadID string            `json:"active_thread_id,omitempty"`

	// Session designation (Plan 4.1)
	Designation *SessionDesignation `json:"designation,omitempty"`

	// Session-origin-views C3 row keys, mirrored from
	// internal/session.Session. Both marshal WITHOUT omitempty so the
	// keys are always present on the wire ("" origin and [] agents are
	// real values, not absent fields).
	//
	// Origin is the creation-origin discriminator (one of
	// tui|cli|gui|voice|employee|agent|mcp|telegram|daemon, "" for
	// legacy/unstamped rows). Agents is the distinct non-empty
	// session_messages.agent_id set projected by the store.
	Origin string   `json:"origin"`
	Agents []string `json:"agents"`

	// EmployeeID mirrors the daemon's employee binding (goal-completion
	// follow-up #5). Empty = unbound: the employee group mode renders it
	// under "unassigned" (session-origin-views C4).
	EmployeeID string `json:"employee_id,omitempty"`

	// Project binding for agent execution context
	ProjectID        string            `json:"project_id,omitempty"`
	ProjectPath      string            `json:"project_path,omitempty"`
	WorktreeID       string            `json:"worktree_id,omitempty"`
	WorktreePath     string            `json:"worktree_path,omitempty"`
	DetectionContext *DetectionContext `json:"detection_context,omitempty"`

	// Archived controls soft-archive (sort-to-bottom, dimmed rendering).
	// Mirror of internal/session.Session.Archived.
	Archived bool `json:"archived,omitempty"`

	// Lineage links (session-fidelity C-E1/C-E2): the parent session id,
	// the link kind (fork|delegate|continuation), and the parent message
	// id for forks. Empty/0 = root / legacy row.
	ParentSessionID string `json:"parent_session_id,omitempty"`
	ParentKind      string `json:"parent_kind,omitempty"`
	ParentMessageID int64  `json:"parent_message_id,omitempty"`
}

// SessionRef is the compact lineage wire shape for an ancestor or child
// session (session-fidelity C-E2 session.lineage response). All keys are
// always present on the wire.
type SessionRef struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Origin       string `json:"origin"`
	ParentKind   string `json:"parent_kind"`
	CreatedAt    string `json:"created_at"`
	LastActivity string `json:"last_activity"`
}

// SessionLineageResponse is the session.lineage RPC response payload.
type SessionLineageResponse struct {
	Ancestors []SessionRef `json:"ancestors"`
	Children  []SessionRef `json:"children"`
}

// DisplayTitle derives the single displayed title under the C-A2 title rule
// (2026-12-28): Description, else Name, else "Untitled". This mirrors the
// Flutter Session normalizer so TUI and GUI render identical titles.
func (s Session) DisplayTitle() string {
	if s.Description != "" {
		return s.Description
	}
	if s.Name != "" {
		return s.Name
	}
	return "Untitled"
}

// DetectionContext captures client-side context for session creation (TUI type).
type DetectionContext struct {
	CWD               string   `json:"cwd,omitempty"`
	DetectedProjectID string   `json:"detected_project_id,omitempty"`
	CLIArgs           []string `json:"cli_args,omitempty"`
}

// SessionDesignation tracks a session's special status requiring attention (TUI type).
type SessionDesignation struct {
	Status         string     `json:"status"` // waiting_human, requires_approval, human_responded, bot_thinking, none
	Reason         string     `json:"reason"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	Priority       string     `json:"priority"` // low, normal, high, urgent
}

// Thread represents a topic-based conversation partition for TUI display.
// Mirrors internal/session.Thread but as a value type for slice storage.
type Thread struct {
	ID             string    `json:"id"`
	SessionID      string    `json:"session_id"`
	TopicLabel     string    `json:"topic_label"`
	ConversationID string    `json:"conversation_id"`
	CreatedAt      time.Time `json:"created_at"`
	LastActivityAt time.Time `json:"last_activity_at"`
	Summary        string    `json:"summary,omitempty"`
	IsActive       bool      `json:"is_active"`
}

// GenerateDescriptionResult is the result of LLM-based session description generation.
type GenerateDescriptionResult struct {
	SessionID   string `json:"session_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// SessionMessage represents a chat message persisted on the server.
type SessionMessage struct {
	ID        int64  `json:"id"`
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	// EntryType is session_messages.entry_type ("message", "tool_iteration",
	// "compaction", ...). Legacy rows/tests may leave it empty; the chat
	// loader treats "" as "message" and hides non-message rows (C-C2).
	EntryType string `json:"entry_type,omitempty"`
	// Metadata is the additive key/value side channel (interactive-usability
	// leaf 04; issue #187 consumes the "turn_id" key). Legacy rows leave it
	// nil; absent key simply carries no turn identity.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// SessionMessagesResponse represents the response from getting session messages.
type SessionMessagesResponse struct {
	Messages []SessionMessage `json:"messages"`
	Total    int              `json:"total"`
}

// SessionListResponse represents the session list RPC response.
type SessionListResponse struct {
	Sessions []Session `json:"sessions"`
}

// Task represents a background task that can spawn multiple jobs.
type Task struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	ProjectDir     string   `json:"project_dir,omitempty"`
	WorkspaceDir   string   `json:"workspace_dir,omitempty"`
	State          string   `json:"state"` // pending, planning, executing, testing, completed, failed, cancelled
	GitRepo        string   `json:"git_repo,omitempty"`
	MemvidZone     string   `json:"memvid_zone,omitempty"`
	TotalJobs      int      `json:"total_jobs"`
	CompletedJobs  int      `json:"completed_jobs"`
	FailedJobs     int      `json:"failed_jobs"`
	LinkedSessions []string `json:"linked_sessions,omitempty"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
	TokenUsage     int      `json:"token_usage,omitempty"`
}

// Progress returns the task completion percentage.
func (t *Task) Progress() float64 {
	if t.TotalJobs == 0 {
		return 0
	}
	return float64(t.CompletedJobs) / float64(t.TotalJobs) * 100
}

// TaskListResponse represents the task list RPC response.
type TaskListResponse struct {
	Tasks []Task `json:"tasks"`
}

// QueueJob represents a job in the queue.
type QueueJob struct {
	ID           string   `json:"id"`
	TaskID       string   `json:"task_id,omitempty"`
	Type         string   `json:"type"`     // one_off, project_task
	Priority     int      `json:"priority"` // 1=low, 2=normal, 3=high, 4=urgent
	State        string   `json:"state"`    // pending, claimed, processing, completed, failed, dead
	RequiredCaps []string `json:"required_caps,omitempty"`
	MaxRetries   int      `json:"max_retries"`
	RetryCount   int      `json:"retry_count"`
	ClaimedBy    string   `json:"claimed_by,omitempty"`
	Error        string   `json:"error,omitempty"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}

// QueueStats represents queue statistics.
type QueueStats struct {
	Pending    int `json:"pending"`
	Claimed    int `json:"claimed"`
	Processing int `json:"processing"`
	Completed  int `json:"completed"`
	Failed     int `json:"failed"`
	Dead       int `json:"dead"`
}

// QueueStatsResponse represents the queue stats RPC response.
type QueueStatsResponse struct {
	ByState    map[string]int `json:"by_state"`
	ByPriority map[string]int `json:"by_priority"`
	DeadCount  int            `json:"dead_count"`
}

// StopSessionResponse represents the response from stopping a session.
type StopSessionResponse struct {
	Status         string   `json:"status"`
	SessionID      string   `json:"session_id"`
	WorkersStopped []string `json:"workers_stopped"`
}

// QueueJobListResponse represents the queue job list RPC response.
type QueueJobListResponse struct {
	Jobs []QueueJob `json:"jobs"`
}

// PoolWorker represents a worker in the worker pool.
type PoolWorker struct {
	ID           string   `json:"id"`
	State        string   `json:"state"` // idle, claiming, processing, complete, error, stopping, stopped
	Capabilities []string `json:"capabilities"`
	StartTime    string   `json:"start_time"`
	LastActive   string   `json:"last_active"`
	JobsComplete int      `json:"jobs_complete"`
	JobsFailed   int      `json:"jobs_failed"`
	CurrentJobID string   `json:"current_job_id,omitempty"`
}

// WorkerPoolStats represents worker pool statistics.
type WorkerPoolStats struct {
	TotalWorkers int          `json:"total_workers"`
	IdleWorkers  int          `json:"idle_workers"`
	BusyWorkers  int          `json:"busy_workers"`
	ErrorWorkers int          `json:"error_workers"`
	WorkerStats  []PoolWorker `json:"worker_stats"`
}

// WorkerPoolResponse represents the worker pool RPC response.
type WorkerPoolResponse struct {
	Workers []PoolWorker    `json:"workers"`
	Stats   WorkerPoolStats `json:"stats"`
}

// AgentActivity represents real-time agent execution state.
type AgentActivity struct {
	AgentID      string     `json:"agent_id"`
	AgentName    string     `json:"agent_name"`
	Role         string     `json:"role"` // dispatcher, executor, reviewer
	Iteration    int        `json:"iteration"`
	MaxIter      int        `json:"max_iterations"`
	ToolCalls    []ToolCall `json:"tool_calls"`
	MemoryRefs   int        `json:"memory_refs"`
	Inherited    int        `json:"inherited_memories"`
	State        string     `json:"state"` // reasoning, tool_exec, waiting, completed
	TaskID       string     `json:"task_id,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	StartedAt    string     `json:"started_at"`
	LastActivity string     `json:"last_activity"`
}

// ToolCall represents a single tool invocation.
type ToolCall struct {
	Name      string `json:"name"`
	Args      string `json:"args"`   // Truncated for display
	State     string `json:"state"`  // pending, running, done, error
	Result    string `json:"result"` // Truncated
	StartedAt string `json:"started_at,omitempty"`
	Duration  string `json:"duration,omitempty"`
}

// AgentActivityResponse represents the agent activity RPC response.
type AgentActivityResponse struct {
	Activities []AgentActivity `json:"activities"`
}

// BusEvent represents a message bus event for real-time updates.
type BusEvent struct {
	Topic     string `json:"topic"`
	Type      string `json:"type"` // event, request, response
	Source    string `json:"source"`
	Timestamp string `json:"timestamp"`
	Payload   any    `json:"payload"`
}

// TaskStepView represents a step within a task for TUI display.
type TaskStepView struct {
	ID            string   `json:"id"`
	TaskID        string   `json:"task_id"`
	Description   string   `json:"description"`
	AgentID       string   `json:"agent_id,omitempty"`
	State         string   `json:"state"`
	Result        string   `json:"result,omitempty"`
	Sequence      int      `json:"sequence"`
	DependsOn     []string `json:"depends_on,omitempty"`
	JobID         string   `json:"job_id,omitempty"`
	ToolHint      string   `json:"tool_hint,omitempty"`
	RevisionCount int      `json:"revision_count,omitempty"`
}

// TaskExtended represents a task with memory context fields.
type TaskExtended struct {
	Task

	// Memory context for agent continuity
	MemoryRefs      []string `json:"memory_refs,omitempty"`
	ContextQuery    string   `json:"context_query,omitempty"`
	InheritedFrom   string   `json:"inherited_from,omitempty"`
	CreatedMemories []string `json:"created_memories,omitempty"`
	AssignedAgent   string   `json:"assigned_agent,omitempty"`

	// Steps for orchestrator tasks
	Steps []TaskStepView `json:"steps,omitempty"`

	// Stats for enhanced task detail view
	ModelsUsed []string `json:"models_used,omitempty"`
	ErrorCount int      `json:"error_count,omitempty"`
	ChildTasks []Task   `json:"child_tasks,omitempty"` // Active child tasks with progress
}

// TaskExtendedListResponse represents the extended task list response.
type TaskExtendedListResponse struct {
	Tasks []TaskExtended `json:"tasks"`
}

// TaskStepsResponse represents the response from the task.steps RPC method.
type TaskStepsResponse struct {
	Steps []TaskStepView `json:"steps"`
}

// CacheStatsResponse represents the token cache statistics RPC response.
type CacheStatsResponse struct {
	L1Entries int     `json:"l1_entries"`
	L1Hits    int     `json:"l1_hits"`
	L1Misses  int     `json:"l1_misses"`
	Evictions int     `json:"evictions"`
	L2Entries int     `json:"l2_entries"`
	L2Hits    int     `json:"l2_hits"`
	L2Misses  int     `json:"l2_misses"`
	TotalHits int     `json:"total_hits"`
	HitRate   float64 `json:"hit_rate"`
}

// CacheInspectEntry represents a single cache entry returned by cache.inspect.
type CacheInspectEntry struct {
	PromptHash string            `json:"prompt_hash"`
	ModelID    string            `json:"model_id"`
	Response   string            `json:"response"`
	CreatedAt  string            `json:"created_at"`
	ExpiresAt  string            `json:"expires_at"`
	HitCount   int               `json:"hit_count"`
	FileHashes map[string]string `json:"file_hashes"`
	Source     string            `json:"source"`
}

// CacheInspectResponse represents the response from the cache.inspect RPC method.
type CacheInspectResponse struct {
	Found   bool                `json:"found"`
	Count   int                 `json:"count"`
	Entries []CacheInspectEntry `json:"entries"`
}

// QueueStatusResponse represents the steering/follow-up queue state for a conversation.
type QueueStatusResponse struct {
	SteeringDepth int    `json:"steering_depth"`
	FollowUpDepth int    `json:"followup_depth"`
	IsActive      bool   `json:"is_active"`
	Generation    uint64 `json:"generation"`
	// TaskStates lists the session's non-terminal tasks (parked,
	// planning, awaiting approval) even when no loop is active - the
	// B5 fix (leaf 05-navigation/03 T2): parked work stays visible.
	// Older daemons omit the key; an empty list is the pre-fix shape.
	TaskStates []TaskStateRow `json:"task_states"`
}

// TaskStateRow is one queue_status task_states entry {task_id,state,name}.
type TaskStateRow struct {
	TaskID string `json:"task_id"`
	State  string `json:"state"`
	Name   string `json:"name"`
}

// BranchInfo represents a conversation branch (shared between TUI and CLI).
type BranchInfo struct {
	ID           string `json:"id"`
	LeafID       int64  `json:"leaf_id"`
	MessageCount int    `json:"message_count"`
	Summary      string `json:"summary,omitempty"`
}

// TreeNodeInfo represents a node in the conversation tree (shared between TUI and CLI).
type TreeNodeInfo struct {
	ID        int64  `json:"id"`
	ParentID  int64  `json:"parent_id"`
	Role      string `json:"role"`
	EntryType string `json:"entry_type"`
	BranchID  string `json:"branch_id"`
	Content   string `json:"content,omitempty"`
	Timestamp string `json:"timestamp"`
	IsLeaf    bool   `json:"is_leaf"`
}

// ProjectInfo represents a registered project for TUI display.
type ProjectInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Branch    string `json:"branch"`
	GitURL    string `json:"git_url,omitempty"`
	LocalPath string `json:"local_path"`
	Status    string `json:"status"`
	Dirty     bool   `json:"dirty"`
}

// ProjectListResponse represents the response from project.list RPC.
type ProjectListResponse struct {
	Projects []ProjectInfo `json:"projects"`
	Count    int           `json:"count"`
}

// ProjectStatusResponse represents the response from project.status RPC.
type ProjectStatusResponse struct {
	Branch        string `json:"branch"`
	Dirty         bool   `json:"dirty"`
	Ahead         int    `json:"ahead"`
	Behind        int    `json:"behind"`
	ModifiedFiles int    `json:"modified_files"`
}

// WorktreeResponse represents the response from project.worktree.create RPC.
type WorktreeResponse struct {
	WorktreeID string `json:"worktree_id"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
}

// PlanExtended represents a plan with phase details for TUI display.
type PlanExtended struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Description    string          `json:"description,omitempty"`
	FilePath       string          `json:"file_path"`
	ProjectID      string          `json:"project_id,omitempty"`
	State          string          `json:"state"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	SourceSession  string          `json:"source_session,omitempty"`
	TaskID         string          `json:"task_id,omitempty"`
	RevisionCount  int             `json:"revision_count,omitempty"`
	Phases         []PlanPhaseView `json:"phases,omitempty"`
	TotalSteps     int             `json:"total_steps"`
	CompletedSteps int             `json:"completed_steps"`
	FailedSteps    int             `json:"failed_steps"`
}

// PlanPhaseView represents a single phase within a plan for TUI display.
type PlanPhaseView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Sequence       int    `json:"sequence"`
	TotalSteps     int    `json:"total_steps"`
	CompletedSteps int    `json:"completed_steps"`
	FailedSteps    int    `json:"failed_steps"`
	State          string `json:"state"`
}

// PlanListResponse represents the plan list RPC response.
type PlanListResponse struct {
	Plans []PlanExtended `json:"plans"`
	Err   string         `json:"err,omitempty"`
}

// PlanStateCounts holds counts of plans by state.
type PlanStateCounts struct {
	Planning        int `json:"planning"`
	Draft           int `json:"draft"`
	PendingApproval int `json:"pending_approval"`
	Approved        int `json:"approved"`
	Executing       int `json:"executing"`
	Completed       int `json:"completed"`
	Confirmed       int `json:"confirmed"`
	Failed          int `json:"failed"`
	Cancelled       int `json:"cancelled"`
}

// ThreadSwitchMsg signals a user-initiated thread switch in the chat view.
// When sent from UI to server (Initiator): only ThreadID is set.
// When returned from RPC call (Response): ThreadID, Err, or Reply are set.
type ThreadSwitchMsg struct {
	ThreadID string
	Err      error
	Reply    json.RawMessage
}

// ThreadListChangedMsg carries updated thread data after a switch or refresh.
type ThreadListChangedMsg struct {
	Threads  []Thread
	ActiveID string
}

// UsageTotals is the C-D4 per-session usage totals block returned by the
// usage.session RPC (session-fidelity branch 04).
type UsageTotals struct {
	Calls            int64   `json:"calls"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Estimated        float64 `json:"estimated"`
	ProviderReported float64 `json:"provider_reported"`
	Unpriced         float64 `json:"unpriced"`
}

// UsageModel is one C-D4 by_model row (model/provider/cost_status bucket).
type UsageModel struct {
	ModelID         string  `json:"model_id"`
	Provider        string  `json:"provider"`
	Calls           int64   `json:"calls"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CachedTokens    int64   `json:"cached_tokens"`
	ReasoningTokens int64   `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	CostStatus      string  `json:"cost_status"`
}

// UsageSessionResponse is the C-D4 usage.session RPC response.
type UsageSessionResponse struct {
	SessionID string       `json:"session_id"`
	Totals    UsageTotals  `json:"totals"`
	ByModel   []UsageModel `json:"by_model"`
}
