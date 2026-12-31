//go:build e2e

// Package setupengine covers the C1 setup engine contract and C6 state file:
// BuildPlan is pure and redacts secrets, plan IDs are single-use with a 5
// minute TTL, Apply is idempotent, and $MEEPT_HOME/setup.json5 carries the
// instance_id.
package setupengine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/tailscale/hujson"
)

// newEnv anchors the real setup environment at a throwaway MEEPT_HOME.
// RealEnv's zero value resolves MEEPT_HOME, config paths, the credential
// store, and the model store from the process environment.
func newEnv(t *testing.T) setup.Env {
	t.Helper()
	t.Setenv("MEEPT_HOME", t.TempDir())
	return &setup.RealEnv{}
}

func cloudOpts() setup.Options {
	return setup.Options{
		Role:        setup.Role("local"),
		ModelSource: setup.ModelSource("cloud"),
		ModelID:     "gpt-image-1",
		ProviderID:  "openai",
		Exposure:    setup.Exposure("loopback"),
	}
}

func applyOpts() setup.Options {
	return setup.Options{
		Role:        setup.Role("local"),
		ModelSource: setup.ModelSource("manual"),
		ModelID:     "manual/example-model",
		BaseURL:     "http://127.0.0.1:8080/v1",
		Exposure:    setup.Exposure("loopback"),
	}
}

func noProgress(setup.StepResult) {}

// snapshotDir captures every regular file under dir (relative path -> bytes)
// so a purity test can prove nothing was written.
func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", dir, err)
	}
	return out
}

func assertSameSnapshot(t *testing.T, before, after map[string]string, context string) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("%s changed the file set under MEEPT_HOME: before=%v after=%v", context, keysOf(before), keysOf(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s modified %s under MEEPT_HOME", context, k)
		}
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// setup-engine-01: BuildPlan is pure (no writes under MEEPT_HOME) and a cloud
// credential option produces a plan with no secret text anywhere: planted
// process-env and credential-store keys never appear, and any Secret change
// is redacted to New="***".
func TestBuildPlanPureAndRedacted(t *testing.T) {
	const (
		envSecret   = "sk-env-planted-secret"
		storeSecret = "sk-store-planted-secret"
	)
	env := newEnv(t)
	home := os.Getenv("MEEPT_HOME")
	t.Setenv("OPENAI_API_KEY", envSecret)

	store, err := llm.NewCredentialStore(home)
	if err != nil {
		t.Fatalf("NewCredentialStore(%s): %v", home, err)
	}
	if err := store.Set("openai", storeSecret); err != nil {
		t.Fatalf("credential store Set(openai): %v", err)
	}
	llm.SetCredentialStore(store)
	t.Cleanup(func() { llm.SetCredentialStore(nil) })

	before := snapshotDir(t, home)
	plan, err := setup.BuildPlan(context.Background(), env, cloudOpts())
	if err != nil {
		t.Fatalf("BuildPlan(cloud option): %v", err)
	}
	after := snapshotDir(t, home)
	assertSameSnapshot(t, before, after, "BuildPlan")

	if plan == nil {
		t.Fatal("BuildPlan returned a nil plan")
	}
	if plan.ID == "" {
		t.Fatal("BuildPlan returned an empty plan ID")
	}
	if plan.CreatedAt.IsZero() {
		t.Fatal("BuildPlan returned a zero CreatedAt")
	}
	if len(plan.Steps) == 0 {
		t.Fatal("BuildPlan(cloud option) produced zero steps")
	}

	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	for _, secret := range []string{envSecret, storeSecret} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("plan JSON leaked planted secret %q:\n%s", secret, raw)
		}
		for _, w := range plan.Warnings {
			if strings.Contains(w, secret) {
				t.Fatalf("plan warning leaked planted secret %q: %q", secret, w)
			}
		}
	}
	for _, st := range plan.Steps {
		for _, ch := range st.Changes {
			for _, secret := range []string{envSecret, storeSecret} {
				if strings.Contains(ch.Old, secret) || strings.Contains(ch.New, secret) {
					t.Fatalf("step %s change %s leaked planted secret %q (old=%q new=%q)", st.ID, ch.Path, secret, ch.Old, ch.New)
				}
				if strings.Contains(ch.Path, secret) {
					t.Fatalf("step %s change path leaked planted secret %q", st.ID, secret)
				}
			}
			if ch.Secret && ch.New != "***" {
				t.Fatalf("step %s change %s is Secret=true but New=%q, want \"***\"", st.ID, ch.Path, ch.New)
			}
		}
	}
}

