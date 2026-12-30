package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/storage"
	sid "github.com/bhodgens/meept/pkg/id"
	_ "modernc.org/sqlite"     // sqlite3 driver registration
	_ "modernc.org/sqlite/vec" // sqlite-vec extension (vec0 virtual table)
)

// defaultEmbeddingDim is the vector dimension used when no override is
// supplied via WithEmbeddingDim. It matches nomic-embed-text's default via
// Ollama. Other providers (e.g. OpenAI text-embedding-3-small = 1536) should
// override via WithEmbeddingDim at construction time.
const defaultEmbeddingDim = 768

// SQLiteStore implements Store using SQLite for persistence.
type SQLiteStore struct {
	db                 *sql.DB
	mu                 sync.RWMutex
	logger             *slog.Logger
	embeddingDim       int
	busyTimeoutMs      int
	designationHistory DesignationHistoryStore

	// lifecycleHook is the Contract 5 teardown notification hook. Access
	// is guarded by mu and fire points collect under the lock, then invoke
	// outside it (see storeLifecycleMixin in lifecycle.go).
	storeLifecycleMixin

	// turnGossip, when set, receives a PublishTurn call for each message
	// written by SaveMessages. The publisher is responsible for any
	// cluster broadcast; the session store's contract is purely local.
	turnGossip TurnGossipPublisher

	// projections, when set, receives an OnAppend call for each committed
	// message (contract S2, leaf 03/02). Folds run post-commit and are
	// best-effort: a fold failure never fails the save.
	projections *SessionProjectionRegistry

	// messageEdgesReady records that the additive session_message_edges
	// table (leaf 05-03, store_edges.go) has been lazy-created on this
	// handle. Guarded by mu (both Set/Get paths hold it).
	messageEdgesReady bool

	// storageEvents, when set, publishes RecordChanged events on
	// storage.record.changed strictly AFTER durable commit (contract S4,
	// leaf 03/04). Best-effort: a publish never fails a save/delete.
	storageEvents *storage.ChangeEmitter

	// importBindings, when set, is the project-store surface session import
	// validates a document's binding fields (project_id / project_path /
	// worktree_path) against. Wired ONCE at daemon boot; nil means the
	// import path refuses every non-empty binding field rather than
	// persisting it verbatim (default deny - find A-1).
	importBindings ImportBindings

	// leaseRefs ref-counts the in-process holders of each
	// (session,kind,holder) lease group so a same-holder re-entry shares the
	// one durable row and the row is dropped only when the LAST holder
	// releases (B-05). Guarded by mu (lease acquire/release already hold it).
	leaseRefs map[string]*leaseRef
}

// Option configures a SQLiteStore at construction time.
type Option func(*SQLiteStore)

// WithEmbeddingDim overrides the embedding vector dimension stored in the
// vec0 virtual table. Must be set at construction time; subsequent changes
// require a fresh database because the vec0 schema dimension is fixed at
// CREATE time. A non-positive dim is ignored (falls back to default).
func WithEmbeddingDim(dim int) Option {
	return func(s *SQLiteStore) {
		if dim > 0 {
			s.embeddingDim = dim
		}
	}
}

// WithBusyTimeoutMs overrides the SQLite busy timeout (milliseconds) used in
// the connection DSN. A non-positive value is ignored (falls back to the
// 5000ms default). Must be set at construction time; it is baked into the DSN
// at sql.Open time and cannot be changed afterwards.
func WithBusyTimeoutMs(ms int) Option {
	return func(s *SQLiteStore) {
		if ms > 0 {
			s.busyTimeoutMs = ms
		}
	}
}

// NewSQLiteStore creates a new SQLite-backed session store.
func NewSQLiteStore(dbPath string, logger *slog.Logger, opts ...Option) (*SQLiteStore, error) {
	if logger == nil {
		logger = slog.Default()
	}

	store := &SQLiteStore{
		logger:        logger,
		embeddingDim:  defaultEmbeddingDim,
		busyTimeoutMs: 5000,
		turnGossip:    nopTurnGossipPublisher{},
	}
	for _, o := range opts {
		if o != nil {
			o(store)
		}
	}

	dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)&_pragma=foreign_keys(1)", dbPath, store.busyTimeoutMs) // modernc _pragma form (bughunt 2026-11-07)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	store.db = db

	if err := store.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	logger.Info("SQLite session store initialized", "path", dbPath, "embedding_dim", store.embeddingDim)
	return store, nil
}

func (s *SQLiteStore) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		conversation_id TEXT UNIQUE NOT NULL,
		created_at      TEXT NOT NULL,
		last_activity   TEXT NOT NULL,
		attached_clients TEXT DEFAULT '[]',
		worker_ids      TEXT DEFAULT '[]',
		end_reason      TEXT NOT NULL DEFAULT ''
	);

	CREATE INDEX IF NOT EXISTS idx_sessions_last_activity ON sessions(last_activity DESC);
	CREATE INDEX IF NOT EXISTS idx_sessions_conversation_id ON sessions(conversation_id);

	CREATE TABLE IF NOT EXISTS session_messages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id  TEXT NOT NULL,
		role        TEXT NOT NULL,
		content     TEXT NOT NULL,
		timestamp   TEXT NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_session_messages_session ON session_messages(session_id, id);

	CREATE TABLE IF NOT EXISTS session_store_meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	`

	if _, err := s.db.Exec(schema); err != nil {
		return err
	}

	// Additive projection watermark cache table (contract S2, leaf 03/02).
	if _, err := s.db.Exec(projectionCacheSchema); err != nil {
		return fmt.Errorf("failed to create projection cache table: %w", err)
	}

	// Additive child-descriptor table (01-delegation leaf 06 cold resume).
	if _, err := s.db.Exec(childDescriptorSchema); err != nil {
		return fmt.Errorf("failed to create child descriptor table: %w", err)
	}
	// Forward-compatible additive column on the child_descriptors table.
	s.migrationAddColumn("ALTER TABLE child_descriptors ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''", "agent_id")
	// Lineage join (session-fidelity C-E1): the child session row id.
	s.migrationAddColumn("ALTER TABLE child_descriptors ADD COLUMN session_id TEXT NOT NULL DEFAULT ''", "session_id")

	// Add description column if not present (migration for existing databases)
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN description TEXT DEFAULT ''", "description")

	// User-rename marker (bughunt 2026-11-19 wave 2): DEFAULT 0 back-fills
	// legacy rows as NOT user-set = pre-marker auto-naming behavior.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN description_user_set BOOLEAN DEFAULT 0", "description_user_set")

	// Add the per-session format version (contract S1, leaf 03/01).
	//
	// The column is created with DEFAULT 0 — the pre-v1 LEGACY sentinel,
	// NOT the current version (bughunt 2026-11-10 B6): the DEFAULT clause
	// back-fills PRE-EXISTING rows at column-add time, and those rows were
	// written before the schema_version machinery existed, i.e. before any
	// forward-only hop ran. Stamping them at SessionFormatVersion made the
	// catalog's Plan(current) a no-op, so every future format hop would
	// silently skip exactly the rows that need it. Fresh rows are stamped
	// at SessionFormatVersion explicitly by Create/CreateForOwner, so the
	// catalog correctly treats them as no-op.
	//
	// Re-run safety: migrationAddColumn no-ops once the column exists, so
	// re-opening never re-stamps. Rows already stamped 1 by the OLD
	// migration (DEFAULT = SessionFormatVersion) cannot be distinguished
	// from genuinely v1 rows — at this build, format v1 is the only format
	// that ever shipped, so a 1-stamped legacy row carries the correct
	// format value anyway; the mis-stamp's only cost is a skipped no-op
	// stamp hop. Going forward (a future 1->2 hop) this DDL never again
	// manufactures current-version stamps, which is what B6 fixes.
	s.migrationAddColumn(
		"ALTER TABLE sessions ADD COLUMN schema_version INTEGER NOT NULL DEFAULT 0",
		"schema_version",
	)

	// Add leaf_message_id column to sessions
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN leaf_message_id INTEGER", "leaf_message_id")

	// Add tree-structure columns to session_messages
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN parent_id INTEGER REFERENCES session_messages(id)", "parent_id")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN entry_type TEXT DEFAULT 'message'", "entry_type")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN branch_id TEXT DEFAULT 'main'", "branch_id")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN model TEXT DEFAULT ''", "model")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN name TEXT DEFAULT ''", "name")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN tool_call_id TEXT DEFAULT ''", "tool_call_id")
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN agent_id TEXT DEFAULT ''", "agent_id")
	// Leaf 04 (interactive-usability): marker-key side channel for special
	// message shapes (planner interview questions). Nullable JSON object;
	// legacy rows carry NULL.
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN metadata TEXT", "metadata")

	// Add parts column for multimodal content (JSON array of ContentPart)
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN parts TEXT", "parts")

	// C-C1 (reasoning retention): additive reasoning text column. NOT NULL
	// DEFAULT '' back-fills legacy rows as empty; re-run safe via
	// migrationAddColumn (duplicate column is a no-op).
	s.migrationAddColumn("ALTER TABLE session_messages ADD COLUMN reasoning TEXT NOT NULL DEFAULT ''", "reasoning")

	// Add designation columns to sessions (Plan 4.1)
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_status TEXT DEFAULT 'none'", "designation_status")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_reason TEXT DEFAULT ''", "designation_reason")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_created_at TEXT", "designation_created_at")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_updated_at TEXT", "designation_updated_at")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_acknowledged_at TEXT", "designation_acknowledged_at")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN designation_priority TEXT DEFAULT 'normal'", "designation_priority")

	// Add project association columns to sessions
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN project_id TEXT DEFAULT ''", "project_id")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN project_path TEXT DEFAULT ''", "project_path")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN no_fence BOOLEAN DEFAULT 0", "no_fence")

	// Add the client detection context (JSON: cwd + detected project id +
	// CLI args) so a session created with a client CWD still resolves that
	// directory at turn time after a daemon restart. TEXT DEFAULT '' means
	// "no context"; pre-existing rows need no backfill.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN detection_context TEXT DEFAULT ''", "detection_context")

	// Add the explicitly bound session goal (goal-completion leaf 03, C6
	// branch 1). TEXT DEFAULT '' means "no binding"; pre-existing rows need
	// no backfill (empty goal_id is legacy-legal per SHARED-CONVENTIONS C3).
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN goal_id TEXT DEFAULT ''", "goal_id")

	// Add the explicitly bound session employee (goal-completion follow-up
	// #5). TEXT DEFAULT '' means "unbound"; pre-existing rows need no
	// backfill — unbound sessions fall back to sole-employee resolution.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN employee_id TEXT DEFAULT ''", "employee_id")

	// Add the creation-origin discriminator (session-origin-views C1):
	// one of the package Origin* constants, TEXT NOT NULL DEFAULT ''
	// where '' means "legacy/unknown". Legacy rows get a best-effort
	// name-pattern backfill immediately below (migrationBackfillOrigin).
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN origin TEXT NOT NULL DEFAULT ''", "origin")
	// End-reason taxonomy (session-fidelity C-G1 / master GC9): additive
	// TEXT NOT NULL DEFAULT '' column; legacy rows default to '' (open /
	// unknown) and existing close paths write the enum value.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN end_reason TEXT NOT NULL DEFAULT ''", "end_reason")
	// Import source-session id (session-fidelity C-G6 / master GC9): the
	// source session id for idempotent re-import detection. Additive TEXT
	// NOT NULL DEFAULT '' back-fills legacy rows as "not imported". The
	// index is non-unique on purpose: under id-policy new a fork may import
	// the same source session more than once into different ids.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN imported_session_id TEXT NOT NULL DEFAULT ''", "imported_session_id")
	s.migrationCreateIndex("CREATE INDEX IF NOT EXISTS idx_sessions_imported_session_id ON sessions(imported_session_id)", "idx_sessions_imported_session_id")
	if err := s.migrationBackfillOrigin(); err != nil {
		return fmt.Errorf("failed to backfill session origins: %w", err)
	}

	// Add session lineage parent columns (session-fidelity 05/01, C-E1).
	// NOT NULL DEFAULT ''/0 back-fills legacy rows as roots; re-run safe via
	// migrationAddColumn. The backfill below resolves legacy "fork of <name>"
	// rows to their unique source session (ambiguous names are skipped).
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT ''", "parent_session_id")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN parent_kind TEXT NOT NULL DEFAULT ''", "parent_kind")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN parent_message_id INTEGER NOT NULL DEFAULT 0", "parent_message_id")
	s.migrationCreateIndex("CREATE INDEX IF NOT EXISTS idx_sessions_parent_session ON sessions(parent_session_id)", "idx_sessions_parent_session")
	if applied, ambiguous, err := s.BackfillForkLinks(context.Background()); err != nil {
		return fmt.Errorf("failed to backfill fork links: %w", err)
	} else if applied > 0 || ambiguous > 0 {
		s.logger.Info("session fork link backfill", "applied", applied, "ambiguous_skipped", ambiguous)
	}

	// Add the per-session plan-mode flag (dsh-convergence DSH-9c).
	// INTEGER DEFAULT 0 means "not in plan mode"; pre-existing rows need no
	// backfill. Read via Store.Get (plan_mode field on Session), written via
	// Store.SetPlanMode — the durable backing for the PlanModeController's
	// PlanModePersistence seam so a daemon restart does not silently drop
	// the toggle.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN plan_mode BOOLEAN DEFAULT 0", "plan_mode")

	// Add worktree association columns to sessions
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN worktree_id TEXT DEFAULT ''", "worktree_id")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN worktree_path TEXT DEFAULT ''", "worktree_path")

	// Add archived column (soft-archive flag; default 0 = not archived).
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN archived BOOLEAN DEFAULT 0", "archived")

	// Add foreground column (client-declared foreground-session flag, D11;
	// default 0 = not foreground). Recency of user messages is tracked by
	// last_user_message_at below — the IsInteractive recency source.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN foreground BOOLEAN DEFAULT 0", "foreground")
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN last_user_message_at TEXT", "last_user_message_at")

	// Add owner_id column (multi-user ownership; NULL = unowned legacy
	// session visible to everyone). Nullable TEXT so pre-multiuser rows are
	// untouched by the migration.
	s.migrationAddColumn("ALTER TABLE sessions ADD COLUMN owner_id TEXT", "owner_id")

	// Issue #173: created_at/last_activity are now written fixed-width
	// (migrate.IsoTimeLayout, 30 chars) so every ordering query against
	// them — ORDER BY last_activity DESC in List/GetMostRecent — stays
	// chronological as a lexical comparison. Pad the legacy
	// second-precision rows (20 chars) once so old rows cannot out-sort
	// new same-second rows (raw "...SSZ" has 'Z' 0x5A above any fraction
	// digit; padded "...SS.000000000Z" is a prefix of "...SS.<frac>Z" and
	// sorts below it, which is the correct instant order). Idempotent:
	// the WHERE predicate only matches short legacy shapes.
	//
	// GC1/C-A1: the same fixed-width vocabulary now also covers
	// last_user_message_at and the designation_* stamps (the designation
	// writers already emit nowRecency(); legacy rows with second-precision
	// or trimmed shapes are padded here once).
	if _, err := migrate.BackfillFixedWidthTimestamps(context.Background(), s.db,
		"sessions", "created_at", "last_activity", "last_user_message_at",
		"designation_created_at", "designation_updated_at", "designation_acknowledged_at"); err != nil {
		return err
	}

	// GC1/C-A1: canonical session_messages.timestamp is RFC3339 seconds
	// UTC. Legacy rows written before the UTC normalization can carry a
	// local offset (or fractional seconds); rewrite them in place once.
	// Idempotent: the canonical shape is excluded by the predicate.
	if err := s.backfillMessageTimestamps(context.Background()); err != nil {
		return err
	}

	// Create session_tool_calls table
	toolCallsSchema := `
	CREATE TABLE IF NOT EXISTS session_tool_calls (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		message_id INTEGER NOT NULL REFERENCES session_messages(id) ON DELETE CASCADE,
		tool_name TEXT NOT NULL,
		tool_call_id TEXT NOT NULL,
		arguments TEXT NOT NULL,
		result TEXT,
		seq INTEGER NOT NULL,
		trace_id TEXT NOT NULL DEFAULT '',
		span_id TEXT NOT NULL DEFAULT '',
		UNIQUE(message_id, seq)
	);

	CREATE INDEX IF NOT EXISTS idx_session_tool_calls_message_id ON session_tool_calls(message_id);
	`
	if _, err := s.db.Exec(toolCallsSchema); err != nil {
		return fmt.Errorf("failed to create session_tool_calls table: %w", err)
	}

	// Add indexes for tree queries
	s.migrationCreateIndex("CREATE INDEX IF NOT EXISTS idx_session_messages_session_parent ON session_messages(session_id, parent_id)", "idx_session_messages_session_parent")
	s.migrationCreateIndex("CREATE INDEX IF NOT EXISTS idx_session_messages_session_branch ON session_messages(session_id, branch_id)", "idx_session_messages_session_branch")

	// Add trace correlation columns to session_tool_calls (llm-hop-tracing
	// leaf 02). TEXT NOT NULL DEFAULT '' = "no trace" on legacy rows; the
	// fresh-db CREATE script above carries them inline, the ALTERs cover
	// pre-existing databases.
	s.migrationAddColumn("ALTER TABLE session_tool_calls ADD COLUMN trace_id TEXT NOT NULL DEFAULT ''", "trace_id")
	s.migrationAddColumn("ALTER TABLE session_tool_calls ADD COLUMN span_id TEXT NOT NULL DEFAULT ''", "span_id")

	// FTS5 mirror of session_messages for keyword search.
	ftsSchema := `
	CREATE VIRTUAL TABLE IF NOT EXISTS session_messages_fts USING fts5(
		message_id UNINDEXED,
		session_id UNINDEXED,
		role UNINDEXED,
		content,
		tokenize = 'porter unicode61'
	);

	CREATE TRIGGER IF NOT EXISTS session_messages_ai_fts AFTER INSERT ON session_messages BEGIN
		INSERT INTO session_messages_fts(message_id, session_id, role, content)
		VALUES (new.id, new.session_id, new.role, new.content);
	END;
	CREATE TRIGGER IF NOT EXISTS session_messages_ad_fts AFTER DELETE ON session_messages BEGIN
		DELETE FROM session_messages_fts WHERE message_id = old.id;
	END;
	CREATE TRIGGER IF NOT EXISTS session_messages_au_fts AFTER UPDATE ON session_messages BEGIN
		DELETE FROM session_messages_fts WHERE message_id = old.id;
		INSERT INTO session_messages_fts(message_id, session_id, role, content)
		VALUES (new.id, new.session_id, new.role, new.content);
	END;
	`
	if _, err := s.db.Exec(ftsSchema); err != nil {
		return fmt.Errorf("failed to create session_messages_fts: %w", err)
	}

	// Backfill FTS for any messages inserted before the triggers existed.
	// Idempotent: re-running just no-ops on duplicates because we delete-first.
	if err := s.backfillFTS(); err != nil {
		// Non-fatal: FTS may be unavailable on some SQLite builds.
		s.logger.Warn("FTS backfill skipped", "error", err)
	}

	// FTS5 trigram mirror for substring search (session-fidelity C-G3).
	// tokenize='trigram' indexes every 3-rune window, so mid-word
	// identifiers, file paths, UUIDs and CJK text match by substring. The
	// table carries content only and keys rows by rowid = session_messages.id;
	// the triggers mirror INSERT/UPDATE/DELETE and the open-time backfill
	// repairs rows written before the index existed.
	trigramSchema := `
	CREATE VIRTUAL TABLE IF NOT EXISTS session_messages_fts_trigram USING fts5(
		content,
		tokenize = 'trigram'
	);

	CREATE TRIGGER IF NOT EXISTS session_messages_ai_fts_trigram AFTER INSERT ON session_messages BEGIN
		INSERT INTO session_messages_fts_trigram(rowid, content)
		VALUES (new.id, new.content);
	END;
	CREATE TRIGGER IF NOT EXISTS session_messages_ad_fts_trigram AFTER DELETE ON session_messages BEGIN
		DELETE FROM session_messages_fts_trigram WHERE rowid = old.id;
	END;
	CREATE TRIGGER IF NOT EXISTS session_messages_au_fts_trigram AFTER UPDATE ON session_messages BEGIN
		DELETE FROM session_messages_fts_trigram WHERE rowid = old.id;
		INSERT INTO session_messages_fts_trigram(rowid, content)
		VALUES (new.id, new.content);
	END;
	`
	if _, err := s.db.Exec(trigramSchema); err != nil {
		return fmt.Errorf("failed to create session_messages_fts_trigram: %w", err)
	}
	if err := s.backfillTrigramFTS(context.Background()); err != nil {
		// Non-fatal, mirroring the porter FTS backfill above.
		s.logger.Warn("trigram FTS backfill skipped", "error", err)
	}

	// Create session_threads table for thread-based context partitioning.
	// This MUST be outside the FTS error branch — otherwise threads are
	// only created when FTS fails, and the table is missing on fresh DBs.
	if err := s.migrateThreadsTable(); err != nil {
		return fmt.Errorf("failed to create session_threads table: %w", err)
	}

	// Embedding dimension is configurable via WithEmbeddingDim (defaults to
	// defaultEmbeddingDim = 768, matching nomic-embed-text via Ollama). The
	// dimension is captured in the vec0 schema at CREATE time, so changing it
	// requires a new database file.
	vectorSchema := fmt.Sprintf(`
	CREATE VIRTUAL TABLE IF NOT EXISTS session_message_vectors USING vec0(
		message_id INTEGER PRIMARY KEY,
		embedding float[%d]
	);
	`, s.embeddingDim)
	if _, err := s.db.Exec(vectorSchema); err != nil {
		// vec0 may be unavailable on some builds; degrade to keyword-only.
		s.logger.Warn("session_message_vectors unavailable; semantic search disabled", "error", err)
	}

	// Backfill parent_id for messages created before the column existed.
	// Orders messages by id ASC within each session and chains them so each
	// message's parent_id points to the previous message in that session.
	if err := s.migrationBackfillParentID(); err != nil {
		return fmt.Errorf("failed to backfill parent_id: %w", err)
	}

	// Create designation_history table for designation audit trail.
	if err := migrateDesignationHistory(s.db); err != nil {
		return fmt.Errorf("failed to migrate designation_history: %w", err)
	}

	// Initialize the designation history store backed by the same database.
	s.designationHistory = NewSQLiteDesignationHistoryStore(s.db, s.logger)

	// C-G2 durable turn/compaction leases (store_leases.go).
	if err := s.ensureLeasesSchema(); err != nil {
		return err
	}

	// Additive session-collections tables (session-collections C1).
	if _, err := s.db.Exec(collectionsSchema); err != nil {
		return fmt.Errorf("failed to create session collections tables: %w", err)
	}

	return nil
}

// session_store_meta marker keys for the one-time open-time backfills
// (issue #491). A marker row means the corresponding backfill has completed
// successfully on this database, so steady-state opens skip the full scan.
const (
	metaKeyBackfillMessageTS  = "backfill_message_ts_v1"
	metaKeyBackfillTrigramFTS = "backfill_trigram_fts_v1"
)

// metaGet reads a value from the hot-only session_store_meta marker table.
// The bool reports whether the key is present; a missing row is not an error.
// Called from migrate() before the store serves requests (no mutex needed).
func (s *SQLiteStore) metaGet(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM session_store_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read session_store_meta %q: %w", key, err)
	}
	return value, true, nil
}

// metaSet upserts a marker row in session_store_meta. Called from migrate()
// before the store serves requests (no mutex needed).
func (s *SQLiteStore) metaSet(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_store_meta (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("write session_store_meta %q: %w", key, err)
	}
	return nil
}

// migrationAddColumn runs an ALTER TABLE ADD COLUMN, ignoring "duplicate column" errors.
func (s *SQLiteStore) migrationAddColumn(stmt, columnName string) {
	_, err := s.db.Exec(stmt)
	if err != nil {
		// SQLite returns different error messages for duplicate column across versions
		msg := err.Error()
		if !strings.Contains(msg, "duplicate column name") {
			s.logger.Debug("Column migration note", "column", columnName, "info", msg)
		}
	}
}

// migrationCreateIndex runs a CREATE INDEX IF NOT EXISTS, logging non-fatal errors.
func (s *SQLiteStore) migrationCreateIndex(stmt, indexName string) {
	if _, err := s.db.Exec(stmt); err != nil {
		s.logger.Debug("Index creation note", "index", indexName, "info", err.Error())
	}
}

// migrationBackfillOrigin is the one-shot, best-effort legacy origin
// backfill (session-origin-views C1): rows written before the origin
// column existed are mapped from their durable name/id patterns. Every
// statement is an UPDATE ... WHERE origin = ” guard, so re-running the
// migration never overwrites an explicitly stamped origin and a second
// pass is a pure no-op (idempotent, safe at every store open — the same
// re-run-safety discipline as migrationAddColumn). Order is deliberate:
// the exact-name matches run first, then the LIKE patterns; an already
// mapped row drops out of every later statement via the origin = ” guard.
func (s *SQLiteStore) migrationBackfillOrigin() error {
	backfills := []struct {
		origin string
		stmt   string
	}{
		{OriginTUI, `UPDATE sessions SET origin = 'tui' WHERE origin = '' AND name = 'default'`},
		{OriginCLI, `UPDATE sessions SET origin = 'cli' WHERE origin = '' AND (name = 'cli-chat' OR name = 'oneshot_responses')`},
		{OriginGUI, `UPDATE sessions SET origin = 'gui' WHERE origin = '' AND name = 'new session'`},
		{OriginVoice, `UPDATE sessions SET origin = 'voice' WHERE origin = '' AND (name LIKE 'voice:%' OR name LIKE 'voice %')`},
		{OriginEmployee, `UPDATE sessions SET origin = 'employee' WHERE origin = '' AND (id LIKE 'emp-sess-%' OR name LIKE 'employee %')`},
		{OriginMCP, `UPDATE sessions SET origin = 'mcp' WHERE origin = '' AND name = 'mcp-session'`},
		{OriginTelegram, `UPDATE sessions SET origin = 'telegram' WHERE origin = '' AND name LIKE 'telegram-%'`},
	}
	for _, bf := range backfills {
		if _, err := s.db.Exec(bf.stmt); err != nil {
			return fmt.Errorf("origin backfill (%s): %w", bf.origin, err)
		}
	}
	return nil
}

// migrationBackfillParentID populates parent_id for messages that were created
// before the column existed. For each session it chains messages in insertion
// order (id ASC) so each message points to the previous one. The first message
// in every session keeps parent_id = NULL. Only rows where parent_id IS NULL
// are touched, making the migration idempotent and safe to re-run.
func (s *SQLiteStore) migrationBackfillParentID() error {
	const batchSize = 500

	// Count how many messages still need a parent_id.
	var needBackfill int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM session_messages WHERE parent_id IS NULL`,
	).Scan(&needBackfill); err != nil {
		return fmt.Errorf("failed to count messages needing backfill: %w", err)
	}
	if needBackfill == 0 {
		s.logger.Debug("parent_id backfill not needed")
		return nil
	}

	s.logger.Info("backfilling parent_id for historical messages", "count", needBackfill)

	// Retrieve distinct sessions that have at least one NULL parent_id message.
	sessionRows, err := s.db.Query(
		`SELECT DISTINCT session_id FROM session_messages WHERE parent_id IS NULL`,
	)
	if err != nil {
		return fmt.Errorf("failed to query sessions for backfill: %w", err)
	}
	defer sessionRows.Close()

	var sessionIDs []string
	for sessionRows.Next() {
		var sid string
		if err := sessionRows.Scan(&sid); err != nil {
			return fmt.Errorf("failed to scan session id for backfill: %w", err)
		}
		sessionIDs = append(sessionIDs, sid)
	}
	if err := sessionRows.Err(); err != nil {
		return fmt.Errorf("failed iterating sessions for backfill: %w", err)
	}

	var totalUpdated int
	for _, sid := range sessionIDs {
		updated, err := s.backfillSession(sid, batchSize)
		if err != nil {
			return err
		}
		totalUpdated += updated
	}

	s.logger.Info("parent_id backfill complete", "total_updated", totalUpdated)
	return nil
}

