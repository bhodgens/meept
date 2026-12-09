package daemon

// Pin for the employee standing-session origin stamp (session-origin-views):
// ensureEmployeeChatSession mints the emp-sess-* row stamped
// OriginEmployee, and the store's origin filter (ListFiltered with
// origin=["employee"], the TUI/GUI employee filter mode's allow-list)
// returns it. Red-proof: neutralize the store.SetOrigin(sessionID,
// session.OriginEmployee) call in employee_chat_session.go — every test
// here must FAIL; restore, green.

import (
	"testing"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/session"
)

func TestEnsureEmployeeChatSession_StampsEmployeeOrigin(t *testing.T) {
	store := session.NewMemoryStore(nil)

	if err := ensureEmployeeChatSession(store, "secretary"); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	sess := store.Get(employee.EmployeeChatSessionID("secretary"))
	if sess == nil {
		t.Fatalf("ensure minted no row for %q", employee.EmployeeChatSessionID("secretary"))
	}
	if sess.Origin != session.OriginEmployee {
		t.Errorf("minted row Origin = %q, want %q", sess.Origin, session.OriginEmployee)
	}
}

func TestEnsureEmployeeChatSession_OriginListFiltered(t *testing.T) {
	store := session.NewMemoryStore(nil)

	if err := ensureEmployeeChatSession(store, "secretary"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	// MemoryStore.ListFiltered keeps only sessions carrying at least one
	// assistant message; the employee exchange rides persistEmployeeExchange.
	convID := employee.EmployeeChatSessionID("secretary")
	if err := store.SaveMessages(convID, []session.Message{{
		SessionID: convID, Role: "assistant", Content: "on it",
	}}); err != nil {
		t.Fatalf("seed assistant message: %v", err)
	}

	rows, err := store.ListFiltered([]string{session.OriginEmployee})
	if err != nil {
		t.Fatalf("ListFiltered: %v", err)
	}
	for _, r := range rows {
		if r.ID == convID {
			return
		}
	}
	t.Errorf("ListFiltered(employee) = %d rows, standing session %q missing", len(rows), convID)
}

func TestEnsureEmployeeChatSession_OriginMintBranchOnly(t *testing.T) {
	store := session.NewMemoryStore(nil)

	convID := employee.EmployeeChatSessionID("secretary")
	if _, err := store.Ensure(convID, "pre-existing"); err != nil {
		t.Fatalf("pre-create: %v", err)
	}
	if err := store.SetOrigin(convID, session.OriginCLI); err != nil {
		t.Fatalf("stamp pre-existing: %v", err)
	}

	if err := ensureEmployeeChatSession(store, "secretary"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if sess := store.Get(convID); sess == nil || sess.Origin != session.OriginCLI {
		got := "nil"
		if sess != nil {
			got = sess.Origin
		}
		t.Errorf("existing row Origin = %q, want %q (mint stamp must not overwrite)", got, session.OriginCLI)
	}
}
