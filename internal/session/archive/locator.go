package archive

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// locator maps archive-resident session ids to the archive file holding them.
// Built from the hot ledger (state=done) plus a scan of the archive directory,
// and mutex-guarded so readers can share one instance across goroutines.
type locator struct {
	mu        sync.RWMutex
	db        *sql.DB
	dir       string
	paths     map[string]string // session id -> absolute archive path
	doneCount int               // ledger done rows at last rebuild (cheap staleness probe)
}

func newLocator(hotDB *sql.DB, archiveDir string) *locator {
	return &locator{
		db:    hotDB,
		dir:   archiveDir,
		paths: map[string]string{},
	}
}

// resolveArchiveFile turns a ledger archive_file value (base name or path)
// into an absolute archive file path.
func (l *locator) resolveArchiveFile(name string) string {
	if name == "" {
		return ""
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(l.dir, name)
}

// rebuild rescans the ledger (done rows) and every archive file's sessions
// table, replacing the in-memory map. Unreadable archive files are skipped
// (a fresh/empty archive is a normal state).
func (l *locator) rebuild() error {
	paths := map[string]string{}
	doneCount := 0

	ctx := context.Background()
	rows, err := listLedger(ctx, l.db)
	if err != nil {
		if !strings.Contains(err.Error(), "no such table") {
			return err
		}
		rows = nil
	}
	ledgerByID := map[string]string{}
	for _, row := range rows {
		if row.State != LedgerStateDone {
			continue
		}
		doneCount++
		path := l.resolveArchiveFile(row.ArchiveFile)
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		ledgerByID[row.SessionID] = path
		paths[row.SessionID] = path
	}

	// Scan archive files for sessions not covered by the ledger (orphans,
	// Q2 — reported by Recover and left readable through the facade).
	if l.dir != "" {
		matches, globErr := filepath.Glob(filepath.Join(l.dir, "sessions-*.db"))
		if globErr == nil {
			sort.Strings(matches)
			for _, path := range matches {
				if st, statErr := os.Stat(path); statErr != nil || st.IsDir() || st.Size() == 0 {
					continue
				}
				ids, idErr := archiveSessionIDs(ctx, path)
				if idErr != nil {
					continue
				}
				for _, id := range ids {
					if _, ok := ledgerByID[id]; ok {
						continue
					}
					if _, ok := paths[id]; ok {
						continue
					}
					paths[id] = path
				}
			}
		}
	}

	l.mu.Lock()
	l.paths = paths
	l.doneCount = doneCount
	l.mu.Unlock()
	return nil
}

// archiveSessionIDs opens path read-only and lists its sessions table ids.
func archiveSessionIDs(ctx context.Context, path string) ([]string, error) {
	db, err := openArchiveReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer closeArchive(db)
	rows, err := db.QueryContext(ctx, `SELECT id FROM sessions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// lookup returns the archive path for sessionID. On a miss it probes whether
// the ledger's done-row count changed since the last rebuild (one cheap COUNT)
// and rebuilds only when new rollovers landed — so hot-id lookups stay cheap.
func (l *locator) lookup(sessionID string) (string, bool) {
	if sessionID == "" {
		return "", false
	}
	l.mu.RLock()
	p, ok := l.paths[sessionID]
	doneCount := l.doneCount
	l.mu.RUnlock()
	if ok {
		return p, true
	}

	var cur int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM session_rollover_ledger WHERE state = ?`, LedgerStateDone).Scan(&cur); err != nil {
		return "", false
	}
	if cur == doneCount {
		return "", false
	}
	if err := l.rebuild(); err != nil {
		return "", false
	}
	l.mu.RLock()
	p, ok = l.paths[sessionID]
	l.mu.RUnlock()
	return p, ok
}

// remove drops sessionID after a completed thaw.
func (l *locator) remove(sessionID string) {
	l.mu.Lock()
	delete(l.paths, sessionID)
	l.mu.Unlock()
}

// archivePaths returns the deduplicated archive files currently holding
// archive-resident sessions, sorted by path.
func (l *locator) archivePaths() []string {
	l.mu.RLock()
	seen := map[string]bool{}
	for _, p := range l.paths {
		seen[p] = true
	}
	l.mu.RUnlock()
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
