package daemon

import (
	"testing"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

func TestRoutableSidecarSpawn(t *testing.T) {
	lc := &llm.RuntimeLifecycleConfig{
		Runtime:      "llama-cpp",
		ModelPath:    "/tmp/s.gguf",
		SpawnCommand: []string{"/usr/bin/env", "ROUTER_PORT=59998", "python3", "/tmp/side.py"},
	}
	got := llamaswap.Routable(lc)
	t.Logf("Routable(port-less sidecar) = %v, want false", got)
	if got {
		t.Fatal("Routable() = true for a port-less sidecar spawn; want false")
	}
}
