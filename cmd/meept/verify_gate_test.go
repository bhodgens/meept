package main

// Branch 06 test gate (00T-verify-tests.md): CLI verify surface
// (contract C-F2 / master GC8, feature F7b).
//
// RED intent: `meept session verify` does not exist yet (unknown subcommand /
// unknown --json flag) until leaf 02-verify-cli-rpc lands.
//
// Contract pinned here:
//   meept session verify [id|--all] [--json] [--fix]
//   - default --all when no id given
//   - exit code 0 when zero errors (warnings allowed), 1 when errors exist
//   - --json emits the VerifyReport JSON {findings,sessions,messages,errors,warnings}
//   - --fix applies ONLY the safe repair set (TREE_PARENT_MISSING,
//     LEAF_DANGLING/LEAF_CROSS_SESSION, FTS_MISSING_ROW/FTS_ORPHAN_ROW,
//     ORPHAN_PROJECTION/ORPHAN_DESCRIPTOR/ORPHAN_VECTOR, SCHEMA_VERSION_RANGE),
//     re-verifies, and reports {"repaired":{code:count}}.
//   - cycles and cross-session parents are REPORT-ONLY (never auto-repaired).
//
// The CLI resolves sessions.db under the daemon data dir (MEEPT_HOME-aware),
// so each test seeds a scratch MEEPT_HOME and execs the built binary to pin
// the real process exit codes.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

var (
	sfVerifyCLIBuildOnce sync.Once
	sfVerifyCLIBinPath   string
	sfVerifyCLIBuildErr  error
)

func sfVerifyCLIBinary(t *testing.T) string {
	t.Helper()
	sfVerifyCLIBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sf-verify-cli-*")
		if err != nil {
			sfVerifyCLIBuildErr = fmt.Errorf("mkdtemp: %w", err)
			return
		}
		bin := filepath.Join(dir, "meept")
		build := exec.Command("go", "build", "-o", bin, ".")
		build.Dir = "."
		out, berr := build.CombinedOutput()
		if berr != nil {
			sfVerifyCLIBuildErr = fmt.Errorf("go build meept: %v\n%s", berr, out)
			return
		}
		sfVerifyCLIBinPath = bin
	})
	if sfVerifyCLIBuildErr != nil {
		t.Fatalf("sfVerify: build CLI: %v", sfVerifyCLIBuildErr)
	}
	return sfVerifyCLIBinPath
}

// sfVerifyRunCLI runs the built meept binary against a scratch MEEPT_HOME and
// returns combined output plus the process exit code.
func sfVerifyRunCLI(t *testing.T, home string, args ...string) (string, int) {
	t.Helper()
	bin := sfVerifyCLIBinary(t)
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "MEEPT_HOME="+home)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		return out.String(), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), ee.ExitCode()
	}
	t.Fatalf("sfVerify: run %v: %v\noutput:\n%s", args, err, out.String())
	return "", -1
}

