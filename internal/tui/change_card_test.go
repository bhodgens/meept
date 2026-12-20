package tui

// TUI shell gate — plans/20261219-gui-rail-shell/05-tui/00T-tui-gate.md (4).
//
// Pins TUI-C3 / GUI-C4: the change card renders in contract order (kind tag
// and age, question, `why:` line, recommendation when present, option rows
// A and B), resolving option A calls the resolve seam exactly once, and a
// zero-count changes body renders `nothing pending.` instead of an empty box.
//
// GREEN since leaf 05-03: change_card.go implements ChangeCard, ChangeOption
// and renderChangeCards, and the panel changes tab (changes.go) builds the
// cards from `changes.list`. The build tag this gate shipped behind is
// lifted — this is the tree's last gate.
//
// Gate assumptions recorded in the leaf report:
//   * `ChangeCard` mirrors GUI-C4's ChangeCardModel field-for-field
//     (id, question, why, options[{key,label}], recommendationKey,
//     recommendationRationale, ageSecs) so one JSON can feed both clients;
//     the kind tag is the surface constant `file change`.
//   * `OnResolve` is GUI-C4's `onResolve` widget callback; `Resolve` is the
//     option-row activation seam that fires it exactly once.
//   * `renderChangeCards(cards, width)` is the panel changes body, which owns
//     the zero-count empty state (leaf 05-03 task 5).

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/types"
)

// gateChangeCard is the two-option card from GUI-C4 / the leaf mock.
func gateChangeCard() ChangeCard {
	return ChangeCard{
		ID:       "chg:session-1:3f9a",
		Question: "approve 2 changes in ui/flutter_ui/lib/theme/?",
		Why:      "2 files · +41/-0 · oldest 4m",
		Options: []ChangeOption{
			{Key: "A", Label: "approve all"},
			{Key: "B", Label: "review one by one"},
		},
		RecommendationKey:       "A",
		RecommendationRationale: "two edits in one directory",
		AgeSecs:                 240,
	}
}

func TestTUIChangeCard(t *testing.T) {
	card := gateChangeCard()

	// Wide enough that the question stays on one line: anatomy order, not
	// wrapping, is what this sub-assert covers.
	out := card.Render(120)

	wants := []struct {
		what string
		text string
	}{
		{"kind tag", "file change"},
		{"age", "4m"},
		{"question", card.Question},
		{"why line", "why:"},
		{"why facts", card.Why},
		{"recommendation rationale", card.RecommendationRationale},
		{"option A label", "approve all"},
		{"option B label", "review one by one"},
	}
	for _, w := range wants {
		if !strings.Contains(out, w.text) {
			t.Errorf("card missing %s %q (GUI-C4 anatomy): %q", w.what, w.text, out)
		}
	}

	// Contract render order: tag < question < why < recommendation < options.
	order := []string{"file change", card.Question, "why:", card.RecommendationRationale, "approve all", "review one by one"}
	prev := -1
	for _, token := range order {
		idx := strings.Index(out, token)
		if idx < 0 {
			continue // already reported above
		}
		if idx <= prev {
			t.Errorf("card render order wrong: %q at %d after %d; want tag, question, why, recommendation, options (GUI-C4)", token, idx, prev)
		}
		prev = idx
	}

	// Option rows carry their key chip beside the label.
	for _, opt := range card.Options {
		found := false
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, opt.Label) && strings.Contains(line, opt.Key) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no option row carries key %q beside label %q: %q", opt.Key, opt.Label, out)
		}
	}
}

// TestTUIChangeCardWraps pins "wraps, never truncates the question" at the
// narrowest TUI width (GUI-C4 / TUI-C3).
func TestTUIChangeCardWraps(t *testing.T) {
	card := gateChangeCard()
	out := card.Render(34)

	for _, line := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(line); w > 34 {
			t.Errorf("card line = %d cells at width 34: %q", w, line)
		}
	}
	// The tail of the question survives the wrap.
	if !strings.Contains(out, "theme/?") {
		t.Errorf("question truncated instead of wrapped at width 34: %q", out)
	}
}

