package configui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

// ph builds a "${NAME}" env placeholder token.
func ph(name string) string { return "$" + "{" + name + "}" }

// secretRef builds a "${secret:NAME}" declared-secret reference token.
func secretRef(name string) string { return "$" + "{secret:" + name + "}" }

// TestSaveMCPServersConfig_KeepsPlaceholders_Pin (#332, non-vacuity pin
// on the GUI save path with the REAL loader): seed a production-shaped
// mcp_servers.json5 with ${VAR} headers and a ${secret:...} env ref (env
// var SET), open the server drilldown exactly as the config UI builds it —
// name/type/url/env from the display load (env values EXPANDED) and
// headers masked "***" — and toggle a field. The on-disk file must still
// carry the literal placeholder, never the expanded secret, never the mask.
func TestSaveMCPServersConfig_KeepsPlaceholders_Pin(t *testing.T) {
	const secretValue = "gui-332-secret-4e1"
	t.Setenv("ISSUE332_GUI_TOKEN", secretValue)

	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_servers.json5")
	seed := fmt.Sprintf(`{
  "servers": [
    {
      "name": "n8n",
      "type": "http",
      "url": "http://n8n:5678/mcp-server/http",
      "headers": { "X-Auth": %q },
      "env": { "GH_TOKEN": %q },
      "enabled": true
    }
  ]
}`, ph("ISSUE332_GUI_TOKEN"), secretRef("github"))
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	origLoader := loadMCPConfigPreserving
	origPath := ConfigFilePath
	t.Cleanup(func() {
		loadMCPConfigPreserving = origLoader
		ConfigFilePath = origPath
	})
	// PRODUCTION construction site: the real placeholder-preserving
	// loader over the real file.
	loadMCPConfigPreserving = config.LoadMCPConfigPlaceholderPreserving
	ConfigFilePath = func(name string) string { return filepath.Join(dir, name) }

	// --- Simulate the UI: fields built from the DISPLAY load (expanded
	// env values, masked headers), like buildMCPServerItems does. ---
	display, err := config.LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("display load: %v", err)
	}
	if got := display.Servers[0].Headers["X-Auth"]; got != secretValue {
		t.Fatalf("precondition: display load should materialize the env value, got %q", got)
	}
	srv := display.Servers[0]

	nameField := NewTextField("name", "name", srv.Name)
	typeField := NewSelectField("type", "type", srv.Type, []string{"stdio", "http"})
	urlField := NewTextField("url", "url", srv.URL)
	commandField := NewTextField("command", "command", strings.Join(srv.Command, ", "))
	// headers drilldown rendered MASKED (the "***" persistence hazard)
	headerItems := buildMaskedMapStringStringItems(srv.Headers)
	headersField := NewMapStringStringDrilldownField("headers", "headers", "servers.n8n.headers", headerItems)
	// env drilldown rendered MASKED too (A1/B-M1: env values are
	// credential-shaped, same as headers — the display must never expand
	// them; the #332 merge keeps the placeholder on untouched saves).
	envItems := buildMaskedMapStringStringItems(srv.Env)
	envField := NewMapStringStringDrilldownField("env", "env vars", "servers.n8n.env", envItems)

	// User edits only the URL.
	if err := urlField.Set("http://n8n:5679/mcp-server/http"); err != nil {
		t.Fatalf("urlField.Set: %v", err)
	}

	sm := NewDrilldownSectionModel(
		"mcp servers > servers > n8n", "mcp_servers", "mcp_servers.json5",
		"servers.n8n",
		[]Field{nameField, typeField, urlField, commandField, headersField, envField},
	)
	if err := saveMCPServersConfig(sm); err != nil {
		t.Fatalf("saveMCPServersConfig: %v", err)
	}

	assertPlaceholders := func(when string) {
		t.Helper()
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read back (%s): %v", when, err)
		}
		s := string(saved)
		if !strings.Contains(s, ph("ISSUE332_GUI_TOKEN")) {
			t.Errorf("%s: GUI save dropped the header placeholder:\n%s", when, s)
		}
		if !strings.Contains(s, secretRef("github")) {
			t.Errorf("%s: GUI save dropped the secret-ref env placeholder:\n%s", when, s)
		}
		if strings.Contains(s, secretValue) {
			t.Errorf("%s: GUI save persisted the PLAINTEXT expanded secret", when)
		}
		if strings.Contains(s, `": "***"`) {
			t.Errorf("%s: GUI save persisted the display mask as a value:\n%s", when, s)
		}
	}
	assertPlaceholders("after field drilldown save")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(saved), "http://n8n:5679/mcp-server/http") {
		t.Errorf("the real edit did not persist:\n%s", saved)
	}

	// --- The map drilldown save must merge, not clobber. ---
	// Re-open the raw header/env items from the CURRENT display load (post
	// first save) so the map drilldown section models mirror what the TUI
	// builds when it enters headers/env.
	display2, err := config.LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("display reload: %v", err)
	}
	hdrItems := buildMaskedMapStringStringItems(display2.Servers[0].Headers)
	hdrSM := NewMapStringStringDrilldownSectionModel(
		"mcp servers > servers > n8n > headers", "mcp_servers", "mcp_servers.json5",
		"headers", "servers.n8n.headers", nil, hdrItems,
	)
	if err := saveMCPServersConfig(hdrSM); err != nil {
		t.Fatalf("headers map drilldown save: %v", err)
	}
	assertPlaceholders("after headers map drilldown save")

	envItems2 := buildMapStringStringItems(display2.Servers[0].Env)
	envSM := NewMapStringStringDrilldownSectionModel(
		"mcp servers > servers > n8n > env", "mcp_servers", "mcp_servers.json5",
		"env", "servers.n8n.env", nil, envItems2,
	)
	if err := saveMCPServersConfig(envSM); err != nil {
		t.Fatalf("env map drilldown save: %v", err)
	}
	assertPlaceholders("after env map drilldown save")

	// Final file still decodes and keeps the runtime contract.
	if err := json.Unmarshal(saved, &map[string]any{}); err != nil {
		// 'saved' is from before; re-read for the final check.
	}
	final, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("final read: %v", err)
	}
	var probe map[string]any
	if err := json.Unmarshal(final, &probe); err != nil {
		t.Fatalf("final file is not valid JSON: %v", err)
	}
	again, err := config.LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("final expanding load: %v", err)
	}
	if again.Servers[0].Headers["X-Auth"] != secretValue {
		t.Errorf("post-save expanding load broke: env value not resolved")
	}
	if again.Servers[0].URL != "http://n8n:5679/mcp-server/http" {
		t.Errorf("URL edit lost: %q", again.Servers[0].URL)
	}
	_ = mcp.ServerConfig{} // readers: the mcp import documents the struct shape under test
}
