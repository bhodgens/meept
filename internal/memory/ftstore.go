package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/pkg/sqlite"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects
)

// ErrNotFound is returned when a memory is not found.
var ErrNotFound = errors.New("memory not found")

// FTSConfig holds configuration for SQLite FTS5 storage.
type FTSConfig struct {
	// TableName is the SQLite table name
	TableName string
	// FTS5Table is the FTS5 virtual table name
	FTS5Table string
	// CategoryField is the field name ("category" or "domain")
	CategoryField string
	// DataDir is the directory for the database file
	DataDir string
	// Schema is the CREATE TABLE statement
	Schema []string
	// Triggers are the FTS sync trigger statements
	Triggers []string
	// SearchTextColumn enables the search_text column: a flattened,
	// canonical text projection of content that FTS indexes instead of raw
	// content. Set true for stores whose content may be structured (e.g.
	// distilled JSON payloads) so BM25 ranks words, not JSON syntax.
	SearchTextColumn bool
	// TimestampColumns lists the TEXT timestamp columns this table pads to
	// fixed width in the #196 migration (per-store: task_memories has no
	// last_accessed_at column, so listing columns per table keeps the
	// padding SQL valid on every store shape).
	TimestampColumns []string
}

// SQLiteFTSStore provides shared SQLite + FTS5 functionality.
// Both EpisodicMemory and TaskMemory embed this to eliminate duplication.
type SQLiteFTSStore struct {
	db               *sqlx.DB
	config           FTSConfig
	dataDir          string
	initialized      bool
	hasFTS5          bool
	searchTextColumn bool
	mu               sync.RWMutex
	logger           *slog.Logger
}

// NewSQLiteFTSStore creates a new FTS store.
func NewSQLiteFTSStore(config FTSConfig, logger *slog.Logger) (*SQLiteFTSStore, error) {
	if logger == nil {
		logger = slog.Default()
	}
	return &SQLiteFTSStore{
		config:           config,
		dataDir:          config.DataDir,
		searchTextColumn: config.SearchTextColumn,
		logger:           logger,
	}, nil
}

// Initialize sets up the database schema and connections.
func (s *SQLiteFTSStore) Initialize(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.initialized {
		return nil
	}

	dbPath := filepath.Join(s.dataDir, s.config.TableName+".db")

	// Ensure parent directory exists
	dir := filepath.Dir(dbPath)
	//nolint:gosec // user config directory/file permissions
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create database directory: %w", err)
	}

	// Open database directly using sqlx
	dsn := "file:" + dbPath + "?cache=shared&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" // modernc _pragma form (bughunt 2026-11-07)
	rawDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}

	db := sqlx.NewDb(rawDB, "sqlite")

	// SQLite writes must be serialized
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Hour)

	// Apply pragmas
	for _, pragma := range []string{
		"PRAGMA foreign_keys=ON",
		"PRAGMA busy_timeout=5000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil { //nolint:mutexio // one-time init guarded by initialized flag
			db.Close() //nolint:mutexio // one-time init cleanup path
			return fmt.Errorf("failed to set pragma: %w", err)
		}
	}

	s.db = db

	// Initialize schema
	if err := s.initSchema(ctx); err != nil {
		db.Close() //nolint:mutexio // one-time init cleanup path
		return fmt.Errorf("failed to initialize schema: %w", err)
	}

	s.initialized = true
	s.logger.Info("FTS store initialized",
		"table", s.config.TableName,
		"path", dbPath,
		"fts5", s.hasFTS5,
	)
	return nil
}

// HasFTS5 returns true if FTS5 full-text search is available.
func (s *SQLiteFTSStore) HasFTS5() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasFTS5
}

