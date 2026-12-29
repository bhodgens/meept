package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// Phase 1 golden batch (leaf 01): chat empty, chat loaded (one assistant
// msg), sessions view, tasks view, palette open, status bar. Phase 3
// extends this file with queue/memory/plans/search + the goldens-only
// surfaces (sidebar, vim, viz, prompts).
//
// All captures run at 80x24 unless the test name says otherwise. See
// golden_test.go for the determinism rules and strip list.
//
// Concurrency rule: the program event-loop goroutine owns ALL model
// mutation. Tests drive it exclusively through hp.send (key presses and
// domain messages) — App.Update routes domain messages to the current
// view's sub-model, so seeding data is a Send, never a direct Update
// call. hp.settle after each sequence is the event-loop barrier.

const goldenWidth, goldenHeight = 80, 24

// switchView opens the palette (ctrl+x) and presses the given palette
// action key, exercising the real key flow (handleModalKey).
func switchView(t *testing.T, hp *headlessProgram, key string) {
	t.Helper()
	hp.send(keyPress('x', tea.ModCtrl))
	hp.send(keyPress(rune(key[0]), 0))
}

// retryWithFreshApp runs attempt up to 2 times, each with a freshly built
// app, and returns on the first attempt whose finished view contains
// wantIn.
//
// The retry is bounded at TWO and REPORTS the attempt number on failure
// (the discarded attempt is logged). The earlier 4-attempt loop silently
// swallowed real mismatches: an attempt whose render never reached the
// expected state was thrown away whole, so a genuine render regression could
// pass whenever it was flaky, and the golden never recorded which attempt
// it came from (bughunt M9). Two attempts absorb the one real source of
// nondeterminism — goroutine scheduling of async cmd results relative to the
// scripted sends, which costs at most one rerun — and no more.
func retryWithFreshApp(t *testing.T, wantIn string, attempt func(t *testing.T) *App) *App {
	t.Helper()
	var last *App
	var discarded []string
	for i := range 2 {
		app := attempt(t)
		last = app
		if strings.Contains(app.View().Content, wantIn) {
			if i > 0 {
				t.Logf("golden for %q needed %d attempts (async cmd landed late)", wantIn, i+1)
			}
			return app
		}
		// Keep the discarded attempt's render: if attempt 2 passes, a real
		// render regression can hide behind one flaky attempt, so the
		// discarded content must stay inspectable, not just counted
		// (bughunt LOW: the earlier loop discarded it whole).
		discarded = append(discarded, app.View().Content)
		t.Logf("attempt %d/%d never reached %q; discarding and retrying", i+1, 2, wantIn)
	}
	t.Fatalf("view never reached expected state %q after 2 attempts; last:\n%s\n\n=== discarded attempt 1 ===\n%s",
		wantIn, last.View().Content, discarded[0])
	return last
}

func TestGoldenChatEmpty(t *testing.T) {
	app := retryWithFreshApp(t, "welcome to meept", func(t *testing.T) *App {
		hp := newHeadlessApp(t, goldenWidth, goldenHeight)
		settleAsync()
		// chat.Init adds the welcome bubble only when the transcript
		// is empty; the startup loadSession's SetSession clears it, so
		// fire the view init again (the real Ctrl+X-c path) after the
		// load settled.
		hp.send(keyPress('x', tea.ModCtrl))
		hp.send(keyPress('c', 0))
		settleAsync()
		return hp.finish(goldenWidth, goldenHeight)
	})
	assertGolden(t, "chat_empty", captureView(t, app))
}

