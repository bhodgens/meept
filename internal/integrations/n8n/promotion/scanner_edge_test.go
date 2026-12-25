package promotion

// scanner_edge_test.go — rebuilt leaf-04 edge battery (the original rich
// table was overwritten by the leaf-00T gate file; this restores it,
// aligned to the C6 input type *n8n.Workflow). Complements scanner_test.go
// without repeating its frozen decision matrix: cron matrix incl. minute
// lists, legacy cron node type, nested rules arrays, schemeless hosts,
// case-insensitive allowlists, undecodable RawMessage payloads,
// nil/empty workflows, credentials warn shape, and determinism.

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
)

// wf1 wraps nodes into the C6 input.
func wf1(nodes ...n8n.Node) *n8n.Workflow {
	return &n8n.Workflow{ID: "wf-edge", Nodes: nodes}
}

// TestScanEdgeCronMatrix is the 20-case cron block/warn/pass matrix over the
// conservative evaluator (unparsable -> warn, never block).
func TestScanEdgeCronMatrix(t *testing.T) {
	cases := []struct {
		expr      string
		wantBlock bool
		wantWarn  bool
	}{
		{"*/1 * * * *", true, false},   // every minute
		{"*/4 * * * *", true, false},   // every 4 min < 300s
		{"*/5 * * * *", false, false},  // exactly 300s: not < min -> pass
		{"*/10 * * * *", false, false}, // 10 min passes
		{"*/2 * * * *", true, false},   // 2 min blocks
		{"0,1,2 * * * *", true, false}, // minute list: 1-min gaps
		{"0,30 * * * *", false, false}, // minute list: 30-min gaps
		{"0 * * * *", false, false},    // hourly
		{"0 0 * * *", false, false},    // daily midnight
		{"0 0,12 * * *", false, false}, // twice daily, 12h apart
		{"30 8 * * 1-5", false, false}, // weekday 8:30, one fire/day
		{"* * * * *", true, false},     // every minute explicit star
		{"59 * * * *", false, false},   // hourly at :59
		{"0 0 1 * *", false, false},    // monthly — day-restricted, 1 fire/day min
		{"bogus", false, true},         // unparsable -> warn
		{"* * *", false, true},         // 3 fields: unparsable -> warn
		{"* * * * * *", true, false},   // 6-field all-star: fires every second
		{"0 0 * * 7", false, false},    // dow 7 -> Sunday, daily
		{"*/1 * * * * ", true, false},  // trailing space tolerated
		{"@hourly", false, false},      // macro: 1h passes
		{"@daily", false, false},       // macro: 24h passes
		{"@minutely", true, false},     // macro: 60s blocks
		{"0 0 * * */2", false, false},  // every-other-dow midnight: 24h min gap
	}
	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			node := n8n.Node{
				Name:       "Sched",
				Type:       "n8n-nodes-base.scheduleTrigger",
				Parameters: json.RawMessage(`{"rule":{"interval":[{"field":"cronExpression","expression":"` + tc.expr + `"}]}}`),
			}
			fs := findRule(Scan(wf1(node), ScanConfig{}), RuleScheduleTooFrequent)
			if tc.wantBlock {
				if len(fs) != 1 || fs[0].Severity != SeverityBlock {
					t.Errorf("cron %q: findings = %+v, want 1 block", tc.expr, fs)
				}
				return
			}
			if tc.wantWarn {
				if len(fs) != 1 || fs[0].Severity != SeverityWarn {
					t.Errorf("cron %q: findings = %+v, want 1 warn (never block)", tc.expr, fs)
				}
				return
			}
			if len(fs) != 0 {
				t.Errorf("cron %q: unexpected findings %+v", tc.expr, fs)
			}
		})
	}
}

