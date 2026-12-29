package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

// ErrArchivedReadOnly is returned when a write (or, with AutoThaw off, a
// message read) targets a session that lives in an archive file.
var ErrArchivedReadOnly = errors.New("archive: session is archived (read-only until thawed)")

// ArchivedStore is the session.Store facade over the hot SQLiteStore and the
// monthly archive files (C-H2 / master GC10). Hot methods delegate to the hot
// store; id-addressed reads dispatch to the archive holding the session.
// Metadata reads (Get/List) never thaw; message reads thaw when AutoThaw is
// enabled and return ErrArchivedReadOnly otherwise.
type ArchivedStore struct {
	hot   *session.SQLiteStore
	mgr   *Manager
	opts  Options
	loc   *locator
	cache *handleCache
}

// NewArchivedStore builds the facade over hot and mgr. The locator is built
// eagerly from the ledger (state=done) plus an archive sessions scan.
func NewArchivedStore(hot *session.SQLiteStore, mgr *Manager, opts Options) (*ArchivedStore, error) {
	if hot == nil {
		return nil, fmt.Errorf("archive: NewArchivedStore requires a non-nil hot store")
	}
	if mgr == nil {
		return nil, fmt.Errorf("archive: NewArchivedStore requires a non-nil manager")
	}
	if hot.DB() == nil {
		return nil, fmt.Errorf("archive: NewArchivedStore: hot store has nil db handle")
	}
	s := &ArchivedStore{
		hot:   hot,
		mgr:   mgr,
		opts:  opts,
		loc:   newLocator(hot.DB(), mgr.archiveDir),
		cache: newHandleCache(defaultHandleCapacity),
	}
	if err := s.loc.rebuild(); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the hot store handle (projection-cache capability, C-H2).
func (s *ArchivedStore) DB() *sql.DB {
	return s.hot.DB()
}

// Close releases the cached archive handles and closes the hot store.
func (s *ArchivedStore) Close() error {
	cacheErr := s.cache.close()
	hotErr := s.hot.Close()
	if cacheErr != nil {
		return cacheErr
	}
	return hotErr
}

// --- internal dispatch helpers ---------------------------------------------

// archivedReadOnly reports whether sessionID is currently archive-resident.
func (s *ArchivedStore) archivedReadOnly(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	_, ok := s.loc.lookup(sessionID)
	return ok
}

// guardWrite rejects writes that target an archive-resident session.
func (s *ArchivedStore) guardWrite(sessionID string) error {
	if s.archivedReadOnly(sessionID) {
		return fmt.Errorf("%w: %s", ErrArchivedReadOnly, sessionID)
	}
	return nil
}

// archivePath returns the archive file that holds sessionID, if any.
func (s *ArchivedStore) archivePath(sessionID string) (string, bool) {
	return s.loc.lookup(sessionID)
}

// prepareMessageRead gates message/thread reads on archive-resident sessions:
// AutoThaw on thaws the session into hot (then the hot read proceeds), off
// returns ErrArchivedReadOnly. Hot or unknown ids are left to the hot store.
func (s *ArchivedStore) prepareMessageRead(ctx context.Context, sessionID string) error {
	if sessionID == "" || s.hot.Get(sessionID) != nil {
		return nil
	}
	path, ok := s.archivePath(sessionID)
	if !ok {
		return nil
	}
	if !s.opts.AutoThaw {
		return fmt.Errorf("%w: %s", ErrArchivedReadOnly, sessionID)
	}
	if s.hot.Get(sessionID) != nil {
		return nil
	}
	if err := s.Thaw(ctx, sessionID); err != nil {
		return fmt.Errorf("archive: auto-thaw %s (%s): %w", sessionID, path, err)
	}
	return nil
}

// withArchive runs fn against the cached read-only handle for path.
func (s *ArchivedStore) withArchive(path string, fn func(db *sql.DB) error) error {
	db, err := s.cache.get(path)
	if err != nil {
		return err
	}
	return fn(db)
}

// --- session.Store: creation / metadata reads -------------------------------

func (s *ArchivedStore) Create(name string) (*session.Session, error) {
	return s.hot.Create(name)
}

func (s *ArchivedStore) Ensure(id, name string) (*session.Session, error) {
	if err := s.guardWrite(id); err != nil {
		return nil, err
	}
	return s.hot.Ensure(id, name)
}

// Get returns hot metadata first, then archive metadata. Never thaws.
func (s *ArchivedStore) Get(id string) *session.Session {
	if id == "" {
		return nil
	}
	if sess := s.hot.Get(id); sess != nil {
		return sess
	}
	path, ok := s.archivePath(id)
	if !ok {
		return nil
	}
	var sess *session.Session
	err := s.withArchive(path, func(db *sql.DB) error {
		row := db.QueryRow(`SELECT `+archiveSessionSelectCols+` FROM sessions s WHERE s.id = ?`, id)
		got := scanArchivedSessionRow(row.Scan)
		if got == nil {
			return sql.ErrNoRows
		}
		sess = got
		return nil
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			s.loc.remove(id)
		}
		return nil
	}
	return sess
}

// GetByConversationID returns hot metadata first, then scans archive files for
// a matching conversation_id. Never thaws.
func (s *ArchivedStore) GetByConversationID(conversationID string) *session.Session {
	if conversationID == "" {
		return nil
	}
	if sess := s.hot.GetByConversationID(conversationID); sess != nil {
		return sess
	}
	paths := s.loc.archivePaths()
	for _, path := range paths {
		var sess *session.Session
		err := s.withArchive(path, func(db *sql.DB) error {
			row := db.QueryRow(`SELECT `+archiveSessionSelectCols+` FROM sessions s WHERE s.conversation_id = ? LIMIT 1`, conversationID)
			got := scanArchivedSessionRow(row.Scan)
			if got == nil {
				return sql.ErrNoRows
			}
			sess = got
			return nil
		})
		if err == nil && sess != nil {
			return sess
		}
	}
	return nil
}

func (s *ArchivedStore) GetMostRecent() *session.Session {
	return s.hot.GetMostRecent()
}

func (s *ArchivedStore) List() ([]*session.Session, error) {
	return s.hot.List()
}

func (s *ArchivedStore) ListFiltered(originAny []string) ([]*session.Session, error) {
	return s.hot.ListFiltered(originAny)
}

// --- session.Store: writes (guarded) ----------------------------------------

// Delete hard-deletes a session. The documented contract is that hard delete
// works on archived and un-archived sessions alike (docs/workflows/session.md
// "Archive"): an archived session is thawed back into hot — the thaw drops its
// archive-file rows — and then deleted there. A thaw failure still reports
// false: the Store.Delete bool has no error channel (L-5), but the session
// file is never left half-deleted by the attempt (thaw is crash-safe and
// idempotent).
func (s *ArchivedStore) Delete(id string) bool {
	if s.archivedReadOnly(id) {
		if err := s.Thaw(context.Background(), id); err != nil {
			return false
		}
	}
	return s.hot.Delete(id)
}

func (s *ArchivedStore) Attach(sessionID, clientID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.Attach(sessionID, clientID)
}

func (s *ArchivedStore) Detach(sessionID, clientID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.Detach(sessionID, clientID)
}

func (s *ArchivedStore) UpdateActivity(sessionID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.UpdateActivity(sessionID)
}

func (s *ArchivedStore) AddWorker(sessionID, workerID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.AddWorker(sessionID, workerID)
}

func (s *ArchivedStore) RemoveWorker(sessionID, workerID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.RemoveWorker(sessionID, workerID)
}

func (s *ArchivedStore) SaveMessages(sessionID string, messages []session.Message) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SaveMessages(sessionID, messages)
}

