package llm

import "sync"

// Credential resolution overlay (design C3, issue #574).
//
// Provider configs are overlaid with the credential store's key at load time:
// store entry > process env var > $MEEPT_HOME/env script. The env and script
// legs are the existing ${VAR} expansion; this overlay is the highest-
// precedence leg and runs after unmarshal, so a models.json5 that leaves
// apiKey empty (or references an unset variable) still resolves when the
// store holds a key.

var (
	credStoreMu  sync.RWMutex
	credStoreRef *CredentialStore
)

// SetCredentialStore installs the daemon-wide credential store consulted by
// LoadProvidersConfig. Nil clears the overlay (env/script only, the default).
func SetCredentialStore(store *CredentialStore) {
	credStoreMu.Lock()
	credStoreRef = store
	credStoreMu.Unlock()
}

// currentCredentialStore returns the installed store, if any.
func currentCredentialStore() *CredentialStore {
	credStoreMu.RLock()
	defer credStoreMu.RUnlock()
	return credStoreRef
}

// applyCredentialOverlay sets provider.Options.APIKey from the credential
// store when the store holds a non-empty key for that provider. It never
// mutates the store and never logs key material.
func applyCredentialOverlay(cfg *ProvidersConfig) {
	if cfg == nil || len(cfg.Providers) == 0 {
		return
	}
	store := currentCredentialStore()
	if store == nil {
		return
	}
	for id, provider := range cfg.Providers {
		key, ok := store.Get(id)
		if !ok || key == "" {
			continue
		}
		provider.Options.APIKey = key
		cfg.Providers[id] = provider
	}
}