// TestScanEdgeSixFieldSeconds verifies the 6-field (leading seconds)
// variant: 6 fields parse with seconds honored.
func TestScanEdgeSixFieldSeconds(t *testing.T) {
	cases := []struct {
		expr      string
		wantBlock bool
	}{
		{"0 */2 * * * *", true},  // every 2 min (sec-led)
		{"30 0 * * * *", false},  // hourly at :00:30
		{"*/10 * * * * *", true}, // every 10s
	}
	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			node := n8n.Node{
				Name:       "Sched6",
				Type:       "n8n-nodes-base.scheduleTrigger",
				Parameters: json.RawMessage(`{"cronExpression":"` + tc.expr + `"}`),
			}
			fs := findRule(Scan(wf1(node), ScanConfig{}), RuleScheduleTooFrequent)
			if tc.wantBlock && (len(fs) != 1 || fs[0].Severity != SeverityBlock) {
				t.Errorf("6-field cron %q: want block, got %+v", tc.expr, fs)
			}
			if !tc.wantBlock && len(fs) != 0 {
				t.Errorf("6-field cron %q: want pass, got %+v", tc.expr, fs)
			}
		})
	}
}

// TestScanEdgeLegacyCronNodeType checks n8n-nodes-base.cron (legacy type)
// is still treated as a schedule node.
func TestScanEdgeLegacyCronNodeType(t *testing.T) {
	node := n8n.Node{
		Name:       "Legacy",
		Type:       "n8n-nodes-base.cron",
		Parameters: json.RawMessage(`{"cronExpression":"*/1 * * * *"}`),
	}
	fs := Scan(wf1(node), ScanConfig{})
	hits := findRule(fs, RuleScheduleTooFrequent)
	if len(hits) != 1 || hits[0].Severity != SeverityBlock {
		t.Errorf("legacy cron node: findings = %+v, want 1 block", fs)
	}
}

// TestScanEdgeNestedRulesArray exercises cron expressions buried at
// arbitrary depth in the parameter tree (rules arrays, nested objects).
func TestScanEdgeNestedRulesArray(t *testing.T) {
	node := n8n.Node{
		Name: "Deep",
		Type: "n8n-nodes-base.scheduleTrigger",
		Parameters: json.RawMessage(`{"rules":[
			{"actions":[{"interval":[{"field":"cronExpression","expression":"*/1 * * * *"}]}]},
			{"interval":[{"field":"cronExpression","expression":"0 0 * * *"}]}
		]}`),
	}
	fs := findRule(Scan(wf1(node), ScanConfig{}), RuleScheduleTooFrequent)
	if len(fs) != 1 || fs[0].Severity != SeverityBlock {
		t.Errorf("nested rules array: findings = %+v, want exactly the fast cron blocked", fs)
	}
}

// TestScanEdgeDedupesIdenticalCrons: same expression reached via two paths
// produces one finding.
func TestScanEdgeDedupesIdenticalCrons(t *testing.T) {
	node := n8n.Node{
		Name: "Dup",
		Type: "n8n-nodes-base.scheduleTrigger",
		Parameters: json.RawMessage(`{"cronExpression":"*/1 * * * *",
			"rule":{"interval":[{"field":"cronExpression","expression":"*/1 * * * *"}]}}`),
	}
	fs := findRule(Scan(wf1(node), ScanConfig{}), RuleScheduleTooFrequent)
	if len(fs) != 1 {
		t.Errorf("duplicate cron expressions produced %d findings, want 1: %+v", len(fs), fs)
	}
}

// TestScanEdgeSchemelessHost: n8n accepts bare "api.example.com/x"; the
// scanner retries with https:// and matches the allowlist.
func TestScanEdgeSchemelessHost(t *testing.T) {
	pass := n8n.Node{Name: "A", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{"url":"good.example/api"}`)}
	if fs := findRule(Scan(wf1(pass), ScanConfig{AllowedHosts: []string{"good.example"}}), RuleHostNotAllowed); len(fs) != 0 {
		t.Errorf("schemeless allowed host blocked: %+v", fs)
	}
	block := n8n.Node{Name: "B", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{"url":"evil.example/api"}`)}
	fs := findRule(Scan(wf1(block), ScanConfig{AllowedHosts: []string{"good.example"}}), RuleHostNotAllowed)
	if len(fs) != 1 || fs[0].Severity != SeverityBlock {
		t.Errorf("schemeless unknown host not blocked: %+v", fs)
	}
}

