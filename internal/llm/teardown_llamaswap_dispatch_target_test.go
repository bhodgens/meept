package llm_test

// Issue #202 gate: the dispatch-time session→model mapping drives the swap
// teardown erase target. The dispatch registry (llamaswap_idle.go) already
// records session→endpoint at DISPATCH time; these pins extend the same
// entry with the dispatched model id and make eraseSwap resolve the target
// from it BEFORE the first-registered fallback:
//
//   (a) a session that dispatched model B (registered: A,B), whose in-use
//       row was already evicted, erases B — not the first in-use/registered
//       key (today's approximation erases A);
//   (b) a session with NO dispatch record keeps the current fallback
//       (first registered key in sorted order).
//
// Both pins go through the REAL production seams — ObserveSwapDispatch (the
// feed the daemon wires) and SwapDispatchTeardownAdapter / the llama
// adapter — never a direct map poke.

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// TestLlamaSwapTeardownEraseTargetsDispatchedModel pins resolution (a):
// sess-target dispatched model-b; its in-use row was evicted (the in-use
// set only carries model-a, another live session's row). The erase must
// POST /upstream/model-b/slots/0?action=erase — exactly once, never
// model-a. RED today: swapModelTargetLocked picks the first in-use key
// (model-a) because the dispatch registry dropped the model id.
func TestLlamaSwapTeardownEraseTargetsDispatchedModel(t *testing.T) {
	stub := newSwapStub(t)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, stub.srv.URL,
		[]string{"model-a", "model-b"})

	// Another live session's row: model-a in-use, model-b evicted.
	mgr.SetModelsInUse(map[string]struct{}{
		"swap-test-provider/model-a": {},
	})

	// Dispatch-time record: sess-target served model-b (the registry must
	// carry the model id, not just the endpoint).
	mgr.ObserveSwapDispatch("sess-target", "", "model-b", stub.srv.URL+"/v1")

	adapter := llm.SwapDispatchTeardownAdapter(mgr, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-target", ""); err != nil {
		t.Fatalf("dispatch-registry teardown: %v", err)
	}

	got := stub.snapshot()
	if len(got) != 1 {
		t.Fatalf("teardown recorded %d requests (%v), want exactly one erase", len(got), got)
	}
	if got[0] != "POST /upstream/model-b/slots/0?action=erase" {
		t.Errorf("erase target = %q; want the DISPATCHED model (POST /upstream/model-b/slots/0?action=erase), "+
			"not the first in-use/registered key", got[0])
	}
}

// TestLlamaSwapTeardownNoDispatchRecordKeepsFallback pins resolution (c):
// a session with NO dispatch-registry record (a pre-registry session)
// keeps the existing fallback — the first registered key in sorted order.
// Green before AND after the fix (regression pin for the fallback order).
func TestLlamaSwapTeardownNoDispatchRecordKeepsFallback(t *testing.T) {
	stub := newSwapStub(t)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, stub.srv.URL,
		[]string{"model-b", "model-a"}) // registration order must not matter

	// No ObserveSwapDispatch for "sess-legacy": the in-use set is empty
	// too, so both today's code and the fix fall back to model-a (sorted).
	adapter := llm.NewLlamaServerTeardown(mgr, nil, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-legacy", endpointKey); err != nil {
		t.Fatalf("fallback teardown: %v", err)
	}

	got := stub.snapshot()
	if len(got) != 1 {
		t.Fatalf("teardown recorded %d requests (%v), want exactly one erase", len(got), got)
	}
	if got[0] != "POST /upstream/model-a/slots/0?action=erase" {
		t.Errorf("no-dispatch-record erase = %q; want the first registered key "+
			"(POST /upstream/model-a/slots/0?action=erase)", got[0])
	}
}

// TestLlamaSwapTeardownDispatchNameTranslatesToKey (issue #202 follow-up + bughunt 2026-11-30 H9): the dispatch
// feed carries cfg.ModelID — the WIRE NAME (models.json5 "name:" field) — while the
// registry, teardown targeting, and idle driver key on the llama-swap KEY. The shipped
// config has name != key ("LFM2.5-8B-A1B-Q4_K_M.gguf" vs "lfm-8b-q4"); without the
// name->key translation in observeSwapDispatch the registry stores the name, the
// registered-key check rejects it, and teardown silently falls back to the legacy order —
// making the #202 fix ineffective exactly on the production config shape.
//
// H9: the identity map is built through the REAL Generate output (llamaswap.Generate's
// ModelNames), never hand-built - the shipped producer shape must carry the
// wire-NAME -> swap-KEY direction the consumer looks up. Under the OLD key->name
// producer direction this pin is RED: the translation lookup misses, the registry
// stores the wire name, swapModelTargetLocked's registered-key check rejects it, and
// the erase degrades to the legacy first-registered order (model-a).
func TestLlamaSwapTeardownDispatchNameTranslatesToKey(t *testing.T) {
	stub := newSwapStub(t)

	// REAL producer: Generate over the shipped-config shape with name != key.
	providers := &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"local-gguf": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "http://127.0.0.1:8080/v1",
					NoAuth:  true,
				},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "llama-cpp",
					ModelPath:    "/models/lfm2.5-8b",
					SpawnCommand: []string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8080"},
					SpawnTimeout: 120,
				},
				Models: map[string]llm.ModelDef{
					"model-b": {Name: "Model-B.gguf", ContextLimit: 32768, MaxOutput: 4096},
				},
			},
		},
	}
	gen, err := llamaswap.Generate(providers, nil, config.LlamaSwapConfig{Enabled: true, Port: 8090}, nil)
	if err != nil || gen == nil {
		t.Fatalf("Generate: err=%v gen=%v", err, gen)
	}
	if got := gen.ModelNames["Model-B.gguf"]; got != "model-b" {
		t.Fatalf("Generate().ModelNames[\"Model-B.gguf\"] = %q; want the swap KEY \"model-b\" (wire-NAME -> KEY direction)", got)
	}

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, stub.srv.URL,
		[]string{"model-a", "model-b"})

	// The name->key identity map the daemon registration seeds
	// (SetSwapModelNames with gen.ModelNames) - through the REAL producer.
	mgr.SetSwapModelNames(endpointKey, gen.ModelNames)

	// In-use carries only model-a (another live session's row); model-b's
	// row was evicted - teardown must resolve via the registry.
	mgr.SetModelsInUse(map[string]struct{}{
		"swap-test-provider/model-a": {},
	})

	// Dispatch-time record carrying the WIRE NAME (cfg.ModelID semantics).
	mgr.ObserveSwapDispatch("sess-name", "", "Model-B.gguf", stub.srv.URL+"/v1")

	adapter := llm.SwapDispatchTeardownAdapter(mgr, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-name", ""); err != nil {
		t.Fatalf("dispatch-registry teardown: %v", err)
	}

	got := stub.snapshot()
	if len(got) != 1 {
		t.Fatalf("teardown recorded %d requests (%v), want exactly one erase", len(got), got)
	}
	if got[0] != "POST /upstream/model-b/slots/0?action=erase" {
		t.Errorf("erase target = %q; want the name-TRANSLATED key model-b (POST /upstream/model-b/slots/0?action=erase) — "+
			"a stored wire name fails the registered-key check and degrades to the legacy order", got[0])
	}
}
