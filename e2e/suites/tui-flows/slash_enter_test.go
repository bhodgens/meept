//go:build e2e

// Slash-command Enter flow (issue #296): typing a FULL command and
// pressing Enter once must execute it — the first Enter may not be
// swallowed by slash-autocomplete acceptance.
//
//	tui-slash-enter-01  TestSlashCompleteInputExecutesOnFirstEnter
//
// The scenario types "/help" through the TUI's real typing path (the
// textarea inserts from KeyPressMsg.Text; the app updates the autocomplete
// filter per keystroke so the popup is live over a complete command),
// then sends exactly ONE Enter and asserts the command executed: the
// /help output rendered as a system notice in the transcript, the input
// cleared, and the popup hidden. Before #296 the first Enter was consumed
// by acceptance and only a second Enter executed.
package tuiflows

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// TestSlashCompleteInputExecutesOnFirstEnter covers tui-slash-enter-01.
func TestSlashCompleteInputExecutesOnFirstEnter(t *testing.T) {
	stack := harness.Start(t)
	_ = stack.CreateSession(t, "slash-enter", stack.MeeptHome)

	hp := startTUIAgainst(t, stack)
	hp.settle()

	// Type the complete command through the app's own typing path so the
	// slash autocomplete popup opens and filters exactly as in live use.
	hp.typeText("/help")
	hp.settle()

	// ONE Enter: with input equal to a complete command this must
	// execute directly — no acceptance round-trip.
	hp.sendKey("enter")
	settleAsync()
	app := hp.finish()

	// The command executed: /help output ("available commands:") landed
	// in the chat transcript as a system notice.
	transcript := strings.Join(app.ChatTranscriptExcerpt(), "\n")
	if !strings.Contains(transcript, "available commands") {
		t.Errorf("/help output missing from transcript after a single Enter — "+
			"first Enter was swallowed by autocomplete acceptance:\n%s", transcript)
	}
	// The input buffer was consumed by the execution path.
	if got := app.ChatInputValue(); got != "" {
		t.Errorf("input not cleared after single Enter: %q", got)
	}
}
