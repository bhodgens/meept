package config

import (
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tools/mcp"
)

// TestCatalogCuaDriverEntry verifies the shipped catalog parses and the
// cua-driver entry is present, disabled by default, and launches
// "cua-driver mcp" over stdio.
func TestCatalogCuaDriverEntry(t *testing.T) {
	cfg, err := LoadMCPConfig("../../config/mcp_servers.json5")
	if err != nil {
		t.Fatalf("LoadMCPConfig(catalog) failed: %v", err)
	}

	var found *mcp.ServerConfig
	for i := range cfg.Servers {
		if cfg.Servers[i].Name == "cua-driver" {
			found = &cfg.Servers[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("cua-driver entry missing from catalog (%d servers)", len(cfg.Servers))
	}

	if found.IsEnabled() {
		t.Error("cua-driver must ship enabled: false")
	}
	if got := len(found.Command); got != 2 || found.Command[0] != "cua-driver" || found.Command[1] != "mcp" {
		t.Errorf("command = %v, want [\"cua-driver\", \"mcp\"]", found.Command)
	}
	if found.Type != "" && found.Type != "stdio" {
		t.Errorf("type = %q, want stdio (or empty for default)", found.Type)
	}
	if found.Category != "automation" {
		t.Errorf("category = %q, want automation", found.Category)
	}
	if found.Description == "" {
		t.Error("description should be non-empty for TUI display")
	}
	if len(found.Env) != 0 {
		t.Errorf("env should be empty, got %v", found.Env)
	}
}

// TestCatalogObscuraEntry verifies the shipped catalog parses and the
// obscura entry is present exactly once, enabled by default, and launches
// "obscura mcp" (PATH lookup, matching the cua-driver native-binary
// pattern) over stdio in the browser category.
func TestCatalogObscuraEntry(t *testing.T) {
	cfg, err := LoadMCPConfig("../../config/mcp_servers.json5")
	if err != nil {
		t.Fatalf("LoadMCPConfig(catalog) failed: %v", err)
	}

	var found *mcp.ServerConfig
	hits := 0
	for i := range cfg.Servers {
		if cfg.Servers[i].Name == "obscura" {
			hits++
			found = &cfg.Servers[i]
		}
	}
	if found == nil {
		t.Fatalf("obscura entry missing from catalog (%d servers)", len(cfg.Servers))
	}
	if hits != 1 {
		t.Errorf("obscura entry appears %d times; server names must be unique", hits)
	}

	if !found.IsEnabled() {
		t.Error("obscura must ship enabled: true")
	}
	wantCmd := []string{"obscura", "mcp"}
	if got := found.Command; len(got) != 2 || got[0] != wantCmd[0] || got[1] != wantCmd[1] {
		t.Errorf("command = %v, want %v (bare binary name: PATH lookup, not an absolute build path)", got, wantCmd)
	}
	if found.Type != "" && found.Type != "stdio" {
		t.Errorf("type = %q, want stdio (or empty for default)", found.Type)
	}
	if found.Category != "browser" {
		t.Errorf("category = %q, want browser", found.Category)
	}
	if found.Description == "" {
		t.Error("description should be non-empty for TUI display")
	}
	if len(found.Env) != 0 {
		t.Errorf("env should be empty, got %v", found.Env)
	}
}

// TestCatalogExcelEntry verifies the shipped catalog parses and the excel
// fallback entry is present, disabled by default, and launches
// "uvx excel-mcp-server==<pinned> stdio" over stdio in the data category.
func TestCatalogExcelEntry(t *testing.T) {
	cfg, err := LoadMCPConfig("../../config/mcp_servers.json5")
	if err != nil {
		t.Fatalf("LoadMCPConfig(catalog) failed: %v", err)
	}

	var found *mcp.ServerConfig
	hits := 0
	for i := range cfg.Servers {
		if cfg.Servers[i].Name == "excel" {
			hits++
			found = &cfg.Servers[i]
		}
	}
	if found == nil {
		t.Fatalf("excel entry missing from catalog (%d servers)", len(cfg.Servers))
	}
	if hits != 1 {
		t.Errorf("excel entry appears %d times; server names must be unique", hits)
	}

	if found.IsEnabled() {
		t.Error("excel must ship enabled: false")
	}
	// Issue #166: every uvx command ships pinned. The version suffix is
	// required by mcp.ValidateVersionPin at server start.
	wantCmd := []string{"uvx", "excel-mcp-server==2.3.3", "stdio"}
	if got := found.Command; len(got) != 3 || got[0] != wantCmd[0] || got[1] != wantCmd[1] || got[2] != wantCmd[2] {
		t.Errorf("command = %v, want %v", got, wantCmd)
	}
	if found.Type != "" && found.Type != "stdio" {
		t.Errorf("type = %q, want stdio (or empty for default)", found.Type)
	}
	if found.Category != "data" {
		t.Errorf("category = %q, want data", found.Category)
	}
	if found.Description == "" {
		t.Error("description should be non-empty for TUI display")
	}
	if len(found.Env) != 0 {
		t.Errorf("env should be empty, got %v", found.Env)
	}
}

// TestCatalogN8nEntry verifies the shipped catalog parses and the n8n
// instance-MCP entry is present exactly once, ships disabled by default
// (the self-hosted instance is not provisioned/verified from a fresh
// daemon's perspective — installed-binary rule analog), is a streamable
// http entry pointed at the instance's built-in MCP endpoint, carries a
// Bearer header that references the N8N_MCP_AGENT_TOKEN env placeholder
// rather than any literal token value, and sets NO install_hint (http
// entries have no external binary dependency — TestCatalogInstallHints
// enforces that half). Field names mirror mcp.ServerConfig: name,
// enabled, category, description, type, url, headers.
func TestCatalogN8nEntry(t *testing.T) {
	cfg, err := LoadMCPConfig("../../config/mcp_servers.json5")
	if err != nil {
		t.Fatalf("LoadMCPConfig(catalog) failed: %v", err)
	}

	var found *mcp.ServerConfig
	hits := 0
	for i := range cfg.Servers {
		if cfg.Servers[i].Name == "n8n" {
			hits++
			found = &cfg.Servers[i]
		}
	}
	if found == nil {
		t.Fatalf("n8n entry missing from catalog (%d servers)", len(cfg.Servers))
	}
	if hits != 1 {
		t.Errorf("n8n entry appears %d times; server names must be unique", hits)
	}

	if found.IsEnabled() {
		t.Error("n8n must ship enabled: false (instance not provisioned yet; enablement is operator-gated per docs/workflows/external-integrations.md)")
	}
	if found.Type != "http" {
		t.Errorf("type = %q, want http (streamable HTTP JSON-RPC endpoint)", found.Type)
	}
	if found.URL != "http://localhost:5678/mcp-server/http" {
		t.Errorf("url = %q, want http://localhost:5678/mcp-server/http (n8n default local port; machine-specific hosts belong in the user tier, never the repo catalog)", found.URL)
	}
	// Issue #328: real deployments are commonly LAN-hosted, so the entry
	// must carry the per-entry SSRF knob — without allow_private the http
	// transport refuses such targets even when the operator enables the
	// entry.
	if !found.AllowPrivate {
		t.Error("n8n entry must set allow_private: true (LAN-hosted self-hosted instance; see issue #328)")
	}
	if len(found.Command) != 0 {
		t.Errorf("command should be empty for an http entry, got %v", found.Command)
	}
	auth, ok := found.Headers["Authorization"]
	if !ok {
		t.Fatalf("headers missing Authorization (got %v)", found.Headers)
	}
	// The catalog ships the placeholder form "Bearer ${N8N_MCP_AGENT_TOKEN}".
	// LoadJSON5 runs ExpandEnvVars on the raw file at load time: with the
	// var set in the process env this loads as the expanded value; unset,
	// it loads as "Bearer " (empty substitution + loader warn). Either way
	// the pin that matters holds: no token material in the repo file.
	if !strings.HasPrefix(strings.TrimSpace(auth), "Bearer") {
		t.Errorf("Authorization header = %q, want Bearer-scheme (env placeholder expanded at load time)", auth)
	}
	// Pin the repo file itself: the shipped header must reference the env
	// placeholder, never token material. Raw-file check, not loaded value —
	// ExpandEnvVars may have already substituted at load time.
	raw, readErr := os.ReadFile("../../config/mcp_servers.json5")
	if readErr != nil {
		t.Fatalf("read catalog: %v", readErr)
	}
	if !strings.Contains(string(raw), `"Bearer ${N8N_MCP_AGENT_TOKEN}"`) {
		t.Error("catalog file must ship the Authorization header as the env placeholder \"Bearer ${N8N_MCP_AGENT_TOKEN}\" — no token values in the repo")
	}
	if found.Category != "automation" {
		t.Errorf("category = %q, want automation", found.Category)
	}
	if found.Description == "" {
		t.Error("description should be non-empty for TUI display")
	}
	if !strings.Contains(found.Description, "n8n") {
		t.Errorf("description should name the n8n instance requirement, got %q", found.Description)
	}
	if found.InstallHint != "" {
		t.Errorf("http entry must not set install_hint, got %q", found.InstallHint)
	}

	// F2 regression contract (plan 20261224-n8n-promotion): the n8n catalog
	// entry hard-denies the builder family — workflow authors AND agent
	// authors — at the MCP subsystem, and no allowlist is set (the
	// read/execute family stays visible by default).
	//
	// bughunt0927 B-L5: this pin used to compare denied_tools against a
	// literal list copied out of the same catalog file, so it could only
	// detect drift with itself. A wrong verb name, a renamed server verb, or a
	// whole missing family (the B-H3 gap) passed it green. The expectation is
	// now DERIVED from the vendored instance-MCP spec: every tool the spec
	// files under a workflow/agent section must be denied unless it is on the
	// explicit agent-surface keep list below, and every denied entry must name
	// a real spec heading. A spec refresh that adds a builder verb fails this
	// test until someone classifies it.
	specPath := "../../docs/plans/n8n-spec-refs/mcp-tools-reference.md"
	sections := n8nSpecToolSections(t, specPath)
	if len(sections) < 50 {
		t.Fatalf("parsed only %d tool headings from %s — spec path or heading format drifted, so this contract would be vacuous", len(sections), specPath)
	}
	denied := make(map[string]bool, len(found.DeniedTools))
	for _, d := range found.DeniedTools {
		denied[d] = true
		if _, ok := sections[d]; !ok {
			t.Errorf("denied_tools lists %q, which is not a tool heading in %s (typo, or the server renamed the verb)", d, specPath)
		}
	}
	// The keep list is the agent surface: read + execute verbs that live in a
	// mutating section of the spec but author nothing.
	for name := range n8nAgentSurfaceTools {
		if _, ok := sections[name]; !ok {
			t.Errorf("agent-surface keep list names %q, which is not a tool heading in %s (keep list rotted)", name, specPath)
		}
		if denied[name] {
			t.Errorf("denied_tools denies %q, but it is on the agent-surface keep list (read/execute must stay visible)", name)
		}
	}
	for name, section := range sections {
		if !n8nMutatingSections[section] {
			continue
		}
		if n8nAgentSurfaceTools[name] || denied[name] {
			continue
		}
		t.Errorf("spec tool %q (%s section) is neither denied nor on the agent-surface keep list — classify it in the catalog deny list or the keep list", name, section)
	}
	if len(found.AllowedTools) != 0 {
		t.Errorf("allowed_tools should be empty (deny-list posture), got %v", found.AllowedTools)
	}
}

// TestCatalogInstallHints is the regression fence for catalog additions:
// every stdio entry must carry a non-empty install_hint (the shell command
// a user can run to install the server's missing dependency); http-transport
// entries must NOT (they have no external binary dependency).
func TestCatalogInstallHints(t *testing.T) {
	cfg, err := LoadMCPConfig("../../config/mcp_servers.json5")
	if err != nil {
		t.Fatalf("LoadMCPConfig(catalog) failed: %v", err)
	}

	stdio, http := 0, 0
	for i := range cfg.Servers {
		s := &cfg.Servers[i]
		isStdio := s.Type == "stdio" || (s.Type == "" && len(s.Command) > 0)
		switch {
		case isStdio:
			stdio++
			if s.InstallHint == "" {
				t.Errorf("stdio entry %q has empty install_hint (needed so doctor can tell the user how to install the dependency)", s.Name)
			}
		case s.Type == "http":
			http++
			if s.InstallHint != "" {
				t.Errorf("http entry %q must not set install_hint, got %q", s.Name, s.InstallHint)
			}
		default:
			t.Errorf("entry %q has unknown transport: type=%q command=%v url=%q", s.Name, s.Type, s.Command, s.URL)
		}
	}
	if stdio+http != len(cfg.Servers) {
		t.Errorf("classified %d of %d entries", stdio+http, len(cfg.Servers))
	}
	if stdio == 0 {
		t.Error("catalog has no stdio entries; TestCatalogInstallHints is vacuous")
	}
	t.Logf("install hints verified: %d stdio, %d http", stdio, http)
}
