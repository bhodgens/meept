package setup

import "strings"

// CatalogModel is a model entry offered by a catalog entry.
type CatalogModel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Recommended bool   `json:"recommended,omitempty"`
	Local       bool   `json:"local,omitempty"`
	Size        string `json:"size,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
}

// CatalogEntry describes one built-in model source/provider for phase 1.
type CatalogEntry struct {
	ID         string         `json:"id"`
	Source     ModelSource    `json:"source"`
	ProviderID string         `json:"provider_id"`
	API        string         `json:"api,omitempty"`
	BaseURL    string         `json:"base_url,omitempty"`
	EnvVar     string         `json:"env_var,omitempty"`
	NoAuth     bool           `json:"no_auth,omitempty"`
	Models     []CatalogModel `json:"models,omitempty"`
}

// builtinCatalog is the phase 1 catalog as plain Go data. It mirrors the
// provider ids shipped in config/models.json5.
var builtinCatalog = []CatalogEntry{
	{
		ID:         "local-llama",
		Source:     ModelSourceLocalLlama,
		ProviderID: "local-gguf",
		API:        "openai",
		BaseURL:    "http://127.0.0.1:8080/v1",
		NoAuth:     true,
		Models: []CatalogModel{
			{ID: "local-gguf/lfm-8b-gguf", Name: "lfm-8b-gguf", Recommended: true, Local: true, Size: "5.2 gb", SizeBytes: 5200000000},
		},
	},
	{
		ID:         "local-mlx",
		Source:     ModelSourceLocalMLX,
		ProviderID: "local-mlx",
		API:        "openai",
		BaseURL:    "http://127.0.0.1:8143/v1",
		NoAuth:     true,
		Models: []CatalogModel{
			{ID: "local-mlx/lfm-combined-sft", Name: "lfm-combined-sft", Local: true, Size: "4.5 gb", SizeBytes: 4500000000},
		},
	},
	{
		ID:         "ollama",
		Source:     ModelSourceOllama,
		ProviderID: "ollama",
		API:        "openai",
		BaseURL:    "http://localhost:11434/v1",
		NoAuth:     true,
		Models: []CatalogModel{
			{ID: "ollama/llama3.2", Name: "llama3.2", Local: true},
			{ID: "ollama/qwen2.5-coder", Name: "qwen2.5-coder", Local: true},
		},
	},
	{
		ID:         "cloud-openai",
		Source:     ModelSourceCloud,
		ProviderID: "openai",
		API:        "openai",
		BaseURL:    "https://api.openai.com/v1",
		EnvVar:     "OPENAI_API_KEY",
		Models: []CatalogModel{
			{ID: "openai/gpt-image-1", Name: "gpt-image-1"},
		},
	},
	{
		ID:         "cloud-xai",
		Source:     ModelSourceCloud,
		ProviderID: "xai",
		API:        "openai",
		BaseURL:    "https://api.x.ai/v1",
		EnvVar:     "XAI_API_KEY",
		Models: []CatalogModel{
			{ID: "xai/grok-imagine-image-2.0", Name: "grok-imagine-image-2.0"},
		},
	},
}

// Catalog returns the built-in model sources and providers used by planning.
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, len(builtinCatalog))
	for i, e := range builtinCatalog {
		cp := e
		cp.Models = append([]CatalogModel(nil), e.Models...)
		out[i] = cp
	}
	return out
}

// catalogLookup returns the catalog entry matching source and providerID.
// When providerID is empty the first entry for the source matches.
func catalogLookup(source ModelSource, providerID string) (CatalogEntry, bool) {
	for _, e := range builtinCatalog {
		if e.Source != source {
			continue
		}
		if providerID == "" || e.ProviderID == providerID {
			cp := e
			cp.Models = append([]CatalogModel(nil), e.Models...)
			return cp, true
		}
	}
	return CatalogEntry{}, false
}

// defaultEnvVar guesses the conventional API key variable for a provider id.
func defaultEnvVar(providerID string) string {
	if providerID == "" {
		return ""
	}
	return strings.ToUpper(strings.ReplaceAll(providerID, "-", "_")) + "_API_KEY"
}
