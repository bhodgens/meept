// internal/configui/sections_mcp.go
package configui

import (
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

func buildMCPServersFields() []Field {
	cfg, _ := config.LoadMCPConfigDefault()
	var servers []mcp.ServerConfig
	if cfg != nil {
		servers = cfg.Servers
	}
	return []Field{
		NewDrilldownField("servers", "mcp servers", buildMCPServerItems(servers)),
	}
}

func buildMCPServerItems(servers []mcp.ServerConfig) []DrilldownItem {
	items := make([]DrilldownItem, 0, len(servers))
	for _, s := range servers {
		serverType := s.Type
		if serverType == "" && len(s.Command) > 0 {
			serverType = "stdio"
		} else if serverType == "" && s.URL != "" {
			serverType = "http"
		}
		fields := []Field{
			NewTextField("name", "name", s.Name),
			NewSelectField("type", "type", serverType, []string{"stdio", "http"}),
			NewTextField("url", "url", s.URL),
			NewTextField("command", "command", strings.Join(s.Command, ", ")),
		}
		if len(s.Env) > 0 {
			fields = append(fields, NewMapStringStringDrilldownField("env", "env vars", "env", buildMaskedMapStringStringItems(s.Env)))
		}
		if len(s.Headers) > 0 {
			fields = append(fields, NewMapStringStringDrilldownField("headers", "headers", "headers", buildMaskedMapStringStringItems(s.Headers)))
		}
		items = append(items, DrilldownItem{Name: s.Name, Fields: fields})
	}
	return items
}

// buildMaskedMapStringStringItems renders a map drilldown like
// buildMapStringStringItems but with every VALUE replaced by "***" —
// MCP header AND env values are credential-shaped (bearer tokens, API
// keys, GITHUB_TOKEN/SLACK_BOT_TOKEN style env vars) and must not appear
// expanded in the config UI (F4-mask read-side, plan 20261224-n8n-promotion;
// env half added by bughunt 2026-12-27 A1/B-M1). KEY names stay visible.
//
// Saving is safe since #332: saveMCPServersConfig merges map drilldowns
// into the placeholder-preserving on-disk config and only takes a key's
// value from the display when the user dirtied it, so untouched masked
// entries never round-trip as literal "***".
func buildMaskedMapStringStringItems(m map[string]string) []DrilldownItem {
	masked := make(map[string]string, len(m))
	for k := range m {
		masked[k] = "***"
	}
	return buildMapStringStringItems(masked)
}
