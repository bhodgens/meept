package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/queue"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects
)

// ErrTaskNotFound is returned when a task cannot be found by ID.
var ErrTaskNotFound = errors.New("task not found")

// Store provides SQLite persistence for tasks.
type Store struct {
	db        *sql.DB
	stepStore *StepStore
	logger    *slog.Logger
}

// NewStoreFromDB wraps an ALREADY-OPEN tasks database: pool sizing,
// migration, and the step store init are identical to NewStore, minus the
// sql.Open. NewStore delegates here; the scan-gate pins in internal/agent
// also call it directly, routing sql.Open through a counting driver
// wrapper without touching production wiring. Ownership (regression
// RG-12b, 2026-11-27): NewStoreFromDB closes the handle on ITS OWN error
// returns, so a direct caller that ignores the error cannot leak the
// connection; on success the caller owns the handle (close the Store).
func NewStoreFromDB(db *sql.DB, logger *slog.Logger) (retStore *Store, retErr error) {
	defer func() {
		if retErr != nil && db != nil {
			if cerr := db.Close(); cerr != nil {
				logger.Warn("task store: closing failed handle after construction error", "error", cerr)
			}
		}
	}()
	if logger == nil {
		logger = slog.Default()
	}
	// Serialize writes at the connection-pool level: sqlite allows exactly
	// one writer at a time, so a pool wider than the writer count only adds
	// BUSY handoffs. Multiple *readers* remain allowed under WAL.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}
	store := &Store{
		db:     db,
		logger: logger,
	}
	if err := store.migrate(); err != nil {
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}
	// Initialize step store using the same database connection
	stepStore, err := NewStepStore(db, logger.With("component", "step-store"))
	if err != nil {
		return nil, fmt.Errorf("failed to initialize step store: %w", err)
	}
	store.stepStore = stepStore
	return store, nil
}

// NewStore creates a new SQLite-backed task store. Schema migrations are
// declared in migrations.go (storeMigrations) and applied at the end of
// migrate(); the tasks database is shared with StepStore, whose column
// migrations live in the same contiguous registry history.
func NewStore(dbPath string, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}

	// modernc.org/sqlite honors `_pragma=...` DSN params only; the
	// mattn-style `_journal_mode`/`_busy_timeout` keys used here previously
	// were silently ignored, leaving the store in default rollback-journal
	// mode with no busy timeout — a SQLITE_BUSY storm source when parallel
	// step jobs and the scheduler hit the same DB. Enable WAL + busy_timeout
	// so concurrent readers don't block writers and writers wait instead of
	// failing immediately.
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	defer func() {
		if db != nil {
			if cerr := db.Close(); cerr != nil {
				logger.Warn("task store: closing failed handle after construction error", "error", cerr)
			}
		}
	}()
	store, err := NewStoreFromDB(db, logger)
	if err != nil {
		return nil, err
	}
	db = nil // ownership transferred to the store
	store.logger.Info("Task store initialized", "path", dbPath)
	return store, nil
}

