package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/strictjson"
)

// DevHandler provides developer/debugging RPC methods.
type DevHandler struct {
	mu           sync.RWMutex
	modelsConfig *config.ModelsConfig
	modelsList   []modelEntry
	currentIdx   int
	llmClient    *llm.Client
}

// modelEntry holds a flattened model entry from the config.
type modelEntry struct {
	Index        int      `json:"index"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	FullName     string   `json:"full_name"`
	BaseURL      string   `json:"base_url"`
	APIKey       string   `json:"-"` //nolint:gosec // field name, not a secret // Don't expose
	ContextLimit int      `json:"context_limit"`
	MaxOutput    int      `json:"max_output"`
	Temperature  float64  `json:"temperature"`
	Capabilities []string `json:"capabilities"`
}

// NewDevHandler creates a new dev handler.
func NewDevHandler() *DevHandler {
	h := &DevHandler{}
	_ = h.loadModels()
	return h
}

// loadModels loads and flattens the models configuration.
func (h *DevHandler) loadModels() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	cfg, err := config.LoadModelsConfigDefault()
	if err != nil {
		return err
	}

	h.modelsConfig = cfg
	h.modelsList = []modelEntry{}

	// Flatten providers and models into a list
	idx := 0
	for providerName, provider := range cfg.Providers {
		for modelName, model := range provider.Models {
			entry := modelEntry{
				Index:        idx,
				Provider:     providerName,
				Model:        modelName,
				FullName:     fmt.Sprintf("%s/%s", providerName, modelName),
				BaseURL:      provider.Options.BaseURL,
				APIKey:       provider.Options.APIKey,
				ContextLimit: model.ContextLimit,
				MaxOutput:    model.MaxOutput,
				Temperature:  model.Temperature,
				Capabilities: model.Capabilities,
			}
			h.modelsList = append(h.modelsList, entry)
			idx++
		}
	}

	// Sort by provider, then model name for consistent ordering
	sort.Slice(h.modelsList, func(i, j int) bool {
		if h.modelsList[i].Provider != h.modelsList[j].Provider {
			return h.modelsList[i].Provider < h.modelsList[j].Provider
		}
		return h.modelsList[i].Model < h.modelsList[j].Model
	})

	// Re-assign indices after sorting
	for i := range h.modelsList {
		h.modelsList[i].Index = i
	}

	// Find and set current model
	currentFullName := cfg.Model
	for i, m := range h.modelsList {
		if m.FullName == currentFullName {
			h.currentIdx = i
			break
		}
	}

	// Initialize LLM client with current model
	if len(h.modelsList) > 0 {
		h.initLLMClient()
	}

	return nil
}

// initLLMClient initializes the LLM client with the current model.
func (h *DevHandler) initLLMClient() {
	if h.currentIdx >= len(h.modelsList) {
		return
	}

	entry := h.modelsList[h.currentIdx]

	// Build capabilities map
	caps := make(map[string]bool)
	for _, c := range entry.Capabilities {
		caps[c] = true
	}

	modelConfig := &llm.ModelConfig{
		BaseURL:      entry.BaseURL,
		ModelID:      entry.Model,
		APIKey:       entry.APIKey,
		MaxTokens:    entry.MaxOutput,
		Temperature:  entry.Temperature,
		ContextLimit: entry.ContextLimit,
		Capabilities: caps,
		ProviderID:   entry.Provider,
	}

	h.llmClient = llm.NewClient(modelConfig)
}

// RegisterDevMethods registers all dev methods on the server.
func (h *DevHandler) RegisterDevMethods(server *Server) {
	server.RegisterHandler("dev.list_models", h.handleListModels)
	server.RegisterHandler("dev.current_model", h.handleCurrentModel)
	server.RegisterHandler("dev.switch_model", h.handleSwitchModel)
	server.RegisterHandler("dev.test_llm", h.handleTestLLM)
	server.RegisterHandler("dev.config", h.handleConfig)
	server.RegisterHandler("dev.reload", h.handleReload)
}

// ---- param + response DTOs (rpc.dev strictjson seam) -----------------------

// devModelItem is one dev.list_models row. "capabilities" is emitted verbatim
// (null when the model config carries none), matching the pre-change map.
type devModelItem struct {
	Index        int      `json:"index"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	FullName     string   `json:"full_name"`
	BaseURL      string   `json:"base_url"`
	ContextLimit int      `json:"context_limit"`
	MaxOutput    int      `json:"max_output"`
	Capabilities []string `json:"capabilities"`
	Current      bool     `json:"current"`
}

