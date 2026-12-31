//go:build e2e

// Package setupcli covers the `meept setup` CLI command surface
// (docs/plans/20261230-setup-onboarding/03-cli-wizard/01-setup-command.md)
// hermetically through the freshly built CLI binary:
//
//   - TestSetupNonInteractiveLocal: a non-interactive local setup with a
//     cloud provider from an env var exits 0, prints `ok: true` JSON, writes
//     providers.<id> into $MEEPT_HOME/models.json5 and role+completed into
//     $MEEPT_HOME/setup.json5, and never echoes the credential value.
//   - TestSetupSectionModels: after a completed setup, `meept setup models
//     --non-interactive --model local-gguf/lfm-8b-gguf --json` reports exactly
//     one changed step (the model default) and keeps existing providers.
//   - TestSetupHostedPrompt: `meept setup --role client --cloud-url
//     https://hosted.meept.dev --non-interactive --json` records cloud.url in
//     setup.json5 and names the hosted URL in its output. (The frozen command
//     surface defines no --print-prompts/dry-run flag, so the hosted string is
//     asserted from the non-interactive output.)
//   - TestSetupReRunIdempotent: running the same non-interactive setup twice
//     exits 0 the second time and every reported step is `noop`.
//
// RED expectation today: `meept setup` is an unknown command, so the binary
// exits non-zero with an "unknown command" stderr line.
package setupcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/e2e/harness"
)

// testSecret is the planted credential value passed through --provider-env;
// it must never appear in setup output.
const testSecret = "sk-test-cli"

// setupJSON is the stable `meept setup --json` envelope:
// {ok, stage, steps[], verify, state}.
type setupJSON struct {
	OK     bool            `json:"ok"`
	Stage  string          `json:"stage"`
	Steps  []setupStep     `json:"steps"`
	Verify json.RawMessage `json:"verify"`
	State  json.RawMessage `json:"state"`
}

// setupStep is one entry of the envelope's steps[]: the plan step fields
// (id/title/kind/action/changes) with an optional result status.
type setupStep struct {
	ID      string        `json:"id"`
	Title   string        `json:"title"`
	Kind    string        `json:"kind"`
	Action  string        `json:"action"`
	Status  string        `json:"status"`
	Changes []setupChange `json:"changes"`
}

