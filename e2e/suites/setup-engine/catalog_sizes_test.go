//go:build e2e

package setupengine

import (
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/setup"
)

// TestCatalogModelSizesPopulated verifies issue #580: the built-in catalog
// carries documented download sizes for the local models and the shared C4
// response copies them through with explicit size/size_bytes JSON keys.
func TestCatalogModelSizesPopulated(t *testing.T) {
	resp := setup.BuildCatalogResponse()
	var found bool
	for _, src := range resp.ModelSources {
		for _, m := range src.Models {
			if m.ID != "local-gguf/lfm-8b-gguf" {
				continue
			}
			found = true
			if m.SizeBytes <= 0 {
				t.Errorf("local-gguf/lfm-8b-gguf SizeBytes = %d, want > 0", m.SizeBytes)
			}
			if m.Size == "" {
				t.Errorf("local-gguf/lfm-8b-gguf Size = empty, want non-empty")
			}
		}
	}
	if !found {
		t.Fatalf("catalog response missing model local-gguf/lfm-8b-gguf")
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal catalog response: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal catalog response: %v", err)
	}
	sources, ok := decoded["model_sources"].([]any)
	if !ok {
		t.Fatalf("model_sources missing or not an array in JSON: %s", raw)
	}
	var sawSize, sawSizeBytes bool
	for _, s := range sources {
		src, ok := s.(map[string]any)
		if !ok {
			continue
		}
		models, ok := src["models"].([]any)
		if !ok {
			continue
		}
		for _, mv := range models {
			m, ok := mv.(map[string]any)
			if !ok {
				continue
			}
			if m["id"] != "local-gguf/lfm-8b-gguf" {
				continue
			}
			if _, ok := m["size"]; ok {
				sawSize = true
			}
			if _, ok := m["size_bytes"]; ok {
				sawSizeBytes = true
			}
		}
	}
	if !sawSize {
		t.Errorf("JSON missing size key for local-gguf/lfm-8b-gguf: %s", raw)
	}
	if !sawSizeBytes {
		t.Errorf("JSON missing size_bytes key for local-gguf/lfm-8b-gguf: %s", raw)
	}
}
