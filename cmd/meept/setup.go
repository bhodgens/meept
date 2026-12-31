package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/internal/setup/wizard"
)

// setupFlags holds every flag accepted by `meept setup`.
type setupFlags struct {
	role           string
	modelSource    string
	model          string
	baseURL        string
	api            string
	provider       string
	exposure       string
	service        bool
	serviceScope   string
	installRuntime bool
	pullModels     bool
	cloudURL       string
	providerEnv    string
	nonInteractive bool
	yes            bool
	jsonOut        bool
}

// setupSectionNames is the frozen section surface of `meept setup`.
var setupSectionNames = map[string]bool{
	"":            true, // full wizard / full non-interactive setup
	"status":      true,
	"models":      true,
	"provider":    true,
	"credentials": true,
	"security":    true,
	"service":     true,
	"verify":      true,
}

// setupEnvelopeStep is one entry of the `--json` envelope's steps[]: the plan
// step fields (id/title/kind/action/changes) merged with the apply status.
type setupEnvelopeStep struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	Kind    setup.StepKind `json:"kind"`
	Action  setup.Action   `json:"action"`
	Status  string         `json:"status"`
	Changes []setup.Change `json:"changes"`
}

// setupEnvelope is the stable single JSON object printed by `setup --json`:
// {ok, stage, steps[], verify, state}.
type setupEnvelope struct {
	OK     bool                `json:"ok"`
	Stage  string              `json:"stage"`
	Steps  []setupEnvelopeStep `json:"steps"`
	Verify *setup.VerifyResult `json:"verify"`
	State  *setup.State        `json:"state"`
}

func newSetupCmd() *cobra.Command {
	f := &setupFlags{}
	cmd := &cobra.Command{
		Use:   "setup [section]",
		Short: "configure meept: models, provider, credentials, security, service, cloud",
		Long: "configure this meept installation. with no section and a terminal,\n" +
			"the interactive wizard runs; with --non-interactive (or piped stdin)\n" +
			"setup applies the requested options directly. sections re-run one\n" +
			"part of setup idempotently: status, models, provider, credentials,\n" +
			"security, service, verify.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			section := ""
			if len(args) == 1 {
				section = strings.ToLower(strings.TrimSpace(args[0]))
			}
			return runSetup(cmd.Context(), f, section, cmd.OutOrStdout())
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&f.role, "role", "", "instance role: local|server|client")
	flags.StringVar(&f.modelSource, "model-source", "", "model source: local-llama|local-mlx|manual|cloud")
	flags.StringVar(&f.model, "model", "", "model id, optionally provider/model (e.g. manual/example-model)")
	flags.StringVar(&f.baseURL, "base-url", "", "base url for a manual endpoint")
	flags.StringVar(&f.api, "api", "", "manual endpoint transport: openai|anthropic")
	flags.StringVar(&f.provider, "provider", "", "provider id for the model source")
	flags.StringVar(&f.exposure, "exposure", "", "network exposure: loopback|lan")
	flags.BoolVar(&f.service, "service", false, "install the daemon as a service")
	flags.StringVar(&f.serviceScope, "service-scope", "", "service scope: user|system")
	flags.BoolVar(&f.installRuntime, "install-runtime", false, "install the local llama.cpp runtime")
	flags.BoolVar(&f.pullModels, "pull-models", false, "pull local model weights")
	flags.StringVar(&f.cloudURL, "cloud-url", "", "hosted cloud url (e.g. https://hosted.meept.dev)")
	flags.StringVar(&f.providerEnv, "provider-env", "", "env var name holding the provider credential (value is stored, never printed)")
	flags.BoolVar(&f.nonInteractive, "non-interactive", false, "apply without prompts")
	flags.BoolVar(&f.yes, "yes", false, "confirm provisioning steps")
	flags.BoolVar(&f.jsonOut, "json", false, "print one json envelope on stdout")
	return cmd
}