// TestTUIChangeCardResolve pins that activating option A fires the resolve
// seam exactly once, and that rendering alone never resolves anything.
func TestTUIChangeCardResolve(t *testing.T) {
	var resolved []string
	card := gateChangeCard()
	card.OnResolve = func(optionKey string) {
		resolved = append(resolved, optionKey)
	}

	_ = card.Render(120)
	if len(resolved) != 0 {
		t.Fatalf("Render fired the resolve seam %d times; rendering must be side-effect free", len(resolved))
	}

	card.Resolve("A")
	if len(resolved) != 1 {
		t.Fatalf("Resolve(A) fired the seam %d times, want exactly 1", len(resolved))
	}
	if resolved[0] != "A" {
		t.Errorf("resolved option = %q, want \"A\"", resolved[0])
	}
}

// TestTUIChangeCardEmpty pins leaf 05-03's zero-count empty state.
func TestTUIChangeCardEmpty(t *testing.T) {
	out := renderChangeCards(nil, 34)

	if !strings.Contains(out, "nothing pending.") {
		t.Errorf("zero changes = %q, want the literal empty state %q", out, "nothing pending.")
	}
	if strings.Contains(out, "why:") {
		t.Errorf("zero changes rendered a card body: %q", out)
	}

	// One card, one body — and still no box around nothing.
	one := renderChangeCards([]ChangeCard{gateChangeCard()}, 34)
	if !strings.Contains(one, "approve all") {
		t.Errorf("single-card body lost the card: %q", one)
	}
}

// ---------------------------------------------------------------------------
// Panel wiring (leaf 05-03): ctrl+d, the changes body, and the resolve path.
// ---------------------------------------------------------------------------

// TestTUIChangeCardResolvesOnce pins the latch behind "fires exactly once": a
// double activation (enter twice, or a replayed key) can never accept the
// same change twice.
func TestTUIChangeCardResolvesOnce(t *testing.T) {
	card := gateChangeCard()
	fires := 0
	card.OnResolve = func(string) { fires++ }

	card.Resolve("A")
	card.Resolve("A")

	if fires != 1 {
		t.Errorf("double Resolve fired the seam %d times, want 1", fires)
	}
	if !card.Resolved() {
		t.Error("card did not record that it resolved")
	}
}

// fakeChangesAPI is the panel's PendingChangeAPI with in-memory state: a
// resolve removes the change the way the daemon would, so a refresh after the
// action shows what the operator would actually see.
type fakeChangesAPI struct {
	changes   []PendingChange
	listErr   error
	acceptErr error
	accepted  []string
	rejected  []string
}

func (f *fakeChangesAPI) ListPendingChanges(string) ([]PendingChange, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.changes, nil
}

func (f *fakeChangesAPI) AcceptPendingChange(id string) error {
	if f.acceptErr != nil {
		return f.acceptErr
	}
	f.accepted = append(f.accepted, id)
	f.changes = dropPendingChange(f.changes, id)
	return nil
}

func (f *fakeChangesAPI) RejectPendingChange(id string) error {
	f.rejected = append(f.rejected, id)
	f.changes = dropPendingChange(f.changes, id)
	return nil
}

// dropPendingChange removes one change by id, returning a fresh slice.
func dropPendingChange(changes []PendingChange, id string) []PendingChange {
	kept := make([]PendingChange, 0, len(changes))
	for _, change := range changes {
		if change.ID != id {
			kept = append(kept, change)
		}
	}
	return kept
}

// pendingChangeAt builds one staged change in a file two minutes old.
func pendingChangeAt(id, file string) PendingChange {
	return PendingChange{
		ID:        id,
		FilePath:  file,
		Diff:      "@@ -1 +1 @@\n-old line\n+new line\n+another line",
		CreatedAt: time.Now().Add(-2 * time.Minute).Format(time.RFC3339),
	}
}

// twoChangesInOneDir is the panel's default world: two files, one directory.
func twoChangesInOneDir() []PendingChange {
	return []PendingChange{
		pendingChangeAt("chg-1", "internal/tui/panel.go"),
		pendingChangeAt("chg-2", "internal/tui/status.go"),
	}
}

// runTUIMsg executes one command and returns its message.
func runTUIMsg(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("nil command")
	}
	return cmd()
}

