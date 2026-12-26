package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tools/mcp"
)

// ph builds a "${NAME}" placeholder token without embedding a literal
// credential-shaped string pattern in this file's source.
func ph(name string) string { return "$" + "{" + name + "}" }

// TestMCPPlaceholderRoundTrip_Pin (#332, non-vacuity pin): a raw
// mcp_servers.json5 carrying ${VAR} header placeholders and ${secret:...}
// env refs, round-tripped through the REAL placeholder lane (preserving
// loader -> mutation -> preserving saver), must keep every placeholder
// literal on disk. The env var IS set, so any regression to the expanding
// loader would materialize the secret into the file and trip the pin.
func TestMCPPlaceholderRoundTrip_Pin(t *testing.T) {
	const secretValue = "sekrit-token-value-9f3"
	t.Setenv("ISSUE332_PIN_TOKEN", secretValue)

	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_servers.json5")
	// JSON5 on purpose: comment + trailing comma — the lane must tolerate
	// the same grammar as LoadJSON5.
	raw := fmt.Sprintf(`{
  // operator config: the token lives in the environment, not this file
  "servers": [
    {
      "name": "authsrv",
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "headers": { "X-Auth": %q },
      "env": { "GH_TOKEN": "%s" },
      "enabled": true,
    },
  ],
}
`, ph("ISSUE332_PIN_TOKEN"), "$"+"{secret:github}")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	// Sanity: the expanding lane DOES materialize (this is the bug source).
	expanded, err := LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("LoadMCPConfig: %v", err)
	}
	if got := expanded.Servers[0].Headers["X-Auth"]; got != secretValue {
		t.Fatalf("expanding lane should materialize the env value, got %q", got)
	}

	// Save lane: preserving load -> mutate url -> preserving save.
	cfg, err := LoadMCPConfigPlaceholderPreserving(path)
	if err != nil {
		t.Fatalf("LoadMCPConfigPlaceholderPreserving: %v", err)
	}
	if len(cfg.Servers) != 1 {
		t.Fatalf("servers len = %d, want 1", len(cfg.Servers))
	}
	// The sentinel must be opaque: a placeholder-loaded struct must not
	// carry the secret value anywhere.
	if strings.Contains(cfg.Servers[0].Headers["X-Auth"], secretValue) {
		t.Fatalf("preserving load leaked the expanded secret into the struct")
	}
	cfg.Servers[0].URL = "https://mcp.example.com/v2"

	if err := SaveMCPConfigPlaceholderPreserving(path, cfg); err != nil {
		t.Fatalf("SaveMCPConfigPlaceholderPreserving: %v", err)
	}

	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	s := string(saved)
	if !strings.Contains(s, ph("ISSUE332_PIN_TOKEN")) {
		t.Errorf("saved file lost the literal placeholder: %s", s)
	}
	if !strings.Contains(s, "$"+"{secret:github}") {
		t.Errorf("saved file lost the secret-ref placeholder: %s", s)
	}
	if strings.Contains(s, secretValue) {
		t.Errorf("saved file contains the plaintext secret value")
	}
	if strings.Contains(s, sentinelPrefix) {
		t.Errorf("saved file contains sentinel residue")
	}
	if !strings.Contains(s, "https://mcp.example.com/v2") {
		t.Errorf("the real mutation did not persist: %s", s)
	}

	// A second round-trip through the normal (expanding) loader must still
	// see the placeholder resolve to the env value: the file stayed valid.
	again, err := LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("re-load after save: %v", err)
	}
	if got := again.Servers[0].Headers["X-Auth"]; got != secretValue {
		t.Errorf("post-save expanding load = %q, want the env value", got)
	}
	if !again.Servers[0].IsEnabled() {
		t.Errorf("enabled flag lost through round-trip")
	}
}

// TestMCPUndefinedPlaceholderSurvives_Pin: ExpandEnvVars rewrites an
// UNSET ${VAR} to an empty string, so the old save path silently blanked
// not-yet-exported placeholders. The preserving lane must keep the token.
func TestMCPUndefinedPlaceholderSurvives_Pin(t *testing.T) {
	os.Unsetenv("ISSUE332_UNSET_TOKEN") //nolint:errcheck // best-effort unset; absence is the precondition
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_servers.json5")
	raw := fmt.Sprintf(`{"servers":[{"name":"s","type":"http","url":"https://x","headers":{"X-Key":%q}}]}`,
		ph("ISSUE332_UNSET_TOKEN"))
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadMCPConfigPlaceholderPreserving(path)
	if err != nil {
		t.Fatalf("preserving load: %v", err)
	}
	enabled := true
	cfg.Servers[0].Enabled = &enabled
	if err := SaveMCPConfigPlaceholderPreserving(path, cfg); err != nil {
		t.Fatalf("preserving save: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(saved), ph("ISSUE332_UNSET_TOKEN")) {
		t.Errorf("unset placeholder was blanked by the save round-trip: %s", saved)
	}
}

// TestMCPSavePlainStructUnchanged: a config that never went through the
// preserving loader (no sentinels — e.g. freshly constructed) saves
// exactly like SaveMCPConfig.
func TestMCPSavePlainStructUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_servers.json5")
	cfg := &MCPServersConfig{Servers: []mcp.ServerConfig{
		{Name: "plain", Type: "stdio", Command: []string{"run"}, Headers: map[string]string{"X": "literal"}},
	}}
	if err := SaveMCPConfigPlaceholderPreserving(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(got.Servers) != 1 || got.Servers[0].Headers["X"] != "literal" {
		t.Errorf("round-trip changed the config: %+v", got.Servers)
	}
}

// TestMCPSaveMissingFileNoSentinels: preserving save of a plain struct to
// a nonexistent path just writes it (nothing to preserve).
func TestMCPSaveMissingFileNoSentinels(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new_mcp_servers.json5")
	cfg := &MCPServersConfig{Servers: []mcp.ServerConfig{{Name: "n", Type: "stdio", Command: []string{"x"}}}}
	if err := SaveMCPConfigPlaceholderPreserving(path, cfg); err != nil {
		t.Fatalf("save to missing path: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file not created: %v", err)
	}
}

// TestSentinelCollisionResistance: user values with JSON escapes and a
// hand-typed sentinel lookalike must survive the round-trip verbatim.
func TestSentinelCollisionResistance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_servers.json5")
	lookalike := sentinelPrefix + "notbase64!!" + sentinelSuffix
	raw := fmt.Sprintf(`{"servers":[{"name":"s","type":"http","url":"https://x","headers":{"X-A":"a\"b\\c%sd","X-B":%q}}]}`,
		ph("TOK_A_B"), lookalike)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadMCPConfigPlaceholderPreserving(path)
	if err != nil {
		t.Fatalf("preserving load: %v", err)
	}
	if err := SaveMCPConfigPlaceholderPreserving(path, cfg); err != nil {
		t.Fatalf("preserving save: %v", err)
	}
	raw2, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	s := string(raw2)
	if !strings.Contains(s, ph("TOK_A_B")) {
		t.Errorf("placeholder inside escaped value lost: %s", s)
	}
	// The lookalike carries no '$' so it was never sentinelified; it must
	// come back byte-identical, proving no false-positive rewriting.
	if !strings.Contains(s, lookalike) {
		t.Errorf("lookalike user text damaged: %s", s)
	}
	back, err := LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := back.Servers[0].Headers["X-A"]; !strings.Contains(got, "a\"b\\c") && got != `a"b\c`+ph("TOK_A_B")+`d` {
		t.Errorf("escapes damaged through round-trip: %q", got)
	}
}