func (s *Store) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS tasks (
		id             TEXT PRIMARY KEY,
		name           TEXT NOT NULL,
		description    TEXT,
		project_dir    TEXT,
		workspace_dir  TEXT,
		state          TEXT DEFAULT 'pending',
		git_repo       TEXT,
		memvid_zone    TEXT,
		metadata       TEXT,
		total_jobs     INTEGER DEFAULT 0,
		completed_jobs INTEGER DEFAULT 0,
		failed_jobs    INTEGER DEFAULT 0,
		created_at     TEXT NOT NULL,
		started_at     TEXT,
		updated_at     TEXT NOT NULL,
		memory_refs       TEXT,
		context_query     TEXT,
		inherited_from    TEXT,
		created_memories  TEXT,
		assigned_agent    TEXT,
		token_usage       INTEGER DEFAULT 0,
		turn_id           TEXT,
		token_usage_json  TEXT NOT NULL DEFAULT ''
	);

	CREATE INDEX IF NOT EXISTS idx_tasks_state ON tasks(state);
	CREATE INDEX IF NOT EXISTS idx_tasks_updated_at ON tasks(updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_tasks_assigned_agent ON tasks(assigned_agent);

	CREATE TABLE IF NOT EXISTS session_tasks (
		session_id TEXT NOT NULL,
		task_id    TEXT NOT NULL,
		linked_at  TEXT NOT NULL,
		PRIMARY KEY (session_id, task_id),
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_session_tasks_session ON session_tasks(session_id);
	CREATE INDEX IF NOT EXISTS idx_session_tasks_task ON session_tasks(task_id);
	`

	_, err := s.db.Exec(schema)
	if err != nil {
		return err
	}

	return storeMigrations.Apply(s.db, s.logger)
}

// Create inserts a new task.
func (s *Store) Create(task *Task) error {
	metadataJSON := "{}"
	if len(task.Metadata) > 0 {
		metadataJSON = string(task.Metadata)
	}

	memoryRefsJSON := encodeStringSlice(task.MemoryRefs)
	createdMemoriesJSON := encodeStringSlice(task.CreatedMemories)

	_, err := s.db.Exec(`
		INSERT INTO tasks (id, name, description, project_dir, workspace_dir, state,
		                   git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
		                   failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
		                   inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID,
		task.Name,
		nullableString(task.Description),
		nullableString(task.ProjectDir),
		nullableString(task.WorkspaceDir),
		string(task.State),
		nullableString(task.GitRepo),
		nullableString(task.MemvidZone),
		metadataJSON,
		task.TotalJobs,
		task.CompletedJobs,
		task.FailedJobs,
		task.CreatedAt.Format(time.RFC3339),
		nullableTimeString(task.StartedAt),
		task.UpdatedAt.Format(time.RFC3339),
		nullableString(memoryRefsJSON),
		nullableString(task.ContextQuery),
		nullableString(task.InheritedFrom),
		nullableString(createdMemoriesJSON),
		nullableString(task.AssignedAgent),
		task.TokenUsage,
		nullableString(task.GoalID),
		nullableString(task.TurnID),
		task.TokenUsageJSON,
	)

	if err != nil {
		s.logger.Error("Failed to create task", "id", task.ID, "error", err)
		return fmt.Errorf("failed to create task: %w", err)
	}

	s.logger.Debug("Task created", "id", task.ID, "name", task.Name)
	return nil
}

// GetByID retrieves a task by ID.
func (s *Store) GetByID(id string) (*Task, error) {
	row := s.db.QueryRow(`
		SELECT id, name, description, project_dir, workspace_dir, state,
		       git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
		       failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
		       inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json
		FROM tasks WHERE id = ?`, id)

	task, err := s.scanTask(row)
	if err != nil {
		return nil, err
	}

	// Load linked sessions
	sessions, err := s.GetLinkedSessions(id)
	if err == nil {
		task.LinkedSessions = sessions
	}

	return task, nil
}

// SetPlanCounters atomically writes total/completed/failed job counters.
// It is the counter-write half of a split write: plan-generation sites set
// these counters to planned-step totals and must NOT round-trip a stale
// full-row snapshot through Update (H12: an interleaved atomic increment
// between the Get and the Update was erased by the snapshot write-back).
func (s *Store) SetPlanCounters(taskID string, total, completed, failed int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`UPDATE tasks SET total_jobs = ?, completed_jobs = ?, failed_jobs = ?, updated_at = ? WHERE id = ?`,
		total, completed, failed, now, taskID,
	)
	if err != nil {
		return fmt.Errorf("failed to set plan counters for %s: %w", taskID, err)
	}
	return nil
}

