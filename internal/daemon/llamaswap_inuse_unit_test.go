package daemon

import (
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

func TestHybridInUseSetCoversSidecar(t *testing.T) {
	providers := &llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local-swap/lfm-a", "router-sidecar/prompt-router"}},
		},
	}
	inUse := llm.BuildModelsInUse(nil, llm.ModelSlots{}, providers.ModelAliases, nil)
	if _, ok := inUse["router-sidecar/prompt-router"]; !ok {
		t.Fatalf("in-use set missing router-sidecar/prompt-router: %v", inUse)
	}
	_ = config.LlamaSwapConfig{}
}
