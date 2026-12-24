// Package vector provides semantic memory search using vector embeddings.
package vector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	//nolint:revive // blank import registers the sqlite3 driver (cgo build) or its graceful !cgo stub twin (issue #264)
	_ "github.com/mattn/go-sqlite3"
)

// ShardStats holds statistics about a vector shard.
type ShardStats struct {
	Dimension      int    `json:"dimension"`
	M              int    `json:"M"`
	EFConstruction int    `json:"ef_construction"`
	EFSearch       int    `json:"ef_search"`
	VectorCount    int64  `json:"vector_count"`
	DatabaseSize   int64  `json:"database_size_bytes"`
	ShardID        string `json:"shard_id"`
}

// VectorShard is an HNSW-powered vector index backed by sqlite-vec.
type VectorShard struct {
	db             *sql.DB
	path           string
	dimension      int
	M              int
	efConstruction int
	efSearch       int
	provider       Provider
	shardID        string
	mu             sync.RWMutex
}

// VectorShardConfig holds configuration for a vector shard.
type VectorShardConfig struct {
	DBPath         string
	Dimension      int
	M              int
	EFConstruction int
	EFSearch       int
	Provider       Provider
	ShardID        string
}

const (
	DefaultM              = 16
	DefaultEFConstruction = 200
	DefaultEFSearch       = 50
)

// NewVectorShard creates a new vector shard.
func NewVectorShard(path string, dimension, M, efConstruction int) (*VectorShard, error) {
	cfg := VectorShardConfig{
		DBPath:         path,
		Dimension:      dimension,
		M:              M,
		EFConstruction: efConstruction,
		EFSearch:       DefaultEFSearch,
		ShardID:        filepath.Base(path),
	}
	return NewVectorShardFromConfig(cfg)
}

// NewVectorShardFromConfig creates a new vector shard from configuration.
func NewVectorShardFromConfig(cfg VectorShardConfig) (*VectorShard, error) {
	if cfg.Dimension <= 0 {
		return nil, fmt.Errorf("dimension must be positive: %d", cfg.Dimension)
	}
	if cfg.M <= 0 {
		cfg.M = DefaultM
	}
	if cfg.EFConstruction <= 0 {
		cfg.EFConstruction = DefaultEFConstruction
	}
	if cfg.EFSearch <= 0 {
		cfg.EFSearch = DefaultEFSearch
	}

	dbPath := cfg.DBPath
	if dbPath != "" && len(dbPath) > 1 && dbPath[0] == '~' {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		dbPath = filepath.Join(home, dbPath[1:])
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create directory %s: %w", filepath.Dir(dbPath), err)
	}

	// Note: uses the cgo "sqlite3" driver (github.com/mattn/go-sqlite3) because
	// sqlite-vec's vec0 virtual table requires the C sqlite extension registered
	// by the sqlite-vec-go-bindings/cgo package. The rest of the memory stack
	// uses the pure-Go "sqlite" (modernc.org/sqlite) driver. These two drivers
	// operate on different DB files and do not share WAL state.
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, fmt.Errorf("failed to set WAL mode: %w", err)
	}

	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return nil, fmt.Errorf("failed to set busy timeout: %w", err)
	}

	shard := &VectorShard{
		db:             db,
		path:           dbPath,
		dimension:      cfg.Dimension,
		M:              cfg.M,
		efConstruction: cfg.EFConstruction,
		efSearch:       cfg.EFSearch,
		provider:       cfg.Provider,
		shardID:        cfg.ShardID,
	}

	if err := shard.createIndex(); err != nil {
		// Shadowed-err note (bughunt round-1): createIndex's failure is a
		// NEW err here, so the deferred close above (which checks the
		// OUTER err) would not fire and db would leak. Close explicitly.
		db.Close()
		return nil, fmt.Errorf("failed to create index: %w", err)
	}

	return shard, nil
}

