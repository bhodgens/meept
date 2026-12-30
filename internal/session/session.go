// Package session provides session management for multi-client attachment.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/bus"
	sid "github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// Session origin values (session-origin-views C1). Origin is the durable
// discriminator stamped at every creation site: it separates human-origin
// sessions (tui/cli/gui) from machine traffic (voice/employee/agent/mcp/
// telegram/daemon). Empty string = legacy/unknown (pre-column row or a
// creation site that has not stamped yet). Backfilled best-effort from
// legacy name patterns inside SQLiteStore.migrate().
const (
	// OriginTUI is a session created from the terminal UI.
	OriginTUI = "tui"
	// OriginCLI is a session created via the `meept` CLI.
	OriginCLI = "cli"
	// OriginGUI is a session created from the Flutter GUI surface.
	OriginGUI = "gui"
	// OriginVoice is a session minted by a voice call leg.
	OriginVoice = "voice"
	// OriginEmployee is a standing employee session (emp-sess-*).
	OriginEmployee = "employee"
	// OriginAgent is a session spawned by an agent (delegation/subagent).
	OriginAgent = "agent"
	// OriginMCP is a session created through the MCP transport.
	OriginMCP = "mcp"
	// OriginTelegram is a session created by the Telegram channel.
	OriginTelegram = "telegram"
	// OriginDaemon is a session created by daemon-internal machinery.
	OriginDaemon = "daemon"
)

// validOrigins is the C1 origin value set. The empty string (legacy /
// unstamped) is a valid value; anything else must be one of the Origin*
// constants. handleCreate validates client-supplied origins against it.
var validOrigins = map[string]bool{
	"":             true,
	OriginTUI:      true,
	OriginCLI:      true,
	OriginGUI:      true,
	OriginVoice:    true,
	OriginEmployee: true,
	OriginAgent:    true,
	OriginMCP:      true,
	OriginTelegram: true,
	OriginDaemon:   true,
}

// Session end-reason taxonomy (session-fidelity C-G1 / master GC9). Written
// by the close paths (agent loop close, CLI close, new-session rotation,
// Archive, IdleReaper, cron completion, compression replacement, error
// terminations, lease takeover, import) into sessions.end_reason. Empty
// string = open/unknown (pre-column rows and live sessions).
const (
	// EndReasonAgentClose is written when the agent loop closes a session.
	EndReasonAgentClose = "agent_close"
	// EndReasonCLIClose is written when a CLI session closes (oneshot/interactive exit).
	EndReasonCLIClose = "cli_close"
	// EndReasonSessionNew is written on the previous session when a new session rotates in.
	EndReasonSessionNew = "session_new"
	// EndReasonArchive is written by Archive() when no reason is already set.
	EndReasonArchive = "archive"
	// EndReasonIdleReap is written by the IdleReaper when a session goes idle.
	EndReasonIdleReap = "idle_reap"
	// EndReasonCronComplete is written when a scheduled-run session completes.
	EndReasonCronComplete = "cron_complete"
	// EndReasonCompressionReplaced is RESERVED: no session compression-child
	// seam exists in meept today (compaction replaces messages inside a
	// session, it never spawns a replacement child session), so nothing
	// writes this value. Kept in the enum surface so the C-G1 value list is
	// stable if such a seam is ever added.
	EndReasonCompressionReplaced = "compression_replaced"
	// EndReasonError is written when a session terminates due to an error.
	EndReasonError = "error"
	// EndReasonLeaseExpired is written on lease takeover after a turn was interrupted.
	EndReasonLeaseExpired = "lease_expired"
	// EndReasonImport is reserved for imported sessions.
	EndReasonImport = "import"
)

// validEndReasons is the C-G1 end-reason enum set. Only these exact strings
// are accepted by SetEndReason (no trimming/case folding).
var validEndReasons = map[string]bool{
	EndReasonAgentClose:          true,
	EndReasonCLIClose:            true,
	EndReasonSessionNew:          true,
	EndReasonArchive:             true,
	EndReasonIdleReap:            true,
	EndReasonCronComplete:        true,
	EndReasonCompressionReplaced: true,
	EndReasonError:               true,
	EndReasonLeaseExpired:        true,
	EndReasonImport:              true,
}

// ValidEndReasonsList is the human-readable end-reason value list quoted in
// validation errors.
const ValidEndReasonsList = "agent_close, cli_close, session_new, archive, idle_reap, cron_complete, compression_replaced, error, lease_expired, import"

// ValidateEndReason rejects values outside the C-G1 enum.
func ValidateEndReason(reason string) error {
	if !ValidEndReason(reason) {
		return fmt.Errorf("invalid end_reason %q: valid end reasons are %s", reason, ValidEndReasonsList)
	}
	return nil
}

// ValidEndReason reports whether reason is an accepted end-reason enum value.
func ValidEndReason(reason string) bool {
	return validEndReasons[reason]
}

// Constants for session management.
const (
	// BranchMain is the default branch ID for sessions.
	BranchMain = "main"

	// Map key constants for session payloads and queries.
	KeyStatus    = "status"
	KeyMessage   = "message"
	KeySessionID = "session_id"
)

// DesignationStatus represents the status of a session designation.
type DesignationStatus string

const (
	DesignationNone             DesignationStatus = "none"
	DesignationWaitingHuman     DesignationStatus = "waiting_human"
	DesignationHumanResponded   DesignationStatus = "human_responded"
	DesignationBotThinking      DesignationStatus = "bot_thinking"
	DesignationRequiresApproval DesignationStatus = "requires_approval"
)

