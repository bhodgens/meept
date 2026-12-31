package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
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
	API     string `json:"api"`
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

// providerAPIForTransport maps the normalized manual transport choice to the
// models.json5 provider api value: "openai" for openai-compatible endpoints,
// "anthropic_messages" for Anthropic Messages endpoints.
func providerAPIForTransport(api string) string {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "anthropic", "anthropic_messages":
		return "anthropic_messages"
	default:
		return "openai"
	}
}

// providerForSource returns the built-in provider id for a non-cloud model
// source, or "" when the source has no fixed provider (cloud providers are
// selected per provider entry instead).
func providerForSource(source ModelSource) string {
	if source == ModelSourceCloud {
		return ""
	}
	for _, entry := range builtinCatalog {
		if entry.Source == source && entry.ProviderID != "" {
			return entry.ProviderID
		}
	}
	return ""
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
	case ModelSourceManual:
		return "manual"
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
	case ModelSourceLocalLlama, ModelSourceLocalMLX, ModelSourceManual, ModelSourceCloud:
	default:
		return out, fmt.Errorf("setup: invalid model_source %q", out.ModelSource)
	}
	out.BaseURL = strings.TrimSpace(out.BaseURL)
	api := strings.ToLower(strings.TrimSpace(out.API))
	if out.ModelSource == ModelSourceManual {
		if out.BaseURL == "" {
			return out, fmt.Errorf("setup: base_url is required for manual model source")
		}
		parsed, err := url.Parse(out.BaseURL)
		if err != nil {
			return out, fmt.Errorf("setup: invalid base_url %q: %v", out.BaseURL, err)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return out, fmt.Errorf("setup: base_url %q must use http or https scheme", out.BaseURL)
		}
		if parsed.Host == "" {
			return out, fmt.Errorf("setup: base_url %q must include a host", out.BaseURL)
		}
		switch api {
		case "":
			api = "openai"
		case "openai":
		case "anthropic", "anthropic_messages":
			api = "anthropic"
		default:
			return out, fmt.Errorf("setup: invalid api %q for manual model source (want openai or anthropic)", out.API)
		}
		out.API = api
	} else {
		if api != "" {
			return out, fmt.Errorf("setup: api %q is only valid for manual model source", out.API)
		}
		out.API = ""
	}
	out.ModelID = strings.TrimSpace(out.ModelID)
	if out.ModelID == "" {
		return out, fmt.Errorf("setup: model_id is required")
	}
	out.ProviderID = strings.TrimSpace(out.ProviderID)
	if out.ModelSource == ModelSourceCloud {
		if out.ProviderID == "" {
			return out, fmt.Errorf("setup: provider_id is required for cloud model source")
		}
	} else if out.ProviderID != "" {
		// The provider is a property of the model source: a local/manual
		// source paired with an unrelated provider (for example local-llama +
		// openai) would write the model under the wrong provider and store a
		// credential against it. Clients derive provider_id from the source;
		// a mismatched pair is rejected instead of silently applied.
		if expected := providerForSource(out.ModelSource); expected != "" && out.ProviderID != expected {
			return out, fmt.Errorf("setup: provider_id %q does not match model_source %q (want %q)", out.ProviderID, out.ModelSource, expected)
		}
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
	st, err := LoadState(env)
	if err != nil {
		return nil, fmt.Errorf("setup: load state: %w", err)
	}
	completed := make(map[string]bool, len(st.Completed))
	for _, stepID := range st.Completed {
		completed[stepID] = true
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
	if norm.ModelSource == ModelSourceManual {
		if providerDoc.Options.BaseURL != norm.BaseURL {
			configChanges = append(configChanges, Change{
				Path: "models.json5:providers." + provider + ".options.baseURL",
				Old:  providerDoc.Options.BaseURL,
				New:  norm.BaseURL,
			})
		}
		apiValue := providerAPIForTransport(norm.API)
		if !hasProvider || providerDoc.API != apiValue {
			configChanges = append(configChanges, Change{
				Path: "models.json5:providers." + provider + ".api",
				Old:  providerDoc.API,
				New:  apiValue,
			})
		}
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
		step := Step{
			ID:        "runtime",
			Title:     "install local runtime",
			Kind:      StepKindRuntime,
			Action:    ActionCreate,
			Confirm:   true,
			LocalOnly: true,
		}
		if completed["runtime"] {
			step.Action = ActionNoop
		} else {
			release := pinnedRuntimeRelease
			platform := currentPlatform()
			if asset, ok := release.assetFor(platform); ok {
				step.Changes = []Change{
					{Path: "deps/llama.cpp/" + release.Version, New: release.Version},
					{Path: "runtime:sha256:" + platform, New: asset.SHA256},
				}
				if strings.TrimSpace(asset.SHA256) == "" {
					warning := "runtime manifest pin missing sha256 for " + platform + "; fill internal/setup/runtime_manifest.go"
					step.Warnings = append(step.Warnings, warning)
					warnings = append(warnings, warning)
				}
			} else {
				warning := "runtime manifest has no asset for " + platform + "; fill internal/setup/runtime_manifest.go"
				step.Warnings = append(step.Warnings, warning)
				warnings = append(warnings, warning)
			}
		}
		steps = append(steps, step)
	}
	if norm.PullModels {
		step := Step{
			ID:     "model",
			Title:  "pull model weights",
			Kind:   StepKindModel,
			Action: ActionCreate,
		}
		if completed["model"] {
			step.Action = ActionNoop
		} else {
			newValue := norm.ModelID
			if spec, ok := modelPullSpecFor(norm.ModelSource, norm.ModelID); ok {
				newValue = spec.RepoID
			}
			step.Changes = []Change{{Path: "model:" + norm.modelRef(), New: newValue}}
		}
		steps = append(steps, step)
	}
	if norm.Service.Install {
		step := Step{
			ID:        "service",
			Title:     "install daemon service",
			Kind:      StepKindService,
			Action:    ActionCreate,
			Confirm:   true,
			LocalOnly: true,
		}
		if completed["service"] {
			step.Action = ActionNoop
		} else {
			step.Changes = []Change{{Path: "service:scope", New: norm.Service.Scope}}
		}
		steps = append(steps, step)
	}
	if norm.Cloud.Join {
		step := Step{
			ID:     "cloud",
			Title:  "connect to hosted cloud",
			Kind:   StepKindCloud,
			Action: ActionCreate,
		}
		if completed["cloud"] || (st.Cloud.Join && st.Cloud.URL == norm.Cloud.URL) {
			step.Action = ActionNoop
		} else {
			step.Changes = []Change{{Path: "setup.json5:cloud.url", New: norm.Cloud.URL}}
		}
		steps = append(steps, step)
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