func runSetup(ctx context.Context, f *setupFlags, section string, stdout io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !setupSectionNames[section] {
		return fmt.Errorf("setup: unknown section %q (sections: status, models, provider, credentials, security, service, verify)", section)
	}

	env := &setup.RealEnv{}
	runner, err := selectSetupRunner(env)
	if err != nil {
		return err
	}

	// No section, terminal stdin, and no --non-interactive/--json: run the
	// interactive wizard. Piped stdin falls through to the non-interactive
	// path below.
	if section == "" && !f.nonInteractive && !f.jsonOut && stdinIsTerminal() {
		return runSetupWizard(ctx, f, runner, env, stdout)
	}

	state, err := runner.Detect(ctx)
	if err != nil {
		return err
	}

	if section == "status" || section == "verify" {
		verify, err := runner.Verify(ctx)
		if err != nil {
			return err
		}
		ok := setupVerifyOK(verify)
		if section == "status" {
			ok = setupStatusOK(state, verify)
		}
		envelope := setupEnvelope{
			OK:     ok,
			Stage:  section,
			Steps:  []setupEnvelopeStep{},
			Verify: verify,
			State:  state,
		}
		return writeSetupOutput(stdout, f.jsonOut, envelope)
	}

	opts, err := buildSetupOptions(state, f, section)
	if err != nil {
		return err
	}
	if strings.TrimSpace(f.providerEnv) != "" {
		if err := storeSetupCredentialFromEnv(opts, f.providerEnv, env); err != nil {
			return err
		}
	}

	plan, err := runner.Plan(ctx, opts)
	if err != nil {
		return err
	}
	if f.nonInteractive && !f.yes {
		for _, step := range plan.Steps {
			if step.Confirm && step.Action != setup.ActionNoop {
				return fmt.Errorf("setup: step %q requires confirmation; re-run with --yes", step.ID)
			}
		}
	}

	result, err := runner.Apply(ctx, plan.ID)
	if err != nil {
		return err
	}
	verify := result.Verify
	if verify == nil {
		verify, err = runner.Verify(ctx)
		if err != nil {
			return err
		}
	}
	nextState, err := runner.Detect(ctx)
	if err != nil {
		return err
	}
	envelope := setupEnvelope{
		OK:     result.OK && setupVerifyOK(verify),
		Stage:  "apply",
		Steps:  mergePlanSteps(plan.Steps, result.Results),
		Verify: verify,
		State:  nextState,
	}
	return writeSetupOutput(stdout, f.jsonOut, envelope)
}

// selectSetupRunner picks the setup Runner for the root persistent transport
// flags: --transport http talks to the daemon's /api/v1/setup/* API with a
// bearer key; everything else keeps the in-process local engine.
func selectSetupRunner(env setup.Env) (setup.Runner, error) {
	if strings.EqualFold(strings.TrimSpace(transportFlag), "http") {
		apiKey, err := setupAPIKey(env)
		if err != nil {
			return nil, err
		}
		return setup.NewAPIRunner(httpURLFlag, apiKey), nil
	}
	return setup.NewLocalRunner(env), nil
}

