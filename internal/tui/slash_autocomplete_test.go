package tui

import (
	"testing"
)

// TestSlashAutocompleteEnterCompleteInputExecutes pins the #296 fix:
// Enter with input already equal to a complete command passes through
// (the caller executes it directly) instead of being consumed by the
// autocomplete acceptance step.
func TestSlashAutocompleteEnterCompleteInputExecutes(t *testing.T) {
	s := NewSlashAutocomplete(nil)
	s.Show("")
	s.SetFilter("help")

	if !s.IsCompleteCommand() {
		t.Fatal("precondition: 'help' should be a complete command")
	}

	result, _ := s.HandleKey(KeyEnter)
	if result != HandleKeyPassThrough {
		t.Errorf("Enter on complete command: result = %v, want HandleKeyPassThrough (execute on first Enter)", result)
	}
}

// TestSlashAutocompleteEnterPrefixStillAccepts pins the other half of
// #296: Enter with input a strict PREFIX of a command still accepts the
// highlighted completion (HandleKeyInsert carrying SlashAutocompleteMsg).
func TestSlashAutocompleteEnterPrefixStillAccepts(t *testing.T) {
	s := NewSlashAutocomplete(nil)
	s.Show("")
	s.SetFilter("hel")

	if s.IsCompleteCommand() {
		t.Fatal("precondition: 'hel' must not be a complete command")
	}

	result, cmd := s.HandleKey(KeyEnter)
	if result != HandleKeyInsert {
		t.Errorf("Enter on prefix: result = %v, want HandleKeyInsert", result)
	}
	if cmd == nil {
		t.Fatal("Enter on prefix: cmd = nil, want an insertion command")
	}
	msg := cmd()
	acMsg, ok := msg.(SlashAutocompleteMsg)
	if !ok {
		t.Fatalf("Enter on prefix: msg type %T, want SlashAutocompleteMsg", msg)
	}
	if acMsg.Command != "/help" {
		t.Errorf("accepted command = %q, want /help", acMsg.Command)
	}
}
