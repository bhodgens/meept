package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/jmoiron/sqlx"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects
)

// ErrPlanNotFound is returned when a plan cannot be found by ID.
var ErrPlanNotFound = errors.New("plan not found")

// SQLiteStore implements PlanStore backed by SQLite.
type SQLiteStore struct {
	db     *sqlx.DB
	logger *slog.Logger
}

// NewSQLiteStore creates a new SQLite-backed plan store.
func NewSQLiteStore(dbPath string, logger *slog.Logger) (*SQLiteStore, error) {
	if logger == nil {
		logger = slog.Default()
	}

	// modernc.org/sqlite honors `_pragma=...` DSN params only (the
	// mattn-style `_journal_mode`/`_busy_timeout` keys are silently
	// ignored): enable WAL + busy_timeout so concurrent readers (e.g. the
	// evolver approval bridge) never collide with write transactions as
	// instant SQLITE_BUSY.
	//
	// foreign_keys MUST ride the DSN (bughunt 2026-11-10 B4): PRAGMA
	// foreign_keys is per-connection, and sql.DB pools connections freely,
	// so a pool-level Exec only ever enabled it on the one connection that
	// happened to run it (migrate()'s). Every other pooled conn silently
	// no-op'd ON DELETE CASCADE. The _pragma form applies per opened
	// connection, mirroring internal/session/store_sqlite.go.
	rawDB, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	db := sqlx.NewDb(rawDB, "sqlite")

	store := &SQLiteStore{
		db:     db,
		logger: logger,
	}

	if err := store.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	logger.Info("Plan store initialized", "path", dbPath)
	return store, nil
}

func (s *SQLiteStore) migrate() error {
	// FK enforcement rides the DSN (`_pragma=foreign_keys(1)` in
	// NewSQLiteStore) so EVERY pooled connection enforces it — PRAGMA
	// foreign_keys is per-connection and a pool-level Exec only armed
	// migrate()'s single conn (bughunt 2026-11-10 B4), silently no-op'ing
	// the ON DELETE CASCADE on the rest.

	schema := `
	CREATE TABLE IF NOT EXISTS plans (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		description TEXT,
		file_path TEXT NOT NULL,
		project_id TEXT,
		-- state is pinned to the PlanState enum (audit F6, leaf 06 T6) the
		-- same way queue jobs.state is: the DB refuses garbage the code
		-- would never write; migrateStateChecks carries pre-CHECK databases
		-- through a guarded table rebuild.
		state TEXT NOT NULL DEFAULT 'planning' CHECK (state IN ` + plansStateEnumSQL + `),
		task_id TEXT,
		source_session TEXT,
		approved_at TEXT,
		confirmed_at TEXT,
		approved_by TEXT,
		confirmed_by TEXT,
		revision_count INTEGER DEFAULT 0,
		synthesis_attempts INTEGER DEFAULT 0,
		synthesis_lease_until TEXT,
		prompt TEXT,
		result_topic TEXT,
		synthesis_error TEXT,
		kind TEXT,
		turn_id TEXT,
		worktree_path TEXT,
		worktree_branch TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_plans_state ON plans(state);
	CREATE INDEX IF NOT EXISTS idx_plans_project ON plans(project_id);
	CREATE INDEX IF NOT EXISTS idx_plans_updated_at ON plans(updated_at DESC);

	CREATE TABLE IF NOT EXISTS plan_phases (
		id TEXT PRIMARY KEY,
		plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		sequence INTEGER NOT NULL,
		total_steps INTEGER NOT NULL DEFAULT 0,
		completed_steps INTEGER NOT NULL DEFAULT 0,
		failed_steps INTEGER NOT NULL DEFAULT 0,
		state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ` + phasesStateEnumSQL + `)
	);
	CREATE INDEX IF NOT EXISTS idx_plan_phases_plan ON plan_phases(plan_id);

	CREATE TABLE IF NOT EXISTS plan_sessions (
		plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
		session_id TEXT NOT NULL,
		linked_at TEXT NOT NULL,
		PRIMARY KEY (plan_id, session_id)
	);
	CREATE INDEX IF NOT EXISTS idx_plan_sessions_session ON plan_sessions(session_id);

	CREATE TABLE IF NOT EXISTS plan_signoffs (
		id TEXT PRIMARY KEY,
		plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
		phase_id TEXT REFERENCES plan_phases(id),
		session_id TEXT NOT NULL,
		by TEXT NOT NULL,
		action TEXT NOT NULL,
		comment TEXT,
		created_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_plan_signoffs_plan ON plan_signoffs(plan_id);
	`
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}

	// Central registry migrations (internal/migrate; contract in
	// docs/workflows/migrations.md). Pre-registry databases already carry
	// these columns (added by the old addColumnIfMissing probes) with
	// user_version 0; the guards skip the DDL and record the version.
	if err := storeMigrations.Apply(s.db.DB, s.logger); err != nil {
		return fmt.Errorf("failed to apply schema migrations: %w", err)
	}

	// Issue #148 columns (v4): plans.prompt + plans.synthesis_error.
	// Declared via the registry alongside the ALTERs.

	// plans.state + plan_phases.state CHECK enforcement (audit F6, leaf 06
	// T6). Runs AFTER the registry migrations so the rebuild sees the live,
	// current column set (goal_id, synthesis lease columns, produces/
	// consumes/task_id). No-op on databases created with the CHECK already
	// in the base schema.
	if err := s.migrateStateChecks(); err != nil {
		return err
	}

	// Normalize legacy NULL project_id rows to ''. The store used to write
	// NULL for an empty project id, and `WHERE project_id = ?` can never
	// match NULL in SQLite — project-less (evolver sink) plans became
	// invisible to plan.list. Normalizing at open (instead of only fixing
	// the insert) repairs every existing database; see ListPlans for the
	// empty-filter-means-all semantics this enables.
	if _, err := s.db.Exec(`UPDATE plans SET project_id = '' WHERE project_id IS NULL`); err != nil {
		return fmt.Errorf("failed to normalize NULL project_id: %w", err)
	}

	return nil
}

