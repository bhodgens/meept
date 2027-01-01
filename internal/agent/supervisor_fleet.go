// Per-employee supervisor resolution (refusal-supervisor plan, branch 03
// leaf 01): the fleet-level precedence resolver + the loop-side global-slot
// mirroring, mirroring the refusal fallback's shapes (loop_refusal.go,
// bughunt F5). The judge lane (supervisor_judge.go) consults
// supervisorRefForSpec IN FRONT of the config-Model tier so every
// employee — daemon template, per-session clone, registry-built
// specialist — resolves its own supervisor model the same way:
//
//	spec.SupervisorModel > global supervisor_model slot > ""
//
// (an empty resolution means the config-Model tier and then the
// classifier lane of supervisorJudgeModelRef apply — the fleet resolver
// never hard-codes the classifier fallthrough; it only decides the
// spec/global tiers). Privacy posture unchanged: resolution reads only
// config/spec values, never turn content.
package agent

import "log/slog"

// SetGlobalSupervisorModel mirrors the global models.json5 supervisor_model
// slot onto this loop (branch 03 leaf 01, A1/D2). Precedence lives in
// supervisorRefForSpec: a non-empty spec.SupervisorModel wins; the global
// value fills an empty spec field. Wired at loop construction AND re-stamped
// on live loops by the daemon's models-config hot reload (issue #603), so
// the write takes the loop mutex the readers (supervisorJudgeModelRef)
// already hold. Nil receiver is a no-op.
func (l *AgentLoop) SetGlobalSupervisorModel(ref string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.globalSupervisorModel = ref
	l.mu.Unlock()
}

// GlobalSupervisorModelSlot returns the mirrored global models.json5
// supervisor_model slot (empty = classifier lane serves). Read view for the
// models-reload wiring tests (mirror of GlobalRefusalModelSlot).
func (l *AgentLoop) GlobalSupervisorModelSlot() string {
	if l == nil {
		return ""
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.globalSupervisorModel
}

// WithGlobalSupervisorModel is the LoopOption form of
// SetGlobalSupervisorModel: ConfigSnapshot carries the template's global
// supervisor slot so clones inherit it, and the registry can wire the slot
// straight into specialist loops. Non-empty only; an empty slot is a no-op
// so the option never clobbers a value set by an earlier wiring step.
func WithGlobalSupervisorModel(ref string) LoopOption {
	return func(l *AgentLoop) {
		if ref != "" {
			l.globalSupervisorModel = ref
		}
	}
}

// supervisorRefForSpec resolves the per-employee supervisor ref by frozen
// precedence (gate T1, R4): spec.SupervisorModel > global models.json5
// supervisor_model slot > "" (this agent falls through to the judge lane's
// config-Model tier, then the classifier lane).
//
// Mirrors modelRefForAgent's model_alias branch (registry.go): NO
// HasAlias-style pre-check on the resolved value — the resolver's own
// ResolveEscalationRef errors visibly if the ref is unknown, which is the
// intended failure mode (fail-open, Warn logged). A Debug log fires when a
// spec override names a value so a typo is diagnosable the same way the
// alias twin's is.
//
// A nil spec is legal: the resolver must not panic — the global slot still
// resolves (registry-built loops always hold a spec, but the daemon
// template lane passes through the same seam and the refusal mirror guards
// nil too). An empty return means "no per-employee override": the judge
// lane's remaining tiers decide.
func supervisorRefForSpec(spec *AgentSpec, global string) string {
	if spec != nil && spec.SupervisorModel != "" {
		slog.Debug("supervisorRefForSpec: per-agent supervisor_model override active",
			"agent", spec.ID,
			"supervisor_model", spec.SupervisorModel,
		)
		return spec.SupervisorModel
	}
	return global
}
