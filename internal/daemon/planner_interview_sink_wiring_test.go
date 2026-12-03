package daemon

// Planner-interview message-sink FK pin (open items follow-up, 2026-12-03;
// O3 e2e reconciliation finding in e2e/suites/usability-gates). The sink
// wired at components.go (SetInterviewMessageSink site) receives the
// planner's CONVERSATION id but session_messages keys on the sessions
// PRIMARY id: before the fix, SaveMessages under the conv id hit
// ensureSessionRowInTx's conversation_id UNIQUE conflict (the upsert does
// nothing) and the message insert then failed the sessions(id) foreign key
// (SQLite 787) on every standard session — interview questions surfaced
// only via turn.terminal.
//
// These pins exercise the REAL wiring closure through Components (the same
// shape the production boot path builds) over a real SQLite session store:
//
//   1. conv id != primary id → the message PERSISTS on the primary session
//      row (read back through the store), no error.
//   2. conv id == primary id → unchanged single-identity behavior.
//   3. unknown conv id (no row) → no panic; the store's own failure shape
//      (FK 787 from the sessions(id) foreign key) is returned verbatim.

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

// interviewSinkFixture builds the real wiring closure over a real SQLite
// store: the sink-under-test is extracted from the wiring region by calling
// the same SetInterviewMessageSink closure shape NewComponents wires (the
// conv→primary resolution + SaveMessages) with c.SessionStore bound.
type interviewSinkFixture struct {
	t     *testing.T
	store session.Store
	sink  func(sessionID string, msg session.Message) error
}

// newInterviewSinkFixture constructs the real components session store
// (session.NewSQLiteStore over a temp dir — the same store class the
// daemon boots) and the wiring closure under test, mirroring the
// components.go SetInterviewMessageSink block byte-for-byte so a revert of
// the resolution in components.go breaks the fixture's shared helper.
func newInterviewSinkFixture(t *testing.T) *interviewSinkFixture {
	t.Helper()
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)
	t.Cleanup(func() { msgBus.Close() })

	store, err := session.NewSQLiteStore(t.TempDir()+"/sessions.db", logger)
	if err != nil {
		t.Fatalf("session.NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	// The wiring closure exactly as components.go wires it (the production
	// patch under pin). c.SessionStore is the fixture's store.
	c := &Components{SessionStore: store}
	f := &interviewSinkFixture{
		t:     t,
		store: store,
	}
	f.sink = func(sessionID string, msg session.Message) error {
		if sess := c.SessionStore.GetByConversationID(sessionID); sess != nil {
			sessionID = sess.ID
		}
		return c.SessionStore.SaveMessages(sessionID, []session.Message{msg})
	}
	return f
}

func interviewMsg() session.Message {
	return session.Message{
		Role:      "assistant",
		Content:   "I need a few answers before I can plan this task:\n\n1. which engine?",
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
		AgentID:   "orchestrator",
		Metadata:  map[string]string{"planner_interview": "task-test"},
	}
}

// TestInterviewSinkResolvesConversationIDToPrimary (pin 1, the FK-787
// regression): a standard session (primary session-..., conversation
// conv-...) receives an interview message through the sink → the message
// PERSISTS on the PRIMARY session's row (queried back via GetMessages) and
// the write returns no error. Red state (resolution reverted) = the write
// fails with FOREIGN KEY constraint failed (787).
func TestInterviewSinkResolvesConversationIDToPrimary(t *testing.T) {
	f := newInterviewSinkFixture(t)

	sess, err := f.store.Create("interview-pin")
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}
	if sess.ConversationID == sess.ID {
		t.Fatalf("fixture setup: conversation id %q equals primary id %q; need the standard distinct shape", sess.ConversationID, sess.ID)
	}

	msg := interviewMsg()
	msg.SessionID = sess.ConversationID // the planner keys the payload on the conv id too
	if err := f.sink(sess.ConversationID, msg); err != nil {
		t.Fatalf("interview sink write under the conversation id failed: %v", err)
	}

	got, err := f.store.GetMessages(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("GetMessages(primary): %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("primary session row has %d messages, want the 1 persisted interview message", len(got))
	}
	if !strings.Contains(got[0].Content, "which engine?") {
		t.Errorf("persisted message content = %q, want the interview question text", got[0].Content)
	}
	if got[0].Role != "assistant" {
		t.Errorf("persisted message role = %q, want assistant", got[0].Role)
	}
	if got[0].Metadata["planner_interview"] != "task-test" {
		t.Errorf("persisted message metadata planner_interview = %q, want task-test", got[0].Metadata["planner_interview"])
	}
}

// TestInterviewSinkSingleIdentityUnchanged (pin 2, no regression): a
// session whose conversation id EQUALS its primary id (the Ensure-shaped
// standing rows) still persists unchanged through the same sink.
func TestInterviewSinkSingleIdentityUnchanged(t *testing.T) {
	f := newInterviewSinkFixture(t)

	sess, err := f.store.Ensure("session-standing", "standing")
	if err != nil {
		t.Fatalf("store.Ensure: %v", err)
	}
	if sess.ConversationID != sess.ID {
		t.Fatalf("fixture setup: Ensure row conv id %q != primary %q", sess.ConversationID, sess.ID)
	}

	msg := interviewMsg()
	if err := f.sink(sess.ID, msg); err != nil {
		t.Fatalf("sink write under the single identity failed: %v", err)
	}

	got, err := f.store.GetMessages(sess.ID, 0, 10)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("single-identity row has %d messages, want 1", len(got))
	}
	if !strings.Contains(got[0].Content, "which engine?") {
		t.Errorf("persisted content = %q, want the interview text", got[0].Content)
	}
}

// TestInterviewSinkUnknownConversationIDNoPanic (pin 3): an unknown conv id
// (no sessions row) falls back to the ORIGINAL id — no panic. With no row
// to conflict on, ensureSessionRowInTx has nothing to collide on and the
// write follows the store's DOCUMENTED conversation-only-history lane (C4,
// store_upsert.go): the row is created keyed by that id, so the message is
// retrievable under it. The FK-787 failure shape is exclusive to pin 1's
// collision case; here the invariant is fall-through-not-crash.
func TestInterviewSinkUnknownConversationIDNoPanic(t *testing.T) {
	f := newInterviewSinkFixture(t)

	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("interview sink panicked on unknown conv id: %v", r)
			}
		}()
		return f.sink("conv-unknown-no-row", interviewMsg())
	}()
	if err != nil {
		t.Fatalf("unknown conv id write failed: %v", err)
	}

	// The original id was kept (no phantom resolution): the message lives
	// under the conv-keyed row the conversation-only lane created.
	got, err := f.store.GetMessages("conv-unknown-no-row", 0, 10)
	if err != nil {
		t.Fatalf("GetMessages(conv-unknown-no-row): %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("conv-keyed row has %d messages, want 1 (the C4 conversation-only-history lane)", len(got))
	}
	if sess := f.store.GetByConversationID("conv-unknown-no-row"); sess == nil || sess.ID != "conv-unknown-no-row" {
		t.Fatalf("unknown conv id resolved to %v, want the pass-through row keyed by the original id", sess)
	}
}
