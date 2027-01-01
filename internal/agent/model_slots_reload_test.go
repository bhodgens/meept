package agent

import (
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// model_slots_reload_test.go — issue #603: models.json5 hot reload re-stamps
// the boot-captured model slot snapshots (ChatHandler / loop manager /
// dispatcher / registry) and recomputes the classification token caps from the
// reloaded classifier model config.

// TestChatHandler_SetModelSlots_UpdatesTemplateScopedAndManagerLoops pins
// that ChatHandler.SetModelSlots re-stamps the template loop, every cached
// scoped loop (ConfigSnapshot copies the slots at build time), the loop
// manager's session clones, and the dispatcher path.
func TestChatHandler_SetModelSlots_UpdatesTemplateScopedAndManagerLoops(t *testing.T) {
	template := NewAgentLoop("daemon", "")
	template.SetGlobalRefusalModel("local/old-refusal")
	template.SetGlobalSupervisorModel("local/old-supervisor")
	t.Cleanup(template.Close)

	// A scoped loop cloned from the template captured the OLD slots.
	scoped := NewAgentLoop("conv-1", t.TempDir(), template.ConfigSnapshot()...)
	if got := scoped.GlobalRefusalModelSlot(); got != "local/old-refusal" {
		t.Fatalf("scoped clone boot refusal slot = %q, want local/old-refusal", got)
	}
	t.Cleanup(scoped.Close)

	// A manager loop cloned from the template captured the OLD slots too.
	mgr := NewManager(ManagerConfig{})
	mgrLoop, err := mgr.GetOrCreateWired("sess-1", t.TempDir(), template)
	if err != nil {
		t.Fatalf("GetOrCreateWired: %v", err)
	}
	if got := mgrLoop.GlobalSupervisorModelSlot(); got != "local/old-supervisor" {
		t.Fatalf("manager clone boot supervisor slot = %q, want local/old-supervisor", got)
	}

	d := NewDispatcher(DispatcherConfig{Logger: slog.Default()})
	dispScoped := NewAgentLoop("conv-disp", t.TempDir(), template.ConfigSnapshot()...)
	d.scopedLoops = map[string]*AgentLoop{"conv-disp": dispScoped}
	t.Cleanup(dispScoped.Close)

	h := &ChatHandler{loop: template, scopedLoops: map[string]*AgentLoop{"conv-1": scoped}}
	h.SetAgentLoopManager(mgr)
	h.dispatcher = d

	h.SetModelSlots("local/new-refusal", "local/new-supervisor")

	checks := []struct {
		name  string
		loop  *AgentLoop
		which string
		want  string
	}{
		{"template refusal", template, "refusal", "local/new-refusal"},
		{"template supervisor", template, "supervisor", "local/new-supervisor"},
		{"scoped refusal", scoped, "refusal", "local/new-refusal"},
		{"scoped supervisor", scoped, "supervisor", "local/new-supervisor"},
		{"manager refusal", mgrLoop, "refusal", "local/new-refusal"},
		{"manager supervisor", mgrLoop, "supervisor", "local/new-supervisor"},
		{"dispatcher scoped refusal", dispScoped, "refusal", "local/new-refusal"},
		{"dispatcher scoped supervisor", dispScoped, "supervisor", "local/new-supervisor"},
	}
	for _, c := range checks {
		got := c.loop.GlobalRefusalModelSlot()
		if c.which == "supervisor" {
			got = c.loop.GlobalSupervisorModelSlot()
		}
		if got != c.want {
			t.Errorf("%s slot = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestAgentRegistry_SetModelSlots_UpdatesCachedLoops pins the registry tier:
// already-built specialist loops plus the registry fields (new loops read the
// refreshed registry tier through createLoop).
func TestAgentRegistry_SetModelSlots_UpdatesCachedLoops(t *testing.T) {
	r := NewAgentRegistry(RegistryConfig{GlobalRefusalModel: "local/old", GlobalSupervisorModel: "local/old-sup"})
	loop := NewAgentLoop("sess-reg", t.TempDir())
	loop.SetGlobalRefusalModel("local/old")
	loop.SetGlobalSupervisorModel("local/old-sup")
	t.Cleanup(loop.Close)
	r.loops = map[string]map[string]*AgentLoop{"agent-a": {"sess-reg": loop}}

	r.SetModelSlots("local/new", "local/new-sup")

	if got := loop.GlobalRefusalModelSlot(); got != "local/new" {
		t.Errorf("cached registry loop refusal slot = %q, want local/new", got)
	}
	if got := loop.GlobalSupervisorModelSlot(); got != "local/new-sup" {
		t.Errorf("cached registry loop supervisor slot = %q, want local/new-sup", got)
	}
	if got := r.GlobalRefusalModelSlot(); got != "local/new" {
		t.Errorf("registry refusal slot = %q, want local/new", got)
	}
}

// TestChatHandler_SetModelSlots_NilSafe pins the setter nil-guard rule.
func TestChatHandler_SetModelSlots_NilSafe(t *testing.T) {
	var h *ChatHandler
	h.SetModelSlots("a", "b")
	(&ChatHandler{}).SetModelSlots("a", "b")
	(&Dispatcher{}).SetModelSlots("a", "b")
	var d *Dispatcher
	d.SetModelSlots("a", "b")
	d.SetClassifierModelConfig(&llm.ModelConfig{MaxTokens: 1024})
	var c *LLMClassifier
	c.SetModelConfig(&llm.ModelConfig{MaxTokens: 1024})
	(&LLMClassifier{}).SetModelConfig(nil)
	var ia *IntentAnalyzer
	ia.SetModelConfig(&llm.ModelConfig{MaxTokens: 1024})
	(&IntentAnalyzer{}).SetModelConfig(nil)
	var m *Manager
	m.SetModelSlots("a", "b")
	var r *AgentRegistry
	r.SetModelSlots("a", "b")
	if cl, an := d.ClassifierTokenCaps(); cl != 0 || an != 0 {
		t.Errorf("nil dispatcher caps = (%d,%d), want (0,0)", cl, an)
	}
}

// TestClassificationCapsRecomputeOnSetModelConfig pins issue #603: the
// classification token caps derived from the classifier model's declared
// max_output recompute when the reloaded ModelConfig is pushed onto the live
// classifier and intent analyzer (and through the dispatcher seam).
func TestClassificationCapsRecomputeOnSetModelConfig(t *testing.T) {
	bootCfg := &llm.ModelConfig{ProviderID: "local", ModelID: "a", MaxTokens: 1024}
	reloadedCfg := &llm.ModelConfig{ProviderID: "local", ModelID: "b", MaxTokens: 1536}

	logger := slog.Default()
	classifier := NewLLMClassifier(LLMClassifierConfig{
		Model:       "local/a",
		ModelConfig: bootCfg,
	}, logger)
	if got := classifier.classificationTokenCap(); got != 1024 {
		t.Fatalf("boot classifier token cap = %d, want 1024", got)
	}
	if got := classifier.ResolvedModel(); got != "local/a" {
		t.Fatalf("boot classifier provenance = %q, want local/a", got)
	}

	analyzer := newIntentAnalyzerWithConfig(IntentAnalyzerConfig{ModelConfig: bootCfg}, nil, logger)
	if got := analyzer.classificationTokenCap(); got != 1024 {
		t.Fatalf("boot analyzer token cap = %d, want 1024", got)
	}

	d := NewDispatcher(DispatcherConfig{
		Logger:                logger,
		ClassifierClient:      llm.NewClient(bootCfg),
		ClassifierModelConfig: bootCfg,
	})
	if cl, an := d.ClassifierTokenCaps(); cl != 1024 || an != 1024 {
		t.Fatalf("boot dispatcher caps = (%d,%d), want (1024,1024)", cl, an)
	}

	d.SetClassifierModelConfig(reloadedCfg)

	// Dispatcher-owned classifier + analyzer derive their caps from the same
	// reloaded config.
	if cl, an := d.ClassifierTokenCaps(); cl != 1536 || an != 1536 {
		t.Errorf("reloaded dispatcher caps = (%d,%d), want (1536,1536)", cl, an)
	}
	if got := d.llmClassifier.ResolvedModel(); got != "local/b" {
		t.Errorf("reloaded dispatcher classifier provenance = %q, want local/b", got)
	}
	if got := d.intentAnalyzer.ResolvedModel(); got != "local/b" {
		t.Errorf("reloaded dispatcher analyzer provenance = %q, want local/b", got)
	}

	// Standalone components recompute through the same SetModelConfig seam.
	classifier.SetModelConfig(reloadedCfg)
	if got := classifier.classificationTokenCap(); got != 1536 {
		t.Errorf("reloaded classifier token cap = %d, want 1536", got)
	}
	if got := classifier.ResolvedModel(); got != "local/b" {
		t.Errorf("reloaded classifier provenance = %q, want local/b", got)
	}
	analyzer.SetModelConfig(reloadedCfg)
	if got := analyzer.classificationTokenCap(); got != 1536 {
		t.Errorf("reloaded analyzer token cap = %d, want 1536", got)
	}
	if got := analyzer.ResolvedModel(); got != "local/b" {
		t.Errorf("reloaded analyzer provenance = %q, want local/b", got)
	}
}
