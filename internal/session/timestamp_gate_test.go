package session

// Branch 01 test gate (00T-timestamp-name-tests.md): canonical timestamp
// contracts C-A1 / master GC1.
//
// RED intent:
//   - TestGateTSIsoTimeContract references migrate.ParseIsoTime, a planned
//     helper that does not exist yet (compile RED).
//   - TestGateTSRecencyWrappersDelegate fails on today's duplicate
//     sessionRecencyLayout constant in recency.go.
//   - TestGateTSSaveMessagesUTC fails because message writes use
//     msg.Timestamp.Format(time.RFC3339) (offset survives) instead of
//     t.UTC().Format(time.RFC3339).
//   - TestGateTSLastActivityBumps fails because SaveMessages /
//     SaveMessagesWithToolCalls never advance sessions.last_activity.
//   - TestGateTSSessionColumnsFixedWidth fails because SetLastUserMessage
//     writes second-precision RFC3339 instead of the fixed-width UTC shape.
//   - TestGateTSBackfillLegacyTimestamps fails because migrate() does not
//     normalize offset-bearing message timestamps and does not pad
//     last_user_message_at / designation_* columns.

import (
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	_ "modernc.org/sqlite"
)

// gateTSFixedWidth is the pinned layout literal from C-A1 / GC1.
const gateTSFixedWidth = "2006-01-02T15:04:05.000000000Z07:00"

// TestGateTSIsoTimeContract pins the single layout source (C-A1 / GC1):
// IsoTimeLayout exact value, IsoTime UTC-normalizes to the fixed 30-char
// shape, and ParseIsoTime accepts fixed-width + legacy RFC3339/RFC3339Nano
// shapes while rejecting garbage.
func TestGateTSIsoTimeContract(t *testing.T) {
	if migrate.IsoTimeLayout != gateTSFixedWidth {
		t.Fatalf("migrate.IsoTimeLayout = %q, want %q", migrate.IsoTimeLayout, gateTSFixedWidth)
	}

	pst := time.FixedZone("PST", -8*3600)
	in := time.Date(2026, 12, 28, 15, 4, 5, 123456789, pst)
	got := migrate.IsoTime(in)
	want := "2026-12-28T23:04:05.123456789Z"
	if got != want {
		t.Fatalf("migrate.IsoTime(%v) = %q, want %q (UTC-normalized fixed width)", in, got, want)
	}
	if len(got) != migrate.FixedWidthTimeLen {
		t.Fatalf("migrate.IsoTime width = %d, want %d", len(got), migrate.FixedWidthTimeLen)
	}

	// Planned helper from C-A1 (absent today -> compile RED).
	round, err := migrate.ParseIsoTime(got)
	if err != nil {
		t.Fatalf("migrate.ParseIsoTime(%q): %v", got, err)
	}
	if !round.Equal(in.UTC()) {
		t.Fatalf("ParseIsoTime(IsoTime(t)) = %v, want %v", round, in.UTC())
	}

	legacy := []struct {
		name string
		in   string
		want time.Time
	}{
		{"rfc3339 seconds", "2026-12-28T23:04:05Z", time.Date(2026, 12, 28, 23, 4, 5, 0, time.UTC)},
		{"rfc3339nano trimmed", "2026-12-28T23:04:05.1833Z", time.Date(2026, 12, 28, 23, 4, 5, 183300000, time.UTC)},
		{"offset bearing", "2026-12-28T18:04:05-05:00", time.Date(2026, 12, 28, 23, 4, 5, 0, time.UTC)},
	}
	for _, tc := range legacy {
		parsed, err := migrate.ParseIsoTime(tc.in)
		if err != nil {
			t.Errorf("ParseIsoTime(%s %q): %v", tc.name, tc.in, err)
			continue
		}
		if !parsed.Equal(tc.want) {
			t.Errorf("ParseIsoTime(%s %q) = %v, want %v", tc.name, tc.in, parsed, tc.want)
		}
	}
	if _, err := migrate.ParseIsoTime("not-a-timestamp"); err == nil {
		t.Error("ParseIsoTime(garbage) = nil error, want error")
	}
}