// TestScanEdgeHostCaseInsensitive: allowlist and URL host both fold case.
func TestScanEdgeHostCaseInsensitive(t *testing.T) {
	node := n8n.Node{Name: "C", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{"url":"https://GOOD.Example:443/Api"}`)}
	fs := findRule(Scan(wf1(node), ScanConfig{AllowedHosts: []string{"good.example"}}), RuleHostNotAllowed)
	if len(fs) != 0 {
		t.Errorf("case-insensitive host match failed: %+v", fs)
	}
	// allowlist entry with wrong case still allows
	fs = findRule(Scan(wf1(node), ScanConfig{AllowedHosts: []string{"Good.Example"}}), RuleHostNotAllowed)
	if len(fs) != 0 {
		t.Errorf("allowlist case-fold failed: %+v", fs)
	}
}

// TestScanEdgeUndecodableRawMessage: garbage Parameters/Credentials
// payloads decode to empty -> no invented findings, no panic.
func TestScanEdgeUndecodableRawMessage(t *testing.T) {
	http := n8n.Node{Name: "Garbage", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{not json`), Credentials: json.RawMessage(`[1,2,3]`)}
	sched := n8n.Node{Name: "Garbage2", Type: "n8n-nodes-base.scheduleTrigger",
		Parameters: json.RawMessage(`"just a string"`)}
	fs := Scan(wf1(http, sched), ScanConfig{AllowedHosts: []string{"good.example"}})
	if len(fs) != 0 {
		t.Errorf("undecodable payloads invented findings: %+v", fs)
	}
}

// TestScanEdgeNilAndEmptyWorkflow: nil input and empty node list are safe.
func TestScanEdgeNilAndEmptyWorkflow(t *testing.T) {
	if fs := Scan(nil, ScanConfig{}); fs != nil {
		t.Errorf("Scan(nil) = %+v, want nil", fs)
	}
	if fs := Scan(&n8n.Workflow{ID: "empty"}, ScanConfig{}); len(fs) != 0 {
		t.Errorf("empty workflow produced findings: %+v", fs)
	}
	if fs := Scan(&n8n.Workflow{ID: "empty", Nodes: []n8n.Node{}}, ScanConfig{}); len(fs) != 0 {
		t.Errorf("no-node workflow produced findings: %+v", fs)
	}
}

// TestScanEdgeCredentialsWarn: decoded slot:name pairs, sorted, warn-only.
// Blank name falls back to the slot key (C6 informational rule).
func TestScanEdgeCredentialsWarn(t *testing.T) {
	node := n8n.Node{
		Name:        "Fetch",
		Type:        "n8n-nodes-base.notion",
		Credentials: json.RawMessage(`{"notionApi":{"id":"c2","name":"Zeta"},"httpBasicAuth":{"id":"c1","name":""}}`),
	}
	fs := findRule(Scan(wf1(node), ScanConfig{}), RuleCredentials)
	if len(fs) != 1 {
		t.Fatalf("credentials findings = %d, want 1: %+v", len(fs), fs)
	}
	if fs[0].Severity != SeverityWarn {
		t.Errorf("credentials severity = %q, want warn", fs[0].Severity)
	}
	// sorted by slot: httpBasicAuth before notionApi; blank name -> slot.
	want := "uses credentials: httpBasicAuth:httpBasicAuth, notionApi:Zeta"
	if fs[0].Detail != want {
		t.Errorf("credentials detail = %q, want %q", fs[0].Detail, want)
	}
	if Findings(fs).Blocks() {
		t.Error("credentials-only findings must not block")
	}
}

