package agent

// ToolIdempotency is the executor-side dedupe layer for side-effecting
// tool calls (issue #298, first slice). Wired only when
// tools.idempotency.enabled is true AND the store opened at boot; a nil
// *ToolIdempotency (or nil store) keeps the legacy un-deduped path
// byte-identical (docs/agents/opt-in-defaults.md posture).
//
// Flow inside Executor.Execute, placed AFTER every authorization gate
// (fail-closed security check, exposure-plan gate, registry lookup,
// permission/group gate) and BEFORE the result-cache lookup, mirroring
// the cache-hit placement rule (bughunt A2-5: a replay must never bypass
// authorization):
//
//  1. Mint the deterministic key (tool, scope, canonical args hash).
//  2. LookupResult: completed row -> replay the recorded outcome WITHOUT
//     re-executing; the envelope is stamped idempotent_replay=true.
//  3. Row exists but no completed result (in-flight/crashed):
//     re-executable only after the lease window (LeaseSeconds from the
//     row's created_at). Inside the window the call is refused with an
//     in-flight marker (never a silent success, never a double write).
//  4. No row: Claim (atomic INSERT) then execute; on completion record
//     the outcome JSON. A failed execution records nothing: the next
//     identical call re-executes (retry semantics preserved).

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
)

// ToolIdempotency couples the durable store with the resolved config.
type ToolIdempotency struct {
	store    *SQLiteIdempotencyStore
	lease    time.Duration
	logger   *slog.Logger
	scopeNow func() string
	clockNow func() time.Time // injectable for lease tests
}

// ToolIdempotencyConfig is the resolved [tools.idempotency] block.
type ToolIdempotencyConfig struct {
	LeaseSeconds int
}

// NewToolIdempotency builds the executor-side layer over a live store.
// scopeNow returns the current task/turn scope id ("" when none is known
// — the key still forms over tool+args). A nil logger defaults to
// slog.Default(); a nil clockNow reads the real clock.
func NewToolIdempotency(store *SQLiteIdempotencyStore, cfg ToolIdempotencyConfig, logger *slog.Logger) *ToolIdempotency {
	if logger == nil {
		logger = slog.Default()
	}
	lease := time.Duration(cfg.LeaseSeconds) * time.Second
	if lease <= 0 {
		lease = 300 * time.Second // documented default
	}
	return &ToolIdempotency{
		store:    store,
		lease:    lease,
		logger:   logger,
		scopeNow: func() string { return "" },
		clockNow: time.Now,
	}
}

// SetScopeProvider wires the scope idempotency keys scope over (the
// task/turn identity). Called at executor construction from the loop.
func (t *ToolIdempotency) SetScopeProvider(fn func() string) {
	if t == nil || fn == nil {
		return
	}
	t.scopeNow = fn
}

// CloseStore releases the underlying sqlite handle. Nil-safe.
func (t *ToolIdempotency) CloseStore() error {
	if t == nil || t.store == nil {
		return nil
	}
	return t.store.Close()
}

// idempotencyOutcome is the pre-execution verdict for one call.
type idempotencyOutcome struct {
	replay   *ExecutionResult // non-nil: return this, do not execute
	key      string           // minted key (for the completion path)
	beginRun bool             // claim granted: execute and record
}

// begin consults the store for key. Only calls to tools in the
// protected set reach here (executor-side gate).
// beginKey is the production entry: the executor mints the deterministic
// key through the exported IdempotencyKey and hands the final key here.
func (t *ToolIdempotency) beginKey(ctx context.Context, toolName, scope, key string) idempotencyOutcome {
	prefix := toolName + "\x1f" + scope + "\x1f"
	return t.begin(ctx, toolName, scope, strings.TrimPrefix(key, prefix))
}

