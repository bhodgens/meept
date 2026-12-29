package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// CreateParams is the complete creation-time input for the atomic
// session-create contract (C-A2 / GC2). Every field is written by ONE
// INSERT in CreateSession — no follow-up UPDATE for origin, description,
// detection context, project or goal.
type CreateParams struct {
	// ID is the caller-chosen session id; empty mints session-<16hex>.
	ID string
	// Name is the stable machine label (slug). Empty becomes "default".
	Name string
	// Description is the displayed title. Auto-namers write Description only
	// and never Name; DescriptionUserSet protects a user-authored title.
	Description        string
	DescriptionUserSet bool
	// Origin is the creation surface (one of the Origin* constants or ""
	// for the legacy/unstamped bucket); unknown values are rejected.
	Origin string
	// CreatedAt is the creation instant; zero means now. Stored fixed-width
	// UTC (migrate.IsoTime) and mirrored into last_activity.
	CreatedAt        time.Time
	ProjectID        string
	ProjectPath      string
	DetectionContext DetectionContext
	GoalID           string
	// CreateConversationID requests a freshly minted conv-<16hex>
	// conversation id (the normal client-facing create). When false and ID
	// is non-empty, conversation_id reuses ID so Ensure-style callers keep
	// one identity across both lookup keys.
	CreateConversationID bool
}

// isZero reports whether dc carries no client detection context at all.
// The git identity fields count: a detection context carrying ONLY
// GitRepoRoot/GitBranch (no CWD) still has to be persisted, not dropped as
// zero (C-B2).
func (dc DetectionContext) isZero() bool {
	return dc.CWD == "" && dc.DetectedProjectID == "" && len(dc.CLIArgs) == 0 &&
		dc.GitRepoRoot == "" && dc.GitBranch == ""
}

// SessionCreator is the atomic create capability (C-A2), implemented by
// *SQLiteStore and *MemoryStore. Callers holding a Store can use the
// CreateSession package helper below to route through it.
type SessionCreator interface {
	CreateSession(ctx context.Context, p CreateParams) (Session, error)
}

// validateCreateOrigin rejects origin values outside the C1 enum. The empty
// string is the documented legacy/unstamped bucket and remains valid.
func validateCreateOrigin(origin string) error {
	if !validOrigins[origin] {
		return fmt.Errorf("invalid origin %q: valid origins are %s or empty", origin, ValidOriginsList)
	}
	return nil
}

// CreateSession creates a session through the store's atomic creator when the
// store implements SessionCreator (SQLiteStore and MemoryStore do). It is the
// surface-facing entry point for C-A2: one INSERT carries id, conversation
// id, name, description, description_user_set, origin, fixed-width UTC
// created_at/last_activity, project fields, detection context and goal.
// A third-party Store without the capability falls back to the legacy
// Create + setters sequence with the same field semantics.
func CreateSession(ctx context.Context, st Store, p CreateParams) (*Session, error) {
	if st == nil {
		return nil, fmt.Errorf("create session: nil store")
	}
	if err := validateCreateOrigin(p.Origin); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	if ms, ok := st.(*MemoryStore); ok {
		// MemoryStore returns the shared *Session stored in its map (the
		// same pointer Get hands back); preserve that pointer identity for
		// callers that mutate the returned session.
		sess, err := ms.createSession(ctx, p)
		if err != nil {
			return nil, err
		}
		return sess, nil
	}
	if ac, ok := st.(SessionCreator); ok {
		sess, err := ac.CreateSession(ctx, p)
		if err != nil {
			return nil, err
		}
		return &sess, nil
	}
	name := p.Name
	if name == "" {
		name = "default"
	}
	sess, err := st.Create(name)
	if err != nil {
		return nil, err
	}
	if !p.CreatedAt.IsZero() {
		sess.CreatedAt = p.CreatedAt.UTC()
		sess.LastActivity = p.CreatedAt.UTC()
	}
	if p.Description != "" {
		if p.DescriptionUserSet {
			if err := st.UpdateDescription(sess.ID, p.Description); err != nil {
				return nil, err
			}
		} else if _, err := st.UpdateDescriptionAuto(sess.ID, p.Description); err != nil {
			return nil, err
		}
		sess.Description = p.Description
		sess.DescriptionUserSet = p.DescriptionUserSet
	}
	if p.Origin != "" {
		if err := st.SetOrigin(sess.ID, p.Origin); err != nil {
			return nil, err
		}
		sess.Origin = p.Origin
	}
	if p.ProjectID != "" || p.ProjectPath != "" {
		if err := st.SetProject(sess.ID, p.ProjectID, p.ProjectPath); err != nil {
			return nil, err
		}
		sess.ProjectID = p.ProjectID
		sess.ProjectPath = p.ProjectPath
	}
	if !p.DetectionContext.isZero() {
		dc := p.DetectionContext
		if err := st.SetDetectionContext(sess.ID, &dc); err != nil {
			return nil, err
		}
		sess.DetectionContext = &dc
	}
	if p.GoalID != "" {
		if err := st.SetGoalID(sess.ID, p.GoalID); err != nil {
			return nil, err
		}
		sess.GoalID = p.GoalID
	}
	return sess, nil
}

