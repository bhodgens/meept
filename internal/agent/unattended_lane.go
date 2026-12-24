package agent

// C6 multi-lane posture threading (leaf 03-unattended-perms follow-up).
// The posture carrier itself lives in internal/tools (unattended_ctx.go,
// semantics unchanged); this file only moves the DECLARATION from the
// handler to the dispatcher lanes via the RequestModel dual-lane pattern:
//
//   - dispatch ctx stamp: the handler threads unattendedPostureFor(req)
//     into the ClassifyAndRoute ctx; the classifier chain preserves the
//     ctx end-to-end (verified: no ctx re-derivation between handler.go
//     and every DispatchResult build site), so a deferred stamp on the
//     turn result covers every lane, exactly like the ThreadConversationID
//     stamp in ClassifyAndRoute.
//   - task metadata read: the step-job processor arms the task-scoped
//     loop from the durable unattended_posture block StrategicPlanner
//     writes (the model_override/turn_difficulty channel).
//
// Interactive turns never stamp (Source=="" -> ctx unchanged -> result
// field nil -> every consumer keeps today's behavior, D2).

import (
	"context"
	"encoding/json"

	"github.com/bhodgens/meept/internal/tools"
)

// unattendedDispatchCtxKey holds the handler-resolved posture for the
// dispatch ctx. Unexported struct{} key, value carrier — the exact shape
// of tools.unattendedPostureCtxKey.
type unattendedDispatchCtxKey struct{}

// ContextWithUnattendedPostureForDispatch stamps the C6 posture onto the
// dispatch ctx before ClassifyAndRoute. A posture without a Source is not
// unattended: ctx comes back unchanged (interactive lane, byte-identical).
func ContextWithUnattendedPostureForDispatch(ctx context.Context, p tools.UnattendedPosture) context.Context {
	if ctx == nil || p.Source == "" {
		return ctx
	}
	return context.WithValue(ctx, unattendedDispatchCtxKey{}, p)
}

// UnattendedPostureFromDispatchContext reads the posture stamped by
// ContextWithUnattendedPostureForDispatch. ok=false for every interactive
// dispatch ctx.
func UnattendedPostureFromDispatchContext(ctx context.Context) (tools.UnattendedPosture, bool) {
	if ctx == nil {
		return tools.UnattendedPosture{}, false
	}
	p, ok := ctx.Value(unattendedDispatchCtxKey{}).(tools.UnattendedPosture)
	if !ok || p.Source == "" {
		return tools.UnattendedPosture{}, false
	}
	return p, true
}

// UnattendedPostureFromTaskMetadata extracts the C6 posture block the
// StrategicPlanner merged onto the task's metadata (the same channel the
// step-job processor already reads for turn_difficulty/model_override).
// Fail-closed on every malformed shape — a non-map block, a missing or
// non-"scheduler" source, or a non-string field — returns ok=false so the
// step loop arms nothing rather than trusting a corrupt row (the read
// side never widens the enum; enforcement normalization ran handler-side
// at posture resolve).
func UnattendedPostureFromTaskMetadata(metadata json.RawMessage) (tools.UnattendedPosture, bool) {
	if len(metadata) == 0 {
		return tools.UnattendedPosture{}, false
	}
	var meta map[string]any
	if err := json.Unmarshal(metadata, &meta); err != nil {
		return tools.UnattendedPosture{}, false
	}
	return unattendedPostureFromMetaMap(meta)
}

// unattendedPostureFromMetaMap is the shape-tolerant reader shared by the
// json.RawMessage entry and the step processor's already-parsed metadata
// map (map[string]any decodes nested objects as map[string]interface{}).
func unattendedPostureFromMetaMap(meta map[string]any) (tools.UnattendedPosture, bool) {
	block, ok := meta["unattended_posture"].(map[string]any)
	if !ok {
		return tools.UnattendedPosture{}, false
	}
	source, _ := block["source"].(string)
	if source != "scheduler" {
		return tools.UnattendedPosture{}, false
	}
	jobID, _ := block["job_id"].(string)
	perm, _ := block["permission"].(string)
	root, _ := block["session_root"].(string)
	switch perm {
	case "", "full", "workspace-write", "read-only":
	default:
		// Junk permission on a durable row: normalize to "" — the
		// executor's fail-closed enum switch treats only the pinned
		// values, and "" is today's full-knob posture; the block never
		// smuggles an out-of-enum value into enforcement.
		perm = ""
	}
	return tools.UnattendedPosture{
		Source:      source,
		JobID:       jobID,
		Permission:  perm,
		SessionRoot: root,
	}, true
}
