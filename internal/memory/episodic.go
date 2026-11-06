package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/pkg/sqlite"
)

const (
	// SQL for creating the episodic memories table
	createEpisodicTableSQL = `
CREATE TABLE IF NOT EXISTS episodic_memories (
    id               TEXT PRIMARY KEY,
    content          TEXT NOT NULL,
    category         TEXT NOT NULL DEFAULT 'conversation',
    metadata_json    TEXT NOT NULL DEFAULT '{}',
    created_at       TEXT NOT NULL,
    last_accessed_at TEXT NOT NULL DEFAULT '',
    version          INTEGER DEFAULT 1,
    parent_id        TEXT REFERENCES episodic_memories(id),
    is_current       INTEGER DEFAULT 1
)`

	// SQL for creating the FTS5 virtual table
	createEpisodicFTSSQL = `
CREATE VIRTUAL TABLE IF NOT EXISTS episodic_fts
USING fts5(content, category, content='episodic_memories', content_rowid='rowid')`

	// Triggers to keep FTS index in sync
	triggerEpisodicInsert = `
CREATE TRIGGER IF NOT EXISTS episodic_fts_ai AFTER INSERT ON episodic_memories BEGIN
    INSERT INTO episodic_fts(rowid, content, category)
    VALUES (new.rowid, new.content, new.category);
END`

	triggerEpisodicDelete = `
CREATE TRIGGER IF NOT EXISTS episodic_fts_ad AFTER DELETE ON episodic_memories BEGIN
    INSERT INTO episodic_fts(episodic_fts, rowid, content, category)
    VALUES ('delete', old.rowid, old.content, old.category);
END`

	triggerEpisodicUpdate = `
CREATE TRIGGER IF NOT EXISTS episodic_fts_au AFTER UPDATE ON episodic_memories BEGIN
    INSERT INTO episodic_fts(episodic_fts, rowid, content, category)
    VALUES ('delete', old.rowid, old.content, old.category);
    INSERT INTO episodic_fts(rowid, content, category)
    VALUES (new.rowid, new.content, new.category);
END`
)

// EpisodicMemory stores and retrieves conversation and interaction history.
// It uses SQLite with FTS5 for full-text search when available, falling back
// to LIKE-based queries when FTS5 is not compiled into SQLite.
type EpisodicMemory struct {
	store  *SQLiteFTSStore
	logger *slog.Logger

	// Background goroutine tracking for last_accessed_at updates.
	wg           sync.WaitGroup
	shutdownCtx  context.Context
	shutdownFunc context.CancelFunc
}

// sharedStore exposes the underlying SQLite store so the vote table can
// share its DB handle. Returns nil when episodic is uninitialized.
func (e *EpisodicMemory) sharedStore() *SQLiteFTSStore {
	if e == nil {
		return nil
	}
	return e.store
}

// EpisodicConfig holds configuration for episodic memory.
type EpisodicConfig struct {
	// DataDir is the directory for database files.
	DataDir string
	// Logger for operations.
	Logger *slog.Logger
}

// NewEpisodicMemory creates a new episodic memory instance.
func NewEpisodicMemory(cfg EpisodicConfig) (*EpisodicMemory, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	// Create the shared FTS store with episodic-specific config
	storeCfg := FTSConfig{
		TableName:     "episodic_memories",
		FTS5Table:     "episodic_fts",
		CategoryField: "category",
		DataDir:       cfg.DataDir,
		Schema:        []string{createEpisodicTableSQL, createEpisodicFTSSQL},
		Triggers:      []string{triggerEpisodicInsert, triggerEpisodicDelete, triggerEpisodicUpdate},
	}

	store, err := NewSQLiteFTSStore(storeCfg, cfg.Logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create episodic store: %w", err)
	}

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	return &EpisodicMemory{
		store:        store,
		logger:       cfg.Logger,
		shutdownCtx:  shutdownCtx,
		shutdownFunc: shutdownCancel,
	}, nil
}

// Initialize sets up the database schema and connections.
func (e *EpisodicMemory) Initialize(ctx context.Context) error {
	return e.store.Initialize(ctx)
}

// HasFTS5 returns true if FTS5 full-text search is available.
// When false, search falls back to slower LIKE-based queries.
func (e *EpisodicMemory) HasFTS5() bool {
	return e.store.HasFTS5()
}

