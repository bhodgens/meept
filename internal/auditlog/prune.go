package auditlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CheckpointType is the record type of the pre-deletion anchor row written
// by Prune (plans/20261218-review-hardening leaf 05, finding H). Its payload
// is {"seq_at": <head seq at prune time>, "head_hash": <head record hash>,
// "count_pruned": <originals deleted in this batch>, "floor_after": <lowest
// surviving original seq>}. The checkpoint row is itself a hash-chain record
// written with the same canonical hashing as Append sites, so the next
// Append's prev_hash references it (prune-from-head-restart) and VerifyChain
// validates the bridge instead of the pruned genesis.
const CheckpointType = "chain_checkpoint"

// RetentionPolicy bounds audit_log_chain growth. A row is pruned only when
// BOTH triggers fire (dual policy, gate G-DUR T3):
//
//   - its At is older than MaxAge, AND
//   - it is beyond the newest KeepLast original rows (seq-ordered).
//
// MaxAge <= 0 or KeepLast <= 0 disables the whole prune (keep forever): the
// AND semantics with a disabled trigger could empty the chain, and an empty
// chain never verifies. Config defaults: 90 days / 10000 rows.
type RetentionPolicy struct {
	MaxAge   time.Duration
	KeepLast int
}

// PruneReport summarizes one Prune call. Checkpoint is the zero Record and
// CheckpointWritten is false when the call was a no-op (nothing qualified).
type PruneReport struct {
	RowsDeleted       int
	Survivors         []uint64 // live original seqs after the prune (seq-asc)
	Checkpoint        Record   // the anchor row appended before deletion
	CheckpointWritten bool
}

