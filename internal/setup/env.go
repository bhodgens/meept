package setup

import (
	"context"
	"os"

	"github.com/bhodgens/meept/internal/llm"
)

// ServiceStatus describes the installed daemon service.
type ServiceStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Scope     string `json:"scope,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// RuntimeStatus describes the local LLM runtime installation.
type RuntimeStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// Env abstracts every side effect the setup engine needs. The real
// implementation is RealEnv (env_real.go); hermetic tests inject fakes.
type Env interface {
	Home() string
	ReadFile(path string) ([]byte, error)
	WriteFileAtomic(path string, data []byte, mode os.FileMode) error
	FileExists(path string) bool
	LookupEnv(key string) (string, bool)
	ProvidersConfig() (*llm.ProvidersConfig, error)
	CredentialStore() (*llm.CredentialStore, error)
	ModelStore() (*llm.ModelStore, error)
	RuntimeStatus() RuntimeStatus
	ServiceStatus() ServiceStatus
	InstallRuntime(ctx context.Context, source ModelSource) error
	PullModel(ctx context.Context, source ModelSource, modelID string, progress func(done, total int64)) error
	InstallService(ctx context.Context, scope string) error
	Probe(ctx context.Context, modelRef string) (*Probe, error)
}