// Update updates an existing task.
func (s *Store) Update(task *Task) error {
	metadataJSON := "{}"
	if len(task.Metadata) > 0 {
		metadataJSON = string(task.Metadata)
	}

	memoryRefsJSON := encodeStringSlice(task.MemoryRefs)
	createdMemoriesJSON := encodeStringSlice(task.CreatedMemories)

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE tasks
		SET name = ?, description = ?, project_dir = ?, workspace_dir = ?, state = ?,
		    git_repo = ?, memvid_zone = ?, metadata = ?, total_jobs = ?,
		    completed_jobs = ?, failed_jobs = ?, updated_at = ?, started_at = COALESCE(?, started_at),
		    memory_refs = ?, context_query = ?, inherited_from = ?,
		    created_memories = ?, assigned_agent = ?, token_usage = ?, goal_id = ?,
		    turn_id = COALESCE(NULLIF(?, ''), turn_id), token_usage_json = ?
		WHERE id = ?`,
		task.Name,
		nullableString(task.Description),
		nullableString(task.ProjectDir),
		nullableString(task.WorkspaceDir),
		string(task.State),
		nullableString(task.GitRepo),
		nullableString(task.MemvidZone),
		metadataJSON,
		task.TotalJobs,
		task.CompletedJobs,
		task.FailedJobs,
		now,
		nullableTimeString(task.StartedAt),
		nullableString(memoryRefsJSON),
		nullableString(task.ContextQuery),
		nullableString(task.InheritedFrom),
		nullableString(createdMemoriesJSON),
		nullableString(task.AssignedAgent),
		task.TokenUsage,
		nullableString(task.GoalID),
		nullableString(task.TurnID),
		task.TokenUsageJSON,
		task.ID,
	)

	if err != nil {
		s.logger.Error("Failed to update task", "id", task.ID, "error", err)
		return fmt.Errorf("failed to update task: %w", err)
	}

	return nil
}

// UpdateWithoutCounters persists task columns EXCEPT total/completed/failed
// job counters, which are left untouched in the row. Use it instead of
// Update whenever the in-memory snapshot may carry stale counter values
// (H12: a full-row Update overwrites concurrent atomic increments —
// IncrementTotalJobs/IncrementCompletedJobs/IncrementFailedJobs — with the
// snapshot's numbers).
func (s *Store) UpdateWithoutCounters(task *Task) error {
	metadataJSON := "{}"
	if len(task.Metadata) > 0 {
		metadataJSON = string(task.Metadata)
	}

	memoryRefsJSON := encodeStringSlice(task.MemoryRefs)
	createdMemoriesJSON := encodeStringSlice(task.CreatedMemories)

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE tasks
		SET name = ?, description = ?, project_dir = ?, workspace_dir = ?, state = ?,
		    git_repo = ?, memvid_zone = ?, metadata = ?, updated_at = ?, started_at = COALESCE(?, started_at),
		    memory_refs = ?, context_query = ?, inherited_from = ?,
		    created_memories = ?, assigned_agent = ?, token_usage = ?, goal_id = ?,
		    turn_id = COALESCE(NULLIF(?, ''), turn_id), token_usage_json = ?
		WHERE id = ?`,
		task.Name,
		nullableString(task.Description),
		nullableString(task.ProjectDir),
		nullableString(task.WorkspaceDir),
		string(task.State),
		nullableString(task.GitRepo),
		nullableString(task.MemvidZone),
		metadataJSON,
		now,
		nullableTimeString(task.StartedAt),
		nullableString(memoryRefsJSON),
		nullableString(task.ContextQuery),
		nullableString(task.InheritedFrom),
		nullableString(createdMemoriesJSON),
		nullableString(task.AssignedAgent),
		task.TokenUsage,
		nullableString(task.GoalID),
		nullableString(task.TurnID),
		task.TokenUsageJSON,
		task.ID,
	)

	if err != nil {
		s.logger.Error("Failed to update task (without counters)", "id", task.ID, "error", err)
		return fmt.Errorf("failed to update task without counters: %w", err)
	}

	return nil
}

// IncrementCompletedJobs atomically increments completed_jobs for the given
// task and returns the updated value. This avoids the read-modify-write
// race that occurs when multiple parallel steps complete concurrently.
func (s *Store) IncrementCompletedJobs(taskID string) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`UPDATE tasks SET completed_jobs = completed_jobs + 1, updated_at = ? WHERE id = ?`,
		now, taskID,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to increment completed_jobs: %w", err)
	}
	var count int
	err = s.db.QueryRow(`SELECT completed_jobs FROM tasks WHERE id = ?`, taskID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to read completed_jobs: %w", err)
	}
	return count, nil
}

// IncrementTotalJobs atomically increments total_jobs for the given task
// (used when a revision step is created). A-08 pattern: avoids the
// read-modify-write race where a concurrent step completion's Update(t)
// writes back a stale snapshot and erases the increment.
func (s *Store) IncrementTotalJobs(taskID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`UPDATE tasks SET total_jobs = total_jobs + 1, updated_at = ? WHERE id = ?`,
		now, taskID,
	)
	if err != nil {
		return fmt.Errorf("failed to increment total_jobs: %w", err)
	}
	return nil
}

// IncrementFailedJobs atomically increments failed_jobs for the given task,
// matching the IncrementCompletedJobs pattern.
func (s *Store) IncrementFailedJobs(taskID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`UPDATE tasks SET failed_jobs = failed_jobs + 1, updated_at = ? WHERE id = ?`,
		now, taskID,
	)
	if err != nil {
		return fmt.Errorf("failed to increment failed_jobs: %w", err)
	}
	return nil
}

// RecountJobs recomputes total/completed/failed job counters from the task's
// actual step rows. Called on task finalization so counters always reflect
// reality regardless of races during execution (2026-09-07: task finalized
// "2/1 completed, 200%" after revision churn moved counters off truth).
//
// M4: the recount is a SINGLE UPDATE whose SET values are scalar subqueries
// over task_steps. The previous shape (SELECT the counts, then UPDATE with
// the read-back values as two autocommit statements) had a window in which a
// concurrent SetState(failed)+IncrementFailedJobs could be overwritten by the
// stale counts (double-count) — or the increment lost entirely. The
// subquery form computes and writes atomically; the follow-up SELECT only
// reads back the persisted values for the return signature (all in-tree
// callers discard them).
func (s *Store) RecountJobs(taskID string) (total, completed, failed int, err error) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.Exec(`
		UPDATE tasks SET
			total_jobs     = (SELECT COUNT(*) FROM task_steps WHERE task_id = tasks.id),
			completed_jobs = (SELECT COALESCE(SUM(CASE WHEN state IN ('completed','approved') THEN 1 ELSE 0 END), 0) FROM task_steps WHERE task_id = tasks.id),
			failed_jobs    = (SELECT COALESCE(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0) FROM task_steps WHERE task_id = tasks.id),
			updated_at     = ?
		WHERE id = ?`,
		now, taskID,
	)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to recount jobs for %s: %w", taskID, err)
	}
	err = s.db.QueryRow(
		`SELECT total_jobs, completed_jobs, failed_jobs FROM tasks WHERE id = ?`, taskID,
	).Scan(&total, &completed, &failed)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to read recounted jobs for %s: %w", taskID, err)
	}
	return total, completed, failed, nil
}

