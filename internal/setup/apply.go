package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/pkg/id"
)

// planTTL is the maximum age of a plan accepted by Apply.
const planTTL = 5 * time.Minute

type planRecord struct {
	running bool
	done    bool
	result  *ApplyResult
}

var (
	planMu      sync.Mutex
	planRecords = map[string]*planRecord{}
)

func registerPlan(planID string) {
	planMu.Lock()
	planRecords[planID] = &planRecord{}
	planMu.Unlock()
}

// Apply executes a plan built by BuildPlan. Plan IDs are single-use: replaying
// a used plan returns the stored result; unknown, running, or expired plans
// error. Steps execute through Env and configwrite.Edit, and setup state is
// written to $MEEPT_HOME/setup.json5.
func Apply(ctx context.Context, env Env, plan *Plan, progress func(StepResult)) (*ApplyResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("setup: apply: %w", err)
	}
	if env == nil {
		return nil, fmt.Errorf("setup: apply: nil env")
	}
	if plan == nil || strings.TrimSpace(plan.ID) == "" {
		return nil, fmt.Errorf("setup: apply: nil plan or empty plan id")
	}
	if progress == nil {
		progress = func(StepResult) {}
	}

	planMu.Lock()
	rec, ok := planRecords[plan.ID]
	if !ok {
		planMu.Unlock()
		return nil, fmt.Errorf("setup: apply: unknown plan id %q", plan.ID)
	}
	if rec.done {
		res := cloneApplyResult(rec.result)
		planMu.Unlock()
		return res, nil
	}
	if rec.running {
		planMu.Unlock()
		return nil, fmt.Errorf("setup: apply: plan %q is already running", plan.ID)
	}
	if time.Since(plan.CreatedAt) > planTTL {
		planMu.Unlock()
		return nil, fmt.Errorf("setup: apply: plan %q expired (ttl %s)", plan.ID, planTTL)
	}
	rec.running = true
	planMu.Unlock()

	finished := false
	defer func() {
		if finished {
			return
		}
		planMu.Lock()
		rec.running = false
		planMu.Unlock()
	}()

	result := &ApplyResult{
		RunID:   id.Generate("setup-run-"),
		OK:      true,
		Results: []StepResult{},
	}
	for _, step := range plan.Steps {
		progress(StepResult{ID: step.ID, Status: "running", Message: step.Title})
		sr := runStep(ctx, env, plan, step)
		result.Results = append(result.Results, sr)
		progress(sr)
		if sr.Status == "failed" {
			result.OK = false
			break
		}
	}

	if result.OK {
		if err := recordSetupState(env, plan, result.Results); err != nil {
			return result, err
		}
	}

	verify, err := Verify(ctx, env)
	if err != nil {
		return result, fmt.Errorf("setup: verify after apply: %w", err)
	}
	result.Verify = verify

	planMu.Lock()
	rec.done = true
	rec.running = false
	rec.result = cloneApplyResult(result)
	planMu.Unlock()
	finished = true
	return result, nil
}

func runStep(ctx context.Context, env Env, plan *Plan, step Step) StepResult {
	if err := ctx.Err(); err != nil {
		return StepResult{ID: step.ID, Status: "failed", Message: err.Error()}
	}
	if step.Action == ActionNoop {
		return StepResult{ID: step.ID, Status: "done", Message: "no changes"}
	}
	switch step.Kind {
	case StepKindConfig:
		if err := applyConfig(env, plan.Options); err != nil {
			return StepResult{ID: step.ID, Status: "failed", Message: err.Error()}
		}
		return StepResult{ID: step.ID, Status: "done", Message: "configuration written"}
	case StepKindCredential:
		return applyCredential(env, plan.Options, step)
	case StepKindRuntime:
		if err := env.InstallRuntime(ctx, plan.Options.ModelSource); err != nil {
			return StepResult{ID: step.ID, Status: "failed", Message: err.Error()}
		}
		return StepResult{ID: step.ID, Status: "done", Message: "local runtime installed"}
	case StepKindModel:
		switch plan.Options.ModelSource {
		case ModelSourceManual:
			return StepResult{ID: step.ID, Status: "skipped", Message: "no local pull needed for manual endpoints"}
		case ModelSourceCloud:
			return StepResult{ID: step.ID, Status: "skipped", Message: "no local pull needed for cloud models"}
		}
		if err := env.PullModel(ctx, plan.Options.ModelSource, plan.Options.ModelID, nil); err != nil {
			return StepResult{ID: step.ID, Status: "failed", Message: err.Error()}
		}
		return StepResult{ID: step.ID, Status: "done", Message: "model weights pulled"}
	case StepKindService:
		if err := env.InstallService(ctx, plan.Options.Service.Scope); err != nil {
			return StepResult{ID: step.ID, Status: "failed", Message: err.Error()}
		}
		return StepResult{ID: step.ID, Status: "done", Message: "service installed (" + plan.Options.Service.Scope + " scope)"}
	case StepKindCloud:
		return StepResult{ID: step.ID, Status: "done", Message: "cloud options recorded in setup state"}
	default:
		return StepResult{ID: step.ID, Status: "done", Message: "no changes"}
	}
}