// SessionDesignation tracks a session's special status requiring attention.
type SessionDesignation struct {
	Status         DesignationStatus `json:"status"`
	Reason         string            `json:"reason"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	AcknowledgedAt *time.Time        `json:"acknowledged_at,omitempty"`
	Priority       string            `json:"priority"` // low, normal, high, urgent
}

// DetectionContext captures client-side context for session creation.
type DetectionContext struct {
	CWD               string   `json:"cwd,omitempty"`
	DetectedProjectID string   `json:"detected_project_id,omitempty"`
	CLIArgs           []string `json:"cli_args,omitempty"`
	// GitRepoRoot / GitBranch record the git identity of the session's
	// working directory (C-B2): the absolute repo root and the current
	// branch (empty on detached HEAD). Stored inside the existing
	// detection_context JSON column; omitempty keeps legacy rows
	// byte-identical when no git identity was resolved.
	GitRepoRoot string `json:"git_repo_root,omitempty"`
	GitBranch   string `json:"git_branch,omitempty"`
}

// ProjectBinding identifies a project a session can be bound to: its stable
// ID plus the local working directory turns should run in.
type ProjectBinding struct {
	ID   string
	Path string
	// GitRoot / Branch carry the project's recorded git identity (C-B2)
	// when the resolver can supply it. The daemon adapter fills them from
	// the project row (GitRoot is empty for a non-git local project);
	// resolvers that leave them empty fall back to a live git probe of
	// Path. Used to populate DetectionContext.GitRepoRoot/GitBranch on the
	// RPC session.create path.
	GitRoot string
	Branch  string
}

// ProjectResolver is the narrow project-manager surface the session handler
// needs to bind a NEW session to a project by itself. The daemon adapts
// *project.ProjectManager onto it; package session must not import package
// project (dependency direction: daemon -> {session, project}).
//
// Binding is PER-SESSION: the RPC session.create path resolves the explicit
// project_id or the client's detection-context CWD, and otherwise leaves the
// session UNBOUND. It never consults the global active project.
type ProjectResolver interface {
	// GetProject returns the project with the given id.
	GetProject(ctx context.Context, id string) (*ProjectBinding, error)
	// CreateOrResolveProject resolves a filesystem path into a project,
	// registering it when unknown.
	CreateOrResolveProject(ctx context.Context, path string) (*ProjectBinding, error)
}

// AutoProjectMinter is the OPTIONAL capability the auto-project mint needs
// on top of ProjectResolver (sessions.auto_project "on"): provision a NEW
// project directory at path — mkdir, git init, register — and return its
// binding. The plain CreateOrResolveProject lane does not suffice: its
// absolute-path lane registers EXISTING directories without provisioning
// new ones. Resolvers without this capability leave minting disabled (the
// session stays UNBOUND with a warning), so the interface can evolve
// without breaking other ProjectResolver implementations.
type AutoProjectMinter interface {
	MintProject(ctx context.Context, path string) (*ProjectBinding, error)
}

// Session represents an active conversation session that can be shared
// by multiple clients.
//
//nolint:revive // stutter with package name is intentional for API clarity
type Session struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// DescriptionUserSet marks the description as USER-authored (a rename).
	// Auto-naming paths (session.generate_description / session.refresh_title)
	// must never overwrite a user-set description; they may still update Name.
	// Legacy rows default false = pre-marker behavior. Written only through
	// Store.UpdateDescription (the user rename lane); Store.UpdateDescriptionAuto
	// (the auto-namer lane) is a no-op while it is set.
	DescriptionUserSet bool      `json:"description_user_set,omitempty"`
	ConversationID     string    `json:"conversation_id"` // DEPRECATED: use thread.ConversationID
	CreatedAt          time.Time `json:"created_at"`
	LastActivity       time.Time `json:"last_activity"`
	AttachedClients    []string  `json:"attached_clients"`
	WorkerIDs          []string  `json:"worker_ids,omitempty"`
	LeafMessageID      *int64    `json:"leaf_message_id,omitempty"`
	// Session lineage (session-fidelity C-E1): the parent session, the link
	// kind (fork|delegate|continuation) and the source message at fork time.
	// Additive omitempty JSON keys; empty/zero means no parent (root).
	ParentSessionID  string            `json:"parent_session_id,omitempty"`
	ParentKind       string            `json:"parent_kind,omitempty"`
	ParentMessageID  int64             `json:"parent_message_id,omitempty"`
	ProjectID        string            `json:"project_id,omitempty"`
	ProjectPath      string            `json:"project_path,omitempty"`
	WorktreeID       string            `json:"worktree_id,omitempty"`
	WorktreePath     string            `json:"worktree_path,omitempty"`
	DetectionContext *DetectionContext `json:"detection_context,omitempty"`
	NoFence          bool              `json:"no_fence,omitempty"`

	// Archived indicates the session has been soft-archived. Archived sessions
	// are excluded from the default visible set and sort to the bottom of
	// listings; their data is preserved.
	Archived bool `json:"archived,omitempty"`

	// EndReason is the durable close-path taxonomy (session-fidelity C-G1):
	// one of the EndReason* constants, or "" while open / for legacy rows.
	// Persisted in the additive sessions.end_reason column. Omitted from JSON
	// while empty.
	EndReason string `json:"end_reason,omitempty"`

	// Foreground is the client-declared foreground-session flag (D11): the
	// TUI/GUI sets it when the user has this session open and focused. It
	// makes IsInteractive return true regardless of message recency. WS
	// presence was explicitly NOT ratified as a signal.
	Foreground bool `json:"foreground,omitempty"`

	// LastUserMessageAt is the timestamp of the most recent USER message on
	// this session, written from the chat path (SetLastUserMessage). It is
	// the recency source for IsInteractive (D11/Q1) — Session.LastActivity
	// is NOT usable there because its writers are attach/store mutations,
	// never user messages.
	LastUserMessageAt time.Time `json:"last_user_message_at,omitzero"`

	// OwnerID is the multi-user principal owning this session (auth user id).
	// Empty string = unowned (legacy single-user mode): visible to everyone.
	// In multi-user mode, new sessions stamp the creating identity's UserID;
	// list/read APIs filter by owner unless the viewer is nil (unfiltered).
	OwnerID string `json:"owner_id,omitempty"`

	// GoalID is the explicitly bound goal for this session (goal-completion
	// leaf 03, C6 branch 1). Empty = no explicit binding; chat-path plan
	// creation falls through to the sole-active-goal / implicit-goal
	// branches. Persisted via Store.SetGoalID (goal_id column).
	GoalID string `json:"goal_id,omitempty"`

	// EmployeeID is the explicitly bound employee (AI employee id) for this
	// session (goal-completion follow-up #5). Empty = unbound: chat-path
	// goal anchoring falls back to the daemon's sole employee (or stays
	// goal-less when zero or several exist). Set when a chat session is
	// explicitly routed to an employee. Persisted via Store.SetEmployeeID
	// (employee_id column), mirroring the goal_id precedent.
	EmployeeID string `json:"employee_id,omitempty"`

	// Origin is the durable creation-origin discriminator
	// (session-origin-views C1): one of the package Origin* constants, or
	// "" for legacy/unstamped rows. Persisted via the sessions.origin
	// column (additive migration + name-pattern backfill in migrate());
	// stamped at creation sites through Store.SetOrigin (leaf 02 wires the
	// call sites). Marshals WITHOUT omitempty: contract C3 requires the
	// "origin" key on every list row, "" included (gate SO-01).
	Origin string `json:"origin"`

	// Agents is the DISTINCT non-empty session_messages.agent_id set for
	// this session, projected by List/ListFiltered from ONE grouped query
	// (never per-row). It is a read projection, never written through the
	// Session struct. Marshals WITHOUT omitempty so every list row carries
	// the key — an agent-less session gets [], never a missing key (C3,
	// gate SO-05).
	Agents []string `json:"agents"`

	// MessageCount is the persisted message count for this session — the
	// COUNT(*) over session_messages, i.e. the SAME total GET
	// /api/v1/sessions/{id}/messages reports. It is projected by
	// List/ListFiltered from ONE grouped aggregate query covering the
	// whole page (issue #283: the GUI session list used to paint one
	// count request per row), never a per-row query. Read projection
	// only; nothing writes it through the Session struct.
	//
	// Pointer with omitempty on purpose: every list row carries the key
	// (an empty session reports 0), while payloads that never joined the
	// aggregate (Get, Create, GetMostRecent) omit it instead of claiming
	// a false 0. Use Store.GetMessageCount for an exact single-session
	// count.
	MessageCount *int `json:"message_count,omitempty"`

	// PlanMode is the per-session plan-mode collaboration flag (dsh
	// DSH-9c): durable so a daemon restart does not drop an active
	// plan-mode session back to execution mode. Written via
	// Store.SetPlanMode (plan_mode column); read through Get/List. It
	// backs the PlanModeController's PlanModePersistence seam — the
	// controller keeps its process-local view and consults the store on
	// a cache miss.
	PlanMode bool `json:"plan_mode,omitempty"`

	// Thread-based context partitioning (NEW)
	Threads        map[string]*Thread `json:"threads,omitempty"` // threadID -> Thread
	ActiveThreadID string             `json:"active_thread_id,omitempty"`

	// Session designation (Plan 4.1)
	Designation *SessionDesignation `json:"designation,omitempty"`

	// designationHistory is an optional store for recording designation transitions.
	// When nil, SetDesignation skips history recording (nil-safe).
	designationHistory DesignationHistoryStore `json:"-"`
}

// SessionRef is the compact lineage wire shape for an ancestor or child
// session (session-fidelity C-E2). All keys are always emitted (no omitempty)
// so clients can rely on the exact shape.
type SessionRef struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Origin       string    `json:"origin"`
	ParentKind   string    `json:"parent_kind"`
	CreatedAt    time.Time `json:"created_at"`
	LastActivity time.Time `json:"last_activity"`
}

// Lineage is the C-E2 session.lineage response payload.
type Lineage struct {
	Ancestors []SessionRef `json:"ancestors"`
	Children  []SessionRef `json:"children"`
}

// LineageQuerier is the store capability behind lineage queries. Both
// SQLiteStore and MemoryStore implement it (store_lineage.go).
type LineageQuerier interface {
	GetChildren(ctx context.Context, sessionID string) ([]Session, error)
	GetAncestors(ctx context.Context, sessionID string) ([]Session, error)
}

// NewSessionRef projects a Session onto the compact lineage wire shape.
func NewSessionRef(sess Session) SessionRef {
	return SessionRef{
		ID:           sess.ID,
		Name:         sess.Name,
		Description:  sess.Description,
		Origin:       sess.Origin,
		ParentKind:   sess.ParentKind,
		CreatedAt:    sess.CreatedAt,
		LastActivity: sess.LastActivity,
	}
}

// sessionRefs converts lineage rows to wire refs, always returning a non-nil
// slice so empty arrays marshal as [], never null.
func sessionRefs(sessions []Session) []SessionRef {
	out := make([]SessionRef, 0, len(sessions))
	for _, sess := range sessions {
		out = append(out, NewSessionRef(sess))
	}
	return out
}

// GetLineage returns the ancestors and children of sessionID. A missing
// session row is an error; a store without lineage capability returns empty
// lists.
func GetLineage(ctx context.Context, st Store, sessionID string) (*Lineage, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("get session lineage: session id required")
	}
	if st == nil {
		return nil, fmt.Errorf("get session lineage: nil store")
	}
	if st.Get(sessionID) == nil {
		return nil, fmt.Errorf("session not found: %s", sessionID)
	}
	out := &Lineage{Ancestors: []SessionRef{}, Children: []SessionRef{}}
	q, ok := st.(LineageQuerier)
	if !ok {
		return out, nil
	}
	anc, err := q.GetAncestors(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session lineage %s: %w", sessionID, err)
	}
	kids, err := q.GetChildren(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session lineage %s: %w", sessionID, err)
	}
	out.Ancestors = sessionRefs(anc)
	out.Children = sessionRefs(kids)
	return out, nil
}

// LineageSessionIDs returns sessionID plus its ancestor ids (nearest parent
// first) from a lineage-capable store. Used by include_lineage task queries;
// a store without lineage capability yields just sessionID.
func LineageSessionIDs(ctx context.Context, st Store, sessionID string) ([]string, error) {
	ids := []string{sessionID}
	if st == nil {
		return ids, nil
	}
	q, ok := st.(LineageQuerier)
	if !ok {
		return ids, nil
	}
	anc, err := q.GetAncestors(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{sessionID: true}
	for _, a := range anc {
		if a.ID == "" || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		ids = append(ids, a.ID)
	}
	return ids, nil
}

// GetActiveThread returns the currently active thread.
func (s *Session) GetActiveThread() *Thread {
	if s.ActiveThreadID == "" || s.Threads == nil {
		return nil
	}
	return s.Threads[s.ActiveThreadID]
}

// GetOrCreateThread returns existing thread or creates new one.
func (s *Session) GetOrCreateThread(threadID, topicLabel string) *Thread {
	if s.Threads == nil {
		s.Threads = make(map[string]*Thread)
	}

	if thread, exists := s.Threads[threadID]; exists {
		return thread
	}

	thread := &Thread{
		ID:             threadID,
		SessionID:      s.ID,
		TopicLabel:     topicLabel,
		ConversationID: s.ConversationID + "-" + threadID, // Unique per thread
		CreatedAt:      time.Now().UTC(),
		LastActivityAt: time.Now().UTC(),
		IsActive:       true,
	}

	// Deactivate other threads
	for _, t := range s.Threads {
		t.IsActive = false
	}
	thread.IsActive = true
	s.ActiveThreadID = threadID
	s.Threads[threadID] = thread

	return thread
}

// SetDesignation sets the session's designation status.
// If a DesignationHistoryStore is attached, the transition is recorded.
func (s *Session) SetDesignation(status DesignationStatus, reason, priority string) {
	now := time.Now()
	var fromStatus DesignationStatus
	if s.Designation != nil {
		fromStatus = s.Designation.Status
	} else {
		fromStatus = DesignationNone
	}

	if s.Designation == nil {
		s.Designation = &SessionDesignation{
			Status:    status,
			Reason:    reason,
			Priority:  priority,
			CreatedAt: now,
			UpdatedAt: now,
		}
	} else {
		s.Designation.Status = status
		s.Designation.Reason = reason
		s.Designation.Priority = priority
		s.Designation.UpdatedAt = now
	}

	// Record the transition if a history store is attached.
	// Skip recording if the status did not actually change.
	if s.designationHistory != nil && fromStatus != status {
		ctx := context.Background()
		if err := s.designationHistory.Record(ctx, s.ID, fromStatus, status, reason); err != nil {
			// History recording is best-effort; don't fail the designation.
			slog.Warn("failed to record designation history",
				"session_id", s.ID,
				"from", string(fromStatus),
				"to", string(status),
				"error", err)
		}
	}
}

// SetDesignationHistoryStore attaches a store for recording designation transitions.
// Pass nil to disable history recording. Nil-guarded per CLAUDE.md rules.
func (s *Session) SetDesignationHistoryStore(store DesignationHistoryStore) {
	if s != nil {
		s.designationHistory = store
	}
}

// ClearDesignation clears the session's designation.
func (s *Session) ClearDesignation() {
	s.Designation = nil
}

// HasDesignation returns true if the session has an active designation.
func (s *Session) HasDesignation() bool {
	return s.Designation != nil && s.Designation.Status != DesignationNone
}

// MemoryStore manages sessions with thread-safe operations (in-memory, non-persistent).
type MemoryStore struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	messages map[string][]Message // sessionID -> messages

	// childDescs holds durable child records (delegation cold-resume, leaf 06)
	// for the in-memory (non-daemon / test) store.
	childDescs map[string]ChildDescriptorRecord

	// messageEdges is the in-memory dependency-edge table (leaf 05-03,
	// store_edges.go): sessionID -> edges in (from, to) order.
	messageEdges map[string][]MessageEdge

	logger *slog.Logger

	// lifecycleHook is the Contract 5 teardown notification hook. Access
	// is guarded by mu and fire points collect under the lock, then invoke
	// outside it (see storeLifecycleMixin in lifecycle.go).
	storeLifecycleMixin
}

// NewMemoryStore creates a new in-memory session store.
// For persistent sessions, use NewSQLiteStore instead.
func NewMemoryStore(logger *slog.Logger) *MemoryStore {
	if logger == nil {
		logger = slog.Default()
	}
	return &MemoryStore{
		sessions:   make(map[string]*Session),
		messages:   make(map[string][]Message),
		childDescs: make(map[string]ChildDescriptorRecord),
		logger:     logger,
	}
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// CreateSession creates a session in memory through the atomic C-A2 shape
// (single construction, origin validated, empty Name -> "default", zero
// CreatedAt -> now, last_activity = created_at).
func (s *MemoryStore) CreateSession(ctx context.Context, p CreateParams) (Session, error) {
	sess, err := s.createSession(ctx, p)
	if err != nil {
		return Session{}, err
	}
	return *sess, nil
}

// createSession is the pointer-returning implementation behind CreateSession.
// It stores and returns the same *Session pointer Get exposes.
func (s *MemoryStore) createSession(ctx context.Context, p CreateParams) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	if err := validateCreateOrigin(p.Origin); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	id := p.ID
	if id == "" {
		hexID, err := randomHex(8)
		if err != nil {
			return nil, fmt.Errorf("failed to generate session ID: %w", err)
		}
		id = "session-" + hexID
	}
	convID := id
	if p.CreateConversationID || p.ID == "" {
		hexConv, err := randomHex(8)
		if err != nil {
			return nil, fmt.Errorf("failed to generate conversation ID: %w", err)
		}
		convID = "conv-" + hexConv
	}
	name := p.Name
	if name == "" {
		name = "default"
	}
	now := p.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	var dcPtr *DetectionContext
	if !p.DetectionContext.isZero() {
		dc := p.DetectionContext
		dcPtr = &dc
	}
	sess := &Session{
		ID:                 id,
		Name:               name,
		Description:        p.Description,
		DescriptionUserSet: p.DescriptionUserSet,
		ConversationID:     convID,
		CreatedAt:          now,
		LastActivity:       now,
		AttachedClients:    []string{},
		WorkerIDs:          []string{},
		ProjectID:          p.ProjectID,
		ProjectPath:        p.ProjectPath,
		DetectionContext:   dcPtr,
		GoalID:             p.GoalID,
		Origin:             p.Origin,
	}

	s.mu.Lock()
	// Store parity with SQLiteStore.insertSessionLocked: the SQLite create
	// writes sessions.id as a PRIMARY KEY, so a caller-supplied id that
	// already exists errors. Silently overwriting here would swap out the
	// existing session (and its messages) in the map while the same create
	// against SQLite is refused — same API, opposite outcomes.
	if _, exists := s.sessions[id]; exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("failed to create session: session id %q already exists", id)
	}
	s.sessions[id] = sess
	s.mu.Unlock()
	s.logger.Info("Session created", "id", id, "name", name, "origin", p.Origin)
	return sess, nil
}

// Create creates a new session.
func (s *MemoryStore) Create(name string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := randomHex(8)
	if err != nil {
		return nil, fmt.Errorf("failed to generate session ID: %w", err)
	}
	id = "session-" + id

	convID, err := randomHex(8)
	if err != nil {
		return nil, fmt.Errorf("failed to generate conversation ID: %w", err)
	}

	session := &Session{
		ID:              id,
		Name:            name,
		ConversationID:  "conv-" + convID,
		CreatedAt:       time.Now().UTC(),
		LastActivity:    time.Now().UTC(),
		AttachedClients: []string{},
		WorkerIDs:       []string{},
	}

	s.sessions[id] = session
	s.logger.Info("Session created", "id", id, "name", name)
	return session, nil
}

// Ensure returns the session row for id, creating it in the same map Create
// uses when the row is missing. conversation_id equals id so the standing
// employee session is one identity for both lookup keys. Idempotent.
func (s *MemoryStore) Ensure(id, name string) (*Session, error) {
	if id == "" {
		return nil, fmt.Errorf("session id required")
	}
	if name == "" {
		// C-A2 (2026-12-28): empty Name defaults to the stable "default"
		// slug, never name=id (the legacy coercion).
		name = "default"
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing := s.sessions[id]; existing != nil {
		return existing, nil
	}

	now := time.Now().UTC()
	sess := &Session{
		ID:              id,
		Name:            name,
		ConversationID:  id,
		CreatedAt:       now,
		LastActivity:    now,
		AttachedClients: []string{},
		WorkerIDs:       []string{},
	}
	s.sessions[id] = sess
	s.logger.Info("Session ensured", "id", id, "name", name)
	return sess, nil
}

// Get returns a session by ID.
func (s *MemoryStore) Get(id string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[id]
}

// GetByConversationID retrieves a session by its conversation ID.
func (s *MemoryStore) GetByConversationID(conversationID string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, session := range s.sessions {
		if session.ConversationID == conversationID {
			return session
		}
	}
	return nil
}

// GetMostRecent returns the restore-policy session (aligned restore
// policy, bughunt wave2 finding 4 — see Store.GetMostRecent): the most
// recent NON-ARCHIVED session WITH history (LeafMessageID set), falling
// back to the most recent non-archived session, nil when only archived
// sessions exist. Mirrors the GUI's findMostRecentSessionWithHistory →
// findReusableEmptySession chain (commit b7a20820) and SQLiteStore.
func (s *MemoryStore) GetMostRecent() *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var mostRecentWithHistory, mostRecentEmpty *Session
	for _, session := range s.sessions {
		if session.Archived {
			continue
		}
		if session.LeafMessageID != nil {
			if mostRecentWithHistory == nil || session.LastActivity.After(mostRecentWithHistory.LastActivity) {
				mostRecentWithHistory = session
			}
		} else if mostRecentEmpty == nil || session.LastActivity.After(mostRecentEmpty.LastActivity) {
			mostRecentEmpty = session
		}
	}
	if mostRecentWithHistory != nil {
		return mostRecentWithHistory
	}
	return mostRecentEmpty
}

// List returns all sessions that have assistant responses.
// Legacy identity: List() == ListFiltered(nil) (session-origin-views C2).
func (s *MemoryStore) List() ([]*Session, error) {
	return s.ListFiltered(nil)
}

// ListFiltered returns sessions whose Origin is in originAny. An empty or
// nil originAny lists EVERYTHING unchanged (C2: absent filter = ALL — a
// filter is an allow-list narrowing, it never surfaces new rows). Rows are
// sorted exactly as List sorts them (last_activity DESC), and every row
// carries the agents projection (C3): the DISTINCT non-empty AgentID set of
// its stored messages, computed once per listing via a single map pass —
// never per-row queries (SQLite parity: one grouped SELECT).
func (s *MemoryStore) ListFiltered(originAny []string) ([]*Session, error) {
	// Full write lock, not RLock: ListFiltered is a Store method (mutex
	// contract) and mutates the shared Session pointers it returns (Agents
	// projection; MemoryStore hands out stored pointers, no copy), so an
	// RLock would race against itself under concurrent listings.
	s.mu.Lock()
	defer s.mu.Unlock()

	var allow map[string]bool
	if len(originAny) > 0 {
		allow = make(map[string]bool, len(originAny))
		for _, o := range originAny {
			allow[o] = true
		}
	}

	sessions := make([]*Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		// Filter: only include sessions with at least one assistant message
		msgs := s.messages[session.ID]
		hasResponse := false
		for _, msg := range msgs {
			if msg.Role == "assistant" {
				hasResponse = true
				break
			}
		}
		if !hasResponse {
			continue
		}
		if allow != nil && !allow[session.Origin] {
			continue
		}
		sessions = append(sessions, session)
	}

	// One pass over the messages map fans agent ids onto rows (C3 agents
	// projection; empty session -> empty slice, key always present).
	agentsBySession := make(map[string][]string, len(s.sessions))
	agentSeen := make(map[string]map[string]bool, len(s.messages))
	for sessionID, msgs := range s.messages {
		for _, msg := range msgs {
			if msg.AgentID == "" {
				continue
			}
			seen := agentSeen[sessionID]
			if seen == nil {
				seen = map[string]bool{}
				agentSeen[sessionID] = seen
			}
			if seen[msg.AgentID] {
				continue
			}
			seen[msg.AgentID] = true
			agentsBySession[sessionID] = append(agentsBySession[sessionID], msg.AgentID)
		}
	}
	for _, sess := range sessions {
		agents := agentsBySession[sess.ID]
		if agents == nil {
			agents = []string{}
		}
		sort.Strings(agents)
		sess.Agents = agents
		// message_count projection (issue #283): the in-memory store
		// already holds the message slice, so the count is a map lookup
		// on the same single pass — no per-row query exists here to
		// begin with, and the value matches GetMessageCount exactly.
		n := len(s.messages[sess.ID])
		sess.MessageCount = &n
	}

	// Sort by last activity descending
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].LastActivity.After(sessions[j].LastActivity)
	})

	return sessions, nil
}

// CreateForOwner creates a new session stamped with an owner (multi-user
// mode). An empty OwnerID produces the same result as Create. Rides the
// atomic C-A2 create shape so project/detection/description/origin all land
// in the same construction.
func (s *MemoryStore) CreateForOwner(ctx context.Context, req CreateForOwnerRequest) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	if err := validateCreateOrigin(req.Origin); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	sess, err := s.CreateSession(ctx, CreateParams{
		Name:                 req.Name,
		Description:          req.Description,
		DescriptionUserSet:   req.DescriptionUserSet,
		Origin:               req.Origin,
		ProjectID:            req.ProjectID,
		ProjectPath:          req.ProjectPath,
		DetectionContext:     req.DetectionContext,
		CreateConversationID: true,
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if stored := s.sessions[sess.ID]; stored != nil {
		stored.OwnerID = req.OwnerID
		sess.OwnerID = req.OwnerID
	}
	s.mu.Unlock()
	s.logger.Info("Session created", "id", sess.ID, "name", sess.Name, "owner_id", req.OwnerID)
	return &sess, nil
}

// ListForViewer returns sessions visible to viewer. A nil viewer is
// unfiltered (legacy behavior); a viewer with a UserID also sees unowned
// sessions so pre-multiuser data remains reachable. The has-assistant-message
// visibility rule of MemoryStore.List applies unchanged.
func (s *MemoryStore) ListForViewer(ctx context.Context, viewer *Viewer) ([]*Session, error) {
	if viewer == nil || viewer.UserID == "" {
		return s.List()
	}
	return OwnedListFallback(ctx, Store(s), viewer)
}

// GetForViewer returns the session with id if it exists and is visible to
// viewer; otherwise nil.
func (s *MemoryStore) GetForViewer(_ context.Context, viewer *Viewer, id string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !VisibleTo(s.sessions[id], viewer) {
		return nil
	}
	return s.sessions[id]
}

// Delete removes a session.
func (s *MemoryStore) Delete(id string) bool {
	s.mu.Lock()
	sess, exists := s.sessions[id]
	if !exists {
		s.mu.Unlock()
		return false
	}
	// Capture the alternate identity under the lock BEFORE removal: the
	// hook fires post-delete, where a store Get can no longer resolve it.
	var conversationID string
	if sess != nil {
		conversationID = sess.ConversationID
	}

	delete(s.sessions, id)
	delete(s.messages, id)
	s.removeSessionCollectionMembers(id)
	// Collect the hook fire under the lock; invoke AFTER unlock (repo
	// invariant: never hold a mutex across the hook call).
	fires := s.collectLockedWithAlternate(s.logger, SessionEventDelete, id, conversationID)
	s.mu.Unlock()

	s.logger.Info("Session deleted", "id", id)
	fireLifecycle(s.logger, fires...)
	return true
}

// Attach adds a client to a session.
func (s *MemoryStore) Attach(sessionID, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	// Check if already attached
	if slices.Contains(session.AttachedClients, clientID) {
		return nil // Already attached
	}

	session.AttachedClients = append(session.AttachedClients, clientID)
	session.LastActivity = time.Now().UTC()
	s.logger.Info("Client attached to session", "session", sessionID, "client", clientID)
	return nil
}

// Detach removes a client from a session.
func (s *MemoryStore) Detach(sessionID, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	for i, c := range session.AttachedClients {
		if c == clientID {
			session.AttachedClients = append(session.AttachedClients[:i], session.AttachedClients[i+1:]...)
			session.LastActivity = time.Now().UTC()
			s.logger.Info("Client detached from session", "session", sessionID, "client", clientID)
			return nil
		}
	}

	return nil // Client wasn't attached
}

// UpdateActivity updates the last activity timestamp.
func (s *MemoryStore) UpdateActivity(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if session, exists := s.sessions[sessionID]; exists {
		session.LastActivity = time.Now().UTC()
		return nil
	}
	return fmt.Errorf("session not found: %s", sessionID)
}

// AddWorker adds a worker ID to a session.
func (s *MemoryStore) AddWorker(sessionID, workerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	if slices.Contains(session.WorkerIDs, workerID) {
		return nil
	}

	session.WorkerIDs = append(session.WorkerIDs, workerID)
	session.LastActivity = time.Now().UTC()
	return nil
}

// RemoveWorker removes a worker ID from a session.
func (s *MemoryStore) RemoveWorker(sessionID, workerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	for i, w := range session.WorkerIDs {
		if w == workerID {
			session.WorkerIDs = append(session.WorkerIDs[:i], session.WorkerIDs[i+1:]...)
			session.LastActivity = time.Now().UTC()
			return nil
		}
	}

	return nil
}

// SaveMessages batch-inserts messages for a session. Mirrors SQLiteStore's
// last_activity bump (GC1/C-A1): the session's LastActivity advances to the
// newer of its prior value and the newest message timestamp; an existing
// newer value is preserved and zero timestamps are ignored.
func (s *MemoryStore) SaveMessages(sessionID string, messages []Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	existing := s.messages[sessionID]
	nextID := int64(len(existing) + 1)
	var newest time.Time
	for i := range messages {
		messages[i].ID = nextID + int64(i)
		messages[i].SessionID = sessionID
		if messages[i].Timestamp.After(newest) {
			newest = messages[i].Timestamp
		}
	}
	s.messages[sessionID] = append(existing, messages...)
	if !newest.IsZero() && newest.After(sess.LastActivity) {
		sess.LastActivity = newest.UTC()
	}
	return nil
}

// GetMessages retrieves messages for a session with pagination.
func (s *MemoryStore) GetMessages(sessionID string, offset, limit int) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	if offset >= len(msgs) {
		return nil, nil
	}
	end := min(offset+limit, len(msgs))
	result := make([]Message, end-offset)
	copy(result, msgs[offset:end])
	return result, nil
}

// GetMessageCount returns the number of messages in a session.
func (s *MemoryStore) GetMessageCount(sessionID string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.messages[sessionID]), nil
}

// ClearMessages removes all messages for a session, resetting the
// conversation history. The session itself is preserved. Also resets the
// leaf pointer, threads, and active thread so no stale state lingers.
func (s *MemoryStore) ClearMessages(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	delete(s.messages, sessionID)
	sess.LeafMessageID = nil
	sess.Threads = nil
	sess.ActiveThreadID = ""
	return nil
}

// UpdateDescription updates a session's description. This is the USER
// rename lane: it stamps DescriptionUserSet so auto-namers never overwrite
// the user's choice (see UpdateDescriptionAuto).
func (s *MemoryStore) UpdateDescription(sessionID, description string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.Description = description
	session.DescriptionUserSet = true
	return nil
}

// UpdateDescriptionAuto is the auto-namer lane: it writes the description
// only when the user has not renamed the session. Returns (false, nil)
// when a user-set description is preserved.
func (s *MemoryStore) UpdateDescriptionAuto(sessionID, description string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return false, fmt.Errorf("session not found: %s", sessionID)
	}
	if session.DescriptionUserSet {
		return false, nil
	}
	session.Description = description
	return true, nil
}

// UpdateName updates a session's name.
func (s *MemoryStore) UpdateName(sessionID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.Name = name
	return nil
}

// Archive sets the archived flag on a session. Pass archived=true to archive,
// false to unarchive. Returns an error if the session doesn't exist.
// Archiving (teardown) fires the SessionLifecycleHook with SessionEventArchive
// outside the store lock; unarchiving does not fire the hook.
func (s *MemoryStore) Archive(sessionID string, archived bool) error {
	s.mu.Lock()

	session, exists := s.sessions[sessionID]
	if !exists {
		s.mu.Unlock()
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.Archived = archived
	// C-G1 archive writer: record end_reason=archive only when no other close
	// path already set a reason (leaf 01 note: never overwrite).
	if archived && session.EndReason == "" {
		session.EndReason = EndReasonArchive
	}
	// Collect under the lock; fire after unlock.
	var fires []lifecycleFire
	if archived {
		fires = s.collectLocked(s.logger, SessionEventArchive, sessionID)
	}
	s.mu.Unlock()

	fireLifecycle(s.logger, fires...)
	return nil
}

// SetEndReason persists the session close-path reason (C-G1) on the
// in-memory session. reason must be one of the EndReason* enum values.
func (s *MemoryStore) SetEndReason(_ context.Context, sessionID, reason string) error {
	if err := ValidateEndReason(reason); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.EndReason = reason
	return nil
}

// UpdateDesignation sets the session's designation status.
func (s *MemoryStore) UpdateDesignation(sessionID string, status DesignationStatus, reason, priority string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	session.SetDesignation(status, reason, priority)
	return nil
}

// GetDesignatedSessionIDs returns session IDs with active designation, ordered by priority.
func (s *MemoryStore) GetDesignatedSessionIDs() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	type sessionPriority struct {
		id    string
		order int
	}
	prios := make([]*sessionPriority, 0)
	for _, sess := range s.sessions {
		if sess.HasDesignation() {
			var order int
			switch sess.Designation.Priority {
			case "urgent":
				order = 0
			case "high":
				order = 1
			case "normal":
				order = 2
			case "low":
				order = 3
			default:
				order = 4
			}
			prios = append(prios, &sessionPriority{id: sess.ID, order: order})
		}
	}
	sort.Slice(prios, func(i, j int) bool { return prios[i].order < prios[j].order })
	ids := make([]string, len(prios))
	for i, p := range prios {
		ids[i] = p.id
	}
	return ids, nil
}

// ClearDesignation clears the session's designation.
func (s *MemoryStore) ClearDesignation(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	session.ClearDesignation()
	return nil
}

// SetProject sets the project for a session.
func (s *MemoryStore) SetProject(sessionID, projectID, projectPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.ProjectID = projectID
	session.ProjectPath = projectPath
	return nil
}

// SetDetectionContext persists the client-side detection context on a
// session. MemoryStore returns the same *Session pointer from Get, so the
// assignment is the persistence; this exists for parity with SQLiteStore
// (where it writes the detection_context column) and to keep the Store
// interface honest.
func (s *MemoryStore) SetDetectionContext(sessionID string, dc *DetectionContext) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.DetectionContext = dc
	return nil
}

// SetGoalID persists the explicitly bound goal on a session (goal-completion
// leaf 03, C6 branch 1). An empty goalID clears the binding. MemoryStore
// returns the same *Session pointer from Get, so the assignment is the
// persistence; this exists for parity with SQLiteStore (which writes the
// goal_id column).
func (s *MemoryStore) SetGoalID(sessionID, goalID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.GoalID = goalID
	return nil
}

// SetEmployeeID persists the explicitly bound employee on a session
// (goal-completion follow-up #5). An empty employeeID clears the binding.
// MemoryStore returns the same *Session pointer from Get, so the assignment
// is the persistence; this exists for parity with SQLiteStore (which writes
// the employee_id column).
func (s *MemoryStore) SetEmployeeID(sessionID, employeeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.EmployeeID = employeeID
	return nil
}

// SetOrigin stamps the creation origin (session-origin-views C1) on a
// session after Create/Ensure — the simplest seam for creation sites that
// cannot pass an origin through the constructor (they call SetOrigin
// immediately after Create). An unknown origin value is accepted verbatim
// (the constant set is a convention, not an enum wall; backfill/UI map
// known values, "" clears back to legacy). MemoryStore mirrors SQLiteStore:
// the field assignment IS the persistence (shared pointer, no recency bump).
func (s *MemoryStore) SetOrigin(sessionID, origin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.Origin = origin
	return nil
}

// SetPlanMode persists the per-session plan-mode collaboration flag
// (dsh DSH-9c). MemoryStore returns the same *Session pointer from Get, so
// the assignment is the persistence; this exists for parity with
// SQLiteStore (which writes the plan_mode column).
func (s *MemoryStore) SetPlanMode(sessionID string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.PlanMode = on
	return nil
}

// SetWorktree sets the worktree association for a session.
func (s *MemoryStore) SetWorktree(sessionID, worktreeID, worktreePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.WorktreeID = worktreeID
	session.WorktreePath = worktreePath
	return nil
}

// UpdateSessionsProjectPath updates all sessions whose project_path matches
// oldPath to newPath. Also bumps last_activity to match SQLiteStore behavior.
func (s *MemoryStore) UpdateSessionsProjectPath(ctx context.Context, oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for _, sess := range s.sessions {
		if sess.ProjectPath == oldPath {
			sess.ProjectPath = newPath
			sess.LastActivity = now
		}
	}
	return nil
}

// F-04 FIX: SetNoFence updates the per-session fence override flag.
func (s *MemoryStore) SetNoFence(sessionID string, noFence bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.NoFence = noFence
	return nil
}

// SetForeground updates the client-declared foreground-session flag (D11).
func (s *MemoryStore) SetForeground(sessionID string, foreground bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.Foreground = foreground
	return nil
}

// SetLastUserMessage records the timestamp of the most recent user message
// on the session — the recency source for IsInteractive (D11). Unlike
// UpdateActivity, this is written ONLY from the user-message path.
func (s *MemoryStore) SetLastUserMessage(sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.LastUserMessageAt = at
	return nil
}

// HasResponses checks if a session has any assistant messages.
func (s *MemoryStore) HasResponses(sessionID string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, msg := range s.messages[sessionID] {
		if msg.Role == "assistant" {
			return true, nil
		}
	}
	return false, nil
}

// Close is a no-op for in-memory store.
func (s *MemoryStore) Close() error {
	return nil
}

// GetLeafMessageID returns the current leaf message ID for a session.
func (s *MemoryStore) GetLeafMessageID(sessionID string) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}
	if session.LeafMessageID == nil {
		return 0, nil
	}
	return *session.LeafMessageID, nil
}

// SetLeafMessageID updates the leaf message ID for a session.
func (s *MemoryStore) SetLeafMessageID(sessionID string, messageID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	session.LeafMessageID = &messageID
	return nil
}

// GetMessagePath returns messages from root to the given leaf.
// For MemoryStore, this walks the flat message slice by ID.
func (s *MemoryStore) GetMessagePath(sessionID string, leafID int64) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	if len(msgs) == 0 {
		return nil, nil
	}

	// Find the leaf message index
	leafIdx := -1
	for i, msg := range msgs {
		if msg.ID == leafID {
			leafIdx = i
			break
		}
	}
	if leafIdx < 0 {
		return nil, fmt.Errorf("message %d not found in session %s", leafID, sessionID)
	}

	// Walk from the leaf back to root via ParentID chain
	var path []Message
	current := msgs[leafIdx]
	for {
		path = append(path, current)
		if current.ParentID == nil {
			break
		}
		// Find parent message
		found := false
		for _, msg := range msgs {
			if msg.ID == *current.ParentID {
				current = msg
				found = true
				break
			}
		}
		if !found {
			break
		}
	}

	// Reverse to get root-to-leaf order
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path, nil
}

// GetMessageBranches returns branch information for a session.
// MemoryStore returns a single BranchMain branch if messages exist.
func (s *MemoryStore) GetMessageBranches(sessionID string) ([]Branch, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	if len(msgs) == 0 {
		return nil, nil
	}

	// Collect unique branch IDs with per-branch max ID
	branchMap := make(map[string]int)     // branchID -> count
	branchMaxID := make(map[string]int64) // branchID -> max message ID
	for _, msg := range msgs {
		bid := msg.BranchID
		if bid == "" {
			bid = BranchMain
		}
		branchMap[bid]++
		if msg.ID > branchMaxID[bid] {
			branchMaxID[bid] = msg.ID
		}
	}

	branches := make([]Branch, 0, len(branchMap))
	for bid, count := range branchMap {
		branches = append(branches, Branch{
			ID:           bid,
			LeafID:       branchMaxID[bid],
			MessageCount: count,
		})
	}
	return branches, nil
}

// GetTree returns tree nodes for a session.
// MemoryStore returns all messages as flat tree nodes.
func (s *MemoryStore) GetTree(sessionID string) ([]TreeNode, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	if len(msgs) == 0 {
		return nil, nil
	}

	session, exists := s.sessions[sessionID]
	if !exists {
		return nil, fmt.Errorf("session not found: %s", sessionID)
	}

	leafID := int64(0)
	if session.LeafMessageID != nil {
		leafID = *session.LeafMessageID
	}

	nodes := make([]TreeNode, 0, len(msgs))
	for _, msg := range msgs {
		parentID := int64(0)
		if msg.ParentID != nil {
			parentID = *msg.ParentID
		}
		nodes = append(nodes, TreeNode{
			ID:        msg.ID,
			ParentID:  parentID,
			Role:      msg.Role,
			EntryType: msg.EntryType,
			BranchID:  msg.BranchID,
			Content:   msg.Content,
			Timestamp: msg.Timestamp.Format(time.RFC3339),
			IsLeaf:    msg.ID == leafID,
		})
	}
	return nodes, nil
}

// NavigateToBranch updates the session's leaf to targetMessageID, returning
// the previous leaf ID. This mirrors the SQLiteStore implementation: it does
// not validate that the target is on the current leaf's path — the caller
// (BranchManager) handles path validation before calling this method.
func (s *MemoryStore) NavigateToBranch(sessionID string, targetMessageID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}

	// Capture old leaf (0 if none set).
	var oldLeafID int64
	if session.LeafMessageID != nil {
		oldLeafID = *session.LeafMessageID
	}

	// Validate the target message exists in this session's message list.
	msgs := s.messages[sessionID]
	found := false
	for _, msg := range msgs {
		if msg.ID == targetMessageID {
			found = true
			break
		}
	}
	if !found {
		return 0, fmt.Errorf("target message %d not found in session %s", targetMessageID, sessionID)
	}

	session.LeafMessageID = &targetMessageID
	return oldLeafID, nil
}

// cloneStringMap returns a shallow copy of m (nil-safe) so forked messages
// never alias the source row's Metadata map.
func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ForkSession creates a new session by copying messages up to fromMessageID from the
// source session. For MemoryStore, this copies messages and remaps parent IDs.
func (s *MemoryStore) ForkSession(sourceSessionID string, fromMessageID int64, newName string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Validate source session exists
	source, exists := s.sessions[sourceSessionID]
	if !exists {
		return nil, fmt.Errorf("source session not found: %s", sourceSessionID)
	}

	sourceMsgs := s.messages[sourceSessionID]
	if len(sourceMsgs) == 0 {
		return nil, fmt.Errorf("no messages in source session")
	}

	// Find the path from root to fromMessageID by walking parent chain
	// First, find the target message
	targetIdx := -1
	for i, msg := range sourceMsgs {
		if msg.ID == fromMessageID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return nil, fmt.Errorf("message %d not found in session %s", fromMessageID, sourceSessionID)
	}

	// Collect the path by walking parent chain from target to root
	pathSet := make(map[int64]bool)
	current := sourceMsgs[targetIdx]
	for {
		pathSet[current.ID] = true
		if current.ParentID == nil {
			break
		}
		found := false
		for _, msg := range sourceMsgs {
			if msg.ID == *current.ParentID {
				current = msg
				found = true
				break
			}
		}
		if !found {
			break
		}
	}

	// Create new session
	now := time.Now().UTC()
	newID := sid.Generate("session-")
	newConvID := sid.Generate("conv-")
	if newName == "" {
		newName = "fork of " + source.Name
	}

	newSession := &Session{
		ID:              newID,
		Name:            newName,
		ConversationID:  newConvID,
		CreatedAt:       now,
		LastActivity:    now,
		AttachedClients: []string{},
		WorkerIDs:       []string{},
		Origin:          source.Origin, // fork inherits the source's origin (C1)
		// Bindings (fork audit gap G2, contract C1): the fork inherits all 8
		// source session bindings.
		ProjectID:    source.ProjectID,
		ProjectPath:  source.ProjectPath,
		WorktreeID:   source.WorktreeID,
		WorktreePath: source.WorktreePath,
		OwnerID:      source.OwnerID,
		EmployeeID:   source.EmployeeID,
		GoalID:       source.GoalID,
		NoFence:      source.NoFence,
		// Lineage (C-E1): the fork points at its source session and the
		// source message the fork was taken from.
		ParentSessionID: sourceSessionID,
		ParentKind:      ParentKindFork,
		ParentMessageID: fromMessageID,
	}

	s.sessions[newID] = newSession

	// Copy messages in path, ordered by ID
	oldToNew := make(map[int64]int64)
	nextID := int64(1)
	var newLeafID int64

	for _, msg := range sourceMsgs {
		if !pathSet[msg.ID] {
			continue
		}
		newMsg := Message{
			SessionID:  newID,
			Role:       msg.Role,
			Content:    msg.Content,
			Parts:      slices.Clone(msg.Parts),
			Timestamp:  msg.Timestamp,
			EntryType:  msg.EntryType,
			BranchID:   msg.BranchID,
			Model:      msg.Model,
			AgentID:    msg.AgentID,
			Name:       msg.Name,
			ToolCallID: msg.ToolCallID,
			Metadata:   cloneStringMap(msg.Metadata),
			Reasoning:  msg.Reasoning,
		}
		newMsg.ID = nextID
		if msg.ParentID != nil {
			if newPID, ok := oldToNew[*msg.ParentID]; ok {
				newMsg.ParentID = &newPID
			}
			// If old parent wasn't in path, this becomes root
		}
		oldToNew[msg.ID] = newMsg.ID
		newLeafID = newMsg.ID
		s.messages[newID] = append(s.messages[newID], newMsg)
		nextID++
	}

	newSession.LeafMessageID = &newLeafID

	s.logger.Info("Session forked (memory)",
		"source_id", sourceSessionID,
		"new_id", newID,
		"from_message", fromMessageID,
		"copied_messages", len(s.messages[newID]),
	)

	return newSession, nil
}

// InsertCompaction inserts a compaction message node into the session's
// message list, returning the new message's ID. The compaction entry stores
// a JSON-encoded CompactionContent with the summary and compressed IDs.
// This mirrors the SQLiteStore implementation.
func (s *MemoryStore) InsertCompaction(sessionID string, parentID int64, summary string, compressedIDs []int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.sessions[sessionID]; !exists {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}

	// Build JSON content matching the SQLite store's CompactionContent format.
	content := CompactionContent{
		Summary:       summary,
		CompressedIDs: compressedIDs,
	}
	contentJSON, err := json.Marshal(content)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal compaction content: %w", err)
	}

	existing := s.messages[sessionID]
	newID := int64(len(existing) + 1)
	parentIDCopy := parentID

	msg := Message{
		ID:        newID,
		SessionID: sessionID,
		ParentID:  &parentIDCopy,
		Role:      "system",
		Content:   string(contentJSON),
		Timestamp: time.Now().UTC(),
		EntryType: "compaction",
		BranchID:  BranchMain,
	}
	s.messages[sessionID] = append(existing, msg)

	s.logger.Info("Compaction entry inserted (memory)",
		"id", newID,
		"session_id", sessionID,
		"parent_id", parentID,
		"compressed_count", len(compressedIDs),
	)
	return newID, nil
}

// ReparentAfterCompaction re-parents all messages whose ParentID equals afterID
// (the last compressed message) to point to compactionID instead. This makes
// GetMessagePath walk through the compaction entry, skipping the compacted
// messages in the tree. This mirrors the SQLiteStore implementation.
func (s *MemoryStore) ReparentAfterCompaction(sessionID string, afterID, compactionID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	msgs := s.messages[sessionID]
	reparented := 0
	for i := range msgs {
		if msgs[i].ParentID != nil && *msgs[i].ParentID == afterID {
			msgs[i].ParentID = &compactionID
			reparented++
		}
	}

	s.logger.Debug("Reparented messages after compaction (memory)",
		"session_id", sessionID,
		"old_parent", afterID,
		"new_parent", compactionID,
		"reparented", reparented,
	)
	return nil
}

// GetCompactionEntries retrieves compaction entries from in-memory messages.
// It filters messages by entry_type 'compaction' and parses the JSON content
// to extract CompressedIDs.
func (s *MemoryStore) GetCompactionEntries(sessionID string) ([]CompactionEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	var entries []CompactionEntry
	for _, msg := range msgs {
		if msg.EntryType != "compaction" {
			continue
		}
		entry := CompactionEntry{
			ID:        msg.ID,
			SessionID: msg.SessionID,
			ParentID:  msg.ParentID,
			Content:   msg.Content,
			Timestamp: msg.Timestamp,
		}
		var content CompactionContent
		if err := json.Unmarshal([]byte(msg.Content), &content); err == nil { //nolint:mutexio // unmarshal of in-memory msg.Content under RLock
			entry.CompressedIDs = content.CompressedIDs
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// GetPrefixBlocks returns the persisted prefix-block summary texts for a
// session (context-engineering 04-04): the CompactionContent.Summary of
// every entry_type='compaction' message, in append order. Empty/whitespace
// summaries are skipped; unparseable rows are skipped (never fail the
// read). A session with no compaction rows returns a nil slice with a nil
// error — byte-identical restore to the pre-feature path.
func (s *MemoryStore) GetPrefixBlocks(sessionID string) ([]string, error) {
	entries, err := s.GetCompactionEntries(sessionID)
	if err != nil {
		return nil, err
	}

	var blocks []string
	for _, entry := range entries {
		var content CompactionContent
		if err := json.Unmarshal([]byte(entry.Content), &content); err != nil { //nolint:mutexio // unmarshal of in-memory entry.Content outside the lock
			s.logger.Warn("failed to parse compaction content for prefix block (memory)",
				"entry_id", entry.ID,
				"error", err,
			)
			continue
		}
		if strings.TrimSpace(content.Summary) == "" {
			continue
		}
		blocks = append(blocks, content.Summary)
	}
	return blocks, nil
}

// SaveToolCalls is not supported for MemoryStore (tool calls are only persisted in SQLite).
func (s *MemoryStore) SaveToolCalls(messageID int64, toolCalls []ToolCall) error {
	return nil
}

// SaveMessagesWithToolCalls persists the messages only (MemoryStore keeps
// no tool-call records; the SQLite store is the persistence path for the
// tool-call rows).
func (s *MemoryStore) SaveMessagesWithToolCalls(sessionID string, messages []Message, toolCalls map[int][]ToolCall) error {
	return s.SaveMessages(sessionID, messages)
}

// GetToolCalls returns empty for MemoryStore (tool calls are only persisted in SQLite).
func (s *MemoryStore) GetToolCalls(messageID int64) ([]ToolCall, error) {
	return nil, nil
}

// GetToolCallsForMessages returns empty for MemoryStore (tool calls are only persisted in SQLite).
func (s *MemoryStore) GetToolCallsForMessages(messageIDs []int64) (map[int64][]ToolCall, error) {
	return make(map[int64][]ToolCall), nil
}

// SearchMessages performs a case-insensitive substring search across all
// messages in all sessions. Used as an in-memory fallback when SQLite is
// unavailable (tests, ephemeral runs).
func (s *MemoryStore) SearchMessages(ctx context.Context, query string, limit int) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	if query == "" {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	needle := strings.ToLower(query)
	var results []MessageSearchResult
	for sid, msgs := range s.messages {
		for _, msg := range msgs {
			if msg.Role != "user" && msg.Role != "assistant" {
				continue
			}
			if idx := strings.ToLower(strings.TrimSpace(msg.Content)); strings.Contains(idx, needle) {
				results = append(results, MessageSearchResult{
					MessageID: msg.ID,
					SessionID: sid,
					Role:      msg.Role,
					Content:   msg.Content,
					Snippet:   truncateSnippet(msg.Content, 200),
					Relevance: 1.0,
					Timestamp: msg.Timestamp.Format(time.RFC3339),
				})
				if len(results) >= limit {
					return results, nil
				}
			}
		}
	}
	return results, nil
}

// SearchMessagesSubstring performs a case-insensitive substring search over
// in-memory messages (the SQLite trigram index counterpart). sessionID narrows
// results to one session when non-empty. Like the trigram tokenizer, needles
// shorter than three runes return no hits without error.
func (s *MemoryStore) SearchMessagesSubstring(ctx context.Context, query string, limit int, sessionID string) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) < 3 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	needle := strings.ToLower(query)
	var results []MessageSearchResult
	for sid, msgs := range s.messages {
		if sessionID != "" && sid != sessionID {
			continue
		}
		for _, msg := range msgs {
			if msg.Role != "user" && msg.Role != "assistant" {
				continue
			}
			if strings.Contains(strings.ToLower(msg.Content), needle) {
				results = append(results, MessageSearchResult{
					MessageID: msg.ID,
					SessionID: sid,
					Role:      msg.Role,
					Content:   msg.Content,
					Snippet:   truncateSnippet(msg.Content, 200),
					Relevance: 1.0,
					Timestamp: msg.Timestamp.Format(time.RFC3339),
				})
				if len(results) >= limit {
					return results, nil
				}
			}
		}
	}
	return results, nil
}

// SearchMessagesSemantic is unsupported in MemoryStore.
func (s *MemoryStore) SearchMessagesSemantic(ctx context.Context, embedding []float32, limit int) ([]MessageSearchResult, error) {
	return nil, ErrSemanticUnavailable
}

// StoreEmbedding is a no-op in MemoryStore (embeddings are only persisted in SQLite).
func (s *MemoryStore) StoreEmbedding(ctx context.Context, messageID int64, embedding []float32) error {
	return nil
}

// UnembeddedMessages returns empty in MemoryStore (embeddings are not tracked).
func (s *MemoryStore) UnembeddedMessages(ctx context.Context, limit int) ([]MessageSearchResult, error) {
	return nil, nil
}

// GetActiveThread returns the active thread for a session.
func (s *MemoryStore) GetActiveThread(ctx context.Context, sessionID string) (*Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	session, exists := s.sessions[sessionID]
	if !exists {
		return nil, nil //nolint:nilnil // "no active thread" is a valid state: all callers nil-check the thread (session RPC handler, services.ErrNotFound mapping)
	}
	return session.GetActiveThread(), nil
}

// ListThreadsBySession returns all threads for a session.
func (s *MemoryStore) ListThreadsBySession(ctx context.Context, sessionID string) ([]*Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	session, exists := s.sessions[sessionID]
	if !exists || session.Threads == nil {
		return []*Thread{}, nil
	}

	threads := make([]*Thread, 0, len(session.Threads))
	for _, t := range session.Threads {
		threads = append(threads, t)
	}
	return threads, nil
}

// CreateThread persists a new thread on a session.
func (s *MemoryStore) CreateThread(ctx context.Context, thread *Thread) error {
	if thread == nil {
		return fmt.Errorf("nil thread")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[thread.SessionID]
	if !ok {
		return fmt.Errorf("session not found: %s", thread.SessionID)
	}
	if sess.Threads == nil {
		sess.Threads = make(map[string]*Thread)
	}
	if thread.IsActive {
		for _, existing := range sess.Threads {
			if existing.ID != thread.ID {
				existing.IsActive = false
			}
		}
		sess.ActiveThreadID = thread.ID
	}
	sess.Threads[thread.ID] = thread
	return nil
}

// GetThread retrieves a thread by ID across all sessions (thread IDs are globally unique).
func (s *MemoryStore) GetThread(ctx context.Context, threadID string) (*Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if sess.Threads != nil {
			if t, ok := sess.Threads[threadID]; ok {
				thr := *t
				return &thr, nil
			}
		}
	}
	return nil, fmt.Errorf("thread not found: %s", threadID)
}

// UpdateThread updates an existing thread.
func (s *MemoryStore) UpdateThread(ctx context.Context, thread *Thread) error {
	if thread == nil {
		return fmt.Errorf("nil thread")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[thread.SessionID]
	if !ok {
		return fmt.Errorf("session not found: %s", thread.SessionID)
	}
	if sess.Threads == nil {
		return fmt.Errorf("thread not found: %s", thread.ID)
	}
	if _, ok := sess.Threads[thread.ID]; !ok {
		return fmt.Errorf("thread not found: %s", thread.ID)
	}
	sess.Threads[thread.ID] = thread
	return nil
}

// DeleteThread removes a thread by ID.
func (s *MemoryStore) DeleteThread(ctx context.Context, threadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sessions {
		if sess.Threads != nil {
			if _, ok := sess.Threads[threadID]; ok {
				delete(sess.Threads, threadID)
				if sess.ActiveThreadID == threadID {
					sess.ActiveThreadID = ""
				}
				return nil
			}
		}
	}
	return fmt.Errorf("thread not found: %s", threadID)
}

// SetActiveThread marks threadID as active in its session and deactivates others.
func (s *MemoryStore) SetActiveThread(ctx context.Context, sessionID, threadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionID]
	if !ok {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	if sess.Threads == nil {
		return fmt.Errorf("thread not found: %s", threadID)
	}
	target, ok := sess.Threads[threadID]
	if !ok {
		return fmt.Errorf("thread not found: %s", threadID)
	}
	for _, t := range sess.Threads {
		t.IsActive = false
	}
	target.IsActive = true
	target.LastActivityAt = time.Now().UTC()
	sess.ActiveThreadID = threadID
	return nil
}

// Ensure MemoryStore implements Store interface.
var _ Store = (*MemoryStore)(nil)

// Handler handles session-related RPC requests via the message bus.
type Handler struct {
	handler       *bus.SubscriptionHandler
	store         Store
	bus           *bus.MessageBus
	logger        *slog.Logger
	summarizer    *Summarizer
	refresher     *SessionRefresher
	branchManager *BranchManager
	projects      ProjectResolver

	// Auto-project minting (project-model proposal §2). autoProjectMode
	// is the sessions.auto_project enum ("off" default; wired via
	// SetAutoProject). autoProjectRoot is the mint root (absolute;
	// daemon-home-relative default resolved at daemon wiring).
	// autoProjectList feeds the relevance match from the project store's
	// List; nil = no matching (mint-only). All three are wired ONCE at
	// boot; the create path only reads them.
	autoProjectMode string
	autoProjectRoot string
	autoProjectList func(ctx context.Context) ([]*AutoProjectCandidate, error)
}

// HandlerOption configures the session handler.
type HandlerOption func(*Handler)

// SetProjectResolver wires the project resolver used to bind a newly created
// session to a project (explicit project_id, else the client's
// detection-context CWD). Nil-safe; nil means the RPC create path can only
// bind an explicit project_id/project_path pair and otherwise leaves the
// session UNBOUND (never the global active project).
func (h *Handler) SetProjectResolver(pm ProjectResolver) {
	if h == nil {
		return
	}
	h.projects = pm
}

// SetAutoProject wires the auto-project minting feature (project-model
// proposal §2) onto the handler. mode is the sessions.auto_project enum
// ("off"|"on"); root is the mint root (already tilde-expanded and
// defaulted to the daemon-home auto-projects dir by the daemon wiring);
// listCandidates feeds the relevance match (nil = match disabled, mint
// only). Everything is nil/empty-safe: unwired or "off" keeps the legacy
// UNBOUND create path byte-identical.
func (h *Handler) SetAutoProject(mode, root string, listCandidates func(ctx context.Context) ([]*AutoProjectCandidate, error)) {
	if h == nil {
		return
	}
	if mode != autoProjectModeOn {
		mode = autoProjectModeOff
	}
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
	}
	h.autoProjectMode = mode
	h.autoProjectRoot = root
	h.autoProjectList = listCandidates
}

// autoProjectEnabled reports whether the on-mode mint path is armed.
func (h *Handler) autoProjectEnabled() bool {
	return h != nil && h.autoProjectMode == autoProjectModeOn && h.autoProjectRoot != "" && h.projects != nil
}

// WithSummarizer sets the summarizer for LLM-based description generation.
func WithSummarizer(s *Summarizer) HandlerOption {
	return func(h *Handler) {
		h.summarizer = s
	}
}

// WithBranchManager sets the branch manager for branch navigation operations.
func WithBranchManager(bm *BranchManager) HandlerOption {
	return func(h *Handler) {
		h.branchManager = bm
	}
}

// WithRefresher sets the refresher for mid-session title updates.
func WithRefresher(r *SessionRefresher) HandlerOption {
	return func(h *Handler) {
		h.refresher = r
	}
}

// NewHandler creates a new session handler.
func NewHandler(store Store, msgBus *bus.MessageBus, logger *slog.Logger, opts ...HandlerOption) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{
		handler: bus.NewSubscriptionHandler(msgBus, logger.With("component", "session-handler")),
		store:   store,
		bus:     msgBus,
		logger:  logger,
	}
	for _, opt := range opts {
		opt(h)
	}

	// Subscribe to all session topics
	topics := map[string]bus.MessageCallback{
		"session.create":                h.handleSessionCreate,
		"session.list":                  h.handleSessionList,
		"session.get":                   h.handleSessionGet,
		"session.get_most_recent":       h.handleSessionGetMostRecent,
		"session.attach":                h.handleSessionAttach,
		"session.detach":                h.handleSessionDetach,
		"session.delete":                h.handleSessionDelete,
		"session.messages.save":         h.handleSessionSaveMessages,
		"session.messages.get":          h.handleSessionGetMessages,
		"session.update_description":    h.handleSessionUpdateDescription,
		"session.generate_description":  h.handleSessionGenerateDescription,
		"session.refresh_title":         h.handleSessionRefreshTitle,
		"session.stop":                  h.handleSessionStop,
		"session.get_child_tasks":       h.handleSessionGetChildTasks,
		"session.lineage":               h.handleSessionLineage,
		"session.export":                h.handleSessionExport,
		"session.import":                h.handleSessionImport,
		"session.verify":                h.handleSessionVerify,
		"session.branch.navigate":       h.handleBranchNavigate,
		"session.branches.list":         h.handleBranchesList,
		"session.fork":                  h.handleSessionFork,
		"session.tree.get":              h.handleSessionTreeGet,
		"session.set_nofence":           h.handleSessionSetNoFence, // F-04 FIX
		"session.set_foreground":        h.handleSessionSetForeground,
		"session.set_last_user_message": h.handleSessionSetLastUserMessage,
		"session.set_end_reason":        h.handleSessionSetEndReason,
		// Thread operations
		"session.thread.new":     h.handleThreadNew,
		"session.thread.list":    h.handleThreadList,
		"session.thread.switch":  h.handleThreadSwitch,
		"session.thread.current": h.handleThreadCurrent,
		"session.thread.delete":  h.handleThreadDelete,

		// Session collections (session-collections C4)
		"session.collection.list":          h.onCollectionList,
		"session.collection.get":           h.onCollectionGet,
		"session.collection.create":        h.onCollectionCreate,
		"session.collection.update":        h.onCollectionUpdate,
		"session.collection.delete":        h.onCollectionDelete,
		"session.collection.add_member":    h.onCollectionAddMember,
		"session.collection.remove_member": h.onCollectionRemoveMember,
	}

	for topic, callback := range topics {
		h.handler.Subscribe(topic, callback)
	}

	return h
}

// Start begins listening for session requests.
func (h *Handler) Start(ctx context.Context) error {
	h.handler.Start(ctx)
	h.logger.Info("SessionHandler started")
	return nil
}

// Stop stops the handler.
func (h *Handler) Stop(ctx context.Context) error {
	h.handler.Stop()
	return nil
}

func (h *Handler) handleSessionCreate(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionList(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionGet(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionGetMostRecent(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionAttach(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionDetach(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionDelete(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionSaveMessages(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionGetMessages(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionUpdateDescription(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionGenerateDescription(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionStop(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionGetChildTasks(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.lineage topic (session-fidelity C-E2).
func (h *Handler) handleSessionLineage(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.export topic (session-fidelity C-G5).
func (h *Handler) handleSessionExport(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.import topic (session-fidelity C-G6).
func (h *Handler) handleSessionImport(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// handleSessionVerify adapts the session.verify bus callback to handleMessage.
func (h *Handler) handleSessionVerify(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleBranchNavigate(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleBranchesList(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionFork(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionTreeGet(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleSessionRefreshTitle(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// F-04 FIX: callback for session.set_nofence topic.
func (h *Handler) handleSessionSetNoFence(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.set_foreground topic (D11 foreground-session flag).
func (h *Handler) handleSessionSetForeground(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.set_last_user_message topic (D11 recency source).
func (h *Handler) handleSessionSetLastUserMessage(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// callback for session.set_end_reason topic (session-fidelity C-G1).
func (h *Handler) handleSessionSetEndReason(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleThreadNew(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleThreadList(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleThreadSwitch(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleThreadCurrent(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) handleThreadDelete(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// handleMessage routes messages to the appropriate handler.
func (h *Handler) handleMessage(topic string, msg *models.BusMessage) {
	var response any
	var err error

	switch topic {
	case "session.create":
		response, err = h.handleCreate(msg)
	case "session.list":
		response, err = h.handleList(msg)
	case "session.get":
		response, err = h.handleGet(msg)
	case "session.get_most_recent":
		response, err = h.handleGetMostRecent(msg)
	case "session.attach":
		response, err = h.handleAttach(msg)
	case "session.detach":
		response, err = h.handleDetach(msg)
	case "session.delete":
		response, err = h.handleDelete(msg)
	case "session.messages.save":
		response, err = h.handleSaveMessages(msg)
	case "session.messages.get":
		response, err = h.handleGetMessages(msg)
	case "session.update_description":
		response, err = h.handleUpdateDescription(msg)
	case "session.generate_description":
		response, err = h.handleGenerateDescription(msg)
	case "session.refresh_title":
		response, err = h.handleRefreshTitle(msg)
	case "session.stop":
		response, err = h.handleStop(msg)
	case "session.get_child_tasks":
		response, err = h.handleGetChildTasks(msg)
	case "session.lineage":
		response, err = h.handleLineage(msg)
	case "session.export":
		response, err = h.handleExport(msg)
	case "session.verify":
		response, err = h.handleVerify(msg)
	case "session.import":
		response, err = h.handleImport(msg)
	case "session.branch.navigate":
		response, err = h.handleBranchNavigateMsg(msg)
	case "session.branches.list":
		response, err = h.handleBranchesListMsg(msg)
	case "session.fork":
		response, err = h.handleForkMsg(msg)
	case "session.tree.get":
		response, err = h.handleTreeGetMsg(msg)
	case "session.set_nofence": // F-04 FIX
		response, err = h.handleSetNoFence(msg)
	case "session.set_foreground":
		response, err = h.handleSetForeground(msg)
	case "session.set_last_user_message":
		response, err = h.handleSetLastUserMessage(msg)
	case "session.set_end_reason":
		response, err = h.handleSetEndReason(msg)
	// Session collections (session-collections C4)
	case "session.collection.list":
		response, err = h.handleCollectionList(msg)
	case "session.collection.get":
		response, err = h.handleCollectionGet(msg)
	case "session.collection.create":
		response, err = h.handleCollectionCreate(msg)
	case "session.collection.update":
		response, err = h.handleCollectionUpdate(msg)
	case "session.collection.delete":
		response, err = h.handleCollectionDelete(msg)
	case "session.collection.add_member":
		response, err = h.handleCollectionAddMember(msg)
	case "session.collection.remove_member":
		response, err = h.handleCollectionRemoveMember(msg)
	// Thread operations
	case "session.thread.new":
		response, err = h.handleThreadNewMsg(msg)
	case "session.thread.list":
		response, err = h.handleThreadListMsg(msg)
	case "session.thread.switch":
		response, err = h.handleThreadSwitchMsg(msg)
	case "session.thread.current":
		response, err = h.handleThreadCurrentMsg(msg)
	case "session.thread.delete":
		response, err = h.handleThreadDeleteMsg(msg)
	default:
		err = fmt.Errorf("unknown topic: %s", topic)
	}

	// Send response
	h.sendResponse(msg.ID, "session.result", response, err)
}

// handleCreate creates a new session.
//
// Project binding is PER-SESSION and matches the services path exactly:
//  1. the explicit project_id from the client (its LocalPath is resolved
//     through the project resolver when one is wired);
//  2. else the client's detection-context CWD, resolved into a project;
//  3. else the session is left UNBOUND — never the global active project
//     and never EnsureDefault.
//
// The detection context itself is PERSISTED (SetDetectionContext) so a
// session created with `meept session create --cwd DIR` resolves DIR at turn
// time after a daemon restart, from the store alone.
func (h *Handler) handleCreate(msg *models.BusMessage) (any, error) {
	// F-04 FIX: Accept no_fence, project_id, and project_path in create params.
	var params struct {
		Name             string            `json:"name"`
		Description      string            `json:"description,omitempty"`
		DetectionContext *DetectionContext `json:"detection_context,omitempty"`
		NoFence          bool              `json:"no_fence,omitempty"`
		ProjectID        string            `json:"project_id,omitempty"`
		ProjectPath      string            `json:"project_path,omitempty"`
		Origin           string            `json:"origin,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	// session-origin-views C2: optional creation origin (leaf 02's clients
	// send "tui"/"cli"). An unknown value degrades to unstamped ("") with a
	// WARN naming it — it must never fail the create. (CreateSession itself
	// validates the enum and errors on unknown values.)
	origin := params.Origin
	if !validOrigins[origin] {
		h.logger.Warn("session.create called with unknown origin; leaving session unstamped",
			"origin", params.Origin,
		)
		origin = ""
	}

	// Resolve the per-session project binding BEFORE the insert so
	// project_id/project_path ride the same atomic C-A2 INSERT as the rest
	// of the creation fields. Per-session binding: explicit
	// project_id/project_path, else the detection-context CWD resolved into
	// a project, else UNBOUND (with sessions.auto_project "on":
	// relevant-match or auto-mint).
	binding := h.resolveCreateProjectBinding(
		params.ProjectID, params.ProjectPath, params.DetectionContext,
		sessionAutoProjectTopic(&Session{Description: params.Description}, params.Name),
	)

	// Session git context (C-B2): record the git repo root + current branch
	// in the detection context, matching the services create path. Bound
	// sessions take the resolved project's identity (live-refined so a
	// detached HEAD records an empty branch); unbound sessions are probed
	// live from the client CWD. A non-git CWD or a git probe failure leaves
	// the fields empty — it never fails the create.
	dc := DetectionContext{}
	hasDC := params.DetectionContext != nil
	if params.DetectionContext != nil {
		dc = *params.DetectionContext
	}
	if gitRoot, gitBranch := resolveSessionGitContext(context.Background(), binding, dc.CWD); gitRoot != "" || gitBranch != "" {
		dc.GitRepoRoot = gitRoot
		dc.GitBranch = gitBranch
		hasDC = true
	}

	// ONE atomic INSERT (C-A2): id/conversation mint, name (default),
	// description + description_user_set, origin, fixed-width UTC
	// created_at/last_activity, project, detection context. A create-time
	// description IS user-authored (the only shipped sender is the CLI's
	// `meept session create --description` flag), so it sets
	// DescriptionUserSet and the auto-namer must never overwrite it
	// (pinned by TestSessionCreate_DescriptionIsUserSet).
	cp := CreateParams{
		Name:                 params.Name,
		Description:          params.Description,
		DescriptionUserSet:   params.Description != "",
		Origin:               origin,
		CreateConversationID: true,
	}
	if hasDC {
		cp.DetectionContext = dc
	}
	if binding != nil {
		cp.ProjectID = binding.ID
		cp.ProjectPath = binding.Path
	}
	created, err := CreateSession(context.Background(), h.store, cp)
	if err != nil {
		return nil, err
	}
	session := created

	// F-04 FIX: Apply fence override if requested at creation time.
	if params.NoFence {
		if err := h.store.SetNoFence(session.ID, true); err != nil {
			return nil, fmt.Errorf("failed to set no_fence: %w", err)
		}
		session.NoFence = true
	}

	// Working-directory visibility: name what this session will run in, or
	// warn loudly that it has none (filesystem tools then require an
	// explicit path). The daemon's own CWD is never a source.
	if dir, src := ResolveWorkingDir(session); dir != "" {
		h.logger.Info("session bound to working directory",
			"session_id", session.ID,
			"working_dir", dir,
			"source", string(src),
		)
	} else {
		h.logger.Warn("session created with no working directory: no project bound and no client CWD; filesystem tools will require an explicit path until one is bound",
			"session_id", session.ID,
			"hint", "pass --cwd, or bind a project to this session (project.set)",
		)
	}
	return session, nil
}

