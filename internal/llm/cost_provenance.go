package llm

import appmetrics "github.com/bhodgens/meept/internal/metrics"

// Cost provenance (session-fidelity C-D3).
//
// Every llm_calls row carries a (cost_status, cost_source) pair describing
// HOW cost_usd was produced. The clients themselves only ever compute
// list-price estimates from the effective ModelConfig's per-million prices
// (models.json5), so a successful call on a priced model is
// estimated/models_json5 and a successful call on a model with no price
// entry is unpriced/none. Error rows (no cost produced) are unknown/none.
// Provider-reported costs (ACP harness usage payloads) land as
// provider_reported/provider on the persistence side.

// stampResponseCost computes resp.CostUSD from cfg's per-million prices and
// stamps the matching list-price provenance on the response so the async
// record path can label the row without re-deriving prices.
func stampResponseCost(resp *Response, cfg *ModelConfig) {
	if resp == nil {
		return
	}
	var inCost, outCost float64
	if cfg != nil {
		inCost = cfg.CostPerMillionInput
		outCost = cfg.CostPerMillionOutput
	}
	resp.CostUSD = float64(resp.Usage.PromptTokens)*inCost/1_000_000 +
		float64(resp.Usage.CompletionTokens)*outCost/1_000_000
	if inCost > 0 || outCost > 0 {
		resp.costStatus = appmetrics.CostStatusEstimated
		resp.costSource = appmetrics.CostSourceModelsJSON5
	} else {
		resp.costStatus = appmetrics.CostStatusUnpriced
		resp.costSource = appmetrics.CostSourceNone
	}
	resp.costProvenanceSet = true
}

// costProvenanceForRecord resolves the (cost_status, cost_source) pair for
// one llm_calls row: errors and unknown models are unknown/none; otherwise a
// stamped response carries its list-price provenance; an unstamped response
// (hand-built test records / legacy paths) falls back to estimated when a
// cost was produced and unpriced when none was.
func costProvenanceForRecord(isErr bool, modelID string, resp *Response, costUSD float64) (string, string) {
	if isErr || modelID == "" {
		return appmetrics.CostStatusUnknown, appmetrics.CostSourceNone
	}
	if resp != nil && resp.costProvenanceSet {
		return resp.costStatus, resp.costSource
	}
	if costUSD > 0 {
		return appmetrics.CostStatusEstimated, appmetrics.CostSourceModelsJSON5
	}
	return appmetrics.CostStatusUnpriced, appmetrics.CostSourceNone
}