func applyCredential(env Env, opts Options, step Step) StepResult {
	provider := opts.providerID()
	store, err := env.CredentialStore()
	if err != nil {
		return StepResult{ID: step.ID, Status: "failed", Message: fmt.Sprintf("open credential store: %v", err)}
	}
	if key, ok := store.Get(provider); ok && strings.TrimSpace(key) != "" {
		return StepResult{ID: step.ID, Status: "done", Message: "credential already present"}
	}
	envVar := catalogEnvVar(opts)
	if envVar != "" {
		if value, ok := env.LookupEnv(envVar); ok && strings.TrimSpace(value) != "" {
			if err := store.Set(provider, value); err != nil {
				return StepResult{ID: step.ID, Status: "failed", Message: fmt.Sprintf("store credential: %v", err)}
			}
			return StepResult{ID: step.ID, Status: "done", Message: "credential stored from " + envVar}
		}
	}
	return StepResult{
		ID:      step.ID,
		Status:  "skipped",
		Message: "no credential value available; set " + envVar + " or write it through the credentials API",
	}
}

func applyConfig(env Env, opts Options) error {
	path := filepath.Join(env.Home(), "models.json5")
	if !env.FileExists(path) {
		if err := env.WriteFileAtomic(path, []byte("{}\n"), 0o600); err != nil {
			return fmt.Errorf("setup: seed %s: %w", path, err)
		}
	}
	ref := opts.modelRef()
	provider := opts.providerID()
	modelName := modelNameFromRef(ref, provider)

	api := "openai"
	baseURL := ""
	envVar := ""
	noAuth := false
	if opts.ModelSource == ModelSourceManual {
		api = providerAPIForTransport(opts.API)
		baseURL = opts.BaseURL
		hasCredential := false
		store, err := env.CredentialStore()
		if err != nil {
			return fmt.Errorf("setup: open credential store: %w", err)
		}
		if key, ok := store.Get(provider); ok && strings.TrimSpace(key) != "" {
			hasCredential = true
		}
		envVar = catalogEnvVar(opts)
		if !hasCredential && envVar != "" {
			if value, ok := env.LookupEnv(envVar); ok && strings.TrimSpace(value) != "" {
				hasCredential = true
			}
		}
		if !hasCredential {
			envVar = ""
			noAuth = true
		}
	} else if entry, ok := catalogLookup(opts.ModelSource, provider); ok {
		if entry.API != "" {
			api = entry.API
		}
		baseURL = entry.BaseURL
		envVar = entry.EnvVar
		noAuth = entry.NoAuth
	}
	if opts.ModelSource != ModelSourceManual && envVar == "" && !noAuth {
		envVar = defaultEnvVar(provider)
	}

	return configwrite.Edit(path, func(v *hujson.Value) error {
		providerPath := "/providers/" + escapeJSONPointer(provider)
		modelPath := providerPath + "/models/" + escapeJSONPointer(modelName)
		ops := []map[string]any{{"op": "add", "path": "/model", "value": ref}}
		switch {
		case v.Find("/providers") == nil:
			ops = append(ops, map[string]any{
				"op":    "add",
				"path":  "/providers",
				"value": map[string]any{provider: providerEntryMap(api, baseURL, envVar, noAuth, modelName)},
			})
		case v.Find(providerPath) == nil:
			ops = append(ops, map[string]any{
				"op":    "add",
				"path":  providerPath,
				"value": providerEntryMap(api, baseURL, envVar, noAuth, modelName),
			})
		default:
			if opts.ModelSource == ModelSourceManual {
				ops = append(ops, map[string]any{
					"op":    "add",
					"path":  providerPath + "/api",
					"value": api,
				})
				optionsPath := providerPath + "/options"
				if v.Find(optionsPath) == nil {
					ops = append(ops, map[string]any{
						"op":    "add",
						"path":  optionsPath,
						"value": providerOptionsMap(baseURL, envVar, noAuth),
					})
				} else {
					ops = append(ops, map[string]any{
						"op":    "add",
						"path":  optionsPath + "/baseURL",
						"value": baseURL,
					})
					if noAuth {
						ops = append(ops, map[string]any{
							"op":    "add",
							"path":  optionsPath + "/noAuth",
							"value": true,
						})
					} else if envVar != "" {
						ops = append(ops, map[string]any{
							"op":    "add",
							"path":  optionsPath + "/apiKey",
							"value": "${" + envVar + "}",
						})
					}
				}
			}
			switch {
			case v.Find(providerPath+"/models") == nil:
				ops = append(ops, map[string]any{
					"op":    "add",
					"path":  providerPath + "/models",
					"value": map[string]any{modelName: map[string]any{"name": modelName}},
				})
			case v.Find(modelPath) == nil:
				ops = append(ops, map[string]any{
					"op":    "add",
					"path":  modelPath,
					"value": map[string]any{"name": modelName},
				})
			}
		}
		patch, err := json.Marshal(ops)
		if err != nil {
			return fmt.Errorf("setup: marshal models patch: %w", err)
		}
		if err := v.Patch(patch); err != nil {
			return fmt.Errorf("setup: patch %s: %w", path, err)
		}
		return nil
	})
}