// Store persists a new episodic memory.
// Returns the unique ID of the stored item.
func (e *EpisodicMemory) Store(ctx context.Context, content, category string, metadata map[string]any) (string, error) {
	if !e.store.HasFTS5Public() {
		e.logger.Debug("Storing without FTS5 (slower search)")
	}

	id := generateUUID()
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	metaJSON := (&Memory{Metadata: metadata}).MetadataJSON()

	// Extract versioning fields from metadata to populate SQL columns
	var parentID sql.NullString
	var version sql.NullInt64
	var isCurrent sql.NullInt64

	if metadata != nil {
		if pid, ok := metadata["parent_id"].(string); ok && pid != "" {
			parentID = sql.NullString{String: pid, Valid: true}
		}
		if v, ok := metadata["version"]; ok {
			switch n := v.(type) {
			case int:
				version = sql.NullInt64{Int64: int64(n), Valid: true}
			case float64:
				version = sql.NullInt64{Int64: int64(n), Valid: true}
			}
		}
		if ic, ok := metadata["is_current"]; ok {
			switch n := ic.(type) {
			case int:
				isCurrent = sql.NullInt64{Int64: int64(n), Valid: true}
			case float64:
				isCurrent = sql.NullInt64{Int64: int64(n), Valid: true}
			}
		}
	}

	// Default is_current to 1 when not explicitly set
	if !isCurrent.Valid {
		isCurrent = sql.NullInt64{Int64: 1, Valid: true}
	}
	// Default version to 1 when not explicitly set
	if !version.Valid {
		version = sql.NullInt64{Int64: 1, Valid: true}
	}

	err := e.store.Store(ctx,
		`INSERT INTO episodic_memories (id, content, category, metadata_json, created_at, last_accessed_at, version, parent_id, is_current)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, content, category, metaJSON, nowISO, nowISO, version, parentID, isCurrent,
	)
	if err != nil {
		return "", fmt.Errorf("failed to store memory: %w", err)
	}

	e.logger.Debug("Stored episodic memory", "id", id, "category", category)
	return id, nil
}

// Search finds episodic memories matching the query.
// Uses FTS5 when available, falls back to LIKE-based queries otherwise.
func (e *EpisodicMemory) Search(ctx context.Context, query string, limit int) ([]MemoryResult, error) {
	return e.SearchOptions(ctx, SearchParams{Query: query, Limit: limit})
}

// SearchOptions finds episodic memories with full option control.
func (e *EpisodicMemory) SearchOptions(ctx context.Context, p SearchParams) ([]MemoryResult, error) {
	if !e.store.Initialized() {
		return nil, errors.New("episodic memory not initialized")
	}

	op := "AND"
	if p.MatchAny {
		op = "OR"
	}
	var safeQuery string
	if p.PrefixTerms {
		safeQuery = sqlite.SanitizeQueryOpPrefixes(p.Query, op)
	} else {
		safeQuery = sqlite.SanitizeQueryOp(p.Query, op)
	}
	if safeQuery == "" {
		return e.GetRecent(ctx, p.Limit)
	}

	hasFTS5 := e.store.HasFTS5Public()
	db := e.store.GetDB()

	var rows *sql.Rows
	var err error

	if hasFTS5 {
		// Use FTS5 for efficient full-text search
		rows, err = db.QueryContext(ctx, `
			SELECT
				m.id, m.content, m.category, m.metadata_json, m.created_at,
				f.rank
			FROM episodic_fts f
			JOIN episodic_memories m ON m.rowid = f.rowid
			WHERE episodic_fts MATCH ?
			ORDER BY f.rank
			LIMIT ?
		`, safeQuery, p.Limit)
	} else {
		// Fallback to LIKE-based search (slower but works without FTS5)
		// Note: ESCAPE '\' uses a Go raw string literal, so backslash has no special meaning
		// in the string itself - the raw backslash is correctly passed to SQLite as the
		// escape character for LIKE pattern matching.
		escapedQuery := escapeLikeWildcards(p.Query)
		likePattern := "%" + escapedQuery + "%"
		rows, err = db.QueryContext(ctx, `
			SELECT id, content, category, metadata_json, created_at
			FROM episodic_memories
			WHERE content LIKE ? ESCAPE '\' OR category LIKE ? ESCAPE '\'
			ORDER BY rowid DESC
			LIMIT ?
		`, likePattern, likePattern, p.Limit)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to search: %w", err)
	}

	results, err := e.scanResults(rows, hasFTS5)
	if cerr := rows.Close(); cerr != nil {
		e.logger.Debug("rows.Close error after scanResults", "error", cerr)
	}

	if err != nil {
		return nil, err
	}

	// Update last_accessed_at asynchronously to avoid blocking.
	// Copy IDs to avoid a data race on the results slice backing array: the
	// caller may reuse or replace the slice after Return, and while
	// updateLastAccessed extracts its own ids []string internally, the
	// goroutine must not depend on the caller's slice still being valid.
	// Tracked via e.wg so Close() can wait for in-flight updates; uses the
	// store's shutdown context so updates are cancelled on shutdown.
	memoryIDs := make([]string, len(results))
	for i, r := range results {
		memoryIDs[i] = r.Memory.ID
	}
	e.wg.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				e.logger.Debug("updateLastAccessedByIDs panic recovered", "reason", r)
			}
		}()

		updateCtx, cancel := context.WithTimeout(e.shutdownCtx, 5*time.Second)
		defer cancel()
		if err := e.updateLastAccessedByIDs(updateCtx, memoryIDs); err != nil {
			e.logger.Warn("Failed to update last_accessed_at", "error", err)
		}
	})

	return results, nil
}

// updateLastAccessedByIDs updates the last_accessed_at timestamp for memories
// identified by the given IDs. This variant accepts raw IDs rather than full
// MemoryResult structs, callers should pass a copied ID slice to avoid data
// races on the original search-results slice.
func (e *EpisodicMemory) updateLastAccessedByIDs(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	return e.updateLastAccessedByIDsImpl(ctx, nowISO, ids)
}

// updateLastAccessedByIDsImpl is the shared implementation for the above two
// methods; it builds and executes the UPDATE … WHERE id IN (...) statement.
func (e *EpisodicMemory) updateLastAccessedByIDsImpl(ctx context.Context, nowISO string, ids []string) error {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids)+1)
	args[0] = nowISO
	for i, id := range ids {
		placeholders[i] = "?"
		args[i+1] = id
	}

	// #nosec G201 -- all values use ? placeholders; IN clause is safe
	//nolint:gosec // parameterized query
	query := fmt.Sprintf("UPDATE episodic_memories SET last_accessed_at = ? WHERE id IN (%s)", strings.Join(placeholders, ","))

	_, err := e.store.GetDB().ExecContext(ctx, query, args...)
	return err
}

// GetRecent retrieves the most recent episodic memories.
func (e *EpisodicMemory) GetRecent(ctx context.Context, limit int) ([]MemoryResult, error) {
	if !e.store.Initialized() {
		return nil, errors.New("episodic memory not initialized")
	}

	rows, err := e.store.GetDB().QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		ORDER BY rowid DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get recent: %w", err)
	}
	defer rows.Close()

	return e.scanResults(rows, false)
}

// GetByCategory retrieves memories filtered to a specific category.
func (e *EpisodicMemory) GetByCategory(ctx context.Context, category string, limit int) ([]MemoryResult, error) {
	rows, err := e.store.GetDB().QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		WHERE category = ?
		ORDER BY rowid DESC
		LIMIT ?
	`, category, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get by category: %w", err)
	}
	defer rows.Close()

	return e.scanResults(rows, false)
}

