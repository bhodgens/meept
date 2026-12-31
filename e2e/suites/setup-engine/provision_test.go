//go:build e2e

package setupengine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/setup"
)

func provisionOpts() setup.Options {
	return setup.Options{
		Role:           setup.Role("local"),
		ModelSource:    setup.ModelSource("local-llama"),
		ModelID:        "lfm-8b-gguf",
		Exposure:       setup.Exposure("loopback"),
		InstallRuntime: true,
		PullModels:     true,
		Service:        setup.ServiceOptions{Install: true, Scope: "user"},
		Cloud:          setup.CloudOptions{Join: true, URL: "https://hosted.meept.dev"},
	}
}

func stepByID(t *testing.T, plan *setup.Plan, id string) setup.Step {
	t.Helper()
	for _, st := range plan.Steps {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("plan has no step %q; steps=%v", id, stepIDs(plan))
	return setup.Step{}
}

func stepIDs(plan *setup.Plan) []string {
	out := make([]string, 0, len(plan.Steps))
	for _, st := range plan.Steps {
		out = append(out, st.ID)
	}
	return out
}

// setup-engine-05: provisioning step flags. InstallRuntime=true yields a
// runtime step with Action=create, Confirm, LocalOnly and a pinned version in
// its changes; PullModels=true yields a model step Action=create; service
// install yields Action=create with Confirm+LocalOnly; Cloud.Join yields a
// cloud step Action=create. No "no-op in engine core" warnings remain.
func TestBuildPlanProvisioningSteps(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	plan, err := setup.BuildPlan(ctx, env, provisionOpts())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

	runtimeStep := stepByID(t, plan, "runtime")
	if runtimeStep.Action != setup.ActionCreate {
		t.Fatalf("runtime action = %q, want create", runtimeStep.Action)
	}
	if !runtimeStep.Confirm || !runtimeStep.LocalOnly {
		t.Fatalf("runtime step Confirm=%v LocalOnly=%v, want both true", runtimeStep.Confirm, runtimeStep.LocalOnly)
	}
	if len(runtimeStep.Changes) == 0 {
		t.Fatal("runtime step carries no pinned version/sha change")
	}
	hasVersion, hasShaSlot := false, false
	for _, ch := range runtimeStep.Changes {
		if strings.HasPrefix(ch.Path, "deps/llama.cpp/") && strings.TrimSpace(ch.New) != "" {
			hasVersion = true
		}
		if strings.HasPrefix(ch.Path, "runtime:sha256:") {
			hasShaSlot = true
		}
	}
	if !hasVersion || !hasShaSlot {
		t.Fatalf("runtime changes = %+v, want a pinned version change and a sha256 slot", runtimeStep.Changes)
	}
	for _, w := range runtimeStep.Warnings {
		if strings.Contains(w, "no-op") {
			t.Fatalf("runtime step still carries engine-core no-op warning: %q", w)
		}
	}

	modelStep := stepByID(t, plan, "model")
	if modelStep.Action != setup.ActionCreate {
		t.Fatalf("model action = %q, want create", modelStep.Action)
	}
	if modelStep.Confirm {
		t.Fatal("model step Confirm = true, want false")
	}

	serviceStep := stepByID(t, plan, "service")
	if serviceStep.Action != setup.ActionCreate {
		t.Fatalf("service action = %q, want create", serviceStep.Action)
	}
	if !serviceStep.Confirm || !serviceStep.LocalOnly {
		t.Fatalf("service step Confirm=%v LocalOnly=%v, want both true", serviceStep.Confirm, serviceStep.LocalOnly)
	}

	cloudStep := stepByID(t, plan, "cloud")
	if cloudStep.Action != setup.ActionCreate {
		t.Fatalf("cloud action = %q, want create", cloudStep.Action)
	}
	for _, w := range plan.Warnings {
		if strings.Contains(w, "no-op") {
			t.Fatalf("plan still carries engine-core no-op warning: %q", w)
		}
	}
}

// setup-engine-06: completed step ids in setup.json5 turn the provisioning
// steps noop in a fresh plan.
func TestProvisioningStepsNoopAfterCompleted(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	st, err := setup.LoadState(env)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	st.Completed = []string{"config", "runtime", "model", "service", "cloud"}
	if err := setup.SaveState(env, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	plan, err := setup.BuildPlan(ctx, env, provisionOpts())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	for _, id := range []string{"runtime", "model", "service", "cloud"} {
		step := stepByID(t, plan, id)
		if step.Action != setup.ActionNoop {
			t.Fatalf("step %s action = %q after completed state, want noop", id, step.Action)
		}
	}
}

// setup-engine-07: RealEnv.Probe sends a live one-token chat completion to the
// resolved provider config; Verify surfaces the probe in ModelProbe.
func TestRealEnvProbe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]any{
			"id":      "chatcmpl-setup-probe",
			"object":  "chat.completion",
			"created": 1,
			"model":   "test-model",
			"choices": []map[string]any{
				{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "ok"}},
			},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Errorf("encode probe response: %v", err)
		}
	}))
	defer srv.Close()

	models := fmt.Sprintf(`{
  "model": "local-gguf/test-model",
  "providers": {
    "local-gguf": {
      "api": "openai",
      "options": {
        "baseURL": %q,
        "noAuth": true
      },
      "models": {
        "test-model": {
          "name": "test-model"
        }
      }
    }
  }
}
`, srv.URL+"/v1")
	if err := os.WriteFile(filepath.Join(home, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write models.json5: %v", err)
	}

	env := &setup.RealEnv{}
	ctx := context.Background()
	probe, err := env.Probe(ctx, "")
	if err != nil {
		t.Fatalf("Probe returned error: %v", err)
	}
	if probe == nil {
		t.Fatal("Probe returned nil result")
	}
	if !probe.OK {
		t.Fatalf("Probe = %+v, want OK=true", probe)
	}
	if strings.TrimSpace(probe.Model) == "" {
		t.Fatalf("Probe = %+v, want a non-empty Model", probe)
	}

	verify, err := setup.Verify(ctx, env)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if verify.ModelProbe == nil {
		t.Fatal("Verify.ModelProbe is nil, want the probe result")
	}
	if !verify.ModelProbe.OK || strings.TrimSpace(verify.ModelProbe.Model) == "" {
		t.Fatalf("Verify.ModelProbe = %+v, want OK=true and a non-empty Model", verify.ModelProbe)
	}
}