// backfillSession chains messages within a single session in batches.
// For each message with NULL parent_id, it sets parent_id to the id of the
// immediately preceding message (by id ASC) in the session — regardless of
// whether that predecessor already has a parent_id. The very first message
// in the session keeps parent_id = NULL.
func (s *SQLiteStore) backfillSession(sessionID string, batchSize int) (int, error) {
	var totalUpdated int

	for {
		// Fetch a batch of NULL-parent messages with the id of their
		// immediately preceding sibling (LAG). This correctly handles
		// mixed scenarios where some messages already have parent_id set.
		rows, err := s.db.Query(`
			SELECT id, prev_id FROM (
				SELECT id,
				       LAG(id) OVER (ORDER BY id) AS prev_id,
				       parent_id,
				       ROW_NUMBER() OVER (ORDER BY id) AS rn
				FROM session_messages
				WHERE session_id = ?
			) sub
			WHERE parent_id IS NULL
			ORDER BY id ASC
			LIMIT ?`, sessionID, batchSize)
		if err != nil {
			return totalUpdated, fmt.Errorf("failed to query messages for backfill: %w", err)
		}

		type backfillRow struct {
			id     int64
			prevID sql.NullInt64
		}
		var batch []backfillRow
		for rows.Next() {
			var r backfillRow
			if err := rows.Scan(&r.id, &r.prevID); err != nil {
				return totalUpdated, fmt.Errorf("failed to scan message for backfill: %w", err)
			}
			batch = append(batch, r)
		}
		rows.Close() //nolint:sqlclosecheck // manual close in loop; defer would accumulate
		if err := rows.Err(); err != nil {
			return totalUpdated, fmt.Errorf("failed iterating messages for backfill: %w", err)
		}

		if len(batch) == 0 {
			break
		}

		for _, r := range batch {
			if !r.prevID.Valid {
				// This is the first message in the session; keep parent_id NULL.
				continue
			}
			result, err := s.db.Exec(
				`UPDATE session_messages SET parent_id = ? WHERE id = ? AND parent_id IS NULL`,
				r.prevID.Int64, r.id,
			)
			if err != nil {
				return totalUpdated, fmt.Errorf("failed to update parent_id for message %d: %w", r.id, err)
			}
			n, _ := result.RowsAffected()
			totalUpdated += int(n)
		}

		// If we got fewer than batchSize rows, we're done with this session.
		if len(batch) < batchSize {
			break
		}
	}

	return totalUpdated, nil
}

// CreateSession performs the atomic C-A2 session create: ONE INSERT carries
// id, conversation id, name, description, description_user_set, origin,
// fixed-width UTC created_at/last_activity, project fields, detection
// context and goal. Origin is validated against the enum; an invalid value
// errors and inserts nothing. Empty Name becomes "default"; an empty ID
// mints session-<16hex>. CreateConversationID (or an empty ID) mints
// conv-<16hex>; otherwise conversation_id reuses ID (Ensure-style).
func (s *SQLiteStore) CreateSession(ctx context.Context, p CreateParams) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.insertSessionLocked(p, "")
	if err != nil {
		return Session{}, err
	}
	s.logger.Info("Session created", "id", sess.ID, "name", sess.Name, "origin", sess.Origin)
	return sess, nil
}

// insertSessionLocked writes one complete sessions row. Callers hold s.mu.
// Shared by CreateSession and CreateForOwner so every create-time field has
// a single atomic writer.
func (s *SQLiteStore) insertSessionLocked(p CreateParams, ownerID string) (Session, error) {
	if err := validateCreateOrigin(p.Origin); err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}

	id := p.ID
	if id == "" {
		id = sid.Generate("session-")
	}
	convID := id
	if p.CreateConversationID || p.ID == "" {
		convID = sid.Generate("conv-")
	}
	name := p.Name
	if name == "" {
		name = "default"
	}
	created := p.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	ts := recencyTime(created)
	storedTime := created.UTC()
	if parsed, err := migrate.ParseIsoTime(ts); err == nil {
		storedTime = parsed
	}

	detectionJSON := ""
	var dcPtr *DetectionContext
	if !p.DetectionContext.isZero() {
		b, err := json.Marshal(p.DetectionContext)
		if err != nil {
			return Session{}, fmt.Errorf("failed to encode detection context: %w", err)
		}
		detectionJSON = string(b)
		dc := p.DetectionContext
		dcPtr = &dc
	}

	_, err := s.db.Exec(`
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, description_user_set, leaf_message_id, project_id, project_path, no_fence, owner_id, detection_context, goal_id, schema_version, origin)
		VALUES (?, ?, ?, ?, ?, '[]', '[]', ?, ?, NULL, ?, ?, false, ?, ?, ?, ?, ?)`,
		id,
		name,
		convID,
		ts,
		ts,
		p.Description,
		p.DescriptionUserSet,
		p.ProjectID,
		p.ProjectPath,
		ownerID,
		detectionJSON,
		p.GoalID,
		SessionFormatVersion,
		p.Origin,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return Session{}, fmt.Errorf("failed to create session: %w", err)
	}

	return Session{
		ID:                 id,
		Name:               name,
		Description:        p.Description,
		DescriptionUserSet: p.DescriptionUserSet,
		ConversationID:     convID,
		CreatedAt:          storedTime,
		LastActivity:       storedTime,
		AttachedClients:    []string{},
		WorkerIDs:          []string{},
		ProjectID:          p.ProjectID,
		ProjectPath:        p.ProjectPath,
		DetectionContext:   dcPtr,
		OwnerID:            ownerID,
		GoalID:             p.GoalID,
		Origin:             p.Origin,
	}, nil
}