// storeMigrations is the declared schema history for the plans database.
// Validated once at package init; Apply is called from migrate().
var storeMigrations = func() *migrate.Registry {
	r, err := migrate.NewRegistry("plan", []migrate.Migration{
		// Idempotent column migrations for plan_phases.
		{
			Version: 1,
			Name:    "plan_phases produces/consumes/task_id",
			SQL: `ALTER TABLE plan_phases ADD COLUMN produces TEXT;
ALTER TABLE plan_phases ADD COLUMN consumes TEXT;
ALTER TABLE plan_phases ADD COLUMN task_id TEXT;`,
			Guard: migrate.ColumnsMissingGuard("plan_phases", "produces", "consumes", "task_id"),
		},
		// Synthesis lease columns (bughunt 2026-10-08 runaway). See
		// PlanManager.Synthesize: a plan is claimed into StateSynthesizing
		// with a lease before any task is created, so a crash
		// mid-expansion cannot leave the plan indistinguishable from one
		// that was never expanded.
		{
			Version: 2,
			Name:    "plans synthesis lease columns",
			SQL: `ALTER TABLE plans ADD COLUMN synthesis_attempts INTEGER DEFAULT 0;
ALTER TABLE plans ADD COLUMN synthesis_lease_until TEXT;`,
			Guard: migrate.ColumnsMissingGuard("plans", "synthesis_attempts", "synthesis_lease_until"),
		},
		// Goal linkage (goal-completion leaf 02, C3): every plan traces
		// to its owning goal. Legacy rows keep NULL goal_id, which
		// scans to "".
		{
			Version: 3,
			Name:    "plans.goal_id goal linkage",
			SQL:     "ALTER TABLE plans ADD COLUMN goal_id TEXT",
			Guard: func(db *sql.DB) (bool, error) {
				needed, err := migrate.ColumnExists(db, "plans", "goal_id")
				return !needed, err
			},
		},
		// Resume-prompt persistence + per-goal synthesis outcome (issue
		// #148): plans.prompt carries the candidate goal prompt captured
		// at creation so a resumed ApproveAndExecute (PlanRef{ID} only)
		// rehydrates the EXACT prompt instead of a generic mandate;
		// plans.synthesis_error carries why an approved plan's expansion
		// failed so a per-goal failure is visible on the row without
		// failing sibling goals. Legacy rows keep NULL (scans to "").
		{
			Version: 4,
			Name:    "plans prompt + synthesis_error columns",
			SQL: `ALTER TABLE plans ADD COLUMN prompt TEXT;
ALTER TABLE plans ADD COLUMN synthesis_error TEXT;`,
			Guard: migrate.ColumnsMissingGuard("plans", "prompt", "synthesis_error"),
		},
		// Result-topic stamp (routing-funnel C1): plans.result_topic is
		// the execution-result bus topic copied onto the PlanRef when the
		// round starts. Resume and ApproveAndExecute load it back. Legacy
		// rows keep NULL, which scans to "" and means employee.result.
		// A load miss must not invent bot.result.
		{
			Version: 5,
			Name:    "plans.result_topic stamp",
			SQL:     "ALTER TABLE plans ADD COLUMN result_topic TEXT",
			Guard:   migrate.ColumnsMissingGuard("plans", "result_topic"),
		},
		// Quick-plan lane tag (issue #177 owner ruling B): plans.kind
		// stamps the minting lane ('quick_plan' for rows the dispatcher's
		// quick_plan branch parks for human approval; '' for plain
		// docs/plan-machine plans and every legacy row). The operator
		// plan.approve branches on it: a parked quick-plan brief routes to
		// EXECUTION (resumer seam), never through Synthesize's zero-phase
		// guard, which would complete the brief without running it. NULL
		// scans to "" (GetPlan/scanPlan tolerate the pre-column shape).
		{
			Version: 6,
			Name:    "plans.kind quick-plan lane tag",
			SQL:     "ALTER TABLE plans ADD COLUMN kind TEXT",
			Guard:   migrate.ColumnsMissingGuard("plans", "kind"),
		},
		// Issue #172: originating chat.submit turn id for rows minted on
		// the chat dispatch path — the deferred quick-plan approve resume
		// reads it back so the resumed task re-broadcasts its terminal
		// under the ORIGINAL turn id. NULL scans to "".
		{
			Version: 7,
			Name:    "plans.turn_id originating chat turn id",
			SQL:     "ALTER TABLE plans ADD COLUMN turn_id TEXT",
			Guard:   migrate.ColumnsMissingGuard("plans", "turn_id"),
		},
		// Plan -> worktree/branch binding (plan-worktree binding): the
		// per-phase worktree provisioner (Contract D) records the FIRST
		// isolated worktree a plan acquired plus the project branch it was
		// created from, so the GUI branches pane can name the plan's branch
		// instead of inferring it from the source session. Both columns are
		// cleared when the binding is released. NULL scans to "".
		{
			Version: 8,
			Name:    "plans worktree path + branch binding",
			SQL: `ALTER TABLE plans ADD COLUMN worktree_path TEXT;
ALTER TABLE plans ADD COLUMN worktree_branch TEXT;`,
			Guard: migrate.ColumnsMissingGuard("plans", "worktree_path", "worktree_branch"),
		},
	})
	if err != nil {
		panic(fmt.Sprintf("plan store migration registry invalid: %v", err))
	}
	return r
}()