// Message represents a chat message persisted in a session.
type Message struct {
	ID         int64             `json:"id"`
	SessionID  string            `json:"session_id"`
	ParentID   *int64            `json:"parent_id,omitempty"`
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	Parts      []llm.ContentPart `json:"parts,omitempty"` // multimodal content
	Timestamp  time.Time         `json:"timestamp"`
	EntryType  string            `json:"entry_type"` // "message", "branch_point", "compaction", "summary"
	BranchID   string            `json:"branch_id"`  // "main" or branch identifier
	Model      string            `json:"model,omitempty"`
	AgentID    string            `json:"agent_id,omitempty"`
	Name       string            `json:"name,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	// ToolCalls is the additive C4 read surface (03-context/01): populated
	// ONLY when session.messages.get is called with include_tool_calls=true,
	// joined by message id from session_tool_calls. nil + omitempty keeps
	// the default response BYTE-IDENTICAL to the legacy shape (no
	// tool_calls key anywhere) - the frozen default pin.
	ToolCalls []MessageToolCall `json:"tool_calls,omitempty"`
	// Metadata is the additive key/value side channel (interactive-usability
	// leaf 04): marker keys like planner_interview ride here so consumers
	// can identify special message shapes without content sniffing. nil +
	// omitempty keeps legacy rows and responses byte-identical; persisted
	// to the session_messages metadata column (JSON object of strings).
	Metadata map[string]string `json:"metadata,omitempty"`
	// Reasoning is the model's reasoning text persisted for assistant rows
	// (C-C1, session_messages.reasoning TEXT NOT NULL DEFAULT ''). It is
	// retained for training/audit exports and NEVER re-sent to providers
	// (llm.StripThinking / conversation history stay stripped). Empty +
	// omitempty keeps legacy rows and responses byte-identical.
	Reasoning string `json:"reasoning,omitempty"`
}

// MessageToolCall is the C4 wire shape for a persisted tool call joined
// onto its message row (session.messages.get include_tool_calls=true):
// {id, name, args_summary, result_summary, at}. Summaries are bounded
// (toolCallSummaryLimit runes) so the read surface never streams full
// tool payloads over RPC; AT is the owning message's RFC3339 timestamp
// (session_tool_calls carries no own time column - additive-surface
// scope kept the schema untouched).
type MessageToolCall struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ArgsSummary   string `json:"args_summary"`
	ResultSummary string `json:"result_summary"`
	At            string `json:"at"`
}

// ToolCall represents a tool invocation associated with a message.
type ToolCall struct {
	ID         int64  `json:"id"`
	MessageID  int64  `json:"message_id"`
	ToolName   string `json:"tool_name"`
	ToolCallID string `json:"tool_call_id"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result"`
	Seq        int    `json:"seq"`
	// TraceID/SpanID (llm-hop-tracing leaf 02): lowercase-hex correlation
	// IDs for the enclosing trace. "" = legacy row / no active trace
	// scope; persisted to session_tool_calls trace_id/span_id columns.
	TraceID string `json:"trace_id,omitempty"`
	SpanID  string `json:"span_id,omitempty"`
}

// Branch represents a named branch in a conversation tree.
type Branch struct {
	ID           string `json:"id"`
	LeafID       int64  `json:"leaf_id"`
	MessageCount int    `json:"message_count"`
	Summary      string `json:"summary,omitempty"`
}

// TreeNode represents a single node in the conversation tree.
type TreeNode struct {
	ID        int64  `json:"id"`
	ParentID  int64  `json:"parent_id"`
	Role      string `json:"role"`
	EntryType string `json:"entry_type"`
	BranchID  string `json:"branch_id"`
	Content   string `json:"content,omitempty"`
	Timestamp string `json:"timestamp"`
	IsLeaf    bool   `json:"is_leaf"`
}