// Create creates a new session with the given name.
func (s *SQLiteStore) Create(name string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	id := sid.Generate("session-")
	convID := sid.Generate("conv-")

	session := &Session{
		ID:              id,
		Name:            name,
		ConversationID:  convID,
		CreatedAt:       now,
		LastActivity:    now,
		AttachedClients: []string{},
		WorkerIDs:       []string{},
	}

	attachedJSON, _ := json.Marshal(session.AttachedClients)
	workersJSON, _ := json.Marshal(session.WorkerIDs)

	_, err := s.db.Exec(`
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, detection_context, schema_version, origin)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', false, '', ?, '')`,
		session.ID,
		session.Name,
		session.ConversationID,
		recencyTime(session.CreatedAt),
		recencyTime(session.LastActivity),
		string(attachedJSON),
		string(workersJSON),
		session.Description,
		SessionFormatVersion,
	) //nolint:mutexio // mutex serializes sqlite connection access

	if err != nil {
		s.logger.Error("Failed to create session", "error", err)
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	s.logger.Info("Session created", "id", id, "name", name)
	return session, nil
}

// Ensure returns the session row for id, inserting it through the same
// column list as Create when the row is missing. conversation_id equals id
// so the standing employee session is one identity for both lookup keys.
// A concurrent insert that loses the unique race re-reads the winner.
func (s *SQLiteStore) Ensure(id, name string) (*Session, error) {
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

	if existing := s.getByColumnUnsafe("id", id); existing != nil {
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
	attachedJSON, err := json.Marshal(sess.AttachedClients)
	if err != nil {
		return nil, fmt.Errorf("failed to encode attached clients: %w", err)
	}
	workersJSON, err := json.Marshal(sess.WorkerIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to encode worker ids: %w", err)
	}

	_, err = s.db.Exec(`
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, detection_context, schema_version, origin)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', false, '', ?, '')`,
		sess.ID,
		sess.Name,
		sess.ConversationID,
		recencyTime(sess.CreatedAt),
		recencyTime(sess.LastActivity),
		string(attachedJSON),
		string(workersJSON),
		sess.Description,
		SessionFormatVersion,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			if existing := s.getByColumnUnsafe("id", id); existing != nil {
				return existing, nil
			}
		}
		s.logger.Error("Failed to ensure session", "id", id, "error", err)
		return nil, fmt.Errorf("failed to ensure session: %w", err)
	}

	s.logger.Info("Session ensured", "id", id, "name", name)
	return sess, nil
}

// CreateForOwner creates a new session stamped with an owner (multi-user
// mode). An empty OwnerID produces the same result as Create. The insert
// rides the shared atomic C-A2 author (insertSessionLocked), so project,
// detection context, description and origin land in the same single INSERT.
func (s *SQLiteStore) CreateForOwner(ctx context.Context, req CreateForOwnerRequest) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.insertSessionLocked(CreateParams{
		Name:                 req.Name,
		Description:          req.Description,
		DescriptionUserSet:   req.DescriptionUserSet,
		Origin:               req.Origin,
		ProjectID:            req.ProjectID,
		ProjectPath:          req.ProjectPath,
		DetectionContext:     req.DetectionContext,
		CreateConversationID: true,
	}, req.OwnerID)
	if err != nil {
		return nil, err
	}
	s.logger.Info("Session created", "id", sess.ID, "name", sess.Name, "owner_id", req.OwnerID)
	return &sess, nil
}

// ListForViewer returns sessions visible to viewer. A nil viewer is
// unfiltered (legacy behavior); a viewer with a UserID also sees unowned
// sessions so pre-multiuser data remains reachable.
func (s *SQLiteStore) ListForViewer(ctx context.Context, viewer *Viewer) ([]*Session, error) {
	if viewer == nil || viewer.UserID == "" {
		return s.List()
	}
	filtered, err := OwnedListFallback(ctx, Store(s), viewer)
	if err != nil {
		return nil, err
	}
	return filtered, nil
}

// GetForViewer returns the session with id if it exists and is visible to
// viewer; otherwise nil.
func (s *SQLiteStore) GetForViewer(_ context.Context, viewer *Viewer, id string) *Session {
	sess := s.Get(id)
	if !VisibleTo(sess, viewer) {
		return nil
	}
	return sess
}

// Get retrieves a session by ID.
func (s *SQLiteStore) Get(id string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.getByColumn("id", id)
}

// GetByConversationID retrieves a session by its conversation ID.
func (s *SQLiteStore) GetByConversationID(conversationID string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.getByColumn("conversation_id", conversationID)
}

// GetMostRecent returns the most recently active session under the
// ALIGNED RESTORE POLICY (bughunt wave2, finding 4; mirrors the GUI's
// findMostRecentSessionWithHistory → findReusableEmptySession chain from
// commit b7a20820): prefer the most recent NON-ARCHIVED session WITH
// history (leaf_message_id set), fall back to the most recent
// non-archived session when nothing has history, and NEVER return an
// archived session (the TUI auto-resume used to bind a soft-archived or
// empty leftover session the GUI would skip). Nil when no non-archived
// session exists — callers fall back to session creation.
func (s *SQLiteStore) GetMostRecent() *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	row := s.db.QueryRow(`
		SELECT id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, archived, worktree_id, worktree_path, owner_id, foreground, last_user_message_at, detection_context, goal_id, employee_id, plan_mode, description_user_set, origin, parent_session_id, parent_kind, parent_message_id, end_reason
		FROM sessions
		WHERE archived = 0
		ORDER BY (leaf_message_id IS NOT NULL) DESC, last_activity DESC
		LIMIT 1`) //nolint:mutexio // mutex serializes sqlite connection access

	return s.scanSession(row)
}

func (s *SQLiteStore) getByColumn(column, value string) *Session {
	// #nosec G201 -- column name is hardcoded at call sites, not user input
	//nolint:gosec // column name is hardcoded at call sites, not user input
	query := fmt.Sprintf(`
		SELECT id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, archived, worktree_id, worktree_path, owner_id, foreground, last_user_message_at, detection_context, goal_id, employee_id, plan_mode, description_user_set, origin, parent_session_id, parent_kind, parent_message_id, end_reason
		FROM sessions
		WHERE %s = ?`, column)

	row := s.db.QueryRow(query, value)
	return s.scanSession(row)
}

func (s *SQLiteStore) scanSession(row *sql.Row) *Session {
	sess := s.scanSessionRow(func(dest ...any) error {
		return row.Scan(dest...)
	})
	if sess == nil {
		return nil
	}
	return sess
}

// scanSessionRow scans one sessions row via the provided scan function and
// materializes a Session. Shared by scanSession (single row) and
// scanSessionRows (List) so column order cannot drift between them.
func (s *SQLiteStore) scanSessionRow(scan func(dest ...any) error) *Session {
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
		if !errors.Is(err, sql.ErrNoRows) {
			s.logger.Error("Failed to scan session", "error", err)
		}
		return nil
	}

	session := &Session{
		ID:                 id,
		Name:               name,
		ConversationID:     convID,
		NoFence:            noFence,
		Archived:           archived,
		Foreground:         foreground,
		DescriptionUserSet: descriptionUserSet,
	}

	if description.Valid {
		session.Description = description.String
	}
	if leafMessageID.Valid {
		session.LeafMessageID = &leafMessageID.Int64
	}
	if projectID.Valid {
		session.ProjectID = projectID.String
	}
	if projectPath.Valid {
		session.ProjectPath = projectPath.String
	}
	if worktreeID.Valid {
		session.WorktreeID = worktreeID.String
	}
	if worktreePath.Valid {
		session.WorktreePath = worktreePath.String
	}
	if ownerID.Valid {
		session.OwnerID = ownerID.String
	}
	if lastUserMessageAt.Valid && lastUserMessageAt.String != "" {
		if t, err := time.Parse(time.RFC3339, lastUserMessageAt.String); err == nil {
			session.LastUserMessageAt = t
		}
	}
	if detectionContextJSON.Valid && detectionContextJSON.String != "" {
		var dc DetectionContext
		if err := json.Unmarshal([]byte(detectionContextJSON.String), &dc); err == nil {
			session.DetectionContext = &dc
		}
	}
	if goalID.Valid {
		session.GoalID = goalID.String
	}
	if employeeID.Valid {
		session.EmployeeID = employeeID.String
	}
	if origin.Valid {
		session.Origin = origin.String
	}
	if parentSessionID.Valid {
		session.ParentSessionID = parentSessionID.String
	}
	if parentKind.Valid {
		session.ParentKind = parentKind.String
	}
	if parentMessageID.Valid {
		session.ParentMessageID = parentMessageID.Int64
	}
	if endReason.Valid {
		session.EndReason = endReason.String
	}
	session.PlanMode = planMode

	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		session.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339, lastActivity); err == nil {
		session.LastActivity = t
	}

	if err := json.Unmarshal([]byte(attachedJSON), &session.AttachedClients); err != nil {
		s.logger.Warn("Failed to unmarshal session attached_clients JSON", "id", id, "error", err)
	}
	if err := json.Unmarshal([]byte(workersJSON), &session.WorkerIDs); err != nil {
		s.logger.Warn("Failed to unmarshal session worker_ids JSON", "id", id, "error", err)
	}

	return session
}

// List returns all sessions ordered by archived status and last activity.
// Legacy identity: List() == ListFiltered(nil) (session-origin-views C2).
func (s *SQLiteStore) List() ([]*Session, error) {
	return s.ListFiltered(nil)
}

// ListFiltered returns sessions whose origin is in originAny, in the exact
// order List orders them (ORDER BY archived ASC, last_activity DESC —
// untouched; the filter is appended to the WHERE clause, never to the
// ORDER BY). An empty or nil originAny lists EVERYTHING (C2: absent filter
// = ALL). Every row carries the C3 agents projection: one grouped
// SELECT DISTINCT over session_messages fans agent ids onto all rows at
// once — never a per-row query.
func (s *SQLiteStore) ListFiltered(originAny []string) ([]*Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `
		SELECT s.id, s.name, s.conversation_id, s.created_at, s.last_activity, s.attached_clients, s.worker_ids, s.description, s.leaf_message_id, s.project_id, s.project_path, s.no_fence, s.archived, s.worktree_id, s.worktree_path, s.owner_id, s.foreground, s.last_user_message_at, s.detection_context, s.goal_id, s.employee_id, s.plan_mode, s.description_user_set, s.origin, s.parent_session_id, s.parent_kind, s.parent_message_id, s.end_reason
		FROM sessions s`
	var args []any
	if len(originAny) > 0 {
		placeholders := make([]string, 0, len(originAny))
		for _, o := range originAny {
			placeholders = append(placeholders, "?")
			args = append(args, o)
		}
		// #nosec G201,G202 -- placeholders are generated, values are bound
		query += " WHERE s.origin IN (" + strings.Join(placeholders, ",") + ")"
	}
	query += " ORDER BY s.archived ASC, s.last_activity DESC"

	rows, err := s.db.Query(query, args...) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		s.logger.Error("Failed to list sessions", "error", err)
		return nil, fmt.Errorf("failed to list sessions: %w", err)
	}
	defer rows.Close()

	sessions := s.scanSessionRows(rows)
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate sessions: %w", err)
	}

	// C3 agents projection: ONE grouped query fans distinct agent ids
	// onto every row (never per-row). Sessions with no agent-tagged
	// messages get an empty (non-nil) slice so the JSON key always
	// marshals.
	agents, err := s.agentsBySessionLocked()
	if err != nil {
		return nil, err
	}
	for _, sess := range sessions {
		list := agents[sess.ID]
		if list == nil {
			list = []string{}
		}
		sess.Agents = list
	}

	// message_count projection (issue #283): ONE grouped aggregate fans
	// the persisted COUNT(*) onto every row, exactly like the agents
	// projection above — never one count query per session. Sessions
	// with no messages are absent from the map and report 0.
	counts, err := s.messageCountsBySessionLocked()
	if err != nil {
		return nil, err
	}
	for _, sess := range sessions {
		n := counts[sess.ID]
		sess.MessageCount = &n
	}
	return sessions, nil
}

// agentsBySessionLocked runs the single grouped DISTINCT query over
// session_messages and returns sessionID -> sorted distinct agent ids.
// Caller holds s.mu (read or write — the query is read-only).
func (s *SQLiteStore) agentsBySessionLocked() (map[string][]string, error) {
	rows, err := s.db.Query(`
		SELECT DISTINCT session_id, agent_id FROM session_messages
		WHERE agent_id != ''
		ORDER BY session_id ASC, agent_id ASC`) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		s.logger.Error("Failed to project session agents", "error", err)
		return nil, fmt.Errorf("failed to project session agents: %w", err)
	}
	defer rows.Close()

	agents := make(map[string][]string)
	for rows.Next() {
		var sessionID, agentID string
		if err := rows.Scan(&sessionID, &agentID); err != nil {
			return nil, fmt.Errorf("failed to scan session agent row: %w", err)
		}
		agents[sessionID] = append(agents[sessionID], agentID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate session agent rows: %w", err)
	}
	return agents, nil
}

// messageCountsBySessionLocked runs the single grouped aggregate over
// session_messages and returns sessionID -> persisted message count
// (COUNT(*) — the same total GET /api/v1/sessions/{id}/messages reports
// via GetMessageCount). One query serves the whole listing; sessions with
// no messages are simply absent from the map. Caller holds s.mu (read or
// write — the query is read-only).
func (s *SQLiteStore) messageCountsBySessionLocked() (map[string]int, error) {
	rows, err := s.db.Query(`
		SELECT session_id, COUNT(*) FROM session_messages
		GROUP BY session_id`) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		s.logger.Error("Failed to project session message counts", "error", err)
		return nil, fmt.Errorf("failed to project session message counts: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var sessionID string
		var count int
		if err := rows.Scan(&sessionID, &count); err != nil {
			return nil, fmt.Errorf("failed to scan session message count row: %w", err)
		}
		counts[sessionID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate session message count rows: %w", err)
	}
	return counts, nil
}

func (s *SQLiteStore) scanSessionRows(rows *sql.Rows) []*Session {
	var sessions []*Session
	for rows.Next() {
		sess := s.scanSessionRow(rows.Scan)
		if sess == nil {
			s.logger.Error("Failed to scan session row")
			continue
		}
		sessions = append(sessions, sess)
	}

	return sessions
}

// Delete removes a session by ID.
func (s *SQLiteStore) Delete(id string) bool {
	s.mu.Lock()
	// Capture the alternate identity (conversation_id) UNDER THE LOCK and
	// BEFORE the row is gone: the lifecycle hook fires after the DELETE,
	// so a hook that resolves identity via a post-delete store Get sees
	// nothing (delete-path teardown identity resolution defect). Best
	// effort: a query error only loses the alternate id, never the delete.
	var conversationID string
	if err := s.db.QueryRow("SELECT conversation_id FROM sessions WHERE id = ?", id).Scan(&conversationID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		s.logger.Debug("Delete: conversation_id capture failed (teardown alternate identity unavailable)", "id", id, "error", err)
	}
	// DeleteSession removes that session's collection membership rows;
	// collections themselves always survive session deletion (C1). The
	// membership table has no cascading FK, so it is cleared here, ahead of
	// the aggregate delete that handles the other non-cascading side tables.
	s.deleteSessionCollectionMemberships(id)
	rows, err := s.deleteAggregateLocked(id)
	if err != nil {
		s.mu.Unlock()
		s.logger.Error("Failed to delete session", "id", id, "error", err)
		return false
	}
	if rows == 0 {
		s.mu.Unlock()
		return false
	}
	// Collect the hook fire under the lock; invoke AFTER unlock (repo
	// invariant: never hold a mutex across the hook call). The fire
	// carries the pre-delete-captured conversation id.
	fires := s.collectLockedWithAlternate(s.logger, SessionEventDelete, id, conversationID)
	em := s.storageEvents
	s.mu.Unlock()

	s.logger.Info("Session deleted", "id", id)
	fireLifecycle(s.logger, fires...)
	// Post-commit tombstone (contract S4): delete carries NO value.
	if em != nil {
		em.Publish("session.store", storage.RecordChanged{
			Store: "session",
			Key:   id,
			Op:    storage.ChangeOpDelete,
		})
	}
	return true
}

// deleteAggregateLocked deletes a session row AND the side-table rows that
// carry no cascading foreign key to it, returning the number of sessions rows
// removed. Caller holds s.mu.
//
// Parity with the archive rollover path (archive.deleteAggregateTx): before
// this fix the plain Delete removed only the sessions row, so
// session_message_vectors (a vec0 table with no FK), session_projection_cache,
// session_message_edges, designation_history and session_turn_leases survived
// a deleted session forever. Leaked vectors are not just bloat: the KNN query
// applies k to the vector table BEFORE the join with session_messages, so
// orphan vectors consume result slots and shrink semantic-search recall.
//
// Message-keyed rows are deleted first, while session_messages rows are still
// addressable; the sessions delete then cascades messages, tool calls, threads
// and the FTS mirrors through the existing FKs and triggers.
func (s *SQLiteStore) deleteAggregateLocked(id string) (int64, error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("begin delete tx: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access
			s.logger.Warn("delete session: rollback failed", "id", id, "error", rbErr)
		}
	}()

	stmts := []struct {
		table string
		query string
	}{
		{"session_message_vectors", `DELETE FROM session_message_vectors WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`},
		{"session_projection_cache", `DELETE FROM session_projection_cache WHERE session_id = ?`},
		{"session_message_edges", `DELETE FROM session_message_edges WHERE session_id = ?`},
		{"designation_history", `DELETE FROM designation_history WHERE session_id = ?`},
		{"session_turn_leases", `DELETE FROM session_turn_leases WHERE session_id = ?`},
	}
	for _, st := range stmts {
		ok, err := sessionTableExistsTx(ctx, tx, st.table)
		if err != nil {
			return 0, fmt.Errorf("delete session: probe %s: %w", st.table, err)
		}
		if !ok {
			// Optional side tables (vec0 vectors, lazily-created edges) may not
			// exist in this database at all.
			continue
		}
		if _, err := tx.ExecContext(ctx, st.query, id); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return 0, fmt.Errorf("delete session: clear %s: %w", st.table, err)
		}
	}

	result, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", id) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("delete sessions row: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete sessions row: rows affected: %w", err)
	}
	if rows == 0 {
		return 0, nil
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return 0, fmt.Errorf("commit delete tx: %w", err)
	}
	committed = true
	return rows, nil
}