func TestGoldenChatLoadedOneAssistant(t *testing.T) {
	// Task result bubble: addMessage stamps time.Now(); the golden
	// post-processor replaces the HH:MM header with a fixed token.
	app := retryWithFreshApp(t, "task completed", func(t *testing.T) *App {
		hp := newHeadlessApp(t, goldenWidth, goldenHeight)
		// Give the startup loadSession's SetSession (async cmd) time to
		// land BEFORE the bubble: it resets the transcript, and a bubble
		// sent before it is wiped. settleAsync's 100ms is normally ample;
		// attempts that still lose the race are discarded by the retry.
		settleAsync()
		// chat.Init's welcome bubble races the load's SetSession
		// nondeterministically (both are async cmds); clear the
		// transcript through the real command path so the golden shows
		// exactly the task bubble.
		hp.send(CommandResultMsg{Result: &CommandResult{ClearConversation: true}})
		hp.settle(goldenWidth, goldenHeight)
		hp.send(models.ChatTaskResultMsg{
			State:         "completed",
			TaskID:        "golden-task",
			ResultSummary: "wrote hello.txt with the word hello",
		})
		hp.settle(goldenWidth, goldenHeight)
		settleAsync()
		return hp.finish(goldenWidth, goldenHeight)
	})
	assertGolden(t, "chat_loaded", captureView(t, app))
}

// Golden rationale (2026-12-28, fix-leaf-B): the sessions view now
// auto-fetches session.lineage when a selection opens (session-fidelity
// C-E4) instead of only on key `t`, so the detail pane carries the
// `children: 0` summary row. The stub answers the fetch with an empty
// lineage; the golden was regenerated from the real render.
func TestGoldenSessionsView(t *testing.T) {
	app := retryWithFreshApp(t, "alpha session", func(t *testing.T) *App {
		hp := newHeadlessAppSessions(t, goldenWidth, goldenHeight)
		switchView(t, hp, "s")
		settleAsync()
		return hp.finish(goldenWidth, goldenHeight)
	})
	assertGolden(t, "sessions_view", captureView(t, app))
}

// newHeadlessAppSessions is the sessions-golden world: the stub RPC server
// serves two sessions whose timestamps are FROZEN (not derived from
// time.Now()), so the rendered "mmm dd HH:MM" cells are stable forever and
// the month/day never needs normalizing to pass.
//
// The freeze is what makes the month a real assertion: with a
// time.Now()-derived stamp the fixture would roll over at a month boundary
// and the old month+day normalizer (`\b(Jan|…|Dec) \d{1,2}\b`) hid the diff,
// making a wrong-month render indistinguishable from a right one (bughunt
// M8). monthDayRe still normalizes the month NAME for any future
// wall-clock fixture, but no shipped fixture depends on it.
//
// 2023-03-14 09:26 UTC is deliberately far in the past so
// formatRelativeTime keeps taking the absolute-date branch
// (">= 30d"), which is the stable branch by construction.
const goldenSessionStamp = "2023-03-14T09:26:53Z"

func newHeadlessAppSessions(t *testing.T, w, h int) *headlessProgram {
	t.Helper()
	hp := newHeadlessApp(t, w, h)
	old := goldenSessionStamp
	sessions := []types.Session{
		{ID: "sess-alpha", Name: "alpha", Description: "alpha session", Origin: "tui", CreatedAt: old, LastActivity: old},
		{ID: "sess-beta", Name: "beta", Description: "beta session", Origin: "cli", CreatedAt: old, LastActivity: old},
	}
	raw, err := json.Marshal(map[string]any{"sessions": sessions})
	if err != nil {
		t.Fatalf("marshal sessions: %v", err)
	}
	hp.stub.setResult("session.list", json.RawMessage(raw))
	hp.stub.setResult("session.lineage", map[string]any{
		"ancestors": []any{},
		"children":  []any{},
	})
	return hp
}

func TestGoldenTasksView(t *testing.T) {
	// The pre-flight probe used to look for the task name ("write the gold"),
	// but the name column is now sized to the container (M9) so a 27-char
	// name is truncated at 80 columns — the probe went stale and the retry
	// loop silently retried four times before failing. Probe for the
	// progress counts instead: renderProgressBar always emits "n/m", it sits
	// in the LAST column, and it is exactly the content the pre-fix layout
	// truncated away.
	app := retryWithFreshApp(t, "2/2", func(t *testing.T) *App {
		hp := newHeadlessAppTasks(t, goldenWidth, goldenHeight)
		switchView(t, hp, "t")
		settleAsync()
		return hp.finish(goldenWidth, goldenHeight)
	})
	assertGolden(t, "tasks_view", captureView(t, app))
}

