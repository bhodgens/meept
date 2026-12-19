//go:build e2e && harden_routing_pending

// TestVLLMLlamaFirstClass is the G-RTS F8 pin for finding J (leaf 10):
// CanonicalProviders must list vllm and llama-server as named local
// providers mirroring the ollama/lmstudio shape — TransportOpenAIChat,
// AuthEnvVar with no API-key env var (the local idiom), loopback default
// base URLs (http://localhost:8000/v1, http://localhost:8080/v1), and the
// tool-constraint capability (their wire modes are "vllm"/"llamacpp").
// Behavior-assertion RED today: the ids are absent (generic base_url only).
package harden_routing

import (
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

func TestVLLMLlamaFirstClass(t *testing.T) {
	want := map[string]struct {
		baseURL string
	}{
		"vllm":         {"http://localhost:8000/v1"},
		"llama-server": {"http://localhost:8080/v1"},
	}

	byID := map[string]llm.ProviderDef{}
	for _, p := range llm.CanonicalProviders {
		byID[p.ID] = p
	}

	for id, exp := range want {
		def, ok := byID[id]
		if !ok {
			t.Errorf("CanonicalProviders has no %q provider (finding J: only reachable via generic base_url today)", id)
			continue
		}
		if def.Transport != llm.TransportOpenAIChat {
			t.Errorf("%s.Transport = %q, want %q (no new transport — openai-compat)", id, def.Transport, llm.TransportOpenAIChat)
		}
		if def.AuthType != llm.AuthEnvVar {
			t.Errorf("%s.AuthType = %q, want %q (local-provider idiom)", id, def.AuthType, llm.AuthEnvVar)
		}
		if def.APIKeyEnvVar != "" {
			t.Errorf("%s.APIKeyEnvVar = %q, want empty (local runtimes need no key)", id, def.APIKeyEnvVar)
		}
		if def.BaseURL != exp.baseURL {
			t.Errorf("%s.BaseURL = %q, want %q", id, def.BaseURL, exp.baseURL)
		}
		if !contains(def.Supports, llm.CapToolConstraint) {
			t.Errorf("%s.Supports = %v, want it to include %q (grammar-constrained tool calling)", id, def.Supports, llm.CapToolConstraint)
		}
	}
}

func contains(hay []string, needle string) bool {
	for _, h := range hay {
		if h == needle {
			return true
		}
	}
	return false
}