// setupChange is one entry of a step's changes[] (engine setup.Change).
type setupChange struct {
	Path   string `json:"path"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Secret bool   `json:"secret"`
}

// modelsConfig is the slice of $MEEPT_HOME/models.json5 the suite reads back.
type modelsConfig struct {
	Model     string                     `json:"model"`
	Providers map[string]json.RawMessage `json:"providers"`
}

// stateConfig is the slice of $MEEPT_HOME/setup.json5 the suite reads back
// (engine setup.State).
type stateConfig struct {
	Version    int    `json:"version"`
	InstanceID string `json:"instance_id"`
	Role       string `json:"role"`
	Exposure   string `json:"exposure"`
	Cloud      struct {
		Join bool   `json:"join"`
		URL  string `json:"url"`
	} `json:"cloud"`
	Completed []string `json:"completed"`
}

// sandbox is one hermetic world: a throwaway MEEPT_HOME, a throwaway HOME
// (so ~/.meept is unreachable), and a throwaway cwd.
type sandbox struct {
	root      string
	meeptHome string
	home      string
	work      string
}

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	root := t.TempDir()
	sb := sandbox{
		root:      root,
		meeptHome: filepath.Join(root, "meept-home"),
		home:      filepath.Join(root, "home"),
		work:      filepath.Join(root, "work"),
	}
	for _, dir := range []string{sb.meeptHome, sb.home, sb.work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("setup-cli: mkdir %s: %v", dir, err)
		}
	}
	return sb
}

// env builds the subprocess environment: HOME and every MEEPT_* variable
// from the ambient environment are stripped (so the CLI cannot reach the
// real ~/.meept, an ambient daemon, or an ambient config), then HOME and
// MEEPT_HOME are pointed into the temp sandbox and extra is appended.
func (sb sandbox) env(extra map[string]string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+2)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if key == "HOME" || strings.HasPrefix(key, "MEEPT_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+sb.home, "MEEPT_HOME="+sb.meeptHome)
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// cliRun is one CLI invocation's captured surface.
type cliRun struct {
	stdout string
	stderr string
	exit   int
}

// runMeept runs the freshly built CLI binary (harness.CLIPath) inside the
// sandbox with the given extra env vars and returns stdout, stderr, and the
// exit code. It does not fail the test on a non-zero exit (the callers
// assert on exit + output so the RED reason is visible).
func runMeept(t *testing.T, sb sandbox, extra map[string]string, args ...string) cliRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, harness.CLIPath(t), args...)
	cmd.Dir = sb.work
	cmd.Env = sb.env(extra)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("setup-cli: meept %s timed out after 90s\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "), stdout.String(), stderr.String())
	}
	run := cliRun{stdout: stdout.String(), stderr: stderr.String()}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("setup-cli: run meept %s: %v", strings.Join(args, " "), err)
		}
		run.exit = exitErr.ExitCode()
	}
	return run
}

// parseSetupJSON decodes the single JSON object printed by `setup --json`.
func parseSetupJSON(t *testing.T, run cliRun) setupJSON {
	t.Helper()
	raw := strings.TrimSpace(run.stdout)
	if raw == "" {
		t.Fatalf("setup-cli: setup --json printed nothing on stdout\nexit: %d\nstderr:\n%s",
			run.exit, run.stderr)
	}
	var out setupJSON
	if err := json.Unmarshal([]byte(raw), &out); err == nil {
		return out
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		t.Fatalf("setup-cli: setup --json printed no JSON object\nexit: %d\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &out); err != nil {
		t.Fatalf("setup-cli: setup --json output is not valid JSON: %v\nstdout:\n%s", err, run.stdout)
	}
	return out
}

// stepOutcome normalizes a step's planned change action: the engine's
// Step.Action vocabulary is create|update|noop, read from "action" with a
// fallback to "status" for a result-shaped step.
func stepOutcome(s setupStep) string {
	if a := strings.ToLower(strings.TrimSpace(s.Action)); a != "" {
		return a
	}
	return strings.ToLower(strings.TrimSpace(s.Status))
}

// touchesModelDefault reports whether a changed step is the model-default
// step (config/model kind, or a change under models.json5 / model:<ref>).
func touchesModelDefault(s setupStep) bool {
	switch strings.ToLower(strings.TrimSpace(s.Kind)) {
	case "config", "model":
		return true
	}
	switch strings.TrimSpace(s.ID) {
	case "config", "model":
		return true
	}
	for _, c := range s.Changes {
		if strings.Contains(c.Path, "models.json5") || strings.HasPrefix(c.Path, "model:") {
			return true
		}
	}
	return false
}

// readJSON5File parses a JSON5 file (may carry comments/bare keys) at path
// into v.
func readJSON5File(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("setup-cli: read %s: %v", path, err)
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		t.Fatalf("setup-cli: parse JSON5 %s: %v\n%s", path, err, raw)
	}
	if err := json.Unmarshal(std, v); err != nil {
		t.Fatalf("setup-cli: decode %s: %v\n%s", path, err, raw)
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// localSetupArgs is the frozen non-interactive local command from the leaf:
// a cloud provider whose credential comes from the FAKE_KEY env var.
func localSetupArgs() []string {
	return []string{
		"setup", "--non-interactive", "--role", "local",
		"--model-source", "cloud", "--provider", "fake",
		"--provider-env", "FAKE_KEY", "--yes", "--json",
	}
}

func localSetupEnv() map[string]string {
	return map[string]string{"FAKE_KEY": testSecret}
}

// TestSetupNonInteractiveLocal pins the non-interactive local install: exit
// 0, JSON ok:true, models.json5 carries the fake provider, setup.json5 has
// role local with the config step marked complete, and the FAKE_KEY value
// never reaches the output.
func TestSetupNonInteractiveLocal(t *testing.T) {
	sb := newSandbox(t)

	run := runMeept(t, sb, localSetupEnv(), localSetupArgs()...)
	if run.exit != 0 {
		t.Fatalf("meept setup --non-interactive local: exit = %d, want 0 (unknown command or setup failure)\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	if !out.OK {
		t.Fatalf("meept setup --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}
	if strings.Contains(run.stdout, testSecret) || strings.Contains(run.stderr, testSecret) {
		t.Fatalf("setup echoed the credential value from FAKE_KEY (secrets must never be printed)\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}

	var models modelsConfig
	readJSON5File(t, filepath.Join(sb.meeptHome, "models.json5"), &models)
	if _, ok := models.Providers["fake"]; !ok {
		t.Fatalf("models.json5 has no providers.fake after non-interactive setup; providers = %v",
			sortedKeys(models.Providers))
	}

	var st stateConfig
	readJSON5File(t, filepath.Join(sb.meeptHome, "setup.json5"), &st)
	if st.Role != "local" {
		t.Fatalf("setup.json5 role = %q, want %q", st.Role, "local")
	}
	if !contains(st.Completed, "config") {
		t.Fatalf("setup.json5 completed = %v, want it to include %q (setup not recorded complete)",
			st.Completed, "config")
	}

	if len(out.Steps) == 0 {
		t.Fatalf("setup --json steps[] is empty; want the applied steps\nstdout:\n%s", run.stdout)
	}
	changed := 0
	for _, s := range out.Steps {
		switch stepOutcome(s) {
		case "create", "update":
			changed++
		case "noop":
		default:
			t.Fatalf("step %q has outcome %q (action=%q status=%q); want create|update|noop",
				s.ID, stepOutcome(s), s.Action, s.Status)
		}
	}
	if changed == 0 {
		t.Fatalf("first non-interactive setup reported zero changed steps; steps: %+v", out.Steps)
	}
}

// TestSetupSectionModels pins the `setup models` section re-run: after a
// completed setup it exits 0, reports exactly one changed step (the model
// default), updates models.json5's model, and preserves existing providers.
func TestSetupSectionModels(t *testing.T) {
	sb := newSandbox(t)

	seed := runMeept(t, sb, localSetupEnv(), localSetupArgs()...)
	if seed.exit != 0 {
		t.Fatalf("setup-cli: seed setup failed: exit = %d\nstdout:\n%s\nstderr:\n%s",
			seed.exit, seed.stdout, seed.stderr)
	}

	run := runMeept(t, sb, nil,
		"setup", "models", "--non-interactive", "--model", "local-gguf/lfm-8b-gguf", "--json")
	if run.exit != 0 {
		t.Fatalf("meept setup models: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	if !out.OK {
		t.Fatalf("meept setup models --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}
	if len(out.Steps) == 0 {
		t.Fatalf("meept setup models --json: steps[] is empty\nstdout:\n%s", run.stdout)
	}

	var changed []setupStep
	for _, s := range out.Steps {
		switch stepOutcome(s) {
		case "create", "update":
			changed = append(changed, s)
		case "noop":
		default:
			t.Fatalf("step %q has outcome %q (action=%q status=%q); want create|update|noop",
				s.ID, stepOutcome(s), s.Action, s.Status)
		}
	}
	if len(changed) != 1 {
		t.Fatalf("setup models must report exactly one changed step (the model default), got %d: %+v\nstdout:\n%s",
			len(changed), out.Steps, run.stdout)
	}
	if !touchesModelDefault(changed[0]) {
		t.Fatalf("the single changed step %q (kind=%q) does not touch the model default: %+v",
			changed[0].ID, changed[0].Kind, changed[0])
	}

	var models modelsConfig
	readJSON5File(t, filepath.Join(sb.meeptHome, "models.json5"), &models)
	if models.Model != "local-gguf/lfm-8b-gguf" {
		t.Fatalf("models.json5 model = %q, want %q", models.Model, "local-gguf/lfm-8b-gguf")
	}
	if _, ok := models.Providers["fake"]; !ok {
		t.Fatalf("setup models dropped the pre-existing fake provider; providers = %v",
			sortedKeys(models.Providers))
	}
}

// TestSetupHostedPrompt pins the client/hosted option: --role client
// --cloud-url https://hosted.meept.dev exits 0, records cloud.url in
// setup.json5, and names the hosted URL in its output. (The frozen command
// surface has no --print-prompts/dry-run flag, so the interactive wizard's
// hosted.meept.dev text is asserted through the non-interactive output.)
func TestSetupHostedPrompt(t *testing.T) {
	sb := newSandbox(t)
	const hostedURL = "https://hosted.meept.dev"

	run := runMeept(t, sb, nil,
		"setup", "--role", "client", "--cloud-url", hostedURL,
		"--non-interactive", "--json")
	if run.exit != 0 {
		t.Fatalf("meept setup --role client --cloud-url %s: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			hostedURL, run.exit, run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	if !out.OK {
		t.Fatalf("meept setup --role client --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}
	if !strings.Contains(run.stdout, hostedURL) {
		t.Fatalf("setup output does not name the hosted URL %s\nstdout:\n%s", hostedURL, run.stdout)
	}

	var st stateConfig
	readJSON5File(t, filepath.Join(sb.meeptHome, "setup.json5"), &st)
	if st.Cloud.URL != hostedURL {
		t.Fatalf("setup.json5 cloud.url = %q, want %q", st.Cloud.URL, hostedURL)
	}
	if st.Role != "client" {
		t.Fatalf("setup.json5 role = %q, want %q", st.Role, "client")
	}
}

// TestSetupReRunIdempotent pins the re-run contract: a second identical
// non-interactive setup exits 0, ok:true, and every reported step is noop.
func TestSetupReRunIdempotent(t *testing.T) {
	sb := newSandbox(t)

	first := runMeept(t, sb, localSetupEnv(), localSetupArgs()...)
	if first.exit != 0 {
		t.Fatalf("first meept setup: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			first.exit, first.stdout, first.stderr)
	}
	firstOut := parseSetupJSON(t, first)
	if !firstOut.OK {
		t.Fatalf("first meept setup --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			first.stdout, first.stderr)
	}

	second := runMeept(t, sb, localSetupEnv(), localSetupArgs()...)
	if second.exit != 0 {
		t.Fatalf("second identical meept setup: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			second.exit, second.stdout, second.stderr)
	}
	out := parseSetupJSON(t, second)
	if !out.OK {
		t.Fatalf("second meept setup --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			second.stdout, second.stderr)
	}
	if len(out.Steps) == 0 {
		t.Fatalf("second identical setup reported no steps; want every step noop\nstdout:\n%s",
			second.stdout)
	}
	for _, s := range out.Steps {
		if got := stepOutcome(s); got != "noop" {
			t.Fatalf("second identical setup reported step %q as %q, want noop; steps: %+v\nstdout:\n%s",
				s.ID, got, out.Steps, second.stdout)
		}
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// TestSetupManualAnthropicTransport pins the --api manual transport flag:
// `meept setup --model-source manual --api anthropic` writes provider api
// "anthropic_messages" in models.json5, and --api with a non-manual source or
// an invalid value is rejected.
func TestSetupManualAnthropicTransport(t *testing.T) {
	sb := newSandbox(t)

	run := runMeept(t, sb, nil,
		"setup", "--non-interactive", "--role", "local",
		"--model-source", "manual",
		"--base-url", "http://127.0.0.1:1/v1",
		"--model", "manual/example-model",
		"--api", "anthropic",
		"--json")
	if run.exit != 0 {
		t.Fatalf("meept setup manual --api anthropic: exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			run.exit, run.stdout, run.stderr)
	}
	out := parseSetupJSON(t, run)
	if !out.OK {
		t.Fatalf("setup manual --api anthropic --json: ok = false, want true\nstdout:\n%s\nstderr:\n%s",
			run.stdout, run.stderr)
	}

	var models modelsConfig
	readJSON5File(t, filepath.Join(sb.meeptHome, "models.json5"), &models)
	provider, ok := manualProviderField(t, models.Providers["manual"])
	if !ok {
		t.Fatalf("models.json5 has no providers.manual; providers = %v", sortedKeys(models.Providers))
	}
	if provider.API != "anthropic_messages" {
		t.Fatalf("providers.manual.api = %q, want anthropic_messages", provider.API)
	}
	if provider.Options.BaseURL != "http://127.0.0.1:1/v1" {
		t.Fatalf("providers.manual.options.baseURL = %q, want http://127.0.0.1:1/v1", provider.Options.BaseURL)
	}

	nonManual := runMeept(t, sb, localSetupEnv(),
		"setup", "--non-interactive", "--role", "local",
		"--model-source", "cloud", "--provider", "fake",
		"--provider-env", "FAKE_KEY", "--api", "anthropic", "--json")
	if nonManual.exit == 0 {
		t.Fatalf("meept setup --model-source cloud --api anthropic: exit = 0, want non-zero\nstdout:\n%s\nstderr:\n%s",
			nonManual.stdout, nonManual.stderr)
	}
	if !strings.Contains(nonManual.stderr, "--api") {
		t.Fatalf("setup --api with non-manual source stderr = %q, want it to name --api", nonManual.stderr)
	}

	invalid := runMeept(t, sb, nil,
		"setup", "--non-interactive", "--role", "local",
		"--model-source", "manual",
		"--base-url", "http://127.0.0.1:1/v1",
		"--model", "manual/example-model",
		"--api", "soap",
		"--json")
	if invalid.exit == 0 {
		t.Fatalf("meept setup manual --api soap: exit = 0, want non-zero\nstdout:\n%s\nstderr:\n%s",
			invalid.stdout, invalid.stderr)
	}
	if !strings.Contains(invalid.stderr, "api") {
		t.Fatalf("setup --api soap stderr = %q, want it to name api", invalid.stderr)
	}
}

type manualProviderConfig struct {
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

func manualProviderField(t *testing.T, raw json.RawMessage) (manualProviderConfig, bool) {
	t.Helper()
	if len(raw) == 0 {
		return manualProviderConfig{}, false
	}
	var p manualProviderConfig
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode providers.manual: %v", err)
	}
	return p, true
}
