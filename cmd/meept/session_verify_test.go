package main

// Focused unit tests for the session verify CLI (session_verify.go, C-F2).
// They drive newSessionVerifyCmd() in-process against a scratch MEEPT_HOME
// store with the daemon dial seam disabled and the exit seam capturing codes.

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/transport"
)

func verifyCLIStore(t *testing.T, home string) *session.SQLiteStore {
	t.Helper()
	store, err := session.NewSQLiteStore(filepath.Join(home, "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return store
}

func verifyCLISeedMsg(t *testing.T, store *session.SQLiteStore, sessionID string, parentID any, content string) int64 {
	t.Helper()
	res, err := store.DB().Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, 'assistant', ?, '2026-12-28T10:00:00Z', ?, 'message', 'main')`,
		sessionID, content, parentID)
	if err != nil {
		t.Fatalf("seed message: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("seed message id: %v", err)
	}
	return id
}

func verifyCLISeedClean(t *testing.T, store *session.SQLiteStore, name string) (string, int64, int64) {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	m1 := verifyCLISeedMsg(t, store, sess.ID, nil, "hello")
	m2 := verifyCLISeedMsg(t, store, sess.ID, m1, "hi")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, m2, sess.ID); err != nil {
		t.Fatalf("set leaf: %v", err)
	}
	return sess.ID, m1, m2
}

// runVerifyCmd executes newSessionVerifyCmd() with the exit + daemon seams
// stubbed, returning output and the captured exit code.
func runVerifyCmd(t *testing.T, args ...string) (string, int) {
	t.Helper()
	origConnect := sessionVerifyConnectDaemon
	sessionVerifyConnectDaemon = func() (transport.Client, error) {
		return nil, errors.New("no daemon in test")
	}
	origExit := sessionVerifyExit
	exitCode := 0
	called := false
	sessionVerifyExit = func(code int) { exitCode = code; called = true }
	t.Cleanup(func() {
		sessionVerifyConnectDaemon = origConnect
		sessionVerifyExit = origExit
	})

	cmd := newSessionVerifyCmd()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("session verify %v: %v\noutput:\n%s", args, err, out.String())
	}
	if !called {
		exitCode = 0
	}
	return out.String(), exitCode
}

func decodeVerifyCLIJSON(t *testing.T, out string) (session.VerifyReport, map[string]int) {
	t.Helper()
	var payload struct {
		Findings []session.Finding `json:"findings"`
		Sessions int               `json:"sessions"`
		Messages int               `json:"messages"`
		Errors   int               `json:"errors"`
		Warnings int               `json:"warnings"`
		Repaired map[string]int    `json:"repaired"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("decode verify JSON: %v\noutput:\n%s", err, out)
	}
	return session.VerifyReport{
		Findings: payload.Findings,
		Sessions: payload.Sessions,
		Messages: payload.Messages,
		Errors:   payload.Errors,
		Warnings: payload.Warnings,
	}, payload.Repaired
}

func TestSessionVerifyCLIClean(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	store := verifyCLIStore(t, home)
	verifyCLISeedClean(t, store, "cli-clean")
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	out, code := runVerifyCmd(t, "--json")
	if code != 0 {
		t.Fatalf("clean verify exit = %d, want 0\n%s", code, out)
	}
	rep, _ := decodeVerifyCLIJSON(t, out)
	if len(rep.Findings) != 0 || rep.Errors != 0 || rep.Warnings != 0 {
		t.Errorf("clean report = %+v, want zero findings", rep)
	}
	if rep.Sessions != 1 || rep.Messages != 2 {
		t.Errorf("clean counts sessions=%d messages=%d, want 1/2", rep.Sessions, rep.Messages)
	}

	// Explicit --all is equivalent.
	outAll, codeAll := runVerifyCmd(t, "--all", "--json")
	if codeAll != 0 {
		t.Fatalf("clean --all exit = %d, want 0\n%s", codeAll, outAll)
	}
}

