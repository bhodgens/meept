package setup

import (
	"context"
	"fmt"
	"strings"
)

// modelPullSpec names the HuggingFace GGUF repo and quant substring for a
// catalog model that needs local weights.
type modelPullSpec struct {
	RepoID string
	Quant  string
}

// modelPullSpecs maps the bundled local-llama catalog model ids to the
// HuggingFace repo llm.ModelStore.Pull downloads. Both the bare model id and
// the "<provider-id>/<model-id>" form resolve.
var modelPullSpecs = map[string]modelPullSpec{
	"local-gguf/lfm-8b-gguf": {RepoID: "LiquidAI/LFM2.5-8B-A1B-GGUF", Quant: "Q4_K_M"},
	"lfm-8b-gguf":            {RepoID: "LiquidAI/LFM2.5-8B-A1B-GGUF", Quant: "Q4_K_M"},
}

// modelPullSpecFor resolves a source + model id to its HuggingFace repo spec.
func modelPullSpecFor(source ModelSource, modelID string) (modelPullSpec, bool) {
	if source != ModelSourceLocalLlama {
		return modelPullSpec{}, false
	}
	trimmed := strings.TrimSpace(modelID)
	if spec, ok := modelPullSpecs[trimmed]; ok {
		return spec, true
	}
	if spec, ok := modelPullSpecs["local-gguf/"+trimmed]; ok {
		return spec, true
	}
	return modelPullSpec{}, false
}

// PullModel downloads the model weights for modelID into the local model store
// ($MEEPT_MODELS_DIR else $MEEPT_HOME/models) through llm.ModelStore.Pull.
// Manual and cloud sources need no local pull and return a clear error.
func (e *RealEnv) PullModel(ctx context.Context, source ModelSource, modelID string, progress func(done, total int64)) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("setup: pull model %s: %w", modelID, err)
	}
	switch source {
	case ModelSourceManual:
		return fmt.Errorf("setup: no local pull needed for manual endpoints (%q is served by its endpoint)", modelID)
	case ModelSourceCloud:
		return fmt.Errorf("setup: no local pull needed for cloud models (%q is served remotely)", modelID)
	case ModelSourceLocalMLX:
		return fmt.Errorf("setup: no GGUF pull mapping for local-mlx %q; pull the MLX weights manually", modelID)
	}
	spec, ok := modelPullSpecFor(source, modelID)
	if !ok {
		return fmt.Errorf("setup: no HuggingFace repo mapping for %s model %q; add it in internal/setup/provision.go or run meept model pull <repo-id>", source, modelID)
	}
	store, err := e.ModelStore()
	if err != nil {
		return err
	}
	if _, err := store.Pull(ctx, spec.RepoID, spec.Quant, progress); err != nil {
		return fmt.Errorf("setup: pull %s (%s quant %s): %w", modelID, spec.RepoID, spec.Quant, err)
	}
	return nil
}