func sfVerifyOpenDB(t *testing.T, home string) *session.SQLiteStore {
	t.Helper()
	store, err := session.NewSQLiteStore(filepath.Join(home, "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("sfVerify: open sessions.db: %v", err)
	}
	return store
}

func sfVerifyCloseDB(t *testing.T, store *session.SQLiteStore) {
	t.Helper()
	if err := store.Close(); err != nil {
		t.Fatalf("sfVerify: close sessions.db: %v", err)
	}
}

func sfVerifySeedMsg(t *testing.T, store *session.SQLiteStore, sessionID string, parentID any, role, entryType, content, ts string) int64 {
	t.Helper()
	if entryType == "" {
		entryType = "message"
	}
	res, err := store.DB().Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, ?, ?, ?, ?, ?, 'main')`,
		sessionID, role, content, ts, parentID, entryType,
	)
	if err != nil {
		t.Fatalf("sfVerify: seed message: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("sfVerify: seed message id: %v", err)
	}
	return id
}

// sfVerifySeedMsgNoFK inserts a message row with SQLite foreign keys disabled
// on a dedicated connection so a dangling parent_id can be seeded (the store
// opens with _pragma=foreign_keys(1)). Restores FK ON before returning the
// connection to the pool.
func sfVerifySeedMsgNoFK(t *testing.T, store *session.SQLiteStore, sessionID string, parentID any, role, entryType, content, ts string) int64 {
	t.Helper()
	if entryType == "" {
		entryType = "message"
	}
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
		sessionID, role, content, ts, parentID, entryType,
	)
	if err != nil {
		_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
		t.Fatalf("sfVerify: seed message with FK off: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("sfVerify: foreign_keys=ON: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("sfVerify: seed message id: %v", err)
	}
	return id
}

// sfVerifySeedClean writes a clean session with a user->assistant chain and a
// leaf pointing at the tip. Returns session id, m1, m2.
func sfVerifySeedClean(t *testing.T, store *session.SQLiteStore, name string) (string, int64, int64) {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("sfVerify: create session: %v", err)
	}
	const ts = "2026-12-28T10:00:00Z"
	m1 := sfVerifySeedMsg(t, store, sess.ID, nil, "user", "message", "hello", ts)
	m2 := sfVerifySeedMsg(t, store, sess.ID, m1, "assistant", "message", "hi", ts)
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, m2, sess.ID); err != nil {
		t.Fatalf("sfVerify: set leaf: %v", err)
	}
	return sess.ID, m1, m2
}

type sfVerifyCLIFinding struct {
	Code      string `json:"code"`
	Severity  string `json:"severity"`
	SessionID string `json:"session_id"`
	MessageID int64  `json:"message_id"`
	Detail    string `json:"detail"`
}

type sfVerifyCLIReport struct {
	Findings []sfVerifyCLIFinding `json:"findings"`
	Sessions int                  `json:"sessions"`
	Messages int                  `json:"messages"`
	Errors   int                  `json:"errors"`
	Warnings int                  `json:"warnings"`
}

// sfVerifyParseReportJSON decodes a --json CLI invocation into the
// VerifyReport and an optional repaired map. The report fields must be
// present; an envelope {report: {...}, repaired: {...}} is accepted as well
// as a flat report with a top-level repaired key.
func sfVerifyParseReportJSON(t *testing.T, out string) (sfVerifyCLIReport, map[string]int) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &top); err != nil {
		t.Fatalf("sfVerify: CLI --json output is not valid JSON: %v\noutput:\n%s", err, out)
	}
	reportRaw := json.RawMessage(out)
	if _, ok := top["findings"]; !ok {
		nested, ok := top["report"]
		if !ok {
			t.Fatalf("sfVerify: CLI --json output has neither top-level findings nor report envelope:\n%s", out)
		}
		reportRaw = nested
	}
	var rep sfVerifyCLIReport
	if err := json.Unmarshal(reportRaw, &rep); err != nil {
		t.Fatalf("sfVerify: decode VerifyReport: %v\nreport:\n%s", err, reportRaw)
	}
	var reportMap map[string]json.RawMessage
	if err := json.Unmarshal(reportRaw, &reportMap); err != nil {
		t.Fatalf("sfVerify: decode VerifyReport map: %v", err)
	}
	for _, key := range []string{"findings", "sessions", "messages", "errors", "warnings"} {
		if _, ok := reportMap[key]; !ok {
			t.Errorf("sfVerify: --json report missing key %q: %s", key, reportRaw)
		}
	}

	repaired := map[string]int{}
	if raw, ok := top["repaired"]; ok {
		if err := json.Unmarshal(raw, &repaired); err != nil {
			t.Fatalf("sfVerify: decode repaired map: %v", err)
		}
	} else if raw, ok := reportMap["repaired"]; ok {
		if err := json.Unmarshal(raw, &repaired); err != nil {
			t.Fatalf("sfVerify: decode repaired map: %v", err)
		}
	}
	return rep, repaired
}

func sfVerifyHasCode(rep sfVerifyCLIReport, code, sessionID string) bool {
	for _, f := range rep.Findings {
		if f.Code != code {
			continue
		}
		if sessionID != "" && f.SessionID != sessionID {
			continue
		}
		return true
	}
	return false
}

func sfVerifyFindCode(rep sfVerifyCLIReport, code string) *sfVerifyCLIFinding {
	for i := range rep.Findings {
		if rep.Findings[i].Code == code {
			return &rep.Findings[i]
		}
	}
	return nil
}

// TestGateVerifyCLIClean pins the clean-store CLI posture: default --all,
// exit 0 on zero errors, and the exact VerifyReport JSON keys with counts.
func TestGateVerifyCLIClean(t *testing.T) {
	home := t.TempDir()
	store := sfVerifyOpenDB(t, home)
	_, _, _ = sfVerifySeedClean(t, store, "cli-clean")
	sfVerifyCloseDB(t, store)

	out, code := sfVerifyRunCLI(t, home, "session", "verify", "--json")
	if code != 0 {
		t.Fatalf("session verify --json on clean store exit = %d, want 0\noutput:\n%s", code, out)
	}
	rep, _ := sfVerifyParseReportJSON(t, out)
	if len(rep.Findings) != 0 {
		t.Errorf("clean store findings = %+v, want none", rep.Findings)
	}
	if rep.Errors != 0 || rep.Warnings != 0 {
		t.Errorf("clean store errors=%d warnings=%d, want 0/0", rep.Errors, rep.Warnings)
	}
	if rep.Sessions != 1 {
		t.Errorf("clean store sessions = %d, want 1", rep.Sessions)
	}
	if rep.Messages != 2 {
		t.Errorf("clean store messages = %d, want 2", rep.Messages)
	}

	// Explicit --all is accepted and equivalent.
	outAll, codeAll := sfVerifyRunCLI(t, home, "session", "verify", "--all", "--json")
	if codeAll != 0 {
		t.Fatalf("session verify --all --json on clean store exit = %d, want 0\noutput:\n%s", codeAll, outAll)
	}
	if _, err := func() (sfVerifyCLIReport, error) {
		var r sfVerifyCLIReport
		err := json.Unmarshal([]byte(outAll), &r)
		return r, err
	}(); err != nil {
		t.Errorf("session verify --all --json output is not a VerifyReport: %v\n%s", err, outAll)
	}
}

// TestGateVerifyCLIFaultExitAndShape pins: a seeded error fault drives exit 1,
// the --json report carries the exact Finding JSON shape and ids, and the
// human table output names the finding code/session.
func TestGateVerifyCLIFaultExitAndShape(t *testing.T) {
	home := t.TempDir()
	store := sfVerifyOpenDB(t, home)
	sessID, _, m2 := sfVerifySeedClean(t, store, "cli-fault")
	const ts = "2026-12-28T10:00:00Z"
	// Dangling parent on a new tip message -> TREE_PARENT_MISSING (error).
	bad := sfVerifySeedMsgNoFK(t, store, sessID, int64(987654321), "assistant", "message", "bad parent", ts)
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, bad, sessID); err != nil {
		t.Fatalf("set leaf: %v", err)
	}
	_ = m2
	sfVerifyCloseDB(t, store)

	out, code := sfVerifyRunCLI(t, home, "session", "verify", "--all", "--json")
	if code != 1 {
		t.Fatalf("session verify on faulted store exit = %d, want 1\noutput:\n%s", code, out)
	}
	rep, _ := sfVerifyParseReportJSON(t, out)
	f := sfVerifyFindCode(rep, "TREE_PARENT_MISSING")
	if f == nil {
		t.Fatalf("TREE_PARENT_MISSING missing from CLI report: %+v", rep.Findings)
	}
	if f.SessionID != sessID {
		t.Errorf("finding session_id = %q, want %q", f.SessionID, sessID)
	}
	if f.MessageID != bad {
		t.Errorf("finding message_id = %d, want %d", f.MessageID, bad)
	}
	if f.Severity != "error" {
		t.Errorf("finding severity = %q, want error", f.Severity)
	}
	if f.Detail == "" {
		t.Errorf("finding detail is empty")
	}
	if rep.Errors < 1 {
		t.Errorf("report errors = %d, want >= 1", rep.Errors)
	}
	if rep.Sessions != 1 {
		t.Errorf("report sessions = %d, want 1", rep.Sessions)
	}

	// Human-readable default output must name the finding code and session.
	human, codeHuman := sfVerifyRunCLI(t, home, "session", "verify", "--all")
	if codeHuman != 1 {
		t.Fatalf("session verify (human) exit = %d, want 1\noutput:\n%s", codeHuman, human)
	}
	if !strings.Contains(human, "TREE_PARENT_MISSING") {
		t.Errorf("human verify output does not name TREE_PARENT_MISSING:\n%s", human)
	}
	if !strings.Contains(human, sessID) {
		t.Errorf("human verify output does not name session %s:\n%s", sessID, human)
	}
}

// TestGateVerifyCLIFixSafeSet pins --fix on the safe repair set: every seeded
// safe fault is repaired, repair counts are reported under the finding code,
// re-verification exits 0, and the underlying rows are actually fixed.
func TestGateVerifyCLIFixSafeSet(t *testing.T) {
	home := t.TempDir()
	store := sfVerifyOpenDB(t, home)
	sessID, _, m2 := sfVerifySeedClean(t, store, "cli-fix")
	const ts = "2026-12-28T10:00:00Z"
	// TREE_PARENT_MISSING: dangling parent on new tip message m3.
	m3 := sfVerifySeedMsgNoFK(t, store, sessID, int64(987654321), "assistant", "message", "fix me", ts)
	// LEAF_DANGLING: leaf points at a nonexistent message.
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("set dangling leaf: %v", err)
	}
	// SCHEMA_VERSION_RANGE: behind the current format version.
	if _, err := store.DB().Exec(`UPDATE sessions SET schema_version = 0 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("set schema_version 0: %v", err)
	}
	// ORPHAN_PROJECTION / ORPHAN_DESCRIPTOR: side-table rows with no session.
	if _, err := store.DB().Exec(
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('session-ghost-cli', 'k', 1, 0, '{}')`,
	); err != nil {
		t.Fatalf("seed orphan projection: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO child_descriptors (child_id, parent_session_id, session_id, agent_id, state, descriptor_json, created_at, updated_at)
		 VALUES ('child-ghost-cli', 'session-ghost-parent', 'session-ghost-child', '', 'pending', '{}', ?, ?)`,
		ts, ts,
	); err != nil {
		t.Fatalf("seed orphan descriptor: %v", err)
	}
	sfVerifyCloseDB(t, store)

	out, code := sfVerifyRunCLI(t, home, "session", "verify", "--all", "--fix", "--json")
	if code != 0 {
		t.Fatalf("session verify --fix exit = %d, want 0 after safe repairs\noutput:\n%s", code, out)
	}
	rep, repaired := sfVerifyParseReportJSON(t, out)
	if rep.Errors != 0 {
		t.Errorf("post-fix report errors = %d, want 0 (findings: %+v)", rep.Errors, rep.Findings)
	}
	for _, f := range rep.Findings {
		if f.Severity == "error" {
			t.Errorf("post-fix report still has error finding: %+v", f)
		}
	}
	for _, wantCode := range []string{
		"TREE_PARENT_MISSING", "LEAF_DANGLING", "ORPHAN_PROJECTION", "ORPHAN_DESCRIPTOR", "SCHEMA_VERSION_RANGE",
	} {
		if repaired[wantCode] < 1 {
			t.Errorf("repaired map = %v, want positive count for %s", repaired, wantCode)
		}
	}

	// Underlying rows must actually be repaired.
	store2 := sfVerifyOpenDB(t, home)
	defer sfVerifyCloseDB(t, store2)
	leaf := sfVerifyQueryRowInt64(t, store2, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessID)
	if leaf != m3 {
		t.Errorf("leaf_message_id = %d, want repaired tip %d", leaf, m3)
	}
	parent := sfVerifyQueryRowInt64(t, store2, `SELECT parent_id FROM session_messages WHERE id = ?`, m3)
	if parent != m2 {
		t.Errorf("m3 parent_id = %d, want re-chained %d", parent, m2)
	}
	ver := sfVerifyQueryRowInt64(t, store2, `SELECT schema_version FROM sessions WHERE id = ?`, sessID)
	if ver != session.SessionFormatVersion {
		t.Errorf("schema_version = %d, want %d", ver, session.SessionFormatVersion)
	}
	if n := sfVerifyQueryRowInt64(t, store2, `SELECT COUNT(*) FROM session_projection_cache WHERE session_id = 'session-ghost-cli'`); n != 0 {
		t.Errorf("orphan projection rows = %d, want 0 after --fix", n)
	}
	if n := sfVerifyQueryRowInt64(t, store2, `SELECT COUNT(*) FROM child_descriptors WHERE child_id = 'child-ghost-cli'`); n != 0 {
		t.Errorf("orphan descriptor rows = %d, want 0 after --fix", n)
	}
}