// AddTokenUsage atomically adds delta to token_usage for the given task.
func (s *Store) AddTokenUsage(taskID string, delta int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return addTaskTokenUsageExec(context.Background(), s.db, taskID, int64(delta), now)
}

// Delete removes a task by ID.
func (s *Store) Delete(id string) error {
	result, err := s.db.Exec("DELETE FROM tasks WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete task: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("task not found: %s", id)
	}

	s.logger.Info("Task deleted", "id", id)
	return nil
}

// List returns all tasks, optionally filtered by state.
func (s *Store) List(state *TaskState, limit int) ([]*Task, error) {
	var rows *sql.Rows
	var err error

	if state != nil {
		rows, err = s.db.Query(`
			SELECT id, name, description, project_dir, workspace_dir, state,
			       git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
			       failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
			       inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json
			       		       FROM tasks
			       WHERE state = ?
			ORDER BY updated_at DESC
			LIMIT ?`, string(*state), limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id, name, description, project_dir, workspace_dir, state,
			       git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
			       failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
			       inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json
			       		       FROM tasks
			       ORDER BY updated_at DESC
			LIMIT ?`, limit)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list tasks: %w", err)
	}
	defer rows.Close()

	var tasks []*Task
	for rows.Next() {
		task, err := s.scanTaskRows(rows)
		if err != nil {
			s.logger.Error("Failed to scan task", "error", err)
			continue
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate tasks: %w", err)
	}

	// Hydrate linked sessions (scopes-2 audit follow-up, 2026-09-18):
	// GetByID loads them; List skipped the join, so task.list_extended
	// reported linked_sessions: null and session-keyed consumers (the
	// bench plan-seal driver, autonomous clients) could not match tasks.
	for _, t := range tasks {
		sessions, err := s.GetLinkedSessions(t.ID)
		if err == nil {
			t.LinkedSessions = sessions
		}
	}

	return tasks, nil
}

// ListActive returns all active (non-terminal) tasks.
func (s *Store) ListActive() ([]*Task, error) {
	rows, err := s.db.Query(`
		SELECT id, name, description, project_dir, workspace_dir, state,
		       git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
		       failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
		       inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json
		       FROM tasks
		       WHERE state IN ('pending', 'planning', 'executing', 'testing')
		ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("failed to list active tasks: %w", err)
	}
	defer rows.Close()

	var tasks []*Task
	for rows.Next() {
		task, err := s.scanTaskRows(rows)
		if err != nil {
			s.logger.Error("Failed to scan active task row", "error", err)
			continue
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate active tasks: %w", err)
	}

	return tasks, nil
}

// LinkSession links a session to a task.
func (s *Store) LinkSession(taskID, sessionID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT OR IGNORE INTO session_tasks (session_id, task_id, linked_at)
		VALUES (?, ?, ?)`,
		sessionID, taskID, now)

	if err != nil {
		return fmt.Errorf("failed to link session: %w", err)
	}

	s.logger.Debug("Session linked to task", "session", sessionID, "task", taskID)
	return nil
}

// UnlinkSession removes a session-task link.
func (s *Store) UnlinkSession(taskID, sessionID string) error {
	_, err := s.db.Exec(`
		DELETE FROM session_tasks WHERE session_id = ? AND task_id = ?`,
		sessionID, taskID)

	if err != nil {
		return fmt.Errorf("failed to unlink session: %w", err)
	}

	s.logger.Debug("Session unlinked from task", "session", sessionID, "task", taskID)
	return nil
}

// GetLinkedSessions returns all sessions linked to a task.
func (s *Store) GetLinkedSessions(taskID string) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT session_id FROM session_tasks WHERE task_id = ?`, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to get linked sessions: %w", err)
	}
	defer rows.Close()

	var sessions []string
	for rows.Next() {
		var sessionID string
		if err := rows.Scan(&sessionID); err != nil {
			continue
		}
		sessions = append(sessions, sessionID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to get linked sessions: %w", err)
	}

	return sessions, nil
}

// GetTasksForSession returns all tasks linked to a session.
func (s *Store) GetTasksForSession(sessionID string) ([]*Task, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.name, t.description, t.project_dir, t.workspace_dir, t.state,
		       t.git_repo, t.memvid_zone, t.metadata, t.total_jobs, t.completed_jobs,
		       t.failed_jobs, t.created_at, t.started_at, t.updated_at, t.memory_refs, t.context_query,
		       t.inherited_from, t.created_memories, t.assigned_agent, t.token_usage, t.goal_id, t.turn_id, t.token_usage_json
		FROM tasks t
		JOIN session_tasks st ON t.id = st.task_id
		WHERE st.session_id = ?
		ORDER BY t.updated_at DESC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tasks for session: %w", err)
	}
	defer rows.Close()

	var tasks []*Task
	for rows.Next() {
		task, err := s.scanTaskRows(rows)
		if err != nil {
			continue
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate tasks for session: %w", err)
	}

	return tasks, nil
}

// StepStore returns the underlying step store.
func (s *Store) StepStore() *StepStore {
	return s.stepStore
}

// DB returns the underlying database connection.
func (s *Store) DB() *sql.DB {
	return s.db
}

// Close closes the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) scanTask(row *sql.Row) (*Task, error) {
	var (
		id, name, state          string
		description, projectDir  sql.NullString
		workspaceDir, gitRepo    sql.NullString
		memvidZone, metadata     sql.NullString
		totalJobs, completedJobs int
		failedJobs, tokenUsage   int
		createdAt, updatedAt     string
		startedAt                sql.NullString
		memoryRefs, contextQuery sql.NullString
		inheritedFrom            sql.NullString
		createdMemories          sql.NullString
		assignedAgent, goalID    sql.NullString
		turnID                   sql.NullString
		tokenUsageJSON           sql.NullString
	)

	err := row.Scan(&id, &name, &description, &projectDir, &workspaceDir, &state,
		&gitRepo, &memvidZone, &metadata, &totalJobs, &completedJobs,
		&failedJobs, &createdAt, &startedAt, &updatedAt, &memoryRefs, &contextQuery,
		&inheritedFrom, &createdMemories, &assignedAgent, &tokenUsage, &goalID, &turnID, &tokenUsageJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}

	return s.buildTask(id, name, state, description, projectDir, workspaceDir,
		gitRepo, memvidZone, metadata, totalJobs, completedJobs, failedJobs, tokenUsage,
		createdAt, startedAt, updatedAt, memoryRefs, contextQuery, inheritedFrom,
		createdMemories, assignedAgent, goalID, turnID, tokenUsageJSON)
}

func (s *Store) scanTaskRows(rows *sql.Rows) (*Task, error) {
	var (
		id, name, state          string
		description, projectDir  sql.NullString
		workspaceDir, gitRepo    sql.NullString
		memvidZone, metadata     sql.NullString
		totalJobs, completedJobs int
		failedJobs, tokenUsage   int
		createdAt, updatedAt     string
		startedAt                sql.NullString
		memoryRefs, contextQuery sql.NullString
		inheritedFrom            sql.NullString
		createdMemories          sql.NullString
		assignedAgent, goalID    sql.NullString
		turnID                   sql.NullString
		tokenUsageJSON           sql.NullString
	)

	err := rows.Scan(&id, &name, &description, &projectDir, &workspaceDir, &state,
		&gitRepo, &memvidZone, &metadata, &totalJobs, &completedJobs,
		&failedJobs, &createdAt, &startedAt, &updatedAt, &memoryRefs, &contextQuery,
		&inheritedFrom, &createdMemories, &assignedAgent, &tokenUsage, &goalID, &turnID, &tokenUsageJSON)
	if err != nil {
		return nil, err
	}

	return s.buildTask(id, name, state, description, projectDir, workspaceDir,
		gitRepo, memvidZone, metadata, totalJobs, completedJobs, failedJobs, tokenUsage,
		createdAt, startedAt, updatedAt, memoryRefs, contextQuery, inheritedFrom,
		createdMemories, assignedAgent, goalID, turnID, tokenUsageJSON)
}

func (s *Store) buildTask(id, name, state string,
	description, projectDir, workspaceDir, gitRepo, memvidZone, metadata sql.NullString,
	totalJobs, completedJobs, failedJobs, tokenUsage int,
	createdAt string, startedAt sql.NullString, updatedAt string,
	memoryRefs, contextQuery, inheritedFrom, createdMemories, assignedAgent, goalID, turnID, tokenUsageJSON sql.NullString) (*Task, error) {

	task := &Task{
		ID:            id,
		Name:          name,
		State:         TaskState(state),
		TotalJobs:     totalJobs,
		CompletedJobs: completedJobs,
		FailedJobs:    failedJobs,
		TokenUsage:    tokenUsage,
		// HI-1 D3: a store-loaded task carries its step-store handle so the
		// strict completion gate can grade AllStepsHaveTerminalEvidence.
		// In-memory only (unexported, never serialized, never a column).
		stepSource: s.stepStore,
	}

	if description.Valid {
		task.Description = description.String
	}
	if projectDir.Valid {
		task.ProjectDir = projectDir.String
	}
	if workspaceDir.Valid {
		task.WorkspaceDir = workspaceDir.String
	}
	if gitRepo.Valid {
		task.GitRepo = gitRepo.String
	}
	if memvidZone.Valid {
		task.MemvidZone = memvidZone.String
	}
	if metadata.Valid {
		task.Metadata = json.RawMessage(metadata.String)
	}
	if memoryRefs.Valid {
		task.MemoryRefs = decodeStringSlice(memoryRefs.String)
	}
	if contextQuery.Valid {
		task.ContextQuery = contextQuery.String
	}
	if inheritedFrom.Valid {
		task.InheritedFrom = inheritedFrom.String
	}
	if createdMemories.Valid {
		task.CreatedMemories = decodeStringSlice(createdMemories.String)
	}
	if assignedAgent.Valid {
		task.AssignedAgent = assignedAgent.String
	}
	if goalID.Valid {
		task.GoalID = goalID.String
	}
	if turnID.Valid {
		task.TurnID = turnID.String
	}
	if tokenUsageJSON.Valid {
		task.TokenUsageJSON = tokenUsageJSON.String
	}

	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		task.CreatedAt = t
	}
	if startedAt.Valid {
		if t, err := time.Parse(time.RFC3339, startedAt.String); err == nil {
			task.StartedAt = t
		}
	}
	if t, err := time.Parse(time.RFC3339, updatedAt); err == nil {
		task.UpdatedAt = t
	}

	return task, nil
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// nullableTimeString formats a time for a nullable column; the zero time
// stores NULL (legacy rows and not-yet-started tasks).
func nullableTimeString(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.RFC3339)
}

