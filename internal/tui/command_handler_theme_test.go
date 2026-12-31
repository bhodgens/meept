package tui

// command_handler_theme_test.go — leaf 03 T1 pins beyond the oracle gate
// (theme_switch_gate_test.go): command registration/help surface, in-memory
// current-tracking for repeat picks, and the registry-name source.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/tui/modals"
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

// builtinThemeVariantNames returns the shipped built-in variant names
// (parse order is map/sorted, so callers compare as a set). The count is
// registry-driven (11 with meept-clean); pin only that every frozen baseline
// and the house palette are present so adding a palette needs no test edit.
func builtinThemeVariantNames(t *testing.T) []string {
	t.Helper()
	tokens, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	names := tokens.Names()
	if len(names) <= len(theme.FrozenVariants) {
		t.Fatalf("built-in registry has %d variants, want more than the %d frozen baselines: %v", len(names), len(theme.FrozenVariants), names)
	}
	for _, want := range theme.FrozenVariants {
		if !containsThemeName(names, want) {
			t.Fatalf("built-in registry %v missing frozen variant %q", names, want)
		}
	}
	if !containsThemeName(names, "meept") {
		t.Fatalf("built-in registry %v missing house palette \"meept\"", names)
	}
	return names
}

func containsThemeName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// TestRegistryThemeNamesCoversAllBuiltins pins that the /theme picker source
// is the full registry (10 built-ins including meept and sociopath), not the
// 3-variant PaletteNames()/FrozenVariants baseline.
func TestRegistryThemeNamesCoversAllBuiltins(t *testing.T) {
	names := registryThemeNames()
	for _, want := range builtinThemeVariantNames(t) {
		if !containsThemeName(names, want) {
			t.Errorf("registryThemeNames() missing built-in variant %q: %v", want, names)
		}
	}
	if len(names) <= len(theme.FrozenVariants) {
		t.Fatalf("registryThemeNames() = %v, want more than the %d frozen baselines", names, len(theme.FrozenVariants))
	}
	if got, want := strings.Join(names, ","), strings.Join(theme.Registry().Names(), ","); got != want {
		t.Errorf("registryThemeNames() = %v, want theme.Registry().Names() %v", names, theme.Registry().Names())
	}
}

// TestThemeUserVariantFreshProcessHelper is NOT a standalone test: it is
// re-executed as a subprocess by TestThemeRegistryMergesUserVariantFreshProcess
// so theme.Registry()'s process-wide sync.Once starts cold with an isolated
// MEEPT_HOME containing a user theme.json5.
func TestThemeUserVariantFreshProcessHelper(t *testing.T) {
	if os.Getenv("MEEPT_THEME_USER_HELPER") != "1" {
		t.Skip("subprocess helper; driven by TestThemeRegistryMergesUserVariantFreshProcess")
	}
	const userVariant = "my-user-theme"
	builtins := builtinThemeVariantNames(t)
	names := registryThemeNames()
	for _, want := range builtins {
		if !containsThemeName(names, want) {
			t.Fatalf("registryThemeNames() missing built-in %q: %v", want, names)
		}
	}
	if !containsThemeName(names, userVariant) {
		t.Fatalf("registryThemeNames() = %v, missing user variant %q from ~/.meept/theme.json5", names, userVariant)
	}
	if got, want := len(names), len(builtins)+1; got != want {
		t.Fatalf("registryThemeNames() has %d names, want %d (10 built-ins + user): %v", got, want, names)
	}

	// Picker reachability: scroll to the user variant row, verify it renders
	// under the cursor, and enter-select it.
	idx := -1
	for i, n := range names {
		if n == userVariant {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("user variant %q absent from picker names %v", userVariant, names)
	}
	m := modals.NewThemePickerModal(names, names[0])
	for i := 0; i < idx; i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	view := m.View().Content
	if !strings.Contains(view, userVariant) {
		t.Fatalf("picker view missing user variant %q after %d rows of scrolling:\n%s", userVariant, idx, view)
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on user variant produced no command")
	}
	picked, ok := cmd().(modals.ThemePickedMsg)
	if !ok || picked.Name != userVariant {
		t.Fatalf("picker enter emitted %#v, want ThemePickedMsg{%q}", cmd(), userVariant)
	}

	// /theme <user-variant> validates, applies live and persists in-process.
	t.Chdir(t.TempDir())
	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "theme", Args: []string{userVariant}})
	if res == nil || res.IsError {
		t.Fatalf("/theme %s failed: %#v", userVariant, res)
	}
	if got := h.theme.current(); got != userVariant {
		t.Errorf("current() = %q after /theme %s, want %q", got, userVariant, userVariant)
	}
}

// TestThemeRegistryMergesUserVariantFreshProcess drives the real production
// chain in a fresh test process (cold sync.Once): a valid user variant in
// $MEEPT_HOME/theme.json5 joins registryThemeNames(), the picker reaches it,
// and /theme applies it.
func TestThemeRegistryMergesUserVariantFreshProcess(t *testing.T) {
	home := t.TempDir()
	meeptHome := filepath.Join(home, ".meept")
	if err := os.MkdirAll(meeptHome, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", meeptHome, err)
	}
	roles := make(map[string]string, len(theme.FrozenRoles))
	for i, r := range theme.FrozenRoles {
		roles[r] = fmt.Sprintf("#%02X%02X%02X", (0x10+i*7)&0xFF, (0x20+i*5)&0xFF, (0x30+i*3)&0xFF)
	}
	data, err := json.Marshal(map[string]map[string]string{"my-user-theme": roles})
	if err != nil {
		t.Fatalf("marshal user theme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(meeptHome, "theme.json5"), data, 0o600); err != nil {
		t.Fatalf("write user theme.json5: %v", err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestThemeUserVariantFreshProcessHelper$", "-test.v")
	cmd.Env = append(os.Environ(),
		"MEEPT_THEME_USER_HELPER=1",
		"MEEPT_TEST_KEEP_ENV=1",
		"HOME="+home,
		"MEEPT_HOME="+meeptHome,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fresh-process helper failed: %v\n%s", err, out)
	}
}