// Prune applies policy to the chain. Design: PRUNE-FROM-HEAD-RESTART. In ONE
// transaction: read the live original rows, compute the delete set, append a
// chain_checkpoint row at head+1 (prev_hash = current head's record_hash)
// anchoring the pre-prune head, then DELETE the pruned originals plus any
// checkpoints superseded below the new survivor floor (a stale checkpoint
// below the floor would strand a seq gap in the live walk; the new
// checkpoint carries the anchor role). A qualifying-nothing policy writes
// nothing, so Prune is idempotent.
func (s *Store) Prune(ctx context.Context, policy RetentionPolicy) (PruneReport, error) {
	var report PruneReport
	if policy.MaxAge <= 0 || policy.KeepLast <= 0 {
		return report, nil // disabled: keep forever
	}
	cutoff := time.Now().UTC().Add(-policy.MaxAge)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return report, fmt.Errorf("audit log prune: begin: %w", err)
	}
	defer func() {
		// Rollback after Commit is a documented no-op (sql.ErrTxDone).
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			s.logger.Debug("audit log prune: post-commit rollback", "error", rerr)
		}
	}()

	// 1. Enumerate live original rows (seq, at). The `at` column is
	// RFC3339Nano with variable fractional-second width, so the cutoff
	// compare parses and runs in Go, never lexically.
	rows, err := tx.QueryContext(ctx,
		`SELECT seq, at FROM audit_log_chain WHERE type != ? ORDER BY seq ASC`, CheckpointType)
	if err != nil {
		return report, fmt.Errorf("audit log prune: scan live: %w", err)
	}
	type liveRow struct {
		seq uint64
		at  time.Time
	}
	var live []liveRow
	for rows.Next() {
		var lr liveRow
		var at string
		if err := rows.Scan(&lr.seq, &at); err != nil {
			rows.Close()
			return report, fmt.Errorf("audit log prune: scan live row: %w", err)
		}
		if err := lr.at.UnmarshalJSON([]byte(`"` + at + `"`)); err != nil {
			rows.Close()
			return report, fmt.Errorf("audit log prune: live row %d at: %w", lr.seq, err)
		}
		live = append(live, lr)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return report, fmt.Errorf("audit log prune: live rows: %w", err)
	}
	rows.Close()

	// Dual trigger: old AND beyond the newest KeepLast (live is seq-asc).
	deleteSeqs := make([]uint64, 0, len(live))
	survivors := make([]uint64, 0, len(live))
	for i, lr := range live {
		if i < len(live)-policy.KeepLast && lr.at.Before(cutoff) {
			deleteSeqs = append(deleteSeqs, lr.seq)
		} else {
			survivors = append(survivors, lr.seq)
		}
	}
	if len(deleteSeqs) == 0 {
		return report, nil // no-op: no checkpoint, idempotent (gate cases e/f)
	}
	floorAfter := survivors[0] // survivors non-empty: KeepLast >= 1

	// 2. Read the head for the checkpoint link. The newest row of ANY type
	// — after an earlier prune a checkpoint can be the head until appends
	// resume.
	var (
		headSeq  uint64
		headHash string
	)
	err = tx.QueryRowContext(ctx,
		`SELECT seq, record_hash FROM audit_log_chain ORDER BY seq DESC LIMIT 1`).
		Scan(&headSeq, &headHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return report, fmt.Errorf("audit log prune: head: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return report, nil // empty table: nothing to anchor or delete
	}

	// 3. Append the checkpoint in THIS tx — same canonical hashing as the
	// Append sites (HashRecord over CanonicalJSON, key-order-independent).
	cp := Record{
		Seq:      headSeq + 1,
		PrevHash: headHash,
		Type:     CheckpointType,
		At:       time.Now().UTC(),
		Payload: map[string]any{
			"seq_at":       headSeq,
			"head_hash":    headHash,
			"count_pruned": len(deleteSeqs),
			"floor_after":  floorAfter,
		},
	}
	cpHash, err := HashRecord(cp)
	if err != nil {
		return report, fmt.Errorf("audit log prune: checkpoint hash: %w", err)
	}
	cp.RecordHash = cpHash
	cpPayload, err := CanonicalJSON(cp.Payload)
	if err != nil {
		return report, fmt.Errorf("audit log prune: checkpoint payload: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
        INSERT INTO audit_log_chain (seq, prev_hash, record_hash, type, employee_id, payload, at)
        VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cp.Seq, cp.PrevHash, cp.RecordHash, cp.Type, cp.EmployeeID,
		string(cpPayload), cp.At.Format(time.RFC3339Nano)); err != nil {
		return report, fmt.Errorf("audit log prune: checkpoint insert: %w", err)
	}

	// 4. Delete the pruned originals, then superseded checkpoints below the
	// new floor (see doc above). Checkpoints at/above the floor stay as
	// chain members the walk validates in place.
	for _, seq := range deleteSeqs {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM audit_log_chain WHERE seq = ?`, seq); err != nil {
			return report, fmt.Errorf("audit log prune: delete %d: %w", seq, err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM audit_log_chain WHERE type = ? AND seq < ?`,
		CheckpointType, floorAfter); err != nil {
		return report, fmt.Errorf("audit log prune: superseded checkpoints: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return report, fmt.Errorf("audit log prune: commit: %w", err)
	}
	report.RowsDeleted = len(deleteSeqs)
	report.Survivors = survivors
	report.Checkpoint = cp
	report.CheckpointWritten = true
	s.logger.Info("audit log prune complete",
		"rows_deleted", report.RowsDeleted,
		"checkpoint_seq", cp.Seq, "seq_at", headSeq,
		"floor_after", floorAfter, "survivors", len(survivors))
	return report, nil
}

// latestCheckpoint returns the newest chain_checkpoint row (by seq), for
// the ExportDigest anchor pin. ok=false when no checkpoint exists.
func (s *Store) latestCheckpoint(ctx context.Context) (rec Record, ok bool, err error) {
	var payload, at string
	err = s.db.QueryRowContext(ctx, `
        SELECT seq, prev_hash, record_hash, type, employee_id, payload, at
        FROM audit_log_chain WHERE type = ? ORDER BY seq DESC LIMIT 1`,
		CheckpointType).
		Scan(&rec.Seq, &rec.PrevHash, &rec.RecordHash, &rec.Type,
			&rec.EmployeeID, &payload, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("audit log latest checkpoint: %w", err)
	}
	if err := decodePayload(payload, &rec.Payload); err != nil {
		return Record{}, false, err
	}
	if err := rec.At.UnmarshalJSON([]byte(`"` + at + `"`)); err != nil {
		return Record{}, false, fmt.Errorf("audit log latest checkpoint: %w", err)
	}
	return rec, true, nil
}

// bridgeEvidence is the latest chain_checkpoint's floor pin (max seq — the
// most recent prune). VerifyChain fetches it BEFORE opening the walk cursor:
// the store pool pins MaxOpenConns(1), and a second query while the walk
// cursor holds the only connection would deadlock.
type bridgeEvidence struct {
	floorAfter uint64
	known      bool
}

func latestCheckpointBridge(ctx context.Context, db *sql.DB) (bridgeEvidence, error) {
	var payload string
	err := db.QueryRowContext(ctx,
		`SELECT payload FROM audit_log_chain WHERE type = ? ORDER BY seq DESC LIMIT 1`,
		CheckpointType).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return bridgeEvidence{}, nil
	}
	if err != nil {
		return bridgeEvidence{}, fmt.Errorf("verify chain: bridge scan: %w", err)
	}
	var m map[string]any
	if err := decodePayload(payload, &m); err != nil {
		return bridgeEvidence{}, nil // undecodable checkpoint: no bridge (fail-closed — the genesis check then demands seq 1)
	}
	// A bridge pin is only evidence when the checkpoint is internally
	// well-formed; head_hash/seq_at are hashed into the row's record_hash,
	// so any edit fails the walk's per-row hash check anyway. This gate
	// just refuses to honor a pin missing its fields.
	floor, okFloor := m["floor_after"].(float64) // JSON number → float64
	headHash, okHash := m["head_hash"].(string)
	_, okSeq := m["seq_at"].(float64)
	if !okFloor || !okHash || !okSeq || headHash == "" {
		return bridgeEvidence{}, nil
	}
	return bridgeEvidence{floorAfter: uint64(floor), known: true}, nil
}