// resolveCreateProjectBinding decides what project (if any) a newly created
// session should be bound to. It returns nil for the UNBOUND case; it never
// consults the global active project and never synthesizes one — except
// when sessions.auto_project is "on" and the session is otherwise UNBOUND,
// where it matches a relevant existing project or mints one (proposal §2).
func (h *Handler) resolveCreateProjectBinding(projectID, projectPath string, dc *DetectionContext, autoTopic string) *ProjectBinding {
	if projectID != "" || projectPath != "" {
		if projectID != "" && h.projects != nil {
			if b, err := h.projects.GetProject(context.Background(), projectID); err != nil {
				h.logger.Warn("explicit project lookup failed for session create",
					"project_id", projectID,
					"error", err,
				)
			} else if b != nil {
				return b
			}
		}
		// No resolver (or unknown id): keep the client-supplied pair as-is.
		return &ProjectBinding{ID: projectID, Path: projectPath}
	}
	if dc != nil && dc.CWD != "" && h.projects != nil {
		b, err := h.projects.CreateOrResolveProject(context.Background(), dc.CWD)
		if err != nil {
			h.logger.Warn("CWD-based project resolution failed for session create; session stays bound to its detection CWD only",
				"cwd", dc.CWD,
				"error", err,
			)
			return nil
		}
		return b
	}
	// AUTO-PROJECT MINT (project-model proposal §2): the session is
	// otherwise UNBOUND (no explicit project, no detection CWD). With
	// sessions.auto_project "on", bind to a relevant existing project or
	// mint one under the auto root — the session then has a working dir,
	// fenced tools, project-scoped memory, and a project.list entry. The
	// topic is the create description, else the session name (the first
	// user message is not available at the create site); the timestamp
	// slug fallback covers an empty both. Off (the default) returns nil
	// here unchanged.
	if h.autoProjectEnabled() {
		return h.ResolveAutoProjectBinding(context.Background(), autoTopic)
	}
	return nil
}