// sessionTableExistsTx reports whether table exists in the connection's
// schema. vec0 virtual tables and lazily-created side tables are optional, so
// the aggregate delete must skip rather than fail on their absence.
func sessionTableExistsTx(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var name string
	err := tx.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return name == table, nil
}

// Attach adds a client to a session.
func (s *SQLiteStore) Attach(sessionID, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	// Check if already attached
	if slices.Contains(session.AttachedClients, clientID) {
		return nil
	}

	session.AttachedClients = append(session.AttachedClients, clientID)
	return s.updateSession(session)
}

// Detach removes a client from a session.
// MEM-9 FIX: verify session still exists before returning success when client was not found.
// Without this check, if the row is deleted between getByColumnUnsafe and here,
// the call silently succeeds (no-op) instead of returning an error.
func (s *SQLiteStore) Detach(sessionID, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	found := false
	for i, c := range session.AttachedClients {
		if c == clientID {
			session.AttachedClients = append(session.AttachedClients[:i], session.AttachedClients[i+1:]...)
			found = true
			break
		}
	}

	if err := s.updateSession(session); err != nil {
		return err
	}
	if !found {
		// MEM-9 FIX: row existed before but may have been deleted concurrently;
		// updateSession already returned error if so. If we get here with !found,
		// the row existed but nothing changed. Log and return nil for idempotency
		// (the common case for double-detach).
		s.logger.Debug("Detach: client not found in session", "session", sessionID, "client", clientID)
	}
	return nil
}

// UpdateActivity updates the last activity timestamp for a session.
func (s *SQLiteStore) UpdateActivity(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := nowRecency()
	_, err := s.db.Exec("UPDATE sessions SET last_activity = ? WHERE id = ?", now, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		s.logger.Error("Failed to update session activity", "id", sessionID, "error", err)
		return fmt.Errorf("failed to update session activity: %w", err)
	}
	return nil
}

// AddWorker adds a worker ID to a session.
func (s *SQLiteStore) AddWorker(sessionID, workerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	// Check if already present
	if slices.Contains(session.WorkerIDs, workerID) {
		return nil
	}

	session.WorkerIDs = append(session.WorkerIDs, workerID)
	return s.updateSession(session)
}

// RemoveWorker removes a worker ID from a session.
// MEM-9 FIX: verify session still exists before returning when worker not found.
// Without this check, if the row is deleted between getByColumnUnsafe and here,
// the call silently succeeds (no-op) instead of returning an error.
func (s *SQLiteStore) RemoveWorker(sessionID, workerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	found := false
	for i, w := range session.WorkerIDs {
		if w == workerID {
			session.WorkerIDs = append(session.WorkerIDs[:i], session.WorkerIDs[i+1:]...)
			found = true
			break
		}
	}

	if err := s.updateSession(session); err != nil {
		return err
	}
	if !found {
		s.logger.Debug("RemoveWorker: worker not found in session", "session", sessionID, "worker", workerID)
	}
	return nil
}

// SaveMessages batch-inserts messages for a session in a transaction.
// When a TurnGossipPublisher is wired (cluster sync), each successfully
// committed message is also broadcast to peers via PublishTurn. Publication
// is non-blocking and happens after the mutex is released so the session
// store never holds its lock on cluster I/O (CLAUDE.md mutex-scope rule).
func (s *SQLiteStore) SaveMessages(sessionID string, messages []Message) error {
	s.mu.Lock()

	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()

	// C4 (03-context/01): guarantee the sessions row inside the SAME tx as
	// the inserts, so conversation-only writers never hit the sessions(id)
	// foreign key (787) and existing sessions are untouched (no-op probe).
	if err := s.ensureSessionRowInTx(tx, sessionID); err != nil {
		s.mu.Unlock()
		return err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	// Track the content actually written so gossip publication mirrors
	// what's in the local DB (search-content for multimodal messages).
	written := make([]Message, 0, len(messages))
	var newest time.Time
	for _, msg := range messages {
		var entryType, branchID string
		if msg.EntryType != "" {
			entryType = msg.EntryType
		} else {
			entryType = KeyMessage
		}
		if msg.BranchID != "" {
			branchID = msg.BranchID
		} else {
			branchID = BranchMain
		}

		var partsJSON any
		// searchContent is what the FTS5 trigger indexes and what
		// GetMessages will later return as msg.Content. For text-only
		// messages it is identical to msg.Content. For multimodal
		// messages (image-only or text+image), ContentFromParts
		// synthesizes a searchable body that includes any cached vision
		// descriptions, so FTS5 can find image-only messages by their
		// description. See H3 fix and internal/llm/content_parts.go.
		searchContent := msg.Content
		if len(msg.Parts) > 0 {
			partsJSON, err = json.Marshal(msg.Parts)
			if err != nil {
				s.mu.Unlock()
				return fmt.Errorf("failed to marshal message parts: %w", err)
			}
			partsText := llm.ContentFromParts(msg.Parts, true)
			if searchContent == "" {
				searchContent = partsText
			} else if partsText != "" {
				searchContent = searchContent + "\n" + partsText
			}
		}

		_, err := stmt.Exec(sessionID, msg.Role, searchContent, msg.Reasoning, messageTimestamp(msg.Timestamp),
			msg.ParentID, entryType, branchID, msg.Model, msg.AgentID, msg.Name, msg.ToolCallID, partsJSON, metadataJSON(msg)) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			s.mu.Unlock()
			return fmt.Errorf("failed to insert message: %w", err)
		}
		if msg.Timestamp.After(newest) {
			newest = msg.Timestamp
		}
		written = append(written, Message{
			Role:      msg.Role,
			Content:   searchContent,
			Reasoning: msg.Reasoning,
			Timestamp: msg.Timestamp,
		})
	}

	// GC1/C-A1: chat activity advances the session's recency column in
	// the SAME transaction as the message rows (max of prior and newest).
	if err := bumpLastActivityInTx(tx, sessionID, newest); err != nil {
		s.mu.Unlock()
		return err
	}

	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to commit message batch: %w", err)
	}

	// Snapshot the publisher under the lock, release, then publish.
	pub := s.turnGossip
	reg := s.projections
	em := s.storageEvents
	s.mu.Unlock()

	// Post-commit record-change events (contract S4, leaf 03/04): one put
	// per committed message, carrying the NEW snapshot; strictly after the
	// commit, outside the lock, best-effort.
	if em != nil {
		for _, msg := range written {
			snap, mErr := json.Marshal(msg)
			if mErr != nil {
				continue // best-effort: an unmarshalable snapshot skips the event
			}
			em.Publish("session.store", storage.RecordChanged{
				Store: "session_messages",
				Key:   sessionID,
				Op:    storage.ChangeOpPut,
				Value: snap,
			})
		}
	}

	// Post-commit projection fold (contract S2, leaf 03/02): best-effort,
	// outside the store lock; a fold failure never fails the save.
	if reg != nil {
		for _, msg := range written {
			msg.SessionID = sessionID
			reg.OnAppend(sessionID, msg)
		}
	}

	if pub == nil {
		return nil
	}
	for _, msg := range written {
		// Generate a stable-enough turn ID from sessionID + role +
		// timestamp. The session_messages row has an autoincrement ID
		// but it isn't available here without a lastInsertRow capture
		// per message — gossip consumers treat TurnID as idempotency
		// key, so session+role+ns precision suffices.
		turnID := sessionID + ":" + msg.Role + ":" + msg.Timestamp.UTC().Format(time.RFC3339Nano)
		if perr := pub.PublishTurn(sessionID, turnID, msg.Role, msg.Content, msg.Timestamp); perr != nil {
			slog.Debug("session store: turn gossip publish failed (non-fatal)",
				"session_id", sessionID, "role", msg.Role, "error", perr)
		}
	}
	return nil
}

// SaveMessagesWithToolCalls persists an exchange and its tool calls in ONE
// transaction (tool-call persistence leaf, wiring-gap-remediation 05).
// messages insert exactly as SaveMessages; toolCalls is keyed by the INDEX
// of the messages entry whose row the calls attach to - the map keys are
// resolved to the inserted autoincrement IDs inside the same tx, so a
// crash cannot leave tool calls pointing at a message row that never
// committed (or vice versa). An empty map degrades to plain SaveMessages.
func (s *SQLiteStore) SaveMessagesWithToolCalls(sessionID string, messages []Message, toolCalls map[int][]ToolCall) error {
	if len(toolCalls) == 0 {
		return s.SaveMessages(sessionID, messages)
	}

	s.mu.Lock()

	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()

	// C4 (03-context/01): same sessions-row guarantee as SaveMessages -
	// the FK 787 gate applies identically to tool-call-bearing writes.
	if err := s.ensureSessionRowInTx(tx, sessionID); err != nil {
		s.mu.Unlock()
		return err
	}

	msgStmt, err := tx.Prepare(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer msgStmt.Close()

	tcStmt, err := tx.Prepare(`
		INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to prepare tool call insert: %w", err)
	}
	defer tcStmt.Close()

	var newest time.Time
	for i, msg := range messages {
		var entryType, branchID string
		if msg.EntryType != "" {
			entryType = msg.EntryType
		} else {
			entryType = KeyMessage
		}
		if msg.BranchID != "" {
			branchID = msg.BranchID
		} else {
			branchID = BranchMain
		}

		var partsJSON any
		searchContent := msg.Content
		if len(msg.Parts) > 0 {
			partsJSON, err = json.Marshal(msg.Parts)
			if err != nil {
				s.mu.Unlock()
				return fmt.Errorf("failed to marshal message parts: %w", err)
			}
			partsText := llm.ContentFromParts(msg.Parts, true)
			if searchContent == "" {
				searchContent = partsText
			} else if partsText != "" {
				searchContent = searchContent + "\n" + partsText
			}
		}

		res, err := msgStmt.Exec(sessionID, msg.Role, searchContent, msg.Reasoning, messageTimestamp(msg.Timestamp),
			msg.ParentID, entryType, branchID, msg.Model, msg.AgentID, msg.Name, msg.ToolCallID, partsJSON, metadataJSON(msg)) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			s.mu.Unlock()
			return fmt.Errorf("failed to insert message: %w", err)
		}
		if msg.Timestamp.After(newest) {
			newest = msg.Timestamp
		}
		if tcs, ok := toolCalls[i]; ok && len(tcs) > 0 {
			messageID, idErr := res.LastInsertId()
			if idErr != nil {
				s.mu.Unlock()
				return fmt.Errorf("failed to read inserted message id: %w", idErr)
			}
			for _, tc := range tcs {
				if _, err := tcStmt.Exec(messageID, tc.ToolName, tc.ToolCallID, tc.Arguments, tc.Result, tc.Seq, tc.TraceID, tc.SpanID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
					s.mu.Unlock()
					return fmt.Errorf("failed to insert tool call: %w", err)
				}
			}
		}
	}

	// GC1/C-A1: tool-call-bearing saves bump last_activity exactly like
	// SaveMessages (same transaction, max of prior and newest).
	if err := bumpLastActivityInTx(tx, sessionID, newest); err != nil {
		s.mu.Unlock()
		return err
	}

	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to commit message+tool call batch: %w", err)
	}

	s.mu.Unlock()
	return nil
}

// bumpLastActivityInTx advances sessions.last_activity to max(existing,
// newest) inside the caller's message-insert transaction (GC1/C-A1). Both
// sides are fixed-width migrate.IsoTime stamps, so the comparison is the
// same sound lexical order every recency query relies on; an existing
// newer value is preserved. Zero newest (no timestamped message) is a no-op.
func bumpLastActivityInTx(tx *sql.Tx, sessionID string, newest time.Time) error {
	if sessionID == "" || newest.IsZero() {
		return nil
	}
	stamp := migrate.IsoTime(newest)
	if _, err := tx.Exec(
		`UPDATE sessions SET last_activity = CASE WHEN last_activity < ? THEN ? ELSE last_activity END WHERE id = ?`,
		stamp, stamp, sessionID,
	); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("failed to bump session last_activity: %w", err)
	}
	return nil
}

// backfillMessageTimestamps rewrites legacy session_messages.timestamp
// values to the canonical UTC RFC3339 seconds shape (GC1/C-A1). Only rows
// that do not already match the canonical 20-char 'YYYY-MM-DDTHH:MM:SSZ'
// shape are probed, so re-opening a migrated store is a no-op. Rows that
// cannot be parsed as RFC3339 are logged and left untouched — a malformed
// legacy value must never fail store open.
//
// Issue #491: the full scan runs once, guarded by the
// session_store_meta backfill_message_ts_v1 marker. Once the marker is
// present a reopen skips the scan entirely.
func (s *SQLiteStore) backfillMessageTimestamps(ctx context.Context) error {
	if _, ok, err := s.metaGet(ctx, metaKeyBackfillMessageTS); err != nil {
		return err
	} else if ok {
		return nil
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, timestamp FROM session_messages
		WHERE timestamp NOT GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z'`)
	if err != nil {
		return fmt.Errorf("probe legacy message timestamps: %w", err)
	}
	defer func() {
		if cErr := rows.Close(); cErr != nil {
			s.logger.Warn("close legacy message timestamp rows", "error", cErr)
		}
	}()
	type legacyStamp struct {
		id int64
		ts string
	}
	var pending []legacyStamp
	for rows.Next() {
		var row legacyStamp
		if err := rows.Scan(&row.id, &row.ts); err != nil {
			return fmt.Errorf("scan legacy message timestamp: %w", err)
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate legacy message timestamps: %w", err)
	}
	if len(pending) == 0 {
		// Record the marker only when the table actually holds rows. A
		// brand-new empty store leaves the marker unset so legacy rows
		// seeded into it later (test fixtures / external writers) still
		// get normalized on the next open; any populated store marks on
		// its first pass and skips every subsequent open.
		var hasMessages bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages)`).Scan(&hasMessages); err != nil {
			return fmt.Errorf("probe session_messages for timestamp backfill marker: %w", err)
		}
		if !hasMessages {
			return nil
		}
		return s.metaSet(ctx, metaKeyBackfillMessageTS, "1")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message timestamp backfill: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()
	stmt, err := tx.PrepareContext(ctx, `UPDATE session_messages SET timestamp = ? WHERE id = ?`)
	if err != nil {
		return fmt.Errorf("prepare message timestamp backfill: %w", err)
	}
	defer stmt.Close()
	for _, row := range pending {
		t, perr := migrate.ParseIsoTime(row.ts)
		if perr != nil {
			s.logger.Warn("Skipping unparseable legacy message timestamp",
				"message_id", row.id, "timestamp", row.ts, "error", perr)
			continue
		}
		canonical := messageTimestamp(t)
		if canonical == row.ts {
			continue
		}
		if _, err := stmt.ExecContext(ctx, canonical, row.id); err != nil {
			return fmt.Errorf("normalize message timestamp %d: %w", row.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit message timestamp backfill: %w", err)
	}
	return s.metaSet(ctx, metaKeyBackfillMessageTS, "1")
}

// metadataJSON serializes a message's marker-key side channel for the
// session_messages metadata column. nil/empty map -> SQL NULL (legacy
// rows and legacy writes stay byte-identical).
func metadataJSON(msg Message) any {
	if len(msg.Metadata) == 0 {
		return nil
	}
	b, err := json.Marshal(msg.Metadata)
	if err != nil {
		return nil
	}
	return string(b)
}

// scanMetadataJSON decodes the metadata column into the Message side
// channel. NULL and empty columns leave it nil.
func scanMetadataJSON(raw sql.NullString) map[string]string {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw.String), &m); err != nil {
		return nil
	}
	return m
}

// GetMessages retrieves messages for a session with pagination, ordered by id.
func (s *SQLiteStore) GetMessages(sessionID string, offset, limit int) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT id, session_id, role, content, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata, reasoning
		FROM session_messages
		WHERE session_id = ?
		ORDER BY id
		LIMIT ? OFFSET ?`, sessionID, limit, offset) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query messages: %w", err)
	}
	defer rows.Close()

	var messages []Message
	for rows.Next() {
		var msg Message
		var ts string
		var parentID sql.NullInt64
		var entryType, branchID, model, agentID, name, toolCallID, partsJSON, metadataCol, reasoningCol sql.NullString
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &ts, &parentID, &entryType, &branchID, &model, &agentID, &name, &toolCallID, &partsJSON, &metadataCol, &reasoningCol); err != nil {
			return nil, fmt.Errorf("failed to scan message: %w", err)
		}
		msg.Metadata = scanMetadataJSON(metadataCol)
		if reasoningCol.Valid {
			msg.Reasoning = reasoningCol.String
		}
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			msg.Timestamp = t
		}
		if parentID.Valid {
			msg.ParentID = &parentID.Int64
		}
		if entryType.Valid {
			msg.EntryType = entryType.String
		}
		if branchID.Valid {
			msg.BranchID = branchID.String
		}
		if model.Valid {
			msg.Model = model.String
		}
		if agentID.Valid {
			msg.AgentID = agentID.String
		}
		if name.Valid {
			msg.Name = name.String
		}
		if toolCallID.Valid {
			msg.ToolCallID = toolCallID.String
		}
		if partsJSON.Valid && partsJSON.String != "" {
			if err := json.Unmarshal([]byte(partsJSON.String), &msg.Parts); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
				s.logger.Debug("failed to unmarshal parts", "error", err)
			}
		}
		messages = append(messages, msg)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating session messages: %w", err)
	}

	return messages, nil
}