type devListModelsResult struct {
	Models       []devModelItem `json:"models"`
	CurrentModel string         `json:"current_model"`
	Count        int            `json:"count"`
}

type devCurrentModelResult struct {
	Index        int      `json:"index"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	FullName     string   `json:"full_name"`
	BaseURL      string   `json:"base_url"`
	ContextLimit int      `json:"context_limit"`
	MaxOutput    int      `json:"max_output"`
	Capabilities []string `json:"capabilities"`
}

// devSwitchModelParams is the dev.switch_model request (either index or name).
type devSwitchModelParams struct {
	Index *int   `json:"index"`
	Name  string `json:"name"`
}

// devTestLLMParams is the dev.test_llm request.
type devTestLLMParams struct {
	Message string `json:"message"`
}

// devSwitchModelRejectedResult is the refusal shape (success + message only).
type devSwitchModelRejectedResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type devSwitchModelResult struct {
	Success  bool   `json:"success"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Message  string `json:"message"`
}

type devTokenUsage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Total      int `json:"total"`
}

type devTestLLMResult struct {
	Response   string        `json:"response"`
	Model      string        `json:"model"`
	Tokens     devTokenUsage `json:"tokens"`
	DurationMS int64         `json:"duration_ms"`
}

// devConfigModel is one model row inside dev.config's providers map.
type devConfigModel struct {
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities"`
	ContextLimit int      `json:"context_limit"`
	MaxOutput    int      `json:"max_output"`
}

// devConfigProvider is one provider row inside dev.config's providers map.
// The map keys are config-authored provider/model names (dynamic user keys);
// the row shape is typed.
type devConfigProvider struct {
	API     string                    `json:"api"`
	BaseURL string                    `json:"base_url"`
	Models  map[string]devConfigModel `json:"models"`
}

type devConfigResult struct {
	DefaultModel string                       `json:"default_model"`
	SmallModel   string                       `json:"small_model"`
	Providers    map[string]devConfigProvider `json:"providers"`
}

// devConfigEmptyResult is dev.config's answer when no config is loaded: the
// pre-change handler returned an empty JSON object, so no key is emitted.
type devConfigEmptyResult struct{}

type devReloadResult struct {
	Success     bool `json:"success"`
	ModelsCount int  `json:"models_count"`
}

// decodeDevParams decodes params under the rpc.dev strictjson policy (Warn by
// default: unknown keys ignored and logged; Strict rejects them).
func decodeDevParams(params json.RawMessage, dst any) error {
	if _, err := strictjson.Decode(params, dst, strictjson.Policy("rpc.dev")); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	return nil
}

// handleListModels returns all available models.
func (h *DevHandler) handleListModels(ctx context.Context, params json.RawMessage) (any, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	// Build response with current marker
	models := make([]devModelItem, len(h.modelsList))
	var currentModel string

	for i, m := range h.modelsList {
		isCurrent := i == h.currentIdx
		if isCurrent {
			currentModel = m.FullName
		}

		models[i] = devModelItem{
			Index:        m.Index,
			Provider:     m.Provider,
			Model:        m.Model,
			FullName:     m.FullName,
			BaseURL:      m.BaseURL,
			ContextLimit: m.ContextLimit,
			MaxOutput:    m.MaxOutput,
			Capabilities: m.Capabilities,
			Current:      isCurrent,
		}
	}

	return devListModelsResult{
		Models:       models,
		CurrentModel: currentModel,
		Count:        len(models),
	}, nil
}

// handleCurrentModel returns the current model details.
func (h *DevHandler) handleCurrentModel(ctx context.Context, params json.RawMessage) (any, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if len(h.modelsList) == 0 {
		return nil, fmt.Errorf("no models configured")
	}

	if h.currentIdx >= len(h.modelsList) {
		return nil, fmt.Errorf("invalid current model index")
	}

	m := h.modelsList[h.currentIdx]
	return devCurrentModelResult{
		Index:        m.Index,
		Provider:     m.Provider,
		Model:        m.Model,
		FullName:     m.FullName,
		BaseURL:      m.BaseURL,
		ContextLimit: m.ContextLimit,
		MaxOutput:    m.MaxOutput,
		Capabilities: m.Capabilities,
	}, nil
}