// MessageSearchResult is a single hit from message content search.
type MessageSearchResult struct {
	MessageID int64   `json:"message_id"`
	SessionID string  `json:"session_id"`
	Role      string  `json:"role"`
	Content   string  `json:"content"`
	Snippet   string  `json:"snippet"`   // truncated content with match context
	Relevance float64 `json:"relevance"` // 0..1
	Timestamp string  `json:"timestamp"`
}

// ErrSemanticUnavailable is returned by SearchMessagesSemantic when no
// embedding index is available.
var ErrSemanticUnavailable = errors.New("semantic search unavailable: no embedding provider configured")

// Store defines the interface for session persistence.
type Store interface {
	Create(name string) (*Session, error)
	// Ensure returns the session row for id, creating it through the same
	// insert path as Create when the row is missing. id is the caller-chosen
	// primary key. conversation_id is set to the same id so a chat lookup by
	// either key finds the standing row. Idempotent. An empty id is an error.
	Ensure(id, name string) (*Session, error)
	Get(id string) *Session
	GetByConversationID(conversationID string) *Session
	// GetMostRecent returns the restore-policy session: the most recent
	// NON-ARCHIVED session WITH history (leaf_message_id set), falling
	// back to the most recent non-archived session when none has history,
	// nil when no non-archived session exists (aligned restore policy,
	// bughunt wave2 finding 4 — mirrors the GUI's auto-resume predicate).
	GetMostRecent() *Session
	List() ([]*Session, error)
	// ListFiltered returns sessions whose origin is in originAny, in the
	// exact same order List uses (session-origin-views C2). An empty or
	// nil originAny lists everything — List() is ListFiltered(nil), so
	// old callers (absent filter) keep byte-identical behavior. Every row
	// carries the C3 agents projection (DISTINCT non-empty message
	// agent_ids, one grouped query, empty slice allowed).
	ListFiltered(originAny []string) ([]*Session, error)
	Delete(id string) bool
	Attach(sessionID, clientID string) error
	Detach(sessionID, clientID string) error
	UpdateActivity(sessionID string) error
	AddWorker(sessionID, workerID string) error
	RemoveWorker(sessionID, workerID string) error
	SaveMessages(sessionID string, messages []Message) error
	GetMessages(sessionID string, offset, limit int) ([]Message, error)
	GetMessageCount(sessionID string) (int, error)
	UpdateDescription(sessionID, description string) error
	// UpdateDescriptionAuto is the AUTO-NAMER lane: it writes the description
	// ONLY when the session's description is not user-set. Returns
	// (false, nil) when a user rename is preserved (no write). A missing
	// session still errors. User renames go through UpdateDescription, which
	// stamps DescriptionUserSet.
	UpdateDescriptionAuto(sessionID, description string) (bool, error)
	UpdateName(sessionID, name string) error
	Archive(sessionID string, archived bool) error
	HasResponses(sessionID string) (bool, error)
	Close() error

	// Session format version accessors (contract S1, leaf 03/01).
	// GetSchemaVersion reads the row's stamped format version;
	// MigrateSchema carries it forward through the build-static catalog
	// and refuses stored-newer (ErrSessionFormatNewer) or gapped chains
	// (ErrSessionFormatGap).
	GetSchemaVersion(sessionID string) (int, error)
	MigrateSchema(sessionID string) error

	// Tree operations
	GetLeafMessageID(sessionID string) (int64, error)
	SetLeafMessageID(sessionID string, messageID int64) error
	GetMessagePath(sessionID string, leafID int64) ([]Message, error)
	// GetMessageIDRange returns the persisted messages whose IDs fall in
	// [fromID, toID] (inclusive), ordered by id ascending. Pure query.
	// Context-engineering C6: the background progressive summarizer
	// snapshots turn ranges as MESSAGE IDs (stable across concurrent
	// appends) and re-reads the exact range when serializing its segment.
	// No rows in range -> nil slice, nil error.
	GetMessageIDRange(sessionID string, fromID, toID int64) ([]Message, error)
	// GetPrefixBlocks returns the persisted prefix-block summary texts for
	// a session (context-engineering 04-04): the summary of every
	// entry_type='compaction' row, ordered chronologically (by id). No
	// compaction rows -> nil slice, nil error.
	GetPrefixBlocks(sessionID string) ([]string, error)
	GetMessageBranches(sessionID string) ([]Branch, error)
	NavigateToBranch(sessionID string, targetMessageID int64) (oldLeaf int64, err error)
	GetTree(sessionID string) ([]TreeNode, error)
	ForkSession(sourceSessionID string, fromMessageID int64, newName string) (*Session, error)

	// Tool call operations
	SaveToolCalls(messageID int64, toolCalls []ToolCall) error
	// SaveMessagesWithToolCalls persists an exchange AND its tool calls in
	// ONE transaction (tool-call persistence leaf, wiring-gap-remediation
	// 05): messages insert as in SaveMessages, and toolCalls - keyed by the
	// INDEX of the messages slice entry the calls belong to (the
	// ChatMessagesToToolCalls shape) - are written with the inserted
	// message IDs. An empty map degrades to plain SaveMessages.
	SaveMessagesWithToolCalls(sessionID string, messages []Message, toolCalls map[int][]ToolCall) error
	GetToolCalls(messageID int64) ([]ToolCall, error)
	GetToolCallsForMessages(messageIDs []int64) (map[int64][]ToolCall, error)

	// Project operations
	SetProject(sessionID, projectID, projectPath string) error
	SetWorktree(sessionID, worktreeID, worktreePath string) error
	UpdateSessionsProjectPath(ctx context.Context, oldPath, newPath string) error
	// SetDetectionContext persists the client-side detection context (the
	// interactive client's CWD) so a session created with --cwd still
	// resolves that directory at turn time after a daemon restart. A nil
	// context clears it.
	SetDetectionContext(sessionID string, dc *DetectionContext) error
	// SetGoalID persists the explicitly bound goal on a session
	// (goal-completion leaf 03, C6 branch 1). An empty goalID clears it.
	SetGoalID(sessionID, goalID string) error
	// SetLifecycleHook wires the session teardown notification hook
	// (session-affinity plan Contract 5). The hook fires on every
	// archive/delete path and from the idle reaper. Typed-nil safe:
	// SetLifecycleHook(nil) and SetLifecycleHook((*T)(nil)) are no-ops.
	// Hook failures never propagate to store callers.
	SetLifecycleHook(hook SessionLifecycleHook)
	// SetEmployeeID persists the explicitly bound employee on a session
	// (goal-completion follow-up #5). An empty employeeID clears it.
	SetEmployeeID(sessionID, employeeID string) error
	// SetOrigin stamps the creation origin (session-origin-views C1: one
	// of the package Origin* constants, "" = legacy/unstamped) on a
	// session after Create/Ensure. It never bumps last_activity — origin
	// is a creation-time fact, not an activity. Errors on a missing row.
	SetOrigin(sessionID, origin string) error
	// SetEndReason persists the session close-path reason (session-fidelity
	// C-G1 / master GC9): reason must be one of the EndReason* enum values
	// (exact match; unknown values are a validation error and never mutate
	// the row). It never bumps last_activity. Errors on a missing row.
	SetEndReason(ctx context.Context, sessionID, reason string) error
	// SetPlanMode persists the per-session plan-mode collaboration flag
	// (dsh DSH-9c) so the toggle survives a daemon restart. It backs the
	// PlanModeController's PlanModePersistence seam; the durable read side
	// is Session.PlanMode via Get/List.
	SetPlanMode(sessionID string, on bool) error

	// F-04 FIX: Allow per-session fence override for --nofence CLI flag.
	SetNoFence(sessionID string, noFence bool) error

	// SetForeground sets the client-declared foreground-session flag (D11).
	SetForeground(sessionID string, foreground bool) error

	// SetLastUserMessage records the timestamp of the most recent user
	// message on the session — the recency source for IsInteractive (D11).
	SetLastUserMessage(sessionID string, at time.Time) error

	// SetMessageEdges persists the session's derived dependency-edge
	// table (context-engineering leaf 05-03): MessageEdge{FromIdx, ToIdx}
	// are INDICES into the session's conversation message sequence (the
	// same index space as SelectBlocks membership — never the store's row
	// IDs; see store_edges.go for the key-space decision). Replace-on-
	// write: the latest freeze's derivation wins; an empty slice clears
	// the table. GetMessageEdges returns them ordered by (from_idx,
	// to_idx); no rows -> nil slice, nil error.
	SetMessageEdges(sessionID string, edges []MessageEdge) error
	GetMessageEdges(sessionID string) ([]MessageEdge, error)

	// ClearMessages removes all messages for a session, resetting the
	// conversation history. The session itself is preserved.
	ClearMessages(sessionID string) error
	// Search operations
	// SearchMessages performs FTS5 keyword search over session_messages.
	SearchMessages(ctx context.Context, query string, limit int) ([]MessageSearchResult, error)
	// SearchMessagesSubstring performs FTS5 trigram substring search over
	// session_messages (mid-word identifiers, paths, CJK), optionally scoped
	// to sessionID when non-empty.
	SearchMessagesSubstring(ctx context.Context, query string, limit int, sessionID string) ([]MessageSearchResult, error)
	// SearchMessagesSemantic performs vector similarity search over message embeddings.
	// Returns ErrSemanticUnavailable if no embedding index is available.
	SearchMessagesSemantic(ctx context.Context, embedding []float32, limit int) ([]MessageSearchResult, error)
	// StoreEmbedding persists an embedding for a message.
	StoreEmbedding(ctx context.Context, messageID int64, embedding []float32) error
	// UnembeddedMessages returns message IDs that have no embedding yet.
	UnembeddedMessages(ctx context.Context, limit int) ([]MessageSearchResult, error)

	// Thread operations (NEW)
	CreateThread(ctx context.Context, thread *Thread) error
	GetThread(ctx context.Context, threadID string) (*Thread, error)
	ListThreadsBySession(ctx context.Context, sessionID string) ([]*Thread, error)
	GetActiveThread(ctx context.Context, sessionID string) (*Thread, error)
	UpdateThread(ctx context.Context, thread *Thread) error
	DeleteThread(ctx context.Context, threadID string) error
	SetActiveThread(ctx context.Context, sessionID, threadID string) error

	// Designation operations
	GetDesignatedSessionIDs() ([]string, error)
	UpdateDesignation(sessionID string, status DesignationStatus, reason, priority string) error
	ClearDesignation(sessionID string) error

	// Child-descriptor persistence (01-delegation leaf 06 cold resume).
	// A durable child descriptor lets an interrupted/idle delegated child be
	// re-spawned from its record after a parent/daemon restart. The methods
	// are additive and neutral (JSON blob + lifecycle fields); the agent
	// layer maps its ChildRecord to and from this shape. Save upserts by
	// child_id (never fails a completed child turn at the caller — treat
	// errors as best-effort there).
	SaveChildDescriptor(ctx context.Context, rec ChildDescriptorRecord) error
	GetChildDescriptor(ctx context.Context, childID string) (ChildDescriptorRecord, error)
	RemoveChildDescriptor(ctx context.Context, childID string) error

	// Session collection operations (session-collections C1). Both stores
	// implement identical semantics: names are trimmed and unique per
	// owner, unknown collection ids return ErrCollectionNotFound, member
	// adds/removes are idempotent, member ordering is (position, added_at,
	// session_id), and deleting a session drops only its membership rows.
	CreateCollection(ctx context.Context, p CollectionCreateParams) (*Collection, error)
	UpdateCollection(ctx context.Context, id string, p CollectionUpdateParams) (*Collection, error)
	DeleteCollection(ctx context.Context, id string) error
	GetCollection(ctx context.Context, id string) (*Collection, error)
	ListCollections(ctx context.Context, ownerID string) ([]*Collection, error)
	AddCollectionMember(ctx context.Context, collectionID, sessionID, note, addedBy string) (*Collection, error)
	RemoveCollectionMember(ctx context.Context, collectionID, sessionID string) (*Collection, error)
	AddCollectionAutomation(ctx context.Context, collectionID, automationID, addedBy string) (*Collection, error)
	RemoveCollectionAutomation(ctx context.Context, collectionID, automationID string) (*Collection, error)
	CollectionIDsForSession(ctx context.Context, sessionID string) ([]string, error)
	ListCollectionMembers(ctx context.Context, collectionID string) ([]CollectionMember, error)
	ListCollectionAutomations(ctx context.Context, collectionID string) ([]CollectionAutomation, error)
}

// ChildDescriptorRecord is the durable, store-neutral persistence shape for a
// delegated child descriptor (01-delegation leaf 06). The agent layer owns the
// child* descriptor semantics; the session store only persists the payload it
// is handed, so it never imports internal/agent (which imports it). Errvar
// sentinels for a missing child live in child_descriptor.go.
type ChildDescriptorRecord struct {
	ChildID         string
	ParentSessionID string
	// SessionID is the child's sessions row id (additive lineage column,
	// session-fidelity C-E1): it makes the durable child descriptor joinable
	// to the child session row and its parent lineage.
	SessionID      string
	AgentID        string
	State          string
	DescriptorJSON []byte
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
