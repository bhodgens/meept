package setup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// RealEnv is the production Env implementation. Its zero value resolves every
// path from the process environment at call time, so tests can point it at a
// throwaway MEEPT_HOME after construction.
type RealEnv struct{}

// Home returns $MEEPT_HOME (tilde-expanded), defaulting to ~/.meept.
func (e *RealEnv) Home() string {
	home := strings.TrimSpace(os.Getenv("MEEPT_HOME"))
	if home == "~" {
		if h, err := os.UserHomeDir(); err == nil {
			return h
		}
		return home
	}
	if strings.HasPrefix(home, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, home[2:])
		}
	}
	if home != "" {
		return home
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".meept"
	}
	return filepath.Join(h, ".meept")
}

// ReadFile reads path from disk.
func (e *RealEnv) ReadFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("setup: read %s: %w", path, err)
	}
	return data, nil
}

// WriteFileAtomic writes data to path via a temp file in the same directory
// followed by a rename, with the requested mode (default 0600).
func (e *RealEnv) WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o600
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("setup: create dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".setup-*.tmp")
	if err != nil {
		return fmt.Errorf("setup: create temp for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
				// Best-effort cleanup; the write error is the caller's signal.
				return
			}
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		if cerr := tmp.Close(); cerr != nil {
			return fmt.Errorf("setup: chmod temp for %s: %w (close: %v)", path, err, cerr)
		}
		return fmt.Errorf("setup: chmod temp for %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		if cerr := tmp.Close(); cerr != nil {
			return fmt.Errorf("setup: write temp for %s: %w (close: %v)", path, err, cerr)
		}
		return fmt.Errorf("setup: write temp for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("setup: close temp for %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("setup: rename temp to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// FileExists reports whether path exists.
func (e *RealEnv) FileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// LookupEnv reads a process environment variable at call time.
func (e *RealEnv) LookupEnv(key string) (string, bool) {
	return os.LookupEnv(key)
}

// ProvidersConfig loads the merged bundled + user models configuration.
func (e *RealEnv) ProvidersConfig() (*llm.ProvidersConfig, error) {
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return nil, fmt.Errorf("setup: load providers config: %w", err)
	}
	return cfg, nil
}

// CredentialStore opens the credential store in the current MEEPT_HOME.
func (e *RealEnv) CredentialStore() (*llm.CredentialStore, error) {
	store, err := llm.NewCredentialStore(e.Home())
	if err != nil {
		return nil, fmt.Errorf("setup: open credential store: %w", err)
	}
	return store, nil
}

// ModelStore opens the local model store ($MEEPT_MODELS_DIR else
// $MEEPT_HOME/models).
func (e *RealEnv) ModelStore() (*llm.ModelStore, error) {
	dir := strings.TrimSpace(os.Getenv("MEEPT_MODELS_DIR"))
	if dir == "" {
		dir = filepath.Join(e.Home(), "models")
	}
	store, err := llm.OpenModelStore(dir)
	if err != nil {
		return nil, fmt.Errorf("setup: open model store %s: %w", dir, err)
	}
	return store, nil
}

// RuntimeStatus reports the local runtime installation. Provisioning lands in
// the follow-up provisioning leaf.
func (e *RealEnv) RuntimeStatus() RuntimeStatus {
	return RuntimeStatus{Detail: "runtime provisioning not implemented yet"}
}

// ServiceStatus reports the daemon service state. Provisioning lands in the
// follow-up provisioning leaf.
func (e *RealEnv) ServiceStatus() ServiceStatus {
	return ServiceStatus{Detail: "service provisioning not implemented yet"}
}

// InstallRuntime is a stub in the engine core leaf.
func (e *RealEnv) InstallRuntime(_ context.Context, source ModelSource) error {
	return fmt.Errorf("setup: runtime install for %q not implemented yet", source)
}

// PullModel is a stub in the engine core leaf.
func (e *RealEnv) PullModel(_ context.Context, source ModelSource, modelID string, _ func(done, total int64)) error {
	return fmt.Errorf("setup: model pull for %q/%q not implemented yet", source, modelID)
}

// InstallService is a stub in the engine core leaf.
func (e *RealEnv) InstallService(_ context.Context, scope string) error {
	return fmt.Errorf("setup: service install (%s scope) not implemented yet", scope)
}

// Probe returns no probe result in the engine core leaf; the provisioning
// leaf fills the live one-token probe.
func (e *RealEnv) Probe(_ context.Context, _ string) (*Probe, error) {
	return nil, nil
}
