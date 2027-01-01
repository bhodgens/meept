package models

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/tui/types"
)

// viewRowCount returns the number of terminal rows a rendered view occupies.
func viewRowCount(view string) int {
	return strings.Count(ansi.Strip(view), "\n") + 1
}

// TestChatViewExactHeight pins the row budget (audit 2026-12-31-tui-ux-B,
// B-02/B-03/B-04/B-07/B-09/B-10): chat.View() must render exactly m.height
// rows for every input-area state so the App's fitRegion never pads a blank
// row under the input box and the transcript viewport is never clipped.
func TestChatViewExactHeight(t *testing.T) {
	const w, h = 80, 24

	cases := []struct {
		name  string
		setup func(*ChatModel)
	}{
		{"empty input", func(m *ChatModel) {}},
		{"single line", func(m *ChatModel) {
			m.SetInputValue("hello")
		}},
		{"long wrapped draft", func(m *ChatModel) {
			m.SetInputValue(strings.Repeat("a", 400) + "\n" + strings.Repeat("b", 400))
		}},
		{"ghost text", func(m *ChatModel) {
			m.SetInputValue("/hel")
		}},
		{"slash completions", func(m *ChatModel) {
			m.SetInputValue("/st")
		}},
		{"attachment row", func(m *ChatModel) {
			m.attachments = append(m.attachments, attachmentEntry{Path: "/tmp/x.txt", Filename: "x.txt"})
		}},
		{"attachment and ghost", func(m *ChatModel) {
			m.attachments = append(m.attachments, attachmentEntry{Path: "/tmp/x.txt", Filename: "x.txt"})
			m.SetInputValue("/hel")
		}},
		{"agent active", func(m *ChatModel) {
			m.SetAgentActive(true, m.conversationID)
		}},
		{"steer mode", func(m *ChatModel) {
			m.SetAgentActive(true, m.conversationID)
			m.SetSteerMode(true)
		}},
		{"queue depth", func(m *ChatModel) {
			m.SetAgentActive(true, m.conversationID)
			m.queueStatus = &types.QueueStatusResponse{SteeringDepth: 1, FollowUpDepth: 1}
		}},
		{"tts indicator", func(m *ChatModel) {
			m.ttsEnabled = true
			m.ttsSpeakingFn = func() bool { return true }
		}},
		{"stt recording", func(m *ChatModel) {
			m.recordingState = sttRecording
		}},
		{"stt transcribing", func(m *ChatModel) {
			m.recordingState = sttTranscribing
		}},
		{"history browse", func(m *ChatModel) {
			m.sessionID = "sess-history"
			m.RecordToHistory("first message")
			m.RecordToHistory("second message")
			m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestChatModel()
			m.SetSize(w, h)
			m.Init()
			tc.setup(m)

			view := m.View()
			if got := viewRowCount(view); got != h {
				t.Errorf("chat.View() rows = %d, want %d (height)", got, h)
			}
			for i, line := range strings.Split(ansi.Strip(view), "\n") {
				if width := ansi.StringWidth(line); width > w {
					t.Errorf("line %d renders %d cells, want <= %d: %q", i+1, width, w, line)
				}
			}
		})
	}
}

// TestGetTextareaBoundsMatchesView pins that the mouse hit-test bounds for
// the textarea agree with the rows View() actually renders (B-06): the input
// box top border sits above any attachments row, and the content height
// equals inputTextRows().
func TestGetTextareaBoundsMatchesView(t *testing.T) {
	const w, h = 80, 24

	cases := []struct {
		name  string
		setup func(*ChatModel)
	}{
		{"empty", func(m *ChatModel) {}},
		{"wrapped", func(m *ChatModel) {
			m.SetInputValue(strings.Repeat("x", 400))
		}},
		{"ghost", func(m *ChatModel) {
			m.SetInputValue("/hel")
		}},
		{"attachment", func(m *ChatModel) {
			m.attachments = append(m.attachments, attachmentEntry{Path: "/tmp/a.txt", Filename: "a.txt"})
		}},
		{"agent active", func(m *ChatModel) {
			m.SetAgentActive(true, m.conversationID)
		}},
		{"tts indicator", func(m *ChatModel) {
			m.ttsEnabled = true
			m.ttsSpeakingFn = func() bool { return true }
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestChatModel()
			m.SetSize(w, h)
			m.Init()
			tc.setup(m)

			view := m.View()
			lines := strings.Split(ansi.Strip(view), "\n")
			startY, endY := m.getTextareaBounds()
			if startY <= 0 || startY-1 >= len(lines) {
				t.Fatalf("getTextareaBounds() startY = %d, view has %d lines", startY, len(lines))
			}
			borderY := startY - 1 - (m.inputBlockRows() - m.inputTextRows())
			if borderY < 0 || borderY >= len(lines) {
				t.Fatalf("getTextareaBounds() startY = %d, border row %d outside view (%d lines)", startY, borderY, len(lines))
			}
			if !strings.Contains(lines[borderY], "╭") {
				t.Errorf("row %d is not the input top border: %q", borderY+1, lines[borderY])
			}
			if got, want := endY-startY+1, m.inputTextRows(); got != want {
				t.Errorf("textarea bounds height = %d, want inputTextRows() = %d", got, want)
			}
			if endY >= len(lines) {
				t.Errorf("endY = %d outside view (%d lines)", endY, len(lines))
			}
		})
	}
}

