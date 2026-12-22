// Package-level file: tool-call idempotency store (issue #298, first slice).
package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	_ "modernc.org/sqlite" // sqlite3 driver registration
)

// ToolCallIdempotencyStore is the durable record of side-effecting tool
// calls (issue #298, first slice): a small table keyed by a deterministic
// hash over (tool, scope, normalized args). A retried turn that re-mints
// the same key returns the RECORDED outcome instead of re-executing the
// tool. Precedent: internal/effects/ledger_sqlite.go (effects.db) and
// internal/agent/turnjournal/store_sqlite.go (turnjournal.db) — same
// modernc.org/sqlite `_pragma=` DSN conventions, own database file,
// best-effort at boot.
//
// States: a row exists with a completed result -> replay WITHOUT
// re-execution; a row exists with NO result yet (in-flight or crashed
// mid-execution) -> re-executable only after LeaseSeconds elapse from
// created_at (the lease window). Flag-off never opens this store.

// idempotencyKeysSchema creates the idempotency_keys table. result_digest
// is the JSON-serialized ExecutionResult view recorded after a successful
// execution; NULL (and result_json NULL) means "claimed, not completed"
// — the lease question. created_at is Unix nanos, mirroring
// turnjournal.created_at.
const idempotencyKeysSchema = `
CREATE TABLE IF NOT EXISTS idempotency_keys (
	key           TEXT PRIMARY KEY,
	tool          TEXT NOT NULL DEFAULT '',
	scope         TEXT NOT NULL DEFAULT '',
	result_digest TEXT,
	result_json   BLOB,
	created_at    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_idempotency_keys_scope
	ON idempotency_keys(scope);
`

// opTimeout bounds every idempotency statement; the lookup runs on the
// tool-dispatch hot path and must never block past this (park-store /
// turnjournal opTimeout pattern).
const idempotencyOpTimeout = 5 * time.Second

// SQLiteIdempotencyStore is the durable tool-call idempotency store over
// <data_dir>/tool_idempotency.db. Safe for concurrent use via database/sql.
type SQLiteIdempotencyStore struct {
	db     *sql.DB
	logger *slog.Logger
}

// NewSQLiteIdempotencyStore opens (and migrates) the idempotency_keys
// table on the database at dbPath. DSN matches the park/turnjournal/effect
// stores (modernc.org/sqlite honors only `_pragma=`-style parameters) and
// the pool is capped at one connection so concurrent claims of one key
// serialize instead of failing with SQLITE_BUSY (same posture as
// effects.NewSQLiteLedger).
func NewSQLiteIdempotencyStore(dbPath string, logger *slog.Logger) (*SQLiteIdempotencyStore, error) {
	if logger == nil {
		logger = slog.Default()
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("tool idempotency: failed to open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(idempotencyKeysSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("tool idempotency: failed to migrate idempotency_keys: %w", err)
	}
	logger.Info("tool idempotency store initialized", "path", dbPath)
	return &SQLiteIdempotencyStore{db: db, logger: logger}, nil
}

// Close releases the database handle.
func (s *SQLiteIdempotencyStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *SQLiteIdempotencyStore) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, idempotencyOpTimeout)
}

// LookupResult returns the recorded result JSON for a completed key.
// found=false when no row exists. found=true with nil result means the
// row exists but carries no completed result yet (in-flight/crashed) —
// the caller applies the lease window.
func (s *SQLiteIdempotencyStore) LookupResult(ctx context.Context, key string) (result []byte, found bool, err error) {
	if s == nil || s.db == nil {
		return nil, false, nil
	}
	ctx, cancel := s.bound(ctx)
	defer cancel()
	var resultJSON sql.NullString
	var createdNano int64
	err = s.db.QueryRowContext(ctx,
		`SELECT result_json, created_at FROM idempotency_keys WHERE key = ?`, key,
	).Scan(&resultJSON, &createdNano)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("tool idempotency: lookup %s: %w", key, err)
	}
	if !resultJSON.Valid || resultJSON.String == "" {
		// Claimed but never completed: surface the claim timestamp so the
		// caller can apply the lease window.
		return nil, true, nil
	}
	return []byte(resultJSON.String), true, nil
}

// CreatedAtNanos returns the claim timestamp of an existing row (Unix
// nanos). found=false when no row exists.
func (s *SQLiteIdempotencyStore) CreatedAtNanos(ctx context.Context, key string) (int64, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, nil
	}
	ctx, cancel := s.bound(ctx)
	defer cancel()
	var createdNano int64
	err := s.db.QueryRowContext(ctx,
		`SELECT created_at FROM idempotency_keys WHERE key = ?`, key,
	).Scan(&createdNano)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("tool idempotency: created_at %s: %w", key, err)
	}
	return createdNano, true, nil
}

