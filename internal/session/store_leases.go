package session

// Durable cross-process turn/compaction leases (session-fidelity C-G2 /
// master GC9). A session may have at most one live turn lease and one live
// compaction lease; another holder fails fast with *ErrLeaseHeld, and an
// expired lease is reclaimed atomically by the next acquirer. Reclaiming an
// expired kind=turn lease records end_reason=lease_expired on the session
// (C-G1) so an interrupted turn is visible in diagnostics.
//
// TIMESTAMP PRECISION NOTE: acquired_at / expires_at are INTEGER columns
// holding epoch MILLISECONDS, not epoch seconds. The lease contract's TTL
// math is integer arithmetic, and sub-second TTLs (the gate's 30ms reclaim
// test, short test leases) require millisecond resolution; epoch seconds
// cannot express them. The values remain plain integers so every comparison
// stays integer arithmetic.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	sid "github.com/bhodgens/meept/pkg/id"
)

// Lease kinds (C-G2). The table PK is (session_id, kind), so the two kinds
// are independent rows that never overwrite each other.
const (
	LeaseKindTurn       = "turn"
	LeaseKindCompaction = "compaction"
)

// DefaultLeaseTTL is the default lease lifetime when a caller passes a
// non-positive ttl. Turn integration renews per loop iteration; the leaf
// contract pins the default at five minutes.
const DefaultLeaseTTL = 5 * time.Minute

// ReleaseFunc releases an acquired lease. It is idempotent and a no-op once
// the lease has expired and another holder reclaimed it (holder + timestamps
// must still match the acquired row).
type ReleaseFunc func()

// ErrLeaseHeld reports that an unexpired lease is held by another holder.
type ErrLeaseHeld struct {
	Holder    string
	ExpiresAt time.Time
}

func (e *ErrLeaseHeld) Error() string {
	if e == nil {
		return "session lease held"
	}
	return fmt.Sprintf("session lease held by %q until %s", e.Holder, e.ExpiresAt.UTC().Format(time.RFC3339))
}

// ErrLeaseNotHeld is returned by RenewLease when no unexpired lease row
// matches the caller's (session, kind, holder).
var ErrLeaseNotHeld = errors.New("session lease not held")

var (
	leaseInstanceOnce sync.Once
	leaseInstanceID   string
)

// ProcessLeaseHolder returns the process-wide lease holder identity in the
// C-G2 "<pid>:<instance>" shape. The instance id is minted once per process
// from crypto entropy so two processes with the same pid (across time or
// containers) never share a holder identity.
func ProcessLeaseHolder() string {
	leaseInstanceOnce.Do(func() {
		leaseInstanceID = sid.Generate("inst-")
	})
	return strconv.Itoa(os.Getpid()) + ":" + leaseInstanceID
}

func validateLeaseArgs(sessionID, kind, holder string) error {
	if sessionID == "" {
		return fmt.Errorf("lease: empty session id")
	}
	if kind != LeaseKindTurn && kind != LeaseKindCompaction {
		return fmt.Errorf("lease: invalid kind %q (want %q or %q)", kind, LeaseKindTurn, LeaseKindCompaction)
	}
	if holder == "" {
		return fmt.Errorf("lease: empty holder")
	}
	return nil
}

func leaseTTLMillis(ttl time.Duration) int64 {
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	ms := ttl.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms
}

