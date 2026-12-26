package promotion

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
)

// Severity values for a Finding (contract C6: block | warn).
const (
	SeverityBlock = "block"
	SeverityWarn  = "warn"
)

// Rule identifiers (contract C6 rules v1).
const (
	RuleBlockedNode         = "blocked_node"
	RuleHostNotAllowed      = "host_not_allowed"
	RuleDynamicURL          = "dynamic_url"
	RuleScheduleTooFrequent = "schedule_too_frequent"
	RuleTooManyNodes        = "too_many_nodes"
	RuleCredentials         = "credentials"
)

// n8n node types the scanner inspects structurally (spec refs:
// docs/plans/n8n-spec-refs/mcp-tools-reference.md §get_workflow_details,
// workflows-api.md node shape).
const (
	nodeTypeHTTPRequest  = "n8n-nodes-base.httpRequest"
	nodeTypeSchedule_old = "n8n-nodes-base.cron"
)

// DefaultBlockedNodes is the C6 default deny-list for blocked_node.
var DefaultBlockedNodes = []string{
	"n8n-nodes-base.executeCommand",
	"n8n-nodes-base.readWriteFile",
	"n8n-nodes-base.readBinaryFile",
	"n8n-nodes-base.writeBinaryFile",
}

// DefaultMinInterval / DefaultMaxNodes are the C6 rule defaults.
const (
	DefaultMinInterval = 300 * time.Second
	DefaultMaxNodes    = 40
)

// credRef is one stripped n8n credential reference: only id and name
// survive get_workflow_details sanitization (mcp-tools-reference.md
// §get_workflow_details notes). Package-private decode target for the
// credentials rule — Node.Credentials arrives as json.RawMessage on the
// frozen C1 wire type, so no exported mirror type is needed.
type credRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Finding is one scanner result (contract C6). Fields are plain strings so
// findings render directly into plan text without nested structure.
type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // SeverityBlock | SeverityWarn
	NodeName string `json:"node_name"`
	Detail   string `json:"detail"`
}

// ScanConfig feeds the C6 rules. Zero values select defaults.
// AllowedHosts is a plain case-insensitive hostname match list; the
// special token "meept-daemon" is expanded to the daemon host by the
// caller before Scan is invoked (leaf notes: scanner stays host-name dumb).
type ScanConfig struct {
	AllowedHosts []string
	BlockedNodes []string      // nil -> DefaultBlockedNodes
	MinInterval  time.Duration // <=0 -> DefaultMinInterval
	MaxNodes     int           // <=0 -> DefaultMaxNodes
}

// Findings is a Scan result slice. (Deviation from the leaf's `func
// (f []Finding) Blocks() bool` sketch: Go forbids methods on unnamed
// slice types, so the receiver is this named type; Findings is
// assignable to/from []Finding.)
type Findings []Finding

// Blocks reports whether any finding must refuse publish (R3: publish
// refuses on ANY block finding; no per-plan override).
func (f Findings) Blocks() bool {
	for _, x := range f {
		if x.Severity == SeverityBlock {
			return true
		}
	}
	return false
}

