package services

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

// SessionService handles session operations.
type SessionService struct {
	store  session.Store
	pm     ProjectResolver
	logger *slog.Logger
}

// ProjectResolver is the narrow interface SessionService needs from the
// project manager: resolving an explicit project or a filesystem path into a
// project. Session scoping is PER-SESSION — there is deliberately no
// GetActive/EnsureDefault here, because a session must never inherit the
// global active project nor be bound to a synthesized default.
type ProjectResolver interface {
	// Get retrieves a project by ID. Used when the client explicitly
	// requests a specific project for a new session.
	Get(ctx context.Context, id string) (*project.Project, error)
	// CreateOrResolve resolves or registers a project from a filesystem
	// path. Used when the client provides a CWD (detection context) so the
	// session binds to the user's actual repo instead of a synthetic default.
	CreateOrResolve(ctx context.Context, arg string) (*project.Project, error)
}

// NewSessionService creates a session service.
func NewSessionService(s session.Store) *SessionService {
	return &SessionService{store: s, logger: slog.Default()}
}

// ownerStore returns the store's ownership-aware surface, or nil when the
// configured store does not implement OwnerStore (safe two-value assertion).
func (s *SessionService) ownerStore() session.OwnerStore {
	os, _ := s.store.(session.OwnerStore)
	return os
}