// TestGateTSRecencyWrappersDelegate pins that internal/session's recency
// helpers are thin wrappers over migrate.IsoTime / migrate.ParseIsoTime and
// that the duplicate sessionRecencyLayout constant is gone (C-A1).
func TestGateTSRecencyWrappersDelegate(t *testing.T) {
	in := time.Date(2026, 7, 8, 9, 10, 11, 500000000, time.FixedZone("UTC+3", 3*3600))
	if got, want := recencyTime(in), migrate.IsoTime(in); got != want {
		t.Fatalf("recencyTime = %q, want migrate.IsoTime = %q", got, want)
	}
	if got := parseRecencyTime(migrate.IsoTime(in)); !got.Equal(in.UTC()) {
		t.Fatalf("parseRecencyTime(migrate.IsoTime(t)) = %v, want %v", got, in.UTC())
	}

	src, err := os.ReadFile("recency.go")
	if err != nil {
		t.Fatalf("read recency.go: %v", err)
	}
	body := string(src)
	if strings.Contains(body, "sessionRecencyLayout") {
		t.Error("recency.go still defines/uses the duplicate sessionRecencyLayout constant; it must be removed (C-A1)")
	}
	if !strings.Contains(body, "migrate.IsoTime") {
		t.Error("recency.go does not reference migrate.IsoTime; recency wrappers must delegate to internal/migrate (C-A1)")
	}
	if !strings.Contains(body, "migrate.ParseIsoTime") {
		t.Error("recency.go does not reference migrate.ParseIsoTime; parse wrapper must delegate to internal/migrate (C-A1)")
	}
	if strings.Contains(body, gateTSFixedWidth) {
		t.Error("recency.go still contains the raw layout literal; the layout must live only in internal/migrate (C-A1)")
	}
}

// TestGateTSSaveMessagesUTC pins that BOTH message-write paths store
// session_messages.timestamp as RFC3339 seconds UTC:
// t.UTC().Format(time.RFC3339). Offset-bearing and fractional timestamps must
// be normalized/truncated to UTC seconds.
func TestGateTSSaveMessagesUTC(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	sess, err := store.Create("gate-ts-utc")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cases := []struct {
		name string
		ts   time.Time
		want string
	}{
		{
			name: "save_messages_offset_plus2",
			ts:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*3600)),
			want: "2026-01-02T01:04:05Z",
		},
		{
			name: "save_messages_offset_minus5",
			ts:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC-5", -5*3600)),
			want: "2026-01-02T08:04:05Z",
		},
		{
			name: "save_messages_fractional_utc",
			ts:   time.Date(2026, 1, 2, 3, 4, 5, 987654321, time.UTC),
			want: "2026-01-02T03:04:05Z",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := store.SaveMessages(sess.ID, []Message{
				{Role: "user", Content: "gate " + tc.name, Timestamp: tc.ts},
			}); err != nil {
				t.Fatalf("SaveMessages: %v", err)
			}
			var stored string
			if err := store.db.QueryRow(
				`SELECT timestamp FROM session_messages WHERE session_id = ? AND content = ?`,
				sess.ID, "gate "+tc.name,
			).Scan(&stored); err != nil {
				t.Fatalf("read stored timestamp: %v", err)
			}
			if stored != tc.want {
				t.Fatalf("stored message timestamp = %q, want %q (%v UTC RFC3339 seconds)", stored, tc.want, tc.ts.UTC())
			}
		})
	}

	// SaveMessagesWithToolCalls is the second write path and must normalize
	// identically.
	offsetTS := time.Date(2026, 2, 3, 4, 5, 6, 0, time.FixedZone("UTC-7", -7*3600))
	msgs := []Message{{Role: "assistant", Content: "gate with tool calls", Timestamp: offsetTS}}
	tcs := map[int][]ToolCall{0: {{ToolName: "shell", ToolCallID: "gate-call-1", Arguments: `{}`, Seq: 0}}}
	if err := store.SaveMessagesWithToolCalls(sess.ID, msgs, tcs); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}
	var stored string
	if err := store.db.QueryRow(
		`SELECT timestamp FROM session_messages WHERE session_id = ? AND content = ?`,
		sess.ID, "gate with tool calls",
	).Scan(&stored); err != nil {
		t.Fatalf("read tool-call message timestamp: %v", err)
	}
	want := "2026-02-03T11:05:06Z"
	if stored != want {
		t.Fatalf("SaveMessagesWithToolCalls stored timestamp = %q, want %q", stored, want)
	}
}