func (s *ArchivedStore) UpdateDescription(sessionID, description string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.UpdateDescription(sessionID, description)
}

func (s *ArchivedStore) UpdateDescriptionAuto(sessionID, description string) (bool, error) {
	if err := s.guardWrite(sessionID); err != nil {
		return false, err
	}
	return s.hot.UpdateDescriptionAuto(sessionID, description)
}

func (s *ArchivedStore) UpdateName(sessionID, name string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.UpdateName(sessionID, name)
}

func (s *ArchivedStore) Archive(sessionID string, archived bool) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.Archive(sessionID, archived)
}

func (s *ArchivedStore) MigrateSchema(sessionID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.MigrateSchema(sessionID)
}

func (s *ArchivedStore) SetLeafMessageID(sessionID string, messageID int64) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetLeafMessageID(sessionID, messageID)
}

func (s *ArchivedStore) NavigateToBranch(sessionID string, targetMessageID int64) (int64, error) {
	if err := s.guardWrite(sessionID); err != nil {
		return 0, err
	}
	return s.hot.NavigateToBranch(sessionID, targetMessageID)
}

func (s *ArchivedStore) ForkSession(sourceSessionID string, fromMessageID int64, newName string) (*session.Session, error) {
	if err := s.guardWrite(sourceSessionID); err != nil {
		return nil, err
	}
	return s.hot.ForkSession(sourceSessionID, fromMessageID, newName)
}