// Close closes the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// DB returns the underlying database connection.
func (s *SQLiteStore) DB() *sql.DB {
	return s.db.DB
}

// ---------- Plan CRUD ----------

const planColumns = `id, title, description, file_path, project_id, state, task_id,
	source_session, approved_at, confirmed_at, approved_by, confirmed_by,
	revision_count, synthesis_attempts, synthesis_lease_until, goal_id,
	prompt, result_topic, synthesis_error, kind, turn_id,
	worktree_path, worktree_branch,
created_at, updated_at`

func (s *SQLiteStore) CreatePlan(ctx context.Context, p *Plan) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO plans (id, title, description, file_path, project_id, state, task_id,
		                   source_session, approved_at, confirmed_at, approved_by, confirmed_by,
		                   revision_count, created_at, updated_at, goal_id, prompt, result_topic, kind, turn_id,
		                   worktree_path, worktree_branch)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID,
		p.Title,
		nullableString(p.Description),
		p.FilePath,
		p.ProjectID,
		string(p.State),
		nullableString(p.TaskID),
		nullableString(p.SourceSession),
		nullableTime(p.ApprovedAt),
		nullableTime(p.ConfirmedAt),
		nullableString(p.ApprovedBy),
		nullableString(p.ConfirmedBy),
		p.RevisionCount,
		p.CreatedAt.Format(time.RFC3339),
		p.UpdatedAt.Format(time.RFC3339),
		nullableString(p.GoalID),
		nullableString(p.Prompt),
		nullableString(p.ResultTopic),
		nullableString(p.Kind),
		nullableString(p.TurnID),
		nullableString(p.WorktreePath),
		nullableString(p.WorktreeBranch),
	)
	if err != nil {
		s.logger.Error("Failed to create plan", "id", p.ID, "error", err)
		return fmt.Errorf("failed to create plan: %w", err)
	}
	s.logger.Debug("Plan created", "id", p.ID, "title", p.Title)
	return nil
}

func (s *SQLiteStore) GetPlan(ctx context.Context, id string) (*Plan, error) {
	row := s.db.QueryRowContext(ctx,
		"SELECT "+planColumns+" FROM plans WHERE id = ?", id)
	return s.scanPlan(row)
}

func (s *SQLiteStore) UpdatePlan(ctx context.Context, p *Plan) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET title = ?, description = ?, file_path = ?, project_id = ?, state = ?,
		    task_id = ?, source_session = ?, approved_at = ?, confirmed_at = ?,
		    approved_by = ?, confirmed_by = ?, revision_count = ?,
		    synthesis_attempts = ?, synthesis_lease_until = ?, goal_id = ?,
		    prompt = ?, result_topic = ?, synthesis_error = ?, kind = ?, turn_id = ?,
		    worktree_path = ?, worktree_branch = ?, updated_at = ?
		WHERE id = ?`,
		p.Title,
		nullableString(p.Description),
		p.FilePath,
		p.ProjectID,
		string(p.State),
		nullableString(p.TaskID),
		nullableString(p.SourceSession),
		nullableTime(p.ApprovedAt),
		nullableTime(p.ConfirmedAt),
		nullableString(p.ApprovedBy),
		nullableString(p.ConfirmedBy),
		p.RevisionCount,
		p.SynthesisAttempts,
		nullableTime(p.SynthesisLeaseUntil),
		nullableString(p.GoalID),
		nullableString(p.Prompt),
		nullableString(p.ResultTopic),
		nullableString(p.SynthesisError),
		nullableString(p.Kind),
		nullableString(p.TurnID),
		nullableString(p.WorktreePath),
		nullableString(p.WorktreeBranch),
		p.UpdatedAt.Format(time.RFC3339),
		p.ID,
	)
	if err != nil {
		s.logger.Error("Failed to update plan", "id", p.ID, "error", err)
		return fmt.Errorf("failed to update plan: %w", err)
	}
	return nil
}

// BindPlanWorktreeIfUnbound is the atomic first-acquisition bind: one UPDATE
// with the emptiness guard in the WHERE clause. Concurrent frontier dispatch
// can call this from several goroutines; exactly one statement matches the
// unbound row and the losers see zero rows (won == false) instead of
// overwriting the winner with a later phase's worktree.
func (s *SQLiteStore) BindPlanWorktreeIfUnbound(ctx context.Context, id, path, branch string, updatedAt time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET worktree_path = ?, worktree_branch = ?, updated_at = ?
		WHERE id = ? AND (worktree_path IS NULL OR worktree_path = '')`,
		path,
		nullableString(branch),
		updatedAt.UTC().Format(time.RFC3339),
		id,
	)
	if err != nil {
		return false, fmt.Errorf("bind plan worktree: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("bind plan worktree rows: %w", err)
	}
	return n == 1, nil
}

