package configui

import (
	"testing"

	"github.com/bhodgens/meept/internal/tools/mcp"
)

// TestBuildMCPServerItems_MasksHeaderValues (F4-mask read-side): the mcp
// servers section must render header VALUES as "***" — key names visible,
// token material not expanded on screen.
func TestBuildMCPServerItems_MasksHeaderValues(t *testing.T) {
	servers := []mcp.ServerConfig{
		{
			Name: "n8n",
			Type: "http",
			URL:  "http://n8n:5678/mcp-server/http",
			Headers: map[string]string{
				"Authorization": "Bearer live-token-do-not-show",
				"X-Trace":       "also-secret",
			},
		},
	}
	items := buildMCPServerItems(servers)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}

	var hdrItems []DrilldownItem
	for _, f := range items[0].Fields {
		if f.Key() == "headers" {
			df, ok := f.(*DrilldownField)
			if !ok {
				t.Fatalf("headers field is %T, want *DrilldownField", f)
			}
			hdrItems = df.Items
		}
	}
	if hdrItems == nil {
		t.Fatal("headers drilldown field missing")
	}
	if len(hdrItems) != 2 {
		t.Fatalf("header items len = %d, want 2", len(hdrItems))
	}
	byName := map[string]string{}
	for _, it := range hdrItems {
		if len(it.Fields) == 0 {
			t.Fatalf("header item %q has no value field", it.Name)
		}
		byName[it.Name] = it.Fields[0].Get()
	}
	if byName["Authorization"] != "***" {
		t.Errorf("Authorization rendered as %q, want ***", byName["Authorization"])
	}
	if byName["X-Trace"] != "***" {
		t.Errorf("X-Trace rendered as %q, want ***", byName["X-Trace"])
	}
}

// TestBuildMCPServerItems_MasksEnvValues (A1/B-M1, bughunt 2026-12-27): the
// env drilldown is the OTHER credential carrier on ServerConfig (stdio
// servers keep GITHUB_TOKEN / SLACK_BOT_TOKEN style secrets there). The
// config UI must render env VALUES as "***" exactly like headers — key
// names stay visible so operators can still see which vars exist.
func TestBuildMCPServerItems_MasksEnvValues(t *testing.T) {
	servers := []mcp.ServerConfig{
		{
			Name:    "github",
			Type:    "stdio",
			Command: []string{"npx", "-y", "@modelcontextprotocol/server-github"},
			Env: map[string]string{
				"GITHUB_TOKEN":     "ghp_live_token_do_not_show",
				"GITHUB_API_URL":   "https://api.github.com",
				"SOME_PLAIN_THING": "visible-looking-but-still-masked",
			},
		},
	}
	items := buildMCPServerItems(servers)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}

	var envItems []DrilldownItem
	for _, f := range items[0].Fields {
		if f.Key() == "env" {
			df, ok := f.(*DrilldownField)
			if !ok {
				t.Fatalf("env field is %T, want *DrilldownField", f)
			}
			envItems = df.Items
		}
	}
	if envItems == nil {
		t.Fatal("env drilldown field missing")
	}
	if len(envItems) != 3 {
		t.Fatalf("env items len = %d, want 3", len(envItems))
	}
	byName := map[string]string{}
	for _, it := range envItems {
		if len(it.Fields) == 0 {
			t.Fatalf("env item %q has no value field", it.Name)
		}
		byName[it.Name] = it.Fields[0].Get()
	}
	for _, key := range []string{"GITHUB_TOKEN", "GITHUB_API_URL", "SOME_PLAIN_THING"} {
		if byName[key] != "***" {
			t.Errorf("%s rendered as %q, want ***", key, byName[key])
		}
	}
}