func (s *ArchivedStore) SaveMessagesWithToolCalls(sessionID string, messages []session.Message, toolCalls map[int][]session.ToolCall) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SaveMessagesWithToolCalls(sessionID, messages, toolCalls)
}

func (s *ArchivedStore) SaveToolCalls(messageID int64, toolCalls []session.ToolCall) error {
	return s.hot.SaveToolCalls(messageID, toolCalls)
}

func (s *ArchivedStore) GetToolCalls(messageID int64) ([]session.ToolCall, error) {
	return s.hot.GetToolCalls(messageID)
}

func (s *ArchivedStore) GetToolCallsForMessages(messageIDs []int64) (map[int64][]session.ToolCall, error) {
	return s.hot.GetToolCallsForMessages(messageIDs)
}

func (s *ArchivedStore) SetProject(sessionID, projectID, projectPath string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetProject(sessionID, projectID, projectPath)
}

func (s *ArchivedStore) SetWorktree(sessionID, worktreeID, worktreePath string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetWorktree(sessionID, worktreeID, worktreePath)
}

// UpdateSessionsProjectPath follows a project rebind/rename in BOTH stores:
// the hot store first, then every archive file that still carries oldPath.
//
// Before this fan-out, only the hot store was updated, so sessions already
// rolled into a monthly archive kept the pre-rebind path forever — a later
// thaw restored the stale row and the revived session ran in a directory the
// project no longer points at. Archive files are mutable by design (thaw
// rewrites and deletes rows in them), so forwarding the update is the honest
// alternative to refusing the rebind for archive-resident sessions.
//
// Only project_path is rewritten: project_id is unchanged by a rebind or a
// rename, and last_activity is deliberately NOT bumped (the file a session
// lives in is bucketed by the month of its last activity; re-stamping would
// leave a row in the wrong month without the rollover machinery that only
// Rollover/Thaw own).
func (s *ArchivedStore) UpdateSessionsProjectPath(ctx context.Context, oldPath, newPath string) error {
	if err := s.hot.UpdateSessionsProjectPath(ctx, oldPath, newPath); err != nil {
		return err
	}
	if oldPath == newPath {
		return nil
	}
	return s.updateArchivedSessionProjectPaths(ctx, oldPath, newPath)
}

// updateArchivedSessionProjectPaths rewrites project_path in every archive
// file holding sessions still pinned to oldPath. Each file is updated on its
// own write connection (the same open posture rollover uses); a file whose
// rows changed has its cached read-only handle evicted, mirroring the thaw
// precedent in handleCache.remove.
func (s *ArchivedStore) updateArchivedSessionProjectPaths(ctx context.Context, oldPath, newPath string) error {
	if s.mgr == nil || s.mgr.archiveDir == "" {
		return nil
	}
	paths, err := filepath.Glob(filepath.Join(s.mgr.archiveDir, "sessions-*.db"))
	if err != nil {
		return fmt.Errorf("archive: glob for project-path follow-up: %w", err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		updated, err := rewriteArchiveProjectPath(ctx, path, oldPath, newPath)
		if err != nil {
			return err
		}
		if updated > 0 {
			s.cache.remove(path)
		}
	}
	return nil
}

// rewriteArchiveProjectPath updates one archive file and reports how many rows
// carried oldPath.
func rewriteArchiveProjectPath(ctx context.Context, path, oldPath, newPath string) (int64, error) {
	db, err := openArchiveWrite(path)
	if err != nil {
		return 0, err
	}
	defer closeArchive(db)
	res, err := db.ExecContext(ctx,
		`UPDATE sessions SET project_path = ? WHERE project_path = ?`, newPath, oldPath)
	if err != nil {
		return 0, fmt.Errorf("archive: update project path in %s: %w", filepath.Base(path), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("archive: update project path rows in %s: %w", filepath.Base(path), err)
	}
	return n, nil
}

func (s *ArchivedStore) SetDetectionContext(sessionID string, dc *session.DetectionContext) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetDetectionContext(sessionID, dc)
}

func (s *ArchivedStore) SetGoalID(sessionID, goalID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetGoalID(sessionID, goalID)
}

func (s *ArchivedStore) SetLifecycleHook(hook session.SessionLifecycleHook) {
	s.hot.SetLifecycleHook(hook)
}

func (s *ArchivedStore) SetEmployeeID(sessionID, employeeID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetEmployeeID(sessionID, employeeID)
}

func (s *ArchivedStore) SetOrigin(sessionID, origin string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetOrigin(sessionID, origin)
}

func (s *ArchivedStore) SetEndReason(ctx context.Context, sessionID, reason string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetEndReason(ctx, sessionID, reason)
}

func (s *ArchivedStore) SetPlanMode(sessionID string, on bool) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetPlanMode(sessionID, on)
}

