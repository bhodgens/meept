package agent

// RED-first pins for the metadata -> spec producer chain and the judge
// client credential surface (bughunt 2026-12-04 H2 + M3).
//
// H2: the documented per-employee AGENT.md keys supervisor_model /
// supervisor_retry_budget must flow through the REAL parser
// (agents.ParseAgentText) into AgentSpec fields via definitionToSpec and
// survive a mergeSpec re-load — the consumer predicates
// (supervisorRefForSpec, the retry-budget reader in supervisor_hook.go)
// exist but the producer chain was never extended past refusal_model.
//
// M3: dialSupervisorJudge reconstructs its client from the resolver's
// resolved *llm.ModelConfig; the built config must carry the credential
// surface (APIKey / ExtraHeaders / OAuthProvider / Timeout / MaxTokens),
// not just BaseURL/ProviderID/ModelID — a keyed cloud judge 401s every
// turn otherwise and the lane fail-opens forever.

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agents"
	"github.com/bhodgens/meept/internal/llm"
)

// T1 (H2): the real parser + definitionToSpec carry both keys onto the
// spec — an AGENT.md frontmatter override reaches supervisorRefForSpec.
func TestDefinitionToSpec_SupervisorFields(t *testing.T) {
	reg := NewAgentRegistry(RegistryConfig{Logger: silentLogger()})
	def, err := agents.ParseAgentText(`---
id: judgedspec
name: JudgedSpec
role: executor
supervisor_model: local/judge-model
supervisor_retry_budget: 4
---

Body.
`)
	if err != nil {
		t.Fatalf("ParseAgentText: %v", err)
	}
	spec := reg.definitionToSpec(def)
	if spec.SupervisorModel != "local/judge-model" {
		t.Fatalf("AgentSpec.SupervisorModel = %q, want %q: definitionToSpec must map the parsed frontmatter key (the fleet resolver reads this field)", spec.SupervisorModel, "local/judge-model")
	}
	if spec.SupervisorRetryBudget != 4 {
		t.Fatalf("AgentSpec.SupervisorRetryBudget = %d, want 4: definitionToSpec must map the parsed frontmatter key (the hook budget reader reads this field)", spec.SupervisorRetryBudget)
	}
}

// T2 (H2): mergeSpec scalar-replaces both fields — a non-empty override
// wins, an omitted override preserves the base (the refusal_model twin's
// exact merge shape at the RefusalModel block).
func TestSpecMerge_SupervisorFields(t *testing.T) {
	reg := NewAgentRegistry(RegistryConfig{Logger: silentLogger()})
	baseDef, err := agents.ParseAgentText(`---
id: mergedsup
name: MergedSup
role: executor
supervisor_model: base/judge
supervisor_retry_budget: 2
---

Body.
`)
	if err != nil {
		t.Fatalf("ParseAgentText base: %v", err)
	}
	base := reg.definitionToSpec(baseDef)

	// Override carries new values: both replace.
	overrideDef, err := agents.ParseAgentText(`---
id: mergedsup
name: MergedSup
role: executor
supervisor_model: override/judge
supervisor_retry_budget: 5
---

Body.
`)
	if err != nil {
		t.Fatalf("ParseAgentText override: %v", err)
	}
	merged := reg.mergeSpec(base, overrideDef)
	if merged.SupervisorModel != "override/judge" {
		t.Fatalf("merged SupervisorModel = %q, want %q: mergeSpec must prefer the AGENT.md override", merged.SupervisorModel, "override/judge")
	}
	if merged.SupervisorRetryBudget != 5 {
		t.Fatalf("merged SupervisorRetryBudget = %d, want 5: mergeSpec must prefer the AGENT.md override", merged.SupervisorRetryBudget)
	}

	// Override omits both: base preserved.
	omittedDef, err := agents.ParseAgentText("---\nid: mergedsup\nname: MergedSup\nrole: executor\n---\n\nBody.\n")
	if err != nil {
		t.Fatalf("ParseAgentText omitted: %v", err)
	}
	kept := reg.mergeSpec(base, omittedDef)
	if kept.SupervisorModel != "base/judge" {
		t.Fatalf("kept SupervisorModel = %q, want %q: mergeSpec omission preserves the base", kept.SupervisorModel, "base/judge")
	}
	if kept.SupervisorRetryBudget != 2 {
		t.Fatalf("kept SupervisorRetryBudget = %d, want 2: mergeSpec omission preserves the base", kept.SupervisorRetryBudget)
	}
}

