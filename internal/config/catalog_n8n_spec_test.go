package config

// bughunt0927 B-L5: the n8n deny-list contract in catalog_test.go used to be
// a literal list transcribed from the catalog it was checking, so it could
// only detect drift with itself — a misspelled verb, a renamed server verb,
// or an entire missing family (which is exactly how B-H3 survived) all passed.
//
// These helpers derive the expectation from the vendored instance-MCP spec
// instead, so the contract fails when the catalog stops covering a spec verb.

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// n8nMutatingSections are the spec sections that hold workflow/agent
// AUTHORING verbs. Every tool heading in one of these sections must either be
// in the catalog's denied_tools or on n8nAgentSurfaceTools.
//
// Credential management, Instance context, User preferences, Skills and Data
// tables are deliberately out of this contract: they mutate data or metadata,
// not durable workflows or agents, and the deny list is scoped to the builder
// families (plan 20261224-n8n-promotion F2).
var n8nMutatingSections = map[string]bool{
	"Workflow management": true,
	"Workflow builder":    true,
	"Agent management":    true,
}

// n8nAgentSurfaceTools are the read/execute verbs the catalog must keep
// visible even though the spec files them under a mutating section. Each
// authors or publishes nothing: search/get/list/history/version reads,
// validate and probe checks, and the execute verbs (execute_workflow,
// call_agent) that run an EXISTING workflow or agent.
var n8nAgentSurfaceTools = map[string]bool{
	// Workflow management (reads + execute).
	"search_workflows":           true,
	"get_workflow_details":       true,
	"execute_workflow":           true,
	"get_workflow_history":       true,
	"get_workflow_version":       true,
	"get_workflow_versions_diff": true,
	"search_projects":            true,
	"search_folders":             true,
	"list_workflow_tags":         true,
	// Workflow builder (reads + validators; they cannot write a workflow).
	"get_workflow_sdk_reference":  true,
	"search_nodes":                true,
	"get_node_types":              true,
	"get_workflow_best_practices": true,
	"explore_node_resources":      true,
	"validate_workflow":           true,
	"validate_node_config":        true,
	// Agent management (reads + validators + execute).
	"search_agents":               true,
	"get_agent":                   true,
	"get_agent_builder_reference": true,
	"discover_agent_assets":       true,
	"validate_agent":              true,
	"call_agent":                  true,
	"verify_agent_mcp_server":     true,
	"list_agent_versions":         true,
	"list_agent_sessions":         true,
	"get_agent_session":           true,
}

// n8nSpecToolSections parses "## <section>" / "### <tool>" headings from the
// vendored instance-MCP reference and returns tool -> section.
func n8nSpecToolSections(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open n8n spec reference %s: %v", path, err)
	}
	defer func() {
		if cErr := f.Close(); cErr != nil {
			t.Logf("close %s: %v", path, cErr)
		}
	}()

	sections := make(map[string]string)
	section := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "### "):
			name := strings.TrimSpace(strings.TrimPrefix(line, "### "))
			// Tool headings are bare verb names; prose headings
			// ("Instance context resource") carry spaces and are skipped.
			if name == "" || strings.ContainsAny(name, " \t") {
				continue
			}
			sections[name] = section
		case strings.HasPrefix(line, "## "):
			section = strings.TrimSpace(strings.TrimPrefix(line, "## "))
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan n8n spec reference %s: %v", path, err)
	}
	return sections
}