func (s *ArchivedStore) SetNoFence(sessionID string, noFence bool) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetNoFence(sessionID, noFence)
}

func (s *ArchivedStore) SetForeground(sessionID string, foreground bool) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetForeground(sessionID, foreground)
}

func (s *ArchivedStore) SetLastUserMessage(sessionID string, at time.Time) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetLastUserMessage(sessionID, at)
}

func (s *ArchivedStore) SetMessageEdges(sessionID string, edges []session.MessageEdge) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetMessageEdges(sessionID, edges)
}

func (s *ArchivedStore) ClearMessages(sessionID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.ClearMessages(sessionID)
}

func (s *ArchivedStore) StoreEmbedding(ctx context.Context, messageID int64, embedding []float32) error {
	return s.hot.StoreEmbedding(ctx, messageID, embedding)
}

func (s *ArchivedStore) UnembeddedMessages(ctx context.Context, limit int) ([]session.MessageSearchResult, error) {
	return s.hot.UnembeddedMessages(ctx, limit)
}

// --- session.Store: message reads (auto-thaw gate) ---------------------------

func (s *ArchivedStore) GetMessages(sessionID string, offset, limit int) ([]session.Message, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetMessages(sessionID, offset, limit)
}

func (s *ArchivedStore) GetMessageCount(sessionID string) (int, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return 0, err
	}
	return s.hot.GetMessageCount(sessionID)
}

func (s *ArchivedStore) HasResponses(sessionID string) (bool, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return false, err
	}
	return s.hot.HasResponses(sessionID)
}

func (s *ArchivedStore) GetLeafMessageID(sessionID string) (int64, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return 0, err
	}
	return s.hot.GetLeafMessageID(sessionID)
}

func (s *ArchivedStore) GetMessagePath(sessionID string, leafID int64) ([]session.Message, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetMessagePath(sessionID, leafID)
}

func (s *ArchivedStore) GetMessageIDRange(sessionID string, fromID, toID int64) ([]session.Message, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetMessageIDRange(sessionID, fromID, toID)
}

func (s *ArchivedStore) GetPrefixBlocks(sessionID string) ([]string, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetPrefixBlocks(sessionID)
}

func (s *ArchivedStore) GetMessageBranches(sessionID string) ([]session.Branch, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetMessageBranches(sessionID)
}

func (s *ArchivedStore) GetTree(sessionID string) ([]session.TreeNode, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetTree(sessionID)
}