// GetMessageCount returns the number of messages in a session.
func (s *SQLiteStore) GetMessageCount(sessionID string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var count int
	err := s.db.QueryRow("SELECT COUNT(*) FROM session_messages WHERE session_id = ?", sessionID).Scan(&count) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to count messages: %w", err)
	}
	return count, nil
}

// ClearMessages removes all messages for a session and resets the leaf
// pointer. The session row itself is preserved. FTS cleanup is handled
// automatically by the session_messages_ad_fts trigger.
func (s *SQLiteStore) ClearMessages(sessionID string) error {
	// DB work runs under the lock (one sqlite connection, serialized);
	// the storage-event publish runs AFTER the lock is released — it is
	// I/O on a separate channel and must never run under the mutex
	// (mutexio rule; contract S4: events follow durable commits). The
	// emitter is snapshotted inside the locked helper and handed out.
	em, err := s.clearMessagesLocked(sessionID)
	if err != nil {
		return err
	}
	if em != nil {
		em.Publish("session.store", storage.RecordChanged{
			Store: "session_messages",
			Key:   sessionID,
			Op:    storage.ChangeOpDelete,
		})
	}
	return nil
}

// clearMessagesLocked performs the DELETE + leaf reset + thread cleanup
// under the store mutex and returns the storage-event emitter to publish
// to after the unlock (nil emitter when the clear failed or the emitter
// is unset, so no event fires on a failed commit).
func (s *SQLiteStore) clearMessagesLocked(sessionID string) (*storage.ChangeEmitter, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return nil, fmt.Errorf("session not found: %s", sessionID)
	}

	_, err := s.db.Exec("DELETE FROM session_messages WHERE session_id = ?", sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to clear messages: %w", err)
	}

	// Reset the leaf pointer so the next message starts a fresh tree.
	_, err = s.db.Exec("UPDATE sessions SET leaf_message_id = NULL WHERE id = ?", sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to reset leaf pointer: %w", err)
	}

	// Delete all threads for this session so stale thread state doesn't
	// linger after a reset.
	_, err = s.db.Exec("DELETE FROM session_threads WHERE session_id = ?", sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to delete threads: %w", err)
	}

	s.logger.Info("Session messages cleared", "id", sessionID)
	return s.storageEvents, nil
}

