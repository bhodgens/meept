package session

// Branch 06 test gate (00T-verify-tests.md): VerifyStore semantic checks
// (contract C-F1 / master GC8, feature F7a).
//
// RED intent: VerifyStore, Finding, VerifyReport and VerifyOptions are
// planned symbols in internal/session/verify.go that do not exist yet
// (compile RED). Assertions encode C-F1 once they land:
//
//   type Finding struct { Code, Severity, SessionID string; MessageID int64; Detail string }
//   type VerifyOptions struct { SessionID string; IncludeWarnings bool }
//   type VerifyReport struct { Findings []Finding; Sessions int; Messages int; Errors int; Warnings int }
//   func VerifyStore(ctx context.Context, db *sql.DB, opts VerifyOptions) (*VerifyReport, error)
//
// All 17 finding codes are seeded as raw-SQL faults on a temp sqlite store
// built from the real session store migrate() path.
//
// Package-level identifiers are sfVerify-prefixed to avoid collisions with
// the other in-package gate tests.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
)

const (
	sfVerifyMsgTS        = "2026-12-28T10:00:00Z"
	sfVerifyGhostMsgID   = int64(987654321)
	sfVerifySeverityErr  = "error"
	sfVerifySeverityWarn = "warn"
)

// sfVerifyNewStore opens a fresh temp sessions.db through the real
// NewSQLiteStore (migrate) path. Callers close via t.Cleanup.
func sfVerifyNewStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("sfVerify: NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("sfVerify: close store: %v", cerr)
		}
	})
	return store
}

func sfVerifyExec(t *testing.T, store *SQLiteStore, query string, args ...any) {
	t.Helper()
	if _, err := store.DB().Exec(query, args...); err != nil {
		t.Fatalf("sfVerify: exec %q: %v", query, err)
	}
}

func sfVerifyQueryInt(t *testing.T, store *SQLiteStore, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := store.DB().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("sfVerify: query %q: %v", query, err)
	}
	return n
}

// sfVerifyInsertMessage inserts one session_messages row via raw SQL so the
// FTS triggers fire exactly as a production write does. parentID is nil
// (NULL root) or an int64 message id.
func sfVerifyInsertMessage(t *testing.T, store *SQLiteStore, sessionID string, parentID any, role, entryType, content, timestamp string) int64 {
	t.Helper()
	if entryType == "" {
		entryType = "message"
	}
	res, err := store.DB().Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, ?, ?, ?, ?, ?, 'main')`,
		sessionID, role, content, timestamp, parentID, entryType,
	)
	if err != nil {
		t.Fatalf("sfVerify: insert message (%s/%s): %v", role, entryType, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("sfVerify: message last insert id: %v", err)
	}
	return id
}

func sfVerifyInsertToolCall(t *testing.T, store *SQLiteStore, messageID int64, toolName, callID string, seq int) {
	t.Helper()
	// session_tool_calls carries a FOREIGN KEY to session_messages and the
	// store opens with foreign_keys(1); the TOOLCALL_ORPHAN fixture seeds a
	// ghost message_id, so insert on a connection with FK enforcement
	// suspended and restore it before the connection returns to the pool
	// (same pattern as sfVerifyInsertMessageNoFK).
	ctx := context.Background()
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("sfVerify: acquire conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("sfVerify: foreign_keys=OFF: %v", err)
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq)
		 VALUES (?, ?, ?, '{}', NULL, ?)`,
		messageID, toolName, callID, seq,
	); err != nil {
		_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
		t.Fatalf("sfVerify: insert tool call: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("sfVerify: foreign_keys=ON: %v", err)
	}
}

// sfVerifyInsertMessageNoFK inserts a session_messages row with SQLite
// foreign-key enforcement suspended on a dedicated connection (the store
// opens with _pragma=foreign_keys(1), so a dangling parent_id is impossible
// through the ordinary handle). The connection is restored to FK ON before
// it returns to the pool. Used only to seed TREE_PARENT_MISSING faults.
func sfVerifyInsertMessageNoFK(t *testing.T, store *SQLiteStore, sessionID string, parentID any, role, entryType, content, timestamp string) int64 {
	t.Helper()
	ctx := context.Background()
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("sfVerify: acquire conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("sfVerify: foreign_keys=OFF: %v", err)
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, ?, ?, ?, ?, ?, 'main')`,
		sessionID, role, content, timestamp, parentID, entryType,
	)
	if err != nil {
		_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
		t.Fatalf("sfVerify: insert message with FK off: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("sfVerify: foreign_keys=ON: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("sfVerify: message last insert id: %v", err)
	}
	return id
}

func sfVerifySetLeaf(t *testing.T, store *SQLiteStore, sessionID string, messageID int64) {
	t.Helper()
	sfVerifyExec(t, store, `UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, messageID, sessionID)
}

