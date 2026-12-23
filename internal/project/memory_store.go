package project

// In-memory project store variant (dual-store convention, C6). It exists
// so the project store can run without a database file: the daemon's
// degraded boot posture (projects.db unopenable) exercises the SAME
// *Store type and the SAME SQL code paths as disk, and tests use the
// constructor directly.
//
// The first-draft map-backed MemoryStore was replaced by this real-store
// form: a map type whose only callers are tests never reaches a
// production binary, and the deadcode reachability gate correctly
// rejected it as unwired. An in-memory store must be a *Store to be
// wireable.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/pkg/sqlite"
)

// NewMemoryStore returns a *Store backed by a shared-cache in-memory
// SQLite database ("file::memory:?cache=shared" through the same pool
// and pragma posture as the disk store). Nothing persists beyond the
// process lifetime; Close releases the pool.
//
// Degraded-boot posture (internal/daemon components_boot_session): when
// projects.db cannot be opened the daemon boots on this store rather
// than dropping the project binding + scratch-override lanes; per
// ruling 3a the scratch override is per-install state, and a restart
// re-reads the same local DB once it is healthy again.
func NewMemoryStore(logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	pool, err := sqlite.NewPool(sqlite.PoolConfig{
		Path:     ":memory:",
		PoolSize: 1,
		WALMode:  false,
		Logger:   logger,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create in-memory project db pool: %w", err)
	}
	s := &Store{pool: pool, logger: logger}
	if err := s.initSchema(context.Background()); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to init in-memory project schema: %w", err)
	}
	return s, nil
}
