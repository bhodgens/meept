package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/pkg/id"
)

type userModelsDoc struct {
	Model     string                     `json:"model"`
	Providers map[string]userProviderDoc `json:"providers"`
}

type userProviderDoc struct {
	Options struct {
		BaseURL string `json:"baseURL"`
	} `json:"options"`
	Models map[string]userModelDoc `json:"models"`
}

type userModelDoc struct {
	Name string `json:"name"`
}

func readUserModelsDoc(env Env) (userModelsDoc, bool, error) {
	var doc userModelsDoc
	path := filepath.Join(env.Home(), "models.json5")
	if !env.FileExists(path) {
		return doc, false, nil
	}
	raw, err := env.ReadFile(path)
	if err != nil {
		return doc, true, fmt.Errorf("setup: read models config %s: %w", path, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return doc, true, nil
	}
	std, err := hujson.Standardize([]byte(configwrite.QuoteBareKeys(string(raw))))
	if err != nil {
		return doc, true, fmt.Errorf("setup: parse models config %s: %w", path, err)
	}
	if err := json.Unmarshal(std, &doc); err != nil {
		return doc, true, fmt.Errorf("setup: decode models config %s: %w", path, err)
	}
	return doc, true, nil
}

func (o Options) providerID() string {
	if o.ProviderID != "" {
		return o.ProviderID
	}
	switch o.ModelSource {
	case ModelSourceLocalLlama:
		return "local-gguf"
	case ModelSourceLocalMLX:
		return "local-mlx"
	case ModelSourceOllama:
		return "ollama"
	case ModelSourceCloud:
		return ""
	}
	return string(o.ModelSource)
}

func (o Options) modelRef() string {
	modelID := strings.TrimSpace(o.ModelID)
	if strings.Contains(modelID, "/") {
		return modelID
	}
	if provider := o.providerID(); provider != "" {
		return provider + "/" + modelID
	}
	return string(o.ModelSource) + "/" + modelID
}

func modelNameFromRef(ref, provider string) string {
	if provider != "" && strings.HasPrefix(ref, provider+"/") {
		return strings.TrimPrefix(ref, provider+"/")
	}
	if idx := strings.Index(ref, "/"); idx >= 0 && idx+1 < len(ref) {
		return ref[idx+1:]
	}
	return ref
}

func catalogEnvVar(opts Options) string {
	if entry, ok := catalogLookup(opts.ModelSource, opts.providerID()); ok && entry.EnvVar != "" {
		return entry.EnvVar
	}
	return defaultEnvVar(opts.providerID())
}

func normalizeOptions(opts Options) (Options, error) {
	out := opts
	if out.Role == "" {
		out.Role = RoleLocal
	}
	switch out.Role {
	case RoleLocal, RoleServer, RoleClient:
	default:
		return out, fmt.Errorf("setup: invalid role %q", out.Role)
	}
	if out.Exposure == "" {
		out.Exposure = ExposureLoopback
	}
	switch out.Exposure {
	case ExposureLoopback, ExposureLAN:
	default:
		return out, fmt.Errorf("setup: invalid exposure %q", out.Exposure)
	}
	switch out.ModelSource {
	case ModelSourceLocalLlama, ModelSourceLocalMLX, ModelSourceOllama, ModelSourceCloud:
	default:
		return out, fmt.Errorf("setup: invalid model_source %q", out.ModelSource)
	}
	out.ModelID = strings.TrimSpace(out.ModelID)
	if out.ModelID == "" {
		return out, fmt.Errorf("setup: model_id is required")
	}
	out.ProviderID = strings.TrimSpace(out.ProviderID)
	if out.ModelSource == ModelSourceCloud && out.ProviderID == "" {
		return out, fmt.Errorf("setup: provider_id is required for cloud model source")
	}
	if out.Service.Scope == "" {
		out.Service.Scope = "user"
	}
	switch out.Service.Scope {
	case "user", "system":
	default:
		return out, fmt.Errorf("setup: invalid service scope %q", out.Service.Scope)
	}
	out.Cloud.URL = strings.TrimSpace(out.Cloud.URL)
	if out.Cloud.Join && out.Cloud.URL == "" {
		out.Cloud.URL = "https://hosted.meept.dev"
	}
	return out, nil
}

// BuildPlan computes a setup plan from Options and current state. It is pure:
// it performs no writes and creates no directories. Plan IDs are single-use
// with a five minute TTL enforced by Apply.
func BuildPlan(ctx context.Context, env Env, opts Options) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("setup: build plan: %w", err)
	}
	if env == nil {
		return nil, fmt.Errorf("setup: build plan: nil env")
	}
	norm, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	doc, exists, err := readUserModelsDoc(env)
	if err != nil {
		return nil, err
	}

	ref := norm.modelRef()
	provider := norm.providerID()
	modelName := modelNameFromRef(ref, provider)

	var steps []Step
	var warnings []string

	configChanges := []Change{}
	if doc.Model != ref {
		configChanges = append(configChanges, Change{
			Path: "models.json5:model",
			Old:  doc.Model,
			New:  ref,
		})
	}
	providerDoc, hasProvider := doc.Providers[provider]
	_, hasModel := providerDoc.Models[modelName]
	if !hasProvider || !hasModel {
		configChanges = append(configChanges, Change{
			Path: "models.json5:providers." + provider + ".models." + modelName,
			New:  modelName,
		})
	}
	configAction := ActionNoop
	if len(configChanges) > 0 {
		configAction = ActionUpdate
		if !exists {
			configAction = ActionCreate
		}
	}
	steps = append(steps, Step{
		ID:      "config",
		Title:   "configure default model",
		Kind:    StepKindConfig,
		Action:  configAction,
		Changes: configChanges,
	})

	if norm.ModelSource == ModelSourceCloud {
		old := ""
		present := false
		store, err := env.CredentialStore()
		if err != nil {
			return nil, fmt.Errorf("setup: open credential store: %w", err)
		}
		if key, ok := store.Get(provider); ok && strings.TrimSpace(key) != "" {
			present = true
			old = "***"
		}
		if !present {
			if envVar := catalogEnvVar(norm); envVar != "" {
				if value, ok := env.LookupEnv(envVar); ok && strings.TrimSpace(value) != "" {
					present = true
					old = "***"
				}
			}
		}
		credentialAction := ActionCreate
		if present {
			credentialAction = ActionNoop
		}
		steps = append(steps, Step{
			ID:     "credential:" + provider,
			Title:  "store " + provider + " credential",
			Kind:   StepKindCredential,
			Action: credentialAction,
			Changes: []Change{{
				Path:   "credentials.json:" + provider,
				Old:    old,
				New:    "***",
				Secret: true,
			}},
		})
	}

	if norm.InstallRuntime {
		warning := "runtime install is a no-op in the engine core build"
		steps = append(steps, Step{
			ID:        "runtime",
			Title:     "install local runtime",
			Kind:      StepKindRuntime,
			Action:    ActionNoop,
			Confirm:   true,
			LocalOnly: true,
			Warnings:  []string{warning},
		})
		warnings = append(warnings, warning)
	}
	if norm.PullModels {
		warning := "model pull is a no-op in the engine core build"
		steps = append(steps, Step{
			ID:       "model",
			Title:    "pull model weights",
			Kind:     StepKindModel,
			Action:   ActionNoop,
			Warnings: []string{warning},
		})
		warnings = append(warnings, warning)
	}
	if norm.Service.Install {
		warning := "service install is a no-op in the engine core build"
		steps = append(steps, Step{
			ID:        "service",
			Title:     "install daemon service",
			Kind:      StepKindService,
			Action:    ActionNoop,
			Confirm:   true,
			LocalOnly: true,
			Warnings:  []string{warning},
		})
		warnings = append(warnings, warning)
	}
	if norm.Cloud.Join {
		warning := "cloud join is a no-op in the engine core build"
		steps = append(steps, Step{
			ID:       "cloud",
			Title:    "connect to hosted cloud",
			Kind:     StepKindCloud,
			Action:   ActionNoop,
			Warnings: []string{warning},
		})
		warnings = append(warnings, warning)
	}

	plan := &Plan{
		ID:        id.Generate("setup-plan-"),
		Options:   norm,
		Steps:     steps,
		Warnings:  warnings,
		CreatedAt: time.Now(),
	}
	registerPlan(plan.ID)
	return plan, nil
}