// setup-engine-02: plan IDs are single-use with a 5 minute TTL. Replaying a
// used plan ID returns the prior result; an unknown ID is rejected; a plan
// whose CreatedAt is older than the 5 minute TTL is rejected.
func TestPlanSingleUseAndExpired(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	plan, err := setup.BuildPlan(ctx, env, applyOpts())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	first, err := setup.Apply(ctx, env, plan, noProgress)
	if err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if first == nil || !first.OK {
		t.Fatalf("first Apply = %+v, want OK=true", first)
	}

	// Replaying an already-used plan ID returns the prior result, not a
	// second execution and not an error.
	replay, err := setup.Apply(ctx, env, plan, noProgress)
	if err != nil {
		t.Fatalf("replay of used plan ID returned error, want the prior result: %v", err)
	}
	if replay == nil {
		t.Fatal("replay of used plan ID returned nil result")
	}
	if replay.OK != first.OK || replay.RunID != first.RunID {
		t.Fatalf("replay result = {RunID:%q OK:%v}, want prior {RunID:%q OK:%v}", replay.RunID, replay.OK, first.RunID, first.OK)
	}
	if len(replay.Results) != len(first.Results) {
		t.Fatalf("replay results len = %d, want prior %d", len(replay.Results), len(first.Results))
	}

	// An unknown plan ID is rejected.
	unknown := &setup.Plan{ID: "setup-engine-unknown-plan-id", CreatedAt: time.Now()}
	if res, err := setup.Apply(ctx, env, unknown, noProgress); err == nil {
		t.Fatalf("Apply accepted unknown plan ID; result=%+v", res)
	}

	// A plan past its 5 minute TTL is rejected.
	expired, err := setup.BuildPlan(ctx, env, applyOpts())
	if err != nil {
		t.Fatalf("BuildPlan for expired case: %v", err)
	}
	expired.CreatedAt = time.Now().Add(-10 * time.Minute)
	if res, err := setup.Apply(ctx, env, expired, noProgress); err == nil {
		t.Fatalf("Apply accepted an expired (>5m TTL) plan ID; result=%+v", res)
	}
}

// setup-engine-03: Apply is idempotent. After one successful Apply, a freshly
// built plan for the same options is all noop steps and a second Apply
// succeeds.
func TestApplyIdempotent(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	var progressed []setup.StepResult
	firstPlan, err := setup.BuildPlan(ctx, env, applyOpts())
	if err != nil {
		t.Fatalf("BuildPlan #1: %v", err)
	}
	if len(firstPlan.Steps) == 0 {
		t.Fatal("BuildPlan #1 produced zero steps")
	}
	firstApply, err := setup.Apply(ctx, env, firstPlan, func(r setup.StepResult) {
		progressed = append(progressed, r)
	})
	if err != nil {
		t.Fatalf("Apply #1: %v", err)
	}
	if firstApply == nil || !firstApply.OK {
		t.Fatalf("Apply #1 = %+v, want OK=true", firstApply)
	}

	secondPlan, err := setup.BuildPlan(ctx, env, applyOpts())
	if err != nil {
		t.Fatalf("BuildPlan #2: %v", err)
	}
	for _, st := range secondPlan.Steps {
		if got := string(st.Action); got != "noop" {
			t.Fatalf("second plan step %s action = %q, want noop (Apply is idempotent)", st.ID, got)
		}
	}

	secondApply, err := setup.Apply(ctx, env, secondPlan, noProgress)
	if err != nil {
		t.Fatalf("Apply #2: %v", err)
	}
	if secondApply == nil || !secondApply.OK {
		t.Fatalf("Apply #2 = %+v, want OK=true", secondApply)
	}
}