// UpdateDescription updates a session's description. This is the USER
// rename lane: it stamps description_user_set so auto-namers never
// overwrite the user's choice (see UpdateDescriptionAuto).
func (s *SQLiteStore) UpdateDescription(sessionID, description string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec("UPDATE sessions SET description = ?, description_user_set = 1 WHERE id = ?", description, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to update description: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// UpdateDescriptionAuto is the auto-namer lane: it writes the description
// only when description_user_set is 0. The WHERE guard makes the check and
// the write ONE statement, so a user rename landing between an auto-namer's
// read and write can never be clobbered. Returns (false, nil) when a
// user-set description is preserved.
func (s *SQLiteStore) UpdateDescriptionAuto(sessionID, description string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec("UPDATE sessions SET description = ? WHERE id = ? AND description_user_set = 0", description, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return false, fmt.Errorf("failed to update description: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read rows affected: %w", err)
	}
	if rows > 0 {
		return true, nil
	}
	// Zero rows: either the session is gone or its description is user-set.
	// Distinguish so callers keep the legacy missing-session error.
	var exists int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE id = ?", sessionID).Scan(&exists); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return false, fmt.Errorf("failed to check session existence: %w", err)
	}
	if exists == 0 {
		return false, fmt.Errorf("session not found: %s", sessionID)
	}
	return false, nil
}

// UpdateName updates a session's name.
func (s *SQLiteStore) UpdateName(sessionID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec("UPDATE sessions SET name = ? WHERE id = ?", name, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to update name: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// Archive sets the archived flag on a session. Pass archived=true to archive,
// false to unarchive. Returns an error if the session doesn't exist or the
// update fails. Error message contains "not found" when no row matches.
// Archiving (teardown) fires the SessionLifecycleHook with SessionEventArchive
// outside the store lock; unarchiving does not fire the hook.
func (s *SQLiteStore) Archive(sessionID string, archived bool) error {
	s.mu.Lock()

	// C-G1 archive writer: record end_reason=archive in the same statement,
	// only when the session has no reason yet (never overwrite a prior close
	// path's reason — leaf 01 note).
	result, err := s.db.Exec(`UPDATE sessions SET archived = ?, end_reason = CASE WHEN ? = 1 AND end_reason = '' THEN ? ELSE end_reason END WHERE id = ?`, archived, archived, EndReasonArchive, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("failed to update archived flag: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		s.mu.Unlock()
		return fmt.Errorf("session not found: %s", sessionID)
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

// UpdateDesignation sets the session's designation status.
//
// F-5 (bughunt F report): the designation timestamps use nowRecency() —
// the same fixed-width migrate.IsoTime writer as every other
// sessions-table stamp (issue #173) — not whole-second time.RFC3339,
// which wrote a second timestamp vocabulary into the sessions row
// (ties inside one wall second and lexical mismatches against the
// fixed-width shape). Legacy designation_* rows are padded by the
// migrate() fixed-width backfill (GC1/C-A1); readers stay lenient.
func (s *SQLiteStore) UpdateDesignation(sessionID string, status DesignationStatus, reason, priority string) error {
	s.mu.Lock()

	now := nowRecency()

	// First check if the session has an existing designation
	var existingStatus string
	err := s.db.QueryRow("SELECT designation_status FROM sessions WHERE id = ?", sessionID).Scan(&existingStatus) //nolint:mutexio
	if err != nil {
		s.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("session not found: %s", sessionID)
		}
		return fmt.Errorf("failed to check existing designation: %w", err)
	}

	// Determine CreatedAt - use existing if updating, otherwise now
	createdAt := now
	if existingStatus != "" && existingStatus != "none" {
		var existingCreatedAt sql.NullString
		err := s.db.QueryRow("SELECT designation_created_at FROM sessions WHERE id = ?", sessionID).Scan(&existingCreatedAt) //nolint:mutexio
		if err == nil && existingCreatedAt.Valid {
			createdAt = existingCreatedAt.String
		}
	}

	result, err := s.db.Exec(`
		UPDATE sessions SET
			designation_status = ?,
			designation_reason = ?,
			designation_priority = ?,
			designation_updated_at = ?,
			designation_created_at = ?
		WHERE id = ?`, //nolint:mutexio
		status, reason, priority, now, createdAt, sessionID)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("failed to update designation: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}

	// Record the transition in the designation history (best-effort).
	// Done outside the store lock to avoid holding it during a second SQL exec.
	if s.designationHistory != nil {
		fromStatus := DesignationStatus(existingStatus)
		if fromStatus != status {
			ctx := context.Background()
			if err := s.designationHistory.Record(ctx, sessionID, fromStatus, status, reason); err != nil {
				s.logger.Warn("failed to record designation history",
					"session_id", sessionID,
					"from", string(fromStatus),
					"to", string(status),
					"error", err)
			}
		}
	}

	return nil
}

// ClearDesignation clears the session's designation.
func (s *SQLiteStore) ClearDesignation(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(`
		UPDATE sessions SET
			designation_status = 'none',
			designation_reason = '',
			designation_priority = 'normal',
			designation_acknowledged_at = NULL
		WHERE id = ?`, sessionID) //nolint:mutexio
	if err != nil {
		return fmt.Errorf("failed to clear designation: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetDesignationHistoryStore attaches a designation history store.
// Pass nil to disable history recording. Nil-guarded per CLAUDE.md rules.
func (s *SQLiteStore) SetDesignationHistoryStore(store DesignationHistoryStore) {
	if s != nil {
		s.designationHistory = store
	}
}

// SetTurnGossipPublisher wires (or replaces) the cluster turn publisher.
// Nil values are ignored per CLAUDE.md nil-guard convention so that callers
// can opportunistically pass a maybe-nil implementation without panicking.
// To detach an existing publisher pass nopTurnGossipPublisher{} instead.
func (s *SQLiteStore) SetTurnGossipPublisher(pub TurnGossipPublisher) {
	if s != nil && pub != nil {
		s.turnGossip = pub
	}
}

// SetStorageEventEmitter wires (or replaces) the storage record-change
// emitter (contract S4). Nil values are ignored per CLAUDE.md nil-guard
// convention. Publishes happen post-commit, outside the store lock,
// best-effort — mirroring the turnGossip pattern.
func (s *SQLiteStore) SetStorageEventEmitter(em *storage.ChangeEmitter) {
	if s == nil || em == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.storageEvents = em
}

// SetProjectionRegistry wires (or replaces) the session projection registry
// (contract S2). Nil values are ignored per CLAUDE.md nil-guard convention.
// The store folds each committed message through the registry post-commit;
// failures are best-effort and never fail the save.
func (s *SQLiteStore) SetProjectionRegistry(reg *SessionProjectionRegistry) {
	if s == nil || reg == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projections = reg
	// Leaf 03/02 T4: arm the S1 schema-version guard so projections refuse
	// sessions stamped ahead of this build (fold + read both check it).
	reg.SetVersionGuard(func(sessionID string) (int, error) {
		return s.GetSchemaVersion(sessionID)
	})
}

// Snapshot reads projected values for one session through the wired
// projection registry (contract S2). Delegates to
// SessionProjectionRegistry.Snapshot; a store without a wired registry
// (the nil-guard default state) returns a descriptive error, never a
// panic. Read-only and best-effort like the fold itself.
func (s *SQLiteStore) Snapshot(sessionID string, keys ...string) (SessionProjectionSnapshot, error) {
	if s == nil {
		return SessionProjectionSnapshot{}, fmt.Errorf("session: nil store")
	}
	s.mu.RLock()
	reg := s.projections
	s.mu.RUnlock()
	if reg == nil {
		return SessionProjectionSnapshot{}, fmt.Errorf("session: no projection registry wired")
	}
	return reg.Snapshot(sessionID, keys...)
}

// DB exposes the underlying sqlite handle for additive daemon-side seams
// (e.g. the session projection watermark cache, dsh leaf 02) that must share
// the store's connection pool and WAL discipline rather than opening a second
// handle against the same file. The caller owns nothing: lifecycle stays with
// the store (Close closes this handle). Nil receiver returns nil per the
// repo's typed-nil guard convention.
func (s *SQLiteStore) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// GetDesignationHistory returns the designation history store for external access.
func (s *SQLiteStore) GetDesignationHistory() DesignationHistoryStore {
	return s.designationHistory
}

// HasResponses checks if a session has any assistant messages.
func (s *SQLiteStore) HasResponses(sessionID string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var exists bool
	err := s.db.QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM session_messages
			WHERE session_id = ? AND role = 'assistant'
		)`, sessionID).Scan(&exists) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return false, fmt.Errorf("failed to check responses: %w", err)
	}
	return exists, nil
}

// Close closes the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// GetDesignatedSessionIDs returns session IDs that have an active designation
// (status is not "none"), ordered by priority (urgent first).
func (s *SQLiteStore) GetDesignatedSessionIDs() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT id FROM sessions
		WHERE designation_status != 'none'
		ORDER BY
			CASE designation_priority
				WHEN 'urgent' THEN 0
				WHEN 'high' THEN 1
				WHEN 'normal' THEN 2
				WHEN 'low' THEN 3
				ELSE 4
			END
	`) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query designated sessions: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			s.logger.Error("Failed to scan designated session ID", "error", err)
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate designated sessions: %w", err)
	}
	return ids, nil
}

//nolint:unparam // column is intentionally generic for reuse across different query types
func (s *SQLiteStore) getByColumnUnsafe(column, value string) *Session {
	// #nosec G201 -- column name is hardcoded at call sites, not user input
	//nolint:gosec // column name is hardcoded at call sites, not user input
	query := fmt.Sprintf(`
		SELECT id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, archived, worktree_id, worktree_path, owner_id, foreground, last_user_message_at, detection_context, goal_id, employee_id, plan_mode, description_user_set, origin, parent_session_id, parent_kind, parent_message_id, end_reason
		FROM sessions
		WHERE %s = ?`, column)

	row := s.db.QueryRow(query, value)
	return s.scanSession(row)
}

// updateSession updates a session in the database.
// Returns an error if no rows are affected (session was deleted).
func (s *SQLiteStore) updateSession(session *Session) error {
	attachedJSON, _ := json.Marshal(session.AttachedClients)
	workersJSON, _ := json.Marshal(session.WorkerIDs)
	now := nowRecency()

	result, err := s.db.Exec(`
		UPDATE sessions
		SET name = ?, attached_clients = ?, worker_ids = ?, last_activity = ?, description = ?, description_user_set = ?, leaf_message_id = ?, project_id = ?, project_path = ?, no_fence = ?, worktree_id = ?, worktree_path = ?, detection_context = ?
		WHERE id = ?`,
		session.Name,
		string(attachedJSON),
		string(workersJSON),
		now,
		session.Description,
		session.DescriptionUserSet,
		session.LeafMessageID,
		session.ProjectID,
		session.ProjectPath,
		session.NoFence,
		session.WorktreeID,
		session.WorktreePath,
		marshalDetectionContext(session.DetectionContext),
		session.ID,
	)

	if err != nil {
		s.logger.Error("Failed to update session", "id", session.ID, "error", err)
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		s.logger.Warn("Failed to read RowsAffected after update", "id", session.ID, "error", err)
		return nil // Update succeeded but couldn't verify
	}
	if rows == 0 {
		return fmt.Errorf("session not found or was deleted: %s", session.ID)
	}

	return nil
}

// --- Tree and branch operations ---

// GetLeafMessageID returns the current leaf message ID for a session.
// Returns 0 if no leaf is set.
func (s *SQLiteStore) GetLeafMessageID(sessionID string) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var leafID sql.NullInt64
	err := s.db.QueryRow(`SELECT leaf_message_id FROM sessions WHERE id = ?`, sessionID).Scan(&leafID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to get leaf message id: %w", err)
	}
	if !leafID.Valid {
		return 0, nil
	}
	return leafID.Int64, nil
}

// SetLeafMessageID updates the leaf message ID for a session.
func (s *SQLiteStore) SetLeafMessageID(sessionID string, messageID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, messageID, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set leaf message id: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetProject updates the project association for a session.
func (s *SQLiteStore) SetProject(sessionID, projectID, projectPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET project_id = ?, project_path = ?, last_activity = ? WHERE id = ?`,
		projectID, projectPath, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set project for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// marshalDetectionContext serializes a detection context for storage; a nil
// context is stored as the empty string (the column's "unset" value).
func marshalDetectionContext(dc *DetectionContext) string {
	if dc == nil {
		return ""
	}
	b, err := json.Marshal(dc)
	if err != nil {
		return ""
	}
	return string(b)
}

// SetDetectionContext persists the client-side detection context (the
// interactive client's CWD plus detected project/CLI args) on a session. This
// is what makes a session created with `meept session create --cwd DIR` /
// `meept chat --cwd DIR` still resolve DIR at turn time after a daemon
// restart: the working-directory chain reads it back from the store. A nil
// context clears the column.
func (s *SQLiteStore) SetDetectionContext(sessionID string, dc *DetectionContext) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET detection_context = ?, last_activity = ? WHERE id = ?`,
		marshalDetectionContext(dc), nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set detection context for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetGoalID persists the explicitly bound goal on a session (goal-completion
// leaf 03, C6 branch 1). An empty goalID clears the binding. Mirrors
// SetDetectionContext: bumps last_activity and returns an error when the
// session does not exist.
func (s *SQLiteStore) SetGoalID(sessionID, goalID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET goal_id = ?, last_activity = ? WHERE id = ?`,
		goalID, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set goal for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetEmployeeID persists the explicitly bound employee on a session
// (goal-completion follow-up #5). An empty employeeID clears the binding.
// Mirrors SetGoalID: bumps last_activity and returns an error when the
// session does not exist.
func (s *SQLiteStore) SetEmployeeID(sessionID, employeeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET employee_id = ?, last_activity = ? WHERE id = ?`,
		employeeID, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set employee for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetOrigin stamps the creation origin (session-origin-views C1) on a
// session after Create/Ensure — the seam leaf 02's creation sites call
// right after the insert. Deliberately does NOT bump last_activity (unlike
// SetEmployeeID): origin is a creation-time fact, and a stamp written
// moments after Create must never reorder the recency listing. An empty
// origin clears back to legacy/unknown. Errors when the session row does
// not exist.
func (s *SQLiteStore) SetOrigin(sessionID, origin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET origin = ? WHERE id = ?`,
		origin, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set origin for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetEndReason persists the session close-path reason (session-fidelity
// C-G1 / master GC9). reason must be one of the EndReason* enum values —
// exact match, unknown values error before any row is touched. The column
// write is a single UPDATE; last_activity is deliberately untouched (end
// reason is a closing fact, not activity).
func (s *SQLiteStore) SetEndReason(ctx context.Context, sessionID, reason string) error {
	if err := ValidateEndReason(reason); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET end_reason = ? WHERE id = ?`,
		reason, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set end_reason for session: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to read end_reason update result: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetPlanMode persists the per-session plan-mode collaboration flag
// (dsh DSH-9c). Mirrors SetGoalID: bumps last_activity and returns an
// error when the session does not exist — a store-backed persistence
// adapter treats a missing row as a failed write rather than silently
// dropping the toggle.
func (s *SQLiteStore) SetPlanMode(sessionID string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET plan_mode = ?, last_activity = ? WHERE id = ?`,
		on, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set plan mode for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetWorktree updates the worktree association for a session.
func (s *SQLiteStore) SetWorktree(sessionID, worktreeID, worktreePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET worktree_id = ?, worktree_path = ?, last_activity = ? WHERE id = ?`,
		worktreeID, worktreePath, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set worktree for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// UpdateSessionsProjectPath bulk-updates all sessions whose project_path
// matches oldPath to newPath. Used when a project directory is renamed.
func (s *SQLiteStore) UpdateSessionsProjectPath(ctx context.Context, oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// #198 audit + #173 resolution, merged posture: this writer used
	// time.RFC3339Nano (trailing-zero trimming -> variable width) inside a
	// lexically-ordered column. #173 made the column's authoritative
	// format the FIXED-WIDTH sub-second migrate.IsoTimeLayout, so this site
	// writes nowRecency() like every other last_activity writer — no
	// mixed pair, and same-second ordering stays chronological.
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET project_path = ?, last_activity = ? WHERE project_path = ?`,
		newPath, nowRecency(), oldPath,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("update sessions project_path: %w", err)
	}
	return nil
}

// F-04 FIX: SetNoFence updates the per-session fence override flag.
func (s *SQLiteStore) SetNoFence(sessionID string, noFence bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET no_fence = ?, last_activity = ? WHERE id = ?`,
		noFence, nowRecency(), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set no_fence for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetForeground updates the client-declared foreground-session flag (D11).
// Mirrors SetNoFence: targeted single-column update, no last_activity bump
// (flagging a foreground session is not session activity).
func (s *SQLiteStore) SetForeground(sessionID string, foreground bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(
		`UPDATE sessions SET foreground = ? WHERE id = ?`,
		foreground, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set foreground for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// SetLastUserMessage records the timestamp of the most recent user message
// on the session — the recency source for IsInteractive (D11). Unlike
// UpdateActivity, this is written ONLY from the user-message path.
func (s *SQLiteStore) SetLastUserMessage(sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ts := ""
	if !at.IsZero() {
		// GC1/C-A1: fixed-width migrate.IsoTime shape, not second-precision.
		ts = recencyTime(at)
	}
	result, err := s.db.Exec(
		`UPDATE sessions SET last_user_message_at = ? WHERE id = ?`,
		ts, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to set last_user_message_at for session: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// GetMessagePath returns the path from root to the given leaf message ID,
// using a recursive CTE to walk the parent chain.
func (s *SQLiteStore) GetMessagePath(sessionID string, leafID int64) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `
	WITH RECURSIVE path AS (
		SELECT id, session_id, parent_id, role, content, timestamp, entry_type, branch_id, model, agent_id, name, tool_call_id, metadata, reasoning
		FROM session_messages
		WHERE id = ? AND session_id = ?
		UNION ALL
		SELECT m.id, m.session_id, m.parent_id, m.role, m.content, m.timestamp, m.entry_type, m.branch_id, m.model, m.agent_id, m.name, m.tool_call_id, m.metadata, m.reasoning
		FROM session_messages m
		INNER JOIN path p ON m.id = p.parent_id
		WHERE m.session_id = ?
	)
	SELECT id, session_id, parent_id, role, content, timestamp, entry_type, branch_id, model, agent_id, name, tool_call_id, metadata, reasoning
	FROM path
	ORDER BY id`

	rows, err := s.db.Query(query, leafID, sessionID, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query message path: %w", err)
	}
	defer rows.Close()

	var messages []Message
	for rows.Next() {
		var msg Message
		var ts string
		var parentID sql.NullInt64
		var entryType, branchID, model, agentID, name, toolCallID sql.NullString
		var metadataCol, reasoningCol sql.NullString
		if err := rows.Scan(&msg.ID, &msg.SessionID, &parentID, &msg.Role, &msg.Content, &ts, &entryType, &branchID, &model, &agentID, &name, &toolCallID, &metadataCol, &reasoningCol); err != nil {
			return nil, fmt.Errorf("failed to scan message in path: %w", err)
		}
		msg.Metadata = scanMetadataJSON(metadataCol)
		if reasoningCol.Valid {
			msg.Reasoning = reasoningCol.String
		}
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			msg.Timestamp = t
		}
		if parentID.Valid {
			msg.ParentID = &parentID.Int64
		}
		if entryType.Valid {
			msg.EntryType = entryType.String
		}
		if branchID.Valid {
			msg.BranchID = branchID.String
		}
		if model.Valid {
			msg.Model = model.String
		}
		if agentID.Valid {
			msg.AgentID = agentID.String
		}
		if name.Valid {
			msg.Name = name.String
		}
		if toolCallID.Valid {
			msg.ToolCallID = toolCallID.String
		}
		messages = append(messages, msg)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating message path: %w", err)
	}

	return messages, nil
}

// GetMessageBranches returns all branches in a session.
func (s *SQLiteStore) GetMessageBranches(sessionID string) ([]Branch, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Each branch has a branch_id; the leaf is the last message in that branch
	query := `
	SELECT branch_id, COUNT(*) as msg_count, MAX(id) as leaf_id
	FROM session_messages
	WHERE session_id = ?
	GROUP BY branch_id
	ORDER BY MIN(id)`

	rows, err := s.db.Query(query, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query branches: %w", err)
	}
	defer rows.Close()

	var branches []Branch
	for rows.Next() {
		var b Branch
		if err := rows.Scan(&b.ID, &b.MessageCount, &b.LeafID); err != nil {
			return nil, fmt.Errorf("failed to scan branch: %w", err)
		}
		branches = append(branches, b)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating branches: %w", err)
	}

	return branches, nil
}

// GetTree returns all nodes in the session tree for visualization.
func (s *SQLiteStore) GetTree(sessionID string) ([]TreeNode, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Get the current leaf for IsLeaf marking (best-effort; leafID stays null on error)
	var leafID sql.NullInt64
	if qErr := s.db.QueryRow(`SELECT leaf_message_id FROM sessions WHERE id = ?`, sessionID).Scan(&leafID); qErr != nil && qErr != sql.ErrNoRows { //nolint:mutexio // mutex serializes sqlite connection access
		slog.Debug("failed to read leaf_message_id", "session", sessionID, "error", qErr)
	}

	query := `
	SELECT id, COALESCE(parent_id, 0), role, COALESCE(entry_type, 'message'), COALESCE(branch_id, 'main'),
	       content, timestamp
	FROM session_messages
	WHERE session_id = ?
	ORDER BY id`

	rows, err := s.db.Query(query, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query tree: %w", err)
	}
	defer rows.Close()

	var nodes []TreeNode
	for rows.Next() {
		var n TreeNode
		var ts string
		if err := rows.Scan(&n.ID, &n.ParentID, &n.Role, &n.EntryType, &n.BranchID, &n.Content, &ts); err != nil {
			return nil, fmt.Errorf("failed to scan tree node: %w", err)
		}
		n.Timestamp = ts
		if leafID.Valid && n.ID == leafID.Int64 {
			n.IsLeaf = true
		}
		// Truncate content for tree view
		if len(n.Content) > 200 {
			n.Content = n.Content[:197] + "..."
		}
		nodes = append(nodes, n)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating tree: %w", err)
	}

	return nodes, nil
}

// NavigateToBranch moves the session leaf to a target message.
// Returns the old leaf ID. Validates that both session and target message exist.
func (s *SQLiteStore) NavigateToBranch(sessionID string, targetMessageID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Validate session exists
	session := s.getByColumnUnsafe("id", sessionID)
	if session == nil {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}

	// Get current leaf
	var oldLeaf sql.NullInt64
	err := s.db.QueryRow(`SELECT leaf_message_id FROM sessions WHERE id = ?`, sessionID).Scan(&oldLeaf) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to get current leaf: %w", err)
	}
	var oldLeafID int64
	if oldLeaf.Valid {
		oldLeafID = oldLeaf.Int64
	}

	// Validate target message exists in this session
	var exists bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM session_messages WHERE id = ? AND session_id = ?)`,
		targetMessageID, sessionID).Scan(&exists) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to validate target message: %w", err)
	}
	if !exists {
		return 0, fmt.Errorf("target message %d not found in session %s", targetMessageID, sessionID)
	}

	// Update leaf to target
	result, err := s.db.Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, targetMessageID, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to update leaf: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}

	return oldLeafID, nil
}

// ForkSession creates a new session by copying messages from root to fromMessageID
// from the source session. The new session gets its own IDs for all messages and
// tool calls, with parent_id references remapped accordingly.
func (s *SQLiteStore) ForkSession(sourceSessionID string, fromMessageID int64, newName string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Validate source session exists
	source := s.getByColumnUnsafe("id", sourceSessionID)
	if source == nil {
		return nil, fmt.Errorf("source session not found: %s", sourceSessionID)
	}

	// 2. Start transaction
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()

	// 3. Create new session
	now := time.Now().UTC()
	newID, err := randomHex(8)
	if err != nil {
		return nil, fmt.Errorf("failed to generate session ID: %w", err)
	}
	newID = "session-" + newID
	newConvID, err := randomHex(8)
	if err != nil {
		return nil, fmt.Errorf("failed to generate conversation ID: %w", err)
	}
	newConvID = "conv-" + newConvID
	if newName == "" {
		newName = "fork of " + source.Name
	}

	attachedJSON, _ := json.Marshal([]string{})
	workersJSON, _ := json.Marshal([]string{})

	// A fork is a continuation of the source conversation, so the copy
	// inherits the source's origin (session-origin-views C1): forking a
	// cli-origin session must not mint the fork as legacy ('').
	// The fork also inherits all 8 source bindings (fork audit gap G2,
	// contract C1): project_id, project_path, worktree_id, worktree_path,
	// owner_id, employee_id, goal_id, no_fence.
	_, err = tx.Exec(`
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, worktree_id, worktree_path, owner_id, employee_id, goal_id, no_fence, schema_version, origin, parent_session_id, parent_kind, parent_message_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID, newName, newConvID,
		recencyTime(now), recencyTime(now),
		string(attachedJSON), string(workersJSON),
		source.ProjectID, source.ProjectPath,
		source.WorktreeID, source.WorktreePath,
		source.OwnerID, source.EmployeeID, source.GoalID,
		source.NoFence,
		SessionFormatVersion,
		source.Origin,
		sourceSessionID, ParentKindFork, fromMessageID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to create forked session: %w", err)
	}

	// 4. Copy messages from root to fromMessageID.
	// We need to copy the path from root to the target message. Since messages
	// form a tree, we use a recursive CTE to collect all ancestors.
	rows, err := tx.Query(`
		WITH RECURSIVE ancestors AS (
			SELECT id, session_id, role, content, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata, reasoning
			FROM session_messages
			WHERE id = ? AND session_id = ?
			UNION ALL
			SELECT m.id, m.session_id, m.role, m.content, m.timestamp, m.parent_id, m.entry_type, m.branch_id, m.model, m.agent_id, m.name, m.tool_call_id, m.parts, m.metadata, m.reasoning
			FROM session_messages m
			INNER JOIN ancestors a ON m.id = a.parent_id
			WHERE m.session_id = ?
		)
		SELECT id, role, content, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata, reasoning
		FROM ancestors
		ORDER BY id`, fromMessageID, sourceSessionID, sourceSessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query messages for fork: %w", err)
	}
	defer rows.Close()

	type sourceMsg struct {
		oldID      int64
		oldParent  *int64
		role       string
		content    string
		timestamp  string
		entryType  sql.NullString
		branchID   sql.NullString
		model      sql.NullString
		agentID    sql.NullString
		name       sql.NullString
		toolCallID sql.NullString
		parts      sql.NullString
		metadata   sql.NullString
		reasoning  sql.NullString
	}
	var sourceMsgs []sourceMsg
	for rows.Next() {
		var sm sourceMsg
		var parentID sql.NullInt64
		if err := rows.Scan(&sm.oldID, &sm.role, &sm.content, &sm.timestamp, &parentID,
			&sm.entryType, &sm.branchID, &sm.model, &sm.agentID, &sm.name, &sm.toolCallID, &sm.parts, &sm.metadata, &sm.reasoning); err != nil {
			return nil, fmt.Errorf("failed to scan source message: %w", err)
		}
		if parentID.Valid {
			sm.oldParent = &parentID.Int64
		}
		sourceMsgs = append(sourceMsgs, sm)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating source messages: %w", err)
	}

	if len(sourceMsgs) == 0 {
		return nil, fmt.Errorf("message %d not found in session %s", fromMessageID, sourceSessionID)
	}

	// 5. Insert copied messages into new session, building old->new ID map
	oldToNew := make(map[int64]int64)
	var newLeafID int64

	insertStmt, err := tx.Prepare(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare message insert: %w", err)
	}
	defer insertStmt.Close()

	for _, sm := range sourceMsgs {
		// Resolve parent_id: if the old parent was copied, use new ID; otherwise nil (root)
		var newParentID any
		if sm.oldParent != nil {
			if np, ok := oldToNew[*sm.oldParent]; ok {
				newParentID = np
			}
			// If old parent wasn't in the copied set, this becomes a root message
		}

		entryType := KeyMessage
		if sm.entryType.Valid && sm.entryType.String != "" {
			entryType = sm.entryType.String
		}
		branchID := BranchMain
		if sm.branchID.Valid && sm.branchID.String != "" {
			branchID = sm.branchID.String
		}
		model := ""
		if sm.model.Valid {
			model = sm.model.String
		}
		agentID := ""
		if sm.agentID.Valid {
			agentID = sm.agentID.String
		}
		name := ""
		if sm.name.Valid {
			name = sm.name.String
		}
		toolCallID := ""
		if sm.toolCallID.Valid {
			toolCallID = sm.toolCallID.String
		}

		reasoning := ""
		if sm.reasoning.Valid {
			reasoning = sm.reasoning.String
		}

		var metadata any
		if sm.metadata.Valid && sm.metadata.String != "" {
			metadata = sm.metadata.String
		}

		// Copy the source parts JSON verbatim (fork audit gap G1, contract C1):
		// forked multimodal messages keep their content parts.
		var partsJSON any
		if sm.parts.Valid && sm.parts.String != "" {
			partsJSON = sm.parts.String
		}

		result, err := insertStmt.Exec(newID, sm.role, sm.content, reasoning, normalizeMessageTimestamp(sm.timestamp),
			newParentID, entryType, branchID, model, agentID, name, toolCallID,
			partsJSON, metadata) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return nil, fmt.Errorf("failed to insert copied message: %w", err)
		}

		newMsgID, err := result.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("failed to get new message ID: %w", err)
		}
		oldToNew[sm.oldID] = newMsgID
		newLeafID = newMsgID // last one is the target message (highest ID)
	}

	// 6. Copy tool calls for the copied messages
	if len(oldToNew) > 0 {
		oldIDs := make([]int64, 0, len(oldToNew))
		for oldID := range oldToNew {
			oldIDs = append(oldIDs, oldID)
		}

		placeholders := make([]string, len(oldIDs))
		args := make([]any, len(oldIDs))
		for i, id := range oldIDs {
			placeholders[i] = "?"
			args[i] = id
		}

		// #nosec G201 -- placeholders are all "?"; IN clause args are parameterized
		//nolint:gosec // placeholders are all "?"; IN clause args are parameterized
		tcQuery := fmt.Sprintf(`
			SELECT id, message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id
			FROM session_tool_calls
			WHERE message_id IN (%s)
			ORDER BY seq`, strings.Join(placeholders, ","))

		tcRows, err := tx.Query(tcQuery, args...) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return nil, fmt.Errorf("failed to query tool calls for fork: %w", err)
		}
		defer tcRows.Close() //nolint:sqlclosecheck // defer in loop is safe here; each iteration re-assigns tcRows

		tcInsertStmt, err := tx.Prepare(`
			INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return nil, fmt.Errorf("failed to prepare tool call insert: %w", err)
		}
		defer tcInsertStmt.Close() //nolint:sqlclosecheck // defer in loop is safe here; each iteration re-assigns tcInsertStmt

		for tcRows.Next() {
			var tcID int64
			var tcMsgID int64
			var tcToolName, tcToolCallID, tcArgs string
			var tcResult sql.NullString
			var tcSeq int
			var tcTraceID, tcSpanID string
			if err := tcRows.Scan(&tcID, &tcMsgID, &tcToolName, &tcToolCallID, &tcArgs, &tcResult, &tcSeq, &tcTraceID, &tcSpanID); err != nil {
				return nil, fmt.Errorf("failed to scan tool call: %w", err)
			}
			newMsgID, ok := oldToNew[tcMsgID]
			if !ok {
				continue // shouldn't happen, but skip if it does
			}
			var resultVal any
			if tcResult.Valid {
				resultVal = tcResult.String
			}
			if _, err := tcInsertStmt.Exec(newMsgID, tcToolName, tcToolCallID, tcArgs, resultVal, tcSeq, tcTraceID, tcSpanID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
				return nil, fmt.Errorf("failed to insert copied tool call: %w", err)
			}
		}
		if err := tcRows.Err(); err != nil {
			return nil, fmt.Errorf("failed iterating tool calls: %w", err)
		}
	}

	// 7. Set leaf_message_id on new session
	_, err = tx.Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, newLeafID, newID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to set leaf on forked session: %w", err)
	}

	// 8. Commit
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access; commit bound to protected conn
		return nil, fmt.Errorf("failed to commit fork: %w", err)
	}

	newSession := &Session{
		ID:              newID,
		Name:            newName,
		ConversationID:  newConvID,
		CreatedAt:       now,
		LastActivity:    now,
		AttachedClients: []string{},
		WorkerIDs:       []string{},
		LeafMessageID:   &newLeafID,
		Origin:          source.Origin, // matches the INSERT above (fork inherits origin)
		// Bindings (fork audit gap G2, contract C1): matches the INSERT above.
		ProjectID:    source.ProjectID,
		ProjectPath:  source.ProjectPath,
		WorktreeID:   source.WorktreeID,
		WorktreePath: source.WorktreePath,
		OwnerID:      source.OwnerID,
		EmployeeID:   source.EmployeeID,
		GoalID:       source.GoalID,
		NoFence:      source.NoFence,
		// Lineage (C-E1): matches the INSERT above.
		ParentSessionID: sourceSessionID,
		ParentKind:      ParentKindFork,
		ParentMessageID: fromMessageID,
	}

	s.logger.Info("Session forked",
		"source_id", sourceSessionID,
		"new_id", newID,
		"from_message", fromMessageID,
		"copied_messages", len(sourceMsgs),
	)

	return newSession, nil
}

// InsertCompaction inserts a compaction entry that replaces the given compressed IDs.
// The summary content is stored as JSON with the compressed_ids included.
func (s *SQLiteStore) InsertCompaction(sessionID string, parentID int64, summary string, compressedIDs []int64) (int64, error) {
	return s.InsertCompactionContent(sessionID, parentID, CompactionContent{
		Summary:       summary,
		CompressedIDs: compressedIDs,
	})
}

// InsertCompactionContent inserts a compaction entry whose JSON content
// carries the full CompactionContent, including the C-G4 outcome telemetry
// fields. InsertCompaction is the legacy convenience wrapper over this writer.
func (s *SQLiteStore) InsertCompactionContent(sessionID string, parentID int64, content CompactionContent) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	content = normalizeCompactionContent(content)
	contentJSON, err := json.Marshal(content)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal compaction content: %w", err)
	}

	// parent_id is a self-FK; 0/negative means "no parent" and must insert
	// NULL rather than a dangling message id (FK enforcement rejects 0).
	var parentArg any
	if parentID > 0 {
		parentArg = parentID
	}

	result, err := s.db.Exec(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, metadata)
		VALUES (?, 'system', ?, '', ?, ?, 'compaction', 'main', '', '', '', '', NULL)`,
		sessionID,
		string(contentJSON),
		messageTimestamp(time.Now()),
		parentArg,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("failed to insert compaction: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("failed to get last insert id: %w", err)
	}

	s.logger.Info("Compaction entry inserted",
		"id", id,
		"session_id", sessionID,
		"parent_id", parentID,
		"compressed_count", len(content.CompressedIDs),
		"attempt", content.Attempt,
		"fallback_used", content.FallbackUsed,
	)
	return id, nil
}

// InsertCompactionContent mirrors SQLiteStore.InsertCompactionContent for the
// in-memory store: the compaction message content carries the full
// CompactionContent JSON including the C-G4 telemetry fields.
func (s *MemoryStore) InsertCompactionContent(sessionID string, parentID int64, content CompactionContent) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.sessions[sessionID]; !exists {
		return 0, fmt.Errorf("session not found: %s", sessionID)
	}

	content = normalizeCompactionContent(content)
	contentJSON, err := json.Marshal(content)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal compaction content: %w", err)
	}

	existing := s.messages[sessionID]
	newID := int64(len(existing) + 1)
	var parentIDPtr *int64
	if parentID > 0 {
		parentIDCopy := parentID
		parentIDPtr = &parentIDCopy
	}

	msg := Message{
		ID:        newID,
		SessionID: sessionID,
		ParentID:  parentIDPtr,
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
		"compressed_count", len(content.CompressedIDs),
		"attempt", content.Attempt,
		"fallback_used", content.FallbackUsed,
	)
	return newID, nil
}

// normalizeCompactionContent clamps telemetry counters to non-negative
// values: token counts are compressor estimates, and the C-G4 contract is
// "never negative" (unavailable side = 0).
func normalizeCompactionContent(content CompactionContent) CompactionContent {
	if content.Attempt < 0 {
		content.Attempt = 0
	}
	if content.TokensBefore < 0 {
		content.TokensBefore = 0
	}
	if content.TokensAfter < 0 {
		content.TokensAfter = 0
	}
	return content
}

// CompactionEntry represents a stored compaction event.
type CompactionEntry struct {
	ID            int64     `json:"id"`
	SessionID     string    `json:"session_id"`
	Content       string    `json:"content"`
	Timestamp     time.Time `json:"timestamp"`
	ParentID      *int64    `json:"parent_id,omitempty"`
	CompressedIDs []int64   `json:"compressed_ids,omitempty"`
}

// CompactionContent represents the JSON content of a compaction entry.
// Summary and CompressedIDs are the legacy fields; the remaining fields are
// the C-G4 compaction outcome telemetry (session-fidelity plan 07/04):
// Attempt is the number of summarization attempts made, FallbackUsed marks a
// fallback summarization path, TokensBefore/TokensAfter are compressor token
// estimates (0 when unavailable, never negative), SummaryModel names the
// model that produced the summary, and Failures lists failed attempt errors.
type CompactionContent struct {
	Summary       string   `json:"summary"`
	CompressedIDs []int64  `json:"compressed_ids"`
	Attempt       int      `json:"attempt"`
	FallbackUsed  bool     `json:"fallback_used"`
	TokensBefore  int      `json:"tokens_before"`
	TokensAfter   int      `json:"tokens_after"`
	SummaryModel  string   `json:"summary_model"`
	Failures      []string `json:"failures"`
}

// ReparentAfterCompaction re-parents all messages whose parent_id is afterID
// (the last compressed message) to point to compactionID instead. This makes
// GetMessagePath walk through the compaction entry, skipping the compacted
// messages in the tree.
func (s *SQLiteStore) ReparentAfterCompaction(sessionID string, afterID, compactionID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec(`
		UPDATE session_messages
		SET parent_id = ?
		WHERE session_id = ? AND parent_id = ?`,
		compactionID, sessionID, afterID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("failed to re-parent messages after compaction: %w", err)
	}

	rows, _ := result.RowsAffected()
	s.logger.Debug("Reparented messages after compaction",
		"session_id", sessionID,
		"old_parent", afterID,
		"new_parent", compactionID,
		"rows_affected", rows,
	)
	return nil
}

// GetCompactionEntries retrieves all compaction entries for a session,
// ordered by ID. Returns an empty slice if none exist.
func (s *SQLiteStore) GetCompactionEntries(sessionID string) ([]CompactionEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT id, session_id, content, timestamp, parent_id
		FROM session_messages
		WHERE session_id = ? AND entry_type = 'compaction'
		ORDER BY id`, sessionID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query compaction entries: %w", err)
	}
	defer rows.Close()

	var entries []CompactionEntry
	for rows.Next() {
		var entry CompactionEntry
		var ts string
		var parentID sql.NullInt64
		if err := rows.Scan(&entry.ID, &entry.SessionID, &entry.Content, &ts, &parentID); err != nil {
			return nil, fmt.Errorf("failed to scan compaction entry: %w", err)
		}
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			entry.Timestamp = t
		}
		if parentID.Valid {
			entry.ParentID = &parentID.Int64
		}

		// Parse the JSON content to extract CompressedIDs
		var content CompactionContent
		if err := json.Unmarshal([]byte(entry.Content), &content); err == nil { //nolint:mutexio // mutex serializes sqlite connection access
			entry.CompressedIDs = content.CompressedIDs
		} else {
			s.logger.Warn("Failed to parse compaction content JSON",
				"entry_id", entry.ID,
				"error", err,
			)
		}

		entries = append(entries, entry)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating compaction entries: %w", err)
	}

	return entries, nil
}

// GetPrefixBlocks returns the persisted prefix-block summary texts for a
// session (context-engineering 04-04): the CompactionContent.Summary of
// every entry_type='compaction' row, ordered chronologically (by id, the
// append order of the blocks). Empty/whitespace summaries are skipped;
// unparseable rows are logged and skipped (never fail the read). A session
// with no compaction rows returns a nil slice with a nil error — the
// restore rehydration treats that as "no blocks" and restores
// byte-identically to the pre-feature path.
func (s *SQLiteStore) GetPrefixBlocks(sessionID string) ([]string, error) {
	entries, err := s.GetCompactionEntries(sessionID)
	if err != nil {
		return nil, err
	}

	var blocks []string
	for _, entry := range entries {
		var content CompactionContent
		if err := json.Unmarshal([]byte(entry.Content), &content); err != nil {
			s.logger.Warn("failed to parse compaction content for prefix block",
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

// --- Tool call operations ---

// SaveToolCalls persists tool calls associated with a message.
func (s *SQLiteStore) SaveToolCalls(messageID int64, toolCalls []ToolCall) error {
	if len(toolCalls) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()

	stmt, err := tx.Prepare(`
		INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("failed to prepare tool call insert: %w", err)
	}
	defer stmt.Close()

	for _, tc := range toolCalls {
		_, err := stmt.Exec(messageID, tc.ToolName, tc.ToolCallID, tc.Arguments, tc.Result, tc.Seq, tc.TraceID, tc.SpanID) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return fmt.Errorf("failed to insert tool call: %w", err)
		}
	}

	return tx.Commit() //nolint:mutexio // mutex serializes sqlite connection access; commit bound to protected conn
}

// GetToolCalls retrieves all tool calls for a single message.
func (s *SQLiteStore) GetToolCalls(messageID int64) ([]ToolCall, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT id, message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id
		FROM session_tool_calls
		WHERE message_id = ?
		ORDER BY seq`, messageID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query tool calls: %w", err)
	}
	defer rows.Close()

	var toolCalls []ToolCall
	for rows.Next() {
		var tc ToolCall
		var result sql.NullString
		if err := rows.Scan(&tc.ID, &tc.MessageID, &tc.ToolName, &tc.ToolCallID, &tc.Arguments, &result, &tc.Seq, &tc.TraceID, &tc.SpanID); err != nil {
			return nil, fmt.Errorf("failed to scan tool call: %w", err)
		}
		if result.Valid {
			tc.Result = result.String
		}
		toolCalls = append(toolCalls, tc)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating tool calls: %w", err)
	}

	return toolCalls, nil
}

// GetToolCallsForMessages batch-retrieves tool calls for multiple messages.
func (s *SQLiteStore) GetToolCallsForMessages(messageIDs []int64) (map[int64][]ToolCall, error) {
	if len(messageIDs) == 0 {
		return make(map[int64][]ToolCall), nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Build placeholders for IN clause
	placeholders := make([]string, len(messageIDs))
	args := make([]any, len(messageIDs))
	for i, id := range messageIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	// #nosec G201 -- placeholders are all "?"; IN clause args are parameterized
	//nolint:gosec // placeholders are all "?"; IN clause args are parameterized
	query := fmt.Sprintf(`
		SELECT id, message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id
		FROM session_tool_calls
		WHERE message_id IN (%s)
		ORDER BY seq`, strings.Join(placeholders, ","))

	rows, err := s.db.Query(query, args...) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query tool calls for messages: %w", err)
	}
	defer rows.Close()

	result := make(map[int64][]ToolCall)
	for rows.Next() {
		var tc ToolCall
		var tcResult sql.NullString
		if err := rows.Scan(&tc.ID, &tc.MessageID, &tc.ToolName, &tc.ToolCallID, &tc.Arguments, &tcResult, &tc.Seq, &tc.TraceID, &tc.SpanID); err != nil {
			return nil, fmt.Errorf("failed to scan tool call: %w", err)
		}
		if tcResult.Valid {
			tc.Result = tcResult.String
		}
		result[tc.MessageID] = append(result[tc.MessageID], tc)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating tool calls for messages: %w", err)
	}

	return result, nil
}

// Ensure SQLiteStore implements Store interface.
var _ Store = (*SQLiteStore)(nil)

// backfillFTS populates session_messages_fts for rows inserted before the
// triggers existed. Bounded by a batch size to avoid lock contention.
func (s *SQLiteStore) backfillFTS() error {
	const batchSize = 500
	type row struct {
		id                       int64
		sessionID, role, content string
	}
	for {
		var batch []row
		q := `SELECT sm.id, sm.session_id, sm.role, sm.content
		      FROM session_messages sm
		      LEFT JOIN session_messages_fts fts ON fts.message_id = sm.id
		      WHERE fts.message_id IS NULL
		      ORDER BY sm.id LIMIT ?`
		rs, err := s.db.Query(q, batchSize)
		if err != nil {
			return fmt.Errorf("query unindexed messages: %w", err)
		}
		scanErr := func() error {
			defer rs.Close()
			for rs.Next() {
				var r row
				if err := rs.Scan(&r.id, &r.sessionID, &r.role, &r.content); err != nil {
					return fmt.Errorf("scan unindexed row: %w", err)
				}
				batch = append(batch, r)
			}
			if err := rs.Err(); err != nil {
				return fmt.Errorf("iterate unindexed rows: %w", err)
			}
			return nil
		}()
		if scanErr != nil {
			return scanErr
		}
		if len(batch) == 0 {
			return nil
		}
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("begin fts backfill tx: %w", err)
		}
		stmt, err := tx.Prepare(`INSERT INTO session_messages_fts(message_id, session_id, role, content) VALUES (?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback() // best-effort unwind; the primary error is reported instead
			return fmt.Errorf("prepare fts insert: %w", err)
		}
		insertErr := func() error {
			defer stmt.Close()
			for _, r := range batch {
				if _, err := stmt.Exec(r.id, r.sessionID, r.role, r.content); err != nil {
					return fmt.Errorf("insert fts row %d: %w", r.id, err)
				}
			}
			return nil
		}()
		if insertErr != nil {
			_ = tx.Rollback() // best-effort unwind; the primary error is reported instead
			return insertErr
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit fts backfill tx: %w", err)
		}
		if len(batch) < batchSize {
			return nil
		}
	}
}

// backfillTrigramFTS populates session_messages_fts_trigram for rows inserted
// before the trigram triggers existed. Idempotent: only rows missing from the
// mirror (by rowid = session_messages.id) are inserted, batched to bound lock
// contention.
//
// Issue #491: a full pass runs once, guarded by the session_store_meta
// backfill_trigram_fts_v1 marker. With the marker present, reopens run
// only a cheap O(1) repair probe: when session_messages has rows but the
// trigram mirror is empty (e.g. the table was recreated/wiped), rebuild the
// mirror; otherwise skip the scan entirely.
func (s *SQLiteStore) backfillTrigramFTS(ctx context.Context) error {
	if _, ok, err := s.metaGet(ctx, metaKeyBackfillTrigramFTS); err != nil {
		return err
	} else if ok {
		var hasMessages, hasTrigram bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages)`).Scan(&hasMessages); err != nil {
			return fmt.Errorf("probe session_messages for trigram repair: %w", err)
		}
		if !hasMessages {
			return nil
		}
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages_fts_trigram)`).Scan(&hasTrigram); err != nil {
			return fmt.Errorf("probe session_messages_fts_trigram for trigram repair: %w", err)
		}
		if hasTrigram {
			return nil
		}
	}
	if err := s.backfillTrigramFTSRows(ctx); err != nil {
		return err
	}
	return s.metaSet(ctx, metaKeyBackfillTrigramFTS, "1")
}

// backfillTrigramFTSRows runs the full batched trigram mirror backfill.
// Callers gate it behind the one-time marker / repair probe above.
func (s *SQLiteStore) backfillTrigramFTSRows(ctx context.Context) error {
	const batchSize = 500
	type row struct {
		id      int64
		content string
	}
	for {
		var batch []row
		q := `SELECT sm.id, sm.content
		      FROM session_messages sm
		      WHERE NOT EXISTS (
		          SELECT 1 FROM session_messages_fts_trigram fts WHERE fts.rowid = sm.id
		      )
		      ORDER BY sm.id LIMIT ?`
		rs, err := s.db.QueryContext(ctx, q, batchSize)
		if err != nil {
			return fmt.Errorf("query unindexed trigram messages: %w", err)
		}
		scanErr := func() error {
			defer rs.Close()
			for rs.Next() {
				var r row
				if err := rs.Scan(&r.id, &r.content); err != nil {
					return fmt.Errorf("scan unindexed trigram row: %w", err)
				}
				batch = append(batch, r)
			}
			if err := rs.Err(); err != nil {
				return fmt.Errorf("iterate unindexed trigram rows: %w", err)
			}
			return nil
		}()
		if scanErr != nil {
			return scanErr
		}
		if len(batch) == 0 {
			return nil
		}
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("begin trigram fts backfill tx: %w", err)
		}
		committed := false
		defer func() {
			if committed {
				return
			}
			if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
				s.logger.Debug("trigram fts backfill rollback error", "error", rErr)
			}
		}()
		stmt, err := tx.Prepare(`INSERT INTO session_messages_fts_trigram(rowid, content) VALUES (?, ?)`)
		if err != nil {
			return fmt.Errorf("prepare trigram fts insert: %w", err)
		}
		insertErr := func() error {
			defer stmt.Close()
			for _, r := range batch {
				if _, err := stmt.Exec(r.id, r.content); err != nil {
					return fmt.Errorf("insert trigram fts row %d: %w", r.id, err)
				}
			}
			return nil
		}()
		if insertErr != nil {
			return insertErr
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit trigram fts backfill tx: %w", err)
		}
		committed = true
		if len(batch) < batchSize {
			return nil
		}
	}
}

// SearchMessagesSubstring performs FTS5 trigram substring search over
// session_messages, matching mid-word identifiers, paths, UUIDs and CJK text.
// sessionID narrows the search to one session when non-empty. Queries shorter
// than three runes (or whitespace-only) yield no hits and no error — the
// trigram tokenizer cannot index fewer than three characters.
//
// The needle is quoted as a single FTS5 string literal (trigram phrase match
// = exact case-insensitive substring). Results are additionally post-filtered
// with strings.Contains so every hit is a true case-insensitive substring —
// parity with MemoryStore.SearchMessagesSubstring (issue #493 item 2: the
// former trigram-OR near-match fallback was removed; the query over-fetches
// limit*4 before filtering and returns at most limit rows).
func (s *SQLiteStore) SearchMessagesSubstring(ctx context.Context, query string, limit int, sessionID string) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) < 3 {
		return nil, nil
	}
	// Quote the needle as a single FTS5 string literal, escaping embedded
	// double quotes by doubling them, so query syntax characters never parse.
	literal := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Role scope matches MemoryStore.SearchMessagesSubstring and the
	// word-search surfaces: only user/assistant conversation content is
	// searchable (system/tool rows are excluded).
	q := `
	SELECT sm.id, sm.session_id, sm.role, sm.content, sm.timestamp,
	       bm25(session_messages_fts_trigram) AS rank,
	       snippet(session_messages_fts_trigram, 0, '<mark>', '</mark>', '...', 20) AS snip
	FROM session_messages_fts_trigram fts
	JOIN session_messages sm ON sm.id = fts.rowid
	WHERE session_messages_fts_trigram MATCH ?
	  AND sm.role IN ('user', 'assistant')`
	args := []any{literal}
	if sessionID != "" {
		q += ` AND sm.session_id = ?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY rank LIMIT ?`
	args = append(args, limit*4)
	rows, err := s.db.QueryContext(ctx, q, args...) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("SearchMessagesSubstring query: %w", err)
	}
	defer rows.Close()

	needle := strings.ToLower(query)
	var results []MessageSearchResult
	for rows.Next() {
		var r MessageSearchResult
		var rank float64
		if err := rows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp, &rank, &r.Snippet); err != nil {
			return nil, fmt.Errorf("scan SearchMessagesSubstring row: %w", err)
		}
		if !strings.Contains(strings.ToLower(r.Content), needle) {
			continue
		}
		// bm25 returns negative scores where more-negative = better match;
		// normalize to 0..1 the same way SearchMessages does.
		rel := 1.0 - math.Exp(rank)
		if rel < 0 {
			rel = 0
		}
		r.Relevance = rel
		results = append(results, r)
		if len(results) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate SearchMessagesSubstring rows: %w", err)
	}
	return results, nil
}