func sfVerifyQueryRowInt64(t *testing.T, store *session.SQLiteStore, query string, args ...any) int64 {
	t.Helper()
	var v sql.NullInt64
	if err := store.DB().QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("sfVerify: query %q: %v", query, err)
	}
	return v.Int64
}

// TestGateVerifyCLIFixReportOnlyUntouched pins that --fix NEVER repairs
// cycles or cross-session parents: the store is unchanged and re-verification
// still exits 1 with both codes reported.
func TestGateVerifyCLIFixReportOnlyUntouched(t *testing.T) {
	home := t.TempDir()
	store := sfVerifyOpenDB(t, home)
	const ts = "2026-12-28T10:00:00Z"

	// Session A: 2-message cycle.
	sessA, err := store.Create("cli-cycle")
	if err != nil {
		t.Fatalf("create session A: %v", err)
	}
	a1 := sfVerifySeedMsg(t, store, sessA.ID, nil, "assistant", "message", "cycle one", ts)
	a2 := sfVerifySeedMsg(t, store, sessA.ID, a1, "assistant", "message", "cycle two", ts)
	if _, err := store.DB().Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, a2, a1); err != nil {
		t.Fatalf("close cycle: %v", err)
	}
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, a2, sessA.ID); err != nil {
		t.Fatalf("set leaf A: %v", err)
	}

	// Session B: parent points into session A.
	sessB, err := store.Create("cli-cross")
	if err != nil {
		t.Fatalf("create session B: %v", err)
	}
	b1 := sfVerifySeedMsg(t, store, sessB.ID, a1, "user", "message", "cross parent", ts)
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, b1, sessB.ID); err != nil {
		t.Fatalf("set leaf B: %v", err)
	}
	sfVerifyCloseDB(t, store)

	out, code := sfVerifyRunCLI(t, home, "session", "verify", "--all", "--fix", "--json")
	if code != 1 {
		t.Fatalf("session verify --fix with report-only faults exit = %d, want 1 (errors remain)\noutput:\n%s", code, out)
	}
	rep, repaired := sfVerifyParseReportJSON(t, out)
	if !sfVerifyHasCode(rep, "TREE_CYCLE", sessA.ID) {
		t.Errorf("post-fix report missed TREE_CYCLE for %s: %+v", sessA.ID, rep.Findings)
	}
	if !sfVerifyHasCode(rep, "TREE_PARENT_CROSS_SESSION", sessB.ID) {
		t.Errorf("post-fix report missed TREE_PARENT_CROSS_SESSION for %s: %+v", sessB.ID, rep.Findings)
	}
	for _, reportOnly := range []string{"TREE_CYCLE", "TREE_PARENT_CROSS_SESSION"} {
		if n := repaired[reportOnly]; n != 0 {
			t.Errorf("--fix repaired report-only code %s (%d), must never auto-repair", reportOnly, n)
		}
	}

	// Rows must be byte-identical to the seeded fault state.
	store2 := sfVerifyOpenDB(t, home)
	defer sfVerifyCloseDB(t, store2)
	if got := sfVerifyQueryRowInt64(t, store2, `SELECT parent_id FROM session_messages WHERE id = ?`, a1); got != a2 {
		t.Errorf("cycle a1.parent_id = %d, want unchanged %d", got, a2)
	}
	if got := sfVerifyQueryRowInt64(t, store2, `SELECT parent_id FROM session_messages WHERE id = ?`, a2); got != a1 {
		t.Errorf("cycle a2.parent_id = %d, want unchanged %d", got, a1)
	}
	if got := sfVerifyQueryRowInt64(t, store2, `SELECT parent_id FROM session_messages WHERE id = ?`, b1); got != a1 {
		t.Errorf("cross-session b1.parent_id = %d, want unchanged %d", got, a1)
	}
	if got := sfVerifyQueryRowInt64(t, store2, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessA.ID); got != a2 {
		t.Errorf("leaf A = %d, want unchanged %d", got, a2)
	}
	if got := sfVerifyQueryRowInt64(t, store2, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessB.ID); got != b1 {
		t.Errorf("leaf B = %d, want unchanged %d", got, b1)
	}
}

