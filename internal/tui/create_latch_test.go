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

// TestCreateLatchReleasesOnSwitch: the success shape (SessionSwitchMsg) also
// releases the latch.
func TestCreateLatchReleasesOnSwitch(t *testing.T) {
	app := &App{createInFlight: true}
	app.Update(SessionSwitchMsg{Session: nil})
	if app.createInFlight {
		t.Error("SessionSwitchMsg did not release createInFlight")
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