// Scan evaluates the C6 rules over wf and returns deterministic findings,
// sorted by rule, then node name, then detail. Pure function: no I/O, no
// clock reads, no map-iteration order leakage into the output.
//
// Input is the frozen C1 wire type (*n8n.Workflow, contract C6: "parsed
// n8n workflow ... as returned by get_workflow_details"). Node.Parameters,
// Node.Credentials, Workflow.Connections and Workflow.Settings arrive as
// json.RawMessage on that type; they are decoded here permissively — an
// undecodable payload is treated as empty (missing data never invents a
// finding; the missing-URL-passes gate rule stays intact).
func Scan(wf *n8n.Workflow, cfg ScanConfig) []Finding {
	if wf == nil {
		return nil
	}
	blocked := cfg.BlockedNodes
	if blocked == nil {
		blocked = DefaultBlockedNodes
	}
	blockedSet := make(map[string]bool, len(blocked))
	for _, t := range blocked {
		blockedSet[t] = true
	}
	allowed := make(map[string]bool, len(cfg.AllowedHosts))
	for _, h := range cfg.AllowedHosts {
		allowed[strings.ToLower(strings.TrimSpace(h))] = true
	}
	minInterval := cfg.MinInterval
	if minInterval <= 0 {
		minInterval = DefaultMinInterval
	}
	maxNodes := cfg.MaxNodes
	if maxNodes <= 0 {
		maxNodes = DefaultMaxNodes
	}

	var out []Finding

	// too_many_nodes (warn): workflow-level.
	if len(wf.Nodes) > maxNodes {
		out = append(out, Finding{
			Rule:     RuleTooManyNodes,
			Severity: SeverityWarn,
			NodeName: "",
			Detail:   "workflow has " + strconv.Itoa(len(wf.Nodes)) + " nodes (max " + strconv.Itoa(maxNodes) + ")",
		})
	}

	for _, n := range wf.Nodes {
		// Parameters/Credentials arrive as RawMessage on the C1 wire
		// type; decode permissively (error -> empty, never invented).
		params := decodeParams(n.Parameters)

		// blocked_node (block): exact node-type match.
		if blockedSet[n.Type] {
			out = append(out, Finding{
				Rule:     RuleBlockedNode,
				Severity: SeverityBlock,
				NodeName: n.Name,
				Detail:   "node type " + n.Type + " is blocked by policy",
			})
		}

		// host_not_allowed / dynamic_url (block) for HTTP Request nodes.
		if n.Type == nodeTypeHTTPRequest {
			out = append(out, scanHTTPNode(n.Name, params, allowed)...)
		}

		// credentials (warn, informational): never blocks.
		if creds := decodeCredentials(n.Credentials); len(creds) > 0 {
			names := make([]string, 0, len(creds))
			for slot, c := range creds {
				name := strings.TrimSpace(c.Name)
				if name == "" {
					name = slot
				}
				names = append(names, slot+":"+name)
			}
			sort.Strings(names)
			out = append(out, Finding{
				Rule:     RuleCredentials,
				Severity: SeverityWarn,
				NodeName: n.Name,
				Detail:   "uses credentials: " + strings.Join(names, ", "),
			})
		}

		// schedule_too_frequent for schedule/cron trigger nodes.
		if isScheduleNode(n.Type) {
			out = append(out, scanScheduleNode(n.Name, params, minInterval)...)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Rule != out[j].Rule {
			return out[i].Rule < out[j].Rule
		}
		if out[i].NodeName != out[j].NodeName {
			return out[i].NodeName < out[j].NodeName
		}
		return out[i].Detail < out[j].Detail
	})
	return out
}

// decodeParams decodes a node's json.RawMessage parameters into a generic
// map. Permissive by contract: a decode error (or absent payload) yields
// an empty map — undecodable parameters are missing data, and the existing
// fail-closed/fail-open decisions on missing data are unchanged (e.g. an
// httpRequest node with no decodable url simply produces no URL finding,
// per the gate fixture).
func decodeParams(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

// decodeCredentials decodes the stripped credential map (slot -> {id,name})
// from a node's json.RawMessage. Decode errors yield nil (no finding).
func decodeCredentials(raw json.RawMessage) map[string]credRef {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]credRef
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

// scanHTTPNode implements dynamic_url (checked first, per leaf note) and
// host_not_allowed for one n8n-nodes-base.httpRequest node.
func scanHTTPNode(name string, params map[string]any, allowed map[string]bool) []Finding {
	raw, ok := params["url"].(string)
	if !ok {
		// Missing/non-string URL is missing data, not a malformed URL:
		// fail closed on the URL, never on missing data (leaf rule).
		return nil
	}
	if strings.Contains(raw, "{{") {
		// dynamic_url: the static prefix before the first template marker
		// must satisfy the allowlist; anything else fails closed.
		prefix := strings.TrimSpace(raw[:strings.Index(raw, "{{")])
		host := urlHost(prefix)
		if host != "" && allowed[strings.ToLower(host)] {
			return nil
		}
		return []Finding{{
			Rule:     RuleDynamicURL,
			Severity: SeverityBlock,
			NodeName: name,
			Detail:   "templated URL static prefix " + quoteOrEmpty(prefix) + " fails the allowed-hosts check",
		}}
	}
	if strings.TrimSpace(raw) == "" {
		return nil // missing data, not a parse failure
	}
	host := urlHost(raw)
	if host == "" {
		// url.Parse failure, missing host, or otherwise unparseable URL:
		// fail closed on the URL itself.
		return []Finding{{
			Rule:     RuleHostNotAllowed,
			Severity: SeverityBlock,
			NodeName: name,
			Detail:   "URL " + quoteOrEmpty(raw) + " could not be parsed to a host",
		}}
	}
	if !allowed[strings.ToLower(host)] {
		return []Finding{{
			Rule:     RuleHostNotAllowed,
			Severity: SeverityBlock,
			NodeName: name,
			Detail:   "host " + host + " is not in AllowedHosts",
		}}
	}
	return nil
}

// urlHost extracts the lowercase hostname from a URL string. A schemeless
// host like "api.example.com/x" is retried with https:// prepended (n8n
// treats it the same way). Returns "" when no host can be established.
func urlHost(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Host == "" && !strings.Contains(raw, "://") {
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return ""
		}
	}
	return strings.ToLower(u.Hostname())
}