func providerEntryMap(api, baseURL, envVar string, noAuth bool, modelName string) map[string]any {
	return map[string]any{
		"api":     api,
		"options": providerOptionsMap(baseURL, envVar, noAuth),
		"models":  map[string]any{modelName: map[string]any{"name": modelName}},
	}
}

func providerOptionsMap(baseURL, envVar string, noAuth bool) map[string]any {
	options := map[string]any{}
	if baseURL != "" {
		options["baseURL"] = baseURL
	}
	if noAuth {
		options["noAuth"] = true
	}
	if envVar != "" {
		options["apiKey"] = "${" + envVar + "}"
	}
	return options
}

func escapeJSONPointer(token string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(token)
}

func recordSetupState(env Env, plan *Plan, results []StepResult) error {
	st, err := LoadState(env)
	if err != nil {
		return fmt.Errorf("setup: load state for apply: %w", err)
	}
	st.Role = plan.Options.Role
	st.Exposure = plan.Options.Exposure
	st.Cloud = plan.Options.Cloud
	seen := make(map[string]struct{}, len(st.Completed))
	for _, stepID := range st.Completed {
		seen[stepID] = struct{}{}
	}
	for _, r := range results {
		if r.Status != "done" && r.Status != "skipped" {
			continue
		}
		if _, ok := seen[r.ID]; ok {
			continue
		}
		seen[r.ID] = struct{}{}
		st.Completed = append(st.Completed, r.ID)
	}
	st.UpdatedAt = time.Now()
	if err := SaveState(env, st); err != nil {
		return fmt.Errorf("setup: save state after apply: %w", err)
	}
	return nil
}

func cloneApplyResult(in *ApplyResult) *ApplyResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Results = append([]StepResult(nil), in.Results...)
	if in.Verify != nil {
		verify := *in.Verify
		verify.Checks = append([]Check(nil), in.Verify.Checks...)
		if in.Verify.ModelProbe != nil {
			probe := *in.Verify.ModelProbe
			verify.ModelProbe = &probe
		}
		out.Verify = &verify
	}
	return &out
}
