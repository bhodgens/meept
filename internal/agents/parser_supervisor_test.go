package agents

// RED-first pins for the per-employee refusal-supervisor frontmatter keys
// (bughunt 2026-12-04 H2). The documented AGENT.md keys
// supervisor_model / supervisor_retry_budget
// (docs/workflows/refusal-supervisor.md) must parse into AgentMetadata so
// the registry's definitionToSpec/mergeSpec chain can carry them onto the
// AgentSpec the supervisor fleet resolver consumes
// (supervisorRefForSpec / supervisor_hook.go retry budget).
//
// Semantics mirror the refusal_model twin exactly:
//   - the underscore key parses NATIVELY via the yaml tag (no altMeta
//     variant — refusal_model has none either);
//   - discovery shadowing is scalar outright-replacement (the field is
//     deliberately absent from the additive union list, like Groups and
//     ModelAlias — a stale lower tier must never resurrect an override
//     the shadowing definition removed).

import (
	"testing"
)

// T1: both keys parse from AGENT.md frontmatter into the metadata fields.
func TestParseMetadata_SupervisorFields(t *testing.T) {
	def, err := ParseAgentText(`---
id: judged
name: Judged
role: executor
supervisor_model: local/judge-model
supervisor_retry_budget: 3
---

Body.
`)
	if err != nil {
		t.Fatalf("ParseAgentText: %v", err)
	}
	if def.SupervisorModel != "local/judge-model" {
		t.Fatalf("AgentMetadata.SupervisorModel = %q, want %q: the documented frontmatter key must reach the producer chain", def.SupervisorModel, "local/judge-model")
	}
	if def.SupervisorRetryBudget != 3 {
		t.Fatalf("AgentMetadata.SupervisorRetryBudget = %d, want 3: the documented frontmatter key must reach the producer chain", def.SupervisorRetryBudget)
	}
}

// T2: absent keys leave the zero values (0 = inherit the global budget).
func TestParseMetadata_SupervisorFieldsAbsent(t *testing.T) {
	def, err := ParseAgentText("---\nid: plain\nname: Plain\nrole: executor\n---\n\nBody.\n")
	if err != nil {
		t.Fatalf("ParseAgentText: %v", err)
	}
	if def.SupervisorModel != "" || def.SupervisorRetryBudget != 0 {
		t.Fatalf("absent keys must parse as zero values, got model=%q budget=%d", def.SupervisorModel, def.SupervisorRetryBudget)
	}
}

// T3: shadowing is scalar outright-replacement — a higher-priority tier
// that omits supervisor_model must NOT inherit the shadowed tier's value
// (the Groups/ModelAlias precedent, mirrored from refusal_model's absence
// from the additive union list).
func TestDiscovery_SupervisorModelShadowsOutright(t *testing.T) {
	userDir, bundledDir := t.TempDir(), t.TempDir()

	// User tier (higher priority): NO supervisor_model — an explicit
	// de-scoping of the bundled override.
	writeAgentDef(t, userDir, "judgee", "")
	// Bundled tier (lower priority): declares the supervisor model.
	writeAgentDef(t, bundledDir, "judgee", "supervisor_model: local/bundled-judge\n")

	d := NewDiscovery(
		WithTiers([]DiscoveryTier{{Path: userDir, Priority: PriorityUser}}),
		WithBundledPath(bundledDir),
	)
	defs, err := d.Discover()
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	if defs[0].SupervisorModel != "" {
		t.Fatalf("shadowed SupervisorModel = %q, want \"\": the higher-priority tier wins outright (scalar replacement); a stale lower tier's value must not survive de-scoping", defs[0].SupervisorModel)
	}
}