// setup-engine-08: RealEnv.InstallService returns an actionable error naming
// the hook when unset; with SetServiceInstaller wired, Apply's service step
// calls it and records the step in state so a fresh plan shows noop.
func TestServiceInstallerHook(t *testing.T) {
	ctx := context.Background()
	setup.SetServiceInstaller(nil)
	t.Cleanup(func() { setup.SetServiceInstaller(nil) })
	env := newEnv(t)

	err := env.InstallService(ctx, "user")
	if err == nil {
		t.Fatal("InstallService with unset hook returned nil error")
	}
	if !strings.Contains(err.Error(), "SetServiceInstaller") {
		t.Fatalf("InstallService error = %q, want it to name SetServiceInstaller", err.Error())
	}
	if !strings.Contains(err.Error(), "meept-daemon service install") {
		t.Fatalf("InstallService error = %q, want it to name the manual command", err.Error())
	}

	var called bool
	var gotScope string
	setup.SetServiceInstaller(func(ctx context.Context, scope string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		called = true
		gotScope = scope
		return nil
	})

	opts := applyOpts()
	opts.Service = setup.ServiceOptions{Install: true, Scope: "user"}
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
	if !called {
		t.Fatal("service installer hook was not called by Apply's service step")
	}
	if gotScope != "user" {
		t.Fatalf("installer scope = %q, want user", gotScope)
	}
	var serviceStatus string
	for _, r := range res.Results {
		if r.ID == "service" {
			serviceStatus = r.Status
		}
	}
	if serviceStatus != "done" {
		t.Fatalf("service step result status = %q, want done", serviceStatus)
	}

	fresh, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan after Apply: %v", err)
	}
	if got := stepByID(t, fresh, "service").Action; got != setup.ActionNoop {
		t.Fatalf("service step action after Apply = %q, want noop", got)
	}
}

// setup-engine-09: Cloud.Join plans a create step and Apply records the Cloud
// options in $MEEPT_HOME/setup.json5; a fresh plan then shows cloud noop.
func TestCloudJoinRecordsState(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()

	opts := applyOpts()
	opts.Cloud = setup.CloudOptions{Join: true, URL: "https://hosted.meept.dev"}
	plan, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if got := stepByID(t, plan, "cloud").Action; got != setup.ActionCreate {
		t.Fatalf("cloud action = %q, want create", got)
	}
	res, err := setup.Apply(ctx, env, plan, noProgress)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res == nil || !res.OK {
		t.Fatalf("Apply = %+v, want OK=true", res)
	}
	st, err := setup.LoadState(env)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !st.Cloud.Join || st.Cloud.URL != "https://hosted.meept.dev" {
		t.Fatalf("state Cloud = %+v, want join=true url=https://hosted.meept.dev", st.Cloud)
	}
	fresh, err := setup.BuildPlan(ctx, env, opts)
	if err != nil {
		t.Fatalf("BuildPlan after Apply: %v", err)
	}
	if got := stepByID(t, fresh, "cloud").Action; got != setup.ActionNoop {
		t.Fatalf("cloud action after Apply = %q, want noop", got)
	}
}
