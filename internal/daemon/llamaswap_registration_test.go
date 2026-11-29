package daemon

// TEST-GATE ONLY (plans/llama-swap-runtime/02-daemon-integration/00T-tests.md,
// T1/T2/T4). These tests pin contract C3 (conditional registration seam) and
// the F10 local-models GGUF merge path before any implementation exists. They
// FAIL RED for missing-symbol / missing-behavior reasons until
// 02-daemon-integration/01-endpoint-registration.md lands; the implementing
// leaf must make them pass WITHOUT editing this file.
//
// Contracts pinned here (master.md):
//
//   C3  ShouldUseLlamaSwap is true iff the llama_swap block is enabled AND
//       >=1 provider carries a lifecycle block. The llama_swap block lives on
//       config.ModelsConfig (landed by 01-foundation/02); the master C3
//       signature (cfg, models) takes the daemon config for parity with the
//       call site — enablement is read from models.LlamaSwap.
//
//   C3  Registration shape when swap is active: exactly ONE endpoint via the
//       existing RuntimeManager.RegisterConfig path —
//         EndpointKey:  "llama-cpp:127.0.0.1:<port>" (resolved port)
//         SpawnCommand: [<binary>, "--config", <config path>,
//                        "--listen", ":<port>", "--watch-config"]
//         AutoStart:    true
//         PIDFile:      $MEEPT_HOME/run/llama-swap.pid
//         Supervised:   true (supervisor wraps the swap process like every
//                       other runtime child)
//         ModelKeys:    the generated model-ID set (feeds the in-use gate
//                       and per-model loggers)
//       Direct per-provider lifecycle registration is SKIPPED entirely, and
//       a feature-off config registers ZERO swap runtimes (byte-identical
//       to today's path).

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// regProviders mirrors the shipped config/models.json5 local-runtime shape —
// the same fixture style as internal/llm/llamaswap/generate_test.go's
// genFixture: mlx classifier, llama-server extract, llama-server general,
// and one cloud provider with NO lifecycle block.
func regProviders() *llm.ProvidersConfig {
	lc := func(argv []string, timeout int) *llm.RuntimeLifecycleConfig {
		return &llm.RuntimeLifecycleConfig{
			Runtime:      "llama-cpp",
			SpawnCommand: argv,
			SpawnTimeout: timeout,
		}
	}
	return &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"local-mlx": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "http://127.0.0.1:8143/v1",
					NoAuth:  true,
				},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "mlx",
					ModelPath:    "/models/lfm2.5-1.2b-combined-serialized-sft",
					SpawnCommand: []string{"mlx_lm", "server", "--model", "${MODEL_PATH}", "--port", "8143"},
					SpawnTimeout: 90,
				},
				Models: map[string]llm.ModelDef{
					"lfm-classifier": {Name: "classifier", ContextLimit: 8192, MaxOutput: 512},
				},
			},
			"local-extract": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "http://127.0.0.1:8084/v1",
					NoAuth:  true,
				},
				Lifecycle: lc([]string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8084", "--host", "127.0.0.1", "--cache-reuse", "256"}, 120),
				Models: map[string]llm.ModelDef{
					"lfm2-extract": {Name: "LFM2-1.2B-Extract-Q4_K_M.gguf", ContextLimit: 16384, MaxOutput: 1024},
				},
			},
			"local-gguf": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "http://127.0.0.1:8080/v1",
					NoAuth:  true,
				},
				Lifecycle: lc([]string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8080", "--host", "127.0.0.1", "--jinja", "--reasoning-budget", "0", "--ctx-size", "32768", "--cache-reuse", "256"}, 180),
				Models: map[string]llm.ModelDef{
					"lfm-8b-gguf": {Name: "LFM2.5-8B-A1B-Q4_K_M.gguf", ContextLimit: 32768, MaxOutput: 4096},
				},
			},
			"cloud": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "https://api.example.invalid/v1",
					APIKey:  "test-only-key", //nolint:gosec // fixture credential, never a secret
				},
				Models: map[string]llm.ModelDef{
					"cloud-model": {Name: "cloud-model", ContextLimit: 128000, MaxOutput: 4096},
				},
			},
		},
	}
}

// swapModels builds a ModelsConfig with the llama_swap block enabled on the
// given port, explicit config path (so the test never depends on MEEPT_HOME
// resolution), and the fixture providers attached.
func swapModels(t *testing.T, port int, providers *llm.ProvidersConfig) (*config.ModelsConfig, config.LlamaSwapConfig) {
	t.Helper()
	cfg := config.LlamaSwapConfig{
		Enabled:          true,
		Port:             port,
		GlobalTTLSeconds: 600,
		ConfigPath:       filepath.Join(t.TempDir(), "run", "llama-swap.yaml"),
		BinaryPath:       "/usr/local/bin/llama-swap",
	}
	models := &config.ModelsConfig{
		Model:     "fake/general",
		Providers: map[string]config.Provider{},
		LlamaSwap: cfg,
	}
	return models, cfg
}

