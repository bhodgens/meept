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

// TestThemeCurrentFallsBackToSharedDefault is the issue #278 regression: when
// client config cannot be loaded, current() returned a hard-coded literal that
// disagreed with the config default, so the bare /theme picker highlighted a
// variant the client would never have selected.
func TestThemeCurrentFallsBackToSharedDefault(t *testing.T) {
	_, _ = gateIsolateHome(t) // no client.json5 anywhere: LoadClientConfigPath fails
	t.Cleanup(func() { _ = SetPalette(DefaultUITheme) })

	h := NewCommandHandler(nil) // no App getter -> the lazy config read path
	if got := h.theme.current(); got != DefaultUITheme {
		t.Fatalf("current() with unreadable client config = %q, want the shared default %q", got, DefaultUITheme)
	}
	// The shared default must be a real registry variant, else the picker's
	// highlighted row would point at a name that cannot be applied.
	names := theme.Registry().Names()
	found := false
	for _, n := range names {
		if n == DefaultUITheme {
			found = true
		}
	}
	if !found {
		t.Fatalf("DefaultUITheme %q is not in theme.Registry() %v", DefaultUITheme, names)
	}
	// And the fresh-config default must be the SAME value (one constant, not
	// several drifting literals).
	if got := DefaultClientConfig().Rendering.UITheme; got != DefaultUITheme {
		t.Errorf("DefaultClientConfig ui_theme = %q, want %q", got, DefaultUITheme)
	}
}
