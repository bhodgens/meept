package agent

import (
	"context"

	"github.com/bhodgens/meept/internal/session"
)

// sessionStore is the persistence surface AgentLoop needs from the session
// store. Signatures match *session.SQLiteStore (and *session.MemoryStore)
// exactly. Widened Get/SaveMessages (any) made the daemon's real store fail
// the SetSessionStore assert, leaving l.sessionStore nil so
// triggerTitleRefresh never saw DescriptionUserSet and republished a
// generated title over a user rename.
type sessionStore interface {
	SessionStoreReader
	SaveMessages(sessionID string, messages []session.Message) error
	UpdateDesignation(sessionID string, status session.DesignationStatus, reason, priority string) error
	ClearDesignation(sessionID string) error
}

// The production stores must satisfy sessionStore. A signature drift here is
// how a user rename gets overwritten by the periodic title refresh.
var (
	_ sessionStore = (*session.SQLiteStore)(nil)
	_ sessionStore = (*session.MemoryStore)(nil)
)

// branchManager is an interface for branch navigation operations needed by AgentLoop.
type branchManager interface {
	ListBranches(sessionID string) ([]any, error)
}

// sessionMessageReader is a narrow structural interface for reading
// persisted session messages. It is satisfied by session.Store and
// asserted at SetSessionStore time; existing sessionStore fakes are
// unaffected because the assertion is optional. NOTE: the return type is
// session.Message because Go interface satisfaction requires an exact
// return-type match ([]session.Message cannot satisfy []sessionMessage),
// and loop.go already imports internal/session.
type sessionMessageReader interface {
	GetMessages(sessionID string, offset, limit int) ([]session.Message, error)
}

// prefixBlockReader is the narrow structural interface for reading persisted
// prefix blocks (context-engineering 04-04 restore rehydration). Satisfied
// by session.Store (SQLiteStore + MemoryStore GetPrefixBlocks); asserted
// OPTIONALLY at SetSessionStore time so readers without the capability
// restore exactly as before (byte-identical no-blocks path).
type prefixBlockReader interface {
	GetPrefixBlocks(sessionID string) ([]string, error)
}

// messageEdgesStore is the narrow structural interface for the derived
// dependency-edge table (context-engineering leaf 05-03): the loop
// persists DeriveEdges output at freeze and reads the persisted table
// back for the selection expansion pass. Satisfied by session.Store
// (both stores); asserted OPTIONALLY at SetSessionStore time so stores
// without the capability keep selection edge-free (byte-identical).
type messageEdgesStore interface {
	SetMessageEdges(sessionID string, edges []session.MessageEdge) error
	GetMessageEdges(sessionID string) ([]session.MessageEdge, error)
}

// MCPServerInfo describes a connected MCP server for system prompt context.
type MCPServerInfo struct {
	Name      string
	Connected bool
	ToolCount int
}

// LearningPipeline is the interface for the learning pipeline.
type LearningPipeline interface {
	Judge(ctx context.Context, trajectory Trajectory) (*JudgmentResult, error)
	Distill(ctx context.Context, trajectory Trajectory, judgment *JudgmentResult) ([]*LearnedPattern, error)
	StorePattern(ctx context.Context, pattern *LearnedPattern) error
	Retrieve(ctx context.Context, query string, domain string, k int) ([]*LearnedPattern, error)
}

// lifecycleUsageTracker is the local interface for skill usage tracking.
// The lifecycle.UsageTrackerImpl satisfies this interface structurally.
type lifecycleUsageTracker interface {
	RecordInjection(skillName string) error
	RecordOutcome(skillName string, outcome LifecycleOutcome, sessionID string) error
	// RecordLowMatchQuery records a query that matched no skill above threshold.
	// Used by Pass D (gap analysis) to surface unmet needs as new-skill candidates.
	RecordLowMatchQuery(ctx context.Context, query string, bestScore float64) error
}

// LifecycleOutcome mirrors lifecycle.Outcome. Defined locally so the agent
// package does not import skills/lifecycle directly. Exported so the daemon
// adapter can translate between LifecycleOutcome and lifecycle.Outcome.
type LifecycleOutcome int

const (
	// LifecycleOutcomePositive mirrors lifecycle.OutcomePositive.
	LifecycleOutcomePositive LifecycleOutcome = iota
	// LifecycleOutcomeNegative mirrors lifecycle.OutcomeNegative.
	LifecycleOutcomeNegative
	// LifecycleOutcomeNeutral mirrors lifecycle.OutcomeNeutral.
	LifecycleOutcomeNeutral
)

// Trajectory represents a sequence of actions and their outcome (for learning).
type Trajectory struct {
	ID        string
	SessionID string
	Domain    string
	Steps     []TrajectoryStep
	Outcome   TrajectoryOutcome
}

// TrajectoryStep represents a single step in a trajectory.
type TrajectoryStep struct {
	Action  string
	Input   string
	Output  string
	Success bool
}

// TrajectoryOutcome represents the outcome of a trajectory.
type TrajectoryOutcome struct {
	Success       bool
	Quality       float64
	Feedback      string
	TaskCompleted bool
}

// JudgmentResult represents the result of evaluating a trajectory.
type JudgmentResult struct {
	Quality     float64
	ShouldLearn bool
	Reason      string
}

// LearnedPattern represents a pattern extracted from successful trajectories.
type LearnedPattern struct {
	ID          string
	Type        string
	Domain      string
	Description string
	Pattern     string
	Confidence  float64
}

// NotificationPublisher is an interface for publishing task and session notifications.
// This allows the agent to publish notifications without depending on the daemon package.
type NotificationPublisher interface {
	PublishTaskNotification(taskID, agentID string, notifType string, title, message string)
	// PublishSessionNotification publishes a session-scoped notification
	// (e.g., waiting_human, bot_finished, requires_approval).
	PublishSessionNotification(sessionID, agentID string, notifType string, title, message string)
}