// sfVerifyCleanSession creates a session with a valid 2-message chain
// (user -> assistant) and a leaf pointer at the tip. It returns the session
// id plus the two message ids (m1, m2).
func sfVerifyCleanSession(t *testing.T, store *SQLiteStore) (string, int64, int64) {
	t.Helper()
	sess, err := store.Create("sf-verify-clean")
	if err != nil {
		t.Fatalf("sfVerify: Create session: %v", err)
	}
	m1 := sfVerifyInsertMessage(t, store, sess.ID, nil, "user", "message", "hello", sfVerifyMsgTS)
	m2 := sfVerifyInsertMessage(t, store, sess.ID, m1, "assistant", "message", "hi", sfVerifyMsgTS)
	sfVerifySetLeaf(t, store, sess.ID, m2)
	return sess.ID, m1, m2
}

func sfVerifyFindingsForCode(rep *VerifyReport, code string) []Finding {
	if rep == nil {
		return nil
	}
	var out []Finding
	for _, f := range rep.Findings {
		if f.Code == code {
			out = append(out, f)
		}
	}
	return out
}

func sfVerifyHasFinding(rep *VerifyReport, code, sessionID string, messageID int64) bool {
	for _, f := range sfVerifyFindingsForCode(rep, code) {
		if sessionID != "" && f.SessionID != sessionID {
			continue
		}
		if messageID > 0 && f.MessageID != messageID {
			continue
		}
		return true
	}
	return false
}

func sfVerifyFormatFindings(rep *VerifyReport) string {
	if rep == nil {
		return "<nil report>"
	}
	out := ""
	for _, f := range rep.Findings {
		out += fmt.Sprintf("%+v\n", f)
	}
	return out
}

// TestGateVerifyShapes pins the exact C-F1 type shapes and JSON tags.
func TestGateVerifyShapes(t *testing.T) {
	// Compile-time pin of the exact VerifyStore signature.
	var _ func(context.Context, *sql.DB, VerifyOptions) (*VerifyReport, error) = VerifyStore

	opts := VerifyOptions{SessionID: "session-shape", IncludeWarnings: true}
	if opts.SessionID != "session-shape" || !opts.IncludeWarnings {
		t.Fatalf("VerifyOptions fields not usable: %+v", opts)
	}

	rep := &VerifyReport{
		Findings: []Finding{{
			Code:      "TREE_CYCLE",
			Severity:  "error",
			SessionID: "session-shape",
			MessageID: 42,
			Detail:    "cycle between 42 and 43",
		}},
		Sessions: 1,
		Messages: 2,
		Errors:   1,
		Warnings: 0,
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal VerifyReport: %v", err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("unmarshal VerifyReport: %v", err)
	}
	for _, key := range []string{"findings", "sessions", "messages", "errors", "warnings"} {
		if _, ok := top[key]; !ok {
			t.Errorf("VerifyReport JSON missing key %q: %s", key, raw)
		}
	}
	findings, ok := top["findings"].([]any)
	if !ok || len(findings) != 1 {
		t.Fatalf("VerifyReport.findings not a 1-element array: %s", raw)
	}
	f, ok := findings[0].(map[string]any)
	if !ok {
		t.Fatalf("finding is not an object: %s", raw)
	}
	for _, key := range []string{"code", "severity", "session_id", "message_id", "detail"} {
		if _, ok := f[key]; !ok {
			t.Errorf("Finding JSON missing key %q: %s", key, raw)
		}
	}
}