// newChangesApp is a finished app wide enough for the context panel, with one
// session and an in-memory changes API.
func newChangesApp(t *testing.T, api *fakeChangesAPI) *App {
	t.Helper()
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	app.currentSession = &types.Session{ID: "sess-1", Name: "s1"}
	app.changesAPI = api
	return app
}

// TestChangeCardPanelShortcut pins ctrl+d: it unhides the panel, opens the
// changes tab, takes body focus, and the fetch it triggers feeds both the
// card body and the status chip count.
func TestChangeCardPanelShortcut(t *testing.T) {
	app := newChangesApp(t, &fakeChangesAPI{changes: twoChangesInOneDir()})
	app.panel.Hidden = true

	app.Update(keyPress('d', tea.ModCtrl))

	if app.panel.Hidden {
		t.Fatal("ctrl+d left the panel hidden")
	}
	if app.panel.Tab != panelTabChanges {
		t.Errorf("ctrl+d opened tab %d, want the changes tab", app.panel.Tab)
	}
	if !app.panel.Focused {
		t.Error("ctrl+d opened the changes tab without body focus")
	}

	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	if got := app.pendingChangesCount; got != 2 {
		t.Fatalf("chip count after fetch = %d, want 2", got)
	}

	body := strings.Join(app.panelChangesLines(app.panelViewWidth()), "\n")
	for _, want := range []string{
		"file change",
		"approve 2 changes in",
		"internal/tui/?",
		"why:",
		"approve all",
		"review one by one",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel body missing %q:\n%s", want, body)
		}
	}
	// The card never overflows the column it lives in.
	for _, line := range strings.Split(body, "\n") {
		if w := ansi.StringWidth(line); w > app.panelViewWidth() {
			t.Errorf("card line = %d cells in a %d-cell panel: %q", w, app.panelViewWidth(), line)
		}
	}
}

// TestChangeCardPanelEmptyState pins the zero case at the panel seam: the
// body is the literal empty state, never an empty box.
func TestChangeCardPanelEmptyState(t *testing.T) {
	app := newChangesApp(t, &fakeChangesAPI{})

	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	body := strings.Join(app.panelChangesLines(app.panelViewWidth()), "\n")

	if !strings.Contains(body, "nothing pending.") {
		t.Errorf("empty changes body = %q, want the literal empty state", body)
	}
	if strings.Contains(body, "file change") {
		t.Errorf("empty changes body drew a card: %q", body)
	}
}

// TestChangeCardPanelResolve pins the resolve path: enter without an armed
// option does nothing (a destructive accept costs a second keystroke), A
// accepts every change the card owns, and the follow-up refresh drops both
// the card and the chip count.
func TestChangeCardPanelResolve(t *testing.T) {
	api := &fakeChangesAPI{changes: twoChangesInOneDir()}
	app := newChangesApp(t, api)

	app.Update(keyPress('d', tea.ModCtrl))
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))

	if cmd := app.activateChangeOption(app.changeCards()); cmd == nil {
		// An unarmed enter still schedules the status-line nudge; what
		// matters is that it resolves nothing.
		t.Log("unarmed enter scheduled no command")
	}
	if len(api.accepted) != 0 {
		t.Fatalf("unarmed enter accepted %v", api.accepted)
	}
	if app.panel.Armed != "" {
		t.Fatalf("unarmed enter armed %q", app.panel.Armed)
	}

	// Arm A (approve all) — the first, non-destructive half of the action.
	app.Update(keyPress('a', 0))
	if app.panel.Armed != "A" {
		t.Fatalf("armed option = %q, want A", app.panel.Armed)
	}

	cmd := app.activateChangeOption(app.changeCards())
	if cmd == nil {
		t.Fatal("armed A produced no resolve command")
	}
	msg := runTUIMsg(t, cmd)
	if _, ok := msg.(PendingChangeActionResultMsg); !ok {
		t.Fatalf("resolve produced %T, want PendingChangeActionResultMsg", msg)
	}
	app.Update(msg)

	if len(api.accepted) != 2 {
		t.Fatalf("accept-all resolved %v, want both ids", api.accepted)
	}

	// The refresh the app issued after the action is what the operator sees.
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	if got := app.pendingChangesCount; got != 0 {
		t.Errorf("chip count after accept-all = %d, want 0", got)
	}
	body := strings.Join(app.panelChangesLines(app.panelViewWidth()), "\n")
	if !strings.Contains(body, "nothing pending.") {
		t.Errorf("card survived the resolve: %q", body)
	}
	for _, chip := range app.statusChips() {
		if strings.Contains(ansi.Strip(chip), "pending changes") {
			t.Errorf("status chip still counts pending changes after resolve: %q", chip)
		}
	}
}

