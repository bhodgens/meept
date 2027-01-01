package main

import (
	"strings"
	"testing"
)

// TestYamlScalar covers the quoting rule that keeps free-text descriptions
// parseable. Descriptions are lifted straight out of Go comments, so a comment
// containing ": " or "#" used to be emitted bare and turned the spec into
// invalid YAML (a nested mapping / a comment).
func TestYamlScalar(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain stays bare", "Memory service available", "Memory service available"},
		{"empty quotes", "", `""`},
		{"colon space quotes", "Model optionally names the model that serves THIS turn: a", `"Model optionally names the model that serves THIS turn: a"`},
		{"hash quotes", "the cache # do not touch", `"the cache # do not touch"`},
		{"inner double quote escapes", `say "hi"`, `"say \"hi\""`},
		{"backslash escapes", `C:\path`, `"C:\\path"`},
		{"newline escapes", "line one\nline two", `"line one\nline two"`},
		{"leading dash quotes", "- not a list", `"- not a list"`},
		{"trailing space quotes", "padded ", `"padded "`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := yamlScalar(tc.in); got != tc.want {
				t.Fatalf("yamlScalar(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestHandlersAndSchemasEmitNoBareColon asserts the renderer routes every
// free-text field through yamlScalar: an unquoted "key: value" nested inside a
// description line is the exact shape that broke parsing.
func TestHandlersAndSchemasEmitNoBareColon(t *testing.T) {
	info := &APIInfo{
		Title:       "t",
		Description: "platform: everything",
		Schemas: []SchemaInfo{{
			Name:        "S",
			Description: "schema: with colon",
			Properties:  []PropertyInfo{{Name: "p", Type: "string", Description: "prop: with colon"}},
		}},
		Endpoints: []EndpointInfo{{
			Method:      "GET",
			Path:        "/api/v1/x",
			Summary:     "X",
			Description: "endpoint: with colon",
			Tags:        []string{"v1"},
		}},
	}
	out := generateOpenAPI(info)
	assertQuoted(t, out, `description: "platform: everything"`)
	assertQuoted(t, out, `description: "schema: with colon"`)
	assertQuoted(t, out, `description: "prop: with colon"`)
	assertQuoted(t, out, `description: "endpoint: with colon"`)
}

func assertQuoted(t *testing.T, haystack, needle string) {
	t.Helper()
	want := strings.TrimSpace(needle)
	for _, line := range splitLines(haystack) {
		if strings.TrimSpace(line) == want {
			return
		}
	}
	t.Fatalf("want trimmed line %q in spec output, got none", want)
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// TestExtractJSONTagStripsOptions pins the JSON property-name rule: option
// suffixes must not become property names, and json:"-" is the skip marker
// (both leaked into openapi.yaml and broke generated Go SDK syntax).
func TestExtractJSONTagStripsOptions(t *testing.T) {
	cases := map[string]string{
		`json:"viewer,omitempty"`:    "viewer",
		`json:"name"`:                "name",
		`json:"-"`:                   "-",
		`json:"id,omitempty,string"`: "id",
	}
	for tag, want := range cases {
		if got := extractJSONTag(tag); got != want {
			t.Errorf("extractJSONTag(%s) = %q, want %q", tag, got, want)
		}
	}
}