// TestShouldUseLlamaSwapTruthTable pins C3 exhaustively over the C3 inputs:
// (enabled x lifecycle-present) x cloud-only x nil-args.
//
// T1 verify: go test ./internal/daemon/ -run ShouldUseLlamaSwap
// RED reason: ShouldUseLlamaSwap is undefined (symbol missing).
func TestShouldUseLlamaSwapTruthTable(t *testing.T) {
	local := regProviders() // 3 lifecycle providers + 1 cloud
	cloudOnly := &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"cloud": regProviders().Providers["cloud"],
		},
	}
	modelsOff := &config.ModelsConfig{Providers: map[string]config.Provider{}} // llama_swap absent = disabled
	modelsOn := &config.ModelsConfig{
		Providers: map[string]config.Provider{},
		LlamaSwap: config.LlamaSwapConfig{Enabled: true, Port: 8090},
	}
	daemonCfg := &config.Config{}

	cases := []struct {
		name   string
		models *config.ModelsConfig
		provs  *llm.ProvidersConfig
		want   bool
	}{
		{"enabled+local -> true", modelsOn, local, true},
		{"enabled+cloud-only -> false (R1: cloud-only spawns nothing)", modelsOn, cloudOnly, false},
		{"disabled+local -> false (inert-absent)", modelsOff, local, false},
		{"disabled+cloud-only -> false", modelsOff, cloudOnly, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldUseLlamaSwap(daemonCfg, tc.models, tc.provs); got != tc.want {
				t.Fatalf("ShouldUseLlamaSwap(enabled=%v, lifecycle-present=%v) = %v, want %v",
					tc.models.LlamaSwap.Enabled, hasLifecycleProvs(tc.provs), got, tc.want)
			}
		})
	}

	// Nil-tolerance: nil config / nil models / nil providers must not panic.
	// Absent config = disabled (inert-absent), so the answer is false.
	if ShouldUseLlamaSwap(nil, modelsOn, local) {
		t.Error("ShouldUseLlamaSwap(nil daemonCfg, enabled models, local) = true, want false")
	}
	if ShouldUseLlamaSwap(daemonCfg, nil, local) {
		t.Error("ShouldUseLlamaSwap(cfg, nil models, local) = true, want false")
	}
	if ShouldUseLlamaSwap(daemonCfg, modelsOn, nil) {
		t.Error("ShouldUseLlamaSwap(cfg, models, nil providers) = true, want false")
	}
}

// hasLifecycleProvs reports whether any provider in the fixture carries a
// lifecycle block (test helper for the failure message above only).
func hasLifecycleProvs(p *llm.ProvidersConfig) bool {
	for _, pc := range p.Providers {
		if pc.Lifecycle != nil {
			return true
		}
	}
	return false
}