// sessionAutoProjectTopic picks the slug topic for the auto-project mint:
// the create description (closest thing to an initial user message the
// create site has — the CLI's --description), else the session name, else
// empty (DeriveAutoProjectSlug's timestamp fallback covers it).
func sessionAutoProjectTopic(sess *Session, name string) string {
	if sess != nil && sess.Description != "" {
		return sess.Description
	}
	return name
}

// F-04 FIX: handleSetNoFence updates the no_fence flag on an existing session.
func (h *Handler) handleSetNoFence(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		NoFence   bool   `json:"no_fence"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if err := h.store.SetNoFence(params.SessionID, params.NoFence); err != nil {
		return nil, fmt.Errorf("failed to set no_fence: %w", err)
	}
	return map[string]any{"session_id": params.SessionID, "no_fence": params.NoFence}, nil
}

// handleSetForeground updates the client-declared foreground-session flag
// (D11) on an existing session. Clients (TUI/GUI) call this when the user
// opens/focuses or leaves a session.
func (h *Handler) handleSetForeground(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID  string `json:"session_id"`
		Foreground bool   `json:"foreground"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if err := h.store.SetForeground(params.SessionID, params.Foreground); err != nil {
		return nil, fmt.Errorf("failed to set foreground: %w", err)
	}
	return map[string]any{"session_id": params.SessionID, "foreground": params.Foreground}, nil
}