// encodeStringSlice encodes a string slice as JSON.
func encodeStringSlice(slice []string) string {
	if len(slice) == 0 {
		return ""
	}
	data, _ := json.Marshal(slice)
	return string(data)
}

// decodeStringSlice decodes a JSON string slice.
func decodeStringSlice(s string) []string {
	if s == "" {
		return nil
	}
	var slice []string
	if err := json.Unmarshal([]byte(s), &slice); err != nil {
		return nil
	}
	return slice
}

// RecoverStaleTasks finds tasks in non-terminal states (pending, planning,
// executing, testing) and marks them failed with reason "daemon_shutdown".
// It also marks any non-terminal steps belonging to those tasks as failed.
// All updates run inside a single transaction so a crash cannot leave the
// database in an inconsistent state (tasks failed but steps non-terminal).
// Returns the number of tasks that were recovered.
//
// A task the turn journal will resume is not force-failed. journal is the
// boot journal (nil when the flag is off or the store failed to open — then
// nothing will be reclaimed, and every non-terminal row is abandoned).
// jobs is the queue rehydrate requeues through (nil skips reclaim). An open
// run is spared only when that queue's first project_task job is still
// pending, claimed, processing, or failed — the same states the rehydrate
// requeue closure puts back to pending. A closed run, a missing job, or a
// job already completed/dead stays in the sweep.
func (s *Store) RecoverStaleTasks(journal turnjournal.JournalStore, jobs queue.Queue) (int, error) {
	return s.recoverStaleTasks(journal, jobs, nil)
}