// SearchMessages performs FTS5 keyword search over session_messages.
func (s *SQLiteStore) SearchMessages(ctx context.Context, query string, limit int) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	// Sanitize the user query into FTS5-safe quoted tokens. An empty sanitized
	// result (e.g. whitespace-only input) yields no matches without erroring.
	sanitized := fts5SanitizeQuery(query)
	if sanitized == "" {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	q := `
	SELECT sm.id, sm.session_id, sm.role, sm.content, sm.timestamp,
	       bm25(session_messages_fts) AS rank,
	       snippet(session_messages_fts, 3, '<mark>', '</mark>', '...', 20) AS snip
	FROM session_messages_fts fts
	JOIN session_messages sm ON sm.id = fts.message_id
	WHERE session_messages_fts MATCH ?
	ORDER BY rank
	LIMIT ?`
	rows, err := s.db.QueryContext(ctx, q, sanitized, limit) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("SearchMessages query: %w", err)
	}
	defer rows.Close()

	var results []MessageSearchResult
	for rows.Next() {
		var r MessageSearchResult
		var rank float64
		if err := rows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp, &rank, &r.Snippet); err != nil {
			return nil, fmt.Errorf("scan SearchMessages row: %w", err)
		}
		// bm25 returns negative scores where more-negative = better match.
		// Map to 0..1 via exponential decay on the negative score: a perfect
		// match (rank very negative) approaches 1.0, while a poor match
		// (rank near 0) approaches 0. Treat as relative ranking only.
		r.Relevance = 1.0 - math.Exp(rank)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate SearchMessages rows: %w", err)
	}
	return results, nil
}

