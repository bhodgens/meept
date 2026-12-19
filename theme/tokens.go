package theme

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"

	"github.com/tailscale/hujson"
)

// FrozenRoles is the exact role set every variant must define. Both the Go
// and Flutter consumers are held to this list by tests.
// 2026-12-19 (plan 20261219-theme-variants): grew 18 → 19 with backgroundTint,
// the GUI background-matte color (master outcome 2).
var FrozenRoles = []string{
	"primary", "primaryBright", "primaryDark", "primaryGlow", "accent",
	"secondary", "success", "warning", "error", "info",
	"background", "surface", "surfaceAlt", "border",
	"textPrimary", "textMuted", "terminalGreen", "terminalAmber",
	"backgroundTint",
}

// FrozenVariants is the REQUIRED baseline variant set — every tokens file must
// contain these. It is no longer the complete shipped set: the registry is
// data-driven (20261219-theme-variants C1), so any additional variant key
// matching variantNameRe with the full FrozenRoles set is legal. The first
// entry (cyberpunk) remains the fallback variant for consumers.
var FrozenVariants = []string{"cyberpunk", "midnight", "solarized"}

var hexRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// variantNameRe is the C1 name rule for registry variants.
var variantNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Tokens maps variant name → role → hex string.
type Tokens map[string]map[string]string

// Parse decodes tokens.json5 content (JSON5 with comments) into Tokens and
// validates structure (data-driven, C1): the required baselines in
// FrozenVariants must be present; every variant — baseline or extra — must
// have a name matching variantNameRe and define exactly the frozen roles
// with #RRGGBB hex values.
func Parse(data []byte) (Tokens, error) {
	std, err := hujson.Standardize(data)
	if err != nil {
		return nil, fmt.Errorf("theme: invalid json5: %w", err)
	}
	var t Tokens
	if err := json.Unmarshal(std, &t); err != nil {
		return nil, fmt.Errorf("theme: decode: %w", err)
	}
	want := make(map[string]bool, len(FrozenRoles))
	for _, r := range FrozenRoles {
		want[r] = true
	}
	for _, v := range FrozenVariants {
		if _, ok := t[v]; !ok {
			return nil, fmt.Errorf("theme: missing variant %q", v)
		}
	}
	for v, roles := range t {
		if !variantNameRe.MatchString(v) {
			return nil, fmt.Errorf("theme: variant name %q does not match %s", v, variantNameRe)
		}
		if len(roles) != len(FrozenRoles) {
			return nil, fmt.Errorf("theme: variant %q has %d roles, want %d", v, len(roles), len(FrozenRoles))
		}
		for r, hex := range roles {
			if !want[r] {
				return nil, fmt.Errorf("theme: variant %q has unknown role %q", v, r)
			}
			if !hexRe.MatchString(hex) {
				return nil, fmt.Errorf("theme: variant %q role %q: %q is not #RRGGBB", v, r, hex)
			}
		}
	}
	return t, nil
}

// Names returns the top-level variant keys of a tokens.json5 (or plain JSON)
// document in FILE ORDER — the registry order consumers present to users.
// Duplicate keys keep their first occurrence position.
func Names(data []byte) ([]string, error) {
	std, err := hujson.Standardize(data)
	if err != nil {
		return nil, fmt.Errorf("theme: invalid json5: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(std))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("theme: decode: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("theme: decode: top-level value is not an object")
	}
	seen := make(map[string]bool)
	var names []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("theme: decode: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("theme: decode: object key %v is not a string", keyTok)
		}
		// Skip the value subtree; dec tracks nesting for us.
		if err := skipValue(dec); err != nil {
			return nil, fmt.Errorf("theme: decode: %w", err)
		}
		if !seen[key] {
			seen[key] = true
			names = append(names, key)
		}
	}
	if _, err := dec.Token(); err != nil { // consume '}'
		return nil, fmt.Errorf("theme: decode: %w", err)
	}
	return names, nil
}

// skipValue consumes one complete JSON value from the decoder.
func skipValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if _, ok := tok.(json.Delim); !ok {
		return nil // scalar
	}
	for dec.More() {
		if err := skipValue(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token() // consume the closing delimiter
	return err
}

// Names returns the variant names in sorted order.
func (t Tokens) Names() []string {
	names := make([]string, 0, len(t))
	for v := range t {
		names = append(names, v)
	}
	sort.Strings(names)
	return names
}

// MustParse parses tokens.json5 content, returning nil on malformed input.
// Kept for callers that treat malformed embedded tokens as fatal.
func MustParse(data []byte) Tokens {
	t, err := Parse(data)
	if err != nil {
		slog.Error("theme: malformed embedded tokens", "error", err)
		return nil
	}
	return t
}

// Hex returns the hex for variant/role, or "" when absent.
func (t Tokens) Hex(variant, role string) string {
	if roles, ok := t[variant]; ok {
		return roles[role]
	}
	return ""
}
