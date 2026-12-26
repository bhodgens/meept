package promotion

// scanner_test.go — gate tests for master.md C6 (leaf 00T, T3).
// Frozen rules v1 (../../master.md §C6): blocked_node (block),
// host_not_allowed (block), dynamic_url (block), schedule_too_frequent
// (block; unparseable cron -> warn), too_many_nodes (warn; > MaxNodes),
// credentials (warn, informational — sourced from the CREATE RESPONSE per
// C6, so it is not exercised here; see leaf report tension note).
//
// Input/output contract: C6 says the scanner's input is the "parsed n8n
// workflow (nodes + connections + settings, as returned by
// get_workflow_details)" — i.e. *n8n.Workflow (C1 types.go) — and the leaf
// 04 sketch freezes `func Scan(wf *n8n.Workflow, cfg ScanConfig) []Finding`.
// Severity values are the frozen strings "block" and "warn".
//
// TENSION (reported to orchestrator, do not "fix" by editing this file):
// leaf 04 shipped Scan(*WorkflowGraph, ...), a package-local mirror type,
// self-labelled "DEVIATION ... reported to orchestrator" in scanner.go.
// Per branch rules the orchestrator arbitrates against master.md.
//
// Also note: leaf 04's sketch `func (f []Finding) Blocks() bool` is not
// expressible in Go (no methods on unnamed slice types); tests below use a
// local severity helper so the FROZEN decision matrix is pinned without
// over-freezing the helper's shape.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
)

// anyBlock reports whether any finding has the frozen block severity —
// the C6 publish-refusal predicate ("Publish refuses on ANY block finding").
func anyBlock(fs []Finding) bool {
	for _, f := range fs {
		if f.Severity == "block" {
			return true
		}
	}
	return false
}

func findRule(fs []Finding, rule string) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