// sessionLeaseStore is the optional C-G2 durable-lease capability the
// configured session store may carry (*session.SQLiteStore satisfies it; the
// memory store does not, keeping its legacy behavior).
type sessionLeaseStore interface {
	AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (session.ReleaseFunc, error)
	LeaseHeldBy(ctx context.Context, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
}

// SetProjectManager wires the project manager for default project resolution
// on session creation.
func (s *SessionService) SetProjectManager(pm ProjectResolver) {
	if pm != nil {
		s.pm = pm
	}
}

// CreateSessionRequest contains session creation parameters.
type CreateSessionRequest struct {
	Name             string                    `json:"name,omitempty"`
	ProjectID        string                    `json:"project_id,omitempty"`
	DetectionContext *session.DetectionContext `json:"detection_context,omitempty"`
	OwnerID          string                    `json:"owner_id,omitempty"` // multi-user: auth user id; "" = legacy unowned
	// Origin stamps the creation origin (session-origin-views C1) at
	// insert. The HTTP POST /api/v1/sessions handler always sets it to
	// session.OriginGUI (leaf 02 ruling T2); empty = unstamped (legacy).
	Origin string `json:"origin,omitempty"`
}

// CreateSession creates a new session.
func (s *SessionService) CreateSession(ctx context.Context, req CreateSessionRequest) (*session.Session, error) {
	if s.store == nil {
		return nil, wrapError("session", "CreateSession", ErrUnavailable)
	}
	name := req.Name
	if name == "" {
		name = "default"
	}

	// Project resolution priority (PER-SESSION, no global fallback), run
	// BEFORE the insert so project_id/project_path land in the same atomic
	// C-A2 create:
	//   1. Explicit project_id from the client (GUI project selection)
	//   2. CWD from detection context (binds to user's actual repo)
	//   3. UNBOUND — never the global active project, never EnsureDefault
	var p *project.Project
	if s.pm != nil {
		if req.ProjectID != "" {
			var perr error
			p, perr = s.pm.Get(ctx, req.ProjectID)
			if perr != nil {
				s.logger.Warn("explicit project lookup failed; session stays unbound or falls back to the client CWD",
					"project_id", req.ProjectID,
					"error", perr,
				)
				p = nil
			}
		}
		if p == nil && req.DetectionContext != nil && req.DetectionContext.CWD != "" {
			var perr error
			p, perr = s.pm.CreateOrResolve(ctx, req.DetectionContext.CWD)
			if perr != nil {
				s.logger.Warn("CWD-based project resolution failed; session stays bound to its detection CWD only",
					"cwd", req.DetectionContext.CWD,
					"error", perr,
				)
				p = nil
			}
		}
	}

	// Session git context (C-B2): record the git repo root + current branch
	// in the detection context. Bound sessions take identity from the
	// resolved project (with a live probe so a detached HEAD yields an
	// empty branch); unbound sessions are probed live from the client CWD.
	// A non-git CWD leaves both fields empty. Never fails creation.
	dc := session.DetectionContext{}
	hasDC := false
	if req.DetectionContext != nil {
		dc = *req.DetectionContext
		hasDC = true
	}
	gitRoot, gitBranch := resolveCreateGitContext(ctx, p, dc.CWD)

	cp := session.CreateParams{
		Name:                 name,
		Origin:               req.Origin,
		CreateConversationID: true,
	}
	if gitRoot != "" || gitBranch != "" {
		dc.GitRepoRoot = gitRoot
		dc.GitBranch = gitBranch
		hasDC = true
	}
	if hasDC {
		cp.DetectionContext = dc
	}
	if p != nil {
		cp.ProjectID = p.ID
		cp.ProjectPath = p.LocalPath
	}

	var sess *session.Session
	var err error
	switch ownerStore := s.ownerStore(); {
	case req.OwnerID != "" && ownerStore != nil:
		sess, err = ownerStore.CreateForOwner(ctx, session.CreateForOwnerRequest{
			Name:             name,
			OwnerID:          req.OwnerID,
			Origin:           req.Origin,
			ProjectID:        cp.ProjectID,
			ProjectPath:      cp.ProjectPath,
			DetectionContext: cp.DetectionContext,
		})
	case req.OwnerID != "":
		// Ownership requested but the store predates OwnerStore: fall back
		// to an atomic plain create and stamp in memory so visibility rules
		// still apply for this process lifetime.
		sess, err = session.CreateSession(ctx, s.store, cp)
		if err == nil && sess != nil {
			sess.OwnerID = req.OwnerID
		}
	default:
		sess, err = session.CreateSession(ctx, s.store, cp)
	}
	if err != nil {
		return nil, wrapError("session", "CreateSession", err)
	}

	if s.pm != nil && p == nil {
		// No project could be resolved from the request or the client CWD.
		// Do NOT fall back to the global active project (projects are scoped
		// per session) and do NOT call EnsureDefault (a synthetic empty git
		// repo gives the agent a workingDir with no code, no CLAUDE.md, and
		// no git history). Also never the daemon's own CWD. Leave the session
		// unbound; the caller (or a later BindProject call) is responsible.
		s.logger.Debug("no project bound to session",
			"session_id", sess.ID,
		)
	}

	// Working-directory binding (always-have-a-working-dir, 2026-09-13):
	// report the directory this session's turns will run in, and make the
	// genuinely-unbound case visible in the daemon log. A session with no
	// project and no client CWD has NO working directory, and every
	// filesystem tool that needs a session dir then fails (previously with
	// the bare "no path specified", which the model retried until the cycle
	// guard aborted the turn). We do NOT synthesize a project (AGENTS.md: no
	// EnsureDefault for session binding) and never use the daemon's own CWD,
	// so the actionable outcome is a loud log line naming the two ways to
	// bind a directory.
	if dir, src := session.ResolveWorkingDir(sess); dir != "" {
		s.logger.Info("session bound to working directory",
			"session_id", sess.ID,
			"working_dir", dir,
			"source", string(src),
		)
	} else {
		s.logger.Warn("session created with no working directory: no project and no client CWD; filesystem tools will require an explicit path until one is bound",
			"session_id", sess.ID,
			"has_project_manager", s.pm != nil,
			"hint", "activate a project (project.set) or pass detection_context.cwd at session create",
		)
	}

	return sess, nil
}

// resolveCreateGitContext determines the git repo root + current branch for
// a newly created session. Bound sessions take root/branch from the resolved
// project, refined by a live probe of the client CWD (or the project root)
// so a detached HEAD records an empty branch instead of the project default.
// Unbound sessions are probed live from the client CWD. Any git failure or
// non-git directory degrades to empty fields; creation never fails on git.
func resolveCreateGitContext(ctx context.Context, p *project.Project, cwd string) (repoRoot, branch string) {
	if p != nil {
		repoRoot = p.GitRoot
		if repoRoot == "" {
			repoRoot = p.LocalPath
		}
		branch = p.Branch
		probeDir := repoRoot
		if cwd != "" {
			probeDir = cwd
		}
		// Only accept a live probe whose repo root IS this project's root:
		// the client CWD may belong to an unrelated repository, and mixing a
		// foreign branch with the project root (or vice versa) mislabels the
		// session's git context. On mismatch keep the project's own
		// root+branch pair untouched.
		if probedRoot, probedBranch, ok := probeGitContext(ctx, probeDir); ok && projectOwnsGitRoot(p, repoRoot, probedRoot) {
			if repoRoot == "" {
				repoRoot = probedRoot
			}
			branch = probedBranch
		}
		return repoRoot, branch
	}
	if cwd != "" {
		if probedRoot, probedBranch, ok := probeGitContext(ctx, cwd); ok {
			return probedRoot, probedBranch
		}
	}
	return "", ""
}

// projectOwnsGitRoot reports whether a probed git root belongs to the
// project: it must equal the project's GitRoot or LocalPath (symlink-resolved
// and cleaned). A project with neither path recorded accepts the probe.
func projectOwnsGitRoot(p *project.Project, repoRoot, probedRoot string) bool {
	if p == nil {
		return false
	}
	if p.GitRoot == "" && p.LocalPath == "" && repoRoot == "" {
		return true
	}
	for _, candidate := range []string{p.GitRoot, p.LocalPath, repoRoot} {
		if candidate != "" && sameGitPath(candidate, probedRoot) {
			return true
		}
	}
	return false
}

// sameGitPath compares two paths after resolving symlinks (macOS temp dirs
// live under /var -> /private/var while git prints the resolved path).
func sameGitPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, erra := filepath.EvalSymlinks(a)
	if erra != nil {
		ra = a
	}
	rb, errb := filepath.EvalSymlinks(b)
	if errb != nil {
		rb = b
	}
	return filepath.Clean(ra) == filepath.Clean(rb)
}

