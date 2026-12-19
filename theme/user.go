package theme

// User theme file (plan 20261219-theme-variants leaf 07, master C6).
//
// Owner ruling (b): arbitrary theming without touching repo code. The user
// file ~/.meept/theme.json5 (MEEPT_HOME-resolved) has the SAME shape as the
// embedded tokens.json5 — variant name → role → "#RRGGBB", JSON5 with
// comments allowed — and is the exact file the Flutter side loads (leaf 08,
// ui/flutter_ui/lib/theme/user_tokens.dart). C6 merge rules, byte-identical
// semantics across both languages:
//
//   - name ^[a-z0-9][a-z0-9-]{0,31}$ ; roles == FrozenRoles exactly, #RRGGBB
//   - collision with a built-in name -> USER FILE WINS (override), warn
//   - invalid/incomplete variant -> skipped with warn, siblings survive
//   - file absent / empty / malformed -> silent no-op, never fatal
//
// Registry() is THE source for every Go consumer (palette, viz, both bridge
// packages): built-ins from the embed merged with user variants, parsed and
// merged once (sync.Once) and immutable after init.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/internal/config"
)

// userThemeFileName is the C6 filename inside the meept home dir.
const userThemeFileName = "theme.json5"

// LoadUser reads and validates <dir>/theme.json5 and returns ONLY the user
// variants (no built-ins merged — see Registry for the merged view). [dir]
// is injected so tests never touch the real ~/.meept; pass
// config.MeeptHome() in production (see userThemeDir).
//
// Resilience by design (C6): an absent or empty file is a silent no-op
// (nil, nil); a malformed file or an individually invalid variant logs a
// warning and is skipped while the valid siblings survive. The error return
// is part of the C6 contract shape but load failures are never errors — the
// app must start with built-ins regardless of user-file state.
func LoadUser(dir string) (Tokens, error) {
	if dir == "" {
		return nil, nil // unresolvable home dir: silent no-op (leaf 08 parity)
	}
	path := filepath.Join(dir, userThemeFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // absent file: silent no-op (C6)
		}
		// Unreadable (permissions, etc.): degrade like the Dart side —
		// warn and treat as absent, never break startup.
		slog.Warn("theme: user theme file unreadable, ignoring", "path", path, "error", err)
		return nil, nil
	}
	if len(data) == 0 {
		return nil, nil // empty file: silent no-op (C6)
	}
	std, err := hujson.Standardize(data)
	if err != nil {
		slog.Warn("theme: user theme file is not valid json5, ignoring", "path", path, "error", err)
		return nil, nil
	}
	var raw Tokens
	if err := json.Unmarshal(std, &raw); err != nil {
		slog.Warn("theme: user theme file decode failed, ignoring", "path", path, "error", err)
		return nil, nil
	}

	out := make(Tokens, len(raw))
	for v, roles := range raw {
		if reason := validateUserVariant(v, roles); reason != "" {
			// C6: invalid/incomplete variant -> skipped with warn; the
			// rest of the file survives.
			slog.Warn("theme: user theme variant skipped", "path", path, "variant", v, "reason", reason)
			continue
		}
		out[v] = roles
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// validateUserVariant returns "" when [roles] is a legal variant named [v]
// under C6 (same rules Parse applies to the registry): name matches the C1
// pattern and the role map defines exactly FrozenRoles with #RRGGBB hexes.
// Otherwise it returns a human-readable reason for the warn log. A nil
// roles map (JSON null) counts as incomplete.
func validateUserVariant(v string, roles map[string]string) string {
	if !variantNameRe.MatchString(v) {
		return "name does not match " + variantNameRe.String()
	}
	if len(roles) != len(FrozenRoles) {
		return fmt.Sprintf("incomplete role set: has %d roles, want %d", len(roles), len(FrozenRoles))
	}
	seen := make(map[string]bool, len(roles))
	for _, r := range FrozenRoles {
		seen[r] = true
	}
	for r, hex := range roles {
		if !seen[r] {
			return "unknown role " + r
		}
		if !hexRe.MatchString(hex) {
			return "role " + r + " value " + hex + " is not #RRGGBB"
		}
	}
	return ""
}

var (
	registryOnce sync.Once
	registry     Tokens
)

// Registry returns the merged theme registry: built-ins from the embedded
// tokens.json5 with user variants from <meept home>/theme.json5 overlaid
// (C6). The first call parses embed + user file once (sync.Once) and caches
// the result; the returned map is immutable afterwards and must not be
// mutated by consumers. Malformed user files degrade to built-ins only.
//
// This is THE source for all Go consumers (palette.go, viz/colors.go, the
// two bridge packages, /theme): a user variant joins SetPalette validation
// and the picker list for free.
func Registry() Tokens {
	registryOnce.Do(func() {
		registry = mergeRegistry(userThemeDir())
	})
	return registry
}

// mergeRegistry is Registry()'s un-cached core: built-ins merged with
// <dir>/theme.json5 per C6. Exposed to tests (user_registry_test.go) so the
// zero-diff/collision behavior is assertable without racing the package
// sync.Once that user_gate_test.go's TestUserTheme owns.
func mergeRegistry(dir string) Tokens {
	builtins, err := Parse(TokensJSON5)
	if err != nil {
		// Embedded tokens are test-pinned valid; if they are ever
		// unusable, log and expose an empty registry so consumers
		// take their documented fallback paths instead of panicking.
		slog.Error("theme: embedded tokens unusable, registry empty", "error", err)
		return Tokens{}
	}
	user, _ := LoadUser(dir)
	if len(user) == 0 {
		return builtins // zero-diff when no user file (T2)
	}
	merged := make(Tokens, len(builtins)+len(user))
	for v, roles := range builtins {
		merged[v] = roles
	}
	for v, roles := range user {
		if _, ok := merged[v]; ok {
			// C6 collision rule: user file WINS over the built-in,
			// with a warn so the override is visible in logs.
			slog.Warn("theme: user theme file overrides built-in variant", "variant", v, "path", filepath.Join(dir, userThemeFileName))
		}
		// User variants were fully validated by LoadUser (complete
		// FrozenRoles set), so a whole-map replace is exact: a user
		// file can shadow built-in hexes but cannot remove a
		// built-in variant or a role from it.
		merged[v] = roles
	}
	return merged
}

// userThemeDir resolves the directory holding the user theme file:
// $MEEPT_HOME else $HOME/.meept via config.MeeptHome — THE single meept
// home resolution point (internal/config/home.go), exactly what leaf 08's
// Dart defaultUserThemeDir mirrors.
func userThemeDir() string {
	return config.MeeptHome()
}
