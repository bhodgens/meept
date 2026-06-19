package llm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/pathutil"
	"github.com/tailscale/hujson"
)

// ProviderConfig represents a provider configuration from models.json5.
type ProviderConfig struct {
	API     string                `json:"api"`
	Options ProviderOptionsConfig `json:"options"`
	Models  map[string]ModelDef   `json:"models"`
	// Lifecycle holds local LLM runtime lifecycle configuration (llama.cpp, MLX).
	// Nil means no local runtime lifecycle management for this provider.
	Lifecycle *RuntimeLifecycleConfig `json:"lifecycle,omitempty"`
}

// ProviderOptionsConfig holds provider-specific options.
type ProviderOptionsConfig struct {
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"` //nolint:gosec // field name, not a secret
	Timeout int    `json:"timeout"`
}

// ModelDef represents a model definition in the config.
type ModelDef struct {
	Name           string   `json:"name"`
	Capabilities   []string `json:"capabilities"`
	InputCost      float64  `json:"input_cost"`
	OutputCost     float64  `json:"output_cost"`
	ContextLimit   int      `json:"context_limit"`
	MaxOutput      int      `json:"max_output"`
	Temperature    float64  `json:"temperature"`
	MaxConcurrency int      `json:"max_concurrency"` // Max concurrent requests (0 = unlimited)
}

// ProvidersConfig represents the full models.json5 configuration.
type ProvidersConfig struct {
	Model             string                     `json:"model"`
	SmallModel        string                     `json:"small_model"`
	ClassifierModel   string                     `json:"classifier_model"`
	SummarizerModel   string                     `json:"summarizer_model"`
	DisabledProviders []string                   `json:"disabled_providers"`
	ModelAliases      map[string]ModelAliasEntry `json:"model_aliases"`
	Providers         map[string]ProviderConfig  `json:"providers"`
}

// ModelAliasEntry represents a model alias configuration.
type ModelAliasEntry struct {
	Models   []string `json:"models"`    // List of "provider/model-id" in priority order
	Timeout  int      `json:"timeout"`   // Cooldown timeout in seconds after failure
	MaxFails int      `json:"max_fails"` // Max consecutive failures before rotation
}

// envVarPattern matches ${VAR_NAME} or $VAR_NAME patterns.
var envVarPattern = regexp.MustCompile(`\$\{([^}]+)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// LoadProvidersConfig loads providers configuration from a JSON5 file.
func LoadProvidersConfig(path string) (*ProvidersConfig, error) {
	path = pathutil.ExpandPath(path)

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read providers config: %w", err)
	}

	// Expand environment variables
	content := expandEnvVars(string(data))

	// Standardize JSON5 to strict JSON (comments, trailing commas, unquoted keys)
	stdJSON, err := hujson.Standardize([]byte(content))
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON5: %w", err)
	}

	var cfg ProvidersConfig
	if err := json.Unmarshal(stdJSON, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse providers config: %w", err)
	}

	return &cfg, nil
}

// LoadProvidersConfigDefault loads providers config from the default locations.
// Priority: user config (~/.meept/models.json5) > project config (config/models.json5)
func LoadProvidersConfigDefault() (*ProvidersConfig, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}

	// Try user config first (FIX #0001 - user config takes precedence)
	userPath := filepath.Join(homeDir, ".meept", "models.json5")
	if _, err := os.Stat(userPath); err == nil {
		return LoadProvidersConfig(userPath)
	}

	// Fall back to project-local config
	if _, err := os.Stat("config/models.json5"); err == nil {
		return LoadProvidersConfig("config/models.json5")
	}

	return nil, fmt.Errorf("models.json5 not found in ~/.meept/ or config/")
}

// expandEnvVars expands environment variables in a string.
// Uses a regex rather than os.ExpandEnv because configs use both $VAR and
// ${VAR} syntax (os.ExpandEnv only supports the former) and because it skips
// known placeholder variables that are expanded later (e.g. MODEL_PATH).
func expandEnvVars(s string) string {
	// Placeholder variables that should NOT be expanded here
	// They are expanded later by ValidateAndNormalize in runtime_config.go
	placeholderVars := map[string]bool{
		"MODEL_PATH": true,
	}

	return envVarPattern.ReplaceAllStringFunc(s, func(match string) string {
		var varName string
		if strings.HasPrefix(match, "${") {
			varName = match[2 : len(match)-1]
		} else {
			varName = match[1:]
		}

		// Skip placeholder variables - they will be expanded later
		if placeholderVars[varName] {
			return match
		}

		if val, ok := os.LookupEnv(varName); ok {
			return val
		}
		return ""
	})
}

// ResolveModelRef resolves a "provider/model-id" reference to a ModelConfig.
func ResolveModelRef(ref string, cfg *ProvidersConfig) *ModelConfig {
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 {
		return nil
	}

	providerID := parts[0]
	modelID := parts[1]

	// Check if provider is disabled
	if slices.Contains(cfg.DisabledProviders, providerID) {
		return nil
	}

	provider, ok := cfg.Providers[providerID]
	if !ok {
		return nil
	}

	modelDef, ok := provider.Models[modelID]
	if !ok {
		return nil
	}

	// Build capabilities map
	caps := make(map[string]bool)
	for _, capName := range modelDef.Capabilities {
		caps[capName] = true
	}

	return &ModelConfig{
		BaseURL:              provider.Options.BaseURL,
		ModelID:              modelDef.Name,
		APIKey:               provider.Options.APIKey,
		CostPerMillionInput:  modelDef.InputCost,
		CostPerMillionOutput: modelDef.OutputCost,
		MaxTokens:            modelDef.MaxOutput,
		Temperature:          modelDef.Temperature,
		ContextLimit:         modelDef.ContextLimit,
		Capabilities:         caps,
		ProviderID:           providerID,
		Timeout:              time.Duration(provider.Options.Timeout) * time.Second,
		MaxConcurrency:       modelDef.MaxConcurrency,
	}
}

// GetAllModels returns all available models from the configuration.
func GetAllModels(cfg *ProvidersConfig) []*ModelConfig {
	var models []*ModelConfig

	disabledSet := make(map[string]bool)
	for _, d := range cfg.DisabledProviders {
		disabledSet[d] = true
	}

	for providerID, provider := range cfg.Providers {
		if disabledSet[providerID] {
			continue
		}

		for _, modelDef := range provider.Models {
			caps := make(map[string]bool)
			for _, capName := range modelDef.Capabilities {
				caps[capName] = true
			}

			models = append(models, &ModelConfig{
				BaseURL:              provider.Options.BaseURL,
				ModelID:              modelDef.Name,
				APIKey:               provider.Options.APIKey,
				CostPerMillionInput:  modelDef.InputCost,
				CostPerMillionOutput: modelDef.OutputCost,
				MaxTokens:            modelDef.MaxOutput,
				Temperature:          modelDef.Temperature,
				ContextLimit:         modelDef.ContextLimit,
				Capabilities:         caps,
				ProviderID:           providerID,
				Timeout:              time.Duration(provider.Options.Timeout) * time.Second,
				MaxConcurrency:       modelDef.MaxConcurrency,
			})
		}
	}

	return models
}