// probeGitContext walks up from dir looking for a .git entry (directory or
// worktree file), then asks git for the repo root (`rev-parse --show-toplevel`)
// and the current branch (`symbolic-ref --short HEAD`; detached HEAD -> "").
// Mirrors the project package's walk-up resolver without importing its
// unexported helpers; any failure degrades to ok=false.
func probeGitContext(ctx context.Context, dir string) (root, branch string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	clean := filepath.Clean(dir)
	fi, err := os.Stat(clean)
	if err != nil || !fi.IsDir() {
		return "", "", false
	}
	found := ""
	for cur := clean; ; {
		if _, statErr := os.Stat(filepath.Join(cur, ".git")); statErr == nil {
			found = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if found == "" {
		return "", "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := runGitProbe(cctx, found, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", false
	}
	root = filepath.Clean(strings.TrimSpace(string(out)))
	if root == "" || root == "." {
		return "", "", false
	}
	// Git resolves symlinked paths (macOS /var -> /private/var); keep the
	// caller's lexical root when the walked-up dir IS the repo root.
	if resolved, rerr := filepath.EvalSymlinks(found); rerr == nil && resolved == root {
		root = found
	}
	branchOut, branchErr := runGitProbe(cctx, root, "symbolic-ref", "--short", "HEAD")
	if branchErr != nil {
		// Detached HEAD (or a git failure): branch stays empty.
		return root, "", true
	}
	return root, strings.TrimSpace(string(branchOut)), true
}

// runGitProbe runs one git command in dir with the probe context, returning
// stdout. Errors are returned to the caller (which degrades to empty git
// context).
func runGitProbe(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	return cmd.Output()
}

// BackfillSessionGitContext fills git_repo_root / git_branch into the
// detection context of legacy sessions bound to a project. Only sessions
// with project_id set AND both git fields empty are touched; each one copies
// the project's GitRoot + Branch. Idempotent: a second run returns 0. A
// missing project, a project without a git root, or an unbound session is
// skipped. Called from daemon boot after stores open.
func (s *SessionService) BackfillSessionGitContext(ctx context.Context) (int, error) {
	if s == nil || s.store == nil || s.pm == nil {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sessions, err := s.store.List()
	if err != nil {
		return 0, fmt.Errorf("backfill session git context: list sessions: %w", err)
	}
	updated := 0
	for _, sess := range sessions {
		if sess == nil || sess.ProjectID == "" {
			continue
		}
		if sess.DetectionContext != nil &&
			(sess.DetectionContext.GitRepoRoot != "" || sess.DetectionContext.GitBranch != "") {
			continue // already populated (or a detached-HEAD record) — never overwrite
		}
		p, perr := s.pm.Get(ctx, sess.ProjectID)
		if perr != nil || p == nil || p.GitRoot == "" {
			continue // dangling project ref or a non-git local project
		}
		dc := session.DetectionContext{}
		if sess.DetectionContext != nil {
			dc = *sess.DetectionContext
		}
		dc.GitRepoRoot = p.GitRoot
		dc.GitBranch = p.Branch
		var werr error
		if w, ok := s.store.(session.SessionGitContextWriter); ok {
			werr = w.UpdateSessionGitContext(ctx, sess.ID, &dc)
		} else {
			werr = s.store.SetDetectionContext(sess.ID, &dc)
		}
		if werr != nil {
			return updated, fmt.Errorf("backfill session git context: session %s: %w", sess.ID, werr)
		}
		updated++
	}
	return updated, nil
}

// GetSessionRequest contains get parameters.
type GetSessionRequest struct {
	ID string `json:"id"`
}

// GetSession retrieves a session by ID.
func (s *SessionService) GetSession(ctx context.Context, req GetSessionRequest) (*session.Session, error) {
	if req.ID == "" {
		return nil, wrapError("session", "GetSession", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetSession", ErrUnavailable)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "GetSession", ErrNotFound)
	}
	// Migration: backfill DetectionContext from ProjectPath for legacy sessions
	migrateSessionDetectionContext(sess)
	return sess, nil
}

// GetLineage returns the parent (ancestors) and children SessionRefs for a
// session (session-fidelity C-E2). Unknown session ids map to ErrNotFound.
func (s *SessionService) GetLineage(ctx context.Context, sessionID string) (*session.Lineage, error) {
	if sessionID == "" {
		return nil, wrapError("session", "GetLineage", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetLineage", ErrUnavailable)
	}
	if sess := s.store.Get(sessionID); sess == nil {
		return nil, wrapError("session", "GetLineage", ErrNotFound)
	}
	lin, err := session.GetLineage(ctx, s.store, sessionID)
	if err != nil {
		return nil, wrapError("session", "GetLineage", err)
	}
	return lin, nil
}

// GetMessagesRequest contains get-messages parameters.
type GetMessagesRequest struct {
	ID     string `json:"id"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	// IncludeArchives is accepted for surface parity with the archive-aware
	// list/search endpoints (session-fidelity C-H3). Message reads on
	// archive-resident sessions are governed by session.aging.auto_thaw in
	// the ArchivedStore facade (default true => transparent thaw).
	IncludeArchives *bool `json:"include_archives,omitempty"`
}

// GetMessages retrieves messages for a session with pagination.
func (s *SessionService) GetMessages(ctx context.Context, req GetMessagesRequest) ([]session.Message, error) {
	if req.ID == "" {
		return nil, wrapError("session", "GetMessages", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetMessages", ErrUnavailable)
	}
	if req.Limit <= 0 {
		req.Limit = 1000
	}
	return s.store.GetMessages(req.ID, req.Offset, req.Limit)
}

// GetSessionByConversationIDRequest contains conversation-id lookup params.
type GetSessionByConversationIDRequest struct {
	ConversationID string `json:"conversation_id"`
}

// GetSessionByConversationID resolves a session row by its conversation id
// (the step row's conversation_id, IC1 fallback lookup). Unknown ids map to
// ErrNotFound so callers can treat the fallback as absent.
func (s *SessionService) GetSessionByConversationID(ctx context.Context, req GetSessionByConversationIDRequest) (*session.Session, error) {
	if req.ConversationID == "" {
		return nil, wrapError("session", "GetSessionByConversationID", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetSessionByConversationID", ErrUnavailable)
	}
	sess := s.store.GetByConversationID(req.ConversationID)
	if sess == nil {
		return nil, wrapError("session", "GetSessionByConversationID", ErrNotFound)
	}
	return sess, nil
}

// SessionToolCall is one persisted tool call joined with its owning message
// timestamp — the fallback source for the per-step tool-call route (IC1)
// when the step row carries no persisted ledger.
type SessionToolCall struct {
	ToolName  string
	Arguments string
	Timestamp string
}

// sessionToolCallMessagePageSize is the message page size the fallback reads
// (same default GET /api/v1/sessions/{id}/messages uses).
const sessionToolCallMessagePageSize = 1000

// sessionToolCallMaxPages bounds the pagination loop in GetSessionToolCalls
// (1000 pages × 1000 messages = 1,000,000 messages) so a pathological session
// cannot pin the request handler in an unbounded read loop.
const sessionToolCallMaxPages = 1000

// GetSessionToolCalls reads the persisted tool calls of a session's messages
// using the same store query as GET /api/v1/sessions/{id}/messages
// (GetMessages + GetToolCallsForMessages). It pages through the full message
// history (sessionToolCallMessagePageSize per page, bounded by
// sessionToolCallMaxPages) so tool calls past message 1000 are not dropped
// (DM-9), then batches one GetToolCallsForMessages over all message ids.
// Calls are returned in message order with the owning message's RFC3339
// timestamp.
func (s *SessionService) GetSessionToolCalls(ctx context.Context, sessionID string) ([]SessionToolCall, error) {
	if sessionID == "" {
		return nil, wrapError("session", "GetSessionToolCalls", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetSessionToolCalls", ErrUnavailable)
	}
	var msgs []session.Message
	for page := 0; page < sessionToolCallMaxPages; page++ {
		batch, err := s.store.GetMessages(sessionID, len(msgs), sessionToolCallMessagePageSize)
		if err != nil {
			return nil, wrapError("session", "GetSessionToolCalls", err)
		}
		msgs = append(msgs, batch...)
		if len(batch) < sessionToolCallMessagePageSize {
			break
		}
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(msgs))
	atByID := make(map[int64]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
		atByID[m.ID] = m.Timestamp.UTC().Format(time.RFC3339)
	}
	byID, err := s.store.GetToolCallsForMessages(ids)
	if err != nil {
		return nil, wrapError("session", "GetSessionToolCalls", err)
	}
	var out []SessionToolCall
	for _, m := range msgs {
		for _, tc := range byID[m.ID] {
			out = append(out, SessionToolCall{
				ToolName:  tc.ToolName,
				Arguments: tc.Arguments,
				Timestamp: atByID[m.ID],
			})
		}
	}
	return out, nil
}

// DeleteSessionRequest contains delete parameters.
type DeleteSessionRequest struct {
	ID string `json:"id"`
}

// DeleteSession removes a session.
func (s *SessionService) DeleteSession(ctx context.Context, req DeleteSessionRequest) error {
	if req.ID == "" {
		return wrapError("session", "DeleteSession", ErrInvalidInput)
	}
	if s.store == nil {
		return wrapError("session", "DeleteSession", ErrUnavailable)
	}
	if !s.store.Delete(req.ID) {
		return wrapError("session", "DeleteSession", ErrNotFound)
	}
	return nil
}

// ListSessionsRequest contains list parameters.
type ListSessionsRequest struct {
	Limit       int     `json:"limit,omitempty"`
	Designation *string `json:"designation,omitempty"`
	// OriginAny restricts results to sessions whose origin is in this
	// allow-list (session-origin-views C2). nil/empty = ALL rows — the
	// exact legacy listing. Composes with Designation/Viewer via AND;
	// never overrides them.
	OriginAny []string `json:"origin_any,omitempty"`
	// EndReason restricts results to sessions whose durable end_reason
	// matches exactly (C-G1 list filter, consistent with RPC session.list).
	// Empty = unfiltered; unknown enum values are rejected.
	EndReason string `json:"end_reason,omitempty"`
	// Viewer restricts results to sessions owned by this multi-user viewer.
	// nil = unfiltered (legacy single-user behavior).
	Viewer *session.Viewer `json:"-"`
	// IncludeArchives opts the listing into the archive-resident session
	// union via the facade's ListWithArchives capability (session-fidelity
	// C-H3). Nil/false keeps the hot-only listing.
	IncludeArchives *bool `json:"include_archives,omitempty"`
}

// migrateSessionDetectionContext backfills DetectionContext from ProjectPath
// for legacy sessions that were created before DetectionContext was added.
// This is an in-memory migration only - the session store is not modified.
func migrateSessionDetectionContext(sess *session.Session) {
	if sess == nil {
		return
	}
	// Only backfill if DetectionContext is nil but ProjectPath is set
	if sess.DetectionContext == nil && sess.ProjectPath != "" {
		sess.DetectionContext = &session.DetectionContext{
			CWD: sess.ProjectPath,
		}
	}
}

// GetMostRecent returns the most recently active session, or nil if none exist.
func (s *SessionService) GetMostRecent(ctx context.Context) (*session.Session, error) {
	if s.store == nil {
		return nil, wrapError("session", "GetMostRecent", ErrUnavailable)
	}
	sessions, err := s.store.List()
	if err != nil {
		return nil, wrapError("session", "GetMostRecent", err)
	}
	if len(sessions) == 0 {
		return nil, wrapError("session", "GetMostRecent", ErrNotFound)
	}
	// Sessions from store.List() are ordered by most recent first.
	sess := sessions[0]
	// Migration: backfill DetectionContext from ProjectPath for legacy sessions
	migrateSessionDetectionContext(sess)
	return sess, nil
}

// List returns all sessions, optionally filtered by designation status and
// origin allow-list (session-origin-views C2: req.OriginAny nil/empty = ALL,
// the exact legacy listing; a set allow-list ANDs with the other filters, it
// never overrides designation or viewer scoping).
// When req.Viewer is non-nil, results are restricted to that owner (plus
// unowned legacy sessions); a nil viewer lists everything, exactly as before
// multi-user support existed.
func (s *SessionService) List(ctx context.Context, req ListSessionsRequest) ([]*session.Session, error) {
	if s.store == nil {
		return nil, wrapError("session", "List", ErrUnavailable)
	}
	if req.EndReason != "" {
		if err := session.ValidateEndReason(req.EndReason); err != nil {
			return nil, wrapError("session", "List", err)
		}
	}
	var (
		sessions []*session.Session
		err      error
	)
	if req.Viewer != nil {
		sessions, err = s.listForViewer(ctx, req.Viewer)
		// Viewer scoping comes from the OwnerStore surface (no origin
		// arg); narrow in-process so the origin filter ANDs with it.
		if err == nil && len(req.OriginAny) > 0 {
			sessions = filterByOrigin(sessions, req.OriginAny)
		}
	} else if req.IncludeArchives != nil && *req.IncludeArchives {
		if lister, ok := s.store.(archiveSessionLister); ok {
			if rows, lerr := lister.ListWithArchives(ctx, archive.SessionFilter{OriginAny: req.OriginAny}); lerr == nil {
				sessions = make([]*session.Session, 0, len(rows))
				for i := range rows {
					sessions = append(sessions, &rows[i])
				}
			} else {
				err = lerr
			}
		} else {
			sessions, err = s.store.ListFiltered(req.OriginAny)
		}
	} else {
		sessions, err = s.store.ListFiltered(req.OriginAny)
	}
	if err != nil {
		return nil, wrapError("session", "List", err)
	}

	// Optional end_reason filter (C-G1): absent lists everything; a set
	// value narrows to an exact stored end_reason match, consistent with
	// the RPC session.list handler. Applied in-process on both paths so it
	// ANDs with origin/viewer scoping (store ListFiltered carries no
	// end_reason argument).
	if req.EndReason != "" {
		sessions = filterByEndReason(sessions, req.EndReason)
	}

	// Migration: backfill DetectionContext from ProjectPath for legacy sessions
	for _, sess := range sessions {
		migrateSessionDetectionContext(sess)
	}

	// Apply optional designation filter
	if req.Designation != nil && *req.Designation != "" {
		targetStatus := session.DesignationStatus(*req.Designation)
		filtered := make([]*session.Session, 0, len(sessions))
		for _, sess := range sessions {
			if sess.Designation == nil {
				continue
			}
			if sess.Designation.Status == targetStatus {
				filtered = append(filtered, sess)
			} else if targetStatus == session.DesignationWaitingHuman &&
				sess.Designation.Status != session.DesignationNone {
				// "waiting_human" filter also accepts "human_responded" and "requires_approval"
				filtered = append(filtered, sess)
			}
		}
		sessions = filtered
	}

	// Apply limit if specified
	if req.Limit > 0 && len(sessions) > req.Limit {
		sessions = sessions[:req.Limit]
	}
	return sessions, nil
}

// listForViewer lists sessions through the store's ownership-aware surface,
// falling back to in-process filtering for stores predating OwnerStore.
func (s *SessionService) listForViewer(ctx context.Context, viewer *session.Viewer) ([]*session.Session, error) {
	if os := s.ownerStore(); os != nil {
		return os.ListForViewer(ctx, viewer)
	}
	return session.OwnedListFallback(ctx, s.store, viewer)
}

// filterByEndReason keeps rows whose stored EndReason equals reason exactly
// (C-G1 list filter semantics, matching RPC session.list), preserving order.
func filterByEndReason(sessions []*session.Session, reason string) []*session.Session {
	filtered := make([]*session.Session, 0, len(sessions))
	for _, sess := range sessions {
		if sess != nil && sess.EndReason == reason {
			filtered = append(filtered, sess)
		}
	}
	return filtered
}

// filterByOrigin keeps rows whose Origin is in originAny (session-origin-views
// C2 allow-list semantics), preserving order. Used on the viewer-scoped path
// where the OwnerStore listing carries no origin arg, so the origin filter
// ANDs with viewer scoping instead of replacing it.
func filterByOrigin(sessions []*session.Session, originAny []string) []*session.Session {
	allow := make(map[string]bool, len(originAny))
	for _, o := range originAny {
		allow[o] = true
	}
	filtered := make([]*session.Session, 0, len(sessions))
	for _, sess := range sessions {
		if allow[sess.Origin] {
			filtered = append(filtered, sess)
		}
	}
	return filtered
}

// GetSessionViewable retrieves a session by ID with an optional ownership
// check. A non-nil viewer cannot see other users' owned sessions: such a
// session is indistinguishable from a missing one (ErrNotFound).
func (s *SessionService) GetSessionViewable(ctx context.Context, req GetSessionRequest, viewer *session.Viewer) (*session.Session, error) {
	sess, err := s.GetSession(ctx, req)
	if err != nil {
		return nil, err
	}
	if !viewerMatches(sess, viewer) {
		return nil, wrapError("session", "GetSession", ErrNotFound)
	}
	return sess, nil
}

// viewerMatches reports whether sess is visible to viewer. A nil viewer sees
// everything; a set viewer sees unowned sessions plus its own.
func viewerMatches(sess *session.Session, viewer *session.Viewer) bool {
	return session.VisibleTo(sess, viewer)
}

// AttachSessionRequest contains attach parameters.
type AttachSessionRequest struct {
	ID      string `json:"id"`
	AgentID string `json:"agent_id"`
}

// Attach adds an agent to a session.
func (s *SessionService) Attach(ctx context.Context, req AttachSessionRequest) (*session.Session, error) {
	if req.ID == "" || req.AgentID == "" {
		return nil, wrapError("session", "Attach", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "Attach", ErrUnavailable)
	}
	if err := s.store.Attach(req.ID, req.AgentID); err != nil {
		return nil, wrapError("session", "Attach", err)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "Attach", ErrNotFound)
	}
	return sess, nil
}

// DetachSessionRequest contains detach parameters.
type DetachSessionRequest struct {
	ID      string `json:"id"`
	AgentID string `json:"agent_id"`
}

// Detach removes an agent from a session.
func (s *SessionService) Detach(ctx context.Context, req DetachSessionRequest) (*session.Session, error) {
	if req.ID == "" || req.AgentID == "" {
		return nil, wrapError("session", "Detach", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "Detach", ErrUnavailable)
	}
	if err := s.store.Detach(req.ID, req.AgentID); err != nil {
		return nil, wrapError("session", "Detach", err)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "Detach", ErrNotFound)
	}
	return sess, nil
}

// ForkSessionRequest contains fork parameters.
type ForkSessionRequest struct {
	SessionID     string `json:"session_id"`
	FromMessageID int64  `json:"from_message_id"`
	Name          string `json:"name,omitempty"`
}

// ForkSession creates a new session by copying messages from the source session
// up to the specified message ID.
func (s *SessionService) ForkSession(ctx context.Context, req ForkSessionRequest) (*session.Session, error) {
	if req.SessionID == "" {
		return nil, wrapError("session", "ForkSession", ErrInvalidInput)
	}
	if req.FromMessageID == 0 {
		return nil, wrapError("session", "ForkSession", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "ForkSession", ErrUnavailable)
	}
	newSession, err := s.store.ForkSession(req.SessionID, req.FromMessageID, req.Name)
	if err != nil {
		return nil, wrapError("session", "ForkSession", err)
	}
	// Lineage propagation (session-fidelity C-E1): production stores stamp
	// the fork themselves; a store that predates lineage columns but still
	// implements SetParent gets the parent stamped here so the RPC path never
	// returns an unlinked fork.
	if newSession != nil && (newSession.ParentSessionID == "" || newSession.ParentKind == "") {
		if setter, ok := s.store.(interface {
			SetParent(ctx context.Context, sessionID, parentID, kind string, parentMessageID int64) error
		}); ok {
			if err := setter.SetParent(ctx, newSession.ID, req.SessionID, session.ParentKindFork, req.FromMessageID); err != nil {
				return nil, wrapError("session", "ForkSession", err)
			}
			newSession.ParentSessionID = req.SessionID
			newSession.ParentKind = session.ParentKindFork
			newSession.ParentMessageID = req.FromMessageID
		}
	}
	return newSession, nil
}

// ResumeSessionRequest contains resume parameters.
type ResumeSessionRequest struct {
	ID string `json:"id"`
}

// ResumeSession restores a session into active memory by returning its current state.
// The caller (agent loop) handles restoring the conversation from the session store.
func (s *SessionService) ResumeSession(ctx context.Context, req ResumeSessionRequest) (*session.Session, error) {
	if req.ID == "" {
		return nil, wrapError("session", "ResumeSession", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "ResumeSession", ErrUnavailable)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "ResumeSession", ErrNotFound)
	}
	if err := s.store.UpdateActivity(req.ID); err != nil {
		return nil, wrapError("session", "ResumeSession", err)
	}
	return sess, nil
}

// BranchSessionRequest contains branch navigation parameters.
type BranchSessionRequest struct {
	ID              string `json:"id"`
	TargetMessageID int64  `json:"target_message_id"`
}

// BranchSession navigates to a branch point in the session tree.
func (s *SessionService) BranchSession(ctx context.Context, req BranchSessionRequest) (*session.Session, error) {
	if req.ID == "" {
		return nil, wrapError("session", "BranchSession", ErrInvalidInput)
	}
	if req.TargetMessageID == 0 {
		return nil, wrapError("session", "BranchSession", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "BranchSession", ErrUnavailable)
	}
	// Navigate the branch in the store
	_, err := s.store.NavigateToBranch(req.ID, req.TargetMessageID)
	if err != nil {
		return nil, wrapError("session", "BranchSession", err)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "BranchSession", ErrNotFound)
	}
	return sess, nil
}

// ListBranchesRequest contains parameters for listing branches.
type ListBranchesRequest struct {
	ID string `json:"id"`
}

// ListBranches returns all branches for a session.
func (s *SessionService) ListBranches(ctx context.Context, req ListBranchesRequest) ([]session.Branch, error) {
	if req.ID == "" {
		return nil, wrapError("session", "ListBranches", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "ListBranches", ErrUnavailable)
	}
	branches, err := s.store.GetMessageBranches(req.ID)
	if err != nil {
		return nil, wrapError("session", "ListBranches", err)
	}
	return branches, nil
}

// GetTreeRequest contains parameters for getting the tree structure.
type GetTreeRequest struct {
	ID string `json:"id"`
}

// GetTree returns the full tree structure for a session.
func (s *SessionService) GetTree(ctx context.Context, req GetTreeRequest) ([]session.TreeNode, error) {
	if req.ID == "" {
		return nil, wrapError("session", "GetTree", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "GetTree", ErrUnavailable)
	}
	nodes, err := s.store.GetTree(req.ID)
	if err != nil {
		return nil, wrapError("session", "GetTree", err)
	}
	return nodes, nil
}

// CompactSessionRequest contains parameters for triggering compaction.
type CompactSessionRequest struct {
	ID string `json:"id"`
}

// CompactSession triggers compaction on a session by inserting a compaction entry.
// This is a manual trigger; when progressive compaction is enabled, session-tree
// compaction rows are written automatically by the progressive-compaction
// persistence sink as background summarization completes each segment.
// DesignatedSessionSummary is a minimal view of a session with active designation.
type DesignatedSessionSummary struct {
	ID           string                      `json:"id"`
	Name         string                      `json:"name"`
	LastActivity string                      `json:"last_activity"`
	Designation  *session.SessionDesignation `json:"designation"`
}

// GetDesignated returns sessions whose designation is non-trivial (not "none").
func (s *SessionService) GetDesignated(ctx context.Context) (int, []DesignatedSessionSummary, error) {
	if s.store == nil {
		return 0, nil, wrapError("session", "GetDesignated", ErrUnavailable)
	}

	designatedIDs, err := s.store.GetDesignatedSessionIDs()
	if err != nil {
		return 0, nil, wrapError("session", "GetDesignated", err)
	}

	// Build map of designated IDs for quick lookup
	designatedMap := make(map[string]bool, len(designatedIDs))
	for _, id := range designatedIDs {
		designatedMap[id] = true
	}

	sessions, err := s.store.List()
	if err != nil {
		return 0, nil, wrapError("session", "GetDesignated", err)
	}

	designatedCount := 0
	result := make([]DesignatedSessionSummary, 0)
	for _, sess := range sessions {
		if !designatedMap[sess.ID] {
			continue
		}
		designation := sess.Designation
		if designation != nil && designation.Status != session.DesignationNone {
			designatedCount++
			result = append(result, DesignatedSessionSummary{
				ID:   sess.ID,
				Name: sess.Name,
				// Fixed-width sub-second stamp (issue #173): consumers
				// order these strings lexically; second-precision or
				// zero-trimmed shapes invert same-second order ('Z'
				// 0x5A sorts above any digit).
				LastActivity: sess.LastActivity.UTC().Format("2006-01-02T15:04:05.000000000Z07:00"),
				Designation:  designation,
			})
		}
	}
	return designatedCount, result, nil
}

func (s *SessionService) CompactSession(ctx context.Context, req CompactSessionRequest) (map[string]any, error) {
	if req.ID == "" {
		return nil, wrapError("session", "CompactSession", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "CompactSession", ErrUnavailable)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "CompactSession", ErrNotFound)
	}

	// C-G2 compaction lock (session-fidelity leaf 07/02): compaction
	// acquires kind=compaction for the session and refuses while a turn
	// lease is active (a live turn must never race an out-of-band
	// compaction). Stores without the lease capability keep the legacy
	// unguarded path.
	if leaseStore, ok := s.store.(sessionLeaseStore); ok {
		if holder, expiresAt, held, lerr := leaseStore.LeaseHeldBy(ctx, sess.ID, session.LeaseKindTurn); lerr != nil {
			return nil, wrapError("session", "CompactSession", lerr)
		} else if held {
			return nil, wrapError("session", "CompactSession", &session.ErrLeaseHeld{
				Holder:    holder,
				ExpiresAt: expiresAt,
			})
		}
		rel, lerr := leaseStore.AcquireLease(ctx, sess.ID, session.LeaseKindCompaction, session.ProcessLeaseHolder(), session.DefaultLeaseTTL)
		if lerr != nil {
			return nil, wrapError("session", "CompactSession", lerr)
		}
		defer rel()
	}

	// Get current leaf and message count
	leafID, err := s.store.GetLeafMessageID(sess.ID)
	if err != nil {
		return nil, wrapError("session", "CompactSession", err)
	}
	if leafID == 0 {
		return nil, wrapError("session", "CompactSession", ErrInvalidInput)
	}

	// Get current path to check if compaction is needed
	path, err := s.store.GetMessagePath(sess.ID, leafID)
	if err != nil {
		return nil, wrapError("session", "CompactSession", err)
	}

	if len(path) == 0 {
		return map[string]any{
			"status":  "no_messages",
			"message": "no messages to compact",
		}, nil
	}

	return map[string]any{
		"status":        "counted",
		"session_id":    sess.ID,
		"message_count": len(path),
	}, nil
}

// GetDesignation retrieves the designation of a specific session.
func (s *SessionService) GetDesignation(ctx context.Context, sessionID string) (*session.Session, *session.SessionDesignation, error) {
	if sessionID == "" {
		return nil, nil, wrapError("session", "GetDesignation", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, nil, wrapError("session", "GetDesignation", ErrUnavailable)
	}
	sess := s.store.Get(sessionID)
	if sess == nil {
		return nil, nil, wrapError("session", "GetDesignation", ErrNotFound)
	}
	return sess, sess.Designation, nil
}

// AcknowledgeDesignation clears a session's designation and marks it as acknowledged.
func (s *SessionService) AcknowledgeDesignation(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return wrapError("session", "AcknowledgeDesignation", ErrInvalidInput)
	}
	if s.store == nil {
		return wrapError("session", "AcknowledgeDesignation", ErrUnavailable)
	}

	if err := s.store.ClearDesignation(sessionID); err != nil {
		return wrapError("session", "AcknowledgeDesignation", err)
	}

	return nil
}

// ClearMessages removes all persisted messages for a session, resetting
// the conversation history. The session itself is preserved.
func (s *SessionService) ClearMessages(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return wrapError("session", "ClearMessages", ErrInvalidInput)
	}
	if s.store == nil {
		return wrapError("session", "ClearMessages", ErrUnavailable)
	}
	if err := s.store.ClearMessages(sessionID); err != nil {
		if strings.Contains(err.Error(), "not found") {
			return wrapError("session", "ClearMessages", ErrNotFound)
		}
		return wrapError("session", "ClearMessages", err)
	}
	return nil
}

// ArchiveSessionRequest contains archive parameters.
type ArchiveSessionRequest struct {
	ID       string `json:"id"`
	Archived bool   `json:"archived"`
}

// ArchiveSession sets or clears the archived flag on a session. Archived
// sessions are preserved but sorted to the bottom of the list.
func (s *SessionService) ArchiveSession(ctx context.Context, req ArchiveSessionRequest) error {
	if req.ID == "" {
		return wrapError("session", "ArchiveSession", ErrInvalidInput)
	}
	if s.store == nil {
		return wrapError("session", "ArchiveSession", ErrUnavailable)
	}
	if err := s.store.Archive(req.ID, req.Archived); err != nil {
		// store.Archive returns an error whose message contains "not found"
		// when the session ID does not exist; map to ErrNotFound for
		// consistent HTTP 404 mapping via handleServiceError.
		if strings.Contains(err.Error(), "not found") {
			return wrapError("session", "ArchiveSession", ErrNotFound)
		}
		return wrapError("session", "ArchiveSession", err)
	}
	return nil
}

// SearchMessages performs a server-side content search across all sessions.
// Delegates to the store's FTS5 index (SQLiteStore) or in-memory fallback
// (MemoryStore).
type SearchMessagesRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

// GetMessageCount returns the total number of messages in a session.
func (s *SessionService) GetMessageCount(ctx context.Context, sessionID string) (int, error) {
	if s.store == nil {
		return 0, wrapError("session", "GetMessageCount", ErrUnavailable)
	}
	count, err := s.store.GetMessageCount(sessionID)
	if err != nil {
		return 0, wrapError("session", "GetMessageCount", err)
	}
	return count, nil
}

// UpdateDescription sets a session's description text.
type UpdateDescriptionRequest struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

func (s *SessionService) UpdateDescription(ctx context.Context, req UpdateDescriptionRequest) (*session.Session, error) {
	if req.ID == "" {
		return nil, wrapError("session", "UpdateDescription", ErrInvalidInput)
	}
	if s.store == nil {
		return nil, wrapError("session", "UpdateDescription", ErrUnavailable)
	}
	sess := s.store.Get(req.ID)
	if sess == nil {
		return nil, wrapError("session", "UpdateDescription", ErrNotFound)
	}
	if err := s.store.UpdateDescription(req.ID, req.Description); err != nil {
		return nil, wrapError("session", "UpdateDescription", err)
	}
	sess.Description = req.Description
	// UpdateDescription is the USER rename lane: the store stamps the
	// user-set marker; mirror it on the returned row (MemoryStore returns
	// the live pointer, SQLiteStore a fresh scan - keep both consistent).
	sess.DescriptionUserSet = true
	return sess, nil
}