// TestGateTSLastActivityBumps pins C-A1: SaveMessages and
// SaveMessagesWithToolCalls advance sessions.last_activity to
// max(existing, newest message timestamp) in fixed-width form, and
// ListFiltered orders by the bumped value.
func TestGateTSLastActivityBumps(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	sess, err := store.Create("gate-activity")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	msgTime := time.Date(2031, 3, 4, 5, 6, 7, 890000000, time.UTC)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "gate activity", Timestamp: msgTime},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	var got string
	if err := store.db.QueryRow(`SELECT last_activity FROM sessions WHERE id = ?`, sess.ID).Scan(&got); err != nil {
		t.Fatalf("read last_activity: %v", err)
	}
	if want := migrate.IsoTime(msgTime); got != want {
		t.Fatalf("last_activity after SaveMessages = %q, want %q (fix-width max(existing,newest))", got, want)
	}

	// max(existing, newest): an existing FUTURE activity must not move
	// backwards when an older message is saved.
	later := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	laterISO := migrate.IsoTime(later)
	if _, err := store.db.Exec(`UPDATE sessions SET last_activity = ? WHERE id = ?`, laterISO, sess.ID); err != nil {
		t.Fatalf("seed future last_activity: %v", err)
	}
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "older", Timestamp: msgTime},
	}); err != nil {
		t.Fatalf("SaveMessages (older): %v", err)
	}
	if err := store.db.QueryRow(`SELECT last_activity FROM sessions WHERE id = ?`, sess.ID).Scan(&got); err != nil {
		t.Fatalf("read last_activity: %v", err)
	}
	if got != laterISO {
		t.Fatalf("last_activity moved backwards on older message = %q, want %q", got, laterISO)
	}

	newer := time.Date(2036, 2, 2, 2, 2, 2, 250000000, time.UTC)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "newer", Timestamp: newer},
	}); err != nil {
		t.Fatalf("SaveMessages (newer): %v", err)
	}
	if err := store.db.QueryRow(`SELECT last_activity FROM sessions WHERE id = ?`, sess.ID).Scan(&got); err != nil {
		t.Fatalf("read last_activity: %v", err)
	}
	if want := migrate.IsoTime(newer); got != want {
		t.Fatalf("last_activity after newer message = %q, want %q", got, want)
	}

	// SaveMessagesWithToolCalls bumps too.
	sess2, err := store.Create("gate-activity-tc")
	if err != nil {
		t.Fatalf("Create 2: %v", err)
	}
	tcTime := time.Date(2032, 4, 5, 6, 7, 8, 0, time.UTC)
	if err := store.SaveMessagesWithToolCalls(sess2.ID,
		[]Message{{Role: "assistant", Content: "tc", Timestamp: tcTime}},
		map[int][]ToolCall{0: {{ToolName: "shell", ToolCallID: "gate-tc-1", Arguments: `{}`, Seq: 0}}},
	); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}
	if err := store.db.QueryRow(`SELECT last_activity FROM sessions WHERE id = ?`, sess2.ID).Scan(&got); err != nil {
		t.Fatalf("read last_activity 2: %v", err)
	}
	if want := migrate.IsoTime(tcTime); got != want {
		t.Fatalf("last_activity after SaveMessagesWithToolCalls = %q, want %q", got, want)
	}

	// Ordering: a session whose last_activity was advanced by a message save
	// sorts first in ListFiltered.
	listStore := newTestStore(t)
	defer listStore.Close()
	a, err := listStore.Create("gate-order-a")
	if err != nil {
		t.Fatalf("Create a: %v", err)
	}
	b, err := listStore.Create("gate-order-b")
	if err != nil {
		t.Fatalf("Create b: %v", err)
	}
	if b.ID == "" {
		t.Fatalf("Create b returned empty id")
	}
	if err := listStore.SaveMessages(a.ID, []Message{
		{Role: "user", Content: "bump a", Timestamp: time.Date(2033, 1, 1, 0, 0, 0, 0, time.UTC)},
	}); err != nil {
		t.Fatalf("SaveMessages a: %v", err)
	}
	listed, err := listStore.ListFiltered(nil)
	if err != nil {
		t.Fatalf("ListFiltered: %v", err)
	}
	if len(listed) < 2 {
		t.Fatalf("ListFiltered returned %d sessions, want 2", len(listed))
	}
	if listed[0].ID != a.ID {
		t.Fatalf("ListFiltered[0] = %s, want %s (advanced last_activity must sort first)", listed[0].ID, a.ID)
	}
}

