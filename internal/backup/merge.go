package backup

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	_ "modernc.org/sqlite" // sqlite driver registration
)

// MergeStats holds counters for a peer database merge.
type MergeStats struct {
	SessionsMerged int `json:"sessions"`
	TurnsMerged    int `json:"turns"`
	MemoriesMerged int `json:"memories"`
	// D-15 FIX: renamed from Skipped to clarify that this counter includes
	// ALL rows that INSERT OR IGNORE did not insert — both duplicate PK
	// collisions AND rows rejected due to CHECK/NOT NULL constraint
	// violations. SQLite does not distinguish these cases in its API, so we
	// cannot separate them here.
	SkippedOrFailed int `json:"skipped_or_failed"`
	Errors          int `json:"errors"`
}

// MergePeerDB merges data from a peer's backup database into the local gossip database.
//
// The peer DB is attached as "peer" and data is copied using INSERT OR IGNORE
// to skip duplicate entries. The operation runs within a single transaction.
func MergePeerDB(ctx context.Context, gossipDB *sql.DB, peerDBPath, peerID string) (*MergeStats, error) {
	stats := &MergeStats{}

	// Open peer database
	peerDB, err := sql.Open("sqlite", peerDBPath)
	if err != nil {
		return stats, SyncWrap("merge_open_peer", err)
	}
	defer peerDB.Close()

	// Verify peer DB is valid by running a quick query
	if err := peerDB.PingContext(ctx); err != nil {
		return stats, SyncWrap("merge_ping_peer", &SyncError{
			Op:      "merge",
			PeerID:  peerID,
			Message: "peer database is not a valid SQLite database",
		})
	}

	// Begin local transaction
	tx, err := gossipDB.BeginTx(ctx, nil)
	if err != nil {
		return stats, SyncWrap("merge_begin_tx", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Attach peer DB
	if _, err := tx.ExecContext(ctx, "ATTACH ? AS peer", peerDBPath); err != nil {
		return stats, SyncWrap("merge_attach_peer", err)
	}

	// Merge sessions
	sessionMerged, sessionSkipped, sessionErr := mergeSessions(ctx, tx, peerDB, peerID)
	stats.SessionsMerged = sessionMerged
	stats.SkippedOrFailed += sessionSkipped // D-15 FIX: counts dupes + constraint violations

	// Merge turns
	turnMerged, turnSkipped, turnErr := mergeTurns(ctx, tx, peerDB, peerID)
	stats.TurnsMerged = turnMerged
	stats.SkippedOrFailed += turnSkipped // D-15 FIX: counts dupes + constraint violations

	// Merge memories
	memMerged, memSkipped, memErr := mergeMemories(ctx, tx, peerDB, peerID)
	stats.MemoriesMerged = memMerged
	stats.SkippedOrFailed += memSkipped // D-15 FIX: counts dupes + constraint violations

	// Count errors
	if sessionErr != nil {
		stats.Errors++
		slog.Warn("backup: merge sessions failed for peer", "peer_id", peerID, "error", sessionErr)
	}
	if turnErr != nil {
		stats.Errors++
		slog.Warn("backup: merge turns failed for peer", "peer_id", peerID, "error", turnErr)
	}
	if memErr != nil {
		stats.Errors++
		slog.Warn("backup: merge memories failed for peer", "peer_id", peerID, "error", memErr)
	}

	if sessionErr != nil || turnErr != nil || memErr != nil {
		if _, detErr := tx.ExecContext(ctx, "DETACH peer"); detErr != nil {
			slog.Debug("backup: cleanup detach failed", "error", detErr)
		}
		// Abort the merge: any partial success would corrupt gossip DB integrity,
		// so roll back via the deferred rollback (setting err triggers it).
		parts := []string{"partial merge aborted for peer " + peerID}
		if sessionErr != nil {
			parts = append(parts, "sessions: "+sessionErr.Error())
		}
		if turnErr != nil {
			parts = append(parts, "turns: "+turnErr.Error())
		}
		if memErr != nil {
			parts = append(parts, "memories: "+memErr.Error())
		}
		err = fmt.Errorf("%s", strings.Join(parts, "; "))
		return stats, err
	}

	// Detach peer DB BEFORE commit to avoid lock issues on re-attach
	if _, detErr := tx.ExecContext(ctx, "DETACH peer"); detErr != nil {
		slog.Debug("backup: detach peer failed", "error", detErr)
	}

	if err := tx.Commit(); err != nil {
		return stats, SyncWrap("merge_commit", err)
	}

	return stats, nil
}

// runMergeOp executes a merge INSERT OR IGNORE and updates stats with the result.
// sourceCount is the number of rows in the peer table; skipped counts ALL rows
// INSERT OR IGNORE did not insert — both duplicate PK collisions and rows
// rejected due to CHECK/NOT NULL constraint violations.
// D-15 FIX: SQLite does not distinguish these cases in its rows-affected count.
func runMergeOp(ctx context.Context, tx *sql.Tx, sourceCount int, query string, args ...any) (merged, skipped int, err error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, 0, err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	merged = int(rows)
	skipped = max(sourceCount-merged, 0)
	return merged, skipped, nil
}

// countRows returns the number of rows in the given table.
func countRows(ctx context.Context, db *sql.DB, tableName string) (int, error) {
	var count int
	// #nosec G201 -- tableName is a call-site literal ("sessions", "turns",
	// "memories"); no user input can reach this call.
	err := db.QueryRowContext(ctx,
		fmt.Sprintf("SELECT COUNT(*) FROM %s", tableName)).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

func mergeSessions(ctx context.Context, tx *sql.Tx, peerDB *sql.DB, peerID string) (merged, skipped int, err error) {
	// Check if peer has sessions table
	hasTable, err := tableExists(ctx, peerDB, "sessions")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_sessions_table", err)
	}
	if !hasTable {
		slog.Debug("backup: peer has no sessions table, skipping", "peer_id", peerID)
		return 0, 0, nil
	}

	query := `INSERT OR IGNORE INTO sessions (id, created_at, last_activity, metadata_json, source_node)
SELECT id, created_at, last_activity, metadata_json, ? FROM peer.sessions`

	srcCount, err := countRows(ctx, peerDB, "sessions")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_sessions_count", err)
	}
	merged, skipped, err = runMergeOp(ctx, tx, srcCount, query, peerID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "not exist") {
			// Local sessions table doesn't exist yet
			slog.Debug("backup: local sessions table not found, skipping merge", "peer_id", peerID)
			return 0, 0, nil
		}
		return 0, 0, err
	}

	if merged > 0 {
		slog.Info("backup: merged sessions", "peer_id", peerID, "count", merged)
	}
	return merged, skipped, nil
}

