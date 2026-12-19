// Package queue provides a persistent job queue with SQLite backend.
package queue

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

// Priority levels for jobs.
type Priority int

//go:generate go run golang.org/x/tools/cmd/stringer -type=Priority -linecomment

const (
	PriorityLow    Priority = 1 // low
	PriorityNormal Priority = 2 // normal
	PriorityHigh   Priority = 3 // high
	PriorityUrgent Priority = 4 // urgent
)

// JobState represents the current state of a job.
type JobState string

const (
	StatePending    JobState = "pending"
	StateClaimed    JobState = "claimed"
	StateProcessing JobState = "processing"
	StateCompleted  JobState = "completed"
	StateFailed     JobState = "failed"
	StateDead       JobState = "dead" // Too many retries, moved to dead letter
)

// JobType categorizes the work to be done.
type JobType string

const (
	JobTypeOneOff      JobType = "one_off"      // Single execution job
	JobTypeProjectTask JobType = "project_task" // Part of a larger task
)

// Job represents a unit of work in the queue.
type Job struct {
	ID           string          `json:"id"`
	TaskID       string          `json:"task_id,omitempty"`  // Parent task (null for standalone)
	AgentID      string          `json:"agent_id,omitempty"` // Target agent (e.g., "coder", "planner")
	Type         JobType         `json:"type"`
	Priority     Priority        `json:"priority"`
	State        JobState        `json:"state"`
	Payload      json.RawMessage `json:"payload"`
	RequiredCaps []string        `json:"required_caps,omitempty"` // Required capabilities
	MaxRetries   int             `json:"max_retries"`
	RetryCount   int             `json:"retry_count"`
	// Interactive marks user-adjacent work (DECISIONS.md D11): the
	// originating session had a recent user message or holds the foreground
	// flag at enqueue time. Claim ordering puts interactive jobs first
	// (SHARED-CONVENTIONS §4.4). Evaluated ONCE at enqueue; never expires
	// mid-life (audit R4 accepted semantics).
	Interactive bool   `json:"interactive,omitempty"`
	ClaimedBy   string `json:"claimed_by,omitempty"`
	// ClaimToken identifies the CURRENT execution attempt (audit H4). It is
	// minted by every Claim and is the only thing that tells two completions
	// of the same job ID apart: the attempt that still holds it wins, a
	// superseded attempt is refused, and the same attempt retrying is
	// idempotent. Empty on a job that was never claimed (or claimed before
	// the token column existed).
	ClaimToken  string          `json:"claim_token,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       string          `json:"error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	DueAt       *time.Time      `json:"due_at,omitempty"`
	NextRetryAt *time.Time      `json:"next_retry_at,omitempty"` // Retry backoff time

	// Cluster fields
	ManagingNode  string `json:"managing_node,omitempty"` // Node that manages this task
	ClaimedByNode string `json:"claimed_by_node,omitempty"`
	TimeoutAt     string `json:"timeout_at,omitempty"`
}

// NewJob creates a new job with default values.
func NewJob(jobType JobType, payload any) (*Job, error) {
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	return &Job{
		ID:         generateJobID(),
		Type:       jobType,
		Priority:   PriorityNormal,
		State:      StatePending,
		Payload:    payloadJSON,
		MaxRetries: 3,
		RetryCount: 0,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

// WithPriority sets the job priority.
func (j *Job) WithPriority(p Priority) *Job {
	j.Priority = p
	return j
}

// WithTaskID associates the job with a task.
func (j *Job) WithTaskID(taskID string) *Job {
	j.TaskID = taskID
	return j
}

// WithRequiredCaps sets the required capabilities.
func (j *Job) WithRequiredCaps(caps []string) *Job {
	j.RequiredCaps = caps
	return j
}

// WithMaxRetries sets the maximum retry count.
func (j *Job) WithMaxRetries(n int) *Job {
	j.MaxRetries = n
	return j
}

// WithAgentID sets the target agent. Two scheduling modes (HI-5):
// with queue.hard_claims=false (default) the pin is a SOFT PREFERENCE —
// pinned jobs sort first for that agent's workers, but any unpinned worker
// may still claim the job. With hard_claims=true the pin is an EXCLUSIVITY
// partition — only that agent's workers and wildcard-visible claims can see
// the job; an empty-agentID pool worker claims wildcard jobs only. See
// ClaimNextForAgent in store.go.
func (j *Job) WithAgentID(agentID string) *Job {
	j.AgentID = agentID
	return j
}

// WithInteractive sets the interactive priority flag (D11).
func (j *Job) WithInteractive(v bool) *Job {
	j.Interactive = v
	return j
}

// WithDueAt sets when the job should be executed.
func (j *Job) WithDueAt(t time.Time) *Job {
	j.DueAt = &t
	return j
}

// WithManagingNode sets the node ID that manages this job (for distributed queues).
func (j *Job) WithManagingNode(nodeID string) *Job {
	j.ManagingNode = nodeID
	return j
}

// CanBeClaimedBy checks if a worker with the given capabilities can claim this job.
func (j *Job) CanBeClaimedBy(workerCaps []string) bool {
	if len(j.RequiredCaps) == 0 {
		return true
	}

	capSet := make(map[string]bool)
	for _, capName := range workerCaps {
		capSet[capName] = true
	}

	for _, required := range j.RequiredCaps {
		if !capSet[required] {
			return false
		}
	}
	return true
}

// IsPending returns true if the job is waiting to be claimed.
func (j *Job) IsPending() bool {
	return j.State == StatePending
}

// IsComplete returns true if the job finished (successfully or not).
func (j *Job) IsComplete() bool {
	return j.State == StateCompleted || j.State == StateFailed || j.State == StateDead
}

// CanRetry returns true if the job can be retried.
func (j *Job) CanRetry() bool {
	return j.RetryCount < j.MaxRetries
}

var jobIDCounter atomic.Uint64

// generateJobID creates a unique job ID using timestamp + atomic counter.
func generateJobID() string {
	seq := jobIDCounter.Add(1)
	return fmt.Sprintf("job-%s-%04d", time.Now().UTC().Format("20060102150405.000000000"), seq)
}