// TestChatViewHistoryIndicatorInsideBox pins B-02: the history-browse indicator
// renders on its own row inside the input box (never appended onto the full
// textarea row where it would wrap and overflow the box), the view stays
// exactly height rows, and no line exceeds the width.
func TestChatViewHistoryIndicatorInsideBox(t *testing.T) {
	const w, h = 80, 24

	m := newTestChatModel()
	m.SetSize(w, h)
	m.Init()
	m.sessionID = "sess-history"
	m.RecordToHistory("first message")
	m.RecordToHistory("second message")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.historyIdx < 0 {
		t.Fatalf("historyIdx = %d, want >= 0 after Up", m.historyIdx)
	}

	view := m.View()
	if got := viewRowCount(view); got != h {
		t.Errorf("chat.View() rows = %d, want %d (height)", got, h)
	}
	lines := strings.Split(ansi.Strip(view), "\n")
	for i, line := range lines {
		if width := ansi.StringWidth(line); width > w {
			t.Errorf("line %d renders %d cells, want <= %d: %q", i+1, width, w, line)
		}
	}

	startY, endY := m.getTextareaBounds()
	if startY <= 0 || startY-1 >= len(lines) {
		t.Fatalf("getTextareaBounds() startY = %d, view has %d lines", startY, len(lines))
	}
	if !strings.Contains(lines[startY-1], "╭") {
		t.Errorf("row %d is not the input top border: %q", startY, lines[startY-1])
	}
	historyRow := endY + 1
	if historyRow >= len(lines) {
		t.Fatalf("history row %d outside view (%d lines)", historyRow, len(lines))
	}
	if !strings.Contains(lines[historyRow], "[history 2/2]") {
		t.Errorf("row %d is not the history indicator: %q", historyRow+1, lines[historyRow])
	}
	if !strings.Contains(lines[historyRow], "│") {
		t.Errorf("history row %d is not inside the input box: %q", historyRow+1, lines[historyRow])
	}
	bottomBorder := historyRow + 1
	if bottomBorder >= len(lines) || !strings.Contains(lines[bottomBorder], "╰") {
		t.Errorf("row %d is not the input bottom border: %q", bottomBorder+1, lines[min(bottomBorder, len(lines)-1)])
	}
}