// handleSetLastUserMessage records the timestamp of the most recent user
// message on the session — the recency source for IsInteractive (D11).
// The chat path calls this on user-message routing; `at` is optional and
// defaults to the server's current time when omitted.
func (h *Handler) handleSetLastUserMessage(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		At        string `json:"at,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	at := time.Now()
	if params.At != "" {
		parsed, err := time.Parse(time.RFC3339, params.At)
		if err != nil {
			return nil, fmt.Errorf("invalid at timestamp: %w", err)
		}
		at = parsed
	}
	if err := h.store.SetLastUserMessage(params.SessionID, at); err != nil {
		return nil, fmt.Errorf("failed to set last user message: %w", err)
	}
	return map[string]any{"session_id": params.SessionID, "at": at.Format(time.RFC3339)}, nil
}

// handleSetEndReason writes the C-G1 close-path reason on a session.
// Invalid enum values are rejected by the store with a validation error.
func (h *Handler) handleSetEndReason(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		EndReason string `json:"end_reason"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if err := h.store.SetEndReason(context.Background(), params.SessionID, params.EndReason); err != nil {
		return nil, fmt.Errorf("failed to set end_reason: %w", err)
	}
	return map[string]any{"session_id": params.SessionID, "end_reason": params.EndReason}, nil
}

