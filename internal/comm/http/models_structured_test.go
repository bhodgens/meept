package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// modelsStructuredFixture exercises comments, trailing commas, providers with
// a literal apiKey and a ${VAR} placeholder, model_aliases, llama_swap, and
// unrelated top-level keys.
const modelsStructuredFixture = `{
  // user models fixture — comments must survive structured edits
  "model": "local/default",
  "small_model": "local/small",
  "memory_model": "local/memory",
  "critic_model": "",
  "disabled_providers": ["disabled-prov"],
  "default_timeout": 45,
  "llama_swap": {
    "enabled": true,
    "port": 8099,
  },
  "unrelated_key": {
    "nested": "keep-me",
  },
  "providers": {
    "gateway": {
      "api": "openai",
      "options": {
        "baseURL": "https://gateway.example.invalid/v1",
        "apiKey": "fixture-gateway-credential-7d1c",
      },
      "models": {
        "zeta-model": { "name": "Zeta" },
        "alpha-model": { "name": "Alpha" },
      },
    },
    "envprov": {
      "api": "openai",
      "options": {
        "baseURL": "https://env.example.invalid/v1",
        "apiKey": "${MEEPT_TEST_GATEWAY_KEY}",
      },
      "models": {
        "ph-model": { "name": "Placeholder" },
      },
    },
    "disabled-prov": {
      "api": "openai",
      "options": {
        "baseURL": "http://127.0.0.1:9999/v1",
        "noAuth": true,
      },
      "models": {},
    },
  },
  "model_aliases": {
    "fast": {
      "models": ["gateway/alpha-model"],
      "timeout": 30,
      "max_fails": 2,
    },
    "keep": {
      "models": ["envprov/ph-model"],
      "timeout": 10,
      "max_fails": 1,
    },
  },
}`

// modelsStructuredProvidersBlock is the exact byte slice of the providers
// section, used to prove unaffected regions survive byte-for-byte.
var modelsStructuredProvidersBlock = func() string {
	start := strings.Index(modelsStructuredFixture, `"providers": {`)
	end := strings.Index(modelsStructuredFixture, `"model_aliases": {`)
	if start < 0 || end <= start {
		panic("fixture slice markers not found")
	}
	return modelsStructuredFixture[start:end]
}()

var modelsStructuredAllSlotKeys = []string{
	"model", "small_model", "classifier_model", "summarizer_model",
	"vision_model", "image_model", "video_model", "extract_model",
	"memory_model", "planner_model", "critic_model", "hostile_critic_model",
	"decision_model", "decision_escalation_threshold", "decision_gate_enabled",
	"decision_gate_tools", "refusal_model", "supervisor_model",
	"disabled_providers",
}

func newModelsStructuredTestServer() (*Server, *http.ServeMux) {
	s := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)
	return s, mux
}

func modelsStructuredSeed(t *testing.T, home string) string {
	t.Helper()
	path := filepath.Join(home, "models.json5")
	if err := os.WriteFile(path, []byte(modelsStructuredFixture), 0o600); err != nil {
		t.Fatalf("seed models.json5: %v", err)
	}
	return path
}

func modelsStructuredGET(t *testing.T, mux *http.ServeMux) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/models/structured", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func modelsStructuredPUT(t *testing.T, mux *http.ServeMux, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/config/models/structured", strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeModelsStructuredBody(t *testing.T, rec *httptest.ResponseRecorder) modelsStructuredResponse {
	t.Helper()
	var resp modelsStructuredResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v\nbody: %s", err, rec.Body.String())
	}
	return resp
}

