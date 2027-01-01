package agent

import "github.com/bhodgens/meept/internal/llm"

// model_slots_reload.go — models.json5 hot reload of the global model slots
// (issue #603).
//
// The global models.json5 slots refusal_model / supervisor_model are mirrored
// onto every AgentLoop at wiring time and copied verbatim into per-session
// clones through ConfigSnapshot. A models reload changes those slots without
// rebuilding any loop, so the receivers below re-stamp every live loop the
// chat/dispatch lanes may serve a turn on (the daemon template, ChatHandler
// scoped loops, the per-session Manager loops, the Dispatcher scoped loops,
// and the AgentRegistry cached specialist loops).

// stampLoopModelSlots re-stamps the global models.json5 slots on one loop.
// Nil loop is a no-op. Empty values are applied as given (a slot removed from
// models.json5 clears on reload).
func stampLoopModelSlots(l *AgentLoop, refusalModel, supervisorModel string) {
	if l == nil {
		return
	}
	l.SetGlobalRefusalModel(refusalModel)
	l.SetGlobalSupervisorModel(supervisorModel)
}

// SetModelSlots re-stamps the global models.json5 model slots
// (refusal_model / supervisor_model) on the handler's template loop and on
// every cached scoped loop, and forwards to the loop manager and dispatcher
// so their session clones are re-stamped too. Called by the daemon's
// ReloadModelsConfig (issue #603). Nil-safe; empty values apply as given.
func (h *ChatHandler) SetModelSlots(refusalModel, supervisorModel string) {
	if h == nil {
		return
	}
	stampLoopModelSlots(h.loop, refusalModel, supervisorModel)
	h.scopedLoopsMu.Lock()
	loops := make([]*AgentLoop, 0, len(h.scopedLoops))
	for _, l := range h.scopedLoops {
		if l != nil {
			loops = append(loops, l)
		}
	}
	h.scopedLoopsMu.Unlock()
	for _, l := range loops {
		stampLoopModelSlots(l, refusalModel, supervisorModel)
	}
	if h.loopManager != nil {
		h.loopManager.SetModelSlots(refusalModel, supervisorModel)
	}
	if h.dispatcher != nil {
		h.dispatcher.SetModelSlots(refusalModel, supervisorModel)
	}
}

// SetModelSlots re-stamps the global models.json5 refusal/supervisor model
// slots on every loop this manager has cached, so a models hot reload
// (issue #603) reaches session clones that captured the earlier values via
// ConfigSnapshot. Nil-safe; empty values apply as given.
func (m *Manager) SetModelSlots(refusalModel, supervisorModel string) {
	if m == nil {
		return
	}
	m.mu.RLock()
	loops := make([]*AgentLoop, 0, len(m.loops))
	for _, l := range m.loops {
		if l != nil {
			loops = append(loops, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range loops {
		stampLoopModelSlots(l, refusalModel, supervisorModel)
	}
}

// SetModelSlots re-stamps the global models.json5 refusal_model /
// supervisor_model slots on the registry and on every cached agent loop, so a
// models hot reload (issue #603) reaches already-built specialist loops as
// well as loops built later (createLoop reads the refreshed registry tier).
// Nil-safe; empty values apply as given.
func (r *AgentRegistry) SetModelSlots(refusalModel, supervisorModel string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.globalRefusalModel = refusalModel
	r.globalSupervisorModel = supervisorModel
	loops := make([]*AgentLoop, 0)
	for _, bySession := range r.loops {
		for _, l := range bySession {
			if l != nil {
				loops = append(loops, l)
			}
		}
	}
	r.mu.Unlock()
	for _, l := range loops {
		stampLoopModelSlots(l, refusalModel, supervisorModel)
	}
}

// SetModelSlots forwards the global models.json5 slot re-stamp to the
// dispatcher's registry, cached scoped session loops, and loop manager
// (issue #603 models hot reload). Nil-safe.
func (d *Dispatcher) SetModelSlots(refusalModel, supervisorModel string) {
	if d == nil {
		return
	}
	if d.registry != nil {
		d.registry.SetModelSlots(refusalModel, supervisorModel)
	}
	d.scopedLoopsMu.Lock()
	loops := make([]*AgentLoop, 0, len(d.scopedLoops))
	for _, l := range d.scopedLoops {
		if l != nil {
			loops = append(loops, l)
		}
	}
	d.scopedLoopsMu.Unlock()
	for _, l := range loops {
		stampLoopModelSlots(l, refusalModel, supervisorModel)
	}
	if d.loopManager != nil {
		d.loopManager.SetModelSlots(refusalModel, supervisorModel)
	}
}

// SetClassifierModelConfig re-stamps the classifier slot's resolved model
// config on the dispatcher's LLMClassifier and IntentAnalyzer after a
// models-config hot reload (issue #603): the per-classification-call token
// cap and provenance model recompute from cfg.MaxTokens. Nil-safe.
func (d *Dispatcher) SetClassifierModelConfig(cfg *llm.ModelConfig) {
	if d == nil || cfg == nil {
		return
	}
	if d.llmClassifier != nil {
		d.llmClassifier.SetModelConfig(cfg)
	}
	if d.intentAnalyzer != nil {
		d.intentAnalyzer.SetModelConfig(cfg)
	}
}

// SetClassifierAlias re-stamps the classifier failover alias name on the
// dispatcher's LLMClassifier and IntentAnalyzer after a models-config hot
// reload (issue #605). The dispatcher captured the alias from
// ModelsConfig.ClassifierModel at boot; an empty value keeps the documented
// "classifier" default exactly as NewDispatcher derives it. Nil-safe.
func (d *Dispatcher) SetClassifierAlias(alias string) {
	if d == nil {
		return
	}
	if d.llmClassifier != nil {
		d.llmClassifier.SetClassifierAlias(alias)
	}
	if d.intentAnalyzer != nil {
		d.intentAnalyzer.SetClassifierAlias(alias)
	}
}

// ClassifierAliases returns the resolver alias names the dispatcher's LLM
// classifier and intent analyzer currently fail over on ("" when that
// component is absent). Read view for the models-reload wiring tests
// (issue #605).
func (d *Dispatcher) ClassifierAliases() (classifier, analyzer string) {
	if d == nil {
		return "", ""
	}
	if d.llmClassifier != nil {
		classifier = d.llmClassifier.ClassifierAlias()
	}
	if d.intentAnalyzer != nil {
		analyzer = d.intentAnalyzer.ClassifierAlias()
	}
	return classifier, analyzer
}

// ClassifierTokenCaps returns the per-call classification token caps the
// dispatcher's LLM classifier and intent analyzer currently derive from their
// resolved classifier model config (0 when that component is absent). Read
// view for the models-reload wiring tests (issue #603).
func (d *Dispatcher) ClassifierTokenCaps() (classifier, analyzer int) {
	if d == nil {
		return 0, 0
	}
	if d.llmClassifier != nil {
		classifier = d.llmClassifier.classificationTokenCap()
	}
	if d.intentAnalyzer != nil {
		analyzer = d.intentAnalyzer.classificationTokenCap()
	}
	return classifier, analyzer
}