// setup-engine-04: setup state lives at $MEEPT_HOME/setup.json5 with
// instance_id, is written at mode 0600, and Detect reports the same instance
// id and the applied role/exposure.
func TestSetupStateFile(t *testing.T) {
	env := newEnv(t)
	home := os.Getenv("MEEPT_HOME")
	ctx := context.Background()

	plan, err := setup.BuildPlan(ctx, env, applyOpts())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	res, err := setup.Apply(ctx, env, plan, noProgress)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res == nil || !res.OK {
		t.Fatalf("Apply = %+v, want OK=true", res)
	}

	statePath := filepath.Join(home, "setup.json5")
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("setup state file missing at %s: %v", statePath, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("%s mode = %o, want 0600", statePath, got)
	}

	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s: %v", statePath, err)
	}
	if !strings.Contains(string(raw), "instance_id") {
		t.Fatalf("%s has no instance_id:\n%s", statePath, raw)
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		t.Fatalf("%s is not valid JSON5: %v\n%s", statePath, err, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal(std, &doc); err != nil {
		t.Fatalf("decode %s: %v\n%s", statePath, err, raw)
	}
	instanceID, _ := doc["instance_id"].(string)
	if strings.TrimSpace(instanceID) == "" {
		t.Fatalf("%s instance_id = %v, want a non-empty pkg/id.Generate() value:\n%s", statePath, doc["instance_id"], raw)
	}

	state, err := setup.Detect(ctx, env)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if state == nil {
		t.Fatal("Detect returned nil state")
	}
	if state.InstanceID != instanceID {
		t.Fatalf("Detect instance_id = %q, want persisted %q", state.InstanceID, instanceID)
	}
	if state.Role != setup.Role("local") {
		t.Fatalf("Detect role = %q, want local", state.Role)
	}
	if state.Exposure != setup.Exposure("loopback") {
		t.Fatalf("Detect exposure = %q, want loopback", state.Exposure)
	}
	if state.UpdatedAt.IsZero() {
		t.Fatal("Detect UpdatedAt is zero; state was never persisted")
	}
}

// setup-engine-10: manual endpoints validate the base URL and model id at plan
// time: missing base_url, a non-http scheme, and a missing model_id are all
// rejected with field-naming errors.
func TestBuildPlanManualValidation(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	base := setup.Options{
		Role:        setup.RoleLocal,
		ModelSource: setup.ModelSourceManual,
		ModelID:     "example-model",
		BaseURL:     "http://127.0.0.1:8080/v1",
		Exposure:    setup.ExposureLoopback,
	}
	noBaseURL := base
	noBaseURL.BaseURL = ""
	if _, err := setup.BuildPlan(ctx, env, noBaseURL); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("BuildPlan manual without base_url error = %v, want an error naming base_url", err)
	}
	badScheme := base
	badScheme.BaseURL = "ftp://example.invalid/v1"
	if _, err := setup.BuildPlan(ctx, env, badScheme); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("BuildPlan manual with non-http scheme error = %v, want an error naming base_url", err)
	}
	noModel := base
	noModel.ModelID = ""
	if _, err := setup.BuildPlan(ctx, env, noModel); err == nil || !strings.Contains(err.Error(), "model_id") {
		t.Fatalf("BuildPlan manual without model_id error = %v, want an error naming model_id", err)
	}
}