// TestGateTSSessionColumnsFixedWidth pins that canonical session timestamp
// columns (created_at/last_activity/last_user_message_at/designation_*) use
// the fixed-width UTC shape. created_at/last_activity/designation already do
// today; last_user_message_at does not.
func TestGateTSSessionColumnsFixedWidth(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	sess, err := store.Create("gate-cols")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	at := time.Date(2026, 7, 8, 9, 10, 11, 123000000, time.FixedZone("UTC+3", 3*3600))
	if err := store.SetLastUserMessage(sess.ID, at); err != nil {
		t.Fatalf("SetLastUserMessage: %v", err)
	}
	var stored string
	if err := store.db.QueryRow(`SELECT last_user_message_at FROM sessions WHERE id = ?`, sess.ID).Scan(&stored); err != nil {
		t.Fatalf("read last_user_message_at: %v", err)
	}
	want := migrate.IsoTime(at)
	if stored != want {
		t.Fatalf("last_user_message_at = %q (%d chars), want %q (%d chars fixed-width UTC)",
			stored, len(stored), want, len(want))
	}
	got := store.Get(sess.ID)
	if got == nil {
		t.Fatal("Get returned nil")
	}
	if !got.LastUserMessageAt.Equal(at.UTC()) {
		t.Fatalf("Get.LastUserMessageAt = %v, want %v", got.LastUserMessageAt, at.UTC())
	}
}

// TestGateTSBackfillLegacyTimestamps seeds a legacy scratch sqlite DB with
// second-precision session timestamps, second-precision last_user_message_at
// + designation_* columns, and offset-bearing message timestamps, then opens
// the store and asserts the migration normalizes them; a second open is a
// no-op (idempotent).
func TestGateTSBackfillLegacyTimestamps(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy_timestamps.db")

	bootstrap, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("bootstrap store: %v", err)
	}
	if err := bootstrap.Close(); err != nil {
		t.Fatalf("close bootstrap: %v", err)
	}

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	const legacyTS = "2026-01-02T03:04:05Z" // 20-char second precision
	if _, err := raw.Exec(`
		INSERT INTO sessions (
			id, name, conversation_id, created_at, last_activity,
			attached_clients, worker_ids, last_user_message_at,
			designation_status, designation_created_at,
			designation_updated_at, designation_acknowledged_at
		) VALUES (?, ?, ?, ?, ?, '[]', '[]', ?, ?, ?, ?, ?)`,
		"session-gatelegacy01", "legacy-gate", "conv-gatelegacy01",
		legacyTS, legacyTS,
		legacyTS, "waiting_human", legacyTS, legacyTS, legacyTS,
	); err != nil {
		raw.Close()
		t.Fatalf("seed legacy session: %v", err)
	}
	if _, err := raw.Exec(`
		INSERT INTO session_messages (session_id, role, content, timestamp)
		VALUES
			('session-gatelegacy01', 'user', 'offset plus2', '2026-01-02T03:04:05+02:00'),
			('session-gatelegacy01', 'assistant', 'offset minus5', '2026-01-02T03:04:05-05:00')`,
	); err != nil {
		raw.Close()
		t.Fatalf("seed legacy messages: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	wantFixed := "2026-01-02T03:04:05.000000000Z"
	check := func(t *testing.T, store *SQLiteStore) {
		t.Helper()
		for _, col := range []string{
			"created_at", "last_activity", "last_user_message_at",
			"designation_created_at", "designation_updated_at", "designation_acknowledged_at",
		} {
			var got sql.NullString
			if err := store.db.QueryRow(
				`SELECT `+col+` FROM sessions WHERE id = ?`, "session-gatelegacy01",
			).Scan(&got); err != nil {
				t.Fatalf("read %s: %v", col, err)
			}
			if !got.Valid || got.String != wantFixed {
				t.Errorf("sessions.%s = %q (valid=%v, %d chars), want %q (fixed-width UTC)",
					col, got.String, got.Valid, len(got.String), wantFixed)
			}
		}
		rows, err := store.db.Query(
			`SELECT content, timestamp FROM session_messages WHERE session_id = ? ORDER BY id ASC`,
			"session-gatelegacy01",
		)
		if err != nil {
			t.Fatalf("read messages: %v", err)
		}
		defer rows.Close()
		wantMsgs := map[string]string{
			"offset plus2":  "2026-01-02T01:04:05Z",
			"offset minus5": "2026-01-02T08:04:05Z",
		}
		seen := 0
		for rows.Next() {
			var content, ts string
			if err := rows.Scan(&content, &ts); err != nil {
				t.Fatalf("scan message: %v", err)
			}
			seen++
			if want, ok := wantMsgs[content]; ok && ts != want {
				t.Errorf("message %q timestamp = %q, want %q (UTC RFC3339 seconds)", content, ts, want)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("rows: %v", err)
		}
		if seen != len(wantMsgs) {
			t.Errorf("message count = %d, want %d", seen, len(wantMsgs))
		}
	}

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen store (migration): %v", err)
	}
	check(t, store)
	if err := store.Close(); err != nil {
		t.Fatalf("close migrated store: %v", err)
	}

	// Idempotent: a second open must not change the normalized values.
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen store (idempotence): %v", err)
	}
	defer store2.Close()
	check(t, store2)
}