// T3 (H2): the non-zero default posture — a base spec with only the
// budget set keeps the model inherited/empty and the budget carried.
// Guards the merge's int-vs-string asymmetry (0 = inherit global budget).
func TestSpecMerge_SupervisorBudgetOnlyOverride(t *testing.T) {
	reg := NewAgentRegistry(RegistryConfig{Logger: silentLogger()})
	baseDef, err := agents.ParseAgentText(`---
id: budgetsup
name: BudgetSup
role: executor
supervisor_retry_budget: 2
---

Body.
`)
	if err != nil {
		t.Fatalf("ParseAgentText: %v", err)
	}
	base := reg.definitionToSpec(baseDef)
	if base.SupervisorRetryBudget != 2 {
		t.Fatalf("base SupervisorRetryBudget = %d, want 2", base.SupervisorRetryBudget)
	}
	if base.SupervisorModel != "" {
		t.Fatalf("base SupervisorModel = %q, want empty", base.SupervisorModel)
	}
}

// newJudgeMC builds a resolved ModelConfig carrying the full credential
// surface a keyed cloud judge needs.
func newJudgeMC() *llm.ModelConfig {
	return &llm.ModelConfig{
		BaseURL:       "https://models.example.github.ai/inference",
		ModelID:       "judge-model",
		APIKey:        "sk-judge-secret",
		ProviderID:    "github-models",
		OAuthProvider: "github-models",
		ExtraHeaders:  map[string]string{"X-GitHub-Api-Version": "2026-01-01"},
		Timeout:       45 * time.Second,
		MaxTokens:     256,
	}
}

// T4 (M3): supervisorClientConfigCopy (the extracted client-builder,
// guarding the JUDGE dial since the wave-2 A consolidation folded the
// byte-identical served-retry builder into it) must carry the full
// credential surface of the resolved mc into the built ModelConfig —
// APIKey, ExtraHeaders, OAuthProvider, Timeout, MaxTokens — not just
// BaseURL/ProviderID/ModelID. A judge resolved to a keyed provider must
// authenticate, or the advisory lane 401s and fail-opens on every
// prefilter hit forever.
func TestSupervisorJudgeClientConfig_CarriesCredentialSurface(t *testing.T) {
	mc := newJudgeMC()
	got := supervisorClientConfigCopy(mc)
	if got == nil {
		t.Fatal("supervisorClientConfigCopy returned nil")
	}
	if got.APIKey != "sk-judge-secret" {
		t.Fatalf("built ModelConfig.APIKey = %q, want the resolved mc's key: a keyed judge without its credential 401s every turn and the lane fail-opens forever", got.APIKey)
	}
	if got.OAuthProvider != "github-models" {
		t.Fatalf("built ModelConfig.OAuthProvider = %q, want github-models: the OAuth lane must survive the rebuild", got.OAuthProvider)
	}
	if got.ExtraHeaders["X-GitHub-Api-Version"] != "2026-01-01" {
		t.Fatalf("built ModelConfig.ExtraHeaders = %v, want the resolved mc's headers carried (per-key)", got.ExtraHeaders)
	}
	if got.BaseURL != mc.BaseURL || got.ProviderID != mc.ProviderID || got.ModelID != mc.ModelID {
		t.Fatalf("built identity fields drifted: got %q/%q/%q want %q/%q/%q", got.BaseURL, got.ProviderID, got.ModelID, mc.BaseURL, mc.ProviderID, mc.ModelID)
	}
	if got.Timeout != 45*time.Second {
		t.Fatalf("built ModelConfig.Timeout = %v, want the resolved mc's timeout", got.Timeout)
	}
	if got.MaxTokens != 256 {
		t.Fatalf("built ModelConfig.MaxTokens = %d, want the resolved mc's max tokens", got.MaxTokens)
	}
}