// OpenExisting opens an existing vector shard at the given path.
func OpenExisting(path string) (*VectorShard, error) {
	dbPath := path
	if len(path) > 1 && path[0] == '~' {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		dbPath = filepath.Join(home, path[1:])
	}

	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	var dimension int
	err = db.QueryRow(
		`SELECT dimension FROM vec_info WHERE name = 'embeddings' AND column = 'embedding'`,
	).Scan(&dimension)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to read shard metadata: %w", err)
	}

	shard := &VectorShard{
		db:        db,
		path:      dbPath,
		dimension: dimension,
		M:         DefaultM,
		efSearch:  DefaultEFSearch,
		shardID:   filepath.Base(path),
	}
	if err := shard.ensureUnitTypeColumn(); err != nil {
		db.Close()
		return nil, err
	}

	return shard, nil
}

// createIndex creates the vec0 virtual table and support tables.
func (s *VectorShard) createIndex() error {
	hnswSQL := fmt.Sprintf("CREATE VIRTUAL TABLE IF NOT EXISTS embeddings USING vec0(embedding float[%d])", s.dimension)
	if _, err := s.db.Exec(hnswSQL); err != nil {
		return fmt.Errorf("failed to create vec0 virtual table: %w", err)
	}

	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS metadata (
			memory_id TEXT PRIMARY KEY,
			content TEXT NOT NULL,
			shard_id TEXT,
			created_at TEXT DEFAULT (datetime('now')),
			unit_type TEXT
		)
	`); err != nil {
		return fmt.Errorf("failed to create metadata table: %w", err)
	}
	// Existing shard files keep the pre-unit_type table (CREATE IF NOT EXISTS
	// does not add columns). Search reads this column to tag hits.
	if err := s.ensureUnitTypeColumn(); err != nil {
		return err
	}

	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS embedding_rowids (
			memory_id TEXT PRIMARY KEY,
			rowid     INTEGER NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("failed to create rowid mapping table: %w", err)
	}

	return nil
}

// ensureUnitTypeColumn adds metadata.unit_type on shard files created before
// the column existed. Idempotent: a present column is a no-op, and a racing
// ALTER that loses is treated as success.
func (s *VectorShard) ensureUnitTypeColumn() error {
	var name string
	err := s.db.QueryRow(`SELECT name FROM pragma_table_info('metadata') WHERE name = 'unit_type'`).Scan(&name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("probe metadata.unit_type: %w", err)
	}
	if _, err := s.db.Exec(`ALTER TABLE metadata ADD COLUMN unit_type TEXT`); err != nil {
		if strings.Contains(err.Error(), "duplicate column") {
			return nil
		}
		return fmt.Errorf("add metadata.unit_type: %w", err)
	}
	return nil
}

// SetUnitType persists a unit tag on the metadata row Search already joins.
// Generic shard hits then carry Metadata[unit_type] so SelectBalanced can
// apply the bridge cap. Empty unitType clears the tag (source unit).
func (s *VectorShard) SetUnitType(ctx context.Context, memoryID, unitType string) error {
	if memoryID == "" {
		return fmt.Errorf("set unit type: memory_id is empty")
	}
	s.mu.Lock() //nolint:mutexio // mutex serializes sqlite connection access across goroutines; write bound to the protected connection
	defer s.mu.Unlock()

	var tag any
	if unitType != "" {
		tag = unitType
	}
	res, err := s.db.ExecContext(ctx, `UPDATE metadata SET unit_type = ? WHERE memory_id = ?`, tag, memoryID) //nolint:mutexio // mutex serializes sqlite connection access; write bound to protected conn
	if err != nil {
		return fmt.Errorf("set unit type: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set unit type: rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("set unit type: no metadata row for %s", memoryID)
	}
	return nil
}

// Insert adds a vector to the shard with metadata.
func (s *VectorShard) Insert(ctx context.Context, memoryID string, embedding []float32, content string) error {
	if len(embedding) != s.dimension {
		return fmt.Errorf("embedding dimension mismatch: expected %d, got %d", s.dimension, len(embedding))
	}

	s.mu.Lock() //nolint:mutexio // mutex serializes sqlite connection access across goroutines; tx methods are bound to the protected connection
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn

	// Delete any existing embedding for this memory_id to avoid orphaning
	// the old vec0 row when re-inserting.
	var oldRowID int64
	_ = tx.QueryRowContext(ctx, `SELECT rowid FROM embedding_rowids WHERE memory_id = ?`, memoryID).Scan(&oldRowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if oldRowID > 0 {
		_, _ = tx.ExecContext(ctx, `DELETE FROM embeddings WHERE rowid = ?`, oldRowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	}

	vecJSON := JSONFloat32Slice(embedding)

	result, err := tx.ExecContext(ctx, `INSERT INTO embeddings (embedding) VALUES (?)`, vecJSON) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to insert vector: %w", err)
	}

	rowID, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get rowid: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO metadata (memory_id, content, shard_id, created_at)
		VALUES (?, ?, ?, datetime('now'))
	`, memoryID, content, s.shardID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to insert metadata: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO embedding_rowids (memory_id, rowid) VALUES (?, ?)
	`, memoryID, rowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to track rowid: %w", err)
	}

	return tx.Commit() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
}

// InsertBatch adds multiple vectors in a single transaction.
func (s *VectorShard) InsertBatch(ctx context.Context, memoryIDs []string, embeddings [][]float32, contents []string) error {
	if len(memoryIDs) != len(embeddings) || len(embeddings) != len(contents) {
		return fmt.Errorf("input slice length mismatch: %d, %d, %d", len(memoryIDs), len(embeddings), len(contents))
	}

	if len(embeddings) == 0 {
		return nil
	}

	s.mu.Lock() //nolint:mutexio // mutex serializes sqlite connection access across goroutines; tx methods are bound to the protected connection
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn

	vecStmt, err := tx.PrepareContext(ctx, `INSERT INTO embeddings (embedding) VALUES (?)`) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("prepare vector stmt: %w", err)
	}
	defer vecStmt.Close()

	rowidStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO embedding_rowids (memory_id, rowid) VALUES (?, ?)`) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("prepare rowid stmt: %w", err)
	}
	defer rowidStmt.Close()

	metaStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO metadata (memory_id, content, shard_id, created_at) VALUES (?, ?, ?, datetime('now'))`) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("prepare metadata stmt: %w", err)
	}
	defer metaStmt.Close()

	// Prepare statement to look up and delete old embeddings for re-inserts.
	oldRowIDStmt, err := tx.PrepareContext(ctx, `SELECT rowid FROM embedding_rowids WHERE memory_id = ?`) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("prepare old rowid stmt: %w", err)
	}
	defer oldRowIDStmt.Close()

	delEmbedStmt, err := tx.PrepareContext(ctx, `DELETE FROM embeddings WHERE rowid = ?`) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("prepare delete embedding stmt: %w", err)
	}
	defer delEmbedStmt.Close()

	for i := range embeddings {
		if len(embeddings[i]) != s.dimension {
			return fmt.Errorf("embedding dimension mismatch at index %d: expected %d, got %d", i, s.dimension, len(embeddings[i]))
		}

		// Delete old embedding if this memory_id already exists.
		var oldRowID int64
		_ = oldRowIDStmt.QueryRowContext(ctx, memoryIDs[i]).Scan(&oldRowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
		if oldRowID > 0 {
			_, _ = delEmbedStmt.ExecContext(ctx, oldRowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
		}

		if _, err := vecStmt.ExecContext(ctx, JSONFloat32Slice(embeddings[i])); err != nil { //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
			return fmt.Errorf("insert vector at %d: %w", i, err)
		}

		var rowID int64
		err = tx.QueryRow("SELECT last_insert_rowid()").Scan(&rowID) //nolint:mutexio // mutex serializes transaction, Scan is on stmt not connection pool
		if err != nil {
			return fmt.Errorf("get rowid at %d: %w", i, err)
		}

		if _, err := rowidStmt.ExecContext(ctx, memoryIDs[i], rowID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
			return fmt.Errorf("track rowid at %d: %w", i, err)
		}

		if _, err := metaStmt.ExecContext(ctx, memoryIDs[i], contents[i], s.shardID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
			return fmt.Errorf("insert metadata at %d: %w", i, err)
		}
	}

	return tx.Commit() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
}

// Search performs KNN search using the HNSW index.
func (s *VectorShard) Search(ctx context.Context, queryEmbedding []float32, K int, efSearch int) ([]SearchResult, error) {
	if len(queryEmbedding) != s.dimension {
		return nil, fmt.Errorf("query dimension mismatch: expected %d, got %d", s.dimension, len(queryEmbedding))
	}
	if K <= 0 {
		K = 10
	}

	s.mu.RLock() //nolint:mutexio // mutex serializes sqlite connection access across goroutines; read query bound to the protected connection
	defer s.mu.RUnlock()

	queryJSON := JSONFloat32Slice(queryEmbedding)

	query := `
		SELECT e.rowid, e.distance, r.memory_id, m.content, m.unit_type
		FROM embeddings e
		JOIN embedding_rowids r ON e.rowid = r.rowid
		LEFT JOIN metadata m ON r.memory_id = m.memory_id
		WHERE e.embedding MATCH ? AND k = ?
		ORDER BY e.distance
	`

	rows, err := s.db.QueryContext(ctx, query, queryJSON, K) //nolint:mutexio // mutex serializes sqlite connection access; read query bound to protected conn
	if err != nil {
		return nil, fmt.Errorf("KNN query failed: %w", err)
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var rowID int64
		var distance float32
		var memoryID string
		var content sql.NullString
		var unitType sql.NullString

		if err := rows.Scan(&rowID, &distance, &memoryID, &content, &unitType); err != nil {
			continue
		}

		// NULL/empty unit_type stays nil metadata so untyped rows remain
		// source units. A persisted tag (unit_type=bridge) rides the hit
		// so SelectBalanced's k_b cap applies on this generic path.
		var meta map[string]any
		if unitType.Valid && unitType.String != "" {
			meta = map[string]any{BridgeMetadataKey: unitType.String}
		}

		results = append(results, SearchResult{
			RawRowID:         rowID,
			MemoryID:         memoryID,
			Content:          content.String,
			Metadata:         meta,
			VectorSimilarity: cosineSim(float64(distance)),
			RelevanceScore:   cosineSim(float64(distance)),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating KNN results: %w", err)
	}

	if results == nil {
		results = make([]SearchResult, 0)
	}

	return results, nil
}

// Delete removes a vector from the shard by memory_id.
func (s *VectorShard) Delete(ctx context.Context, memoryID string) error {
	s.mu.Lock() //nolint:mutexio // mutex serializes sqlite connection access across goroutines; tx methods are bound to the protected connection
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		return fmt.Errorf("failed to begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn

	var rowID int64
	err = tx.QueryRowContext(ctx, `SELECT rowid FROM embedding_rowids WHERE memory_id = ?`, memoryID).Scan(&rowID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	if err != nil {
		_ = tx.Commit() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
		return nil
	}

	_, _ = tx.ExecContext(ctx, `DELETE FROM embeddings WHERE rowid = ?`, rowID)              //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	_, _ = tx.ExecContext(ctx, `DELETE FROM embedding_rowids WHERE memory_id = ?`, memoryID) //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
	_, _ = tx.ExecContext(ctx, `DELETE FROM metadata WHERE memory_id = ?`, memoryID)         //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn

	return tx.Commit() //nolint:mutexio // mutex serializes sqlite connection access; tx bound to protected conn
}

// Close closes the underlying database connection.
func (s *VectorShard) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close() //nolint:mutexio // teardown under lock; closing requires exclusive access
}

// Stats returns statistics about the vector shard.
func (s *VectorShard) Stats() ShardStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := ShardStats{
		Dimension:      s.dimension,
		M:              s.M,
		EFConstruction: s.efConstruction,
		EFSearch:       s.efSearch,
		ShardID:        s.shardID,
	}

	var count int64
	if err := s.db.QueryRow("SELECT count(*) FROM embeddings").Scan(&count); err == nil { //nolint:mutexio // read-only stats under RLock; query is instantaneous
		stats.VectorCount = count
	}

	if info, err := os.Stat(s.path); err == nil {
		stats.DatabaseSize = info.Size()
	}

	return stats
}

func (s *VectorShard) Dimension() int  { return s.dimension }
func (s *VectorShard) ShardID() string { return s.shardID }
func (s *VectorShard) EFSearch() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.efSearch
}
func (s *VectorShard) SetEFSearch(ef int) {
	s.mu.Lock()
	s.efSearch = ef
	s.mu.Unlock()
}
func (s *VectorShard) WithProvider(p Provider) *VectorShard { s.provider = p; return s }

func JSONFloat32Slice(v []float32) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func cosineSim(distance float64) float64 {
	s := 1.0 - distance
	if s < 0 {
		s = 0
	}
	if s > 1 {
		s = 1
	}
	return s
}