// RecoverStaleTasksAmong is RecoverStaleTasks restricted to the ids that
// were non-terminal when the caller snapshotted them (StaleCandidateIDs).
// The daemon snapshots BEFORE the RPC transport starts accepting requests
// and sweeps later in boot: the sweep therefore cannot touch a task that
// this boot's first RPC created or advanced (observed: a fixture task
// created at boot+0.2s was force-failed as "from previous run", so the
// TUI's interrupted-work marker never rendered). A nil/empty candidates
// slice means the unrestricted recovery contract.
func (s *Store) RecoverStaleTasksAmong(journal turnjournal.JournalStore, jobs queue.Queue, candidates []string) (int, error) {
	if candidates == nil {
		return s.recoverStaleTasks(journal, jobs, nil)
	}
	return s.recoverStaleTasks(journal, jobs, candidates)
}

// StaleCandidateIDs returns the ids of tasks in non-terminal states right
// now. Snapshot it at the start of boot before any listener accepts RPC.
func (s *Store) StaleCandidateIDs() ([]string, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT id FROM tasks
		WHERE state IN ('pending', 'planning', 'executing', 'testing')`)
	if err != nil {
		return nil, fmt.Errorf("query stale task candidates: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan stale task candidate: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) recoverStaleTasks(journal turnjournal.JournalStore, jobs queue.Queue, candidates []string) (int, error) {
	ctx := context.Background()

	spare, err := s.journalReclaimableTasks(ctx, journal, jobs)
	if err != nil {
		// Without the open-run list a journaled in-flight step cannot be
		// told from an abandoned row. Do not force-fail either.
		return 0, fmt.Errorf("failed to list journal-reclaimable tasks: %w", err)
	}

	// Collect IDs of stale tasks in non-terminal states (restricted to the
	// caller's pre-boot snapshot when one is given).
	var candidateSet map[string]struct{}
	if candidates != nil {
		candidateSet = make(map[string]struct{}, len(candidates))
		for _, id := range candidates {
			candidateSet[id] = struct{}{}
		}
	}
	query := `
		SELECT id FROM tasks
		WHERE state IN ('pending', 'planning', 'executing', 'testing')`
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("failed to query stale tasks: %w", err)
	}
	defer rows.Close()

	var taskIDs []string
	spared := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			s.logger.Error("Failed to scan stale task ID", "error", err)
			continue
		}
		if candidateSet != nil {
			if _, ok := candidateSet[id]; !ok {
				continue
			}
		}
		if _, ok := spare[id]; ok {
			spared++
			continue
		}
		taskIDs = append(taskIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("failed to iterate stale tasks: %w", err)
	}

	if len(taskIDs) == 0 && spared == 0 {
		return 0, nil
	}

	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction for stale recovery: %w", err)
	}
	// Safe to call after Commit; a no-op on a committed transaction.
	defer func() { _ = tx.Rollback() }() // rollback error is irrelevant after Commit/return

	// Orphan sweep: catch steps left non-terminal by prior incomplete recoveries.
	if _, err := tx.ExecContext(ctx, `
		UPDATE task_steps
		SET state = 'failed', result = 'daemon_shutdown', updated_at = ?
		WHERE state IN ('pending', 'ready', 'running')
		  AND task_id IN (SELECT id FROM tasks WHERE state = 'failed')`,
		now); err != nil {
		s.logger.Error("Failed to sweep orphaned stale steps", "error", err)
	}

	// Mark abandoned stale tasks as failed. The update targets exactly the
	// collected taskIDs (already spare-filtered and candidate-restricted),
	// in chunks, so a row outside this sweep can never be touched.
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		chunk := taskIDs[start:end]
		args := make([]any, 0, 1+len(chunk))
		args = append(args, now)
		for _, id := range chunk {
			args = append(args, id)
		}
		// #nosec G202 -- placeholders only; ids ride args.
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET state = 'failed', updated_at = ?
			WHERE state IN ('pending', 'planning', 'executing', 'testing')
			  AND id IN (`+placeholders(len(chunk))+`)`,
			args...); err != nil {
			return 0, fmt.Errorf("failed to mark stale tasks as failed: %w", err)
		}
	}

	// Mark non-terminal steps belonging to abandoned stale tasks as failed.
	for _, taskID := range taskIDs {
		if _, err := tx.ExecContext(ctx, `
			UPDATE task_steps
			SET state = 'failed', result = 'daemon_shutdown', updated_at = ?
			WHERE task_id = ? AND state NOT IN ('completed', 'approved', 'failed', 'skipped', 'rejected', 'needs_info')`,
			now, taskID); err != nil {
			s.logger.Error("Failed to mark stale steps as failed", "task_id", taskID, "error", err)
			// Continue processing remaining tasks.
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit stale recovery: %w", err)
	}

	if spared > 0 {
		s.logger.Info("left journaled in-flight tasks for turn-journal reclaim", "spared", spared)
	}
	if len(taskIDs) > 0 {
		s.logger.Info("Recovered stale tasks", "count", len(taskIDs))
	}
	return len(taskIDs), nil
}

