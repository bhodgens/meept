// Package themecache is the TUI's refreshable view of the theme registry.
//
// theme.Registry() parses the embedded tokens.json5 once and merges
// ~/.meept/theme.json5 exactly once per process (sync.Once). That is fine
// for a process that never sees the user file change, but the /theme picker
// and /theme <name> must accept a variant saved by the GUI palette editor
// (or another process) while the TUI is already running (E-17). This package
// keeps the same C6 merge semantics — built-ins from the embedded tokens
// with a valid user file overlaid, the user file winning on a name
// collision — but re-reads the user file on every call, so a newly saved
// variant joins the picker and validates live without a restart.
package themecache

import (
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/theme"
)

var (
	builtinsOnce sync.Once
	builtins     theme.Tokens
	// warnedOverrides dedupes the C6 collision warn per variant so the
	// per-call user-file re-read does not spam logs on every theme
	// operation.
	warnedOverrides sync.Map
)

// Registry returns the merged theme registry snapshot: built-ins from the
// embedded tokens.json5 with user variants from <meept home>/theme.json5
// overlaid per C6. The user file is re-read on each call (a small JSON5
// file, only consulted on theme operations — never per rendered frame), so
// variants saved after startup are visible immediately (E-17). The returned
// map is shared and must not be mutated by consumers.
func Registry() theme.Tokens {
	builtinsOnce.Do(func() {
		parsed, err := theme.Parse(theme.TokensJSON5)
		if err != nil {
			// Embedded tokens are test-pinned valid; if they are ever
			// unusable, log and expose an empty registry so consumers take
			// their documented fallback paths instead of panicking.
			slog.Error("theme: embedded tokens unusable, registry empty", "error", err)
			builtins = theme.Tokens{}
			return
		}
		builtins = parsed
	})
	if len(builtins) == 0 {
		return theme.Tokens{}
	}
	dir := config.MeeptHome()
	user, _ := theme.LoadUser(dir)
	if len(user) == 0 {
		return builtins // zero-diff when no user file (C6)
	}
	merged := make(theme.Tokens, len(builtins)+len(user))
	for v, roles := range builtins {
		merged[v] = roles
	}
	for v, roles := range user {
		if _, ok := merged[v]; ok {
			// C6 collision rule: user file WINS over the built-in, with a
			// warn so the override is visible in logs.
			if _, seen := warnedOverrides.LoadOrStore(v, true); !seen {
				slog.Warn("theme: user theme file overrides built-in variant",
					"variant", v, "path", filepath.Join(dir, "theme.json5"))
			}
		}
		merged[v] = roles
	}
	return merged
}

// Refresh is the explicit reload hook for the /theme picker and /theme
// command paths. Registry() already re-reads the user file on every call;
// Refresh exists so call sites read as "pick up variants saved since
// startup" (E-17) without depending on that implementation detail.
func Refresh() theme.Tokens {
	return Registry()
}
