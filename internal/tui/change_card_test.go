//go:build tui_shell_pending

package tui

// TUI shell gate — plans/20261219-gui-rail-shell/05-tui/00T-tui-gate.md (4).
//
// Pins TUI-C3 / GUI-C4: the change card renders in contract order (kind tag
// and age, question, `why:` line, recommendation when present, option rows
// A and B), resolving option A calls the resolve seam exactly once, and a
// zero-count changes body renders `nothing pending.` instead of an empty box.
//
// RED state today: `ChangeCard`, `ChangeOption` (the GUI ChangeCardModel
// fields) and the `renderChangeCards` body seam do not exist, so this file
// fails at COMPILE. Leaf 05-03 (change cards) implements them and lifts the
// tag.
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
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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