// journalReclaimableTasks is the set of task IDs the boot rehydrate will
// resume, UNION the set of tasks whose queue job is still non-terminal
// (issue #309). The queue-state half runs whenever a queue is wired,
// regardless of the journal flag: ResetStaleClaimsAtStartup re-pends
// crash-orphaned claims and the worker pool re-runs those jobs on EVERY
// boot, so a task row force-failed here while its job is claimable would
// be resurrected by that job's own completion — the race issue #309
// names. The spare decision therefore keys on the job state the boot
// will actually act on, not on whether the journal happens to be on.
// An OpenRuns failure is returned: the caller must not force-fail a step
// it cannot classify. A per-turn job lookup failure spares that turn
// (the safe direction) and the sweep continues. A nil queue skips the
// sweep's job-state half (nothing can be re-run, so every row is
// honestly abandoned).
func (s *Store) journalReclaimableTasks(ctx context.Context, journal turnjournal.JournalStore, jobs queue.Queue) (map[string]struct{}, error) {
	if jobs == nil {
		return nil, nil //nolint:nilnil // documented no-requeue posture: nil set = the sweep keeps every abandoned row
	}

	spare := make(map[string]struct{})

	// Issue #309: every task with a non-terminal project_task job is
	// spared, journal or not — the claim reset can re-pend that job and
	// the worker pool can complete it, and a completion must never
	// overwrite this sweep's verdict on the task. With the journal off
	// this is the entire spare list; with the journal on the runs loop
	// below adds the same turns (idempotent set semantics).
	pendingRows, err := s.rowsWithResumableProjectTask(ctx, jobs)
	if err != nil {
		return nil, err
	}
	for id := range pendingRows {
		spare[id] = struct{}{}
	}

	if journal == nil {
		return spare, nil
	}
	runs, err := journal.OpenRuns(ctx)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if run.TurnID == "" {
			continue
		}
		listed, lerr := jobs.ListByTaskID(ctx, run.TurnID)
		if lerr != nil {
			s.logger.Warn("turn journal reclaim: job lookup failed; sparing task",
				"task_id", run.TurnID, "error", lerr)
			spare[run.TurnID] = struct{}{}
			continue
		}
		if projectTaskResumable(listed) {
			spare[run.TurnID] = struct{}{}
		}
	}
	return spare, nil
}

