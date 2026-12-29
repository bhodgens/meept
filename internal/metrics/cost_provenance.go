// Package metrics: cost provenance vocabulary (session-fidelity C-D3).
//
// Every llm_calls row carries cost_status + cost_source describing HOW its
// cost_usd was produced:
//
//	estimated / models_json5   list-price estimate from a configured model
//	                           price entry (models.json5 per-million prices)
//	provider_reported / provider  a cost reported by the serving provider
//	                           (ACP harness usage payload)
//	unpriced / none            the model exists but carries no price entry
//	unknown / none             an error call or unknown model (no cost)
//
// The strings are a frozen contract surface (API totals count by
// cost_status); never rename them or introduce a near-synonym.
package metrics

const (
	CostStatusEstimated        = "estimated"
	CostStatusProviderReported = "provider_reported"
	CostStatusUnpriced         = "unpriced"
	CostStatusUnknown          = "unknown"

	CostSourceModelsJSON5 = "models_json5"
	CostSourceProvider    = "provider"
	CostSourceNone        = "none"
)
