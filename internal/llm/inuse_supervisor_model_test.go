package llm_test

import (
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// TestBuildModelsInUse_SupervisorModelSlot pins that a configured
// supervisor_model slot value enters the boot pre-warm set
// (refusal-supervisor branch 05, inuse parity with the refusal_model
// slot): a local supervisor-judge endpoint must start at boot instead
// of being found dead on the first flagged reply.
func TestBuildModelsInUse_SupervisorModelSlot(t *testing.T) {
	slots := llm.ModelSlots{SupervisorModel: "mlx-local/judge-8b"}
	got := llm.BuildModelsInUse(nil, slots, nil, nil)
	want := map[string]struct{}{
		"mlx-local/judge-8b": {},
	}
	if !mapsEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Empty slot stays out of the set (feature off).
	got = llm.BuildModelsInUse(nil, llm.ModelSlots{}, nil, nil)
	if len(got) != 0 {
		t.Errorf("empty supervisor slot contributed %v, want empty set", got)
	}
}
