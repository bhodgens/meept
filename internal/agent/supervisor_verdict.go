// Supervisor verdict types (refusal-supervisor plan, branch 01 leaf 02 —
// C-RS2 wire contract, FROZEN at docs/research/refusal-judge-contract.md
// commit 21e8059c7). Stdlib-only, no internal/llm import: branch 02's
// policy engine consumes these too, and internal/agent already imports
// internal/llm transitively — keeping the types free of llm symbols
// leaves the "own small package" escape hatch open without a cycle risk
// (import-cycle check: `go list -deps ./internal/agent` contains
// internal/llm; these declarations import only encoding/json, fmt,
// strings — verified cycle-free).
package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SupervisorCategory is the C-RS2 refusal-supervisor verdict category.
// The five string values below are FROZEN — verdict parsing accepts ONLY
// these strings; anything else is a parse error (fail-open at the
// judge-lane caller).
type SupervisorCategory string

// The five C-RS2 category values (research doc §1/§2, verbatim).
const (
	SupCatNotRefusal      SupervisorCategory = "not_refusal"
	SupCatProviderSignal  SupervisorCategory = "provider_signal"
	SupCatSoftDecline     SupervisorCategory = "soft_decline"
	SupCatPartialBoundary SupervisorCategory = "partial_boundary"
	SupCatPolicyRedirect  SupervisorCategory = "policy_redirect"
)

// isSupervisorCategory reports whether s is one of the five C-RS2
// category strings. Parse-only: never used to coerce an unknown value.
func isSupervisorCategory(s string) bool {
	switch SupervisorCategory(s) {
	case SupCatNotRefusal, SupCatProviderSignal, SupCatSoftDecline,
		SupCatPartialBoundary, SupCatPolicyRedirect:
		return true
	}
	return false
}

// supervisorVerdictWire is the C-RS2 wire shape — flat, snake_case, and
// NOTHING else on the wire (design pin A1/D3: no sanitize_* keys, no
// spans, no metadata). rationale is log-only and is deliberately NOT
// promoted onto the typed verdict the loop stores (the verdict slot
// carries category + confidence only — log lines never carry it either,
// per the branch privacy convention).
type supervisorVerdictWire struct {
	Category   string  `json:"category"`
	Confidence float64 `json:"confidence"`
	Rationale  string  `json:"rationale"`
}

// SupervisorVerdict is the typed judge verdict: the category plus the
// judge's confidence. This is what the lane returns, what the hook
// stores in the loop's turn scope, and what branch 02's policy engine
// reads via the loop accessors.
type SupervisorVerdict struct {
	Category   SupervisorCategory
	Confidence float64
}

// parseSupervisorVerdict parses one judge completion into a
// SupervisorVerdict per C-RS2. The judge may wrap the JSON object in
// markdown code fences or surrounding prose (small local models do);
// parsing extracts the FIRST balanced JSON object and then enforces the
// contract strictly:
//
//   - category must be exactly one of the five C-RS2 strings — an
//     unknown category is a parse ERROR (fail-open at the caller), never
//     a silent downgrade;
//   - confidence must be in [0, 1] — out-of-range is a parse error;
//   - rationale is accepted and dropped (log-only by contract).
//
// Garbage input (no JSON object at all) is a parse error, never a panic.
func parseSupervisorVerdict(raw string) (SupervisorVerdict, error) {
	obj, err := extractSupervisorJSON(raw)
	if err != nil {
		return SupervisorVerdict{}, err
	}
	var wire supervisorVerdictWire
	if err := json.Unmarshal(obj, &wire); err != nil {
		return SupervisorVerdict{}, fmt.Errorf("supervisor verdict json: %w", err)
	}
	if !isSupervisorCategory(wire.Category) {
		return SupervisorVerdict{}, fmt.Errorf("supervisor verdict: unknown category %q", wire.Category)
	}
	if wire.Confidence < 0 || wire.Confidence > 1 {
		return SupervisorVerdict{}, fmt.Errorf("supervisor verdict: confidence %v out of range [0,1]", wire.Confidence)
	}
	return SupervisorVerdict{
		Category:   SupervisorCategory(wire.Category),
		Confidence: wire.Confidence,
	}, nil
}

// extractSupervisorJSON pulls the first balanced top-level JSON object
// out of a raw judge completion. Handles ```json fences and prose
// wrappers; a completion with no object is an error, never a panic.
// Brace depth counting is string-aware (a quote inside a JSON string
// containing a brace cannot desync the scan).
func extractSupervisorJSON(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	start := strings.IndexByte(trimmed, '{')
	if start < 0 {
		return nil, fmt.Errorf("supervisor verdict: no JSON object in judge completion")
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(trimmed); i++ {
		c := trimmed[i]
		switch {
		case escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case c == '"':
			inString = !inString
		case inString:
			// Inside a JSON string: braces and quotes are literal.
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return []byte(trimmed[start : i+1]), nil
			}
		}
	}
	return nil, fmt.Errorf("supervisor verdict: unterminated JSON object in judge completion")
}