// T5 (M3): the ExtraHeaders map must be deep-copied — mutating the built
// config's headers must not alias the resolver's shared model config.
func TestSupervisorJudgeClientConfig_HeadersDeepCopied(t *testing.T) {
	mc := newJudgeMC()
	got := supervisorClientConfigCopy(mc)
	got.ExtraHeaders["mutated"] = "yes"
	if _, aliases := mc.ExtraHeaders["mutated"]; aliases {
		t.Fatal("built config's ExtraHeaders aliases the resolved mc's map: the resolver's shared config must never be mutated")
	}
}

// T6 (M3): nil mc => nil config (the dialer's own guard stays the
// fail-open path; the builder adds no new nil-deref).
func TestSupervisorJudgeClientConfig_NilMC(t *testing.T) {
	if got := supervisorClientConfigCopy(nil); got != nil {
		t.Fatalf("supervisorClientConfigCopy(nil) = %+v, want nil", got)
	}
}

// T7 (wave-2 A, R3-3 residual): the SERVED-RETRY/sanitize builder — the
// credential carrier for FOUR production dials (served one_hop, the
// sanitizer pass, and both sanitize re-dispatch targets) — must carry
// the same full credential surface. Since the wave-2 A consolidation
// this is ONE shared body (supervisorClientConfigCopy) with the judge
// builder, so this pin guards the exact function every supervisor dial
// builds its client from. A regression that reverts it to the old
// 3-field reconstruction (dropping APIKey/OAuthProvider/ExtraHeaders)
// would 401 every keyed sanitize/fallback provider and silently
// fail-open to disclose forever — the M3 failure mode — while the judge
// pin above stayed green when this was a separate function.
func TestSupervisorServedRetryClientConfig_CarriesCredentialSurface(t *testing.T) {
	mc := newJudgeMC()
	got := supervisorClientConfigCopy(mc)
	if got == nil {
		t.Fatal("supervisorClientConfigCopy returned nil")
	}
	if got.APIKey == "" {
		t.Fatal("built ModelConfig.APIKey is EMPTY: a keyed sanitize/fallback provider without its credential 401s every re-dispatch and the lane fail-opens to disclose forever")
	}
	if got.OAuthProvider != "github-models" {
		t.Fatalf("built ModelConfig.OAuthProvider = %q, want github-models: the OAuth lane must survive the rebuild", got.OAuthProvider)
	}
	if got.ExtraHeaders["X-GitHub-Api-Version"] != "2026-01-01" {
		t.Fatalf("built ModelConfig.ExtraHeaders = %v, want the resolved mc's headers carried (per-key)", got.ExtraHeaders)
	}
	if got.BaseURL != mc.BaseURL || got.ProviderID != mc.ProviderID || got.ModelID != mc.ModelID {
		t.Fatalf("built identity fields drifted: got %q/%q/%q want %q/%q/%q", got.BaseURL, got.ProviderID, got.ModelID, mc.BaseURL, mc.ProviderID, mc.ModelID)
	}
	if got.Timeout != 45*time.Second {
		t.Fatalf("built ModelConfig.Timeout = %v, want the resolved mc's timeout", got.Timeout)
	}
	if got.MaxTokens != 256 {
		t.Fatalf("built ModelConfig.MaxTokens = %d, want the resolved mc's max tokens", got.MaxTokens)
	}
}

// T8 (wave-2 A): the shared builder deep-copies ExtraHeaders — mutating
// the built config's headers must not alias the resolver's shared model
// config (the sanitize dials resolve through the same live entries).
func TestSupervisorServedRetryClientConfig_HeadersDeepCopied(t *testing.T) {
	mc := newJudgeMC()
	got := supervisorClientConfigCopy(mc)
	got.ExtraHeaders["mutated"] = "yes"
	if _, aliases := mc.ExtraHeaders["mutated"]; aliases {
		t.Fatal("built config's ExtraHeaders aliases the resolved mc's map: the resolver's shared config must never be mutated")
	}
}

// T9 (wave-2 A): nil mc => nil on the shared builder too.
func TestSupervisorServedRetryClientConfig_NilMC(t *testing.T) {
	if got := supervisorClientConfigCopy(nil); got != nil {
		t.Fatalf("supervisorClientConfigCopy(nil) = %+v, want nil", got)
	}
}