func findModelsStructuredProvider(t *testing.T, resp modelsStructuredResponse, name string) modelsStructuredProvider {
	t.Helper()
	for _, p := range resp.Providers {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("provider %q missing from response providers: %+v", name, resp.Providers)
	return modelsStructuredProvider{}
}

func TestModelsStructuredGetShapeAndMasking(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("MEEPT_TEST_GATEWAY_KEY", "expanded-env-credential-55aa")
	modelsStructuredSeed(t, home)

	_, mux := newModelsStructuredTestServer()
	rec := modelsStructuredGET(t, mux)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	// Raw, expanded and masked apiKey values must never appear.
	for _, forbidden := range []string{
		"fixture-gateway-credential-7d1c",
		"expanded-env-credential-55aa",
		"${MEEPT_TEST_GATEWAY_KEY}",
		"apiKey",
	} {
		if strings.Contains(body, forbidden) {
			t.Errorf("GET body must not contain %q; body: %s", forbidden, body)
		}
	}

	// All 19 slot keys are always present, and no extras.
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	rawSlots, ok := raw["slots"].(map[string]any)
	if !ok {
		t.Fatalf("slots is %T, want object", raw["slots"])
	}
	if len(rawSlots) != len(modelsStructuredAllSlotKeys) {
		t.Errorf("slots has %d keys, want %d: %v", len(rawSlots), len(modelsStructuredAllSlotKeys), rawSlots)
	}
	for _, key := range modelsStructuredAllSlotKeys {
		if _, ok := rawSlots[key]; !ok {
			t.Errorf("slot key %q missing from GET response", key)
		}
	}
	// List slots are JSON arrays (never null).
	if tools, ok := rawSlots["decision_gate_tools"].([]any); !ok || len(tools) != 0 {
		t.Errorf("decision_gate_tools = %#v, want empty array", rawSlots["decision_gate_tools"])
	}
	if disabled, ok := rawSlots["disabled_providers"].([]any); !ok || len(disabled) != 1 || disabled[0] != "disabled-prov" {
		t.Errorf("disabled_providers = %#v, want [\"disabled-prov\"]", rawSlots["disabled_providers"])
	}

	resp := decodeModelsStructuredBody(t, rec)
	if resp.Slots.Model != "local/default" {
		t.Errorf("model = %q, want local/default", resp.Slots.Model)
	}
	if resp.Slots.SmallModel != "local/small" {
		t.Errorf("small_model = %q, want local/small", resp.Slots.SmallModel)
	}
	if resp.Slots.MemoryModel != "local/memory" {
		t.Errorf("memory_model = %q, want local/memory", resp.Slots.MemoryModel)
	}
	if resp.Slots.CriticModel != "" || resp.Slots.HostileCriticModel != "" {
		t.Errorf("critic_model=%q hostile_critic_model=%q, want empty", resp.Slots.CriticModel, resp.Slots.HostileCriticModel)
	}
	if resp.Slots.DecisionGateEnabled {
		t.Error("decision_gate_enabled = true, want false")
	}
	if resp.Slots.DecisionEscalationThreshold != 0 {
		t.Errorf("decision_escalation_threshold = %v, want 0", resp.Slots.DecisionEscalationThreshold)
	}
	if resp.Slots.DisabledProviders == nil || len(resp.Slots.DisabledProviders) != 1 || resp.Slots.DisabledProviders[0] != "disabled-prov" {
		t.Errorf("disabled_providers = %#v, want [disabled-prov]", resp.Slots.DisabledProviders)
	}

	// Aliases carry every field.
	fast, ok := resp.Aliases["fast"]
	if !ok {
		t.Fatal("alias fast missing")
	}
	if !reflect.DeepEqual(fast.Models, []string{"gateway/alpha-model"}) || fast.Timeout != 30 || fast.MaxFails != 2 {
		t.Errorf("alias fast = %+v, want models [gateway/alpha-model] timeout 30 max_fails 2", fast)
	}
	if fast.DefaultModel != "" || fast.BalancedStickyRequests || fast.PriceGroup != "" {
		t.Errorf("alias fast zero fields = %+v", fast)
	}
	if _, ok := resp.Aliases["keep"]; !ok {
		t.Error("alias keep missing")
	}
	var rawAliases map[string]any
	if a, ok := raw["aliases"].(map[string]any); !ok {
		t.Errorf("aliases is %T, want object", raw["aliases"])
	} else {
		rawAliases = a
	}
	if fastRaw, ok := rawAliases["fast"].(map[string]any); ok {
		for _, key := range []string{"models", "timeout", "max_fails", "default_model", "balanced_sticky_requests", "price_group"} {
			if _, ok := fastRaw[key]; !ok {
				t.Errorf("alias object missing key %q: %v", key, fastRaw)
			}
		}
	}

	// Providers: has_api_key bool, disabled reflected, models sorted.
	gw := findModelsStructuredProvider(t, resp, "gateway")
	if !gw.HasAPIKey {
		t.Error("gateway has_api_key = false, want true")
	}
	if gw.Disabled || gw.NoAuth {
		t.Errorf("gateway disabled=%v no_auth=%v, want false/false", gw.Disabled, gw.NoAuth)
	}
	if gw.API != "openai" || gw.BaseURL != "https://gateway.example.invalid/v1" {
		t.Errorf("gateway api=%q base_url=%q", gw.API, gw.BaseURL)
	}
	if !reflect.DeepEqual(gw.Models, []string{"alpha-model", "zeta-model"}) {
		t.Errorf("gateway models = %v, want [alpha-model zeta-model]", gw.Models)
	}
	// model_meta (issue #599): additive per-model effective metadata object
	// keyed by model id. With no tool-use config and no stored metadata these
	// gateway models have no context source.
	if gw.ModelMeta == nil {
		t.Fatal("gateway model_meta is nil, want object")
	}
	for _, id := range []string{"alpha-model", "zeta-model"} {
		mm, ok := gw.ModelMeta[id]
		if !ok {
			t.Errorf("gateway model_meta missing %q: %+v", id, gw.ModelMeta)
			continue
		}
		if mm.ContextSource != "unknown" {
			t.Errorf("gateway/%s context_source = %q, want unknown", id, mm.ContextSource)
		}
	}
	// The JSON shape carries model_meta with the three documented keys.
	var rawProviders []any
	if ps, ok := raw["providers"].([]any); ok {
		rawProviders = ps
	}
	foundGateway := false
	for _, rp := range rawProviders {
		pm, ok := rp.(map[string]any)
		if !ok || pm["name"] != "gateway" {
			continue
		}
		foundGateway = true
		metaRaw, ok := pm["model_meta"].(map[string]any)
		if !ok {
			t.Fatalf("gateway model_meta is %T, want object", pm["model_meta"])
		}
		entry, ok := metaRaw["alpha-model"].(map[string]any)
		if !ok {
			t.Fatalf("gateway model_meta.alpha-model missing: %v", metaRaw)
		}
		for _, key := range []string{"context_limit", "context_source", "max_output"} {
			if _, ok := entry[key]; !ok {
				t.Errorf("model_meta entry missing key %q: %v", key, entry)
			}
		}
	}
	if !foundGateway {
		t.Error("gateway provider missing from raw providers array")
	}

	envP := findModelsStructuredProvider(t, resp, "envprov")
	if !envP.HasAPIKey {
		t.Error("envprov has_api_key = false, want true (env var set for expansion)")
	}

	dis := findModelsStructuredProvider(t, resp, "disabled-prov")
	if !dis.Disabled {
		t.Error("disabled-prov disabled = false, want true")
	}
	if dis.HasAPIKey {
		t.Error("disabled-prov has_api_key = true, want false (noAuth provider)")
	}
	if !dis.NoAuth {
		t.Error("disabled-prov no_auth = false, want true")
	}
	if dis.Models == nil || len(dis.Models) != 0 {
		t.Errorf("disabled-prov models = %#v, want empty array", dis.Models)
	}
}

func TestModelsStructuredMissingFileCreatesOnPut(t *testing.T) {
	home := filepath.Join(t.TempDir(), "nested", "home")
	t.Setenv("MEEPT_HOME", home)
	_, mux := newModelsStructuredTestServer()

	// Missing user + bundled config: empty skeleton with 200, not 500.
	rec := modelsStructuredGET(t, mux)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET with no config files status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode skeleton: %v", err)
	}
	rawSlots, ok := raw["slots"].(map[string]any)
	if !ok {
		t.Fatalf("skeleton slots is %T, want object", raw["slots"])
	}
	if len(rawSlots) != len(modelsStructuredAllSlotKeys) {
		t.Errorf("skeleton slots has %d keys, want %d", len(rawSlots), len(modelsStructuredAllSlotKeys))
	}
	for _, key := range modelsStructuredAllSlotKeys {
		if _, ok := rawSlots[key]; !ok {
			t.Errorf("skeleton missing slot key %q", key)
		}
	}
	if _, ok := rawSlots["decision_gate_tools"].([]any); !ok {
		t.Errorf("skeleton decision_gate_tools = %#v, want []", rawSlots["decision_gate_tools"])
	}
	if _, ok := rawSlots["disabled_providers"].([]any); !ok {
		t.Errorf("skeleton disabled_providers = %#v, want []", rawSlots["disabled_providers"])
	}
	if aliases, ok := raw["aliases"].(map[string]any); !ok || len(aliases) != 0 {
		t.Errorf("skeleton aliases = %#v, want {}", raw["aliases"])
	}
	if providers, ok := raw["providers"].([]any); !ok || len(providers) != 0 {
		t.Errorf("skeleton providers = %#v, want []", raw["providers"])
	}

	// PUT with a missing user file creates it (0600) and its dir (0700).
	rec = modelsStructuredPUT(t, mux, `{"slots":{"model":"local/new-model"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	info, err := os.Stat(home)
	if err != nil {
		t.Fatalf("stat home: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("home dir mode = %#o, want 0700", got)
	}
	path := filepath.Join(home, "models.json5")
	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("stat created models.json5: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("models.json5 mode = %#o, want 0600", got)
	}
	doc, err := rawModelsDocument(path)
	if err != nil {
		t.Fatalf("parse created file: %v", err)
	}
	if doc["model"] != "local/new-model" {
		t.Errorf("created file model = %v, want local/new-model", doc["model"])
	}
	if len(doc) != 1 {
		t.Errorf("created file has keys %v, want only model", doc)
	}

	// Response is the re-read truth.
	resp := decodeModelsStructuredBody(t, rec)
	if resp.Slots.Model != "local/new-model" {
		t.Errorf("PUT response model = %q, want local/new-model", resp.Slots.Model)
	}
	rec = modelsStructuredGET(t, mux)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET after PUT status = %d, want 200", rec.Code)
	}
	if got := decodeModelsStructuredBody(t, rec); got.Slots.Model != "local/new-model" {
		t.Errorf("GET after PUT model = %q, want local/new-model", got.Slots.Model)
	}
}

func TestModelsStructuredPutSlotsPreservesDocument(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("MEEPT_TEST_GATEWAY_KEY", "expanded-env-credential-55aa")
	path := modelsStructuredSeed(t, home)

	origDoc, err := rawModelsDocument(path)
	if err != nil {
		t.Fatalf("parse original: %v", err)
	}

	_, mux := newModelsStructuredTestServer()
	rec := modelsStructuredPUT(t, mux, `{"slots":{"model":"gateway/alpha-model","decision_gate_enabled":true,"decision_escalation_threshold":0.75,"decision_gate_tools":["shell","file_write"],"disabled_providers":[]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeModelsStructuredBody(t, rec)
	if resp.Slots.Model != "gateway/alpha-model" {
		t.Errorf("model = %q, want gateway/alpha-model", resp.Slots.Model)
	}
	if !resp.Slots.DecisionGateEnabled {
		t.Error("decision_gate_enabled = false, want true")
	}
	if resp.Slots.DecisionEscalationThreshold != 0.75 {
		t.Errorf("decision_escalation_threshold = %v, want 0.75", resp.Slots.DecisionEscalationThreshold)
	}
	if !reflect.DeepEqual(resp.Slots.DecisionGateTools, []string{"shell", "file_write"}) {
		t.Errorf("decision_gate_tools = %v, want [shell file_write]", resp.Slots.DecisionGateTools)
	}
	if resp.Slots.DisabledProviders == nil || len(resp.Slots.DisabledProviders) != 0 {
		t.Errorf("disabled_providers = %#v, want []", resp.Slots.DisabledProviders)
	}
	// Untouched slots.
	if resp.Slots.SmallModel != "local/small" {
		t.Errorf("small_model = %q, want local/small", resp.Slots.SmallModel)
	}
	if resp.Slots.MemoryModel != "local/memory" {
		t.Errorf("memory_model = %q, want local/memory", resp.Slots.MemoryModel)
	}
	if _, ok := resp.Aliases["fast"]; !ok {
		t.Error("aliases changed by slots PUT")
	}
	gw := findModelsStructuredProvider(t, resp, "gateway")
	if !gw.HasAPIKey {
		t.Error("gateway api key presence lost after PUT")
	}

	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after PUT: %v", err)
	}
	after := string(afterBytes)

	// Providers, placeholders, comments and unrelated blocks survive byte-for-byte.
	if !strings.Contains(after, modelsStructuredProvidersBlock) {
		t.Errorf("providers block not preserved byte-for-byte\nwant substring:\n%s\ngot:\n%s", modelsStructuredProvidersBlock, after)
	}
	if !strings.Contains(after, `"apiKey": "${MEEPT_TEST_GATEWAY_KEY}"`) {
		t.Error("${VAR} placeholder was not preserved literally")
	}
	if strings.Contains(after, "expanded-env-credential-55aa") {
		t.Error("env-expanded credential value was written to disk")
	}
	if strings.Contains(after, "fixture-gateway-credential-7d1c") && strings.Count(after, "fixture-gateway-credential-7d1c") != 1 {
		t.Error("literal apiKey value duplicated")
	}
	if !strings.Contains(after, "// user models fixture") {
		t.Error("comment not preserved")
	}
	for _, want := range []string{`"llama_swap": {`, `"unrelated_key": {`, `"default_timeout": 45`, `"model_aliases": {`} {
		if !strings.Contains(after, want) {
			t.Errorf("document lost %s", want)
		}
	}

	afterDoc, err := rawModelsDocument(path)
	if err != nil {
		t.Fatalf("parse after PUT: %v", err)
	}
	changed := map[string]bool{
		"model":                         true,
		"decision_gate_enabled":         true,
		"decision_escalation_threshold": true,
		"decision_gate_tools":           true,
		"disabled_providers":            true,
	}
	for k, before := range origDoc {
		if changed[k] {
			continue
		}
		if !reflect.DeepEqual(before, afterDoc[k]) {
			t.Errorf("unrendered top-level key %q changed: before=%#v after=%#v", k, before, afterDoc[k])
		}
	}
	for k := range afterDoc {
		if _, existed := origDoc[k]; !existed && !changed[k] {
			t.Errorf("unexpected new top-level key %q", k)
		}
	}
}

func TestModelsStructuredPutAliasesUpsertAndDelete(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("MEEPT_TEST_GATEWAY_KEY", "expanded-env-credential-55aa")
	path := modelsStructuredSeed(t, home)

	_, mux := newModelsStructuredTestServer()
	rec := modelsStructuredPUT(t, mux, `{"aliases":{"fast":{"models":["gateway/zeta-model"],"timeout":45,"max_fails":5,"default_model":"gateway/zeta-model","balanced_sticky_requests":true,"price_group":"paid"},"newalias":{"models":["gateway/alpha-model"]},"keep":null}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeModelsStructuredBody(t, rec)

	fast, ok := resp.Aliases["fast"]
	if !ok {
		t.Fatal("alias fast missing after upsert")
	}
	if !reflect.DeepEqual(fast.Models, []string{"gateway/zeta-model"}) || fast.Timeout != 45 || fast.MaxFails != 5 ||
		fast.DefaultModel != "gateway/zeta-model" || !fast.BalancedStickyRequests || fast.PriceGroup != "paid" {
		t.Errorf("alias fast = %+v, want fully updated entry", fast)
	}
	newAlias, ok := resp.Aliases["newalias"]
	if !ok {
		t.Fatal("alias newalias missing after upsert")
	}
	if !reflect.DeepEqual(newAlias.Models, []string{"gateway/alpha-model"}) {
		t.Errorf("newalias models = %v, want [gateway/alpha-model]", newAlias.Models)
	}
	if _, ok := resp.Aliases["keep"]; ok {
		t.Error("alias keep still present after null delete")
	}
	if len(resp.Aliases) != 2 {
		t.Errorf("aliases = %v, want exactly fast and newalias", resp.Aliases)
	}

	// On-disk shape: providers untouched; other aliases replaced/removed.
	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after PUT: %v", err)
	}
	if !strings.Contains(string(afterBytes), modelsStructuredProvidersBlock) {
		t.Error("providers block not preserved byte-for-byte after alias edit")
	}
	doc, err := rawModelsDocument(path)
	if err != nil {
		t.Fatalf("parse after PUT: %v", err)
	}
	aliases, ok := doc["model_aliases"].(map[string]any)
	if !ok {
		t.Fatalf("model_aliases = %T, want object", doc["model_aliases"])
	}
	if _, ok := aliases["keep"]; ok {
		t.Error("on-disk alias keep not deleted")
	}
	if _, ok := aliases["newalias"]; !ok {
		t.Error("on-disk alias newalias not created")
	}
	if fastRaw, ok := aliases["fast"].(map[string]any); !ok || fastRaw["price_group"] != "paid" || fastRaw["timeout"] != float64(45) {
		t.Errorf("on-disk alias fast = %#v", aliases["fast"])
	}
	if doc["model"] != "local/default" {
		t.Errorf("model slot changed by aliases PUT: %v", doc["model"])
	}

	// Deleting an already-absent alias is a no-op, not an error.
	rec = modelsStructuredPUT(t, mux, `{"aliases":{"keep":null}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete-absent PUT status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
}

func TestModelsStructuredPutValidationErrorsLeaveFileUnchanged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	path := modelsStructuredSeed(t, home)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	_, mux := newModelsStructuredTestServer()
	cases := []struct {
		name string
		body string
	}{
		{"unknown slot key", `{"slots":{"bogus_slot":"x"}}`},
		{"wrong slot type string", `{"slots":{"model":42}}`},
		{"wrong slot type bool", `{"slots":{"decision_gate_enabled":"yes"}}`},
		{"wrong slot type number", `{"slots":{"decision_escalation_threshold":"high"}}`},
		{"wrong slot type list", `{"slots":{"disabled_providers":"gateway"}}`},
		{"non-string list entry", `{"slots":{"decision_gate_tools":["shell",7]}}`},
		{"empty alias name", `{"aliases":{"":{"models":["gateway/alpha-model"]}}}`},
		{"non-object alias", `{"aliases":{"broken":"not-an-object"}}`},
		{"non-string alias models", `{"aliases":{"broken":{"models":[1,2]}}}`},
		{"null alias model entry", `{"aliases":{"broken":{"models":[null]}}}`},
		{"wrong alias timeout type", `{"aliases":{"broken":{"models":["gateway/alpha-model"],"timeout":"thirty"}}}`},
		{"wrong alias bool type", `{"aliases":{"broken":{"models":["gateway/alpha-model"],"balanced_sticky_requests":1}}}`},
		{"valid slot plus invalid alias", `{"slots":{"model":"should-not-write"},"aliases":{"bad":{"models":[7]}}}`},
		{"malformed json", `{"slots":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := modelsStructuredPUT(t, mux, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read file: %v", err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("file changed on validation failure")
			}
			if _, err := os.Stat(path + ".bak"); err == nil {
				t.Error("backup file created on validation failure")
			}
		})
	}
}

// TestModelsStructuredModelMeta pins issue #599 on the structured surface:
// model_meta reports the effective context (config > discovered > catalog >
// unknown) and max_output per model.
func TestModelsStructuredModelMeta(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	fixture := `{
  "providers": {
    "gateway": {
      "api": "openai",
      "options": { "baseURL": "https://gateway.example.invalid/v1", "noAuth": true },
      "models": {
        "explicit-model": { "name": "explicit-model", "context_limit": 500000000, "max_output": 1234 },
        "blank-model": { "name": "blank-model" }
      }
    },
    "anthropic": {
      "api": "anthropic",
      "options": { "baseURL": "https://api.anthropic.com/v1", "noAuth": true },
      "models": {
        "claude-sonnet-4-6": { "name": "claude-sonnet-4-6" }
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(home, "models.json5"), []byte(fixture), 0o600); err != nil {
		t.Fatalf("seed models.json5: %v", err)
	}
	store, err := llm.OpenModelMetadataStore(llm.ModelMetadataDBPath(), nil)
	if err != nil {
		t.Fatalf("open metadata store: %v", err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Upsert(llm.ModelMetadata{
		Provider: "gateway", Model: "explicit-model", ContextLimit: 1_000_000, Source: "discovery",
	}); err != nil {
		t.Fatalf("upsert explicit row: %v", err)
	}
	if err := store.Upsert(llm.ModelMetadata{
		Provider: "gateway", Model: "blank-model", ContextLimit: 1_000_000, MaxOutput: 8192, Source: "discovery",
	}); err != nil {
		t.Fatalf("upsert blank row: %v", err)
	}

	_, mux := newModelsStructuredTestServer()
	rec := modelsStructuredGET(t, mux)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d; body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeModelsStructuredBody(t, rec)
	gw := findModelsStructuredProvider(t, resp, "gateway")

	// Explicit config ALWAYS wins over the discovered row (500M case).
	ex := gw.ModelMeta["explicit-model"]
	if ex.ContextLimit != 500000000 || ex.ContextSource != "config" || ex.MaxOutput != 1234 {
		t.Errorf("explicit-model meta = %+v, want {500000000 config 1234}", ex)
	}
	// Blank config fills from the stored discovered row.
	blank := gw.ModelMeta["blank-model"]
	if blank.ContextLimit != 1_000_000 || blank.ContextSource != "discovered" || blank.MaxOutput != 8192 {
		t.Errorf("blank-model meta = %+v, want {1000000 discovered 8192}", blank)
	}
	// Static catalog default is the last resort.
	an := findModelsStructuredProvider(t, resp, "anthropic")
	cat := an.ModelMeta["claude-sonnet-4-6"]
	if cat.ContextLimit != 200000 || cat.ContextSource != "catalog" {
		t.Errorf("claude-sonnet-4-6 meta = %+v, want {200000 catalog}", cat)
	}
}

func newModelsStructuredReloadTestServer(reload func(ctx context.Context) error) (*Server, *http.ServeMux) {
	s := NewServer(ServerConfig{}, nil, nil, nil, nil, nil, WithModelsReload(reload))
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)
	return s, mux
}

// TestModelsStructuredPutReloads pins issue #598 on the structured write
// handler: a successful PUT invokes the daemon reload seam; a reload error
// fails the request (never claims success).
func TestModelsStructuredPutReloads(t *testing.T) {
	t.Run("success calls reload", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("MEEPT_HOME", home)
		modelsStructuredSeed(t, home)
		calls := 0
		_, mux := newModelsStructuredReloadTestServer(func(ctx context.Context) error {
			calls++
			return nil
		})
		rec := modelsStructuredPUT(t, mux, `{"slots":{"model":"gateway/alpha-model"}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if calls != 1 {
			t.Errorf("reload seam called %d times, want 1", calls)
		}
	})
	t.Run("reload failure returns 500", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("MEEPT_HOME", home)
		modelsStructuredSeed(t, home)
		_, mux := newModelsStructuredReloadTestServer(func(ctx context.Context) error {
			return errors.New("boom reload")
		})
		rec := modelsStructuredPUT(t, mux, `{"slots":{"model":"gateway/alpha-model"}}`)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("PUT status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "reload failed") {
			t.Errorf("error body does not mention reload failure: %s", rec.Body.String())
		}
	})
}

// TestModelsConfigSaveReloads pins issue #598 on POST /api/v1/config/models:
// the save handler invokes the daemon reload seam and fails on a reload error.
func TestModelsConfigSaveReloads(t *testing.T) {
	post := func(t *testing.T, s *Server, mux *http.ServeMux, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/config/models", strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	t.Run("success calls reload", func(t *testing.T) {
		cs := &ConfigService{meeptDir: t.TempDir()}
		calls := 0
		s := NewServer(ServerConfig{}, cs, nil, nil, nil, nil, WithModelsReload(func(ctx context.Context) error {
			calls++
			return nil
		}))
		mux := http.NewServeMux()
		s.setupRESTRoutes(mux)
		rec := post(t, s, mux, `{"content":"{\"model\":\"gateway/alpha-model\"}"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if calls != 1 {
			t.Errorf("reload seam called %d times, want 1", calls)
		}
	})
	t.Run("reload failure returns 500", func(t *testing.T) {
		cs := &ConfigService{meeptDir: t.TempDir()}
		s := NewServer(ServerConfig{}, cs, nil, nil, nil, nil, WithModelsReload(func(ctx context.Context) error {
			return errors.New("boom reload")
		}))
		mux := http.NewServeMux()
		s.setupRESTRoutes(mux)
		rec := post(t, s, mux, `{"content":"{\"model\":\"gateway/alpha-model\"}"}`)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("POST status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "reload failed") {
			t.Errorf("error body does not mention reload failure: %s", rec.Body.String())
		}
	})
}