// httpNode builds an HTTP Request node fixture; Parameters uses the wire
// shape of get_workflow_details nodes[].parameters
// (docs/plans/n8n-spec-refs/mcp-tools-reference.md §get_workflow_details).
func httpNode(name, url string) n8n.Node {
	return n8n.Node{
		Name:       name,
		Type:       "n8n-nodes-base.httpRequest",
		Parameters: json.RawMessage(`{"url":` + jsonQuote(url) + `,"method":"POST"}`),
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// scheduleNode builds a Schedule Trigger node carrying a cron rule. The
// rules[].interval[]{field:"cronExpression",expression} shape is n8n's
// scheduleTrigger parameter layout (not frozen by C6 — C6 freezes only the
// block/warn decision, not the fixture JSON).
func scheduleNode(name, cron string) n8n.Node {
	return n8n.Node{
		Name: name,
		Type: "n8n-nodes-base.scheduleTrigger",
		Parameters: json.RawMessage(`{"rule":{"interval":[{"field":"cronExpression","expression":` +
			jsonQuote(cron) + `}]}}`),
	}
}

func setNode(name string) n8n.Node {
	return n8n.Node{Name: name, Type: "n8n-nodes-base.set"}
}

func TestScannerBlockedNodes(t *testing.T) {
	cases := []struct {
		name     string
		nodeType string
		blocked  []string // nil => rely on C6 defaults
		wantHit  bool
	}{
		{"executeCommand default-blocked", "n8n-nodes-base.executeCommand", nil, true},
		{"readWriteFile default-blocked", "n8n-nodes-base.readWriteFile", nil, true},
		{"readBinaryFile default-blocked", "n8n-nodes-base.readBinaryFile", nil, true},
		{"writeBinaryFile default-blocked", "n8n-nodes-base.writeBinaryFile", nil, true},
		{"set node passes", "n8n-nodes-base.set", nil, false},
		{"custom list blocks extra type", "n8n-nodes-base.code", []string{"n8n-nodes-base.code"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := &n8n.Workflow{
				ID:    "wf-1",
				Nodes: []n8n.Node{{Name: "N1", Type: tc.nodeType}},
			}
			cfg := ScanConfig{AllowedHosts: []string{"good.example"}}
			if tc.blocked != nil {
				cfg.BlockedNodes = tc.blocked
			}
			fs := Scan(wf, cfg)
			hits := findRule(fs, "blocked_node")
			if !tc.wantHit {
				if len(hits) != 0 {
					t.Errorf("blocked_node findings = %d, want 0 for %q", len(hits), tc.nodeType)
				}
				if anyBlock(fs) {
					t.Errorf("clean workflow yields a block finding: %+v", fs)
				}
				return
			}
			if len(hits) != 1 {
				t.Fatalf("blocked_node findings = %d, want 1 (C6)", len(hits))
			}
			if hits[0].Severity != "block" {
				t.Errorf("Severity = %q, want block (C6)", hits[0].Severity)
			}
			if hits[0].NodeName != "N1" {
				t.Errorf("NodeName = %q, want N1", hits[0].NodeName)
			}
			if hits[0].Detail == "" {
				t.Error("Detail empty; publish refuses with no reason text")
			}
			if !anyBlock(fs) {
				t.Error("block severity present but anyBlock false")
			}
		})
	}
}

func TestScannerHostNotAllowed(t *testing.T) {
	cases := []struct {
		name        string
		allowed     []string
		url         string
		wantBlocked bool
	}{
		{"allowed host passes", []string{"good.example"}, "https://good.example/api", false},
		{"unknown host blocks", []string{"good.example"}, "https://evil.example/x", true},
		{"empty allowlist blocks all", nil, "https://any.example/x", true},
		{"port stripped from host match", []string{"good.example"}, "https://good.example:8443/api", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := &n8n.Workflow{
				ID:    "wf-1",
				Nodes: []n8n.Node{httpNode("Call", tc.url)},
			}
			fs := Scan(wf, ScanConfig{AllowedHosts: tc.allowed})
			if tc.wantBlocked {
				if !anyBlock(fs) {
					t.Fatalf("no block for url %q (C6 host_not_allowed); findings %+v", tc.url, fs)
				}
				if len(findRule(fs, "host_not_allowed")) == 0 {
					t.Errorf("no host_not_allowed finding; got %+v", fs)
				}
			} else {
				if len(findRule(fs, "host_not_allowed")) != 0 {
					t.Errorf("host_not_allowed on %q, want pass; got %+v", tc.url, fs)
				}
				if anyBlock(fs) {
					t.Errorf("allowed url %q produced a block finding: %+v", tc.url, fs)
				}
			}
		})
	}
}

func TestScannerDynamicURL(t *testing.T) {
	// C6 verbatim: "dynamic_url (block): HTTP node URL contains {{ (template)
	// and the static prefix fails AllowedHosts." So: templated URL whose
	// static prefix IS allowed must NOT block; unknown prefix blocks.
	cases := []struct {
		name    string
		allowed []string
		url     string
		want    bool // want a dynamic_url block finding
	}{
		{"template on unknown host", []string{"good.example"}, "https://evil.example/{{path}}", true},
		{"template on allowed prefix", []string{"good.example"}, "https://good.example/{{path}}", false},
		{"non-templated handled by host rule", []string{"good.example"}, "https://evil.example/x", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := &n8n.Workflow{
				ID:    "wf-1",
				Nodes: []n8n.Node{httpNode("Call", tc.url)},
			}
			fs := Scan(wf, ScanConfig{AllowedHosts: tc.allowed})
			hits := findRule(fs, "dynamic_url")
			if tc.want && len(hits) == 0 {
				t.Errorf("missing dynamic_url block; got %+v", fs)
			}
			if !tc.want && len(hits) != 0 {
				t.Errorf("unexpected dynamic_url findings: %+v", hits)
			}
			for _, h := range hits {
				if h.Severity != "block" {
					t.Errorf("dynamic_url Severity = %q, want block (C6)", h.Severity)
				}
			}
		})
	}
}

