package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/memory"
)

// verdictAuditor adapts *auditlog.Store to memory.VerdictAuditor (leaf
// T03-L1). The memory package must not import internal/auditlog, so the
// adapter lives here and is injected at daemon startup via
// Manager.SetVerdictAuditor — mirroring the internal/employee injection
// pattern (internal/employee/wiring.go SetChainEmitter).
//
// Every verdict appends one canonical-JSON chain record:
//
//	{action: "memory.claim.verdict", claim_id, verdict, reason_hash}
//
// reason_hash is memory.ReasonHash(reason) (first 16 hex of sha256); raw
// reason text never enters the chain. RecordVerdict is called by the Manager
// BEFORE the status transition returns, so the audit entry is durable-then-
// acknowledged. A record type is set (required by auditlog.Store.Append) and
// the payload passes through SanitizePayload like every other emitter.
type verdictAuditor struct {
	store  *auditlog.Store
	logger *slog.Logger
}

// newVerdictAuditor returns a memory.VerdictAuditor over store, or nil when
// store is nil (auditing disabled — best-effort by contract).
func newVerdictAuditor(store *auditlog.Store, logger *slog.Logger) memory.VerdictAuditor {
	if store == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &verdictAuditor{store: store, logger: logger.With("component", "memory-verdict-audit")}
}

// RecordVerdict implements memory.VerdictAuditor.
func (a *verdictAuditor) RecordVerdict(claimID, verdict, reasonHash string) error {
	if a == nil || a.store == nil {
		return nil
	}
	rec := auditlog.Record{
		Type: memory.VerdictAction,
		Payload: auditlog.SanitizePayload(map[string]any{
			"action":      memory.VerdictAction,
			"claim_id":    claimID,
			"verdict":     verdict,
			"reason_hash": reasonHash,
		}),
	}
	if _, err := a.store.Append(context.Background(), rec); err != nil {
		return fmt.Errorf("append verdict audit record: %w", err)
	}
	return nil
}

// wireVerdictAuditor injects the auditlog-backed verdict auditor into the
// memory manager at daemon startup. The chain store is opened at
// <memory data dir>/audit_chain.db (a file path — the bare data dir handed
// SQLite a directory and every boot failed, silently disabling verdict
// auditing). The store handle is process-lifetime: a fresh one is opened each
// boot and not explicitly closed in stopComponents — acceptable because the
// process exit reclaims it (SQLite flushes on close and the OS releases the
// lock at exit), and there is no in-process restart that reopens it while the
// old one is live. Auditing failure is non-fatal: a nil auditor simply
// disables audit entries (best-effort, never blocks a verdict).
func wireVerdictAuditor(memMgr *memory.Manager, dataDir string, logger *slog.Logger) {
	if memMgr == nil {
		return
	}
	// audit_chain.db lives INSIDE the memory data dir. OpenStore takes a
	// FILE path — passing the bare data dir handed SQLite a directory and
	// every boot failed with "unable to open database file (14)",
	// silently disabling verdict auditing (observed live 2026-10-13).
	store, err := auditlog.OpenStore(filepath.Join(dataDir, "audit_chain.db"), logger)
	if err != nil {
		if logger != nil {
			logger.Warn("memory verdict auditing disabled: audit chain store init failed",
				"component", "memory-verdict-audit", "error", err)
		}
		return
	}
	if auditor := newVerdictAuditor(store, logger); auditor != nil {
		memMgr.SetVerdictAuditor(auditor)
		if logger != nil {
			logger.Info("memory verdict auditing wired", "component", "memory-verdict-audit")
		}
	}
}