// initSchema creates the database tables and indexes.
func (s *SQLiteFTSStore) initSchema(ctx context.Context) error {
	// Create main table
	if len(s.config.Schema) > 0 {
		if _, err := s.db.ExecContext(ctx, s.config.Schema[0]); err != nil {
			return fmt.Errorf("failed to create main table: %w", err)
		}
	}

	// FIX #0020: Run schema migrations for backward compatibility
	// This adds columns that may be missing from older database versions
	if err := s.migrateSchema(ctx); err != nil {
		s.logger.Warn("Schema migration had issues", "error", err)
		// Continue anyway - the table exists, just may lack some columns
	}

	// Backfill search_text for rows written before the column existed.
	s.backfillSearchText(ctx)

	// Try to create FTS5 virtual table
	if len(s.config.Schema) > 1 {
		_, err := s.db.ExecContext(ctx, s.config.Schema[1])
		if err != nil {
			// FTS5 not available
			s.logger.Warn("FTS5 not available, using LIKE-based search (slower)",
				"error", err,
				"hint", "Install SQLite with FTS5 support for better search performance",
			)
			s.hasFTS5 = false
			return nil
		}

		// FTS5 is available, create triggers
		s.hasFTS5 = true
		for _, trigger := range s.config.Triggers {
			if _, err := s.db.ExecContext(ctx, trigger); err != nil {
				return fmt.Errorf("failed to create FTS trigger: %w", err)
			}
		}
	} else {
		// No FTS5 schema
		s.hasFTS5 = false
	}

	return nil
}

// migrateSchema applies schema migrations through the central registry
// (internal/migrate; contract in docs/workflows/migrations.md). The table
// DDL itself runs first via initSchema (CREATE TABLE IF NOT EXISTS), so
// registry step 1 covers the post-table column additions the old
// hand-rolled loop performed.
func (s *SQLiteFTSStore) migrateSchema(ctx context.Context) error {
	reg, err := s.migrationRegistry()
	if err != nil {
		return err
	}
	// Pre-registry databases already carry these columns (added by the
	// old addColumnIfMissing loop) with user_version 0; the guards skip
	// the DDL and record the version. Fresh databases run every step.
	if aerr := reg.Apply(s.db.DB, s.logger); aerr != nil {
		return aerr
	}
	// SearchText stores: legacy databases may still carry the pre-search_text
	// FTS pair — triggers that INSERT content into the virtual table and a
	// virtual table whose columns are (content, domain). With the column now
	// added, inserts specifying search_text succeed but the FTS index and
	// sync triggers are wrong (indexed text = raw content or nothing). Detect
	// the stale trigger body and rebuild the whole FTS pair to match the
	// current schema SQL. Idempotent: a current-schema trigger body contains
	// search_text and is left alone.
	if s.searchTextColumn {
		if err := s.rebuildLegacyFTSPair(ctx); err != nil {
			s.logger.Warn("FTS pair rebuild had issues", "error", err)
		}
	}
	return nil
}

