// Package employeemd — export.go renders an employee definition map (the
// agents.get RPC result shape, json of employee.Employee) back into an
// EMPLOYEE.md file: YAML frontmatter plus markdown body. It is the inverse
// of Parse (md.go) and is used by `meept agents export`.
package employeemd

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Render produces an EMPLOYEE.md (YAML frontmatter + markdown body) from an
// employee definition map shaped like the agents.get RPC result (json of
// employee.Employee). Byte-compatible inverse of Parse: employeemd.Parse(
// Render(def)) reproduces the definition map for every Parse-supported key.
func Render(def map[string]any) ([]byte, error) {
	if def == nil {
		return nil, errors.New("employeemd: render: definition map is nil")
	}
	if len(def) == 0 {
		return nil, errors.New("employeemd: render: definition map is empty")
	}
	idRaw, ok := def["id"]
	if !ok {
		return nil, errors.New("employeemd: render: 'id' is required")
	}
	id, ok := idRaw.(string)
	if !ok {
		return nil, fmt.Errorf("employeemd: render: 'id' must be a string, got %T", idRaw)
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("employeemd: render: 'id' must not be blank")
	}

	// Deterministic frontmatter layout per contract C-1: id, then the
	// present scalar keys, then tools, constraints, triggers, enabled,
	// executor_agent, constitution, goals. yaml.v3 emits Go map iteration
	// order (random), so the mapping is assembled as an ordered node tree.
	pairs := make([]yamlPair, 0, len(def))
	pairs = append(pairs, yamlPair{"id", strNode(id)})
	for _, k := range []string{"name", "description", "model", "memory_scope"} {
		v, ok := def[k]
		if !ok {
			continue
		}
		n, err := valueNode(v)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, yamlPair{k, n})
	}
	if v, ok := def["tools"]; ok && v != nil {
		n, err := valueNode(v)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, yamlPair{"tools", n})
	}
	if v, ok := def["constraints"]; ok && v != nil {
		n, err := renderConstraints(v)
		if err != nil {
			return nil, err
		}
		if n != nil {
			pairs = append(pairs, yamlPair{"constraints", n})
		}
	}
	for _, k := range []string{"triggers", "enabled", "executor_agent", "constitution", "goals"} {
		v, ok := def[k]
		if !ok {
			continue
		}
		n, err := valueNode(v)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, yamlPair{k, n})
	}

	// The prompt string becomes the markdown body; never a frontmatter key.
	prompt := ""
	if v, ok := def["prompt"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("employeemd: render: 'prompt' must be a string, got %T", v)
		}
		prompt = strings.TrimSpace(s)
	}

	fm := mappingNode(pairs)
	fmBytes, err := yaml.Marshal(fm)
	if err != nil {
		return nil, fmt.Errorf("employeemd: render: marshal frontmatter: %w", err)
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fmBytes)
	buf.WriteString("---\n")
	if prompt != "" {
		buf.WriteString("\n")
		buf.WriteString(prompt)
		buf.WriteString("\n")
	}
	return buf.Bytes(), nil
}

// yamlPair is one explicit frontmatter key/value slot, preserving order.
type yamlPair struct {
	key string
	val *yaml.Node
}

// renderConstraints folds the definition's constraints map back into
// frontmatter form: the "timeout" integer-nanoseconds key becomes
// "timeout_seconds" (ns / 1e9, integer), zero-valued keys are dropped, and
// unknown keys pass through after the canonical ones. Returns nil when no
// key survives folding (the constraints block is then omitted entirely).
func renderConstraints(v any) (*yaml.Node, error) {
	cm, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("employeemd: render: constraints must be a map, got %T", v)
	}

	// Canonical (BotConstraints JSON) key -> emitted frontmatter key.
	known := []struct{ inKey, outKey string }{
		{"max_iterations", "max_iterations"},
		{"timeout", "timeout_seconds"},
		{"max_tokens_per_turn", "max_tokens_per_turn"},
		{"daily_budget_cents", "daily_budget_cents"},
		{"max_invocations_per_day", "max_invocations_per_day"},
	}

	seen := make(map[string]bool, len(known)+len(cm))
	var pairs []yamlPair
	for _, k := range known {
		raw, ok := cm[k.inKey]
		if !ok {
			continue
		}
		seen[k.inKey] = true
		if isZeroValue(raw) {
			continue
		}
		n, err := valueNode(raw)
		if err != nil {
			return nil, fmt.Errorf("employeemd: render: constraints.%s: %w", k.inKey, err)
		}
		if k.inKey == "timeout" {
			ns, ok := toInt64(raw)
			if !ok {
				return nil, fmt.Errorf("employeemd: render: constraints.timeout: not an integer nanosecond value: %T", raw)
			}
			n = intNode(ns / int64(time.Second))
		}
		pairs = append(pairs, yamlPair{k.outKey, n})
	}

	// Unknown constraint keys: pass through, zero-dropped, sorted for
	// determinism.
	rest := make([]string, 0, len(cm))
	for k := range cm {
		if seen[k] {
			continue
		}
		rest = append(rest, k)
	}
	sort.Strings(rest)
	for _, k := range rest {
		raw := cm[k]
		if isZeroValue(raw) {
			continue
		}
		n, err := valueNode(raw)
		if err != nil {
			return nil, fmt.Errorf("employeemd: render: constraints.%s: %w", k, err)
		}
		pairs = append(pairs, yamlPair{k, n})
	}

	if len(pairs) == 0 {
		return nil, nil
	}
	return mappingNode(pairs), nil
}

