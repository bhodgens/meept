package pii

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // sqlite driver registration
)

// ErrStoreClosed is returned by store operations after Close.
var ErrStoreClosed = errors.New("pii swap store is closed")

// SwapStore is a durable, session-scoped swap map:
// (session_id, token) -> (value, class), with a reverse index
// (session_id, class, value) -> token. Rows persist in a SQLite file
// under the caller-provided directory; an in-memory mirror serves the
// process lifetime. Values are in-process only and never appear in error
// strings (identifiers only).
//
// Lock discipline mirrors internal/security/secrets.go: one RWMutex, no
// I/O under the lock - writes snapshot state under the lock and execute
// after unlock, rolling the mirror back on failure.
type SwapStore struct {
	mu     sync.RWMutex
	mem    map[string]storeRow // storeKey(sessionID, token) -> row
	fwd    map[string]string   // storeKey(sessionID, class, value) -> token
	db     *sql.DB
	ins    *sql.Stmt
	closed bool
	// ttl is the restore window (research D4). 0 = session lifetime (rows
	// never expire). When > 0, Put stamps each row's expiry in unix
	// MILLISECONDS and the Resolve paths refuse expired rows. Millisecond
	// precision: a 1s window stamped in whole seconds expired instantly
	// whenever Put crossed a second boundary (TestSwapStoreRestoreWindowExpiry
	// flaked on CI).
	ttl time.Duration
}

// storeRow is one swap mapping.
type storeRow struct {
	Token  string
	Value  string
	Class  string
	Expiry int64 // unix milliseconds; 0 = session lifetime (legacy disk rows may hold seconds)
}

// NewSwapStore opens (or creates) the durable store under dir. A missing
// directory is created with 0700 (leaf 02 passes a MEEPT_HOME path).
func NewSwapStore(dir string) (*SwapStore, error) {
	if dir == "" {
		return nil, errors.New("pii swap store: dir is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("pii swap store: creating dir: %w", err)
	}
	// MkdirAll applies the mode only to dirs it CREATES; repair pre-existing
	// (bughunt 2026-11-07 infra-fixes F-2 class).
	_ = os.Chmod(dir, 0o700) //nolint:errcheck // best-effort tighten
	dbPath := filepath.Join(dir, "pii_swap.db")
	// Pre-create/tighten the DB file before sql.Open: swap rows map
	// placeholder tokens to the secret values they stand for, so the file
	// must never be world-readable (same contract as gatecapture 39dfb0ca).
	if f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close() //nolint:errcheck // existence+mode pin; sql.Open re-opens
	}
	_ = os.Chmod(dbPath, 0o600)                                                                     //nolint:errcheck // best-effort tighten
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)" // modernc _pragma form (bughunt 2026-11-07)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("pii swap store: open: %w", err)
	}
	schema := `CREATE TABLE IF NOT EXISTS pii_swaps (
		session_id TEXT NOT NULL,
		token      TEXT NOT NULL,
		value      TEXT NOT NULL,
		class      TEXT NOT NULL,
		expiry     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (session_id, token)
	);`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("pii swap store: schema: %w", err)
	}
	// WAL sidecars (-wal/-shm) only exist once the schema write activates
	// WAL, and SQLite creates them 0644 (bughunt 2026-11-07 infra-fixes
	// F-1 class). Tighten after the first write, not before sql.Open.
	for _, suffix := range []string{"-wal", "-shm"} {
		p := dbPath + suffix
		if _, statErr := os.Stat(p); statErr == nil {
			_ = os.Chmod(p, 0o600) //nolint:errcheck // best-effort tighten
		}
	}
	ins, err := db.Prepare(`INSERT INTO pii_swaps (session_id, token, value, class, expiry)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id, token) DO UPDATE SET value=excluded.value, class=excluded.class, expiry=excluded.expiry`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("pii swap store: prepare: %w", err)
	}

	st := &SwapStore{
		mem: make(map[string]storeRow),
		fwd: make(map[string]string),
		db:  db,
		ins: ins,
	}
	if err := st.loadFromDisk(); err != nil {
		defer ins.Close()
		defer db.Close()
		return nil, err
	}
	return st, nil
}

