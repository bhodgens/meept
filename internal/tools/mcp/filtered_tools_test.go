package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// newFilterTestClient builds a connected Client with the given short tool
// names injected directly (white-box, mirroring the manager_stats_test.go
// pattern of avoiding a real subprocess) and the given server policy.
func newFilterTestClient(t *testing.T, name string, shortTools []string, f toolFilter) *Client {
	t.Helper()
	mt := newMockTransport()
	if err := mt.Start(context.Background()); err != nil {
		t.Fatalf("mock transport start: %v", err)
	}
	client := NewClient(name, mt, quietLogger())
	tools := make([]ToolInfo, 0, len(shortTools))
	for _, tn := range shortTools {
		tools = append(tools, ToolInfo{Name: tn, Description: "tool " + tn})
	}
	client.mu.Lock()
	client.tools = tools
	client.mu.Unlock()
	client.connected.Store(true)
	client.SetToolFilter(f)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestToolFilterSemantics pins the pure predicate: empty allow = all;
// deny always subtracts; deny wins over allow.
func TestToolFilterSemantics(t *testing.T) {
	allowAll := toolFilter{}
	if !allowAll.allows("anything") || allowAll.isEmpty() == false {
		t.Fatal("zero-value filter must allow everything")
	}

	allow := toolFilter{allowed: []string{"a", "b"}}
	if !allow.allows("a") || allow.allows("c") {
		t.Errorf("allowlist {a,b}: allows(a)=%v allows(c)=%v, want true/false", allow.allows("a"), allow.allows("c"))
	}

	deny := toolFilter{denied: []string{"x"}}
	if deny.allows("x") || !deny.allows("y") {
		t.Errorf("denylist {x}: allows(x)=%v allows(y)=%v, want false/true", deny.allows("x"), deny.allows("y"))
	}

	both := toolFilter{allowed: []string{"x", "y"}, denied: []string{"x"}}
	if both.allows("x") {
		t.Error("deny must win over allow: x present in both lists was allowed")
	}
	if !both.allows("y") {
		t.Error("y allowed and not denied should pass")
	}
	if deny.isEmpty() || both.isEmpty() {
		t.Error("isEmpty wrong for non-empty filters")
	}
}

// TestAllLLMDefinitions_AppliedPolicy: allowed-only case, deny case,
// deny+allow interaction, and unfiltered server unchanged — through the
// real Manager.AllLLMDefinitions / AllTools visibility path.
func TestAllLLMDefinitions_AppliedPolicy(t *testing.T) {
	all := []string{"search_workflows", "execute_workflow", "publish_workflow", "update_workflow"}

	t.Run("allowed_only", func(t *testing.T) {
		m := NewManager(quietLogger())
		defer m.StopAll()
		m.mu.Lock()
		m.clients["srv"] = newFilterTestClient(t, "srv", all,
			toolFilter{allowed: []string{"search_workflows", "execute_workflow"}})
		m.mu.Unlock()

		defs := m.AllLLMDefinitions()
		if len(defs) != 2 {
			t.Fatalf("visible defs = %d, want 2 (%v)", len(defs), defNames(defs))
		}
		for _, d := range defs {
			if !strings.HasSuffix(d.Function.Name, "search_workflows") && !strings.HasSuffix(d.Function.Name, "execute_workflow") {
				t.Errorf("unexpected visible tool %q", d.Function.Name)
			}
		}
		tools := m.AllTools()
		if len(tools) != 2 {
			t.Errorf("AllTools = %d, want 2", len(tools))
		}
	})

	t.Run("deny_case", func(t *testing.T) {
		m := NewManager(quietLogger())
		defer m.StopAll()
		m.mu.Lock()
		m.clients["srv"] = newFilterTestClient(t, "srv", all,
			toolFilter{denied: []string{"publish_workflow", "update_workflow"}})
		m.mu.Unlock()

		defs := m.AllLLMDefinitions()
		if len(defs) != 2 {
			t.Fatalf("visible defs = %d, want 2 (%v)", len(defs), defNames(defs))
		}
		for _, d := range defs {
			if strings.Contains(d.Function.Name, "publish") || strings.Contains(d.Function.Name, "update") {
				t.Errorf("denied tool visible: %q", d.Function.Name)
			}
		}
	})

	t.Run("deny_wins_over_allow", func(t *testing.T) {
		m := NewManager(quietLogger())
		defer m.StopAll()
		m.mu.Lock()
		m.clients["srv"] = newFilterTestClient(t, "srv", all,
			toolFilter{allowed: []string{"search_workflows", "publish_workflow"},
				denied: []string{"publish_workflow"}})
		m.mu.Unlock()

		defs := m.AllLLMDefinitions()
		if len(defs) != 1 || defs[0].Function.Name != "srv.search_workflows" {
			t.Fatalf("visible defs = %v, want only srv.search_workflows", defNames(defs))
		}
	})

	t.Run("unfiltered_unchanged", func(t *testing.T) {
		m := NewManager(quietLogger())
		defer m.StopAll()
		m.mu.Lock()
		m.clients["srv"] = newFilterTestClient(t, "srv", all, toolFilter{})
		m.mu.Unlock()

		if defs := m.AllLLMDefinitions(); len(defs) != len(all) {
			t.Errorf("unfiltered server: visible defs = %d, want %d", len(defs), len(all))
		}
	})
}

// TestCallTool_FilteredByServerPolicy: execution gate rejects a denied
// tool with the policy error surfaced as an ordinary MCP error result
// (nil Go error, Success=false), and the message names the filter.
func TestCallTool_FilteredByServerPolicy(t *testing.T) {
	m := NewManager(quietLogger())
	defer m.StopAll()
	client := newFilterTestClient(t, "srv", []string{"read_tool", "publish_workflow"},
		toolFilter{denied: []string{"publish_workflow"}})
	mt := client.transport.(*mockTransport)
	mt.sendResponse = []byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}],"isError":false}}`)

	m.mu.Lock()
	m.clients["srv"] = client
	m.stats["srv"] = &ServerStats{State: StateActive}
	m.mu.Unlock()

	res, err := m.CallTool(context.Background(), "srv.publish_workflow", nil)
	if err != nil {
		t.Fatalf("CallTool returned Go error %v, want nil (fail-open error result)", err)
	}
	if res == nil || res.Success {
		t.Fatalf("filtered call: result = %+v, want Success=false error result", res)
	}
	if !strings.Contains(res.Error, "filtered by server policy") {
		t.Errorf("refusal message = %q, want it to contain %q", res.Error, "filtered by server policy")
	}
	if !strings.Contains(res.Error, "publish_workflow") || !strings.Contains(res.Error, "srv") {
		t.Errorf("refusal message should name tool and server: %q", res.Error)
	}
	// The refusal happens BEFORE dispatch: no tool/call hit the transport.
	// (Requests counter must not have been incremented by the blocked call
	// path beyond the initial stats entry.)
	m.mu.RLock()
	reqs := m.stats["srv"].Requests
	m.mu.RUnlock()
	if reqs != 0 {
		t.Errorf("blocked call incremented Requests to %d, want 0 (rejection precedes dispatch accounting)", reqs)
	}

	// Allowed tool still goes through.
	res2, err := m.CallTool(context.Background(), "srv.read_tool", map[string]any{"a": 1})
	if err != nil {
		t.Fatalf("allowed CallTool error: %v", err)
	}
	if res2 == nil || !res2.Success {
		t.Fatalf("allowed call: result = %+v, want Success=true", res2)
	}
}

// TestServerConfigToolFilterRoundTrip pins the json5/json keys and
// omitempty behavior of the new fields (same style as the install_hint
// round-trip test).
func TestServerConfigToolFilterRoundTrip(t *testing.T) {
	in := `{"name":"n8n","type":"http","url":"http://x/mcp","allowed_tools":["search_workflows"],"denied_tools":["publish_workflow"]}`
	var sc ServerConfig
	if err := json.Unmarshal([]byte(in), &sc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(sc.AllowedTools) != 1 || sc.AllowedTools[0] != "search_workflows" {
		t.Errorf("AllowedTools = %v", sc.AllowedTools)
	}
	if len(sc.DeniedTools) != 1 || sc.DeniedTools[0] != "publish_workflow" {
		t.Errorf("DeniedTools = %v", sc.DeniedTools)
	}
	f := sc.toolFilter()
	if !f.allows("search_workflows") || f.allows("publish_workflow") {
		t.Errorf("filter from config: allows(search)=%v allows(publish)=%v", f.allows("search_workflows"), f.allows("publish_workflow"))
	}
	out, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"allowed_tools"`) || !strings.Contains(string(out), `"denied_tools"`) {
		t.Errorf("marshaled JSON missing keys: %s", out)
	}
	var empty ServerConfig
	emptyOut, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if strings.Contains(string(emptyOut), "allowed_tools") || strings.Contains(string(emptyOut), "denied_tools") {
		t.Errorf("empty lists must be omitted (omitempty), got: %s", emptyOut)
	}
}

func defNames(defs []llm.ToolDefinition) []string {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Function.Name)
	}
	return names
}