// newHeadlessAppTasks is the tasks-golden world: the stub serves one
// completed task. formatTimeAgo renders the LAST 8 CHARS of the timestamp
// (documented quirk), so the fixture uses a FIXED non-parseable stamp —
// formatTimeAgo never parses, it only slices: constant in, constant out.
func newHeadlessAppTasks(t *testing.T, w, h int) *headlessProgram {
	t.Helper()
	hp := newHeadlessApp(t, w, h)
	const fixedStamp = "golden-fixed"
	tasks := []types.TaskExtended{
		{
			ID:            "task-1",
			Name:          "write the golden fixture",
			State:         "completed",
			TotalJobs:     2,
			CompletedJobs: 2,
			CreatedAt:     fixedStamp,
			UpdatedAt:     fixedStamp},
	}
	raw, err := json.Marshal(map[string]any{"tasks": tasks})
	if err != nil {
		t.Fatalf("marshal tasks: %v", err)
	}
	hp.stub.setResult("task.list_extended", json.RawMessage(raw))
	return hp
}

func TestGoldenPaletteOpen(t *testing.T) {
	app := retryWithFreshApp(t, "command palette", func(t *testing.T) *App {
		hp := newHeadlessApp(t, goldenWidth, goldenHeight)
		hp.send(keyPress('x', tea.ModCtrl))
		hp.settle(goldenWidth, goldenHeight)
		return hp.finish(goldenWidth, goldenHeight)
	})
	if app.activeModal != ModalCommandPalette {
		t.Fatalf("palette did not open on ctrl+x (activeModal=%v)", app.activeModal)
	}
	assertGolden(t, "palette_open", captureView(t, app))
}

func TestGoldenThemePicker(t *testing.T) {
	// leaf 03 T4: the /theme picker overlay (C3 bare form), driven through
	// the real CommandResultMsg route so the golden covers the same path
	// the Enter-on-"/theme" flow takes. Rows come from the parsed registry
	// (sorted Names), so the fixture pins the shipped variant set.
	app := retryWithFreshApp(t, "theme picker", func(t *testing.T) *App {
		hp := newHeadlessApp(t, goldenWidth, goldenHeight)
		hp.send(CommandResultMsg{Result: &CommandResult{OpenThemePicker: true}})
		hp.settle(goldenWidth, goldenHeight)
		return hp.finish(goldenWidth, goldenHeight)
	})
	if app.activeModal != ModalThemePicker {
		t.Fatalf("picker did not open on OpenThemePicker (activeModal=%v)", app.activeModal)
	}
	assertGolden(t, "theme_picker", captureView(t, app))
}

func TestGoldenStatusBar(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	// renderStatusBar is a pure function of app state; the fixture
	// captures just the bar. resetStatusApp clears the transient
	// "resumed session:" line (wall-clock, see strip rules).
	app := hp.finish(goldenWidth, goldenHeight)
	resetStatusApp(app)
	assertGolden(t, "status_bar", app.renderStatusBar())
}

// TestGoldenDeterministicRepeat is the leaf self-check: capturing the
// same scripted state twice must produce byte-identical normalized
// output (no wall-clock or map-iteration leakage into View()).
func TestGoldenDeterministicRepeat(t *testing.T) {
	app := retryWithFreshApp(t, "alpha session", func(t *testing.T) *App {
		hp := newHeadlessAppSessions(t, goldenWidth, goldenHeight)
		switchView(t, hp, "s")
		settleAsync()
		return hp.finish(goldenWidth, goldenHeight)
	})
	first := captureView(t, app)
	second := captureView(t, app)
	if first != second {
		t.Errorf("View() not deterministic across captures:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

// TestGoldenStatusMessageClear documents the strip rule: a status
// message set through Update carries a tea.Tick; after the scripted
// flow, resetStatus clears the line so the golden shows the steady-state
// bar, not the transient message.
func TestGoldenStatusMessageClear(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	// Simulate what the ctrl+c hint does (statusMessage + time.Now()):
	// direct field writes are safe only after finish (loop stopped).
	app := hp.finish(goldenWidth, goldenHeight)
	app.statusMessage = "transient status"
	app.statusMessageTime = time.Now()
	resetStatusApp(app)
	view := app.View().Content
	if strings.Contains(view, "transient status") {
		t.Errorf("status message still visible after resetStatus:\n%s", view)
	}
}