func (t *ToolIdempotency) begin(ctx context.Context, toolName, scope, argsHash string) idempotencyOutcome {
	if t == nil || t.store == nil || !IdempotentToolNames[toolName] {
		return idempotencyOutcome{beginRun: true}
	}
	key := IdempotencyKeyFromHash(toolName, scope, argsHash)

	if recorded, found, err := t.store.LookupResult(ctx, key); err == nil && found {
		if recorded != nil {
			// Completed prior execution: replay WITHOUT re-executing.
			res, decErr := replayedExecutionResult("", recorded)
			if decErr == nil {
				t.logger.Info("idempotent replay: returning recorded tool outcome",
					"tool", toolName, "scope", scope)
				return idempotencyOutcome{replay: res, key: key}
			}
			t.logger.Warn("idempotent replay: recorded result undecodable; treating as re-executable",
				"tool", toolName, "error", decErr)
		} else {
			// Claimed but not completed: lease question.
			if created, ok, cErr := t.store.CreatedAtNanos(ctx, key); cErr == nil && ok {
				age := t.clockNow().Sub(time.Unix(0, created))
				if age < t.lease {
					t.logger.Info("idempotent in-flight call inside lease window; refusing re-execution",
						"tool", toolName, "age_seconds", int(age.Seconds()), "lease_seconds", int(t.lease.Seconds()))
					return idempotencyOutcome{replay: &ExecutionResult{
						Success: false,
						Error:   "idempotency: an identical call is in flight (lease window not expired); not re-executing",
					}, key: key}
				}
				// Lease expired: treat as re-executable. Delete the
				// stale in-flight row (only possible while it stays
				// uncompleted — a concurrent claimant's completion is
				// preserved) and fall through to a fresh claim.
				if _, delErr := t.store.DeleteUncompleted(ctx, key); delErr != nil {
					t.logger.Warn("idempotency: stale lease row delete failed",
						"tool", toolName, "error", delErr)
				}
			}
		}
	}

	granted, err := t.store.Claim(ctx, key, toolName, scope, t.clockNow().UnixNano())
	if err != nil {
		// Store failure must never block the tool: degrade to execute.
		t.logger.Warn("idempotency store claim failed; executing without dedupe",
			"tool", toolName, "error", err)
		return idempotencyOutcome{beginRun: true}
	}
	return idempotencyOutcome{beginRun: granted, key: key}
}

// complete records the outcome for an owned execution. Best-effort: a
// store failure logs and moves on (the execution already happened).
func (t *ToolIdempotency) complete(ctx context.Context, key, toolName string, res *ExecutionResult) {
	if t == nil || t.store == nil || key == "" || res == nil {
		return
	}
	recorded, err := jsonMarshalResult(res)
	if err != nil {
		t.logger.Warn("idempotency: result serialization failed; outcome not recorded",
			"tool", toolName, "error", err)
		return
	}
	if err := t.store.CompleteResult(ctx, key, executionResultDigest(recorded), recorded); err != nil {
		t.logger.Warn("idempotency: outcome recording failed",
			"tool", toolName, "error", err)
	}
}

// abandon deletes the claim row after a FAILED execution so the next
// identical call re-executes cleanly (retry semantics preserved). If the
// row already completed (a concurrent claimant won), the delete is a
// no-op — a completed outcome must never be erased by a later failure.
func (t *ToolIdempotency) abandon(ctx context.Context, key, toolName string) {
	if t == nil || t.store == nil || key == "" {
		return
	}
	if _, err := t.store.DeleteUncompleted(ctx, key); err != nil {
		t.logger.Warn("idempotency: claim abandon failed (row stays until lease expiry)",
			"tool", toolName, "error", err)
	}
}

// jsonMarshalResult serializes the replay-relevant ExecutionResult view.
func jsonMarshalResult(res *ExecutionResult) ([]byte, error) {
	return json.Marshal(idempotentResultView{
		ToolCallID: res.ToolCallID,
		Success:    res.Success,
		Result:     res.Result,
		Error:      res.Error,
	})
}

// idempotentResultView is the recorded shape: the fields a replay must
// restore (mirrors ExecutionResult's wire fields; evidence/taint are
// deliberately excluded — a replay re-derives nothing, it presents the
// recorded outcome).
type idempotentResultView struct {
	ToolCallID string `json:"tool_call_id,omitempty"`
	Success    bool   `json:"success"`
	Result     any    `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
}