func quoteOrEmpty(s string) string {
	if s == "" {
		return "(empty)"
	}
	return strconv.Quote(s)
}

// isScheduleNode matches n8n schedule trigger node types:
// n8n-nodes-base.scheduleTrigger and legacy n8n-nodes-base.cron.
func isScheduleNode(t string) bool {
	lt := strings.ToLower(t)
	if lt == nodeTypeSchedule_old {
		return true
	}
	return strings.Contains(lt, "schedule")
}

// scanScheduleNode applies schedule_too_frequent. Cron expressions are
// collected from the n8n Schedule Trigger parameter shapes: a "field":
// "cronExpression" sibling of "expression", or any string under key
// "cronExpression" (nested maps/slices traversed). Hard requirement:
// unparsable or uncertain expressions WARN, never block.
func scanScheduleNode(name string, params map[string]any, minInterval time.Duration) []Finding {
	exprs := collectCronExprs(params)
	sort.Strings(exprs) // dedupe + deterministic order
	var out []Finding
	seen := map[string]bool{}
	for _, expr := range exprs {
		if seen[expr] {
			continue
		}
		seen[expr] = true
		gap, confident := cronMinGap(expr)
		if !confident {
			out = append(out, Finding{
				Rule:     RuleScheduleTooFrequent,
				Severity: SeverityWarn,
				NodeName: name,
				Detail:   "cron expression " + strconv.Quote(expr) + " could not be confidently parsed; not blocking",
			})
			continue
		}
		if gap < minInterval {
			out = append(out, Finding{
				Rule:     RuleScheduleTooFrequent,
				Severity: SeverityBlock,
				NodeName: name,
				Detail:   "cron " + strconv.Quote(expr) + " fires every " + gap.String() + ", under the " + minInterval.String() + " minimum",
			})
		}
	}
	return out
}

// collectCronExprs walks a decoded JSON parameter tree looking for cron
// expressions. Best-effort by design (leaf note: schedule parameter shape
// varies by n8n version); anything missed simply yields no finding.
func collectCronExprs(v any) []string {
	var out []string
	switch t := v.(type) {
	case map[string]any:
		field, _ := t["field"].(string)
		if strings.EqualFold(field, "cronExpression") {
			if expr, ok := t["expression"].(string); ok && strings.TrimSpace(expr) != "" {
				out = append(out, strings.TrimSpace(expr))
			}
		}
		if expr, ok := t["cronExpression"].(string); ok && strings.TrimSpace(expr) != "" {
			out = append(out, strings.TrimSpace(expr))
		}
		for _, child := range t {
			out = append(out, collectCronExprs(child)...)
		}
	case []any:
		for _, child := range t {
			out = append(out, collectCronExprs(child)...)
		}
	}
	return out
}

var cronMacros = map[string]time.Duration{
	"@reboot":   365 * 24 * time.Hour, // fires once per boot; treat as rare
	"@yearly":   365 * 24 * time.Hour,
	"@annually": 365 * 24 * time.Hour,
	"@monthly":  28 * 24 * time.Hour,
	"@weekly":   7 * 24 * time.Hour,
	"@daily":    24 * time.Hour,
	"@midnight": 24 * time.Hour,
	"@hourly":   time.Hour,
	"@minutely": time.Minute,
	"@secondly": time.Second,
}

