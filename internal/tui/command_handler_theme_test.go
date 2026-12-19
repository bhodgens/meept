package tui

// command_handler_theme_test.go — leaf 03 T1 pins beyond the oracle gate
// (theme_switch_gate_test.go): command registration/help surface, in-memory
// current-tracking for repeat picks, and the registry-name source.

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/theme"
)

func TestThemeCommandRegistered(t *testing.T) {
	found := false
	for _, name := range sharedclient.BuiltinCommands() {
		if name == "theme" {
			found = true
		}
	}
	if !found {
		t.Fatal("/theme not registered in sharedclient.builtinCommands (autocomplete will not offer it)")
	}
	if !IsBuiltin("theme") {
		t.Fatal("IsBuiltin(theme) = false, want true")
	}
}

func TestThemeCommandHelpText(t *testing.T) {
	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "help", Args: []string{"theme"}})
	if res.IsError {
		t.Fatalf("/help theme = error: %q", res.Output)
	}
	if !strings.Contains(res.Output, "usage: /theme") {
		t.Fatalf("/help theme output missing usage line: %q", res.Output)
	}
	if strings.ToLower(res.Output) != res.Output {
		t.Fatalf("/help theme output is not lowercase (UI rule):\n%s", res.Output)
	}
}

func TestThemeCommandGeneralHelpLists(t *testing.T) {
	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "help"})
	if !strings.Contains(res.Output, "/theme") {
		t.Fatalf("general help does not list /theme: %q", res.Output)
	}
}

// TestThemeCommandTracksCurrent pins the second-pick highlight state: after
// a successful /theme <name>, the handler's current() reports the new name
// even without an App-wired getter (cached fallback), so a bare /theme
// re-opens the picker on the latest pick.
func TestThemeCommandTracksCurrent(t *testing.T) {
	_, _ = gateIsolateHome(t)
	t.Cleanup(func() { _ = SetPalette("cyberpunk") })

	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "theme", Args: []string{"midnight"}})
	if res.IsError {
		t.Fatalf("/theme midnight = error: %q", res.Output)
	}
	if got := h.theme.current(); got != "midnight" {
		t.Errorf("handler current() = %q, want midnight after direct-set", got)
	}
}

// TestThemeCommandUsesRegistry pins the picker/validation source: every
// registry variant (not just the frozen three) must be settable via
// /theme, and the bare-form list matches theme Tokens Names.
func TestThemeCommandUsesRegistry(t *testing.T) {
	_, _ = gateIsolateHome(t)
	t.Cleanup(func() { _ = SetPalette("cyberpunk") })

	tokens, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse tokens: %v", err)
	}
	names := tokens.Names()
	if len(names) <= len(theme.FrozenVariants) {
		t.Fatalf("registry has %d names; expected extras beyond the frozen three", len(names))
	}
	extra := ""
	for _, n := range names {
		isFrozen := false
		for _, f := range theme.FrozenVariants {
			if f == n {
				isFrozen = true
			}
		}
		if !isFrozen {
			extra = n
			break
		}
	}
	if extra == "" {
		t.Fatal("no registry variant beyond the frozen three")
	}
	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "theme", Args: []string{extra}})
	if res.IsError {
		t.Fatalf("/theme %s (registry extra) = error: %q", extra, res.Output)
	}
	if got := registryThemeNames(); strings.Join(got, ",") != strings.Join(names, ",") {
		t.Errorf("registryThemeNames() = %v, want registry Names() %v", got, names)
	}
}
