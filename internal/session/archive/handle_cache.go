package archive

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
)

// defaultHandleCapacity bounds the number of simultaneously open read-only
// archive handles (LRU eviction, C-H2).
const defaultHandleCapacity = 4

// handleCache is a small bounded LRU of read-only archive *sql.DB handles.
// Handles are opened with ?mode=ro + busy timeout (see openArchiveReadOnly)
// and closed on Close.
type handleCache struct {
	mu    sync.Mutex
	cap   int
	order []string // least-recently-used first
	open  map[string]*sql.DB
}

func newHandleCache(capacity int) *handleCache {
	if capacity <= 0 {
		capacity = defaultHandleCapacity
	}
	return &handleCache{
		cap:  capacity,
		open: map[string]*sql.DB{},
	}
}

// get returns the cached read-only handle for path, opening it on a miss and
// evicting the least-recently-used handle when the capacity is exceeded.
func (c *handleCache) get(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("archive: empty archive path")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if db, ok := c.open[path]; ok {
		c.touchLocked(path)
		return db, nil
	}
	db, err := openArchiveReadOnly(path)
	if err != nil {
		return nil, err
	}
	for len(c.open) >= c.cap && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		if old, ok := c.open[oldest]; ok {
			delete(c.open, oldest)
			closeArchive(old)
		}
	}
	c.open[path] = db
	c.order = append(c.order, path)
	return db, nil
}

// touchLocked moves path to the most-recently-used end. Caller holds c.mu.
func (c *handleCache) touchLocked(path string) {
	for i, p := range c.order {
		if p == path {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	c.order = append(c.order, path)
}

// remove evicts and closes the handle for path (used after a thaw mutates the
// archive file).
func (c *handleCache) remove(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if db, ok := c.open[path]; ok {
		delete(c.open, path)
		closeArchive(db)
	}
	for i, p := range c.order {
		if p == path {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// close closes every cached archive handle and reports the first close error.
// Handles are detached under the lock and closed after unlocking so file I/O
// never runs under the mutex (mutexio rule).
func (c *handleCache) close() error {
	c.mu.Lock()
	open := c.open
	c.open = make(map[string]*sql.DB)
	c.order = nil
	c.mu.Unlock()
	var firstErr error
	for _, db := range open {
		if err := db.Close(); err != nil && !errors.Is(err, sql.ErrTxDone) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