// cronMinGap returns the smallest gap between consecutive fires for a
// standard 5-field (minute hour dom month dow) or 6-field (leading
// seconds) cron expression, and whether that number is confident. The
// evaluator is a conservative subset: uncertain syntax, ambiguous
// day-restricted single-fire-per-day schedules, and anything unparsable
// report confident=false so the caller only ever WARNs (hard requirement:
// the rule cannot false-BLOCK on an unparsable expression).
func cronMinGap(expr string) (time.Duration, bool) {
	e := strings.ToLower(strings.TrimSpace(expr))
	if d, ok := cronMacros[e]; ok {
		return d, true
	}
	fields := strings.Fields(e)
	var secField string
	switch len(fields) {
	case 5:
		secField = "0"
	case 6:
		secField, fields = fields[0], fields[1:]
	default:
		return 0, false
	}
	minute, hour, dom, month, dow := fields[0], fields[1], fields[2], fields[3], fields[4]

	secs, ok := expandCronField(secField, 0, 59, nil)
	if !ok {
		return 0, false
	}
	mins, ok := expandCronField(minute, 0, 59, nil)
	if !ok {
		return 0, false
	}
	hours, ok := expandCronField(hour, 0, 23, nil)
	if !ok {
		return 0, false
	}
	if _, ok := expandCronField(dom, 1, 31, nil); !ok {
		return 0, false
	}
	if _, ok := expandCronField(month, 1, 12, cronMonthNames); !ok {
		return 0, false
	}
	dows, ok := expandCronField(dow, 0, 7, cronDayNames)
	if !ok {
		return 0, false
	}
	// Normalise dow 7 -> 0.
	if dows[7] {
		dows[0] = true
		delete(dows, 7)
	}
	// When both dom and dow are restricted, classic cron ORs them; the
	// combined day set is ambiguous here -> uncertain, never block.
	if !fullSet(dom, 1, 31) && !fullSet(dow, 0, 7) {
		return 0, false
	}

	// Build fire offsets (seconds within a day) for one day.
	var offsets []int
	for _, h := range sortedKeys(hours) {
		for _, m := range sortedKeys(mins) {
			for _, s := range sortedKeys(secs) {
				offsets = append(offsets, h*3600+m*60+s)
			}
		}
	}
	if len(offsets) == 0 {
		// Expression can never fire -> effectively infinite interval.
		return 366 * 24 * time.Hour, true
	}
	sort.Ints(offsets)

	// Intra-day gaps are exact: every qualifying day fires the whole
	// day pattern, so the smallest within-day gap really occurs.
	minGap := 24 * time.Hour
	for i := 1; i < len(offsets); i++ {
		if d := time.Duration(offsets[i]-offsets[i-1]) * time.Second; d < minGap {
			minGap = d
		}
	}
	// The overnight wrap gap (last fire -> first fire next day) is only
	// guaranteed reachable when every day qualifies; for day-restricted
	// schedules it may never occur, so including it could under-estimate
	// and false-BLOCK. With a single fire per day the true gap is always
	// >= 24h regardless of which days qualify.
	if len(offsets) == 1 {
		return 24 * time.Hour, true
	}
	if fullSet(dom, 1, 31) && fullSet(month, 1, 12) && fullSet(dow, 0, 7) {
		if wrap := time.Duration(86400-offsets[len(offsets)-1]+offsets[0]) * time.Second; wrap < minGap {
			minGap = wrap
		}
	}
	return minGap, true
}

func fullSet(field string, lo, hi int) bool {
	if strings.TrimSpace(field) == "*" {
		return true
	}
	set, ok := expandCronField(field, lo, hi, nil)
	if !ok || len(set) != hi-lo+1 {
		return false
	}
	return true
}

var cronMonthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var cronDayNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// expandCronField expands a cron field into a value set. Supports "*",
// "*/k", "a", "a-b", "a/k", "a-b/k", and comma lists of those, plus
// name aliases. Anything else reports ok=false (uncertain).
func expandCronField(field string, lo, hi int, names map[string]int) (map[int]bool, bool) {
	set := map[int]bool{}
	for _, part := range strings.Split(strings.TrimSpace(field), ",") {
		if part == "" {
			return nil, false
		}
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			s, err := strconv.Atoi(part[i+1:])
			if err != nil || s < 1 {
				return nil, false
			}
			step = s
			part = part[:i]
		}
		var start, end int
		switch {
		case part == "*":
			start, end = lo, hi
		default:
			// "a" or "a-b"; end reuses step syntax when "a-b/k" was split.
			if i := strings.Index(part, "-"); i > 0 {
				a, err1 := cronValue(part[:i], names)
				b, err2 := cronValue(part[i+1:], names)
				if err1 != nil || err2 != nil {
					return nil, false
				}
				start, end = a, b
			} else {
				v, err := cronValue(part, names)
				if err != nil {
					return nil, false
				}
				if step != 1 {
					// "a/k" means a, a+k, ... to hi.
					start, end = v, hi
				} else {
					start, end = v, v
				}
			}
		}
		if start < lo || end > hi || start > end {
			return nil, false
		}
		for v := start; v <= end; v += step {
			set[v] = true
		}
	}
	if len(set) == 0 {
		return nil, false
	}
	return set, true
}

func cronValue(s string, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, nil
		}
	}
	return strconv.Atoi(s)
}

func sortedKeys(m map[int]bool) []int {
	ks := make([]int, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	return ks
}