// Claim atomically records intent to execute key. granted=true means this
// caller owns the execution and must run it (the row did not exist).
// granted=false means the key already exists (completed or in-flight) —
// never re-execute on a bare claim; consult LookupResult + the lease.
// Atomicity comes from the PRIMARY KEY: a plain INSERT, never a
// check-then-insert (same posture as effects.SQLiteLedger.Claim).
// nowNanos is the claim timestamp (Unix nanos) supplied by the caller so
// the lease clock and the row clock agree (injectable in tests).
func (s *SQLiteIdempotencyStore) Claim(ctx context.Context, key, tool, scope string, nowNanos int64) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	ctx, cancel := s.bound(ctx)
	defer cancel()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO idempotency_keys (key, tool, scope, created_at) VALUES (?, ?, ?, ?)`,
		key, tool, scope, nowNanos,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return false, nil
		}
		return false, fmt.Errorf("tool idempotency: claim %s: %w", key, err)
	}
	return true, nil
}

// CompleteResult records the outcome JSON for a previously claimed key.
// Idempotent: re-completing is a no-op UPDATE over the same values.
func (s *SQLiteIdempotencyStore) CompleteResult(ctx context.Context, key string, digest string, result []byte) error {
	if s == nil || s.db == nil {
		return nil
	}
	ctx, cancel := s.bound(ctx)
	defer cancel()
	if _, err := s.db.ExecContext(ctx,
		`UPDATE idempotency_keys SET result_digest = ?, result_json = ? WHERE key = ?`,
		digest, string(result), key,
	); err != nil {
		return fmt.Errorf("tool idempotency: complete %s: %w", key, err)
	}
	return nil
}

// DeleteUncompleted removes the claim row for key ONLY when it carries
// no completed result (a failed execution's abandon). Returns the number
// of rows deleted (0 when the key was already completed or is absent).
func (s *SQLiteIdempotencyStore) DeleteUncompleted(ctx context.Context, key string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	ctx, cancel := s.bound(ctx)
	defer cancel()
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM idempotency_keys WHERE key = ? AND result_json IS NULL`, key,
	)
	if err != nil {
		return 0, fmt.Errorf("tool idempotency: abandon %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("tool idempotency: abandon rows %s: %w", key, err)
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// Key minting
// ---------------------------------------------------------------------------

// IdempotentToolNames is the first-slice protected set (issue #298): the
// two side-effecting tools the layer dedupes. file_write mutates the
// filesystem; reply_to_user is the messaging-shaped tool the executor
// actually dispatches (team_message only registers in team mode).
var IdempotentToolNames = map[string]bool{
	"file_write":    true,
	"reply_to_user": true,
}

// IdempotencyKey mintes the deterministic dedupe key (issue #298):
// sha256 hex over tool \x1f scope \x1f canonical-args-hash. The \x1f
// (unit separator) join makes ("ab","c") != ("a","bc") — same convention
// as effects.EffectKey. Order matters: (tool, scope, argsHash). The
// function is pure: no randomness, no clock, so the same inputs produce
// the same key across processes and restarts.
func IdempotencyKey(tool, scope string, args map[string]any) string {
	return IdempotencyKeyFromHash(tool, scope, idempotencyArgsHash(args))
}

// IdempotencyKeyFromHash assembles the key from a precomputed canonical
// args hash (the executor already hashes args for the breaker).
func IdempotencyKeyFromHash(tool, scope, argsHash string) string {
	parts := []string{tool, scope, argsHash}
	joined := strings.Join(parts, "\x1f")
	return sha256Hex([]byte(joined))
}

// idempotencyArgsHash hashes the normalized args map: JSON with sorted
// keys (encoding/json already emits map keys sorted), trimmed of
// ordering noise. nil and empty hash identically. Reuses the same
// canonical shape as repeatErrorArgsHash so both layers agree on what
// "identical call" means.
func idempotencyArgsHash(args map[string]any) string {
	return repeatErrorArgsHash(args)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// idempotentReplayMarker is the envelope key stamped on a replayed
// result (the "marked idempotent-replay in the tool result envelope"
// acceptance): consumers (model, evidence gate) see that the outcome is
// recorded, not freshly executed.
const idempotentReplayMarker = "idempotent_replay"

// replayedExecutionResult decodes a recorded result JSON (an
// idempotentResultView) back into an ExecutionResult for the replay
// path, restoring the recorded ToolCallID-override (the LIVE call's ID
// replaces the recorded one), Success/Result/Error, and stamping
// Result["idempotent_replay"]=true (never overwriting a real value).
func replayedExecutionResult(toolCallID string, recorded []byte) (*ExecutionResult, error) {
	var view idempotentResultView
	if err := json.Unmarshal(recorded, &view); err != nil {
		return nil, fmt.Errorf("tool idempotency: decode recorded result: %w", err)
	}
	rec := &ExecutionResult{
		ToolCallID: toolCallID,
		Success:    view.Success,
		Result:     view.Result,
		Error:      view.Error,
	}
	rec.Cached = true
	if m, ok := rec.Result.(map[string]any); ok {
		if _, exists := m[idempotentReplayMarker]; !exists {
			m[idempotentReplayMarker] = true
		}
	} else {
		rec.Result = map[string]any{
			"result":               rec.Result,
			idempotentReplayMarker: true,
		}
	}
	return rec, nil
}

// executionResultDigest is the sha256 over the recorded result JSON —
// the stored result_digest column for reconcile/debug surfaces.
func executionResultDigest(recorded []byte) string {
	return sha256Hex(recorded)
}