// rowsWithResumableProjectTask lists the task IDs that currently own at
// least one non-terminal project_task job (pending/claimed/processing/
// failed — the same states projectTaskResumable answers on). Issue #309:
// these tasks are spared from the boot force-fail sweep because their job
// can still be claimed and completed by this boot, which would overwrite
// the sweep's verdict. The query is bounded by the queue's own index; a
// lookup failure is returned (the caller must not force-fail rows it
// cannot classify).
func (s *Store) rowsWithResumableProjectTask(ctx context.Context, jobs queue.Queue) (map[string]struct{}, error) {
	// The queue owns the job table; this store reads through the Queue
	// surface (ListByState) so no second DB handle to the jobs database
	// is opened. pending + claimed + processing + failed are the exact
	// states projectTaskResumable treats as resumable.
	resumable := make(map[string]struct{})
	for _, state := range []queue.JobState{queue.StatePending, queue.StateClaimed, queue.StateProcessing, queue.StateFailed} {
		listed, err := jobs.ListByState(ctx, state, jobSweepScanLimit)
		if err != nil {
			return nil, fmt.Errorf("failed to list %s jobs for the boot spare sweep: %w", state, err)
		}
		for _, j := range listed {
			if j == nil || j.Type != queue.JobTypeProjectTask || j.TaskID == "" {
				continue
			}
			resumable[j.TaskID] = struct{}{}
		}
	}
	return resumable, nil
}

// jobSweepScanLimit bounds the per-state scan in rowsWithResumableProjectTask.
// A queue with more pending project_task jobs than this is a pathological
// backlog; the boot sweep's own SELECT already caps nothing (it walks the
// whole tasks table), so this bound is generous by design.
const jobSweepScanLimit = 10000

// projectTaskResumable reports whether the rehydrate requeue closure will
// put this turn's job back to pending. Issue #257: it scans ALL
// project_task jobs and answers on the FIRST NON-TERMINAL one, matching
// rehydrateTurnJournal's post-#257 selection — an open turn can carry a
// completed first job (its round finished before the crash) while a later
// round is the resumable one, so "first job completed" is not a settle
// verdict anymore. Only when EVERY project_task job is terminal (or none
// exists) is the turn not a resume; the caller then closes the run for
// retention. pending/claimed/processing are reset by the claim sweep;
// failed is retried by the queue's own Retry. completed/dead are not a
// resume.
func projectTaskResumable(jobs []*queue.Job) bool {
	for _, j := range jobs {
		if j == nil || j.Type != queue.JobTypeProjectTask {
			continue
		}
		switch j.State {
		case queue.StatePending, queue.StateClaimed, queue.StateProcessing, queue.StateFailed:
			return true
		}
	}
	return false
}

// sqlNotIn builds an " AND col NOT IN (?,?,?)" clause. An empty id list
// returns an empty clause so the caller SQL stays byte-identical to the
// no-journal sweep.
// placeholders returns n comma-separated SQL bind placeholders.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// Ensure TaskStore implements io.Closer
var _ io.Closer = (*Store)(nil)