// GetNewestByCategoryAndMetadata returns the newest (rowid-desc) memory in
// category whose metadata_json carries `"key":"value"` for the given pair.
// Direct row scan rather than a full-category fetch: keyed lookups must not
// degrade into a bounded newest-N scan that misses once the category grows
// (the L0 progress marker consumed GetByCategory(200) this way and lost
// suppression for any session whose newest marker fell outside the window —
// bughunt 2026-10-14). json_extract on the metadata document; ok=false when
// no row matches.
func (e *EpisodicMemory) GetNewestByCategoryAndMetadata(ctx context.Context, category, key, value string) (MemoryResult, bool, error) {
	rows, err := e.store.GetDB().QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		WHERE category = ?
		  AND json_extract(metadata_json, '$.' || ?) = ?
		ORDER BY rowid DESC
		LIMIT 1
	`, category, key, value)
	if err != nil {
		return MemoryResult{}, false, fmt.Errorf("failed keyed category lookup: %w", err)
	}
	defer rows.Close()

	results, err := e.scanResults(rows, false)
	if err != nil {
		return MemoryResult{}, false, err
	}
	if len(results) == 0 {
		return MemoryResult{}, false, nil
	}
	return results[0], true, nil
}

// GetByTimeRange retrieves memories within a time range.
func (e *EpisodicMemory) GetByTimeRange(ctx context.Context, start, end time.Time, limit int) ([]MemoryResult, error) {
	rows, err := e.store.GetDB().QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		WHERE created_at >= ? AND created_at <= ?
		ORDER BY rowid DESC
		LIMIT ?
	`, start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get by time range: %w", err)
	}
	defer rows.Close()

	return e.scanResults(rows, false)
}