// setupAPIKey resolves the bearer key for the setup API: MEEPT_API_KEY when
// non-empty, else the trimmed contents of $MEEPT_HOME/dev_key. A missing key
// file resolves to an empty key; other read errors are returned.
func setupAPIKey(env setup.Env) (string, error) {
	if value, ok := env.LookupEnv("MEEPT_API_KEY"); ok && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value), nil
	}
	path := filepath.Join(env.Home(), "dev_key")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("setup: read dev key %s: %w", path, err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// runSetupWizard runs the interactive bubbletea wizard over the selected
// runner and prints the applied summary in the same shape as the
// non-interactive path. A canceled wizard applies nothing and prints a
// one-line notice.
func runSetupWizard(ctx context.Context, f *setupFlags, runner setup.Runner, env *setup.RealEnv, stdout io.Writer) error {
	state, err := runner.Detect(ctx)
	if err != nil {
		return err
	}
	initial, err := buildSetupOptions(state, f, "")
	if err != nil {
		return err
	}
	sink := func(providerID, apiKey string) error {
		store, err := llm.NewCredentialStore(env.Home())
		if err != nil {
			return fmt.Errorf("setup: open credential store: %w", err)
		}
		if err := store.Set(providerID, apiKey); err != nil {
			return fmt.Errorf("setup: store %s credential: %w", providerID, err)
		}
		return nil
	}
	result, err := wizard.Run(runner, initial, wizard.WithCredentialSink(sink))
	if err != nil {
		return err
	}
	if result == nil {
		fmt.Fprintln(stdout, "setup canceled; nothing applied")
		return nil
	}
	nextState, err := runner.Detect(ctx)
	if err != nil {
		return err
	}
	steps := make([]setupEnvelopeStep, 0, len(result.Results))
	for _, res := range result.Results {
		steps = append(steps, setupEnvelopeStep{ID: res.ID, Status: res.Status})
	}
	envelope := setupEnvelope{
		OK:     result.OK && setupVerifyOK(result.Verify),
		Stage:  "apply",
		Steps:  steps,
		Verify: result.Verify,
		State:  nextState,
	}
	return writeSetupOutput(stdout, f.jsonOut, envelope)
}

// buildSetupOptions fills engine Options from the persisted state plus flags,
// applying the non-interactive defaults: a provider/model prefix implies the
// provider (and cloud when unknown), an omitted model source follows the
// provider (cloud when a provider is given, else local-llama), and an omitted
// model defaults to the catalog model for the source/provider.
func buildSetupOptions(state *setup.State, f *setupFlags, section string) (setup.Options, error) {
	opts := setup.Options{
		InstallRuntime: f.installRuntime,
		PullModels:     f.pullModels,
		BaseURL:        strings.TrimSpace(f.baseURL),
	}
	if state != nil {
		opts.Role = state.Role
		opts.Exposure = state.Exposure
		opts.Cloud = state.Cloud
	}

	if role := strings.TrimSpace(f.role); role != "" {
		opts.Role = setup.Role(role)
	}
	if opts.Role == "" {
		opts.Role = setup.RoleLocal
	}
	if exposure := strings.TrimSpace(f.exposure); exposure != "" {
		opts.Exposure = setup.Exposure(exposure)
	}
	if opts.Exposure == "" {
		opts.Exposure = setup.ExposureLoopback
	}
	if cloudURL := strings.TrimSpace(f.cloudURL); cloudURL != "" {
		opts.Cloud = setup.CloudOptions{Join: true, URL: cloudURL}
	}
	if f.service || section == "service" {
		opts.Service.Install = true
	}
	opts.Service.Scope = strings.TrimSpace(f.serviceScope)
	if opts.Service.Scope == "" {
		opts.Service.Scope = "user"
	}

	provider := strings.TrimSpace(f.provider)
	modelID := strings.TrimSpace(f.model)
	if strings.Contains(modelID, "/") {
		prefix, rest, _ := strings.Cut(modelID, "/")
		if provider == "" && prefix != "" {
			provider = prefix
		}
		if rest != "" {
			modelID = rest
		}
	}

	source := setup.ModelSource(strings.TrimSpace(f.modelSource))
	if source == "" {
		if entry, ok := setupCatalogByProvider(provider); ok {
			source = entry.Source
		} else if provider != "" {
			source = setup.ModelSourceCloud
		} else {
			source = setup.ModelSourceLocalLlama
		}
	}
	api := strings.TrimSpace(f.api)
	if api != "" && source != setup.ModelSourceManual {
		return opts, fmt.Errorf("setup: --api is only valid with --model-source manual")
	}
	if source == setup.ModelSourceManual && api == "" {
		api = "openai"
	}
	if provider == "" {
		for _, entry := range setup.Catalog() {
			if entry.Source == source && entry.ProviderID != "" {
				provider = entry.ProviderID
				break
			}
		}
	}
	if modelID == "" && source != setup.ModelSourceManual {
		modelID = defaultSetupModel(source, provider)
	}
	if source == setup.ModelSourceManual {
		if opts.BaseURL == "" {
			return opts, fmt.Errorf("setup: --model-source manual requires --base-url <url>")
		}
		if modelID == "" {
			return opts, fmt.Errorf("setup: --model-source manual requires --model <model-id>")
		}
	}

	opts.ModelSource = source
	opts.ProviderID = provider
	opts.ModelID = modelID
	opts.API = api
	return opts, nil
}

// setupCatalogByProvider returns the catalog entry whose provider matches id.
func setupCatalogByProvider(provider string) (setup.CatalogEntry, bool) {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return setup.CatalogEntry{}, false
	}
	for _, entry := range setup.Catalog() {
		if entry.ProviderID == provider {
			return entry, true
		}
	}
	return setup.CatalogEntry{}, false
}

// defaultSetupModel returns the catalog's first model name for the source and
// provider, falling back to the shipped defaults for custom providers.
func defaultSetupModel(source setup.ModelSource, provider string) string {
	for _, entry := range setup.Catalog() {
		if entry.Source != source {
			continue
		}
		if provider != "" && entry.ProviderID != provider {
			continue
		}
		if len(entry.Models) > 0 && strings.TrimSpace(entry.Models[0].Name) != "" {
			return entry.Models[0].Name
		}
		break
	}
	switch source {
	case setup.ModelSourceCloud:
		return "default"
	case setup.ModelSourceLocalLlama:
		return "lfm-8b-gguf"
	case setup.ModelSourceLocalMLX:
		return "lfm-combined-sft"
	case setup.ModelSourceManual:
		return ""
	}
	return "default"
}