// rebuildLegacyFTSPair drops and recreates the FTS5 virtual table and sync
// triggers when the on-disk trigger bodies predate the search_text column.
// Rows are reindexed via the caller's backfill (FTS5 external-content tables
// rebuilt empty here; 'rebuild' command re-syncs from the content table).
func (s *SQLiteFTSStore) rebuildLegacyFTSPair(ctx context.Context) error {
	// Inspect the first INSERT trigger's body for the search_text marker.
	var sqlText string
	q := fmt.Sprintf("SELECT sql FROM sqlite_master WHERE type='trigger' AND name LIKE '%%_ai' AND tbl_name='%s' LIMIT 1", s.config.TableName)
	if err := s.db.QueryRowContext(ctx, q).Scan(&sqlText); err != nil {
		if err == sql.ErrNoRows {
			return nil // no triggers yet; initSchema will create current ones
		}
		return fmt.Errorf("trigger introspection failed: %w", err)
	}
	if strings.Contains(sqlText, "search_text") {
		return nil // current schema
	}

	s.logger.Info("Rebuilding legacy FTS pair for search_text schema",
		"table", s.config.TableName, "fts", s.config.FTS5Table)

	// Drop old triggers (all three), then the stale virtual table.
	for _, suffix := range []string{"_ai", "_ad", "_au"} {
		var name string
		nq := fmt.Sprintf("SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE '%%%s' AND tbl_name='%s' LIMIT 1", suffix, s.config.TableName)
		if err := s.db.QueryRowContext(ctx, nq).Scan(&name); err == nil && name != "" {
			if _, err := s.db.ExecContext(ctx, "DROP TRIGGER IF EXISTS "+name); err != nil {
				return fmt.Errorf("drop trigger %s: %w", name, err)
			}
		}
	}
	if _, err := s.db.ExecContext(ctx, "DROP TABLE IF EXISTS "+s.config.FTS5Table); err != nil {
		return fmt.Errorf("drop stale fts table: %w", err)
	}

	// Recreate FTS virtual table + triggers from the current schema SQL.
	if len(s.config.Schema) > 1 {
		if _, err := s.db.ExecContext(ctx, s.config.Schema[1]); err != nil {
			return fmt.Errorf("recreate fts table: %w", err)
		}
	}
	for _, trigger := range s.config.Triggers {
		if _, err := s.db.ExecContext(ctx, trigger); err != nil {
			return fmt.Errorf("recreate trigger: %w", err)
		}
	}

	// Reindex: FTS5 external-content rebuild syncs the virtual table from
	// the content table. If unavailable (LIKE fallback), backfill still
	// populated search_text so searches work.
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO "+s.config.FTS5Table+"("+s.config.FTS5Table+", search_text) SELECT 'rebuild', search_text FROM "+s.config.TableName); err != nil {
		s.logger.Debug("fts rebuild command failed (non-fatal)", "error", err)
	}
	return nil
}

// backfillSearchText populates search_text for legacy rows that predate the
// column. For distilled JSON payloads it stores the canonical comparable
// text (lesson principle / procedure title+steps); other content passes
// through unchanged. Rows with empty content need no backfill. Failures are
// logged and non-fatal: search falls back to whatever text exists.
func (s *SQLiteFTSStore) backfillSearchText(ctx context.Context) {
	if !s.searchTextColumn {
		return
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT rowid, domain, content FROM `+s.config.TableName+` WHERE search_text = ''`)
	if err != nil {
		s.logger.Debug("search_text backfill query failed", "error", err)
		return
	}
	type pending struct {
		rowid int64
		text  string
	}
	var todo []pending
	for rows.Next() {
		var rowid int64
		var domain, content string
		if err := rows.Scan(&rowid, &domain, &content); err != nil {
			continue
		}
		todo = append(todo, pending{rowid: rowid, text: canonicalDedupeText(domain, content)})
	}
	if err := rows.Err(); err != nil {
		s.logger.Debug("search_text backfill scan failed", "error", err)
	}
	rows.Close() //nolint:sqlclosecheck // closed before the update loop so UPDATEs don't run under an open read cursor
	for _, p := range todo {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE `+s.config.TableName+` SET search_text = ? WHERE rowid = ?`, p.text, p.rowid); err != nil {
			s.logger.Debug("search_text backfill update failed", "rowid", p.rowid, "error", err)
		}
	}
	if len(todo) > 0 {
		s.logger.Info("search_text backfilled", "table", s.config.TableName, "rows", len(todo))
	}
}