// TestGateVerifyCleanStore pins the negative case: a store built through the
// normal write path with a valid tree, tool-call iteration row, FTS rows and
// leaf pointer produces zero findings, and VerifyStore is read-only.
func TestGateVerifyCleanStore(t *testing.T) {
	ctx := context.Background()
	store := sfVerifyNewStore(t)

	sess, err := store.Create("sf-verify-clean")
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	m1 := sfVerifyInsertMessage(t, store, sess.ID, nil, "user", "message", "hello", sfVerifyMsgTS)
	// Per-iteration assistant row owning a dense tool call (seq 0) is VALID
	// under the branch-03 iteration model (C-F1 note).
	m2 := sfVerifyInsertMessage(t, store, sess.ID, m1, "assistant", "tool_iteration", "", sfVerifyMsgTS)
	sfVerifyInsertToolCall(t, store, m2, "read_file", "call-clean-1", 0)
	m3 := sfVerifyInsertMessage(t, store, sess.ID, m2, "assistant", "message", "done", sfVerifyMsgTS)
	sfVerifySetLeaf(t, store, sess.ID, m3)

	beforeMsgs := sfVerifyQueryInt(t, store, `SELECT COUNT(*) FROM session_messages`)
	beforeFTS := sfVerifyQueryInt(t, store, `SELECT COUNT(*) FROM session_messages_fts`)

	rep, err := VerifyStore(ctx, store.DB(), VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyStore(clean): %v", err)
	}
	if rep == nil {
		t.Fatal("VerifyStore(clean) returned nil report")
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("clean store produced findings:\n%s", sfVerifyFormatFindings(rep))
	}
	if rep.Sessions != 1 {
		t.Errorf("clean store Sessions = %d, want 1", rep.Sessions)
	}
	if rep.Messages != 3 {
		t.Errorf("clean store Messages = %d, want 3", rep.Messages)
	}
	if rep.Errors != 0 || rep.Warnings != 0 {
		t.Errorf("clean store Errors=%d Warnings=%d, want 0/0", rep.Errors, rep.Warnings)
	}

	// Read-only: verification must not mutate message or FTS rows.
	if after := sfVerifyQueryInt(t, store, `SELECT COUNT(*) FROM session_messages`); after != beforeMsgs {
		t.Errorf("VerifyStore changed session_messages count %d -> %d", beforeMsgs, after)
	}
	if after := sfVerifyQueryInt(t, store, `SELECT COUNT(*) FROM session_messages_fts`); after != beforeFTS {
		t.Errorf("VerifyStore changed session_messages_fts count %d -> %d", beforeFTS, after)
	}
}