// TestChangeCardPanelPerFile pins option B: it opens the per-file list and
// resolves exactly the highlighted file, never the whole card.
func TestChangeCardPanelPerFile(t *testing.T) {
	api := &fakeChangesAPI{changes: twoChangesInOneDir()}
	app := newChangesApp(t, api)

	app.Update(keyPress('d', tea.ModCtrl))
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))

	app.Update(keyPress('b', 0))
	if cmd := app.activateChangeOption(app.changeCards()); cmd != nil {
		t.Error("option B ran a resolve instead of opening the per-file list")
	}
	if !app.panel.PerFile {
		t.Fatal("option B did not open the per-file list")
	}

	body := strings.Join(app.panelChangesLines(app.panelViewWidth()), "\n")
	for _, want := range []string{"review one by one", "panel.go", "status.go"} {
		if !strings.Contains(body, want) {
			t.Errorf("per-file body missing %q:\n%s", want, body)
		}
	}

	app.Update(keyPress('j', 0))
	msg := runTUIMsg(t, app.resolveSelectedChange("accept"))
	if _, ok := msg.(PendingChangeActionResultMsg); !ok {
		t.Fatalf("per-file accept produced %T", msg)
	}
	if len(api.accepted) != 1 || api.accepted[0] != "chg-2" {
		t.Errorf("per-file accept resolved %v, want [chg-2]", api.accepted)
	}

	// esc collapses back to the cards.
	app.Update(keyPress(0x1b, 0))
	if app.panel.PerFile {
		t.Error("esc did not leave the per-file list")
	}
}

// TestChangeCardPanelReject pins the per-file reject path (the modal's `r`
// test moved here): it drops exactly the highlighted change and never
// accepts one.
func TestChangeCardPanelReject(t *testing.T) {
	api := &fakeChangesAPI{changes: twoChangesInOneDir()}
	app := newChangesApp(t, api)

	app.Update(keyPress('d', tea.ModCtrl))
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	app.Update(keyPress('b', 0))
	if cmd := app.activateChangeOption(app.changeCards()); cmd != nil {
		t.Fatal("option B ran a resolve")
	}

	msg := runTUIMsg(t, app.resolveSelectedChange("reject"))
	if _, ok := msg.(PendingChangeActionResultMsg); !ok {
		t.Fatalf("per-file reject produced %T", msg)
	}
	if len(api.rejected) != 1 || api.rejected[0] != "chg-1" {
		t.Errorf("reject resolved %v, want [chg-1]", api.rejected)
	}
	if len(api.accepted) != 0 {
		t.Errorf("reject accepted %v", api.accepted)
	}
}

// TestChangeCardPanelAcceptError pins failure surfacing: a refused accept
// (file drifted since staging) reports through the status line and leaves the
// card in place, because the list is only re-fetched on the success path.
func TestChangeCardPanelAcceptError(t *testing.T) {
	api := &fakeChangesAPI{changes: twoChangesInOneDir(), acceptErr: errors.New("file changed since staging")}
	app := newChangesApp(t, api)

	app.Update(keyPress('d', tea.ModCtrl))
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	app.Update(keyPress('a', 0))

	msg := runTUIMsg(t, app.activateChangeOption(app.changeCards()))
	result, ok := msg.(PendingChangeActionResultMsg)
	if !ok {
		t.Fatalf("resolve produced %T", msg)
	}
	if result.Err == nil {
		t.Fatal("accept error was swallowed")
	}
	app.Update(result)

	if !strings.Contains(app.statusMessage, "accept failed") {
		t.Errorf("status message = %q, want the accept failure", app.statusMessage)
	}
	if got := len(app.changeCards()); got != 1 {
		t.Errorf("cards after a failed accept = %d, want the card still shown", got)
	}
}