// migrationRegistry builds this store's declared schema history. Column
// types match the fresh DDL exactly (H7, bughunt 2026-09-04): the old
// hardcoded "TEXT" for every column gave version/is_current TEXT affinity
// on migrated DBs, so COALESCE(MAX(version),0) compared lexicographically
// and version stalled at 9 (MAX('10','9')='9' → duplicate "version 10"
// rows forever). last_accessed_at/parent_id/search_text are genuinely
// TEXT; version/is_current are INTEGER (episodic.go DDL) and keep their
// default-free ADD form (SQLite column default applies per-add).
func (s *SQLiteFTSStore) migrationRegistry() (*migrate.Registry, error) {
	addCol := func(version int, name, column, colType, defaultVal string) migrate.Migration {
		return migrate.Migration{
			Version: version,
			Name:    name,
			SQL: fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s %s",
				s.config.TableName, column, colType, defaultVal),
			Guard: func(db *sql.DB) (bool, error) {
				needed, err := migrate.ColumnExists(db, s.config.TableName, column)
				return !needed, err
			},
		}
	}
	steps := []migrate.Migration{
		addCol(1, "add last_accessed_at", "last_accessed_at", "TEXT", "DEFAULT ''"),
		addCol(2, "add parent_id", "parent_id", "TEXT", "DEFAULT ''"),
		addCol(3, "add is_current", "is_current", "INTEGER", "DEFAULT 1"),
		addCol(4, "add version", "version", "INTEGER", "DEFAULT 1"),
	}
	// search_text KEEPS version 5: databases created before the scope
	// column recorded user_version=5 for it, and Apply skips steps
	// <= current — renumbering it would silently skip the scope ALTER on
	// every existing search_text store. The scope column takes the next
	// free slot per store shape.
	if s.searchTextColumn {
		steps = append(steps, addCol(5, "add search_text", "search_text", "TEXT", "DEFAULT ''"))
	}
	scopeVersion := len(steps) + 1
	// Scope column (01-scope-schema T2): recall-scope defense-in-depth.
	// Every legacy row backfills to 'global' (the column default covers
	// fresh ALTERs; the explicit UPDATE pins rows predating the column
	// so no existing memory disappears from recall). The portable truth
	// stays metadata["scope"] (dual-store/memvid paths read metadata).
	// NEVER touch the FTS index table here — content-table column only.
	steps = append(steps, addCol(scopeVersion, "add scope", "scope", "TEXT", "NOT NULL DEFAULT 'global'"))
	// Backfill: the explicit UPDATE is the pinned backfill contract for
	// legacy databases whose rows predate the column entirely (the ALTER's
	// DEFAULT covers fresh adds). Idempotent by construction: the guard
	// skips when no row is pending, and the WHERE clause is a no-op after.
	steps = append(steps, migrate.Migration{
		Version: scopeVersion + 1,
		Name:    "backfill scope to global",
		SQL:     fmt.Sprintf("UPDATE %s SET scope = 'global' WHERE scope IS NULL OR scope = ''", s.config.TableName),
		Guard: func(db *sql.DB) (bool, error) {
			exists, err := migrate.ColumnExists(db, s.config.TableName, "scope")
			if err != nil {
				return false, err
			}
			if !exists {
				// Table absent (fresh create runs after migrations) —
				// skip; the fresh DDL already carries the column.
				return false, nil
			}
			var pending int
			// #nosec G201 -- TableName is a whitelisted config value (const table
			// names like "episodic_memories"), not user input — same pin as the
			// G202 suppressions on the queries below.
			if err := db.QueryRow(fmt.Sprintf(
				`SELECT COUNT(*) FROM %s WHERE scope IS NULL OR scope = ''`,
				s.config.TableName)).Scan(&pending); err != nil {
				return false, err
			}
			return pending > 0, nil
		},
	})
	// #196: pad legacy variable-width timestamps (RFC3339Nano trimmed
	// trailing fraction zeros, so lexical WHERE/ORDER BY inverted on
	// trailing-zero collisions) to the fixed 30-char shape IsoTime
	// writes. Runs after the column-add steps so created_at /
	// last_accessed_at exist. Idempotent via the pending guard and the
	// narrow legacy-shape WHERE clause. Episodic lands at version 7.
	if len(s.config.TimestampColumns) > 0 {
		steps = append(steps, s.padTimestampsStep(len(steps)+1))
	}
	return migrate.NewRegistry("memory/"+s.config.TableName, steps)
}

// GetDB returns the underlying sqlx.DB for custom queries.
func (s *SQLiteFTSStore) GetDB() *sqlx.DB {
	return s.db
}

// HasFTS5Public returns whether FTS5 is available.
func (s *SQLiteFTSStore) HasFTS5Public() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasFTS5
}

