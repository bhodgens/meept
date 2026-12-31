package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/tailscale/hujson"
)

// ModelInfo contains information about a configured model.
type ModelInfo struct {
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	FullName     string   `json:"full_name"`
	BaseURL      string   `json:"base_url"`
	ContextLimit int      `json:"context_limit"`
	MaxOutput    int      `json:"max_output"`
	Capabilities []string `json:"capabilities"`
	IsDefault    bool     `json:"is_default"`
	InputCost    float64  `json:"input_cost"`
	OutputCost   float64  `json:"output_cost"`
}

// ProviderInfo contains information about a provider.
type ProviderInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	API      string   `json:"api"`
	BaseURL  string   `json:"base_url"`
	Models   []string `json:"models"`
	HasCreds bool     `json:"has_credentials"`
}

// ModelService handles model configuration operations.
type ModelService struct {
	configPath string
	credStore  *llm.CredentialStore
	stateDir   string
}

// NewModelService creates a model service.
func NewModelService(configPath, stateDir string) (*ModelService, error) {
	var credStore *llm.CredentialStore
	if stateDir != "" {
		var err error
		credStore, err = llm.NewCredentialStore(stateDir)
		if err != nil {
			return nil, fmt.Errorf("failed to create credential store: %w", err)
		}
	}
	return &ModelService{
		configPath: configPath,
		credStore:  credStore,
		stateDir:   stateDir,
	}, nil
}

// List returns all configured models.
func (s *ModelService) List(ctx context.Context) ([]ModelInfo, error) {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return nil, wrapError("model", "List", err)
	}

	defaultRef := cfg.Model
	var models []ModelInfo

	for providerID, provider := range cfg.Providers {
		for modelID, modelDef := range provider.Models {
			caps := make([]string, len(modelDef.Capabilities))
			copy(caps, modelDef.Capabilities)

			fullName := providerID + "/" + modelID
			models = append(models, ModelInfo{
				Provider:     providerID,
				Model:        modelID,
				FullName:     fullName,
				BaseURL:      provider.Options.BaseURL,
				ContextLimit: modelDef.ContextLimit,
				MaxOutput:    modelDef.MaxOutput,
				Capabilities: caps,
				IsDefault:    fullName == defaultRef,
				InputCost:    modelDef.InputCost,
				OutputCost:   modelDef.OutputCost,
			})
		}
	}

	return models, nil
}

// Providers returns all available providers.
func (s *ModelService) Providers(ctx context.Context) ([]ProviderInfo, error) {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return nil, wrapError("model", "Providers", err)
	}

	var providers []ProviderInfo
	for providerID, provider := range cfg.Providers {
		modelIDs := make([]string, 0, len(provider.Models))
		for modelID := range provider.Models {
			modelIDs = append(modelIDs, modelID)
		}

		hasCreds := false
		if s.credStore != nil {
			_, hasCreds = s.credStore.Get(providerID)
		}

		providers = append(providers, ProviderInfo{
			ID:       providerID,
			Name:     providerID,
			API:      provider.API,
			BaseURL:  provider.Options.BaseURL,
			Models:   modelIDs,
			HasCreds: hasCreds,
		})
	}

	return providers, nil
}

// GetDefault returns the default model.
func (s *ModelService) GetDefault(ctx context.Context) (*ModelInfo, error) {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return nil, wrapError("model", "GetDefault", err)
	}

	if cfg.Model == "" {
		return nil, wrapError("model", "GetDefault", ErrNotFound)
	}

	parts := strings.SplitN(cfg.Model, "/", 2)
	if len(parts) != 2 {
		return nil, wrapError("model", "GetDefault", fmt.Errorf("invalid model ref: %s", cfg.Model))
	}

	providerID, modelID := parts[0], parts[1]
	provider, ok := cfg.Providers[providerID]
	if !ok {
		return nil, wrapError("model", "GetDefault", ErrNotFound)
	}

	modelDef, ok := provider.Models[modelID]
	if !ok {
		return nil, wrapError("model", "GetDefault", ErrNotFound)
	}

	caps := make([]string, len(modelDef.Capabilities))
	copy(caps, modelDef.Capabilities)

	return &ModelInfo{
		Provider:     providerID,
		Model:        modelID,
		FullName:     cfg.Model,
		BaseURL:      provider.Options.BaseURL,
		ContextLimit: modelDef.ContextLimit,
		MaxOutput:    modelDef.MaxOutput,
		Capabilities: caps,
		IsDefault:    true,
		InputCost:    modelDef.InputCost,
		OutputCost:   modelDef.OutputCost,
	}, nil
}