// GetOldMemories retrieves memories older than the given time.
func (e *EpisodicMemory) GetOldMemories(ctx context.Context, olderThan time.Time, limit int) ([]MemoryResult, error) {
	rows, err := e.store.GetDB().QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		WHERE created_at < ?
		ORDER BY created_at ASC
		LIMIT ?
	`, olderThan.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get old memories: %w", err)
	}
	defer rows.Close()

	return e.scanResults(rows, false)
}

// Delete removes a memory by ID.
func (e *EpisodicMemory) Delete(ctx context.Context, id string) error {
	return e.store.Delete(ctx, "DELETE FROM episodic_memories WHERE id = ?", id)
}

// GetByID retrieves a single memory by its ID.
// Returns nil, nil if the memory is not found.
func (e *EpisodicMemory) GetByID(ctx context.Context, id string) (*MemoryResult, error) {
	if !e.store.Initialized() {
		return nil, errors.New("episodic memory not initialized")
	}

	row := e.store.GetDB().QueryRowxContext(ctx, `
		SELECT id, content, category, metadata_json, created_at
		FROM episodic_memories
		WHERE id = ?
	`, id)

	var memID, content, category, metaJSON, createdAtStr string
	err := row.Scan(&memID, &content, &category, &metaJSON, &createdAtStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get memory by ID: %w", err)
	}

	createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)
	mem := Memory{
		ID:        memID,
		Content:   content,
		Type:      MemoryTypeEpisodic,
		Category:  category,
		Metadata:  ParseMetadata(metaJSON),
		CreatedAt: createdAt,
	}
	// Scope recovery (01-scope-schema): metadata["scope"] is the portable
	// truth; missing marker = legacy row -> global.
	mem.Scope = scopeFromMetadata(mem.Metadata)

	return &MemoryResult{
		Memory: mem,
		Source: "episodic",
	}, nil
}

// DeleteByIDs removes multiple memories by ID.
func (e *EpisodicMemory) DeleteByIDs(ctx context.Context, ids []string) (int, error) {
	return e.store.DeleteByIDs(ctx, "episodic_memories", ids)
}

// Count returns the total number of episodic memories.
func (e *EpisodicMemory) Count(ctx context.Context) (int, error) {
	return e.store.Count(ctx, "episodic_memories")
}

// GetOldestTimestamp returns the created_at of the oldest memory.
func (e *EpisodicMemory) GetOldestTimestamp(ctx context.Context) (*time.Time, error) {
	return e.store.GetOldestTimestamp(ctx, "episodic_memories")
}

// GetNewestTimestamp returns the created_at of the newest memory.
func (e *EpisodicMemory) GetNewestTimestamp(ctx context.Context) (*time.Time, error) {
	return e.store.GetNewestTimestamp(ctx, "episodic_memories")
}

// Close releases all resources. It cancels the shutdown context to stop
// background goroutines, waits for in-flight updates to complete, then
// closes the underlying store.
func (e *EpisodicMemory) Close() error {
	if e.shutdownFunc != nil {
		e.shutdownFunc()
	}
	e.wg.Wait()
	return e.store.Close()
}

// scanResults scans database rows into MemoryResult slice.
// Delegates to the shared SQLiteFTSStore.ScanResults implementation.
func (e *EpisodicMemory) scanResults(rows *sql.Rows, hasRank bool) ([]MemoryResult, error) {
	return e.store.ScanResults(rows, hasRank, ScanRowConfig{
		MemoryType: MemoryTypeEpisodic,
		SourceFmt:  "episodic",
	})
}

// Ensure EpisodicMemory implements io.Closer
var _ io.Closer = (*EpisodicMemory)(nil)