// ClearPlanWorktreeByID drops one plan's binding with a targeted two-column
// UPDATE (never a full-row rewrite from a stale snapshot).
func (s *SQLiteStore) ClearPlanWorktreeByID(ctx context.Context, id string, updatedAt time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET worktree_path = NULL, worktree_branch = NULL, updated_at = ?
		WHERE id = ? AND (worktree_path IS NOT NULL OR worktree_branch IS NOT NULL)`,
		updatedAt.UTC().Format(time.RFC3339),
		id,
	)
	if err != nil {
		return false, fmt.Errorf("clear plan worktree: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("clear plan worktree rows: %w", err)
	}
	return n == 1, nil
}

// ClearPlanWorktreeByPath drops the binding whose recorded worktree_path
// equals path (the removal path knows only the directory it just deleted).
func (s *SQLiteStore) ClearPlanWorktreeByPath(ctx context.Context, path string, updatedAt time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET worktree_path = NULL, worktree_branch = NULL, updated_at = ?
		WHERE worktree_path = ?`,
		updatedAt.UTC().Format(time.RFC3339),
		path,
	)
	if err != nil {
		return false, fmt.Errorf("clear plan worktree by path: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("clear plan worktree by path rows: %w", err)
	}
	return n >= 1, nil
}

func (s *SQLiteStore) DeletePlan(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM plans WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete plan: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return ErrPlanNotFound
	}
	s.logger.Info("Plan deleted", "id", id)
	return nil
}

// ListPlans returns plans, newest update first. An empty projectID means
// "no project filter": ALL plans are returned, including project-less ones
// (evolver sink plans are machine-originated operator-oversight items and
// are deliberately global — see docs/configuration/plans.md). A non-empty
// projectID returns only that project's plans; project-less plans never
// match a project filter.
func (s *SQLiteStore) ListPlans(ctx context.Context, projectID string, limit int) ([]*Plan, error) {
	query := `SELECT ` + planColumns + ` FROM plans`
	args := []any{}
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list plans: %w", err)
	}
	defer rows.Close()
	return s.scanPlans(rows)
}

func (s *SQLiteStore) ListPlansBySession(ctx context.Context, sessionID string) ([]*Plan, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.`+planColumns+` FROM plans p
		JOIN plan_sessions ps ON p.id = ps.plan_id
		WHERE ps.session_id = ?
		ORDER BY p.updated_at DESC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to list plans by session: %w", err)
	}
	defer rows.Close()
	return s.scanPlans(rows)
}

func (s *SQLiteStore) ListPlansByState(ctx context.Context, state PlanState, limit int) ([]*Plan, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+planColumns+` FROM plans
		WHERE state = ?
		ORDER BY updated_at DESC
		LIMIT ?`, string(state), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list plans by state: %w", err)
	}
	defer rows.Close()
	return s.scanPlans(rows)
}

func (s *SQLiteStore) SetPlanState(ctx context.Context, id string, state PlanState) error {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans SET state = ?, updated_at = ? WHERE id = ?`,
		string(state), now, id)
	if err != nil {
		return fmt.Errorf("failed to set plan state: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrPlanNotFound
	}
	return nil
}

// UpdatePlanStateConditional atomically transitions a plan from fromState to
// toState. Returns true if exactly one row was affected (transition succeeded),
// false if the plan was not in fromState.
func (s *SQLiteStore) UpdatePlanStateConditional(ctx context.Context, id string, fromState, toState PlanState) (bool, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans SET state = ?, updated_at = ? WHERE id = ? AND state = ?`,
		string(toState), now, id, string(fromState))
	if err != nil {
		return false, fmt.Errorf("failed to conditionally update plan state: %w", err)
	}
	affected, _ := res.RowsAffected()
	return affected == 1, nil
}