// valueNode converts a definition value into an ordered yaml.Node tree.
// Nested maps emit their keys sorted lexicographically so Render is
// deterministic (yaml.v3 randomises Go map iteration order).
func valueNode(v any) (*yaml.Node, error) {
	switch t := v.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case string:
		return strNode(t), nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(t)}, nil
	case int:
		return intNode(int64(t)), nil
	case int8:
		return intNode(int64(t)), nil
	case int16:
		return intNode(int64(t)), nil
	case int32:
		return intNode(int64(t)), nil
	case int64:
		return intNode(t), nil
	case uint:
		return intNode(int64(t)), nil
	case uint8:
		return intNode(int64(t)), nil
	case uint16:
		return intNode(int64(t)), nil
	case uint32:
		return intNode(int64(t)), nil
	case uint64:
		return intNode(int64(t)), nil
	case float32:
		return floatNode(strconv.FormatFloat(float64(t), 'g', -1, 32)), nil
	case float64:
		return floatNode(strconv.FormatFloat(t, 'g', -1, 64)), nil
	case time.Duration:
		return intNode(int64(t)), nil
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]yamlPair, 0, len(keys))
		for _, k := range keys {
			n, err := valueNode(t[k])
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, yamlPair{k, n})
		}
		return mappingNode(pairs), nil
	case map[string]string:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]yamlPair, 0, len(keys))
		for _, k := range keys {
			pairs = append(pairs, yamlPair{k, strNode(t[k])})
		}
		return mappingNode(pairs), nil
	case []any:
		items := make([]*yaml.Node, 0, len(t))
		for _, el := range t {
			n, err := valueNode(el)
			if err != nil {
				return nil, err
			}
			items = append(items, n)
		}
		return sequenceNode(items), nil
	case []string:
		items := make([]*yaml.Node, 0, len(t))
		for _, el := range t {
			items = append(items, strNode(el))
		}
		return sequenceNode(items), nil
	}
	// Any other scalar-ish value: let yaml.v3 encode it (single value, so
	// no map-iteration nondeterminism can leak in).
	n := &yaml.Node{}
	if err := n.Encode(v); err != nil {
		return nil, fmt.Errorf("employeemd: render: cannot encode value of type %T: %w", v, err)
	}
	return n, nil
}

func mappingNode(pairs []yamlPair) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if len(pairs) == 0 {
		n.Style = yaml.FlowStyle
	}
	for _, p := range pairs {
		n.Content = append(n.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p.key},
			p.val,
		)
	}
	return n
}

func sequenceNode(items []*yaml.Node) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}
	if len(items) == 0 {
		n.Style = yaml.FlowStyle
	}
	return n
}

func strNode(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func intNode(i int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(i, 10)}
}

func floatNode(repr string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: repr}
}

// isZeroValue reports whether a constraint value is nil or a numeric zero
// (these keys are dropped from the rendered frontmatter).
func isZeroValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case int:
		return t == 0
	case int8:
		return t == 0
	case int16:
		return t == 0
	case int32:
		return t == 0
	case int64:
		return t == 0
	case uint:
		return t == 0
	case uint8:
		return t == 0
	case uint16:
		return t == 0
	case uint32:
		return t == 0
	case uint64:
		return t == 0
	case float32:
		return t == 0
	case float64:
		return t == 0
	case time.Duration:
		return t == 0
	}
	return false
}

// toInt64 coerces integer-ish JSON/YAML decoded values to int64.
func toInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int8:
		return int64(t), true
	case int16:
		return int64(t), true
	case int32:
		return int64(t), true
	case int64:
		return t, true
	case uint:
		return int64(t), true
	case uint8:
		return int64(t), true
	case uint16:
		return int64(t), true
	case uint32:
		return int64(t), true
	case uint64:
		if t > uint64(^uint64(0)>>1) {
			return 0, false
		}
		return int64(t), true
	case float64:
		if t != float64(int64(t)) {
			return 0, false
		}
		return int64(t), true
	case float32:
		if t != float32(int64(t)) {
			return 0, false
		}
		return int64(t), true
	case time.Duration:
		return int64(t), true
	}
	return 0, false
}