// TestGateVerifyEachCode pins positive detection for all 17 C-F1 codes with
// seeded raw-SQL faults, including the documented severity class and the
// session/message ids on the finding.
func TestGateVerifyEachCode(t *testing.T) {
	ctx := context.Background()

	type sfVerifyCase struct {
		name     string
		code     string
		severity string
		// seed injects the fault on top of a fresh store (with a clean
		// baseline session where useful) and returns the expected
		// session/message ids (empty/zero = not asserted).
		seed func(t *testing.T, store *SQLiteStore) (wantSession string, wantMessage int64)
		// skip, when non-nil, reports whether the fault cannot be seeded in
		// this build (sqlite-vec absent -> ORPHAN_VECTOR suppression path).
		skip func(t *testing.T, store *SQLiteStore) string
	}

	cases := []sfVerifyCase{
		{
			name:     "TREE_PARENT_MISSING",
			code:     "TREE_PARENT_MISSING",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				m3 := sfVerifyInsertMessageNoFK(t, store, sessID, sfVerifyGhostMsgID, "assistant", "message", "orphan parent", sfVerifyMsgTS)
				sfVerifySetLeaf(t, store, sessID, m3)
				return sessID, m3
			},
		},
		{
			name:     "TREE_PARENT_CROSS_SESSION",
			code:     "TREE_PARENT_CROSS_SESSION",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessA, m1A, _ := sfVerifyCleanSession(t, store)
				_ = sessA
				sessB, err := store.Create("sf-verify-other")
				if err != nil {
					t.Fatalf("Create session B: %v", err)
				}
				b1 := sfVerifyInsertMessage(t, store, sessB.ID, m1A, "user", "message", "cross parent", sfVerifyMsgTS)
				sfVerifySetLeaf(t, store, sessB.ID, b1)
				return sessB.ID, b1
			},
		},
		{
			name:     "TREE_CYCLE",
			code:     "TREE_CYCLE",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				c1 := sfVerifyInsertMessage(t, store, sessID, nil, "assistant", "message", "cycle one", sfVerifyMsgTS)
				c2 := sfVerifyInsertMessage(t, store, sessID, c1, "assistant", "message", "cycle two", sfVerifyMsgTS)
				// Close the loop: c1.parent = c2, c2.parent = c1.
				sfVerifyExec(t, store, `UPDATE session_messages SET parent_id = ? WHERE id = ?`, c2, c1)
				sfVerifySetLeaf(t, store, sessID, c2)
				// Either node of the cycle is a valid finding target.
				return sessID, 0
			},
		},
		{
			name:     "LEAF_DANGLING",
			code:     "LEAF_DANGLING",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				sfVerifySetLeaf(t, store, sessID, sfVerifyGhostMsgID)
				return sessID, 0
			},
		},
		{
			name:     "LEAF_CROSS_SESSION",
			code:     "LEAF_CROSS_SESSION",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessA, _, _ := sfVerifyCleanSession(t, store)
				sessB, m1B, _ := sfVerifyCleanSession(t, store)
				_ = sessB
				// Session A's leaf points at session B's message.
				sfVerifySetLeaf(t, store, sessA, m1B)
				return sessA, 0
			},
		},
		{
			name:     "TOOLCALL_ORPHAN",
			code:     "TOOLCALL_ORPHAN",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sfVerifyCleanSession(t, store)
				sfVerifyInsertToolCall(t, store, sfVerifyGhostMsgID, "read_file", "call-orphan-1", 0)
				return "", sfVerifyGhostMsgID
			},
		},
		{
			name:     "TOOLCALL_UNPAIRED",
			code:     "TOOLCALL_UNPAIRED",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, m2 := sfVerifyCleanSession(t, store)
				// Tool call attached to a USER row: pairing requires an
				// assistant row (entry_type tool_iteration/message).
				u1 := sfVerifyInsertMessage(t, store, sessID, m2, "user", "message", "not an assistant", sfVerifyMsgTS)
				sfVerifyInsertToolCall(t, store, u1, "read_file", "call-unpaired-1", 0)
				sfVerifySetLeaf(t, store, sessID, u1)
				return sessID, u1
			},
		},
		{
			name:     "TOOLCALL_SEQ_GAP",
			code:     "TOOLCALL_SEQ_GAP",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, m2 := sfVerifyCleanSession(t, store)
				a1 := sfVerifyInsertMessage(t, store, sessID, m2, "assistant", "tool_iteration", "", sfVerifyMsgTS)
				// Dense seq must be 0..N-1; 0 and 2 leaves a gap at 1.
				sfVerifyInsertToolCall(t, store, a1, "read_file", "call-gap-1", 0)
				sfVerifyInsertToolCall(t, store, a1, "read_file", "call-gap-2", 2)
				sfVerifySetLeaf(t, store, sessID, a1)
				return sessID, a1
			},
		},
		{
			name:     "FTS_MISSING_ROW",
			code:     "FTS_MISSING_ROW",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, m1, _ := sfVerifyCleanSession(t, store)
				sfVerifyExec(t, store, `DELETE FROM session_messages_fts WHERE message_id = ?`, m1)
				return sessID, m1
			},
		},
		{
			name:     "FTS_ORPHAN_ROW",
			code:     "FTS_ORPHAN_ROW",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sfVerifyCleanSession(t, store)
				sfVerifyExec(t, store,
					`INSERT INTO session_messages_fts (message_id, session_id, role, content)
					 VALUES (?, 'session-ghost-fts', 'user', 'ghost row')`,
					sfVerifyGhostMsgID,
				)
				return "", sfVerifyGhostMsgID
			},
		},
		{
			name:     "TS_BAD_RECENCY",
			code:     "TS_BAD_RECENCY",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				sfVerifyExec(t, store, `UPDATE sessions SET last_activity = 'not-a-timestamp' WHERE id = ?`, sessID)
				return sessID, 0
			},
		},
		{
			name:     "TS_BAD_MESSAGE",
			code:     "TS_BAD_MESSAGE",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, m1, _ := sfVerifyCleanSession(t, store)
				sfVerifyExec(t, store, `UPDATE session_messages SET timestamp = '2026-12-28 10:00:00' WHERE id = ?`, m1)
				return sessID, m1
			},
		},
		{
			name:     "ORPHAN_PROJECTION",
			code:     "ORPHAN_PROJECTION",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sfVerifyCleanSession(t, store)
				const ghost = "session-ghost-projection"
				sfVerifyExec(t, store,
					`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES (?, 'k', 1, 0, '{}')`,
					ghost,
				)
				return ghost, 0
			},
		},
		{
			name:     "ORPHAN_DESCRIPTOR",
			code:     "ORPHAN_DESCRIPTOR",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sfVerifyCleanSession(t, store)
				// Both the parent and child session ids are missing so any
				// orphan rule (parent or child join) fires.
				sfVerifyExec(t, store,
					`INSERT INTO child_descriptors (child_id, parent_session_id, session_id, agent_id, state, descriptor_json, created_at, updated_at)
					 VALUES ('child-ghost-1', 'session-ghost-parent', 'session-ghost-child', '', 'pending', '{}', ?, ?)`,
					sfVerifyMsgTS, sfVerifyMsgTS,
				)
				return "", 0
			},
		},
		{
			name:     "ORPHAN_VECTOR",
			code:     "ORPHAN_VECTOR",
			severity: sfVerifySeverityWarn,
			skip: func(t *testing.T, store *SQLiteStore) string {
				var name string
				err := store.DB().QueryRow(
					`SELECT name FROM sqlite_master WHERE type='table' AND name='session_message_vectors'`,
				).Scan(&name)
				if err != nil || name != "session_message_vectors" {
					return "sqlite-vec vec0 table unavailable in this build; ORPHAN_VECTOR suppressed"
				}
				return ""
			},
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sfVerifyCleanSession(t, store)
				vec := make([]float32, store.embeddingDim)
				vec[0] = 1
				if err := store.StoreEmbedding(ctx, sfVerifyGhostMsgID, vec); err != nil {
					t.Fatalf("StoreEmbedding(ghost): %v", err)
				}
				return "", sfVerifyGhostMsgID
			},
		},
		{
			name:     "SCHEMA_VERSION_RANGE",
			code:     "SCHEMA_VERSION_RANGE",
			severity: sfVerifySeverityErr,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				// Out of range: far ahead of SessionFormatVersion.
				sfVerifyExec(t, store, `UPDATE sessions SET schema_version = 999 WHERE id = ?`, sessID)
				return sessID, 0
			},
		},
		{
			name:     "PROJECTION_WATERMARK",
			code:     "PROJECTION_WATERMARK",
			severity: sfVerifySeverityWarn,
			seed: func(t *testing.T, store *SQLiteStore) (string, int64) {
				sessID, _, _ := sfVerifyCleanSession(t, store)
				// Two corrupted watermarks against a 2-message session: one
				// far AHEAD of the message count, one NEGATIVE (lag beyond 0).
				// Either invariant reading (ahead-of-count or
				// lag/out-of-range) must flag at least one of these rows.
				sfVerifyExec(t, store,
					`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES (?, 'k-ahead', 1, 999999, '{}')`,
					sessID,
				)
				sfVerifyExec(t, store,
					`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES (?, 'k-neg', 1, -5, '{}')`,
					sessID,
				)
				return sessID, 0
			},
		},
	}

	if len(cases) != 17 {
		t.Fatalf("sfVerify: table has %d finding-code cases, want 17", len(cases))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := sfVerifyNewStore(t)
			if tc.skip != nil {
				if reason := tc.skip(t, store); reason != "" {
					t.Skip(reason)
				}
			}
			wantSession, wantMessage := tc.seed(t, store)

			rep, err := VerifyStore(ctx, store.DB(), VerifyOptions{IncludeWarnings: true})
			if err != nil {
				t.Fatalf("VerifyStore: %v", err)
			}
			if rep == nil {
				t.Fatal("VerifyStore returned nil report")
			}
			hits := sfVerifyFindingsForCode(rep, tc.code)
			if len(hits) == 0 {
				t.Fatalf("seeded fault %s not detected; findings:\n%s", tc.code, sfVerifyFormatFindings(rep))
			}
			if wantSession != "" || wantMessage > 0 {
				if !sfVerifyHasFinding(rep, tc.code, wantSession, wantMessage) {
					t.Fatalf("no %s finding with session=%q message=%d; findings:\n%s",
						tc.code, wantSession, wantMessage, sfVerifyFormatFindings(rep))
				}
			}
			matched := false
			for _, f := range hits {
				if wantSession != "" && f.SessionID != wantSession {
					continue
				}
				if wantMessage > 0 && f.MessageID != wantMessage {
					continue
				}
				matched = true
				if f.Severity != tc.severity {
					t.Errorf("%s severity = %q, want %q", tc.code, f.Severity, tc.severity)
				}
				if f.Detail == "" {
					t.Errorf("%s finding has empty Detail", tc.code)
				}
			}
			if !matched {
				t.Fatalf("no %s finding matched the expected ids", tc.code)
			}
			if tc.severity == sfVerifySeverityErr && rep.Errors < 1 {
				t.Errorf("report.Errors = %d, want >= 1 for error finding %s", rep.Errors, tc.code)
			}
			if tc.severity == sfVerifySeverityWarn && rep.Warnings < 1 {
				t.Errorf("report.Warnings = %d, want >= 1 for warn finding %s", rep.Warnings, tc.code)
			}
		})
	}
}

