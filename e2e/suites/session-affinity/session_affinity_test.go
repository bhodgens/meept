//go:build e2e

// Proof 1 (master.md Integration Test Plan): two sessions against one
// stub OpenAI-compatible endpoint that records the session_id header.
// Interactive turns carry the turn's ACCOUNTING session id — the loop's
// WithTaskScope value, which is the session's conversation id (conv-*;
// internal/agent/loop.go RunOnceWithParts). Background auxiliary calls
// (memory distill/extraction) carry the owning session's canonical
// primary id (session-*; session-fidelity C-D1 withMemoryCallScope).
// The suite resolves each session's conv id and primary session id from
// sessions.db and asserts: every scoped request carries one of those two
// sessions' identity forms (never a third session's value), and both
// sessions actually reached the endpoint. Unscoped secondary calls
// (empty header) are covered by TestEmptyScopeCarriesNoHeader.
package sessionaffinity

import (
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// conversationIDForSession reads sessions.sessions.conversation_id.
func conversationIDForSession(t *testing.T, dbPath, sessionID string) string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&mode=ro")
	if err != nil {
		t.Fatalf("open sessions.db: %v", err)
	}
	defer db.Close()
	var convID string
	if err := db.QueryRow(`SELECT conversation_id FROM sessions WHERE id = ?`, sessionID).Scan(&convID); err != nil {
		t.Fatalf("conversation_id for %s: %v", sessionID, err)
	}
	if convID == "" {
		t.Fatalf("session %s has an empty conversation_id", sessionID)
	}
	return convID
}

func TestAffinityHeadersCarrySessionID(t *testing.T) {
	stub, _ := newHeaderStub(t)
	s := newSandbox(t, stub, nil, []string{"fake/fake-model"})

	sessA := s.createSession("affinity-a", s.ProjectDir)
	sessB := s.createSession("affinity-b", s.ProjectDir)
	convA := conversationIDForSession(t, s.StateDir+"/sessions.db", sessA)
	convB := conversationIDForSession(t, s.StateDir+"/sessions.db", sessB)

	// One plain chat turn per session (DIRECT chat lane; the stub answers
	// both streaming and plain JSON with real content).
	if reply := s.chatTurn(sessA, "hello there", 120*time.Second); reply == "" {
		t.Fatal("session A chat turn returned empty reply")
	}
	if reply := s.chatTurn(sessB, "good day", 120*time.Second); reply == "" {
		t.Fatal("session B chat turn returned empty reply")
	}

	got := stub.snapshot()
	if len(got) == 0 {
		t.Fatal("stub recorded no requests; the daemon never reached the endpoint")
	}
	countA, countB := 0, 0
	for i, v := range got {
		switch v {
		case convA, sessA:
			countA++
		case convB, sessB:
			countB++
		case "":
			// Unscoped internal call (e.g. an intent-analyzer probe
			// fired before the loop armed its scope). Allowed; the
			// empty-scope rule has its own test.
		default:
			t.Fatalf("request %d carried session header %q; want one of %q, %q, %q, %q, or \"\" (unscoped)",
				i, v, convA, sessA, convB, sessB)
		}
	}
	if countA == 0 || countB == 0 {
		t.Fatalf("both sessions must reach the endpoint (A=%d, B=%d of %d)",
			countA, countB, len(got))
	}
	t.Logf("affinity: %d requests (A=%d, B=%d), every header matched an owning session id (conv-* or session-*)",
		len(got), countA, countB)
}

// TestEmptyScopeCarriesNoHeader pins the empty-scope rule: the header
// value is either "" (an unscoped internal call — no WithTaskScope) or
// one of the owning session's identity forms: the turn's conv id
// (internal/agent/loop.go RunOnceWithParts) or the canonical primary
// session id stamped by background memory calls (session-fidelity
// C-D1 withMemoryCallScope). Any other value is a cross-session leak.
func TestEmptyScopeCarriesNoHeader(t *testing.T) {
	stub, _ := newHeaderStub(t)
	s := newSandbox(t, stub, nil, []string{"fake/fake-model"})

	sess := s.createSession("affinity-scope", s.ProjectDir)
	conv := conversationIDForSession(t, s.StateDir+"/sessions.db", sess)
	_ = s.chatTurn(sess, "scoped hello", 120*time.Second)

	got := stub.snapshot()
	if len(got) == 0 {
		t.Fatal("stub recorded no requests")
	}
	for i, v := range got {
		if v != "" && v != conv && v != sess {
			t.Fatalf("request %d carried session header %q, want \"\", %q, or %q",
				i, v, conv, sess)
		}
	}
	scoped := countBySession(got, conv) + countBySession(got, sess)
	if scoped == 0 {
		t.Fatal("no request carried the session scope; the scope threading regressed")
	}
	t.Logf("scope split: %d/%d requests carried %q or %q; the rest were unscoped",
		scoped, len(got), conv, sess)
}