func mergeTurns(ctx context.Context, tx *sql.Tx, peerDB *sql.DB, peerID string) (merged, skipped int, err error) {
	hasTable, err := tableExists(ctx, peerDB, "turns")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_turns_table", err)
	}
	if !hasTable {
		slog.Debug("backup: peer has no turns table, skipping", "peer_id", peerID)
		return 0, 0, nil
	}

	query := `INSERT OR IGNORE INTO turns (turn_id, session_id, role, content, timestamp, source_node)
SELECT turn_id, session_id, role, content, timestamp, ? FROM peer.turns`

	srcCount, err := countRows(ctx, peerDB, "turns")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_turns_count", err)
	}
	merged, skipped, err = runMergeOp(ctx, tx, srcCount, query, peerID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "not exist") {
			slog.Debug("backup: local turns table not found, skipping merge", "peer_id", peerID)
			return 0, 0, nil
		}
		return 0, 0, err
	}

	if merged > 0 {
		slog.Info("backup: merged turns", "peer_id", peerID, "count", merged)
	}
	return merged, skipped, nil
}

func mergeMemories(ctx context.Context, tx *sql.Tx, peerDB *sql.DB, peerID string) (merged, skipped int, err error) {
	hasTable, err := tableExists(ctx, peerDB, "memories")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_memories_table", err)
	}
	if !hasTable {
		slog.Debug("backup: peer has no memories table, skipping", "peer_id", peerID)
		return 0, 0, nil
	}

	query := `INSERT OR IGNORE INTO memories (id, type, category, content, created_at, agent_id, session_id, source_node)
SELECT id, type, category, content, created_at, agent_id, session_id, ? FROM peer.memories`

	srcCount, err := countRows(ctx, peerDB, "memories")
	if err != nil {
		return 0, 0, SyncWrap("merge_peer_memories_count", err)
	}
	merged, skipped, err = runMergeOp(ctx, tx, srcCount, query, peerID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "not exist") {
			slog.Debug("backup: local memories table not found, skipping merge", "peer_id", peerID)
			return 0, 0, nil
		}
		return 0, 0, err
	}

	if merged > 0 {
		slog.Info("backup: merged memories", "peer_id", peerID, "count", merged)
	}
	return merged, skipped, nil
}

// tableExists checks if a table exists in the database.
func tableExists(ctx context.Context, db *sql.DB, tableName string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?",
		tableName).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// MergePeerDBWithContext is MergePeerDB with a timeout.
// Creates a derived context with the given timeout and calls MergePeerDB.
func MergePeerDBWithContext(ctx context.Context, gossipDB *sql.DB, peerDBPath, peerID string, timeout time.Duration) (*MergeStats, error) {
	mergeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if mergeCtx.Done() != nil {
		return MergePeerDB(mergeCtx, gossipDB, peerDBPath, peerID)
	}

	return MergePeerDB(mergeCtx, gossipDB, peerDBPath, peerID)
}