// ArchiveSessionLister is the optional capability a session.Store may
// implement to expose hot+archive session metadata for list unions. It is
// declared here (using only session types) so internal/session never imports
// internal/session/archive (which imports session); ArchivedStore implements
// it by delegating to ListWithArchives.
type ArchiveSessionLister interface {
	ListArchivedSessions(ctx context.Context, originAny []string, limit int) ([]*Session, error)
}

// handleList lists all sessions.
//
// Params (session-origin-views C2): optional {"origin_any": ["tui",...],
// "limit": N}. An absent/empty origin_any lists EVERYTHING through the exact
// legacy path (List() == ListFiltered(nil) — byte-identical behavior for old
// callers); a set origin_any narrows the listing to rows whose origin is in
// the allow-list, order preserved. Unknown origin values are an RPC ERROR,
// not a silent zero-row result (bughunt 2026-12-08 D F1: reject at the
// surface; the empty string stays valid as the legacy bucket).
func (h *Handler) handleList(msg *models.BusMessage) (any, error) {
	// Apply limit + optional origin/end_reason filters if provided in the payload
	var params struct {
		Limit           int      `json:"limit"`
		OriginAny       []string `json:"origin_any"`
		EndReason       string   `json:"end_reason"`
		IncludeArchives bool     `json:"include_archives"`
	}
	if msg.Payload != nil {
		_ = json.Unmarshal(msg.Payload, &params)
	}
	if err := ValidateOrigins(params.OriginAny); err != nil {
		return nil, err
	}
	if params.EndReason != "" {
		if err := ValidateEndReason(params.EndReason); err != nil {
			return nil, err
		}
	}
	var sessions []*Session
	var err error
	if params.IncludeArchives {
		if lister, ok := h.store.(ArchiveSessionLister); ok {
			sessions, err = lister.ListArchivedSessions(context.Background(), params.OriginAny, params.Limit)
		} else {
			sessions, err = h.store.ListFiltered(params.OriginAny)
		}
	} else {
		sessions, err = h.store.ListFiltered(params.OriginAny)
	}
	if err != nil {
		return nil, err
	}
	// Optional end_reason filter (C-G1): an absent value lists everything;
	// a set value narrows to rows whose stored end_reason matches exactly.
	if params.EndReason != "" {
		filtered := make([]*Session, 0, len(sessions))
		for _, s := range sessions {
			if s != nil && s.EndReason == params.EndReason {
				filtered = append(filtered, s)
			}
		}
		sessions = filtered
	}
	if params.Limit > 0 && params.Limit < len(sessions) {
		sessions = sessions[:params.Limit]
	}
	return map[string]any{"sessions": sessions}, nil
}

