package llm

// Effective model metadata view for the structured config surface (issue
// #599): the effective context_limit and where it came from, plus the
// effective max_output. Precedence is the frozen rule:
//
//  1. explicit models.json5 per-model value ALWAYS wins -> "config"
//  2. discovered metadata beats built-in defaults       -> "discovered"
//  3. static built-in catalog default is last resort    -> "catalog"
//  4. nothing known                                     -> "unknown"
//
// Rule 2 covers both a blank config value and a NON-BLANK non-explicit
// (bundled-default) config value when allow_context_override is true —
// the shipped default since issue #604 (2027-01-01). AllowContextOverride
// false keeps bundled/built-in defaults over discovered values; explicit
// user values are never replaced in either mode.
const (
	ContextSourceConfig     = "config"
	ContextSourceDiscovered = "discovered"
	ContextSourceCatalog    = "catalog"
	ContextSourceUnknown    = "unknown"
)

// EffectiveModelMeta is one model's effective metadata as surfaced on
// GET /api/v1/config/models/structured (`model_meta.<model>`).
type EffectiveModelMeta struct {
	ContextLimit  int    `json:"context_limit"`
	ContextSource string `json:"context_source"`
	MaxOutput     int    `json:"max_output"`
}

// BuildModelMeta computes the effective metadata for every provider model in
// cfg, keyed by "provider/modelKey" (the map key under providers.<p>.models).
// stored is the persisted discovered-metadata map (keyed "provider/model");
// nil is fine. allowOverride mirrors llm.context_discovery.allow_context_override
// (shipped default true since issue #604; explicit config values still win).
func BuildModelMeta(cfg *ProvidersConfig, stored map[string]ModelMetadata, allowOverride bool) map[string]EffectiveModelMeta {
	out := make(map[string]EffectiveModelMeta)
	if cfg == nil {
		return out
	}
	hasMarks := cfg.ExplicitModels != nil
	for providerID, provider := range cfg.Providers {
		for modelKey, def := range provider.Models {
			key := providerID + "/" + modelKey
			var ex ModelExplicit
			if hasMarks {
				ex = cfg.ExplicitModels[key]
			} else {
				ex = ModelExplicit{
					ContextLimit: def.ContextLimit != 0,
					MaxOutput:    def.MaxOutput != 0,
				}
			}
			meta, ok := stored[key]
			if !ok && def.Name != "" && def.Name != modelKey {
				meta, ok = stored[providerID+"/"+def.Name]
			}
			if !ok {
				meta = ModelMetadata{}
			}

			eff := EffectiveModelMeta{}
			cfgVal := def.ContextLimit
			switch {
			case cfgVal != 0 && ex.ContextLimit:
				// Rule 1: explicit models.json5 value always wins.
				eff.ContextLimit, eff.ContextSource = cfgVal, ContextSourceConfig
			case cfgVal == 0 && meta.ContextLimit > 0:
				// Rule 2: discovered fills a blank config value.
				eff.ContextLimit, eff.ContextSource = meta.ContextLimit, ContextSourceDiscovered
			case cfgVal != 0 && !ex.ContextLimit:
				// Non-blank non-explicit (bundled default): discovered may
				// replace it only under allow_context_override; otherwise
				// the configured default stands.
				if allowOverride && meta.ContextLimit > 0 {
					eff.ContextLimit, eff.ContextSource = meta.ContextLimit, ContextSourceDiscovered
				} else {
					eff.ContextLimit, eff.ContextSource = cfgVal, ContextSourceConfig
				}
			default:
				// Rule 3: static built-in catalog default is last resort.
				if entry, found := lookupCatalogModel(providerID, modelKey, def.Name); found && entry.ContextWindow > 0 {
					eff.ContextLimit, eff.ContextSource = entry.ContextWindow, ContextSourceCatalog
				} else {
					eff.ContextLimit, eff.ContextSource = 0, ContextSourceUnknown
				}
			}

			// max_output: explicit config > discovered > 0.
			switch {
			case def.MaxOutput != 0 && ex.MaxOutput:
				eff.MaxOutput = def.MaxOutput
			case def.MaxOutput == 0 && meta.MaxOutput > 0:
				eff.MaxOutput = meta.MaxOutput
			case def.MaxOutput != 0 && !ex.MaxOutput:
				if allowOverride && meta.MaxOutput > 0 {
					eff.MaxOutput = meta.MaxOutput
				} else {
					eff.MaxOutput = def.MaxOutput
				}
			default:
				eff.MaxOutput = 0
			}

			out[key] = eff
		}
	}
	return out
}

// lookupCatalogModel finds a static catalog entry by model key, falling back
// to the display Name when it differs.
func lookupCatalogModel(providerID, modelKey, name string) (ModelCatalogEntry, bool) {
	if entry, ok := GetModel(providerID, modelKey); ok && entry != nil {
		return *entry, true
	}
	if name != "" && name != modelKey {
		if entry, ok := GetModel(providerID, name); ok && entry != nil {
			return *entry, true
		}
	}
	return ModelCatalogEntry{}, false
}
