//go:build e2e && harden_durability_pending

// TestAuditRetention_PruneBoundary is the G-DUR gate pin for finding H
// (audit chain unbounded, no prune) against the leaf-05 retention design:
// Store.Prune(ctx, RetentionPolicy{MaxAge, KeepLast}) dual policy, a
// chain_checkpoint record appended BEFORE deletion as the new anchor, and
// VerifyChain surviving the prune (bridge) while still detecting tamper on
// the survivor set.
//
// RED classification: compile-missing-symbol — auditlog.Prune and
// auditlog.RetentionPolicy are undefined today (the whole tagged package
// fails to compile; the durability half of this suite was proven behavior-RED
// separately). After leaf 05 lands, this file compiles and must pass
// unmodified.
package harden_durability

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
)

// auditCheckpointType is the record type pinned by leaf 05's design
// (05-audit-retention.md T1): the pre-deletion anchor row.
const auditCheckpointType = "chain_checkpoint"

// seedAuditChain appends n records with strictly increasing At stamps,
// all older than maxAge (base = now - maxAge - slack), and returns the
// final (newest) record.
func seedAuditChain(t *testing.T, store *auditlog.Store, n int, maxAge time.Duration) auditlog.Record {
	t.Helper()
	ctx := context.Background()
	base := time.Now().UTC().Add(-maxAge - 2*time.Hour)
	var last auditlog.Record
	for i := 0; i < n; i++ {
		rec, err := store.Append(ctx, auditlog.Record{
			Type:       "e2e_event",
			EmployeeID: "emp-gdur",
			Payload:    map[string]any{"n": float64(i), "action": "gate.seed"},
			At:         base.Add(time.Duration(i) * time.Second),
		})
		if err != nil {
			t.Fatalf("harden-durability: seed append %d: %v", i, err)
		}
		last = rec
	}
	return last
}

// liveSeqs reads the seq set of NON-checkpoint chain rows straight from the
// DB (independent of any prune-adjacent helper).
func liveSeqs(t *testing.T, store *auditlog.Store) map[uint64]bool {
	t.Helper()
	rows, err := store.ChainDB().Query(
		`SELECT seq FROM audit_log_chain WHERE type != ?`, auditCheckpointType)
	if err != nil {
		t.Fatalf("harden-durability: read live seqs: %v", err)
	}
	defer rows.Close()
	out := map[uint64]bool{}
	for rows.Next() {
		var s uint64
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("harden-durability: scan live seq: %v", err)
		}
		out[s] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("harden-durability: live seqs rows: %v", err)
	}
	return out
}

func checkpointCount(t *testing.T, store *auditlog.Store) int {
	t.Helper()
	var n int
	err := store.ChainDB().QueryRow(
		`SELECT COUNT(*) FROM audit_log_chain WHERE type = ?`, auditCheckpointType).Scan(&n)
	if err != nil {
		t.Fatalf("harden-durability: count checkpoints: %v", err)
	}
	return n
}