// TestGateVerifyCLISessionScoping pins `session verify <id>` scoping vs the
// default --all when no id is given.
func TestGateVerifyCLISessionScoping(t *testing.T) {
	home := t.TempDir()
	store := sfVerifyOpenDB(t, home)
	cleanID, _, _ := sfVerifySeedClean(t, store, "cli-scope-clean")
	faultID, _, _ := sfVerifySeedClean(t, store, "cli-scope-fault")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, faultID); err != nil {
		t.Fatalf("seed LEAF_DANGLING: %v", err)
	}
	sfVerifyCloseDB(t, store)

	cleanOut, cleanCode := sfVerifyRunCLI(t, home, "session", "verify", cleanID, "--json")
	if cleanCode != 0 {
		t.Fatalf("session verify <clean> exit = %d, want 0\noutput:\n%s", cleanCode, cleanOut)
	}
	cleanRep, _ := sfVerifyParseReportJSON(t, cleanOut)
	if len(cleanRep.Findings) != 0 {
		t.Errorf("session verify <clean> findings = %+v, want none", cleanRep.Findings)
	}
	if cleanRep.Sessions != 1 {
		t.Errorf("session verify <clean> sessions = %d, want 1", cleanRep.Sessions)
	}

	faultOut, faultCode := sfVerifyRunCLI(t, home, "session", "verify", faultID, "--json")
	if faultCode != 1 {
		t.Fatalf("session verify <faulted> exit = %d, want 1\noutput:\n%s", faultCode, faultOut)
	}
	faultRep, _ := sfVerifyParseReportJSON(t, faultOut)
	if !sfVerifyHasCode(faultRep, "LEAF_DANGLING", faultID) {
		t.Errorf("session verify <faulted> missed LEAF_DANGLING: %+v", faultRep.Findings)
	}
	if faultRep.Sessions != 1 {
		t.Errorf("session verify <faulted> sessions = %d, want 1", faultRep.Sessions)
	}

	// Default when no id is given = --all: both sessions scanned, fault found.
	allOut, allCode := sfVerifyRunCLI(t, home, "session", "verify", "--json")
	if allCode != 1 {
		t.Fatalf("session verify (default --all) exit = %d, want 1\noutput:\n%s", allCode, allOut)
	}
	allRep, _ := sfVerifyParseReportJSON(t, allOut)
	if !sfVerifyHasCode(allRep, "LEAF_DANGLING", faultID) {
		t.Errorf("default --all missed LEAF_DANGLING: %+v", allRep.Findings)
	}
	if allRep.Sessions != 2 {
		t.Errorf("default --all sessions = %d, want 2", allRep.Sessions)
	}
}