// ensureLeasesSchema creates the session_turn_leases table (C-G2). Additive
// and idempotent; migrate() calls it on every open.
func (s *SQLiteStore) ensureLeasesSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS session_turn_leases (
		session_id  TEXT NOT NULL,
		kind        TEXT NOT NULL, -- turn|compaction
		holder      TEXT NOT NULL,
		acquired_at INTEGER NOT NULL, -- epoch milliseconds
		expires_at  INTEGER NOT NULL, -- epoch milliseconds
		PRIMARY KEY (session_id, kind)
	);`
	if _, err := s.db.Exec(schema); err != nil { //nolint:mutexio // migrate runs before the store is published
		return fmt.Errorf("failed to create session_turn_leases table: %w", err)
	}
	return nil
}

// acquireLeaseRowTx performs the atomic check + conditional upsert for one
// (session_id, kind) lease row inside tx. An unexpired existing row returns
// *ErrLeaseHeld; an expired row is replaced (reclaimed=true). The returned
// acquiredAt is the release token stamped into the row; it is forced strictly
// greater than any previous row's acquired_at so a stale release closure from
// the same holder can never match a later acquisition.
func acquireLeaseRowTx(ctx context.Context, tx *sql.Tx, sessionID, kind, holder string, nowMs, expiresMs int64) (int64, bool, error) {
	var existingHolder string
	var existingAcquired, existingExpires int64
	err := tx.QueryRowContext(ctx,
		`SELECT holder, acquired_at, expires_at FROM session_turn_leases WHERE session_id = ? AND kind = ?`,
		sessionID, kind,
	).Scan(&existingHolder, &existingAcquired, &existingExpires) //nolint:mutexio // mutex serializes sqlite connection access
	existed := true
	if errors.Is(err, sql.ErrNoRows) {
		existed = false
	} else if err != nil {
		return 0, false, fmt.Errorf("select existing lease: %w", err)
	}
	if existed && existingExpires > nowMs {
		return 0, false, &ErrLeaseHeld{Holder: existingHolder, ExpiresAt: time.UnixMilli(existingExpires)}
	}
	acquiredAt := nowMs
	if existed && existingAcquired >= acquiredAt {
		acquiredAt = existingAcquired + 1
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO session_turn_leases (session_id, kind, holder, acquired_at, expires_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(session_id, kind) DO UPDATE SET
		   holder = excluded.holder,
		   acquired_at = excluded.acquired_at,
		   expires_at = excluded.expires_at
		 WHERE session_turn_leases.expires_at <= ?`,
		sessionID, kind, holder, acquiredAt, expiresMs, nowMs,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, false, fmt.Errorf("upsert lease: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("lease rows affected: %w", err)
	}
	if rows == 0 {
		// Lost an acquisition race: a concurrent holder acquired unexpired.
		var raceHolder string
		var raceExpires int64
		qerr := tx.QueryRowContext(ctx,
			`SELECT holder, expires_at FROM session_turn_leases WHERE session_id = ? AND kind = ?`,
			sessionID, kind,
		).Scan(&raceHolder, &raceExpires) //nolint:mutexio // mutex serializes sqlite connection access
		if qerr == nil {
			return 0, false, &ErrLeaseHeld{Holder: raceHolder, ExpiresAt: time.UnixMilli(raceExpires)}
		}
		return 0, false, fmt.Errorf("lease acquisition lost race and holder is unreadable: %w", qerr)
	}
	return acquiredAt, existed && existingExpires <= nowMs, nil
}

// role of end_reason case: preserve an existing non-empty reason.
func markLeaseExpiredTx(ctx context.Context, tx *sql.Tx, sessionID string) error {
	if err := ValidateEndReason(EndReasonLeaseExpired); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET end_reason = CASE WHEN end_reason = '' THEN ? ELSE end_reason END WHERE id = ?`,
		EndReasonLeaseExpired, sessionID,
	); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("record lease_expired end_reason: %w", err)
	}
	return nil
}

func leaseReleaseFunc(s *SQLiteStore, sessionID, kind, holder string, acquiredAt int64) ReleaseFunc {
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.db == nil {
				return
			}
			// Token = holder + acquired_at (immutable across renewals; the
			// acquisition path forces a strictly increasing acquired_at).
			_, err := s.db.ExecContext(context.Background(),
				`DELETE FROM session_turn_leases
				 WHERE session_id = ? AND kind = ? AND holder = ? AND acquired_at = ?`,
				sessionID, kind, holder, acquiredAt,
			) //nolint:mutexio // mutex serializes sqlite connection access
			if err != nil && s.logger != nil {
				s.logger.Warn("lease release failed",
					"session_id", sessionID, "kind", kind, "holder", holder, "error", err)
			}
		})
	}
}

// AcquireLease acquires a durable lease for (sessionID, kind) held by
// holder for ttl. When an unexpired lease is held it fails fast with
// *ErrLeaseHeld{Holder, ExpiresAt}. An expired lease is reclaimed atomically;
// reclaiming an expired kind=turn lease also records end_reason=lease_expired
// on the session (preserving an existing reason).
func (s *SQLiteStore) AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (ReleaseFunc, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("acquire lease: session store unavailable")
	}
	if err := validateLeaseArgs(sessionID, kind, holder); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	nowMs := time.Now().UnixMilli()
	expiresMs := nowMs + leaseTTLMillis(ttl)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("acquire lease: begin: %w", err)
	}
	rollback := func() {
		if rbErr := tx.Rollback(); rbErr != nil && s.logger != nil { //nolint:mutexio // mutex serializes sqlite connection access
			s.logger.Debug("acquire lease: rollback failed", "error", rbErr)
		}
	}

	acquiredAt, reclaimed, err := acquireLeaseRowTx(ctx, tx, sessionID, kind, holder, nowMs, expiresMs)
	if err != nil {
		rollback()
		return nil, err
	}
	if reclaimed && kind == LeaseKindTurn {
		if err := markLeaseExpiredTx(ctx, tx, sessionID); err != nil {
			rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("acquire lease: commit: %w", err)
	}
	return leaseReleaseFunc(s, sessionID, kind, holder, acquiredAt), nil
}

// AcquireCompactionLease acquires kind=compaction for sessionID while
// refusing to race a live turn held by a DIFFERENT holder. A turn lease held
// by the same holder is permitted (in-turn agent-loop compaction). An expired
// turn lease observed here is reclaimed and records end_reason=lease_expired.
func (s *SQLiteStore) AcquireCompactionLease(ctx context.Context, sessionID, holder string, ttl time.Duration) (ReleaseFunc, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("acquire compaction lease: session store unavailable")
	}
	if err := validateLeaseArgs(sessionID, LeaseKindCompaction, holder); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	nowMs := time.Now().UnixMilli()
	expiresMs := nowMs + leaseTTLMillis(ttl)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("acquire compaction lease: begin: %w", err)
	}
	rollback := func() {
		if rbErr := tx.Rollback(); rbErr != nil && s.logger != nil { //nolint:mutexio // mutex serializes sqlite connection access
			s.logger.Debug("acquire compaction lease: rollback failed", "error", rbErr)
		}
	}

	// Cross-kind rule: refuse while a turn held by another holder is live;
	// reclaim an expired turn lease (interrupted turn).
	var turnHolder string
	var turnExpires int64
	qerr := tx.QueryRowContext(ctx,
		`SELECT holder, expires_at FROM session_turn_leases WHERE session_id = ? AND kind = ?`,
		sessionID, LeaseKindTurn,
	).Scan(&turnHolder, &turnExpires) //nolint:mutexio // mutex serializes sqlite connection access
	switch {
	case qerr == nil && turnExpires > nowMs && turnHolder != holder:
		rollback()
		return nil, &ErrLeaseHeld{Holder: turnHolder, ExpiresAt: time.UnixMilli(turnExpires)}
	case qerr == nil && turnExpires <= nowMs:
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM session_turn_leases WHERE session_id = ? AND kind = ? AND expires_at <= ?`,
			sessionID, LeaseKindTurn, nowMs,
		); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			rollback()
			return nil, fmt.Errorf("acquire compaction lease: reclaim expired turn lease: %w", err)
		}
		if err := markLeaseExpiredTx(ctx, tx, sessionID); err != nil {
			rollback()
			return nil, err
		}
	case qerr != nil && !errors.Is(qerr, sql.ErrNoRows):
		rollback()
		return nil, fmt.Errorf("acquire compaction lease: read turn lease: %w", qerr)
	}

	acquiredAt, _, err := acquireLeaseRowTx(ctx, tx, sessionID, LeaseKindCompaction, holder, nowMs, expiresMs)
	if err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("acquire compaction lease: commit: %w", err)
	}
	return leaseReleaseFunc(s, sessionID, LeaseKindCompaction, holder, acquiredAt), nil
}