// TestGateVerifySessionScope pins VerifyOptions.SessionID scoping: a
// fault-free target session reports nothing while a faulted sibling still
// surfaces under an unscoped run.
func TestGateVerifySessionScope(t *testing.T) {
	ctx := context.Background()
	store := sfVerifyNewStore(t)

	cleanID, _, cleanM2 := sfVerifyCleanSession(t, store)
	faultID, _, _ := sfVerifyCleanSession(t, store)
	// Fault in the second session: dangling parent chain node.
	bad := sfVerifyInsertMessageNoFK(t, store, faultID, sfVerifyGhostMsgID, "assistant", "message", "bad parent", sfVerifyMsgTS)
	sfVerifySetLeaf(t, store, faultID, bad)

	scoped, err := VerifyStore(ctx, store.DB(), VerifyOptions{SessionID: cleanID, IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyStore(scoped): %v", err)
	}
	if len(scoped.Findings) != 0 {
		t.Fatalf("scoped verify of clean session %s reported sibling findings:\n%s", cleanID, sfVerifyFormatFindings(scoped))
	}
	if scoped.Sessions != 1 {
		t.Errorf("scoped Sessions = %d, want 1", scoped.Sessions)
	}
	if scoped.Messages != 2 {
		t.Errorf("scoped Messages = %d, want 2", scoped.Messages)
	}
	_ = cleanM2

	all, err := VerifyStore(ctx, store.DB(), VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyStore(all): %v", err)
	}
	if !sfVerifyHasFinding(all, "TREE_PARENT_MISSING", faultID, bad) {
		t.Fatalf("unscoped verify missed TREE_PARENT_MISSING in %s; findings:\n%s", faultID, sfVerifyFormatFindings(all))
	}
	if all.Sessions != 2 {
		t.Errorf("unscoped Sessions = %d, want 2", all.Sessions)
	}
}

// TestGateVerifyWarningsGate pins VerifyOptions.IncludeWarnings: warn-only
// faults are omitted from Findings when warnings are excluded and appear when
// included; error findings are unaffected.
func TestGateVerifyWarningsGate(t *testing.T) {
	ctx := context.Background()
	store := sfVerifyNewStore(t)

	sessID, _, _ := sfVerifyCleanSession(t, store)
	// warn: orphan projection row
	sfVerifyExec(t, store,
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('session-ghost-warn', 'k', 1, 0, '{}')`)
	// error: dangling leaf
	sfVerifySetLeaf(t, store, sessID, sfVerifyGhostMsgID)

	without, err := VerifyStore(ctx, store.DB(), VerifyOptions{IncludeWarnings: false})
	if err != nil {
		t.Fatalf("VerifyStore(warnings=false): %v", err)
	}
	if len(sfVerifyFindingsForCode(without, "ORPHAN_PROJECTION")) != 0 {
		t.Errorf("IncludeWarnings=false leaked ORPHAN_PROJECTION finding: %s", sfVerifyFormatFindings(without))
	}
	if !sfVerifyHasFinding(without, "LEAF_DANGLING", sessID, 0) {
		t.Errorf("IncludeWarnings=false suppressed error finding LEAF_DANGLING: %s", sfVerifyFormatFindings(without))
	}

	with, err := VerifyStore(ctx, store.DB(), VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyStore(warnings=true): %v", err)
	}
	if len(sfVerifyFindingsForCode(with, "ORPHAN_PROJECTION")) == 0 {
		t.Errorf("IncludeWarnings=true missed ORPHAN_PROJECTION: %s", sfVerifyFormatFindings(with))
	}
	if with.Warnings < 1 {
		t.Errorf("IncludeWarnings=true report.Warnings = %d, want >= 1", with.Warnings)
	}
}
