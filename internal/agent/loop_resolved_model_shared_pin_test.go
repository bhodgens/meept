package agent

// Bughunt C-09 pin: lastResolvedModel is a FIELD on AgentLoop, and one loop is
// shared by every concurrent turn of the same session/task
// (Registry.GetForTask hands the same *AgentLoop to every step job of a task;
// the chat handler's sessionLoop likewise serves the session's turns). The slot
// therefore holds the MOST RECENTLY RESOLVED turn's model — not "the CURRENT
// turn's" as the field doc used to read — so a turn that resolves later
// overwrites what an earlier still-running turn's model-identity readers
// (currentModelInfo) observe.
//
// A per-turn fix means threading the resolved *ModelConfig through the turn
// (loop.go field, loop_reasoning_cycle.go / loop_task_run.go read sites), which
// is outside this lane's ownership; this pin records the OBSERVED semantics so
// a future refactor is a deliberate, visible change rather than a silent one.
// Impact today is observability only: the readers feed log/metric identity, not
// routing.

import (
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

func TestLastResolvedModelSlotIsLoopScoped(t *testing.T) {
	loop := NewAgentLoop("shared-loop-session", t.TempDir())
	if loop.llmClient != nil {
		t.Fatal("precondition: a nil llmClient forces currentModelInfo onto the resolved-model fallback")
	}

	loop.setLastResolvedModel(&llm.ModelConfig{ModelID: "model-a", ProviderID: "prov-a"})
	if id, prov := loop.currentModelInfo(); id != "model-a" || prov != "prov-a" {
		t.Fatalf("first resolution not observable: %q/%q", id, prov)
	}

	// A second turn resolving on the SAME loop replaces the slot ...
	loop.setLastResolvedModel(&llm.ModelConfig{ModelID: "model-b", ProviderID: "prov-b"})
	// ... so the FIRST turn's late reader now reports the second turn's model.
	// This is the shared-slot behavior: last resolution wins, per loop.
	if id, prov := loop.currentModelInfo(); id != "model-b" || prov != "prov-b" {
		t.Fatalf("slot is not loop-scoped last-writer-wins: %q/%q", id, prov)
	}

	// A nil resolution never clears the slot (guarded setter): the last real
	// resolution keeps answering rather than degrading to "unknown".
	loop.setLastResolvedModel(nil)
	if id, _ := loop.currentModelInfo(); id != "model-b" {
		t.Fatalf("nil resolution clobbered the slot: %q", id)
	}
}