// TestGhostTextComposerHeightStable pins B-05: the ghost-text completion slot
// occupies the same row count as the normal textarea slot (padded with blank
// rows inside the box) so the composer box height does not jump when ghost
// text appears.
func TestGhostTextComposerHeightStable(t *testing.T) {
	const w, h = 80, 24

	m := newTestChatModel()
	m.SetSize(w, h)
	m.Init()

	// Normal composer state.
	m.SetInputValue("hello")
	normalRows := m.inputTextRows()
	normalView := m.View()
	if got := viewRowCount(normalView); got != h {
		t.Fatalf("normal view rows = %d, want %d", got, h)
	}
	normalLines := strings.Split(ansi.Strip(normalView), "\n")
	normalStart, normalEnd := m.getTextareaBounds()
	if !strings.Contains(normalLines[normalStart-1], "╭") {
		t.Fatalf("normal input top border missing at row %d: %q", normalStart, normalLines[normalStart-1])
	}
	if normalEnd+1 >= len(normalLines) || !strings.Contains(normalLines[normalEnd+1], "╰") {
		t.Fatalf("normal input bottom border missing below row %d", normalEnd)
	}
	normalBoxHeight := normalEnd + 1 - (normalStart - 1) + 1
	if normalBoxHeight != normalRows+2 {
		t.Errorf("normal box height = %d, want inputTextRows()+2 = %d", normalBoxHeight, normalRows+2)
	}

	// Ghost-text composer state (prefix of /help).
	m.SetInputValue("/hel")
	if !m.hasGhostText() {
		t.Fatal("expected /hel to trigger ghost text")
	}
	ghostRows := m.inputTextRows()
	if ghostRows != normalRows {
		t.Errorf("ghost inputTextRows() = %d, want normal slot rows %d", ghostRows, normalRows)
	}
	ghostView := m.View()
	if got := viewRowCount(ghostView); got != h {
		t.Errorf("ghost view rows = %d, want %d", got, h)
	}
	ghostLines := strings.Split(ansi.Strip(ghostView), "\n")
	for i, line := range ghostLines {
		if width := ansi.StringWidth(line); width > w {
			t.Errorf("ghost line %d renders %d cells, want <= %d: %q", i+1, width, w, line)
		}
	}
	ghostStart, ghostEnd := m.getTextareaBounds()
	if !strings.Contains(ghostLines[ghostStart-1], "╭") {
		t.Fatalf("ghost input top border missing at row %d: %q", ghostStart, ghostLines[ghostStart-1])
	}
	if ghostEnd+1 >= len(ghostLines) || !strings.Contains(ghostLines[ghostEnd+1], "╰") {
		t.Fatalf("ghost input bottom border missing below row %d", ghostEnd)
	}
	if !strings.Contains(ghostLines[ghostStart], "/help") {
		t.Errorf("ghost row missing completion text: %q", ghostLines[ghostStart])
	}
	ghostBoxHeight := ghostEnd + 1 - (ghostStart - 1) + 1
	if ghostBoxHeight != normalBoxHeight {
		t.Errorf("ghost box height = %d, want stable box height %d", ghostBoxHeight, normalBoxHeight)
	}
}

// TestAutoFocusKeystrokeRefreshesInputCache pins B-01: typing a printable key
// while the viewport is focused auto-focuses the input and must refresh the
// cached input value and rendered view so the first keystroke is visible.
func TestAutoFocusKeystrokeRefreshesInputCache(t *testing.T) {
	m := newTestChatModel()
	m.SetSize(80, 24)
	m.Init()
	m.SetFocus(FocusViewport)

	// Prime the input value/view caches as the render loop would.
	_ = m.View()
	if got := m.GetInputValue(); got != "" {
		t.Fatalf("pre-keystroke GetInputValue() = %q, want empty", got)
	}

	m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.focused != FocusInput {
		t.Errorf("focus = %v, want FocusInput after auto-focus keystroke", m.focused)
	}
	if got := m.GetInputValue(); got != "a" {
		t.Fatalf("after auto-focus keystroke GetInputValue() = %q, want a", got)
	}

	view := ansi.Strip(m.View())
	if !strings.Contains(view, "a") {
		t.Error("view did not reflect the auto-focus keystroke")
	}
	startY, _ := m.getTextareaBounds()
	lines := strings.Split(view, "\n")
	if startY <= 0 || startY >= len(lines) {
		t.Fatalf("getTextareaBounds() startY = %d, view has %d lines", startY, len(lines))
	}
	if !strings.Contains(lines[startY], "a") {
		t.Errorf("composer row %d missing typed char: %q", startY+1, lines[startY])
	}
}