func (s *ArchivedStore) GetMessageEdges(sessionID string) ([]session.MessageEdge, error) {
	if err := s.prepareMessageRead(context.Background(), sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetMessageEdges(sessionID)
}

// GetSchemaVersion is metadata: archived ids read the stamped version from the
// archive file without thawing.
func (s *ArchivedStore) GetSchemaVersion(sessionID string) (int, error) {
	if s.hot.Get(sessionID) != nil {
		return s.hot.GetSchemaVersion(sessionID)
	}
	path, ok := s.archivePath(sessionID)
	if !ok {
		return s.hot.GetSchemaVersion(sessionID)
	}
	var v int
	err := s.withArchive(path, func(db *sql.DB) error {
		return db.QueryRow(`SELECT schema_version FROM sessions WHERE id = ?`, sessionID).Scan(&v)
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("session not found: %s", sessionID)
		}
		return 0, err
	}
	return v, nil
}

// --- session.Store: search (hot delegation; archive fan-out lives in
// facade_search.go) ----------------------------------------------------------

func (s *ArchivedStore) SearchMessages(ctx context.Context, query string, limit int) ([]session.MessageSearchResult, error) {
	return s.hot.SearchMessages(ctx, query, limit)
}

func (s *ArchivedStore) SearchMessagesSubstring(ctx context.Context, query string, limit int, sessionID string) ([]session.MessageSearchResult, error) {
	return s.hot.SearchMessagesSubstring(ctx, query, limit, sessionID)
}

func (s *ArchivedStore) SearchMessagesSemantic(ctx context.Context, embedding []float32, limit int) ([]session.MessageSearchResult, error) {
	return s.hot.SearchMessagesSemantic(ctx, embedding, limit)
}

// --- session.Store: threads --------------------------------------------------

func (s *ArchivedStore) CreateThread(ctx context.Context, thread *session.Thread) error {
	if thread != nil {
		if err := s.guardWrite(thread.SessionID); err != nil {
			return err
		}
	}
	return s.hot.CreateThread(ctx, thread)
}

func (s *ArchivedStore) GetThread(ctx context.Context, threadID string) (*session.Thread, error) {
	return s.hot.GetThread(ctx, threadID)
}

func (s *ArchivedStore) ListThreadsBySession(ctx context.Context, sessionID string) ([]*session.Thread, error) {
	if err := s.prepareMessageRead(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.hot.ListThreadsBySession(ctx, sessionID)
}

func (s *ArchivedStore) GetActiveThread(ctx context.Context, sessionID string) (*session.Thread, error) {
	if err := s.prepareMessageRead(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.hot.GetActiveThread(ctx, sessionID)
}

func (s *ArchivedStore) UpdateThread(ctx context.Context, thread *session.Thread) error {
	if thread != nil {
		if err := s.guardWrite(thread.SessionID); err != nil {
			return err
		}
	}
	return s.hot.UpdateThread(ctx, thread)
}

func (s *ArchivedStore) DeleteThread(ctx context.Context, threadID string) error {
	return s.hot.DeleteThread(ctx, threadID)
}

func (s *ArchivedStore) SetActiveThread(ctx context.Context, sessionID, threadID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.SetActiveThread(ctx, sessionID, threadID)
}

// --- session.Store: designations --------------------------------------------

func (s *ArchivedStore) GetDesignatedSessionIDs() ([]string, error) {
	return s.hot.GetDesignatedSessionIDs()
}

func (s *ArchivedStore) UpdateDesignation(sessionID string, status session.DesignationStatus, reason, priority string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.UpdateDesignation(sessionID, status, reason, priority)
}

func (s *ArchivedStore) ClearDesignation(sessionID string) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.ClearDesignation(sessionID)
}

// --- session.Store: child descriptors ---------------------------------------

func (s *ArchivedStore) SaveChildDescriptor(ctx context.Context, rec session.ChildDescriptorRecord) error {
	return s.hot.SaveChildDescriptor(ctx, rec)
}

func (s *ArchivedStore) GetChildDescriptor(ctx context.Context, childID string) (session.ChildDescriptorRecord, error) {
	return s.hot.GetChildDescriptor(ctx, childID)
}

func (s *ArchivedStore) RemoveChildDescriptor(ctx context.Context, childID string) error {
	return s.hot.RemoveChildDescriptor(ctx, childID)
}

// --- archive metadata scanning helpers ---------------------------------------

// archiveSessionSelectCols is the explicit session column list scanned by the
// archive metadata readers (mirrors SQLiteStore.scanSessionRow).
const archiveSessionSelectCols = `s.id, s.name, s.conversation_id, s.created_at, s.last_activity, s.attached_clients, s.worker_ids, s.description, s.leaf_message_id, s.project_id, s.project_path, s.no_fence, s.archived, s.worktree_id, s.worktree_path, s.owner_id, s.foreground, s.last_user_message_at, s.detection_context, s.goal_id, s.employee_id, s.plan_mode, s.description_user_set, s.origin, s.parent_session_id, s.parent_kind, s.parent_message_id, s.end_reason`

// scanArchivedSessionRow materializes a session.Session from an archive
// sessions row using the same column order and parsing as the hot store.
func scanArchivedSessionRow(scan func(dest ...any) error) *session.Session {
	var (
		id, name, convID          string
		createdAt, lastActivity   string
		attachedJSON, workersJSON string
		description               sql.NullString
		leafMessageID             sql.NullInt64
		projectID, projectPath    sql.NullString
		worktreeID, worktreePath  sql.NullString
		noFence                   bool
		archived                  bool
		ownerID                   sql.NullString
		foreground                bool
		lastUserMessageAt         sql.NullString
		detectionContextJSON      sql.NullString
		goalID                    sql.NullString
		employeeID                sql.NullString
		planMode                  bool
		descriptionUserSet        bool
		origin                    sql.NullString
		parentSessionID           sql.NullString
		parentKind                sql.NullString
		parentMessageID           sql.NullInt64
		endReason                 sql.NullString
	)
	err := scan(&id, &name, &convID, &createdAt, &lastActivity, &attachedJSON, &workersJSON, &description, &leafMessageID, &projectID, &projectPath, &noFence, &archived, &worktreeID, &worktreePath, &ownerID, &foreground, &lastUserMessageAt, &detectionContextJSON, &goalID, &employeeID, &planMode, &descriptionUserSet, &origin, &parentSessionID, &parentKind, &parentMessageID, &endReason)
	if err != nil {
		return nil
	}

	sess := &session.Session{
		ID:                 id,
		Name:               name,
		ConversationID:     convID,
		NoFence:            noFence,
		Archived:           archived,
		Foreground:         foreground,
		DescriptionUserSet: descriptionUserSet,
		PlanMode:           planMode,
		AttachedClients:    []string{},
		WorkerIDs:          []string{},
	}
	if description.Valid {
		sess.Description = description.String
	}
	if leafMessageID.Valid {
		v := leafMessageID.Int64
		sess.LeafMessageID = &v
	}
	if projectID.Valid {
		sess.ProjectID = projectID.String
	}
	if projectPath.Valid {
		sess.ProjectPath = projectPath.String
	}
	if worktreeID.Valid {
		sess.WorktreeID = worktreeID.String
	}
	if worktreePath.Valid {
		sess.WorktreePath = worktreePath.String
	}
	if ownerID.Valid {
		sess.OwnerID = ownerID.String
	}
	if lastUserMessageAt.Valid && lastUserMessageAt.String != "" {
		if t, err := time.Parse(time.RFC3339, lastUserMessageAt.String); err == nil {
			sess.LastUserMessageAt = t
		}
	}
	if detectionContextJSON.Valid && detectionContextJSON.String != "" {
		var dc session.DetectionContext
		if err := json.Unmarshal([]byte(detectionContextJSON.String), &dc); err == nil {
			sess.DetectionContext = &dc
		}
	}
	if goalID.Valid {
		sess.GoalID = goalID.String
	}
	if employeeID.Valid {
		sess.EmployeeID = employeeID.String
	}
	if origin.Valid {
		sess.Origin = origin.String
	}
	if parentSessionID.Valid {
		sess.ParentSessionID = parentSessionID.String
	}
	if parentKind.Valid {
		sess.ParentKind = parentKind.String
	}
	if parentMessageID.Valid {
		sess.ParentMessageID = parentMessageID.Int64
	}
	if endReason.Valid {
		sess.EndReason = endReason.String
	}
	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		sess.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339, lastActivity); err == nil {
		sess.LastActivity = t
	}
	if attachedJSON != "" {
		if err := json.Unmarshal([]byte(attachedJSON), &sess.AttachedClients); err != nil {
			sess.AttachedClients = []string{}
		}
	}
	if workersJSON != "" {
		if err := json.Unmarshal([]byte(workersJSON), &sess.WorkerIDs); err != nil {
			sess.WorkerIDs = []string{}
		}
	}
	return sess
}
