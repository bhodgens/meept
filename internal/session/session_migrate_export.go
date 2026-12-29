package session

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
)

// MigrateDB runs the session store schema DDL against an arbitrary SQLite
// handle. It is the exported entry point used to create archive files with
// the exact same schema as the hot store (session-fidelity C-H1 / GC10):
// the archive is migrated by the same code path, with the vec0 dimension
// fixed at CREATE time by embeddingDim.
//
// The helper is idempotent: re-running it on an already-migrated database
// only applies additive migrations and no-ops the rest.
func MigrateDB(db *sql.DB, embeddingDim int) error {
	if db == nil {
		return fmt.Errorf("session: MigrateDB requires a non-nil db")
	}
	if embeddingDim <= 0 {
		embeddingDim = defaultEmbeddingDim
	}
	// migrate() is a method on SQLiteStore and reads only db/logger/dim.
	// Build a transient store value so archive files are created by the very
	// same DDL path (GC10: "identical schema via migrate()").
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := &SQLiteStore{
		db:            db,
		logger:        logger,
		embeddingDim:  embeddingDim,
		busyTimeoutMs: 5000,
		turnGossip:    nopTurnGossipPublisher{},
	}
	if err := store.migrate(); err != nil {
		return fmt.Errorf("session: migrate db: %w", err)
	}
	// migrate() does not create the lazily-created message-edges side table
	// (store_edges.go). Create it here so schema parity between hot and
	// archive is complete from birth (gate TestGateAgingMigrateDBHelper).
	if err := EnsureMessageEdgesTable(db); err != nil {
		return err
	}
	return nil
}

// EnsureMessageEdgesTable creates the additive session_message_edges table
// if it does not exist. Exported so archive files/hot stores share one DDL.
func EnsureMessageEdgesTable(db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("session: EnsureMessageEdgesTable requires a non-nil db")
	}
	if _, err := db.Exec(messageEdgesSchema); err != nil {
		return fmt.Errorf("session: create session_message_edges table: %w", err)
	}
	return nil
}

// EmbeddingDim returns the vec0 embedding dimension configured on the store
// (defaultEmbeddingDim when unset). Nil receiver returns 0 per the repo's
// typed-nil guard convention.
func (s *SQLiteStore) EmbeddingDim() int {
	if s == nil {
		return 0
	}
	return s.embeddingDim
}