// registerSwapForTest drives the FULL registration seam the leaf must
// expose: Generate -> WriteLlamaSwapConfig -> the single-endpoint
// registration over a fresh RuntimeManager. RED today: none of these symbols
// exist.
//
// The leaf 01 wiring lives in components.go's lifecycle section; the
// testable surface is: with swap active, the manager ends up with exactly
// one endpoint in the C3 shape and NO per-provider lifecycle endpoints.
// This helper mirrors the components.go wiring so the gate can pin the
// outcome without booting a daemon. (If the leaf implements the wiring
// inline-only, it must expose an equivalent seam — the leaf's "What This
// Leaf Exposes" section names the file that carries it.)
func registerSwapForTest(t *testing.T, swap config.LlamaSwapConfig, providers *llm.ProvidersConfig) *llm.RuntimeManager {
	t.Helper()

	mgr := llm.NewRuntimeManager(nil)
	gen, err := llamaswap.Generate(providers, &config.ModelsConfig{}, swap, []string{"lfm-classifier"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gen == nil {
		t.Fatal("Generate returned nil for a 3-lifecycle-provider fixture")
	}
	if err := WriteLlamaSwapConfig(swap, gen); err != nil {
		t.Fatalf("WriteLlamaSwapConfig: %v", err)
	}
	if err := RegisterLlamaSwapEndpoint(mgr, swap, gen); err != nil {
		t.Fatalf("RegisterLlamaSwapEndpoint: %v", err)
	}
	return mgr
}

// TestLlamaSwapRegistration pins C3's registration shape: exactly ONE
// endpoint, key "llama-cpp:127.0.0.1:<port>", AutoStart, ModelKeys = the
// generated model IDs; direct providers NOT registered; feature-off -> zero
// swap runtime registration.
//
// T2 verify: go test ./internal/daemon/ -run LlamaSwapRegistration
// RED reason: RegisterLlamaSwapEndpoint / WriteLlamaSwapConfig undefined,
// LlamaSwapModelIDs missing on RuntimeManager.
func TestLlamaSwapRegistration(t *testing.T) {
	providers := regProviders()
	models, swap := swapModels(t, 8090, providers)
	_ = models

	mgr := registerSwapForTest(t, swap, providers)

	statuses := mgr.Status()
	if len(statuses) != 1 {
		t.Fatalf("swap-active registration produced %d runtime statuses (%+v), want exactly ONE llama-swap endpoint",
			len(statuses), statuses)
	}
	st := statuses[0]

	// Endpoint key shape (C3): llama-cpp:127.0.0.1:<resolved port>.
	wantKey := "llama-cpp:127.0.0.1:8090"
	if st.ProcessGroup != wantKey {
		t.Errorf("endpoint key = %q, want %q", st.ProcessGroup, wantKey)
	}

	// ModelKeys = the generated model-ID set (C3: feeds the in-use gate and
	// loggers). Read through the C7 accessor.
	gen, err := llamaswap.Generate(providers, &config.ModelsConfig{}, swap, []string{"lfm-classifier"})
	if err != nil {
		t.Fatalf("Generate (re-derive): %v", err)
	}
	ids := mgr.LlamaSwapModelIDs(wantKey)
	if len(ids) != len(gen.ModelIDs) {
		t.Fatalf("LlamaSwapModelIDs = %v, want the generated model-ID set %v", ids, gen.ModelIDs)
	}
	for _, id := range gen.ModelIDs {
		if !slices.Contains(ids, id) {
			t.Errorf("LlamaSwapModelIDs missing generated model %q (got %v)", id, ids)
		}
	}

	// AutoStart: the swap endpoint must be marked would-start (the in-use
	// gate contains the generated IDs, AutoStart true).
	if !st.WouldStart {
		t.Error("swap endpoint WouldStart = false; AutoStart must be true with the generated model IDs in use")
	}

	// Direct providers NOT registered: none of the fixture providers may
	// resolve to a runtime status. StatusForProvider must miss for each.
	for _, pid := range []string{"local-mlx", "local-extract", "local-gguf"} {
		if _, ok := mgr.StatusForProvider(pid); ok {
			t.Errorf("provider %q was registered directly while llama-swap is active; the per-provider loop must be skipped", pid)
		}
	}
}

// TestLlamaSwapRegistrationSpawnShapeAndSupervision pins the remaining C3
// fields the runtime config carries but Status() does not surface: the exact
// spawn argv, PIDFile location, and the supervised flag. Uses an internal
// accessor the leaf must provide (llamaswapRuntimeConfig) so the gate reads
// what RegisterLlamaSwapEndpoint actually built.
//
// RED reason: RegisterLlamaSwapEndpoint / llamaswapRuntimeConfig undefined.
func TestLlamaSwapRegistrationSpawnShapeAndSupervision(t *testing.T) {
	providers := regProviders()
	_, swap := swapModels(t, 8090, providers)
	_ = registerSwapForTest(t, swap, providers)

	rtCfg := llamaswapRuntimeConfig("llama-cpp:127.0.0.1:8090")
	if rtCfg == nil {
		t.Fatal("llamaswapRuntimeConfig(endpointKey) returned nil for the registered swap endpoint")
	}

	wantArgs := []string{
		swap.BinaryPath,
		"--config", swap.ConfigPath,
		"--listen", ":8090",
		"--watch-config",
	}
	if !slices.Equal(rtCfg.SpawnCommand, wantArgs) {
		t.Errorf("swap spawn command = %v, want %v (C3 exact shape + --watch-config)", rtCfg.SpawnCommand, wantArgs)
	}
	if !rtCfg.AutoStart {
		t.Error("swap endpoint AutoStart = false, want true")
	}
	wantPID := filepath.Join(config.MeeptPath("run"), "llama-swap.pid")
	if rtCfg.PIDFile != wantPID {
		t.Errorf("swap PIDFile = %q, want %q ($MEEPT_HOME/run/llama-swap.pid)", rtCfg.PIDFile, wantPID)
	}
	if !rtCfg.Supervised() {
		t.Error("swap endpoint Supervised() = false; the swap process must run under the supervisor like every runtime child")
	}
	if !rtCfg.AutoStopOnExitOrDefault() {
		t.Error("swap endpoint AutoStopOnExit = false; graceful shutdown must stop the swap process")
	}
}

// TestLlamaSwapRegistrationDisabledIdentical pins the negative half of R1:
// with the feature OFF, the registration seam registers ZERO swap runtimes
// (and per-provider lifecycle registration rides today's unchanged path).
//
// RED reason: RegisterLlamaSwapEndpoint missing (missing-behavior).
func TestLlamaSwapRegistrationDisabledIdentical(t *testing.T) {
	providers := regProviders()
	models := &config.ModelsConfig{Providers: map[string]config.Provider{}} // llama_swap absent = disabled

	if ShouldUseLlamaSwap(&config.Config{}, models, providers) {
		t.Fatal("ShouldUseLlamaSwap = true with the feature disabled; must be false")
	}

	mgr := llm.NewRuntimeManager(nil)
	// The feature-off call must be a no-op: zero runtime registration from
	// the swap seam itself (today's per-provider loop is NOT exercised here
	// — that path is pinned byte-identical by its existing tests).
	if err := RegisterLlamaSwapEndpoint(mgr, models.LlamaSwap, nil); err != nil {
		t.Fatalf("RegisterLlamaSwapEndpoint with the feature off must be a no-op, got error: %v", err)
	}
	if statuses := mgr.Status(); len(statuses) != 0 {
		t.Fatalf("feature-off swap registration produced %d runtimes (%+v), want zero", len(statuses), statuses)
	}
}

// TestLlamaSwapLocalModelsMerge pins F10: with swap mode active, a pulled
// GGUF record routes through the YAML merge path — the swap endpoint's model
// list gains the model and NO direct llamaSpawnCommand endpoint config is
// registered under the local-models provider.
//
// T4 verify: go test ./internal/daemon/ -run LlamaSwapLocalModels
// RED reason: the swap-mode guard + merge path do not exist.
func TestLlamaSwapLocalModelsMerge(t *testing.T) {
	providers := regProviders()
	_, swap := swapModels(t, 8090, providers)

	mgr := registerSwapForTest(t, swap, providers)

	// A pulled GGUF record (the ModelRecord shape internal/llm/modelstore
	// persists). The file must exist for the direct path's stat check.
	modelFile := filepath.Join(t.TempDir(), "LFM2.5-8B-A1B-Q4_K_M.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder gguf: %v", err)
	}
	rec := llm.ModelRecord{Name: "lfm2.5-8b-a1b", RepoID: "LiquidAI/LFM2.5-8B-A1B", File: modelFile}

	// Under swap mode the daemon must NOT build a direct llama-server spawn
	// config. The gate accepts either of the frozen seam shapes:
	//   - RegisterLocalModel returns an error naming llama-swap (typed
	//     sentinel) that callers handle by merging into the generator inputs
	//     instead; or
	//   - the daemon-side seam LlamaSwapMergeLocalModel(mgr, swap, rec)
	//     performs the merge and the direct path is guarded internally.
	if err := mgr.RegisterLocalModel(rec); err == nil {
		// If RegisterLocalModel silently succeeded, the config it created
		// must NOT be a direct llama-server spawn while swap is active.
		if st, ok := mgr.StatusForProvider(llm.LocalModelsProviderID); ok {
			t.Errorf("local-models provider registered a direct endpoint (%s) while llama-swap is active; "+
				"pulled GGUFs must merge into the generated YAML instead", st.ProcessGroup)
		}
	}

	// Drive the daemon-side merge seam (RED: symbol missing).
	if err := LlamaSwapMergeLocalModel(mgr, swap, rec); err != nil {
		t.Fatalf("LlamaSwapMergeLocalModel: %v", err)
	}

	// The merged model must be observable through the swap endpoint's model
	// list (LlamaSwapModelIDs, C7) — no direct endpoint anywhere.
	ids := mgr.LlamaSwapModelIDs("llama-cpp:127.0.0.1:8090")
	if len(ids) == 0 {
		t.Fatal("LlamaSwapModelIDs empty after merge; the pulled GGUF must join the swap endpoint's model list")
	}
	found := false
	for _, id := range ids {
		if strings.Contains(strings.ToLower(id), "lfm2.5-8b-a1b") {
			found = true
		}
	}
	if !found {
		t.Errorf("merged GGUF model missing from swap endpoint model list %v", ids)
	}
	if _, ok := mgr.StatusForProvider(llm.LocalModelsProviderID); ok {
		t.Error("a direct local-models endpoint was registered under swap mode; the llamaSpawnCommand path must be bypassed")
	}
}