// handleGet gets a session by ID.
func (h *Handler) handleGet(msg *models.BusMessage) (any, error) {
	var params struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	session := h.store.Get(params.ID)
	if session == nil {
		return nil, fmt.Errorf("session not found: %s", params.ID)
	}
	return session, nil
}

// handleGetMostRecent gets the most recently active session.
func (h *Handler) handleGetMostRecent(_ *models.BusMessage) (any, error) {
	session := h.store.GetMostRecent()
	if session == nil {
		return nil, fmt.Errorf("no sessions found")
	}
	return session, nil
}

// handleAttach attaches a client to a session.
func (h *Handler) handleAttach(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		ClientID  string `json:"client_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.store.Attach(params.SessionID, params.ClientID); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "attached"}, nil
}

// handleDetach detaches a client from a session.
func (h *Handler) handleDetach(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		ClientID  string `json:"client_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.store.Detach(params.SessionID, params.ClientID); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "detached"}, nil
}

// handleDelete deletes a session.
func (h *Handler) handleDelete(msg *models.BusMessage) (any, error) {
	var params struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if !h.store.Delete(params.ID) {
		return nil, fmt.Errorf("session not found: %s", params.ID)
	}

	return map[string]string{KeyStatus: "deleted"}, nil
}

// handleSaveMessages saves messages for a session.
func (h *Handler) handleSaveMessages(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string    `json:"session_id"`
		Messages  []Message `json:"messages"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.store.SaveMessages(params.SessionID, params.Messages); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "saved"}, nil
}

// handleGetMessages retrieves messages for a session.
func (h *Handler) handleGetMessages(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		Offset    int    `json:"offset"`
		Limit     int    `json:"limit"`
		// IncludeToolCalls (C4, 03-context/01): join persisted tool calls
		// onto their message rows. Default false = legacy byte-identical
		// response (the Message.ToolCalls field stays nil + omitempty).
		IncludeToolCalls bool `json:"include_tool_calls"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if params.Limit <= 0 {
		params.Limit = 1000
	}

	messages, err := h.store.GetMessages(params.SessionID, params.Offset, params.Limit)
	if err != nil {
		return nil, err
	}

	if params.IncludeToolCalls {
		joined, joinErr := h.joinToolCalls(messages)
		if joinErr != nil {
			// The opt-in is additive: a join failure never degrades into
			// an error on a read that worked - log and return the rows
			// without the tool-call surface.
			h.logger.Warn("session.messages.get: tool-call join failed",
				KeySessionID, params.SessionID,
				"error", joinErr,
			)
		} else {
			messages = joined
		}
	}

	count, _ := h.store.GetMessageCount(params.SessionID)

	return map[string]any{
		"messages": messages,
		"total":    count,
	}, nil
}

// joinToolCalls batch-reads the persisted tool calls for the given rows
// (GetToolCallsForMessages) and attaches them in the C4 wire shape to the
// message each call belongs to. Rows without calls are left untouched
// (their tool_calls key stays absent).
func (h *Handler) joinToolCalls(messages []Message) ([]Message, error) {
	if len(messages) == 0 {
		return messages, nil
	}
	ids := make([]int64, len(messages))
	for i, m := range messages {
		ids[i] = m.ID
	}
	byID, err := h.store.GetToolCallsForMessages(ids)
	if err != nil {
		return nil, fmt.Errorf("failed to join tool calls: %w", err)
	}
	if len(byID) == 0 {
		return messages, nil
	}
	joined := make([]Message, len(messages))
	copy(joined, messages)
	for i := range joined {
		calls := byID[joined[i].ID]
		if len(calls) == 0 {
			continue
		}
		at := joined[i].Timestamp.Format(time.RFC3339)
		wire := make([]MessageToolCall, 0, len(calls))
		for _, tc := range calls {
			wire = append(wire, MessageToolCall{
				ID:            tc.ToolCallID,
				Name:          tc.ToolName,
				ArgsSummary:   truncateRunes(tc.Arguments, toolCallSummaryLimit),
				ResultSummary: truncateRunes(tc.Result, toolCallSummaryLimit),
				At:            at,
			})
		}
		joined[i].ToolCalls = wire
	}
	return joined, nil
}

// toolCallSummaryLimit bounds args/result summaries on the C4 read
// surface (same discipline as dispatchInputSummaryLimit in metrics):
// the RPC carries previews, never full tool payloads.
const toolCallSummaryLimit = 200

// truncateRunes bounds s to max runes with an ASCII ellipsis, rune-safe
// so multi-byte content is never split mid-character.
func truncateRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-3]) + "..."
}

// handleUpdateDescription updates a session's description.
func (h *Handler) handleUpdateDescription(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID   string `json:"session_id"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.store.UpdateDescription(params.SessionID, params.Description); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "updated"}, nil
}

// handleGenerateDescription generates a description using LLM summarization.
func (h *Handler) handleGenerateDescription(msg *models.BusMessage) (any, error) {
	h.logger.Info("Generate description request received")

	var params struct {
		SessionID    string `json:"session_id"`
		FirstMessage string `json:"first_message"`
		ProjectName  string `json:"project_name,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		h.logger.Error("Failed to unmarshal generate description params", "error", err)
		return nil, err
	}

	h.logger.Debug("Generate description params",
		KeySessionID, params.SessionID,
		"first_message_len", len(params.FirstMessage),
		"project_name", params.ProjectName,
	)

	if params.SessionID == "" || params.FirstMessage == "" {
		h.logger.Warn("Missing required params for generate description",
			"has_session_id", params.SessionID != "",
			"has_first_message", params.FirstMessage != "",
		)
		return nil, fmt.Errorf("session_id and first_message are required")
	}

	var name, description string
	if h.summarizer != nil {
		h.logger.Info("Using LLM-based summarization",
			KeySessionID, params.SessionID,
		)
		// Use LLM-based summarization
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		result, err := h.summarizer.GenerateDescription(ctx, SummarizeRequest{
			FirstMessage: params.FirstMessage,
			ProjectName:  params.ProjectName,
		})
		if err != nil {
			h.logger.Warn("Summarization failed, using fallback",
				"error", err,
				KeySessionID, params.SessionID,
			)
			fallback := extractSimpleResult(params.FirstMessage)
			name = fallback.Name
			description = fallback.Description
		} else {
			h.logger.Info("LLM summarization succeeded",
				KeySessionID, params.SessionID,
				"name", result.Name,
				"description", result.Description,
			)
			name = result.Name
			description = result.Description
		}
	} else {
		h.logger.Warn("No summarizer available, using simple extraction",
			KeySessionID, params.SessionID,
		)
		// Fallback to simple extraction
		fallback := extractSimpleResult(params.FirstMessage)
		name = fallback.Name
		description = fallback.Description
	}

	// C-A2 title model (2026-12-28): the auto-namer writes Description ONLY
	// (through the AUTO lane below) and NEVER Name. Name is the stable
	// machine label set at create; the generated single-word name is
	// discarded.
	//
	// Save the generated description through the AUTO lane: a user rename
	// (description_user_set) is never overwritten. When the user's rename is
	// preserved, report IT as the description so clients never paint the
	// stale generated text over the user's choice. The reported name is the
	// stored stable Name, never the discarded generated word.
	written, err := h.store.UpdateDescriptionAuto(params.SessionID, description)
	if err != nil {
		h.logger.Error("Failed to save generated description",
			"error", err,
			KeySessionID, params.SessionID,
			"description", description,
		)
		return nil, err
	}
	if !written {
		h.logger.Info("User-set description preserved; auto description skipped",
			KeySessionID, params.SessionID,
		)
	}
	if sess := h.store.Get(params.SessionID); sess != nil {
		if !written {
			description = sess.Description
		}
		name = sess.Name
	}

	h.logger.Info("Session description generated and saved",
		KeySessionID, params.SessionID,
		"name", name,
		"description", description,
	)

	return map[string]string{
		KeySessionID:  params.SessionID,
		"name":        name,
		"description": description,
		KeyStatus:     "generated",
	}, nil
}

