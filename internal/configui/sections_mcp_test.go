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
