package setup

// HostedURL is the hosted meept cloud endpoint shown in the setup catalog.
const HostedURL = "https://hosted.meept.dev"

// StatusResponse is the C4 GET /api/v1/setup/status payload. It is shared by
// the setup service, the CLI wizard, and the GUI so every surface renders the
// same status shape.
//
// Complete is true when setup has been applied (state UpdatedAt is non-zero)
// AND Verify reported no failing non-warn check (a check with OK=false and
// Warn=false). Warn-only checks (runtime/service not installed, missing
// optional credential) never block Complete.
type StatusResponse struct {
	Version       int           `json:"version"`
	InstanceID    string        `json:"instance_id"`
	Role          Role          `json:"role"`
	Exposure      Exposure      `json:"exposure"`
	Cloud         CloudOptions  `json:"cloud"`
	Complete      bool          `json:"complete"`
	DaemonRunning bool          `json:"daemon_running"`
	Checks        []Check       `json:"checks"`
	Service       ServiceStatus `json:"service"`
}

// CatalogModelEntry is one catalog model with its display metadata. All keys
// are always emitted (snake_case) so GUI clients can rely on their presence.
type CatalogModelEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Recommended bool   `json:"recommended"`
	Local       bool   `json:"local"`
	Size        string `json:"size"`
	SizeBytes   int64  `json:"size_bytes"`
}

// CatalogSourceEntry is one catalog model source/provider entry.
type CatalogSourceEntry struct {
	ID         string              `json:"id"`
	Source     ModelSource         `json:"source"`
	ProviderID string              `json:"provider_id"`
	API        string              `json:"api"`
	BaseURL    string              `json:"base_url"`
	EnvVar     string              `json:"env_var"`
	NoAuth     bool                `json:"no_auth"`
	Models     []CatalogModelEntry `json:"models"`
}

// CatalogProviderEntry describes one provider's auth kind and env var.
type CatalogProviderEntry struct {
	ID     string `json:"id"`
	Auth   string `json:"auth"` // "none" | "api_key"
	EnvVar string `json:"env_var"`
}

// HostedStatus reports the hosted cloud endpoint and its availability. It
// stays unavailable until the hosted phase ships.
type HostedStatus struct {
	URL       string `json:"url"`
	Available bool   `json:"available"`
}

// CatalogResponse is the C4 GET /api/v1/setup/catalog payload.
type CatalogResponse struct {
	ModelSources []CatalogSourceEntry   `json:"model_sources"`
	Providers    []CatalogProviderEntry `json:"providers"`
	Hosted       HostedStatus           `json:"hosted"`
}

// BuildCatalogResponse maps the built-in engine catalog onto the shared C4
// response shape. Providers are derived from the catalog entries (deduped by
// provider id) and hosted stays unavailable until the hosted phase.
func BuildCatalogResponse() *CatalogResponse {
	entries := Catalog()
	resp := &CatalogResponse{
		ModelSources: make([]CatalogSourceEntry, 0, len(entries)),
		Providers:    []CatalogProviderEntry{},
		Hosted: HostedStatus{
			URL:       HostedURL,
			Available: false,
		},
	}
	seenProviders := make(map[string]bool, len(entries))
	for _, entry := range entries {
		models := make([]CatalogModelEntry, 0, len(entry.Models))
		for _, m := range entry.Models {
			models = append(models, CatalogModelEntry{
				ID:          m.ID,
				Name:        m.Name,
				Recommended: m.Recommended,
				Local:       m.Local,
				Size:        m.Size,
				SizeBytes:   m.SizeBytes,
			})
		}
		resp.ModelSources = append(resp.ModelSources, CatalogSourceEntry{
			ID:         entry.ID,
			Source:     entry.Source,
			ProviderID: entry.ProviderID,
			API:        entry.API,
			BaseURL:    entry.BaseURL,
			EnvVar:     entry.EnvVar,
			NoAuth:     entry.NoAuth,
			Models:     models,
		})
		if entry.Source == ModelSourceManual || entry.ProviderID == "" || seenProviders[entry.ProviderID] {
			continue
		}
		seenProviders[entry.ProviderID] = true
		authKind := "api_key"
		if entry.NoAuth {
			authKind = "none"
		}
		resp.Providers = append(resp.Providers, CatalogProviderEntry{
			ID:     entry.ProviderID,
			Auth:   authKind,
			EnvVar: entry.EnvVar,
		})
	}
	return resp
}