// handleSwitchModel switches to a different model.
func (h *DevHandler) handleSwitchModel(ctx context.Context, params json.RawMessage) (any, error) {
	var req devSwitchModelParams
	if err := decodeDevParams(params, &req); err != nil {
		return nil, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	var targetIdx = -1

	// Switch by index or name
	switch {
	case req.Index != nil:
		if len(h.modelsList) == 0 {
			return devSwitchModelRejectedResult{
				Success: false,
				Message: "no models configured",
			}, nil
		}
		if *req.Index < 0 || *req.Index >= len(h.modelsList) {
			return devSwitchModelRejectedResult{
				Success: false,
				Message: fmt.Sprintf("invalid index %d, valid range is 0-%d", *req.Index, len(h.modelsList)-1),
			}, nil
		}
		targetIdx = *req.Index
	case req.Name != "":
		// Switch by name (provider/model or just model)
		for i, m := range h.modelsList {
			if m.FullName == req.Name || m.Model == req.Name {
				targetIdx = i
				break
			}
		}
		if targetIdx == -1 {
			return devSwitchModelRejectedResult{
				Success: false,
				Message: fmt.Sprintf("model not found: %s", req.Name),
			}, nil
		}
	default:
		return devSwitchModelRejectedResult{
			Success: false,
			Message: "must specify either 'index' or 'name'",
		}, nil
	}

	h.currentIdx = targetIdx
	h.initLLMClient()

	m := h.modelsList[targetIdx]
	return devSwitchModelResult{
		Success:  true,
		Model:    m.Model,
		Provider: m.Provider,
		Message:  fmt.Sprintf("switched to %s", m.FullName),
	}, nil
}

// handleTestLLM sends a test message to the current LLM.
func (h *DevHandler) handleTestLLM(ctx context.Context, params json.RawMessage) (any, error) {
	var req devTestLLMParams
	if err := decodeDevParams(params, &req); err != nil {
		return nil, err
	}

	if req.Message == "" {
		req.Message = "Hello! Please respond with a short greeting."
	}

	h.mu.RLock()
	client := h.llmClient
	currentModel := ""
	if h.currentIdx < len(h.modelsList) {
		currentModel = h.modelsList[h.currentIdx].FullName
	}
	h.mu.RUnlock()

	if client == nil {
		return nil, fmt.Errorf("no LLM client configured")
	}

	start := time.Now()

	messages := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: req.Message},
	}

	resp, err := client.Chat(ctx, messages)
	if err != nil {
		return nil, fmt.Errorf("LLM call failed: %w", err)
	}

	duration := time.Since(start)

	return devTestLLMResult{
		Response: resp.Content,
		Model:    currentModel,
		Tokens: devTokenUsage{
			Prompt:     resp.Usage.PromptTokens,
			Completion: resp.Usage.CompletionTokens,
			Total:      resp.Usage.TotalTokens,
		},
		DurationMS: duration.Milliseconds(),
	}, nil
}

// handleConfig returns the current configuration.
func (h *DevHandler) handleConfig(ctx context.Context, params json.RawMessage) (any, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if h.modelsConfig == nil {
		return devConfigEmptyResult{}, nil
	}

	// Return sanitized config (no API keys)
	providers := make(map[string]devConfigProvider, len(h.modelsConfig.Providers))
	for name, p := range h.modelsConfig.Providers {
		models := make(map[string]devConfigModel, len(p.Models))
		for mName, m := range p.Models {
			models[mName] = devConfigModel{
				Name:         m.Name,
				Capabilities: m.Capabilities,
				ContextLimit: m.ContextLimit,
				MaxOutput:    m.MaxOutput,
			}
		}
		providers[name] = devConfigProvider{
			API:     p.API,
			BaseURL: p.Options.BaseURL,
			Models:  models,
		}
	}

	return devConfigResult{
		DefaultModel: h.modelsConfig.Model,
		SmallModel:   h.modelsConfig.SmallModel,
		Providers:    providers,
	}, nil
}

// handleReload reloads the models configuration.
func (h *DevHandler) handleReload(ctx context.Context, params json.RawMessage) (any, error) {
	if err := h.loadModels(); err != nil {
		return nil, fmt.Errorf("load models: %w", err)
	}

	return devReloadResult{
		Success:     true,
		ModelsCount: len(h.modelsList),
	}, nil
}
