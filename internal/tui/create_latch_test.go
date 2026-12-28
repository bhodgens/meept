package tui

import (
	"testing"

	"github.com/bhodgens/meept/internal/tui/models"
)

// Create-in-flight latch (2026-12-25 tui-gui parity review, fix 5): the TUI
// session-create path gets the same double-press latch the GUI gained in
// sessions_list.dart (`_creating`). While a create is outstanding, further
// triggers no-op with 'creating...' status feedback instead of firing a
// second CreateSession RPC; the latch is released when the create result
// (SessionLoadedMsg or SessionSwitchMsg) lands.

// TestCreateLatchDoublePressNoOps: with a create in flight, a second
// createSession call returns nil and surfaces the 'creating...' status line;
// the latch releases on the result.
func TestCreateLatchDoublePressNoOps(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	settleAsync()
	app := hp.app

	// First call: arms the latch and returns the create cmd. The cmd is
	// intentionally not executed — the RPC shape is exercised elsewhere;
	// this test is about the latch state machine.
	cmd := app.createSession(app.clientConfig.Session.DefaultName)
	if cmd == nil {
		t.Fatal("first createSession produced no command")
	}
	if !app.createInFlight {
		t.Fatal("first createSession did not set createInFlight")
	}

	// Second call while the first create is in flight: no-op with feedback.
	if cmd2 := app.createSession(app.clientConfig.Session.DefaultName); cmd2 != nil {
		t.Fatalf("second createSession while in flight produced another command — latch failed")
	}
	if got := app.statusMessage; got != "creating..." {
		t.Errorf("status message = %q, want \"creating...\" (double-press feedback)", got)
	}

	// Release: the failed-create shape (SessionLoadedMsg{Session:nil}) still
	// releases the latch, so the path recovers after an error.
	app.Update(SessionLoadedMsg{Session: nil})
	if app.createInFlight {
		t.Error("createInFlight still set after the create result landed")
	}

	// After release, createSession works again.
	if cmd3 := app.createSession(app.clientConfig.Session.DefaultName); cmd3 == nil {
		t.Error("createSession after the latch released produced no command")
	}
}

// TestCreateLatchReleaseIsScopedToTheCreate: only the create's OWN switch
// releases the latch (bughunt 2026-12-27 scope F, F-10). A picker / search
// switch landing during an in-flight create used to release it too, which
// re-opened the double-create window the latch exists to close.
func TestCreateLatchReleasesOnSwitch(t *testing.T) {
	// An unrelated switch (no FromCreate) must NOT release the latch.
	app := &App{createInFlight: true}
	app.Update(SessionSwitchMsg{Session: nil})
	if !app.createInFlight {
		t.Error("an unrelated SessionSwitchMsg released createInFlight: the double-create window re-opens")
	}

	// The create's own switch (FromCreate) releases it.
	app.Update(SessionSwitchMsg{Session: nil, FromCreate: true})
	if app.createInFlight {
		t.Error("the create's own SessionSwitchMsg (FromCreate) did not release createInFlight")
	}
}

// TestCreateLatchReleasedByTheCreateCommand pins the wiring between the
// create command and the FromCreate gate (bughunt 2026-12-27 scope F, F-10):
// the success shape of createSession must carry FromCreate, or gating the
// release would leave the latch stuck forever and block every later create.
func TestCreateLatchReleasedByTheCreateCommand(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	settleAsync()
	app := hp.app
	hp.stub.setResult("session.create", map[string]any{"id": "sess-created", "name": "created one"})

	cmd := app.createSession("created one")
	if cmd == nil {
		t.Fatal("createSession produced no command")
	}
	if !app.createInFlight {
		t.Fatal("createSession did not set createInFlight")
	}
	msg := cmd()
	sw, ok := msg.(SessionSwitchMsg)
	if !ok {
		t.Fatalf("create command returned %T, want SessionSwitchMsg", msg)
	}
	if !sw.FromCreate {
		t.Fatal("the create's own SessionSwitchMsg carries FromCreate=false: App.Update will never release the latch")
	}
	app.Update(msg)
	if app.createInFlight {
		t.Fatal("createInFlight still set after the create's own switch landed")
	}
}

// TestCreateLatchBlocksCreateModal: while a create is in flight, the
// sessions view's 'n' (OpenCreateSessionModalMsg) does not open a second
// create modal on top of the in-flight RPC.
func TestCreateLatchBlocksCreateModal(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	settleAsync()
	app := hp.app

	app.createInFlight = true
	app.Update(models.OpenCreateSessionModalMsg{})
	if app.activeModal != ModalNone {
		t.Errorf("create modal opened while a create is in flight (activeModal=%v)", app.activeModal)
	}

	app.createInFlight = false
	app.Update(models.OpenCreateSessionModalMsg{})
	if app.activeModal != ModalSessionRename {
		t.Errorf("create modal did not open when no create is in flight (activeModal=%v)", app.activeModal)
	}
}
