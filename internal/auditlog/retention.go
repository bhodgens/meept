package auditlog

import (
	"context"
	"log/slog"
	"time"
)

// RetentionPolicyFromDays builds the retention policy from config values
// (auditlog.retention_days / auditlog.keep_last). Days <= 0 or keepLast <= 0
// yields a disabled policy: Prune treats it as a no-op (keep forever).
func RetentionPolicyFromDays(days, keepLast int) RetentionPolicy {
	if days <= 0 || keepLast <= 0 {
		return RetentionPolicy{} // disabled sentinel
	}
	return RetentionPolicy{
		MaxAge:   time.Duration(days) * 24 * time.Hour,
		KeepLast: keepLast,
	}
}

// RetentionLoop prunes store with policy immediately and then once every 24h
// until ctx is cancelled — the audit-chain twin of
// llm.SpillRetentionLoop (plans/context-reduction/08-spill-retention.md
// pattern), started as a goroutine from daemon startup so it never delays
// readiness. A disabled policy (zero value) makes every sweep a cheap no-op
// and the loop still runs, so a config reload via restart picks up the new
// value. Nil store returns immediately (no goroutine work). Failures are
// logged at warn, never fatal: retention is best-effort hygiene.
func RetentionLoop(ctx context.Context, store *Store, policy RetentionPolicy, logger *slog.Logger) {
	if store == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "audit-retention")
	sweep := func(kind string) {
		report, err := store.Prune(ctx, policy)
		if err != nil {
			logger.Warn("audit retention: "+kind+" sweep failed", "error", err)
			return
		}
		if report.RowsDeleted > 0 {
			logger.Info("audit retention: pruned",
				"rows_deleted", report.RowsDeleted,
				"checkpoint_seq", report.Checkpoint.Seq,
				"survivors", len(report.Survivors))
		}
	}
	sweep("startup")
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep("periodic")
		}
	}
}