// SetDefault sets the default model.
func (s *ModelService) SetDefault(ctx context.Context, provider, model string) error {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return wrapError("model", "SetDefault", err)
	}

	// Validate the model exists
	providerCfg, ok := cfg.Providers[provider]
	if !ok {
		return wrapError("model", "SetDefault", ErrNotFound)
	}
	if _, ok := providerCfg.Models[model]; !ok {
		return wrapError("model", "SetDefault", ErrNotFound)
	}

	ref := provider + "/" + model
	return s.editConfig(func(v *hujson.Value) error {
		return patchModelRef(v, ref)
	})
}

// Remove removes a model from the configuration.
func (s *ModelService) Remove(ctx context.Context, provider, model string) error {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return wrapError("model", "Remove", err)
	}

	providerCfg, ok := cfg.Providers[provider]
	if !ok {
		return wrapError("model", "Remove", ErrNotFound)
	}

	// Check if this is the default model
	wasDefault := cfg.Model == provider+"/"+model

	delete(providerCfg.Models, model)

	// Remove provider if no models left
	providerEmpty := len(providerCfg.Models) == 0

	providerPtr := "/providers/" + escapeJSONPointer(provider)
	modelPtr := providerPtr + "/models/" + escapeJSONPointer(model)

	return s.editConfig(func(v *hujson.Value) error {
		if v.Find(modelPtr) != nil {
			if err := v.Patch([]byte(removePatch(modelPtr))); err != nil {
				return err
			}
		}
		if providerEmpty && v.Find(providerPtr) != nil {
			if modelObj, ok := objectMembers(v.Find(providerPtr + "/models")); !ok || modelObj == 0 {
				if err := v.Patch([]byte(removePatch(providerPtr))); err != nil {
					return err
				}
			}
		}
		if wasDefault && v.Find("/model") != nil {
			return replaceStringPatch(v, "/model", "")
		}
		return nil
	})
}

// GetCredential returns the API key for a provider (masked).
func (s *ModelService) GetCredential(ctx context.Context, providerID string) (string, error) {
	if s.credStore == nil {
		return "", wrapError("model", "GetCredential", ErrUnavailable)
	}

	key, ok := s.credStore.Get(providerID)
	if !ok {
		return "", wrapError("model", "GetCredential", ErrNotFound)
	}

	// Return masked key for security
	if len(key) > 8 {
		return strings.Repeat("*", len(key)-4) + key[len(key)-4:], nil
	}
	return strings.Repeat("*", len(key)), nil
}

// SetCredential stores an API key for a provider.
func (s *ModelService) SetCredential(ctx context.Context, providerID, apiKey string) error {
	if s.credStore == nil {
		return wrapError("model", "SetCredential", ErrUnavailable)
	}

	if err := s.credStore.Set(providerID, apiKey); err != nil {
		return wrapError("model", "SetCredential", err)
	}
	return nil
}

// DeleteCredential removes an API key.
func (s *ModelService) DeleteCredential(ctx context.Context, providerID string) error {
	if s.credStore == nil {
		return wrapError("model", "DeleteCredential", ErrUnavailable)
	}

	if err := s.credStore.Delete(providerID); err != nil {
		return wrapError("model", "DeleteCredential", err)
	}
	return nil
}

// configFilePath returns the user models config path: the service's own
// configPath when set, else $MEEPT_HOME/models.json5.
func (s *ModelService) configFilePath() string {
	if s.configPath != "" {
		return s.configPath
	}
	return configwrite.Path("models.json5")
}

// editConfig applies fn to the raw user config document via configwrite.Edit.
// The raw file is never expanded or re-marshaled from a loaded struct, so
// comments and ${VAR} references survive (#573).
func (s *ModelService) editConfig(fn func(*hujson.Value) error) error {
	if err := configwrite.Edit(s.configFilePath(), fn); err != nil {
		return wrapError("model", "editConfig", err)
	}
	return nil
}

// escapeJSONPointer escapes a JSON pointer token (RFC 6901).
func escapeJSONPointer(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

// patchModelRef sets the top-level /model key to ref, adding it when absent.
func patchModelRef(v *hujson.Value, ref string) error {
	return replaceStringPatch(v, "/model", ref)
}

// replaceStringPatch adds or replaces the string at ptr with value.
func replaceStringPatch(v *hujson.Value, ptr, value string) error {
	patch := fmt.Sprintf(`[{"op":"add","path":%s,"value":%s}]`,
		string(hujson.String(ptr)), string(hujson.String(value)))
	return v.Patch([]byte(patch))
}

// removePatch builds a JSON patch removing ptr.
func removePatch(ptr string) string {
	return fmt.Sprintf(`[{"op":"remove","path":%s}]`, string(hujson.String(ptr)))
}

// objectMembers reports whether v is an object and how many members it has.
func objectMembers(v *hujson.Value) (int, bool) {
	if v == nil {
		return 0, false
	}
	obj, ok := v.Value.(*hujson.Object)
	if !ok {
		return 0, false
	}
	return len(obj.Members), true
}
