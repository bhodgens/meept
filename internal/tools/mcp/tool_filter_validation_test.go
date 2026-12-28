package mcp

// bughunt0927 B-M2: allowed_tools/denied_tools entries are matched EXACTLY
// (slices.Contains), and .allows treats an unmatched deny entry as "allow".
// A typo (publish_worflow) or an intuitive glob (publish_*, *_agent) used to
// leave the policy silently fully open with no diagnostic anywhere. These
// pins require the load-time check to name the entry, the list, and the
// server, and require a VALID entry to stay silent.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// captureWarnLogger returns a logger that records WARN+ records into buf.
func captureWarnLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})), &buf
}

// policyClient builds a client named "n8n" advertising shortTools, with a
// warn-capturing logger. The policy is installed by the caller via
// SetToolFilter so the production wiring (SetToolFilter -> warn) is what the
// test exercises.
func policyClient(t *testing.T, shortTools []string) (*Client, *bytes.Buffer) {
	t.Helper()
	mt := newMockTransport()
	if err := mt.Start(context.Background()); err != nil {
		t.Fatalf("mock transport start: %v", err)
	}
	logger, buf := captureWarnLogger()
	c := NewClient("n8n", mt, logger)
	tools := make([]ToolInfo, 0, len(shortTools))
	for _, name := range shortTools {
		tools = append(tools, ToolInfo{Name: name, Description: "tool " + name})
	}
	c.mu.Lock()
	c.tools = tools
	c.mu.Unlock()
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Logf("client close: %v", err)
		}
	})
	return c, buf
}

// TestToolFilterPolicyIssues pins the pure inert-entry classifier.
func TestToolFilterPolicyIssues(t *testing.T) {
	available := []string{"publish_workflow", "execute_workflow", "search_workflows"}

	t.Run("typo_is_reported_with_list_and_entry", func(t *testing.T) {
		f := toolFilter{denied: []string{"publish_worflow"}}
		issues := f.policyIssues(available)
		if len(issues) != 1 {
			t.Fatalf("issues = %v, want exactly 1 for a typo'd deny entry", issues)
		}
		if issues[0].List != "denied_tools" || issues[0].Entry != "publish_worflow" || issues[0].Glob {
			t.Errorf("issue = %+v, want {denied_tools publish_worflow glob=false}", issues[0])
		}
	})

	t.Run("valid_entry_is_silent", func(t *testing.T) {
		f := toolFilter{denied: []string{"publish_workflow"}, allowed: []string{"execute_workflow"}}
		if issues := f.policyIssues(available); len(issues) != 0 {
			t.Errorf("issues = %v, want none: every entry matches an advertised tool", issues)
		}
	})

	t.Run("glob_is_reported_even_before_tools_are_known", func(t *testing.T) {
		f := toolFilter{denied: []string{"*_agent"}}
		issues := f.policyIssues(nil)
		if len(issues) != 1 || !issues[0].Glob || issues[0].Entry != "*_agent" {
			t.Fatalf("issues = %+v, want one glob issue for *_agent with no tool list yet", issues)
		}
		f = toolFilter{allowed: []string{"publish_*"}}
		issues = f.policyIssues(available)
		if len(issues) != 1 || !issues[0].Glob || issues[0].List != "allowed_tools" {
			t.Fatalf("issues = %+v, want one glob issue on allowed_tools for publish_*", issues)
		}
	})

	t.Run("blank_entry_is_reported", func(t *testing.T) {
		f := toolFilter{denied: []string{"  "}}
		if issues := f.policyIssues(available); len(issues) != 1 {
			t.Errorf("issues = %v, want one issue for a blank deny entry", issues)
		}
	})

	t.Run("duplicates_collapse_and_lists_are_distinct", func(t *testing.T) {
		f := toolFilter{denied: []string{"nope", "nope", "both_missing"}, allowed: []string{"both_missing"}}
		issues := f.policyIssues(available)
		if len(issues) != 3 {
			t.Fatalf("issues = %+v, want 3 (nope, both_missing on each list)", issues)
		}
	})

	t.Run("empty_policy_reports_nothing", func(t *testing.T) {
		if issues := (toolFilter{}).policyIssues(available); issues != nil {
			t.Errorf("issues = %v, want nil for the zero-value filter", issues)
		}
	})
}

// TestClientWarnsOnInertPolicyEntry is the wiring pin: the warning must come
// out of the production SetToolFilter path, name the entry, the list, and the
// server, and fire once per entry (not once per reconnect).
func TestClientWarnsOnInertPolicyEntry(t *testing.T) {
	c, buf := policyClient(t, []string{"publish_workflow", "execute_workflow", "search_workflows"})

	c.SetToolFilter(toolFilter{
		denied: []string{"publish_worflow", "publish_workflow"},
	})
	out := buf.String()
	if !strings.Contains(out, "publish_worflow") {
		t.Fatalf("no warning names the typo'd entry; log=%q", out)
	}
	if !strings.Contains(out, "server=n8n") || !strings.Contains(out, "list=denied_tools") {
		t.Errorf("warning must name the server and the list; log=%q", out)
	}
	if strings.Contains(out, "entry=publish_workflow") {
		t.Errorf("valid entry publish_workflow must not warn; log=%q", out)
	}

	// Re-installing the same policy (health-monitor respawn / reload) must not
	// repeat the warning.
	before := strings.Count(buf.String(), "publish_worflow")
	c.SetToolFilter(toolFilter{denied: []string{"publish_worflow", "publish_workflow"}})
	if after := strings.Count(buf.String(), "publish_worflow"); after != before {
		t.Errorf("typo warning repeated on re-install: count %d -> %d, want unchanged", before, after)
	}
}

// TestClientWarnsOnGlobPolicyEntry pins the explicit not-a-pattern message:
// the operator asked for a wildcard, the filter has no pattern syntax.
func TestClientWarnsOnGlobPolicyEntry(t *testing.T) {
	c, buf := policyClient(t, []string{"create_agent", "publish_agent"})

	c.SetToolFilter(toolFilter{denied: []string{"*_agent"}})
	out := buf.String()
	if !strings.Contains(out, "*_agent") {
		t.Fatalf("no warning names the glob entry; log=%q", out)
	}
	if !strings.Contains(out, "not a pattern") {
		t.Errorf("glob warning must state the entry is not a pattern; log=%q", out)
	}
	if !strings.Contains(out, "server=n8n") {
		t.Errorf("glob warning must name the server; log=%q", out)
	}
}