// UpdatePlanStateWhere atomically transitions a plan to toState when its
// current state is one of from — the multi-value form of
// UpdatePlanStateConditional and the single guarded-transition seam (C-P1).
// Returns true only when exactly one row was affected. Zero rows (the row is
// missing or already sits outside the from-set) is a lost race, NOT a DB
// failure: it returns (false, nil) and leaves the row untouched. Error is
// returned only for a database failure.
func (s *SQLiteStore) UpdatePlanStateWhere(ctx context.Context, id string, from []PlanState, to PlanState) (bool, error) {
	if len(from) == 0 {
		// An empty from-set matches nothing; IN () would be a SQL syntax
		// error, so report the lost race directly.
		return false, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	placeholders := make([]string, len(from))
	args := make([]any, 0, len(from)+3)
	args = append(args, string(to), now, id)
	for i, state := range from {
		placeholders[i] = "?"
		args = append(args, string(state))
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE plans SET state = ?, updated_at = ? WHERE id = ? AND state IN (%s)`,
		strings.Join(placeholders, ", ")), args...)
	if err != nil {
		return false, fmt.Errorf("failed to conditionally update plan state: %w", err)
	}
	affected, _ := res.RowsAffected()
	return affected == 1, nil
}

// ClaimPlanSynthesis atomically claims a plan for expansion: it moves the plan
// into StateSynthesizing and stamps a lease, but ONLY if the plan is still in a
// claimable state and is not already claimed by a live lease. Returns true if
// this caller won the claim.
//
// This is the guard that was missing (bughunt 2026-10-08). Synthesize used to
// create the parent task and only THEN record task_id, so a crash or error in
// between left the plan at draft+empty-task_id — indistinguishable from a plan
// that had never been expanded. With RequireApproval=false the auto-approver
// re-submitted such a plan forever, and each pass created a fresh parent task
// plus one child task per phase: 797 plans produced 20.7M tasks at ~14k/s.
//
// Claiming BEFORE any task is created makes "expanded but died" a visible state
// (StateSynthesizing with an expired lease) rather than an invisible one. An
// expired lease is re-claimable so one dead claim cannot strand a plan, and a
// live lease blocks a second expander so the same plan cannot be expanded twice
// concurrently.
func (s *SQLiteStore) ClaimPlanSynthesis(ctx context.Context, id string, lease time.Duration) (bool, error) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	leaseUntil := now.Add(lease).Format(time.RFC3339)
	// The expiry comparison is INCLUSIVE of the same second. RFC3339 stores whole
	// seconds, so a lease stamped in the same second as the comparison truncates
	// onto the same value and a strict "<=" would (correctly for a live lease,
	// wrongly for an expired one) refuse to reclaim. Adding a second to the
	// comparison instant makes the boundary deterministic: a lease is live until
	// its stamped second has fully passed. The asymmetry is deliberate — an
	// over-eager reclaim is harmless because the claim is a compare-and-set and
	// only one caller can win the row — whereas a stale "still live" verdict
	// would strand a crashed plan forever, which is the bug this fixes.
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET state = ?, synthesis_lease_until = ?, updated_at = ?
		WHERE id = ?
		  AND task_id IS NULL
		  AND state IN (?, ?, ?)
		  AND (synthesis_lease_until IS NULL OR synthesis_lease_until = ''
		       OR synthesis_lease_until <= ?)`,
		string(StateSynthesizing), leaseUntil, nowStr, id,
		string(StateDraft),        // never expanded
		string(StateApproved),     // approved but not yet expanded
		string(StateSynthesizing), // a previous expander DIED; reclaim if expired
		now.Add(time.Second).Format(time.RFC3339))
	if err != nil {
		return false, fmt.Errorf("failed to claim plan for synthesis: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claim plan rows affected: %w", err)
	}
	return affected == 1, nil
}

// ReleasePlanSynthesis returns a claimed plan to StateDraft on a FAILED
// expansion and increments its attempt counter, so the caller can bound retries.
// A successful expansion does not call this — it moves the plan to
// StateExecuting with its task_id via UpdatePlan.
//
// An already-approved claim must not land on draft: that undoes the approval
// and hides the row from runSynthesisReclaimPass. Callers that know the
// pre-claim state was approved use ReleasePlanSynthesisTo.
func (s *SQLiteStore) ReleasePlanSynthesis(ctx context.Context, id string) error {
	return s.ReleasePlanSynthesisTo(ctx, id, StateDraft)
}

// ReleasePlanSynthesisTo is ReleasePlanSynthesis with an explicit restore
// state. restore must be StateDraft or StateApproved — the two non-terminal
// synthesizing exits that are not "expansion succeeded" (executing) or
// "attempts exhausted" (failed, via ParkPlanSynthesis).
func (s *SQLiteStore) ReleasePlanSynthesisTo(ctx context.Context, id string, restore PlanState) error {
	if restore != StateDraft && restore != StateApproved {
		return fmt.Errorf("release plan synthesis: restore state %q is not draft or approved", restore)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET state = ?, synthesis_lease_until = NULL,
		    synthesis_attempts = synthesis_attempts + 1, updated_at = ?
		WHERE id = ? AND state = ?`,
		string(restore), now, id, string(StateSynthesizing))
	if err != nil {
		return fmt.Errorf("failed to release plan synthesis claim: %w", err)
	}
	return nil
}

// ParkPlanSynthesis moves an over-retry plan out of the synthesis path so the
// pump cannot spin on it. StateFailed is terminal, which stops both the
// auto-approver (which only acts on draft) and any further Synthesize attempt.
func (s *SQLiteStore) ParkPlanSynthesis(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	// The counter is incremented here too, not only on release: parking is what
	// stops the retries, so the row that records WHY it stopped must carry the
	// attempt count (bughunt 2026-10-08). Without this the parked row reported 0
	// attempts and the bound looked like it had never fired.
	_, err := s.db.ExecContext(ctx, `
		UPDATE plans SET state = ?, synthesis_lease_until = NULL,
		       synthesis_attempts = synthesis_attempts + 1, updated_at = ?
		WHERE id = ? AND state = ?`,
		string(StateFailed), now, id, string(StateSynthesizing))
	if err != nil {
		return fmt.Errorf("failed to park plan synthesis: %w", err)
	}
	return nil
}

// ReclaimExpiredSynthesis is the recovery half of ClaimPlanSynthesis: it
// returns a plan abandoned mid-expansion (state synthesizing, no task_id,
// lease gone) to StateApproved so the normal approval -> synthesis path can
// re-drive it.
//
// Without this, StateSynthesizing is a TERMINAL SINK rather than a lease
// state. ClaimPlanSynthesis accepts a synthesizing row whose lease expired, but
// Synthesize is only ever CALLED from ApprovePlan — which is reached only from
// SubmitPlan (draft only) or the approve RPC (pending_approval only). So a
// crash (or a cancelled ctx) between the claim and the UpdatePlan that records
// task_id left the plan claimed forever: the 5-minute lease made the row
// re-claimable, but nothing ever claimed it (bughunt 2026-10-13, M10).
//
// The lease predicate is part of the UPDATE, not a read-then-write: a
// concurrent expander that re-claimed the row (stamping a fresh lease) between
// the recovery's list and this call must never be stomped — the compare-and-set
// loses, which is the safe verdict. Only expired leases are reclaimed.
func (s *SQLiteStore) ReclaimExpiredSynthesis(ctx context.Context, id string) (bool, error) {
	now := time.Now().UTC()
	// Same inclusive boundary as ClaimPlanSynthesis: a lease is live until its
	// stamped second has fully passed (RFC3339 stores whole seconds).
	res, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET state = ?, synthesis_lease_until = NULL, updated_at = ?
		WHERE id = ?
		  AND state = ?
		  AND task_id IS NULL
		  AND (synthesis_lease_until IS NULL OR synthesis_lease_until = ''
		       OR synthesis_lease_until <= ?)`,
		string(StateApproved), now.Format(time.RFC3339), id,
		string(StateSynthesizing), now.Add(time.Second).Format(time.RFC3339))
	if err != nil {
		return false, fmt.Errorf("failed to reclaim expired plan synthesis: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("reclaim plan rows affected: %w", err)
	}
	return affected == 1, nil
}

// Compile-time guard: the SQLite store provides the optional synthesis-recovery
// capability the manager's startup recovery type-asserts.
var _ SynthesisReclaimer = (*SQLiteStore)(nil)

// ---------- Phase operations ----------

const phaseColumns = `id, plan_id, name, sequence, total_steps, completed_steps, failed_steps, state, produces, consumes, task_id`

func (s *SQLiteStore) CreatePhase(ctx context.Context, p *PlanPhase) error {
	producesJSON, err := artifactsToJSON(p.Produces)
	if err != nil {
		return fmt.Errorf("marshal produces for phase %s: %w", p.ID, err)
	}
	consumesJSON, err := artifactsToJSON(p.Consumes)
	if err != nil {
		return fmt.Errorf("marshal consumes for phase %s: %w", p.ID, err)
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO plan_phases (id, plan_id, name, sequence, total_steps, completed_steps, failed_steps, state, produces, consumes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.PlanID, p.Name, p.Sequence, p.TotalSteps, p.CompletedSteps, p.FailedSteps, string(p.State),
		producesJSON, consumesJSON)
	if err != nil {
		s.logger.Error("Failed to create phase", "id", p.ID, "error", err)
		return fmt.Errorf("failed to create phase: %w", err)
	}
	s.logger.Debug("Phase created", "id", p.ID, "plan_id", p.PlanID)
	return nil
}

func (s *SQLiteStore) GetPhases(ctx context.Context, planID string) ([]*PlanPhase, error) {
	rows, err := s.db.QueryxContext(ctx, `
		SELECT `+phaseColumns+` FROM plan_phases
		WHERE plan_id = ?
		ORDER BY sequence`, planID)
	if err != nil {
		return nil, fmt.Errorf("failed to get phases: %w", err)
	}
	defer rows.Close()

	var phases []*PlanPhase
	for rows.Next() {
		var (
			id          string
			planID      string
			name        string
			sequence    int
			totalSteps  int
			completed   int
			failed      int
			stateStr    string
			producesRaw sql.NullString
			consumesRaw sql.NullString
			taskID      sql.NullString
		)
		if err := rows.Scan(
			&id, &planID, &name, &sequence,
			&totalSteps, &completed, &failed,
			&stateStr, &producesRaw, &consumesRaw, &taskID,
		); err != nil {
			s.logger.Error("Failed to scan phase", "error", err)
			continue
		}
		p := &PlanPhase{
			ID:             id,
			PlanID:         planID,
			Name:           name,
			Sequence:       sequence,
			TotalSteps:     totalSteps,
			CompletedSteps: completed,
			FailedSteps:    failed,
			State:          PhaseState(stateStr),
		}
		if taskID.Valid {
			p.TaskID = taskID.String
		}
		if producesRaw.Valid {
			p.Produces = artifactsFromJSON(producesRaw.String)
		}
		if consumesRaw.Valid {
			p.Consumes = artifactsFromJSON(consumesRaw.String)
		}
		phases = append(phases, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate phases: %w", err)
	}
	return phases, nil
}

func (s *SQLiteStore) UpdatePhase(ctx context.Context, p *PlanPhase) error {
	producesJSON, err := artifactsToJSON(p.Produces)
	if err != nil {
		return fmt.Errorf("marshal produces for phase %s: %w", p.ID, err)
	}
	consumesJSON, err := artifactsToJSON(p.Consumes)
	if err != nil {
		return fmt.Errorf("marshal consumes for phase %s: %w", p.ID, err)
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE plan_phases
		SET name = ?, sequence = ?, total_steps = ?, completed_steps = ?, failed_steps = ?, state = ?,
		    produces = ?, consumes = ?, task_id = ?
		WHERE id = ?`,
		p.Name, p.Sequence, p.TotalSteps, p.CompletedSteps, p.FailedSteps, string(p.State),
		producesJSON, consumesJSON, nullableString(p.TaskID), p.ID)
	if err != nil {
		s.logger.Error("Failed to update phase", "id", p.ID, "error", err)
		return fmt.Errorf("failed to update phase: %w", err)
	}
	return nil
}

func (s *SQLiteStore) SetPhaseState(ctx context.Context, id string, state PhaseState) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE plan_phases SET state = ? WHERE id = ?`, string(state), id)
	if err != nil {
		return fmt.Errorf("failed to set phase state: %w", err)
	}
	return nil
}

func (s *SQLiteStore) IncrementPhaseProgress(ctx context.Context, phaseID string, field string, delta int) error {
	// Validate field to prevent SQL injection.
	if field != "completed_steps" && field != "failed_steps" {
		return fmt.Errorf("invalid progress field: %s", field)
	}
	// #nosec G202 -- field is whitelisted above against known column names
	_, err := s.db.ExecContext(ctx, `
		UPDATE plan_phases SET `+field+` = `+field+` + ? WHERE id = ?`, delta, phaseID)
	if err != nil {
		return fmt.Errorf("failed to increment phase progress: %w", err)
	}
	return nil
}

// ---------- Session linking ----------

func (s *SQLiteStore) LinkSession(ctx context.Context, planID, sessionID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO plan_sessions (plan_id, session_id, linked_at)
		VALUES (?, ?, ?)`, planID, sessionID, now)
	if err != nil {
		return fmt.Errorf("failed to link session: %w", err)
	}
	s.logger.Debug("Session linked to plan", "session", sessionID, "plan", planID)
	return nil
}

func (s *SQLiteStore) UnlinkSession(ctx context.Context, planID, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM plan_sessions WHERE plan_id = ? AND session_id = ?`, planID, sessionID)
	if err != nil {
		return fmt.Errorf("failed to unlink session: %w", err)
	}
	s.logger.Debug("Session unlinked from plan", "session", sessionID, "plan", planID)
	return nil
}

func (s *SQLiteStore) GetPlansForSession(ctx context.Context, sessionID string) ([]*Plan, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.`+planColumns+` FROM plans p
		JOIN plan_sessions ps ON p.id = ps.plan_id
		WHERE ps.session_id = ?
		ORDER BY p.updated_at DESC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to get plans for session: %w", err)
	}
	defer rows.Close()
	return s.scanPlans(rows)
}

// ---------- Signoff operations ----------

func (s *SQLiteStore) CreateSignoff(ctx context.Context, so *PlanSignoff) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO plan_signoffs (id, plan_id, phase_id, session_id, by, action, comment, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		so.ID, so.PlanID, nullableString(so.PhaseID), so.SessionID, so.By, so.Action,
		nullableString(so.Comment), so.CreatedAt.Format(time.RFC3339))
	if err != nil {
		s.logger.Error("Failed to create signoff", "id", so.ID, "error", err)
		return fmt.Errorf("failed to create signoff: %w", err)
	}
	s.logger.Debug("Signoff created", "id", so.ID, "plan_id", so.PlanID, "action", so.Action)
	return nil
}

func (s *SQLiteStore) GetSignoffs(ctx context.Context, planID string) ([]*PlanSignoff, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, plan_id, phase_id, session_id, by, action, comment, created_at
		FROM plan_signoffs
		WHERE plan_id = ?
		ORDER BY created_at`, planID)
	if err != nil {
		return nil, fmt.Errorf("failed to get signoffs: %w", err)
	}
	defer rows.Close()

	var signoffs []*PlanSignoff
	for rows.Next() {
		var (
			id, planID, sessionID, by, action, createdAt string
			phaseID, comment                             sql.NullString
		)
		if err := rows.Scan(&id, &planID, &phaseID, &sessionID, &by, &action, &comment, &createdAt); err != nil {
			s.logger.Error("Failed to scan signoff", "error", err)
			continue
		}
		so := &PlanSignoff{
			ID:        id,
			PlanID:    planID,
			SessionID: sessionID,
			By:        by,
			Action:    action,
		}
		if phaseID.Valid {
			so.PhaseID = phaseID.String
		}
		if comment.Valid {
			so.Comment = comment.String
		}
		if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
			so.CreatedAt = t
		}
		signoffs = append(signoffs, so)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate signoffs: %w", err)
	}
	return signoffs, nil
}

func (s *SQLiteStore) GetRevisionCount(ctx context.Context, planID string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM plan_signoffs
		WHERE plan_id = ? AND action = 'revision_requested'`, planID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get revision count: %w", err)
	}
	return count, nil
}