// Store executes a store operation.
// Note: RLock released before I/O per CLAUDE.md "no mutex across I/O" rule.
// Race window: Close() could fire between unlock and ExecContext.
// Mitigation: ExecContext returns "database is closed" error, caller handles gracefully.
// This is a shutdown-edge-case only; normal operation is unaffected.
func (s *SQLiteFTSStore) Store(ctx context.Context, query string, args ...any) error {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

// Delete executes a delete operation.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
// Returns ErrNotFound if no rows are deleted.
func (s *SQLiteFTSStore) Delete(ctx context.Context, query string, args ...any) error {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}

	return nil
}

// DeleteByIDs removes multiple items by ID.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
func (s *SQLiteFTSStore) DeleteByIDs(ctx context.Context, tableName string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return 0, errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf("DELETE FROM %s WHERE id IN (%s)", tableName, strings.Join(placeholders, ",")) //nolint:gosec // table name from FTSConfig, not user input
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("failed to delete items: %w", err)
	}

	deleted, _ := result.RowsAffected()
	return int(deleted), nil
}

// Count returns the total number of items.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
func (s *SQLiteFTSStore) Count(ctx context.Context, tableName string) (int, error) {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return 0, errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	var count int
	err := s.db.QueryRowxContext(ctx, "SELECT COUNT(*) FROM "+tableName).Scan(&count) //nolint:gosec // table name from FTSConfig, not user input
	// #nosec G202 -- tableName is whitelisted config value, not user input
	return count, err
}