// RenewLease extends an unexpired lease held by holder. Renewing a lease that
// is missing, expired, or held by someone else fails with ErrLeaseNotHeld.
func (s *SQLiteStore) RenewLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("renew lease: session store unavailable")
	}
	if err := validateLeaseArgs(sessionID, kind, holder); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	nowMs := time.Now().UnixMilli()
	expiresMs := nowMs + leaseTTLMillis(ttl)

	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.ExecContext(ctx,
		`UPDATE session_turn_leases SET expires_at = ?
		 WHERE session_id = ? AND kind = ? AND holder = ? AND expires_at > ?`,
		expiresMs, sessionID, kind, holder, nowMs,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("renew lease: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("renew lease: rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("%w: session %s kind %s holder %s", ErrLeaseNotHeld, sessionID, kind, holder)
	}
	return nil
}

// LeaseHeldBy reports the current unexpired lease holder for (sessionID,
// kind). ok=false (and empty holder / zero expiry) when no live lease exists,
// including when an expired row has not yet been reclaimed.
func (s *SQLiteStore) LeaseHeldBy(ctx context.Context, sessionID, kind string) (string, time.Time, bool, error) {
	if s == nil || s.db == nil {
		return "", time.Time{}, false, fmt.Errorf("lease held by: session store unavailable")
	}
	if sessionID == "" {
		return "", time.Time{}, false, fmt.Errorf("lease held by: empty session id")
	}
	if kind != LeaseKindTurn && kind != LeaseKindCompaction {
		return "", time.Time{}, false, fmt.Errorf("lease held by: invalid kind %q", kind)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var holder string
	var expiresMs int64
	err := s.db.QueryRowContext(ctx,
		`SELECT holder, expires_at FROM session_turn_leases WHERE session_id = ? AND kind = ?`,
		sessionID, kind,
	).Scan(&holder, &expiresMs) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("lease held by: %w", err)
	}
	exp := time.UnixMilli(expiresMs)
	if expiresMs <= time.Now().UnixMilli() {
		return "", time.Time{}, false, nil
	}
	return holder, exp, true, nil
}
