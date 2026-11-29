package llamaswap

import (
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// Implementation unit pins (leaf 03-generator T4/T5). The frozen gate file
// (generate_test.go) pins the C2 golden shape; this file pins the two
// in-package rules the golden only exercises implicitly: the
// expandSpawnVar-matching expansion semantics and the model-ID slug rule.

// T4: ${MODEL_PATH} expansion must match internal/llm's expandSpawnVar
// semantics — the same rule ValidateAndNormalize applies before spawning a
// runtime today. Pins: ExpandMeeptPath expansion, sorted-first MODEL_PATH,
// per-key MODEL_PATH:<key>, MODEL_PATHS join, MODEL_PATHS_JSON as a real
// JSON array, and the generator-specific verbatim fallback for unresolvable
// MODEL_PATH tokens + the ${PORT} sentinel (llama-swap owns both at swap
// time). A plain env token expands via os.Getenv exactly as expandSpawnVar
// does (pinned against a controlled test variable, not the ambient env).
func TestExpandLifecycleTokens(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no user home: %v", err)
	}
	t.Setenv("LLAMASWAP_TEST_VAR", "/opt/test-var")

	lc := &llm.RuntimeLifecycleConfig{
		ModelPath:  "~/.meept/models/first.gguf",
		ModelPaths: map[string]string{"zeta": "~/.meept/models/z.gguf", "alpha": "~/.meept/models/a.gguf"},
		SpawnCommand: []string{
			"llama-server",
			"--model", "${MODEL_PATH}",
			"--specific", "${MODEL_PATH:alpha}",
			"--missing", "${MODEL_PATH:nope}",
			"--paths", "${MODEL_PATHS}",
			"--json", "${MODEL_PATHS_JSON}",
			"--port", "${PORT}",
			"--keep", "${LLAMASWAP_TEST_VAR}",
		},
	}
	got := expandLifecycleTokens(lc)
	gotJoin := strings.Join(got, " ")

	// Sorted-first MODEL_PATH: "alpha" < "default" < "zeta"; the legacy
	// model_path is synthesized under "default", so alpha wins.
	// ExpandMeeptPath with MEEPT_HOME unset == ExpandPath (~ -> real home).
	for _, tok := range got {
		if strings.Contains(tok, "~") {
			t.Errorf("token %q still carries an unexpanded ~", tok)
		}
	}
	if !strings.Contains(gotJoin, "--model "+home+"/.meept/models/a.gguf") {
		t.Errorf("MODEL_PATH not expanded to sorted-first path in: %s", gotJoin)
	}
	if !strings.Contains(gotJoin, "--specific "+home+"/.meept/models/a.gguf") {
		t.Errorf("MODEL_PATH:alpha not expanded in: %s", gotJoin)
	}
	if !strings.Contains(gotJoin, "--missing ${MODEL_PATH:nope}") {
		t.Errorf("unresolvable MODEL_PATH:<key> must stay verbatim in: %s", gotJoin)
	}
	if !strings.Contains(gotJoin, "--paths "+home+"/.meept/models/a.gguf "+home+"/.meept/models/z.gguf") {
		t.Errorf("MODEL_PATHS not the space-joined sorted list in: %s", gotJoin)
	}
	// NOTE: the legacy model_path is deliberately NOT in the list — it is
	// only synthesized under "default" when model_paths is EMPTY (the exact
	// ValidateAndNormalize rule).
	if !strings.Contains(gotJoin, `--json ["`+home+`/.meept/models/a.gguf","`+home+`/.meept/models/z.gguf"]`) {
		t.Errorf("MODEL_PATHS_JSON not the JSON array in: %s", gotJoin)
	}
	if !strings.Contains(gotJoin, "--port ${PORT}") {
		t.Errorf("the ${PORT} sentinel must never be expanded in: %s", gotJoin)
	}
	if !strings.Contains(gotJoin, "--keep /opt/test-var") {
		t.Errorf("plain env tokens must fall through to os.Getenv like expandSpawnVar: %s", gotJoin)
	}
}

// T4b: an empty ${MODEL_PATH} (no model_path/model_paths declared) stays
// verbatim rather than collapsing to an empty --model flag.
func TestExpandLifecycleTokensNoModelPathKeepsLiteral(t *testing.T) {
	lc := &llm.RuntimeLifecycleConfig{
		SpawnCommand: []string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8080"},
	}
	got := strings.Join(expandLifecycleTokens(lc), " ")
	if !strings.Contains(got, "--model ${MODEL_PATH}") {
		t.Errorf("MODEL_PATH with no declared path must stay verbatim, got: %s", got)
	}
}

// T5: the model-ID rule — provider model keys pass through; the synthetic
// "default" is replaced by the provider's declared model key when present,
// else the <providerID>-default slug; slugs are lowercase, dash-separated.
func TestModelID(t *testing.T) {
	cases := []struct {
		override, provID, key, want string
	}{
		{"", "local-gguf", "lfm-8b-gguf", "lfm-8b-gguf"},        // explicit key verbatim
		{"", "local-gguf", "default", "local-gguf-default"},     // slug fallback
		{"lfm-general", "local-gguf", "default", "lfm-general"}, // override wins on default
		{"lfm-general", "local-gguf", "explicit", "explicit"},   // override does NOT touch explicit keys
		{"", "Local GGUF", "default", "local-gguf-default"},     // slug normalizes case/spaces
		{"", "local--mlx__x", "default", "local-mlx-x-default"}, // dash runs collapse
	}
	for _, c := range cases {
		if got := modelID(c.override, c.provID, c.key); got != c.want {
			t.Errorf("modelID(%q, %q, %q) = %q, want %q", c.override, c.provID, c.key, got, c.want)
		}
	}
}