// ---------- Counts ----------

func (s *SQLiteStore) CountPlansBySessionAndState(ctx context.Context, sessionID string) (map[PlanState]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.state, COUNT(*) as cnt
		FROM plans p
		JOIN plan_sessions ps ON p.id = ps.plan_id
		WHERE ps.session_id = ?
		GROUP BY p.state`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to count plans by session and state: %w", err)
	}
	defer rows.Close()

	result := make(map[PlanState]int)
	for rows.Next() {
		var state string
		var cnt int
		if err := rows.Scan(&state, &cnt); err != nil {
			s.logger.Error("Failed to scan plan count", "error", err)
			continue
		}
		result[PlanState(state)] = cnt
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate plan counts: %w", err)
	}
	return result, nil
}

// ---------- Scan helpers ----------

func (s *SQLiteStore) scanPlan(row *sql.Row) (*Plan, error) {
	var (
		id, title, filePath, state          string
		createdAt, updatedAt                string
		description, projectID              sql.NullString
		taskID, sourceSession               sql.NullString
		approvedAt, confirmedAt             sql.NullString
		approvedBy, confirmedBy             sql.NullString
		revisionCount                       int
		synthesisAttempts                   sql.NullInt64
		leaseUntil, goalID                  sql.NullString
		prompt, resultTopic, synthesisError sql.NullString
		kind, turnID                        sql.NullString
		worktreePath, worktreeBranch        sql.NullString
	)

	err := row.Scan(&id, &title, &description, &filePath, &projectID, &state, &taskID,
		&sourceSession, &approvedAt, &confirmedAt, &approvedBy, &confirmedBy,
		&revisionCount, &synthesisAttempts, &leaseUntil, &goalID, &prompt, &resultTopic, &synthesisError, &kind, &turnID,
		&worktreePath, &worktreeBranch, &createdAt, &updatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrPlanNotFound
		}
		return nil, err
	}

	return buildPlan(id, title, filePath, state, createdAt, updatedAt,
		description, projectID, taskID, sourceSession,
		approvedAt, confirmedAt, approvedBy, confirmedBy, revisionCount,
		synthesisAttempts, leaseUntil, goalID, prompt, resultTopic, synthesisError, kind, turnID,
		worktreePath, worktreeBranch)
}

func (s *SQLiteStore) scanPlans(rows *sql.Rows) ([]*Plan, error) {
	var plans []*Plan
	for rows.Next() {
		var (
			id, title, filePath, state          string
			createdAt, updatedAt                string
			description, projectID              sql.NullString
			taskID, sourceSession               sql.NullString
			approvedAt, confirmedAt             sql.NullString
			approvedBy, confirmedBy             sql.NullString
			revisionCount                       int
			synthesisAttempts                   sql.NullInt64
			leaseUntil, goalID                  sql.NullString
			prompt, resultTopic, synthesisError sql.NullString
			kind, turnID                        sql.NullString
			worktreePath, worktreeBranch        sql.NullString
		)

		err := rows.Scan(&id, &title, &description, &filePath, &projectID, &state, &taskID,
			&sourceSession, &approvedAt, &confirmedAt, &approvedBy, &confirmedBy,
			&revisionCount, &synthesisAttempts, &leaseUntil, &goalID, &prompt, &resultTopic, &synthesisError, &kind, &turnID,
			&worktreePath, &worktreeBranch, &createdAt, &updatedAt)
		if err != nil {
			s.logger.Error("Failed to scan plan row", "error", err)
			continue
		}

		p, err := buildPlan(id, title, filePath, state, createdAt, updatedAt,
			description, projectID, taskID, sourceSession,
			approvedAt, confirmedAt, approvedBy, confirmedBy, revisionCount,
			synthesisAttempts, leaseUntil, goalID, prompt, resultTopic, synthesisError, kind, turnID,
			worktreePath, worktreeBranch)
		if err != nil {
			s.logger.Error("Failed to build plan", "error", err)
			continue
		}
		plans = append(plans, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate plans: %w", err)
	}
	return plans, nil
}

func buildPlan(id, title, filePath, state, createdAt, updatedAt string,
	description, projectID, taskID, sourceSession sql.NullString,
	approvedAt, confirmedAt, approvedBy, confirmedBy sql.NullString,
	revisionCount int, synthesisAttempts sql.NullInt64, leaseUntil, goalID sql.NullString,
	prompt, resultTopic, synthesisError, kind, turnID sql.NullString,
	worktreePath, worktreeBranch sql.NullString) (*Plan, error) {

	p := &Plan{
		ID:            id,
		Title:         title,
		FilePath:      filePath,
		State:         PlanState(state),
		RevisionCount: revisionCount,
	}
	if synthesisAttempts.Valid {
		p.SynthesisAttempts = int(synthesisAttempts.Int64)
	}
	if leaseUntil.Valid && leaseUntil.String != "" {
		if lt, err := time.Parse(time.RFC3339, leaseUntil.String); err == nil {
			p.SynthesisLeaseUntil = &lt
		}
	}

	if description.Valid {
		p.Description = description.String
	}
	if projectID.Valid {
		p.ProjectID = projectID.String
	}
	if taskID.Valid {
		p.TaskID = taskID.String
	}
	if goalID.Valid {
		p.GoalID = goalID.String
	}
	if prompt.Valid {
		p.Prompt = prompt.String
	}
	if resultTopic.Valid {
		p.ResultTopic = resultTopic.String
	}
	if synthesisError.Valid {
		p.SynthesisError = synthesisError.String
	}
	if kind.Valid {
		p.Kind = kind.String
	}
	if turnID.Valid {
		p.TurnID = turnID.String
	}
	if worktreePath.Valid {
		p.WorktreePath = worktreePath.String
	}
	if worktreeBranch.Valid {
		p.WorktreeBranch = worktreeBranch.String
	}
	if sourceSession.Valid {
		p.SourceSession = sourceSession.String
	}
	if approvedAt.Valid {
		if t, err := time.Parse(time.RFC3339, approvedAt.String); err == nil {
			p.ApprovedAt = &t
		}
	}
	if confirmedAt.Valid {
		if t, err := time.Parse(time.RFC3339, confirmedAt.String); err == nil {
			p.ConfirmedAt = &t
		}
	}
	if approvedBy.Valid {
		p.ApprovedBy = approvedBy.String
	}
	if confirmedBy.Valid {
		p.ConfirmedBy = confirmedBy.String
	}
	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		p.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339, updatedAt); err == nil {
		p.UpdatedAt = t
	}

	return p, nil
}

// ---------- Nullable helpers ----------

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format(time.RFC3339)
}

// artifactsToJSON serializes an artifact slice to a JSON string suitable for
// SQLite TEXT storage. Returns nil (SQL NULL) for empty slices so queries can
// distinguish "no artifacts" from "empty array".
func artifactsToJSON(arts []Artifact) (any, error) {
	if len(arts) == 0 {
		return nil, nil //nolint:nilnil // nil is the deliberate SQL NULL marker documented above, not an invalid value
	}
	b, err := json.Marshal(arts)
	if err != nil {
		// Should never happen for Artifact (only primitive fields); fall back
		// to NULL so the row is still writable.
		return nil, nil //nolint:nilerr,nilnil // deliberate NULL fallback keeps the row writable
	}
	return string(b), nil
}

// artifactsFromJSON deserializes an artifact slice from a JSON TEXT column.
// Returns nil for empty/invalid data (graceful degradation).
func artifactsFromJSON(s string) []Artifact {
	if s == "" {
		return nil
	}
	var arts []Artifact
	if err := json.Unmarshal([]byte(s), &arts); err != nil {
		return nil
	}
	if len(arts) == 0 {
		return nil
	}
	return arts
}