// loadFromDisk hydrates the in-memory mirrors from SQLite at open time.
// Rows are drained from the DB first and the maps filled after - no I/O
// under the lock (secrets.go discipline).
func (st *SwapStore) loadFromDisk() error {
	type diskRow struct {
		sessionID, token, value, class string
		expiry                         int64
	}
	var drained []diskRow
	rows, err := st.db.Query(`SELECT session_id, token, value, class, expiry FROM pii_swaps`)
	if err != nil {
		return fmt.Errorf("pii swap store: load: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r diskRow
		if err := rows.Scan(&r.sessionID, &r.token, &r.value, &r.class, &r.expiry); err != nil {
			return fmt.Errorf("pii swap store: scan row: %w", err)
		}
		drained = append(drained, r)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("pii swap store: load rows: %w", err)
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range drained {
		row := storeRow{Token: r.token, Value: r.value, Class: r.class, Expiry: r.expiry}
		st.mem[storeKey(r.sessionID, r.token)] = row
		st.fwd[forwardKey(r.sessionID, r.class, r.value)] = r.token
	}
	return nil
}

func storeKey(sessionID, token string) string {
	return sessionID + "\x00" + token
}

func forwardKey(sessionID, class, value string) string {
	return sessionID + "\x00" + class + "\x00" + value
}

func splitStoreKey(key string) (sessionID, token string, ok bool) {
	sessionID, token, ok = strings.Cut(key, "\x00")
	return sessionID, token, ok
}

// SetRestoreWindow enables the restore-window TTL (research D4): rows
// Put afterwards expire after the given window and the Resolve paths
// refuse them. A zero or negative window disables expiry (session
// lifetime). Called once at wiring time, before any Mask traffic.
func (st *SwapStore) SetRestoreWindow(d time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if d <= 0 {
		st.ttl = 0
		return
	}
	st.ttl = d
}

// expiryMillis normalizes a stored expiry to unix milliseconds. Current
// writes stamp milliseconds; rows written before the precision fix hold
// unix seconds (a value far below 1e12) and convert by *1000.
func expiryMillis(exp int64) int64 {
	if exp > 0 && exp < 1_000_000_000_000 {
		return exp * 1000
	}
	return exp
}

// expiredLocked reports whether a row is past its restore window. now is
// unix milliseconds; row.Expiry is unix milliseconds (or legacy seconds).
func expiredLocked(row storeRow, now int64) bool {
	return row.Expiry != 0 && now >= expiryMillis(row.Expiry)
}

// expiredDiskRow is one swept row destined for the on-disk DELETE: the
// mirror key's captured expiry rides along so the unlock→DELETE window
// (S-7/F12 TOCTOU) can tell a refreshed row from a still-expired one.
type expiredDiskRow struct {
	sessionID string
	token     string
	expiry    int64
}

// sweepExpiryOf returns the expiry the sweep captured for mirror key k,
// or 0 when the key had no usable disk identity (splitStoreKey failed).
// A refreshed row's expiry differs (or is 0 = no-TTL), so the equality
// check in the prune loop keeps exactly the still-expired rows.
func sweepExpiryOf(rows []expiredDiskRow, k string) int64 {
	sid, tok, ok := splitStoreKey(k)
	if !ok {
		return 0
	}
	for _, p := range rows {
		if p.sessionID == sid && p.token == tok {
			return p.expiry
		}
	}
	return 0
}

// sweepDeleteAndPrune is the second phase of the expired-row sweep,
// extracted from Put (S-7/F12): the on-disk DELETE and the mirror prune
// that both used to run inline after Put's unlock. The disk DELETE is
// guarded with the swept row's captured expiry so a concurrent re-Put of
// the same (session, token) — an UPSERT onto the same primary key with a
// fresh expiry — is never deleted, and the mirror prune re-checks each
// key under the lock so a refreshed row's mapping survives. The gate is
// len(expMem)+len(expFwd), not len(expDisk): splitStoreKey failures must
// not skip the prune (that left orphan fwd entries).
//
// RG-10/R2-4: the FWD prune is guarded by the same mem-row re-check, not
// a blind delete. A re-Put of the same (session, token) with the SAME
// value and class (the documented "idempotent update" shape) derives the
// identical forwardKey, so the refreshed row's fwd entry sits in expFwd
// (the row was expired at collect time) — deleting it blindly stripped
// TokenFor's mapping while st.mem kept the row. The guard: delete
// st.fwd[k] only when the corresponding mem row is still expired-or-
// missing, which also covers the fwd-target-vanished case.
func (st *SwapStore) sweepDeleteAndPrune(expMem []string, expFwd []string, expDisk []expiredDiskRow) {
	for _, p := range expDisk {
		if _, err := st.db.Exec(`DELETE FROM pii_swaps
			WHERE session_id = ? AND token = ? AND expiry = ?`,
			p.sessionID, p.token, p.expiry); err != nil {
			break // store likely closed/busy; mirrors below are still pruned
		}
	}
	if len(expMem) > 0 || len(expFwd) > 0 {
		st.mu.Lock()
		for _, k := range expMem {
			if row, has := st.mem[k]; !has || row.Expiry != sweepExpiryOf(expDisk, k) {
				// Row vanished or was refreshed (re-Put) since the
				// sweep: leave it alone.
				continue
			}
			delete(st.mem, k)
		}
		for _, k := range expFwd {
			// Same re-check as expMem (RG-10/R2-4): the fwd VALUE is the
			// token, and the mem key is (sid, token) — a same-value
			// re-Put derives the identical fwd key, so the refreshed
			// row's entry IS in expFwd; only a still-expired or vanished
			// mem row may lose its fwd entry.
			tok, hasTok := st.fwd[k]
			if !hasTok {
				continue // already pruned by an earlier leg of this sweep
			}
			sid, _, ok := splitStoreKey(k)
			if !ok {
				delete(st.fwd, k) // malformed key: prune (orphan cleanup)
				continue
			}
			if row, has := st.mem[storeKey(sid, tok)]; has && !expiredLocked(row, time.Now().UnixMilli()) {
				// The row was refreshed: keep its forward mapping.
				continue
			}
			delete(st.fwd, k)
		}
		st.mu.Unlock()
	}
}

// Put records a swap mapping for sessionID. Re-Putting the same
// (session, token) pair is an idempotent update.
//
// Bughunt A3-10 fix:
//   - the write handle is captured UNDER the lock, after the closed check,
//     and nil-guarded: Close sets st.db=nil together with st.closed under
//     the same lock, so a Put that passed the check can never dereference
//     a nil handle, and a racing Close yields the documented sql "closed"
//     error (handled by the mirror rollback below), never a panic.
//   - expired rows are swept from the in-memory mirrors on every Put
//     (lazy TTL eviction; the disk DELETE runs outside the lock per the
//     mutexio rule). Before this, the restore window was honoured only by
//     Resolve while raw PII values accumulated in st.mem/st.fwd (and on
//     disk) for the process lifetime.
func (st *SwapStore) Put(sessionID, token, value, class string) error {
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return ErrStoreClosed
	}
	var expiry int64
	now := time.Now().UnixMilli()
	if st.ttl > 0 {
		expiry = now + st.ttl.Milliseconds()
	}
	mkey := storeKey(sessionID, token)
	fkey := forwardKey(sessionID, class, value)
	prev, hadPrev := st.mem[mkey]
	prevTok, hadFwd := st.fwd[fkey]
	st.mem[mkey] = storeRow{Token: token, Value: value, Class: class, Expiry: expiry}
	st.fwd[fkey] = token
	db := st.db
	// Collect the expired rows (never the one just inserted) for eviction.
	var expMem []string
	var expFwd []string
	// expDisk carries the captured expiry per row (S-7/F12): the DELETE
	// below runs OUTSIDE the lock, so it must be able to tell a still-
	// expired row from one a concurrent Put has refreshed in the interim.
	var expDisk []expiredDiskRow // {sessionID, token, expiry}
	if st.ttl > 0 {
		for k, row := range st.mem {
			if k != mkey && expiredLocked(row, now) {
				expMem = append(expMem, k)
				if sid, _, ok := splitStoreKey(k); ok {
					expDisk = append(expDisk, expiredDiskRow{sessionID: sid, token: row.Token, expiry: row.Expiry})
				}
			}
		}
		for k, tok := range st.fwd {
			sid, _, ok := splitStoreKey(k)
			if !ok {
				continue
			}
			if row, has := st.mem[storeKey(sid, tok)]; !has || expiredLocked(row, now) {
				expFwd = append(expFwd, k)
			}
		}
	}
	st.mu.Unlock()

	// Defensive: db is captured under the same lock that Close uses to nil
	// it alongside st.closed, so this branch is unreachable today; keep it
	// so a future reopen/reset path can never dereference a nil handle.
	if db == nil {
		return ErrStoreClosed
	}

	// Disk eviction of the swept rows + mirror prune: best-effort,
	// outside the lock. S-7/F12 TOCTOU: between the sweep above and the
	// DELETE another goroutine may re-Put the same (session, token) with
	// a fresh expiry — its INSERT upserts the SAME primary key, so an
	// unconditional DELETE here would erase the fresh row and the mirror
	// prune would drop its mapping while its Put already returned nil.
	// The captured expiry guards both directions: the DELETE only removes
	// a row whose on-disk expiry still equals the swept one, and the
	// mirror prune re-checks each row under the lock. Extracted as a
	// method (not inline in Put) so the F12/S-7 pin drives the REAL
	// phases — reverting the guards inside it fails the pin.
	st.sweepDeleteAndPrune(expMem, expFwd, expDisk)

	if _, err := db.Exec(`INSERT INTO pii_swaps (session_id, token, value, class, expiry)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id, token) DO UPDATE SET value=excluded.value, class=excluded.class, expiry=excluded.expiry`,
		sessionID, token, value, class, expiry); err != nil {
		// Roll the in-memory mirrors back so they never diverge from disk.
		st.mu.Lock()
		if hadPrev {
			st.mem[mkey] = prev
		} else {
			delete(st.mem, mkey)
		}
		if hadFwd {
			st.fwd[fkey] = prevTok
		} else {
			delete(st.fwd, fkey)
		}
		st.mu.Unlock()
		// Error wraps the session index length, never the value text.
		return fmt.Errorf("pii swap store: put (session_len=%d): %w", len(sessionID), err)
	}
	return nil
}

// Resolve returns the original value for (sessionID, token). Tokens from
// other sessions never resolve here; rows past the restore window (TTL,
// research D4) are refused exactly like foreign tokens.
func (st *SwapStore) Resolve(sessionID, token string) (string, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	row, ok := st.mem[storeKey(sessionID, token)]
	if !ok {
		return "", false
	}
	if expiredLocked(row, time.Now().UnixMilli()) {
		return "", false
	}
	return row.Value, true
}

// TokenFor returns the existing token for (sessionID, class, value) if
// one was minted before - the in-session determinism the Swapper relies
// on (same value -> same token within a session, never across sessions).
func (st *SwapStore) TokenFor(sessionID, class, value string) (string, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	tok, ok := st.fwd[forwardKey(sessionID, class, value)]
	return tok, ok
}

// ResolveForRestore replaces ALL unexpired tokens belonging to sessionID
// in text with their original values and returns (restored, count).
// Tokens from other sessions, unknown tokens, and rows past the restore
// window (TTL, research D4) are left untouched as literals.
func (st *SwapStore) ResolveForRestore(sessionID, text string) (string, int) {
	// Snapshot the session's token set under the lock; replacement runs
	// after unlock (fixed-string matching, no I/O).
	now := time.Now().UnixMilli()
	st.mu.RLock()
	tokens := make(map[string]string, len(st.mem))
	for key, row := range st.mem {
		if sid, _, ok := splitStoreKey(key); ok && sid == sessionID && !expiredLocked(row, now) {
			tokens[row.Token] = row.Value
		}
	}
	st.mu.RUnlock()

	if len(tokens) == 0 {
		return text, 0
	}

	count := 0
	var b strings.Builder
	i := 0
	for i < len(text) {
		best, bestVal := "", ""
		for tok, val := range tokens {
			if len(tok) > len(best) && strings.HasPrefix(text[i:], tok) {
				best, bestVal = tok, val
			}
		}
		if best == "" {
			b.WriteByte(text[i])
			i++
			continue
		}
		b.WriteString(bestVal)
		count++
		i += len(best)
	}
	return b.String(), count
}

// Close releases the SQLite handle. Subsequent Puts fail with
// ErrStoreClosed; the on-disk rows remain for reopening.
func (st *SwapStore) Close() error {
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return nil
	}
	st.closed = true
	ins, db := st.ins, st.db
	st.ins, st.db = nil, nil
	st.mu.Unlock()
	// Close I/O OUTSIDE the lock (mutexio rule): the closed flag is
	// already set, so concurrent Put/Resolve see ErrStoreClosed while
	// the handles drain.
	if ins != nil {
		ins.Close()
	}
	if db != nil {
		return db.Close()
	}
	return nil
}