// setup-engine-11: applying a manual endpoint plan writes the provider's
// options.baseURL and options.noAuth (no credential available), records
// /model, and a fresh plan for the same options is all noop.
func TestManualEndpointApplyWritesConfigAndIsIdempotent(t *testing.T) {
	env := newEnv(t)
	home := os.Getenv("MEEPT_HOME")
	t.Setenv("MANUAL_API_KEY", "")
	ctx := context.Background()
	opts := applyOpts()

	plan, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	res, err := setup.Apply(ctx, env, plan, noProgress)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res == nil || !res.OK {
		t.Fatalf("Apply = %+v, want OK=true", res)
	}

	raw, err := os.ReadFile(filepath.Join(home, "models.json5"))
	if err != nil {
		t.Fatalf("read models.json5: %v", err)
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		t.Fatalf("models.json5 is not valid JSON5: %v\n%s", err, raw)
	}
	var doc struct {
		Model     string `json:"model"`
		Providers map[string]struct {
			API     string `json:"api"`
			Options struct {
				BaseURL string `json:"baseURL"`
				NoAuth  bool   `json:"noAuth"`
				APIKey  string `json:"apiKey"`
			} `json:"options"`
			Models map[string]struct {
				Name string `json:"name"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(std, &doc); err != nil {
		t.Fatalf("decode models.json5: %v\n%s", err, raw)
	}
	if doc.Model != "manual/example-model" {
		t.Fatalf("models.json5 model = %q, want manual/example-model", doc.Model)
	}
	provider, ok := doc.Providers["manual"]
	if !ok {
		t.Fatalf("models.json5 has no manual provider; providers: %v", doc.Providers)
	}
	if provider.API != "openai" {
		t.Fatalf("manual provider api = %q, want openai", provider.API)
	}
	if provider.Options.BaseURL != "http://127.0.0.1:8080/v1" {
		t.Fatalf("manual provider options.baseURL = %q, want http://127.0.0.1:8080/v1", provider.Options.BaseURL)
	}
	if !provider.Options.NoAuth {
		t.Fatal("manual provider options.noAuth = false, want true with no credential")
	}
	if provider.Options.APIKey != "" {
		t.Fatalf("manual provider options.apiKey = %q, want empty when no credential is available", provider.Options.APIKey)
	}
	if got := provider.Models["example-model"].Name; got != "example-model" {
		t.Fatalf("manual provider model example-model name = %q, want example-model", got)
	}

	fresh, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan after Apply: %v", err)
	}
	for _, st := range fresh.Steps {
		if st.Action != setup.ActionNoop {
			t.Fatalf("fresh plan step %s action = %q, want noop", st.ID, st.Action)
		}
	}
}

// setup-engine-05: manual endpoints carry an explicit chat transport choice.
// api=anthropic validates, the plan's config changes name the transport, and
// Apply writes provider api "anthropic_messages" + options.baseURL + noAuth
// with an idempotent fresh plan; switching transports is an update step and
// rewrites the provider api.
func TestManualEndpointAnthropicTransport(t *testing.T) {
	env := newEnv(t)
	home := os.Getenv("MEEPT_HOME")
	t.Setenv("MANUAL_API_KEY", "")
	ctx := context.Background()

	opts := applyOpts()
	opts.API = "Anthropic_Messages" // case-insensitive alias normalizes to anthropic

	plan, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan(manual anthropic): %v", err)
	}
	if plan.Options.API != "anthropic" {
		t.Fatalf("plan.Options.API = %q, want anthropic", plan.Options.API)
	}
	if !planMentionsChange(plan, "models.json5:providers.manual.api", "anthropic_messages") {
		t.Fatalf("manual anthropic plan config changes do not mention the transport:\n%+v", plan.Steps)
	}
	if res, err := setup.Apply(ctx, env, plan, noProgress); err != nil || res == nil || !res.OK {
		t.Fatalf("Apply(manual anthropic) = %+v, %v; want OK=true", res, err)
	}

	provider := readManualProvider(t, home)
	if provider.API != "anthropic_messages" {
		t.Fatalf("manual provider api = %q, want anthropic_messages", provider.API)
	}
	if provider.Options.BaseURL != "http://127.0.0.1:8080/v1" {
		t.Fatalf("manual provider options.baseURL = %q, want http://127.0.0.1:8080/v1", provider.Options.BaseURL)
	}
	if !provider.Options.NoAuth {
		t.Fatal("manual provider options.noAuth = false, want true with no credential")
	}

	fresh, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan after anthropic apply: %v", err)
	}
	for _, st := range fresh.Steps {
		if st.Action != setup.ActionNoop {
			t.Fatalf("fresh plan step %s action = %q, want noop", st.ID, st.Action)
		}
	}

	// Switching the transport on the existing provider is an update step.
	switchOpts := applyOpts()
	switchOpts.API = "openai"
	switchPlan, err := setup.BuildPlan(ctx, env, switchOpts)
	if err != nil {
		t.Fatalf("BuildPlan(manual openai switch): %v", err)
	}
	if !planMentionsChange(switchPlan, "models.json5:providers.manual.api", "openai") {
		t.Fatalf("manual openai switch plan does not mention the transport change:\n%+v", switchPlan.Steps)
	}
	if res, err := setup.Apply(ctx, env, switchPlan, noProgress); err != nil || res == nil || !res.OK {
		t.Fatalf("Apply(manual openai switch) = %+v, %v; want OK=true", res, err)
	}
	provider = readManualProvider(t, home)
	if provider.API != "openai" {
		t.Fatalf("manual provider api after switch = %q, want openai", provider.API)
	}
	fresh, err = setup.BuildPlan(ctx, env, switchOpts)
	if err != nil {
		t.Fatalf("BuildPlan after openai switch: %v", err)
	}
	for _, st := range fresh.Steps {
		if st.Action != setup.ActionNoop {
			t.Fatalf("fresh plan step %s action = %q, want noop after switch", st.ID, st.Action)
		}
	}
}

// setup-engine-06: invalid manual api values and api on a non-manual model
// source are rejected at plan time.
func TestManualEndpointAPIValidation(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	invalid := applyOpts()
	invalid.API = "soap"
	if _, err := setup.BuildPlan(ctx, env, invalid); err == nil || !strings.Contains(err.Error(), "api") {
		t.Fatalf("BuildPlan(manual invalid api) error = %v, want an error naming api", err)
	}

	nonManual := cloudOpts()
	nonManual.API = "openai"
	if _, err := setup.BuildPlan(ctx, env, nonManual); err == nil || !strings.Contains(err.Error(), "api") {
		t.Fatalf("BuildPlan(cloud with api) error = %v, want an error naming api", err)
	}
}

// setup-engine-07: models.json5 provider api drives chat transport selection.
// A provider whose id and baseURL are not anthropic-shaped selects the
// Anthropic client when its api is anthropic_messages (or anthropic), while
// the legacy provider-id and baseURL heuristics keep working.
func TestChatTransportForProviderAPI(t *testing.T) {
	cases := []struct {
		name string
		cfg  *llm.ModelConfig
		want string
	}{
		{
			name: "provider api anthropic_messages non-anthropic-shaped",
			cfg:  &llm.ModelConfig{ProviderID: "gateway", BaseURL: "http://127.0.0.1:9000/v1", ProviderAPI: "anthropic_messages"},
			want: "anthropic",
		},
		{
			name: "provider api anthropic case-insensitive",
			cfg:  &llm.ModelConfig{ProviderID: "gateway", BaseURL: "http://127.0.0.1:9000/v1", ProviderAPI: " ANTHROPIC "},
			want: "anthropic",
		},
		{
			name: "provider api openai",
			cfg:  &llm.ModelConfig{ProviderID: "gateway", BaseURL: "http://127.0.0.1:9000/v1", ProviderAPI: "openai"},
			want: "openai",
		},
		{
			name: "legacy provider id anthropic",
			cfg:  &llm.ModelConfig{ProviderID: "anthropic", BaseURL: "http://127.0.0.1:9000/v1"},
			want: "anthropic",
		},
		{
			name: "legacy baseURL heuristic",
			cfg:  &llm.ModelConfig{ProviderID: "custom", BaseURL: "https://api.anthropic.com/v1"},
			want: "anthropic",
		},
		{
			name: "default openai",
			cfg:  &llm.ModelConfig{ProviderID: "gateway", BaseURL: "http://127.0.0.1:9000/v1"},
			want: "openai",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := llm.ChatTransportFor(tc.cfg); got != tc.want {
				t.Fatalf("ChatTransportFor(%+v) = %q, want %q", tc.cfg, got, tc.want)
			}
		})
	}
}

func planMentionsChange(plan *setup.Plan, path, newValue string) bool {
	for _, step := range plan.Steps {
		for _, change := range step.Changes {
			if change.Path == path && change.New == newValue {
				return true
			}
		}
	}
	return false
}

type manualProviderView struct {
	API     string `json:"api"`
	Options struct {
		BaseURL string `json:"baseURL"`
		NoAuth  bool   `json:"noAuth"`
		APIKey  string `json:"apiKey"`
	} `json:"options"`
	Models map[string]struct {
		Name string `json:"name"`
	} `json:"models"`
}

func readManualProvider(t *testing.T, home string) manualProviderView {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "models.json5"))
	if err != nil {
		t.Fatalf("read models.json5: %v", err)
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		t.Fatalf("models.json5 is not valid JSON5: %v\n%s", err, raw)
	}
	var doc struct {
		Providers map[string]manualProviderView `json:"providers"`
	}
	if err := json.Unmarshal(std, &doc); err != nil {
		t.Fatalf("decode models.json5: %v\n%s", err, raw)
	}
	provider, ok := doc.Providers["manual"]
	if !ok {
		t.Fatalf("models.json5 has no manual provider; providers: %v", doc.Providers)
	}
	return provider
}