// TestScanEdgeDynamicURLOrdering: a templated URL with an unknown prefix
// reports dynamic_url (not host_not_allowed), pinning rule precedence.
func TestScanEdgeDynamicURLOrdering(t *testing.T) {
	node := n8n.Node{Name: "T", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{"url":"https://evil.example/{{x}}"}`)}
	fs := Scan(wf1(node), ScanConfig{AllowedHosts: []string{"good.example"}})
	if len(findRule(fs, RuleDynamicURL)) != 1 {
		t.Errorf("want 1 dynamic_url finding, got %+v", fs)
	}
	if len(findRule(fs, RuleHostNotAllowed)) != 0 {
		t.Errorf("dynamic_url node also emitted host_not_allowed: %+v", fs)
	}
}

// TestScanEdgeMissingURLPasses: gate-fixture behavior — an httpRequest
// node with no url key produces no URL findings (missing data, not
// malformed data).
func TestScanEdgeMissingURLPasses(t *testing.T) {
	node := n8n.Node{Name: "NoURL", Type: nodeTypeHTTPRequest,
		Parameters: json.RawMessage(`{"method":"GET"}`)}
	fs := Scan(wf1(node), ScanConfig{})
	if anyBlock(fs) {
		t.Errorf("missing-url node blocked: %+v", fs)
	}
}

// TestScanEdgeFindingsBlocks: the publish-refusal predicate over mixed
// severities.
func TestScanEdgeFindingsBlocks(t *testing.T) {
	if (Findings{{Severity: SeverityWarn}}).Blocks() {
		t.Error("warn-only findings block")
	}
	if !(Findings{{Severity: SeverityWarn}, {Severity: SeverityBlock}}).Blocks() {
		t.Error("mixed findings do not block")
	}
	if (Findings{}).Blocks() {
		t.Error("empty findings block")
	}
}

// TestScanEdgeDeterminism: identical input run twice yields identical,
// sorted output (no map-iteration leakage, no clock reads).
func TestScanEdgeDeterminism(t *testing.T) {
	nodes := []n8n.Node{
		{Name: "Zeta", Type: "n8n-nodes-base.executeCommand",
			Credentials: json.RawMessage(`{"b":{"name":"B"},"a":{"name":"A"}}`)},
		{Name: "Alpha", Type: nodeTypeHTTPRequest,
			Parameters: json.RawMessage(`{"url":"https://evil.example/x"}`)},
		{Name: "Mid", Type: "n8n-nodes-base.scheduleTrigger",
			Parameters: json.RawMessage(`{"rule":{"interval":[
				{"field":"cronExpression","expression":"*/1 * * * *"},
				{"field":"cronExpression","expression":"*/2 * * * *"}]}}`)},
		{Name: "Beta", Type: nodeTypeHTTPRequest,
			Parameters: json.RawMessage(`{"url":"https://evil.example/{{y}}"}`)},
	}
	cfg := ScanConfig{AllowedHosts: []string{"good.example"}, MinInterval: 300 * time.Second, MaxNodes: 1}
	first := Scan(wf1(nodes...), cfg)
	for i := 0; i < 25; i++ {
		again := Scan(wf1(nodes...), cfg)
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs:\n first=%+v\n again=%+v", i, first, again)
		}
	}
	// output is sorted by rule, then node, then detail
	sorted := append([]Finding(nil), first...)
	for i := 1; i < len(sorted); i++ {
		a, b := sorted[i-1], sorted[i]
		less := a.Rule < b.Rule ||
			(a.Rule == b.Rule && (a.NodeName < b.NodeName ||
				(a.NodeName == b.NodeName && a.Detail <= b.Detail)))
		if !less {
			t.Errorf("output not sorted at %d: %+v vs %+v", i, a, b)
		}
	}
}