// TestAuditRetention_PruneBoundary (G-DUR T3, finding H)
//
// Given: a 100-record chain, every record older than the policy MaxAge.
//
// When: Prune(RetentionPolicy{MaxAge, KeepLast: 10}) runs (dual policy:
//
//	delete rows older than MaxAge AND beyond the newest KeepLast), followed
//	by the keep-all boundary case and a re-prune.
//
// Then:
//
//	a) exactly the 10 newest ORIGINAL records survive;
//	b) one chain_checkpoint anchor row exists, and its payload preserves the
//	   pre-prune head (seq_at=100, head_hash=<record hash of seq 100>) so
//	   the pruned tail is anchored, not silently gone;
//	c) VerifyChain passes on the PRUNED live set (the prune/bridge must not
//	   read as tampering);
//	d) tampering a survivor AFTER the prune still fails VerifyChain (retention
//	   must not weaken tamper detection at the bridge);
//	e) a keep-all policy (nothing older than MaxAge) prunes zero rows;
//	f) Prune is idempotent — a second same-policy call changes nothing;
//	g) ExportDigest keeps anchoring the LIVE head after the prune.
func TestAuditRetention_PruneBoundary(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := auditlog.OpenStore(filepath.Join(dir, "audit.db"), nil)
	if err != nil {
		t.Fatalf("harden-durability: open audit store: %v", err)
	}
	defer func() { _ = store.Close() }()

	const total = 100
	const keepLast = 10
	maxAge := 1 * time.Hour
	last := seedAuditChain(t, store, total, maxAge)

	// Sanity: the unpruned chain verifies (no test-fixture self-sabotage).
	if res, err := auditlog.VerifyChain(ctx, store.ChainDB()); err != nil || !res.OK {
		t.Fatalf("seeded chain must verify before prune: res=%+v err=%v", res, err)
	}

	// --- (a)+(b): prune with dual policy.
	// RED: auditlog.Prune / auditlog.RetentionPolicy undefined (compile).
	if _, err := store.Prune(ctx, auditlog.RetentionPolicy{
		MaxAge:   maxAge,
		KeepLast: keepLast,
	}); err != nil {
		t.Fatalf("Prune(maxAge=%v, keepLast=%d): %v", maxAge, keepLast, err)
	}

	survivors := liveSeqs(t, store)
	if len(survivors) != keepLast {
		t.Fatalf("survivor count = %d %v, want exactly %d newest originals",
			len(survivors), keys(survivors), keepLast)
	}
	for seq := uint64(total - keepLast + 1); seq <= uint64(total); seq++ {
		if !survivors[seq] {
			t.Fatalf("survivor set missing newest original seq %d: %v", seq, keys(survivors))
		}
	}
	if cps := checkpointCount(t, store); cps != 1 {
		t.Fatalf("checkpoint rows after prune = %d, want 1", cps)
	}
	var cpPayload string
	if err := store.ChainDB().QueryRow(
		`SELECT payload FROM audit_log_chain WHERE type = ? ORDER BY seq ASC LIMIT 1`,
		auditCheckpointType).Scan(&cpPayload); err != nil {
		t.Fatalf("read checkpoint payload: %v", err)
	}
	var cp map[string]any
	if err := json.Unmarshal([]byte(cpPayload), &cp); err != nil {
		t.Fatalf("checkpoint payload is not JSON (%q): %v", cpPayload, err)
	}
	if got, ok := cp["seq_at"].(float64); !ok || uint64(got) != last.Seq {
		t.Fatalf("checkpoint seq_at = %v, want %d (pre-prune head seq)", cp["seq_at"], last.Seq)
	}
	if got, ok := cp["head_hash"].(string); !ok || got != last.RecordHash {
		t.Fatalf("checkpoint head_hash = %q, want pre-prune head %q", cp["head_hash"], last.RecordHash)
	}

	// --- (c): VerifyChain passes on the PRUNED set.
	res, err := auditlog.VerifyChain(ctx, store.ChainDB())
	if err != nil {
		t.Fatalf("VerifyChain after prune: %v", err)
	}
	if !res.OK {
		t.Fatalf("pruned chain must verify via the checkpoint bridge, got broken_at=%d reason=%q",
			res.BrokenAt, res.Reason)
	}

	// --- (e): keep-all boundary — nothing older than MaxAge, nothing beyond
	// KeepLast: zero non-checkpoint rows deleted, no new checkpoint.
	before := liveSeqs(t, store)
	if _, err := store.Prune(ctx, auditlog.RetentionPolicy{
		MaxAge:   24 * time.Hour * 365, // nothing qualifies as old
		KeepLast: 1000,                 // nothing beyond the cap
	}); err != nil {
		t.Fatalf("keep-all Prune: %v", err)
	}
	after := liveSeqs(t, store)
	if len(after) != len(before) {
		t.Fatalf("keep-all policy deleted rows: before=%d after=%d", len(before), len(after))
	}
	if cps := checkpointCount(t, store); cps != 1 {
		t.Fatalf("keep-all Prune appended a checkpoint (count=%d, want 1 — prune must be a no-op)", cps)
	}

	// --- (f): idempotent re-prune with the original policy.
	if _, err := store.Prune(ctx, auditlog.RetentionPolicy{
		MaxAge:   maxAge,
		KeepLast: keepLast,
	}); err != nil {
		t.Fatalf("second Prune (idempotence): %v", err)
	}
	again := liveSeqs(t, store)
	if len(again) != keepLast {
		t.Fatalf("second Prune changed the survivor set: %v", keys(again))
	}
	for seq := range before {
		if !again[seq] {
			t.Fatalf("second Prune deleted survivor seq %d", seq)
		}
	}

	// --- (g): ExportDigest anchors the live head after the prune.
	anchorPath, err := store.ExportDigest(ctx, dir)
	if err != nil {
		t.Fatalf("ExportDigest after prune: %v", err)
	}
	head, ok, err := store.Head(ctx)
	if err != nil || !ok {
		t.Fatalf("Head after prune: ok=%v err=%v", ok, err)
	}
	data, err := os.ReadFile(anchorPath)
	if err != nil {
		t.Fatalf("read anchor file %s: %v", anchorPath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var anchor struct {
		Seq       uint64 `json:"seq"`
		ChainHead string `json:"chain_head"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &anchor); err != nil {
		t.Fatalf("decode anchor line %q: %v", lines[len(lines)-1], err)
	}
	if anchor.ChainHead != head.RecordHash || anchor.Seq != head.Seq {
		t.Fatalf("anchor = {seq:%d head:%q}, want live head {seq:%d head:%q}",
			anchor.Seq, anchor.ChainHead, head.Seq, head.RecordHash)
	}

	// --- (d): tamper detection survives the prune bridge — a raw payload
	// rewrite of a survivor (bypassing Append) must still fail VerifyChain.
	var tamperedSeq uint64
	for seq := range survivors {
		if tamperedSeq == 0 || seq < tamperedSeq {
			tamperedSeq = seq
		}
	}
	if _, err := store.ChainDB().Exec(
		`UPDATE audit_log_chain SET payload = ? WHERE seq = ?`,
		`{"action":"tampered"}`, tamperedSeq); err != nil {
		t.Fatalf("harden-durability: tamper survivor seq %d: %v", tamperedSeq, err)
	}
	res, err = auditlog.VerifyChain(ctx, store.ChainDB())
	if err != nil {
		t.Fatalf("VerifyChain after tamper: %v", err)
	}
	if res.OK {
		t.Fatal("tampering a post-prune survivor verified OK — retention broke tamper detection")
	}
	if res.BrokenAt != tamperedSeq {
		t.Fatalf("tamper reported at seq %d, want the tampered seq %d", res.BrokenAt, tamperedSeq)
	}
}

func keys(m map[uint64]bool) []uint64 {
	out := make([]uint64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