// storeSetupCredentialFromEnv reads the credential VALUE from the named
// process env var and stores it in the credential store for opts.ProviderID
// before planning. The value never enters argv, the plan, or any output. When
// the variable is unset the engine's own credential step remains authoritative.
func storeSetupCredentialFromEnv(opts setup.Options, varName string, env setup.Env) error {
	varName = strings.TrimSpace(varName)
	if varName == "" {
		return nil
	}
	provider := strings.TrimSpace(opts.ProviderID)
	if provider == "" {
		return fmt.Errorf("setup: --provider-env %s requires --provider or a provider/model --model", varName)
	}
	value, ok := env.LookupEnv(varName)
	if !ok || strings.TrimSpace(value) == "" {
		return nil
	}
	store, err := llm.NewCredentialStore(env.Home())
	if err != nil {
		return fmt.Errorf("setup: open credential store: %w", err)
	}
	if err := store.Set(provider, value); err != nil {
		return fmt.Errorf("setup: store %s credential from %s: %w", provider, varName, err)
	}
	return nil
}

// mergePlanSteps zips plan steps with their apply results. Steps without a
// result keep an empty status; missing changes serialize as [].
func mergePlanSteps(steps []setup.Step, results []setup.StepResult) []setupEnvelopeStep {
	statuses := make(map[string]string, len(results))
	for _, res := range results {
		statuses[res.ID] = res.Status
	}
	out := make([]setupEnvelopeStep, 0, len(steps))
	for _, step := range steps {
		changes := step.Changes
		if changes == nil {
			changes = []setup.Change{}
		}
		out = append(out, setupEnvelopeStep{
			ID:      step.ID,
			Title:   step.Title,
			Kind:    step.Kind,
			Action:  step.Action,
			Status:  statuses[step.ID],
			Changes: changes,
		})
	}
	return out
}

// setupStatusOK reports whether setup has been applied AND verify has no
// failing non-warn check — the same completeness rule the status API's
// complete flag uses: (state.Complete || state updated_at non-zero) && checks
// clean. Local Detect sets Complete from updated_at; the API runner carries
// the server's complete answer in Complete (its state has zero updated_at).
// Fresh, unapplied installs therefore report ok=false just like the API/GUI.
func setupStatusOK(state *setup.State, verify *setup.VerifyResult) bool {
	if state == nil {
		return false
	}
	if !state.Complete && state.UpdatedAt.IsZero() {
		return false
	}
	return setupVerifyOK(verify)
}

// setupVerifyOK reports whether verify has no failing non-warn check. This is
// the verify half of setupStatusOK; the status section additionally requires
// an applied state.
func setupVerifyOK(verify *setup.VerifyResult) bool {
	if verify == nil {
		return false
	}
	for _, check := range verify.Checks {
		if !check.OK && !check.Warn {
			return false
		}
	}
	return true
}

func writeSetupOutput(stdout io.Writer, asJSON bool, envelope setupEnvelope) error {
	if asJSON {
		data, err := json.MarshalIndent(envelope, "", "  ")
		if err != nil {
			return fmt.Errorf("setup: encode json output: %w", err)
		}
		data = append(data, '\n')
		if _, err := stdout.Write(data); err != nil {
			return fmt.Errorf("setup: write json output: %w", err)
		}
		return nil
	}
	if envelope.Stage != "" {
		fmt.Fprintf(stdout, "stage: %s\n", envelope.Stage)
	}
	for _, step := range envelope.Steps {
		fmt.Fprintf(stdout, "step %s: %s (%s)\n", step.ID, step.Action, step.Status)
	}
	if envelope.Verify != nil {
		for _, check := range envelope.Verify.Checks {
			state := "ok"
			switch {
			case check.OK:
				state = "ok"
			case check.Warn:
				state = "warn"
			default:
				state = "fail"
			}
			fmt.Fprintf(stdout, "check %s: %s - %s\n", check.Name, state, check.Detail)
		}
	}
	if envelope.State != nil {
		fmt.Fprintf(stdout, "role: %s exposure: %s\n", envelope.State.Role, envelope.State.Exposure)
		if strings.TrimSpace(envelope.State.Cloud.URL) != "" {
			fmt.Fprintf(stdout, "cloud url: %s\n", envelope.State.Cloud.URL)
		}
	}
	fmt.Fprintf(stdout, "ok: %t\n", envelope.OK)
	return nil
}
