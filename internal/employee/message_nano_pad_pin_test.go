package employee

// #224 pins for the agent-message store's fixed-width created_at writer
// (the #198 follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - messageTime emits the fixed 30-char shape and collision instants
//     sort lexically (TestMessageTimeFixedWidth);
//   - DrainInbox keeps same-second messages in strict FIFO order
//     (TestMessageDrainSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are padded
//     by the real NewMessageStore open path, idempotently, and drain FIFO
//     order repairs (TestMessageStoreLegacyCreatedAtPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// messageCollisionPairs are the shapes that invert under the old
// RFC3339Nano writer plus a 1ns-apart pair that must still order strictly.
func messageCollisionPairs() [][2]time.Time {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	return [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
}

// TestMessageTimeFixedWidth pins the writer: fixed width matching the
// shared migrate predicate constant, still RFC3339Nano-parseable, strictly
// lexical for the RCA collision shapes.
func TestMessageTimeFixedWidth(t *testing.T) {
	for i, pair := range messageCollisionPairs() {
		lo, hi := messageTime(pair[0]), messageTime(pair[1])
		if len(lo) != migrate.FixedWidthTimeLen || len(hi) != migrate.FixedWidthTimeLen {
			t.Fatalf("pair %d: messageTime variable width: %q (%d) vs %q (%d)", i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
	}
	want := time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)
	back, err := time.Parse(time.RFC3339Nano, messageTime(want))
	if err != nil || !back.Equal(want) {
		t.Fatalf("messageTime roundtrip broken: %v %v", back, err)
	}
}

// TestMessageDrainSameSecondCollision pins the reported bug end-to-end:
// two messages enqueued for one recipient inside the SAME wall second —
// the earlier on a whole second, the later with a fraction — drain in
// chronological FIFO order (DrainInbox's ORDER BY created_at ASC, rowid
// ASC). Under the old variable-width writer the stored texts inverted it.
func TestMessageDrainSameSecondCollision(t *testing.T) {
	store, err := NewMessageStore(filepath.Join(t.TempDir(), "msgs.db"), nil)
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	mk := func(id string, at time.Time) {
		t.Helper()
		if err := store.Enqueue(&AgentMessage{
			ID: id, From: "emp-a", To: "emp-b", Body: "m-" + id, CreatedAt: at,
		}); err != nil {
			t.Fatalf("Enqueue %s: %v", id, err)
		}
	}
	mk("msg-whole", base)
	mk("msg-frac", collide)

	got, err := store.DrainInbox("emp-b", 10)
	if err != nil {
		t.Fatalf("DrainInbox: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("DrainInbox len = %d; want 2", len(got))
	}
	if got[0].ID != "msg-whole" || got[1].ID != "msg-frac" {
		t.Fatalf("drain order = [%s %s]; want [msg-whole msg-frac] (FIFO by instant)",
			got[0].ID, got[1].ID)
	}
}

// TestMessageStoreLegacyCreatedAtPadding seeds rows through the RAW old
// writer (bypassing Enqueue), reopens the store, and pins that
// NewMessageStore padded them to the fixed shape, repairs the drain FIFO
// order, and stays byte-stable across a second reopen.
func TestMessageStoreLegacyCreatedAtPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "msgs.db")
	ctx := context.Background()

	s0, err := NewMessageStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s0.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		id, createdAt string
	}{
		{"msg-legacy-whole", base.Format(time.RFC3339Nano)},               // trimmed shape
		{"msg-legacy-frac", base.Add(183388000).Format(time.RFC3339Nano)}, // ".183388Z"
		{"msg-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — collision shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO agent_messages (id, sender, recipient, body, state, created_at, delivered_at)
			 VALUES (?, 'emp-a', 'emp-b', 'b', 'queued', ?, NULL)`,
			sd.id, sd.createdAt); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	store, err := NewMessageStore(dbPath, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()

	// Padded shapes.
	want := map[string]string{
		"msg-legacy-whole": migrate.IsoTime(base),
		"msg-legacy-frac":  migrate.IsoTime(base.Add(183388000)),
		"msg-legacy-zero":  migrate.IsoTime(base.Add(183300000)),
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT id, created_at FROM agent_messages ORDER BY id`)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var id, ts string
		if err := rows.Scan(&id, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[id] = ts
	}
	rows.Close()
	for id, w := range want {
		if got[id] != w {
			t.Errorf("padded %s = %q, want %q", id, got[id], w)
		}
	}

	// The repair is the point: DrainInbox FIFO order is now by instant,
	// not by legacy text.
	drained, err := store.DrainInbox("emp-b", 10)
	if err != nil {
		t.Fatalf("DrainInbox after pad: %v", err)
	}
	if len(drained) != 3 || drained[0].ID != "msg-legacy-whole" ||
		drained[1].ID != "msg-legacy-zero" || drained[2].ID != "msg-legacy-frac" {
		t.Fatalf("post-pad drain order wrong; want [msg-legacy-whole msg-legacy-zero msg-legacy-frac]")
	}

	// Idempotence: reopen again — nothing changes.
	store.Close()
	store2, err := NewMessageStore(dbPath, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer store2.Close()
	rows2, err := store2.db.QueryContext(ctx,
		`SELECT id, created_at FROM agent_messages ORDER BY id`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var id, ts string
		if err := rows2.Scan(&id, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[id] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", id, got[id], ts)
		}
	}
}