// GetOldestTimestamp returns the created_at of the oldest item.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
func (s *SQLiteFTSStore) GetOldestTimestamp(ctx context.Context, tableName string) (*time.Time, error) {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return nil, errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	var ts sql.NullString
	err := s.db.QueryRowxContext(ctx, "SELECT MIN(created_at) FROM "+tableName).Scan(&ts) //nolint:gosec // table name from FTSConfig, not user input
	// #nosec G202 -- tableName is whitelisted config value, not user input
	if err != nil {
		return nil, err
	}

	if !ts.Valid || ts.String == "" {
		return nil, ErrNotFound
	}

	t, err := time.Parse(time.RFC3339Nano, ts.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// GetNewestTimestamp returns the created_at of the newest item.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
func (s *SQLiteFTSStore) GetNewestTimestamp(ctx context.Context, tableName string) (*time.Time, error) {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return nil, errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	var ts sql.NullString
	err := s.db.QueryRowxContext(ctx, "SELECT MAX(created_at) FROM "+tableName).Scan(&ts) //nolint:gosec // table name from FTSConfig, not user input
	// #nosec G202 -- tableName is whitelisted config value, not user input
	if err != nil {
		return nil, err
	}

	if !ts.Valid || ts.String == "" {
		return nil, ErrNotFound
	}

	t, err := time.Parse(time.RFC3339Nano, ts.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Close releases all resources.
func (s *SQLiteFTSStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.initialized {
		return nil
	}

	s.initialized = false
	if s.db != nil {
		return s.db.Close() //nolint:mutexio // one-time teardown; initialized flag prevents re-entry
	}
	return nil
}

// Ensure SQLiteFTSStore implements io.Closer
var _ io.Closer = (*SQLiteFTSStore)(nil)

// escapeLikeWildcards escapes SQLite LIKE wildcard characters (% and _) and the
// escape character (backslash) itself in user-supplied query strings to prevent
// unintended pattern matching or wildcard injection via the escape prefix.
// The corresponding queries use `ESCAPE '\'` semantics.
func escapeLikeWildcards(s string) string {
	// Escape the escape character first, before introducing new backslashes.
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}

// FindDuplicateGroups finds groups of items with identical content exceeding the threshold.
// Note: RLock released before I/O per CLAUDE.md -- see Store() for rationale.
func (s *SQLiteFTSStore) FindDuplicateGroups(ctx context.Context, tableName string, thresholdChars int) ([][]string, error) {
	s.mu.RLock()
	if !s.initialized {
		s.mu.RUnlock()
		return nil, errors.New("FTS store not initialized")
	}
	s.mu.RUnlock()

	rows, err := s.db.QueryxContext(ctx, `
		SELECT GROUP_CONCAT(id, ','), content, COUNT(*) as cnt
		FROM `+tableName+`
		WHERE LENGTH(content) > ?
		GROUP BY content
		HAVING cnt > 1
	`, thresholdChars) //nolint:gosec // table name from FTSConfig, not user input
	// #nosec G202 -- tableName is whitelisted config value, not user input
	if err != nil {
		return nil, fmt.Errorf("failed to find duplicates: %w", err)
	}
	defer rows.Close()

	var groups [][]string
	for rows.Next() {
		var idsStr, content string
		var count int
		if err := rows.Scan(&idsStr, &content, &count); err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		ids := strings.Split(idsStr, ",")
		groups = append(groups, ids)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return groups, nil
}

// generateUUID creates a new UUID v4 string.
func generateUUID() string {
	return uuid.New().String()
}

// Initialized returns whether the store has been initialized.
func (s *SQLiteFTSStore) Initialized() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.initialized
}

// ScanRowConfig holds parameters that vary between EpisodicMemory and TaskMemory
// when scanning SQL rows into MemoryResult slices.
type ScanRowConfig struct {
	// MemoryType is the type label (MemoryTypeEpisodic or MemoryTypeTask).
	MemoryType MemoryType
	// SourceFmt is the source label. Use a fixed string like "episodic" or
	// a format string with one %s for the category/domain value.
	SourceFmt string
}

// ScanResults scans database rows into a MemoryResult slice using the shared
// logic previously duplicated across EpisodicMemory and TaskMemory. Each row
// must produce columns: id, content, category_or_domain, metadata_json,
// created_at[, rank].  When hasRank is true an additional float64 rank column
// is expected.
func (s *SQLiteFTSStore) ScanResults(rows *sql.Rows, hasRank bool, cfg ScanRowConfig) ([]MemoryResult, error) {
	var results []MemoryResult

	for rows.Next() {
		var id, content, category, metaJSON, createdAtStr string
		var rank float64

		var err error
		if hasRank {
			err = rows.Scan(&id, &content, &category, &metaJSON, &createdAtStr, &rank)
		} else {
			err = rows.Scan(&id, &content, &category, &metaJSON, &createdAtStr)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		createdAt, err := time.Parse(time.RFC3339Nano, createdAtStr)
		if err != nil {
			// RFC3339Nano drops trailing zeros when formatting, so a
			// timestamp like .8091 parses fine, but a malformed string
			// must not silently become the zero time (it would sort to
			// the very front of DESC-ordered listings).
			return nil, fmt.Errorf("failed to parse created_at %q: %w", createdAtStr, err)
		}

		// Build the source label
		source := cfg.SourceFmt
		if strings.Contains(source, "%") {
			source = fmt.Sprintf(source, category)
		}

		metadata := ParseMetadata(metaJSON)
		results = append(results, MemoryResult{
			Memory: Memory{
				ID:        id,
				Content:   content,
				Type:      memoryTypeFromCategory(category, cfg.MemoryType),
				Category:  category,
				Metadata:  metadata,
				CreatedAt: createdAt,
				// Scope recovery (01-scope-schema): metadata["scope"] is
				// the portable truth; missing marker = legacy -> global.
				Scope: scopeFromMetadata(metadata),
			},
			RelevanceScore: sqlite.NormalizeRank(rank),
			Source:         source,
		})
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return results, nil
}

// memoryTypeFromCategory recovers the epistemic memory type from the stored
// category. Epistemic memories (claim/decision/prediction/question) are
// persisted in the episodic table with their type as the category, so the
// category is authoritative for them; everything else keeps the store's
// default type.
func memoryTypeFromCategory(category string, defaultType MemoryType) MemoryType {
	switch MemoryType(category) {
	case MemoryTypeClaim, MemoryTypeDecision, MemoryTypePrediction, MemoryTypeQuestion:
		return MemoryType(category)
	case TypeLesson, TypeProcedure:
		// Distilled memories (leaf 15) live in the task table with their
		// distill kind as the domain/category.
		return MemoryType(category)
	default:
		return defaultType
	}
}