func TestScannerScheduleFrequency(t *testing.T) {
	cases := []struct {
		name        string
		cron        string
		minInterval time.Duration // 0 => default 300s per C6
		wantBlock   bool
		wantWarn    bool // unparseable cron -> warn, not block (C6)
	}{
		{"every minute blocks at 300s default", "*/1 * * * *", 0, true, false},
		{"every minute blocks at explicit 300s", "*/1 * * * *", 300 * time.Second, true, false},
		{"hourly passes at 300s", "0 * * * *", 300 * time.Second, false, false},
		{"daily passes", "0 0 * * *", 0, false, false},
		{"every 10 min passes at 300s", "*/10 * * * *", 300 * time.Second, false, false},
		{"unparseable cron warns not blocks", "definitely not a cron", 300 * time.Second, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := &n8n.Workflow{
				ID:    "wf-1",
				Nodes: []n8n.Node{scheduleNode("Every", tc.cron)},
			}
			cfg := ScanConfig{AllowedHosts: []string{"good.example"}, MinInterval: tc.minInterval}
			fs := Scan(wf, cfg)
			hits := findRule(fs, "schedule_too_frequent")
			if tc.wantBlock {
				if len(hits) != 1 {
					t.Fatalf("schedule_too_frequent findings = %d, want 1: %+v", len(hits), fs)
				}
				if hits[0].Severity != "block" {
					t.Errorf("Severity = %q, want block", hits[0].Severity)
				}
				if !anyBlock(fs) {
					t.Error("no block severity on too-frequent schedule")
				}
			}
			if tc.wantWarn {
				if len(hits) != 1 {
					t.Fatalf("unparseable cron produced %d schedule findings, want 1 (warn): %+v", len(hits), fs)
				}
				if hits[0].Severity != "warn" {
					t.Errorf("unparseable cron Severity = %q, want warn (C6: warn, not block)", hits[0].Severity)
				}
				if anyBlock(fs) {
					t.Errorf("unparseable-cron warning alone blocks: %+v", fs)
				}
			}
			if !tc.wantBlock && !tc.wantWarn && len(hits) != 0 {
				t.Errorf("unexpected schedule findings: %+v", hits)
			}
		})
	}
}

func TestScannerTooManyNodes(t *testing.T) {
	// C6: > MaxNodes (default 40) -> warn. Exactly the cap passes.
	mk := func(n int) *n8n.Workflow {
		nodes := make([]n8n.Node, 0, n)
		for i := 0; i < n; i++ {
			nodes = append(nodes, setNode("N"))
		}
		return &n8n.Workflow{ID: "wf-big", Nodes: nodes}
	}

	t.Run("default cap 40: 41 nodes warns", func(t *testing.T) {
		fs := Scan(mk(41), ScanConfig{})
		hits := findRule(fs, "too_many_nodes")
		if len(hits) != 1 {
			t.Fatalf("too_many_nodes findings = %d, want 1", len(hits))
		}
		if hits[0].Severity != "warn" {
			t.Errorf("Severity = %q, want warn (C6)", hits[0].Severity)
		}
		if anyBlock(fs) {
			t.Error("warn-only node-count finding blocks publish")
		}
	})

	t.Run("at cap passes", func(t *testing.T) {
		fs := Scan(mk(40), ScanConfig{})
		if len(findRule(fs, "too_many_nodes")) != 0 {
			t.Errorf("too_many_nodes on exactly MaxNodes=40; rule is > MaxNodes")
		}
	})

	t.Run("custom cap", func(t *testing.T) {
		fs := Scan(mk(5), ScanConfig{MaxNodes: 3})
		if len(findRule(fs, "too_many_nodes")) != 1 {
			t.Errorf("custom MaxNodes=3 with 5 nodes produced no warn: %+v", fs)
		}
	})
}

func TestScannerCleanWorkflowDoesNotBlock(t *testing.T) {
	// Publish refuses on ANY block finding (C6/R3); a clean workflow must
	// yield zero block findings and only frozen severity strings.
	wf := &n8n.Workflow{
		ID: "wf-clean",
		Nodes: []n8n.Node{
			scheduleNode("Every", "0 0 * * *"),
			setNode("Set"),
			httpNode("Call", "https://good.example/api"),
		},
	}
	fs := Scan(wf, ScanConfig{AllowedHosts: []string{"good.example"}})
	if anyBlock(fs) {
		t.Errorf("clean workflow blocks: %+v", fs)
	}
	for _, f := range fs {
		if f.Severity != "block" && f.Severity != "warn" {
			t.Errorf("Severity = %q, want block|warn (C6 frozen strings)", f.Severity)
		}
	}
}