// SearchMessagesSemantic performs vec0 KNN search over message embeddings.
// Returns ErrSemanticUnavailable if vec0 is not registered.
func (s *SQLiteStore) SearchMessagesSemantic(ctx context.Context, embedding []float32, limit int) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	if len(embedding) == 0 {
		return nil, ErrSemanticUnavailable
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	// Probe whether the vec0 table exists.
	var name string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='session_message_vectors'`).Scan(&name) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSemanticUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("probe session_message_vectors: %w", err)
	}

	// Serialize embedding for vec0 MATCH.
	emb := serializeVec0Embedding(embedding)
	// vec0 applies k to the VECTOR TABLE before the join with
	// session_messages, so a candidate whose message row no longer exists
	// (an orphan vector — the plain Delete used to leak them, see
	// deleteAggregateLocked) consumes a result slot and never appears in the
	// output. The historical query passed k = limit and LIMIT limit, so every
	// orphan silently shrank recall. Over-fetch until the k window cannot be
	// truncation-limited (fewer than k vector rows exist, or enough joined
	// rows survive to fill limit), so recall is exact even on databases that
	// still carry pre-fix leaks.
	maxK := limit * 64
	if maxK < 256 {
		maxK = 256
	}
	k := limit
	for {
		results, kRows, err := s.semanticSearchK(ctx, emb, k, limit)
		if err != nil {
			return nil, err
		}
		// kRows < k: the vector table holds fewer than k rows, so this window
		// already contains every candidate — no truncation is possible.
		if kRows < k || len(results) >= limit || k >= maxK {
			return results, nil
		}
		k *= 4
		if k > maxK {
			k = maxK
		}
	}
}

// semanticSearchK runs one vec0 KNN probe over the nearest k vector rows,
// resolves which candidates still have a session_messages row, and returns the
// first limit survivors in distance order plus the number of candidates the
// probe examined (so the caller can tell a full k window from an exhausted
// vector table).
//
// The orphan filter runs HERE, after the KNN but before the limit: the old
// single-statement join applied k to the vector table, so orphan vectors
// consumed slots that the LIMIT never back-filled.
func (s *SQLiteStore) semanticSearchK(ctx context.Context, emb string, k, limit int) ([]MessageSearchResult, int, error) {
	rows, err := s.db.QueryContext(ctx, `
	SELECT message_id, distance
	FROM session_message_vectors
	WHERE embedding MATCH ? AND k = ?
	ORDER BY distance`, emb, k) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, 0, fmt.Errorf("SearchMessagesSemantic query: %w", err)
	}
	candIDs := make([]int64, 0, k)
	candDist := make(map[int64]float64, k)
	for rows.Next() {
		var id int64
		var distance float64
		if err := rows.Scan(&id, &distance); err != nil {
			rows.Close()
			return nil, len(candIDs), fmt.Errorf("scan SearchMessagesSemantic candidate: %w", err)
		}
		candIDs = append(candIDs, id)
		candDist[id] = distance
	}
	scanErr := rows.Err()
	rows.Close()
	if scanErr != nil {
		return nil, len(candIDs), fmt.Errorf("iterate SearchMessagesSemantic candidates: %w", scanErr)
	}
	if len(candIDs) == 0 {
		return nil, 0, nil
	}

	placeholders := make([]string, len(candIDs))
	args := make([]any, len(candIDs))
	for i, id := range candIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	live := make(map[int64]MessageSearchResult, len(candIDs))
	msgRows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, role, content, timestamp FROM session_messages WHERE id IN (`+strings.Join(placeholders, ",")+`)`,
		args...) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, len(candIDs), fmt.Errorf("SearchMessagesSemantic resolve messages: %w", err)
	}
	for msgRows.Next() {
		var r MessageSearchResult
		if err := msgRows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp); err != nil {
			msgRows.Close()
			return nil, len(candIDs), fmt.Errorf("scan SearchMessagesSemantic message: %w", err)
		}
		live[r.MessageID] = r
	}
	scanErr = msgRows.Err()
	msgRows.Close()
	if scanErr != nil {
		return nil, len(candIDs), fmt.Errorf("iterate SearchMessagesSemantic messages: %w", scanErr)
	}

	results := make([]MessageSearchResult, 0, limit)
	for _, id := range candIDs {
		r, ok := live[id]
		if !ok {
			// Orphan vector: the message row is gone. Filtered before the limit.
			continue
		}
		// cosine distance is in 0..2; relevance = 1 - distance/2.
		r.Relevance = 1.0 - candDist[id]/2.0
		if r.Relevance < 0 {
			r.Relevance = 0
		}
		if r.Snippet == "" {
			r.Snippet = truncateSnippet(r.Content, 200)
		}
		results = append(results, r)
		if len(results) >= limit {
			break
		}
	}
	return results, len(candIDs), nil
}

// StoreEmbedding persists an embedding for a message, replacing any prior.
func (s *SQLiteStore) StoreEmbedding(ctx context.Context, messageID int64, embedding []float32) error {
	if len(embedding) == 0 {
		return fmt.Errorf("StoreEmbedding: empty embedding")
	}
	if len(embedding) != s.embeddingDim {
		return fmt.Errorf("StoreEmbedding: dimension mismatch (got %d, want %d)", len(embedding), s.embeddingDim)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	emb := serializeVec0Embedding(embedding)
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO session_message_vectors(message_id, embedding) VALUES (?, ?)`,
		messageID, emb) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("StoreEmbedding: %w", err)
	}
	return nil
}

// UnembeddedMessages returns up to limit messages that have no embedding.
func (s *SQLiteStore) UnembeddedMessages(ctx context.Context, limit int) ([]MessageSearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	q := `
	SELECT sm.id, sm.session_id, sm.role, sm.content, sm.timestamp
	FROM session_messages sm
	LEFT JOIN session_message_vectors v ON v.message_id = sm.id
	WHERE v.message_id IS NULL
	  AND sm.role IN ('user', 'assistant')
	ORDER BY sm.id DESC
	LIMIT ?`
	rows, err := s.db.QueryContext(ctx, q, limit) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("UnembeddedMessages query: %w", err)
	}
	defer rows.Close()

	var results []MessageSearchResult
	for rows.Next() {
		var r MessageSearchResult
		if err := rows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp); err != nil {
			return nil, fmt.Errorf("scan UnembeddedMessages row: %w", err)
		}
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate UnembeddedMessages rows: %w", err)
	}
	return results, nil
}

// GetActiveThread returns the active thread for a session via SQLiteThreadStore.
func (s *SQLiteStore) GetActiveThread(ctx context.Context, sessionID string) (*Thread, error) {
	ts := NewSQLiteThreadStore(s.db, sessionID, nil)
	return ts.GetActiveThread(ctx, sessionID)
}

// ListThreadsBySession returns all threads for a session via SQLiteThreadStore.
func (s *SQLiteStore) ListThreadsBySession(ctx context.Context, sessionID string) ([]*Thread, error) {
	ts := NewSQLiteThreadStore(s.db, sessionID, nil)
	return ts.ListThreadsBySession(ctx, sessionID)
}

// CreateThread persists a new thread via SQLiteThreadStore.
func (s *SQLiteStore) CreateThread(ctx context.Context, thread *Thread) error {
	if thread == nil {
		return fmt.Errorf("nil thread")
	}
	ts := NewSQLiteThreadStore(s.db, thread.SessionID, nil)
	return ts.CreateThread(ctx, thread)
}

// GetThread retrieves a thread by ID via SQLiteThreadStore. The thread ID is
// globally unique (UUID-derived), so no session scoping is needed.
func (s *SQLiteStore) GetThread(ctx context.Context, threadID string) (*Thread, error) {
	ts := NewSQLiteThreadStore(s.db, "", nil)
	return ts.GetThreadByID(ctx, threadID)
}

// UpdateThread updates an existing thread via SQLiteThreadStore.
func (s *SQLiteStore) UpdateThread(ctx context.Context, thread *Thread) error {
	if thread == nil {
		return fmt.Errorf("nil thread")
	}
	ts := NewSQLiteThreadStore(s.db, thread.SessionID, nil)
	return ts.UpdateThread(ctx, thread)
}

// DeleteThread removes a thread by ID via SQLiteThreadStore. The thread ID is
// globally unique (UUID-derived), so no session scoping is needed.
func (s *SQLiteStore) DeleteThread(ctx context.Context, threadID string) error {
	ts := NewSQLiteThreadStore(s.db, "", nil)
	return ts.DeleteThreadByID(ctx, threadID)
}

// SetActiveThread sets the active thread for a session via SQLiteThreadStore.
func (s *SQLiteStore) SetActiveThread(ctx context.Context, sessionID, threadID string) error {
	ts := NewSQLiteThreadStore(s.db, sessionID, nil)
	return ts.SetActiveThread(ctx, sessionID, threadID)
}

// serializeVec0Embedding serializes a float32 vector into the JSON array
// format expected by sqlite-vec's MATCH operator via modernc.org/sqlite.
func serializeVec0Embedding(vec []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, v := range vec {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%g", v)
	}
	b.WriteByte(']')
	return b.String()
}

// fts5SanitizeQuery wraps each whitespace-separated token of the input in
// double quotes so FTS5 treats them as phrase/term literals rather than
// query syntax (e.g. "*", "(", "^", "-", ":" are neutralized). Embedded
// double quotes are escaped by doubling per FTS5 string-literal rules.
// Returns "" when the input contains no non-whitespace tokens; callers
// should short-circuit on an empty result rather than issuing a MATCH.
func fts5SanitizeQuery(q string) string {
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		esc := strings.ReplaceAll(f, `"`, `""`)
		parts = append(parts, `"`+esc+`"`)
	}
	return strings.Join(parts, " ")
}

// truncateSnippet returns the first n RUNES of content, suffixed with "…".
// It operates on runes rather than bytes so multi-byte UTF-8 sequences
// (Chinese, emoji, etc.) are not split mid-character.
func truncateSnippet(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