func TestSessionVerifyCLIFaultAndFix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	store := verifyCLIStore(t, home)
	sessID, _, _ := verifyCLISeedClean(t, store, "cli-fix")
	m3 := verifyCLISeedMsg(t, store, sessID, nil, "tip")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("seed dangling leaf: %v", err)
	}
	if _, err := store.DB().Exec(`UPDATE sessions SET schema_version = 0 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("seed schema version: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('ghost-cli-proj', 'k', 1, 0, '{}')`,
	); err != nil {
		t.Fatalf("seed orphan projection: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Read-only fault run: exit 1, JSON carries LEAF_DANGLING, human names code + session.
	out, code := runVerifyCmd(t, sessID, "--json")
	if code != 1 {
		t.Fatalf("fault verify exit = %d, want 1\n%s", code, out)
	}
	rep, _ := decodeVerifyCLIJSON(t, out)
	found := false
	for _, f := range rep.Findings {
		if f.Code == "LEAF_DANGLING" && f.SessionID == sessID && f.Severity == "error" {
			found = true
		}
	}
	if !found {
		t.Errorf("LEAF_DANGLING finding missing: %+v", rep.Findings)
	}
	human, humanCode := runVerifyCmd(t, sessID)
	if humanCode != 1 {
		t.Fatalf("fault verify (human) exit = %d, want 1\n%s", humanCode, human)
	}
	if !strings.Contains(human, "LEAF_DANGLING") || !strings.Contains(human, sessID) {
		t.Errorf("human output missing code/session:\n%s", human)
	}

	// --fix repairs the safe set and re-verifies clean.
	fixOut, fixCode := runVerifyCmd(t, "--all", "--fix", "--json")
	if fixCode != 0 {
		t.Fatalf("--fix exit = %d, want 0\n%s", fixCode, fixOut)
	}
	fixRep, repaired := decodeVerifyCLIJSON(t, fixOut)
	if fixRep.Errors != 0 {
		t.Errorf("post-fix errors = %d, want 0: %+v", fixRep.Errors, fixRep.Findings)
	}
	for _, want := range []string{"LEAF_DANGLING", "SCHEMA_VERSION_RANGE", "ORPHAN_PROJECTION"} {
		if repaired[want] < 1 {
			t.Errorf("repaired[%s] = %d, want >= 1 (%v)", want, repaired[want], repaired)
		}
	}

	// Rows actually repaired.
	store2 := verifyCLIStore(t, home)
	defer func() {
		if err := store2.Close(); err != nil {
			t.Errorf("close store2: %v", err)
		}
	}()
	var leaf, ver, orphan int64
	if err := store2.DB().QueryRow(`SELECT leaf_message_id FROM sessions WHERE id = ?`, sessID).Scan(&leaf); err != nil {
		t.Fatalf("read leaf: %v", err)
	}
	if leaf != m3 {
		t.Errorf("leaf = %d, want repaired tip %d", leaf, m3)
	}
	if err := store2.DB().QueryRow(`SELECT schema_version FROM sessions WHERE id = ?`, sessID).Scan(&ver); err != nil {
		t.Fatalf("read schema_version: %v", err)
	}
	if ver != session.SessionFormatVersion {
		t.Errorf("schema_version = %d, want %d", ver, session.SessionFormatVersion)
	}
	if err := store2.DB().QueryRow(`SELECT COUNT(*) FROM session_projection_cache WHERE session_id = 'ghost-cli-proj'`).Scan(&orphan); err != nil {
		t.Fatalf("read orphan projection: %v", err)
	}
	if orphan != 0 {
		t.Errorf("orphan projection rows = %d, want 0", orphan)
	}
}

func TestSessionVerifyCLIReportOnlyUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	store := verifyCLIStore(t, home)
	sessA, err := store.Create("cli-cycle")
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	a1 := verifyCLISeedMsg(t, store, sessA.ID, nil, "a1")
	a2 := verifyCLISeedMsg(t, store, sessA.ID, a1, "a2")
	if _, err := store.DB().Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, a2, a1); err != nil {
		t.Fatalf("close cycle: %v", err)
	}
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, a2, sessA.ID); err != nil {
		t.Fatalf("set leaf: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	out, code := runVerifyCmd(t, "--all", "--fix", "--json")
	if code != 1 {
		t.Fatalf("report-only --fix exit = %d, want 1\n%s", code, out)
	}
	rep, repaired := decodeVerifyCLIJSON(t, out)
	hasCycle := false
	for _, f := range rep.Findings {
		if f.Code == "TREE_CYCLE" {
			hasCycle = true
		}
	}
	if !hasCycle {
		t.Errorf("post-fix report missed TREE_CYCLE: %+v", rep.Findings)
	}
	if repaired["TREE_CYCLE"] != 0 {
		t.Errorf("TREE_CYCLE repaired = %d, want 0", repaired["TREE_CYCLE"])
	}
	store2 := verifyCLIStore(t, home)
	defer func() {
		if err := store2.Close(); err != nil {
			t.Errorf("close store2: %v", err)
		}
	}()
	var got int64
	if err := store2.DB().QueryRow(`SELECT parent_id FROM session_messages WHERE id = ?`, a1).Scan(&got); err != nil {
		t.Fatalf("read cycle parent: %v", err)
	}
	if got != a2 {
		t.Errorf("cycle a1.parent_id = %d, want unchanged %d", got, a2)
	}
}