// TestStateGutterRendering pins the 3-row x 4-cell state gutter labels and
// that each state has a distinct rendered appearance (on vs off roles).
func TestStateGutterRendering(t *testing.T) {
	m := newTestChatModel()
	if got := m.Verbosity(); got != 1 {
		t.Fatalf("default Verbosity() = %d, want 1 (normal)", got)
	}

	off := m.renderStateGutter(5)
	offLines := strings.Split(ansi.Strip(off), "\n")
	if len(offLines) != 5 {
		t.Fatalf("gutter rows = %d, want 5 (padded to box height)", len(offLines))
	}
	for _, want := range []string{"s", "v:1", "t"} {
		if !strings.Contains(ansi.Strip(off), want) {
			t.Errorf("gutter missing %q:\n%s", want, ansi.Strip(off))
		}
	}
	for i, line := range offLines {
		if w := ansi.StringWidth(line); w != inputGutterWidth {
			t.Errorf("gutter row %d width = %d, want %d: %q", i+1, w, inputGutterWidth, line)
		}
	}

	m.SetSteerMode(true)
	steerOn := m.renderStateGutter(5)
	if steerOn == off {
		t.Error("gutter did not change when steer mode turned on")
	}

	m.SetVerbosity(2)
	if m.Verbosity() != 2 {
		t.Errorf("Verbosity() = %d, want 2", m.Verbosity())
	}
	v2 := m.renderStateGutter(5)
	if !strings.Contains(ansi.Strip(v2), "v:2") {
		t.Errorf("gutter missing v:2:\n%s", ansi.Strip(v2))
	}
	if v2 == steerOn {
		t.Error("gutter did not change when verbosity changed")
	}

	m.SetVerbosity(0)
	if m.Verbosity() != 0 {
		t.Errorf("Verbosity() = %d, want 0", m.Verbosity())
	}
	v0 := m.renderStateGutter(5)
	if v0 == v2 {
		t.Error("gutter did not change between verbosity 2 and 0")
	}

	m.SetVerbosity(99)
	if m.Verbosity() != 2 {
		t.Errorf("Verbosity() after clamp = %d, want 2", m.Verbosity())
	}
	m.SetVerbosity(-5)
	if m.Verbosity() != 0 {
		t.Errorf("Verbosity() after low clamp = %d, want 0", m.Verbosity())
	}

	m.SetVerbosity(1)
	ttsOff := m.renderStateGutter(5)
	m.ttsEnabled = true
	ttsOn := m.renderStateGutter(5)
	if ttsOn == ttsOff {
		t.Error("gutter did not change when tts turned on")
	}
}

// TestStateGutterSurvivesSTT pins that the gutter keeps rendering while the
// STT recording/transcribing overlay is shown (overlay keeps 3 rows).
func TestStateGutterSurvivesSTT(t *testing.T) {
	m := newTestChatModel()
	m.SetSize(80, 24)
	m.Init()
	m.recordingState = sttRecording

	view := ansi.Strip(m.View())
	for _, want := range []string{"v:1", "speak to transcribe"} {
		if !strings.Contains(view, want) {
			t.Errorf("STT view missing %q:\n%s", want, view)
		}
	}
	if got := viewRowCount(m.View()); got != 24 {
		t.Errorf("STT view rows = %d, want 24", got)
	}
}

// TestBuiltinCommandsAgreeWithSharedclient pins B-08: the in-chat completion
// and ghost-text list derives from the single sharedclient registry.
func TestBuiltinCommandsAgreeWithSharedclient(t *testing.T) {
	got := builtinCommands()
	want := sharedclient.BuiltinCommands()
	if !slices.Equal(got, want) {
		t.Fatalf("models.builtinCommands() drifted from sharedclient:\n got=%v\nwant=%v", got, want)
	}
	for _, name := range []string{"steer", "verbose", "tts"} {
		if !slices.Contains(got, name) {
			t.Errorf("builtinCommands() missing %q", name)
		}
	}
}

// TestInputValueCacheTracksUpdates pins the B-01 value cache: typing and
// backspacing through Update, and direct model mutations, all report the
// fresh value.
func TestInputValueCacheTracksUpdates(t *testing.T) {
	m := newTestChatModel()
	m.SetSize(80, 24)
	m.Init()

	m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if got := m.GetInputValue(); got != "hi" {
		t.Fatalf("after typing GetInputValue() = %q, want hi", got)
	}
	m.View() // populates the view cache

	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := m.GetInputValue(); got != "h" {
		t.Fatalf("after backspace GetInputValue() = %q, want h", got)
	}
	if !strings.Contains(ansi.Strip(m.View()), "h") {
		t.Error("view did not reflect backspace")
	}

	m.SetInputValue("fresh")
	if got := m.GetInputValue(); got != "fresh" {
		t.Fatalf("after SetInputValue GetInputValue() = %q, want fresh", got)
	}
	if !strings.Contains(ansi.Strip(m.View()), "fresh") {
		t.Error("view did not reflect SetInputValue")
	}

	m.Reset()
	if got := m.GetInputValue(); got != "" {
		t.Fatalf("after Reset GetInputValue() = %q, want empty", got)
	}
}
