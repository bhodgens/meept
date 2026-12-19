package llm

import (
	"context"
	"errors"
	"log/slog"
	"time"

	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

// Leaf 10 (mission-control-foundation C5): production writers for
// metrics.Store.RecordError. One row is written per classified transient
// failure that TRIGGERS A RETRY at the retry-scheduling site inside the
// short-retry loops (NOT per request, NOT on success, NOT on the
// early-exit paths that never retry: refusal, quota (QuotaResetError),
// context overflow, fatal, and NOT on budget exhaustion, which is a
// terminal row already ledgered in llm_calls).
//
// The write is synchronous: it fires once per retried attempt (bounded by
// shortRetries, default single digits) from a path that is already
// sleeping for the backoff step, so a sub-millisecond INSERT never lands
// on the hot success path. A recording failure never changes the retry
// decision — the row is observability, logged at Warn and dropped.

// retryErrorMessageMaxLen caps the stored provider detail (mirrors
// refusalMessageMaxLen; a multi-KB HTML error body must not bloat the
// metrics DB).
const retryErrorMessageMaxLen = 500

// errorTypeEmptyResponse is the error_type bucket for the empty-completion
// re-dispatch lane (a 200-OK blank body is a provider flake retried inside
// the short budget, not a status-classified failure, so it has no verdict
// Reason to ride).
const errorTypeEmptyResponse = "empty_response"

// recordRetryError writes one error_records row for a retry that was just
// scheduled. Nil-store guard: unconfigured metrics (bare clients, tests)
// no-op. AttemptsMade is the count of attempts consumed so far (the failed
// attempt's 1-based index), matching the retry_attempts column's meaning:
// "this many tries spent when the row was written". FinalOutcome is
// "retrying" — the loop scheduled another attempt; terminal outcomes are
// the llm_calls error rows' territory (different table, different intent:
// llm_calls = per-call ledger, error_records = retry-taxonomy samples).
//
// The INSERT runs on a record goroutine registered in the client's usage
// gate (the recordUsageStore/DrainUsageStores drain contract — shutdown
// still waits for it) rather than inline: a synchronous SQLite commit
// costs milliseconds of fsync and the short-retry loops' backoff timing is
// pinned tight (the throttle plan tests allow ~10ms slack across the whole
// loop). ctx is detached from cancellation (context.WithoutCancel) so a
// turn cancel right after the scheduling point never loses the row; the
// gate's own budget bounds the write at shutdown.
func recordRetryError(
	ctx context.Context,
	store *appmetrics.Store,
	track func() func(),
	logger *slog.Logger,
	providerID, modelID, errorType string,
	cause error,
	attemptsMade int,
) {
	if store == nil {
		return
	}
	msg := ""
	if cause != nil {
		msg = cause.Error()
		if len(msg) > retryErrorMessageMaxLen {
			msg = msg[:retryErrorMessageMaxLen]
		}
	}
	limitType := ""
	var rl *RateLimitError
	if errors.As(cause, &rl) && rl != nil {
		limitType = rl.LimitType
	}
	record := appmetrics.ErrorRecord{
		Timestamp:     time.Now().UTC().Format(time.RFC3339),
		Provider:      providerID,
		ModelID:       modelID,
		ErrorType:     errorType,
		ErrorMessage:  msg,
		LimitType:     limitType,
		RetryAttempts: attemptsMade,
		FinalOutcome:  "retrying",
	}
	//nolint:gosec // goroutine outlives request context (gate-bounded drain)
	detached := context.WithoutCancel(ctx)
	done := func() {}
	if track != nil {
		done = track()
	}
	go func() {
		defer done()
		if err := store.RecordError(detached, record); err != nil {
			if logger != nil {
				logger.Warn("error_records write failed (retry continues unchanged)",
					"provider", providerID, "model", modelID,
					"error_type", errorType, "error", err)
			}
		}
	}()
}
