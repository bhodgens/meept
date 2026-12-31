// setup_credentials.go implements the C4 write-only setup credential
// endpoints (setup-onboarding leaf 03).
//
// Contract:
//   - GET    /api/v1/setup/credentials/{provider} -> {provider, present, last4, source}
//   - PUT    /api/v1/setup/credentials/{provider} body {api_key} -> same shape
//   - DELETE /api/v1/setup/credentials/{provider} -> 204
//
// The raw key never leaves the server: responses carry presence and the last
// four characters only, and every audit payload passes the key solely under
// the "api_key" key so auditlog.SanitizePayload redacts it
// (secretKeyFragments covers "api_key"). Every route authorizes through
// RequireSetupAdmin (local and remote admin planes both allowed).
//
// Source resolution mirrors design C3: credential store > provider env var >
// none. Storing a credential always writes the credential store
// ($MEEPT_HOME/credentials.json, 0600 via internal/llm.CredentialStore).
package http

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/setup"
)

// Setup credential source labels returned in the read shape.
const (
	setupCredSourceStore = "credential-store"
	setupCredSourceEnv   = "env"
	setupCredSourceNone  = "none"
)

// setupCredentialResponse is the write-only read shape. It never carries the
// key material: only presence, the last four characters, and the source.
type setupCredentialResponse struct {
	Provider string `json:"provider"`
	Present  bool   `json:"present"`
	Last4    string `json:"last4"`
	Source   string `json:"source"`
}

// setupCredentialEnv returns the setup engine env used for home resolution
// and env lookups (reads MEEPT_HOME at call time).
func setupCredentialEnv() *setup.RealEnv {
	return &setup.RealEnv{}
}

// setupCredentialStore opens the credential store for the current MEEPT_HOME.
func (s *Server) setupCredentialStore() (*llm.CredentialStore, error) {
	return setupCredentialEnv().CredentialStore()
}

// setupCredentialEnvVar returns the conventional env var name for provider:
// the catalog's env_var when the provider is a catalog provider, else
// UPPER_SNAKE(provider)_API_KEY.
func setupCredentialEnvVar(provider string) string {
	for _, entry := range setup.Catalog() {
		if entry.ProviderID == provider && entry.EnvVar != "" {
			return entry.EnvVar
		}
	}
	return strings.ToUpper(strings.ReplaceAll(provider, "-", "_")) + "_API_KEY"
}

// setupCredentialLast4 returns the last four characters of key, or "****" for
// keys too short to mask safely (never echo a short key in full).
func setupCredentialLast4(key string) string {
	if len(key) <= 4 {
		return "****"
	}
	return key[len(key)-4:]
}

// setupCredentialProvider extracts and validates the {provider} path value.
// It writes the 400 response and returns ok=false on failure.
func (s *Server) setupCredentialProvider(w http.ResponseWriter, r *http.Request) (string, bool) {
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "provider is required")
		return "", false
	}
	return provider, true
}

// setupCredentialDescribe computes the write-only read shape for provider:
// credential-store > env > none.
func (s *Server) setupCredentialDescribe(provider string) (setupCredentialResponse, error) {
	store, err := s.setupCredentialStore()
	if err != nil {
		return setupCredentialResponse{}, err
	}
	if key, ok := store.Get(provider); ok && strings.TrimSpace(key) != "" {
		return setupCredentialResponse{
			Provider: provider,
			Present:  true,
			Last4:    setupCredentialLast4(key),
			Source:   setupCredSourceStore,
		}, nil
	}
	if envVar := setupCredentialEnvVar(provider); envVar != "" {
		if value, ok := os.LookupEnv(envVar); ok && strings.TrimSpace(value) != "" {
			return setupCredentialResponse{
				Provider: provider,
				Present:  true,
				Last4:    setupCredentialLast4(value),
				Source:   setupCredSourceEnv,
			}, nil
		}
	}
	return setupCredentialResponse{
		Provider: provider,
		Present:  false,
		Last4:    "",
		Source:   setupCredSourceNone,
	}, nil
}

// handleSetupCredentialGet handles GET /api/v1/setup/credentials/{provider}.
func (s *Server) handleSetupCredentialGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.RequireSetupAdmin(w, r); !ok {
		return
	}
	provider, ok := s.setupCredentialProvider(w, r)
	if !ok {
		return
	}
	resp, err := s.setupCredentialDescribe(provider)
	if err != nil {
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "credential store unavailable")
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleSetupCredentialPut handles PUT /api/v1/setup/credentials/{provider}.
// Body: {"api_key": "..."} — write-only; the key is never echoed.
func (s *Server) handleSetupCredentialPut(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	provider, ok := s.setupCredentialProvider(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	var req struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "invalid credential request body")
		return
	}
	key := strings.TrimSpace(req.APIKey)
	if key == "" {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "api_key is required")
		return
	}
	store, err := s.setupCredentialStore()
	if err != nil {
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "credential store unavailable")
		return
	}
	if err := store.Set(provider, key); err != nil {
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to store credential")
		return
	}
	// The raw key rides ONLY under "api_key" so SanitizePayload redacts it;
	// it is never logged or echoed.
	s.auditSetup(r.Context(), admin, "credential.set", provider, map[string]any{
		"provider": provider,
		"present":  true,
		"source":   setupCredSourceStore,
		"api_key":  key,
	})
	s.writeJSON(w, http.StatusOK, setupCredentialResponse{
		Provider: provider,
		Present:  true,
		Last4:    setupCredentialLast4(key),
		Source:   setupCredSourceStore,
	})
}

// handleSetupCredentialDelete handles DELETE /api/v1/setup/credentials/{provider}.
func (s *Server) handleSetupCredentialDelete(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	provider, ok := s.setupCredentialProvider(w, r)
	if !ok {
		return
	}
	store, err := s.setupCredentialStore()
	if err != nil {
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "credential store unavailable")
		return
	}
	if err := store.Delete(provider); err != nil {
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to delete credential")
		return
	}
	s.auditSetup(r.Context(), admin, "credential.delete", provider, map[string]any{
		"provider": provider,
		"ok":       true,
	})
	w.WriteHeader(http.StatusNoContent)
}