// handleStop stops all work for a session (cancels workers).
func (h *Handler) handleStop(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	session := h.store.Get(params.SessionID)
	if session == nil {
		return nil, fmt.Errorf("session not found: %s", params.SessionID)
	}

	// Publish a stop request for each worker associated with this session
	stoppedWorkers := make([]string, 0, len(session.WorkerIDs))
	for _, workerID := range session.WorkerIDs {
		// Publish stop event to worker
		stopPayload, _ := json.Marshal(map[string]string{
			"worker_id":  workerID,
			KeySessionID: params.SessionID,
			"action":     "stop",
		})
		stopMsg := &models.BusMessage{
			ID:        sid.Generate("stop-"),
			Type:      models.MessageTypeRequest,
			Topic:     "worker.stop",
			Source:    "session-handler",
			Timestamp: time.Now().UTC(),
			Payload:   stopPayload,
		}
		h.bus.Publish("worker.stop", stopMsg)
		stoppedWorkers = append(stoppedWorkers, workerID)
	}

	h.logger.Info("Session stop requested",
		KeySessionID, params.SessionID,
		"workers_stopped", len(stoppedWorkers),
	)

	return map[string]any{
		KeyStatus:         "stopped",
		KeySessionID:      params.SessionID,
		"workers_stopped": stoppedWorkers,
	}, nil
}

// handleGetChildTasks returns tasks associated with a session.
func (h *Handler) handleGetChildTasks(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	session := h.store.Get(params.SessionID)
	if session == nil {
		return nil, fmt.Errorf("session not found: %s", params.SessionID)
	}

	// Return worker IDs as "child tasks" for now
	// A more complete implementation would query a task store
	return map[string]any{
		KeySessionID: params.SessionID,
		"tasks":      session.WorkerIDs,
	}, nil
}

// handleLineage returns {ancestors:[SessionRef], children:[SessionRef]} for
// the requested session id (session-fidelity C-E2). Unknown ids error.
func (h *Handler) handleLineage(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	return GetLineage(context.Background(), h.store, params.SessionID)
}

// handleExport returns {json: "<meept-session-v1 document>"} for the
// requested session id (session-fidelity C-G5). Unknown ids error.
func (h *Handler) handleExport(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	exporter, ok := h.store.(SessionExporter)
	if !ok {
		return nil, fmt.Errorf("session export not supported by configured store")
	}
	raw, err := exporter.ExportSession(context.Background(), params.SessionID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"json": string(raw)}, nil
}

// handleImport validates and imports a meept-session-v1 document
// (session-fidelity C-G6). Params: {"json": "<document>", "id_policy":
// "new"|"preserve"}. The id policy defaults to "new" when omitted and the
// result is the ImportResult shape {session_id, imported, skipped, reason}.
func (h *Handler) handleImport(msg *models.BusMessage) (any, error) {
	var params struct {
		JSON     string `json:"json"`
		IDPolicy string `json:"id_policy"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.JSON == "" {
		return nil, fmt.Errorf("json is required")
	}
	policy := params.IDPolicy
	if policy == "" {
		policy = ImportPolicyNew
	}
	importer, ok := h.store.(SessionImporter)
	if !ok {
		return nil, fmt.Errorf("session import not supported by configured store")
	}
	return importer.ImportSession(context.Background(), []byte(params.JSON), policy)
}

// handleBranchNavigateMsg handles a branch navigate request.
func (h *Handler) handleBranchNavigateMsg(msg *models.BusMessage) (any, error) {
	if h.branchManager == nil {
		return nil, fmt.Errorf("branch manager not configured")
	}
	return handleBranchNavigate(h.branchManager, msg.Payload)
}

// handleBranchesListMsg handles a branches list request.
func (h *Handler) handleBranchesListMsg(msg *models.BusMessage) (any, error) {
	if h.branchManager == nil {
		return nil, fmt.Errorf("branch manager not configured")
	}
	return handleBranchesList(h.branchManager, msg.Payload)
}

// handleForkMsg handles a session fork request.
func (h *Handler) handleForkMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID     string `json:"session_id"`
		FromMessageID int64  `json:"from_message_id"`
		Name          string `json:"name"`
		ViewerUserID  string `json:"viewer_user_id,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if params.FromMessageID == 0 {
		return nil, fmt.Errorf("from_message_id is required")
	}
	// The bus carries no caller identity; the optional explicit viewer_user_id
	// mirrors session.collection.*'s explicit owner_id. A foreign viewer is
	// refused with the same not-found error a missing session produces.
	// Empty/absent stays allowed (legacy single-user callers).
	if params.ViewerUserID != "" {
		sess := h.store.Get(params.SessionID)
		if sess == nil || !VisibleTo(sess, &Viewer{UserID: params.ViewerUserID}) {
			return nil, fmt.Errorf("session not found: %s", params.SessionID)
		}
	}

	newSession, err := h.store.ForkSession(params.SessionID, params.FromMessageID, params.Name)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"session":        newSession,
		"new_session_id": newSession.ID,
	}, nil
}

// handleTreeGetMsg handles a tree get request.
func (h *Handler) handleTreeGetMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	nodes, err := h.store.GetTree(params.SessionID)
	if err != nil {
		return nil, err
	}

	return map[string]any{"nodes": nodes}, nil
}

// handleThreadNewMsg creates a new thread for the current session.
func (h *Handler) handleThreadNewMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID      string `json:"session_id"`
		TopicLabel     string `json:"topic_label"`
		ConversationID string `json:"conversation_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if params.TopicLabel == "" {
		params.TopicLabel = "general"
	}
	if params.ConversationID == "" {
		params.ConversationID = params.SessionID
	}

	thread := &Thread{
		ID:             sid.Generate("thread-"),
		SessionID:      params.SessionID,
		TopicLabel:     params.TopicLabel,
		ConversationID: params.ConversationID,
		CreatedAt:      time.Now().UTC(),
		LastActivityAt: time.Now().UTC(),
		IsActive:       true,
	}

	if err := h.store.CreateThread(context.Background(), thread); err != nil {
		return nil, err
	}
	if err := h.store.SetActiveThread(context.Background(), params.SessionID, thread.ID); err != nil {
		return nil, err
	}

	return map[string]any{
		"id":              thread.ID,
		"session_id":      thread.SessionID,
		"topic_label":     thread.TopicLabel,
		"conversation_id": thread.ConversationID,
		"is_active":       thread.IsActive,
		"created_at":      thread.CreatedAt.Format(time.RFC3339),
	}, nil
}

// handleThreadListMsg lists all threads for a session.
func (h *Handler) handleThreadListMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	threads, err := h.store.ListThreadsBySession(context.Background(), params.SessionID)
	if err != nil {
		return nil, err
	}

	threadsSlice := make([]map[string]any, 0, len(threads))
	for _, t := range threads {
		threadsSlice = append(threadsSlice, map[string]any{
			"id":               t.ID,
			"session_id":       t.SessionID,
			"topic_label":      t.TopicLabel,
			"conversation_id":  t.ConversationID,
			"created_at":       t.CreatedAt.Format(time.RFC3339),
			"last_activity_at": t.LastActivityAt.Format(time.RFC3339),
			"is_active":        t.IsActive,
		})
	}

	return map[string]any{"threads": threadsSlice}, nil
}

// handleThreadSwitchMsg switches the active thread for a session.
func (h *Handler) handleThreadSwitchMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		ThreadID  string `json:"thread_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if params.ThreadID == "" {
		return nil, fmt.Errorf("thread_id is required")
	}

	if err := h.store.SetActiveThread(context.Background(), params.SessionID, params.ThreadID); err != nil {
		return nil, err
	}

	// Get the thread to return its details
	thread, err := h.store.GetThread(context.Background(), params.ThreadID)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"id":          thread.ID,
		"topic_label": thread.TopicLabel,
		"is_active":   thread.IsActive,
	}, nil
}

// handleThreadCurrentMsg returns the current active thread for a session.
func (h *Handler) handleThreadCurrentMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	thread, err := h.store.GetActiveThread(context.Background(), params.SessionID)
	if err != nil {
		return nil, err
	}
	if thread == nil {
		return map[string]any{"thread": nil, "message": "no active thread"}, nil
	}

	return map[string]any{
		"thread": map[string]any{
			"id":               thread.ID,
			"session_id":       thread.SessionID,
			"topic_label":      thread.TopicLabel,
			"conversation_id":  thread.ConversationID,
			"created_at":       thread.CreatedAt.Format(time.RFC3339),
			"last_activity_at": thread.LastActivityAt.Format(time.RFC3339),
			"is_active":        thread.IsActive,
		},
	}, nil
}

// handleThreadDeleteMsg deletes a thread.
func (h *Handler) handleThreadDeleteMsg(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID string `json:"session_id"`
		ThreadID  string `json:"thread_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if params.ThreadID == "" {
		return nil, fmt.Errorf("thread_id is required")
	}

	if err := h.store.DeleteThread(context.Background(), params.ThreadID); err != nil {
		return nil, err
	}

	return map[string]any{
		"deleted_id": params.ThreadID,
		"message":    "thread deleted",
	}, nil
}

// sendResponse publishes a response to the bus.
func (h *Handler) sendResponse(replyTo, topic string, response any, err error) {
	var payload []byte
	var mErr error

	if err != nil {
		payload, mErr = json.Marshal(map[string]string{"error": err.Error()})
		if mErr != nil {
			slog.Warn("failed to marshal session error response", "error", mErr)
		}
	} else {
		payload, mErr = json.Marshal(response)
		if mErr != nil {
			slog.Warn("failed to marshal session response", "error", mErr)
		}
	}

	msg := &models.BusMessage{
		ID:        sid.Generate("session-resp-"),
		Type:      models.MessageTypeResponse,
		Topic:     topic,
		Source:    "session-handler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   replyTo,
	}

	h.bus.Publish(topic, msg)
}

// handleRefreshTitle handles a session title refresh request.
// It calls the SessionRefresher to generate an updated title based on
// conversation progress, saves it to the session store, and publishes
// a session.title_updated event for real-time GUI updates.
func (h *Handler) handleRefreshTitle(msg *models.BusMessage) (any, error) {
	var params RefreshRequest
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		h.logger.Error("Failed to unmarshal refresh title params", "error", err)
		return nil, err
	}

	if h.refresher == nil {
		h.logger.Warn("Session refresher not configured, cannot refresh title")
		return nil, fmt.Errorf("session refresher not configured")
	}

	// Call the refresher to generate an updated title
	result, err := h.refresher.Refresh(context.Background(), params)
	if err != nil {
		h.logger.Error("Failed to refresh session title", "error", err, "session_id", params.SessionID)
		return nil, err
	}

	// C-A2 title model (2026-12-28): the refresh auto-namer writes
	// Description ONLY through the AUTO lane and NEVER Name — Name is the
	// stable label set at create/labels. The description guard is one
	// statement (WHERE description_user_set = 0), so a user rename can
	// never be overwritten. The reported name is the stored stable Name.
	written, err := h.store.UpdateDescriptionAuto(params.SessionID, result.Description)
	if err != nil {
		h.logger.Error("Failed to save refreshed session description", "error", err, "session_id", params.SessionID)
		return nil, err
	}
	if sess := h.store.Get(params.SessionID); sess != nil {
		result.Name = sess.Name
		if !written {
			// Publish the USER's description, not the generated one: the
			// event feeds live GUI/TUI title updates and must not revert a
			// rename.
			result.Description = sess.Description
		}
	}
	if !written {
		h.logger.Info("User-set description preserved; title refresh kept the rename",
			"session_id", params.SessionID,
		)
	}

	h.logger.Info("Session title refreshed",
		"session_id", params.SessionID,
		"name", result.Name,
		"description", result.Description,
	)

	// Publish real-time event for GUI updates
	h.bus.Publish("session.title_updated", &models.BusMessage{
		ID:        sid.Generate("session-title-"),
		Type:      models.MessageTypeEvent,
		Topic:     "session.title_updated",
		Source:    "session-handler",
		Timestamp: time.Now().UTC(),
		Payload: jsonMustMarshal(map[string]any{
			"session_id":  params.SessionID,
			"name":        result.Name,
			"description": result.Description,
		}),
	})

	return result, nil
}

// jsonMustMarshal marshals a value to JSON, logging an error and returning nil on failure.
// Used for internal payloads where marshaling should never fail.
func jsonMustMarshal(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("jsonMustMarshal failed", "error", err)
		return nil
	}
	return data
}
