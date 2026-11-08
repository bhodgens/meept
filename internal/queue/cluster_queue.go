package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// ClusterQueue wraps the standard queue with cluster-aware claim/timeout/reclaim logic.
// It coordinates with the gossip engine to replicate task events across nodes and
// handles node failure by reclaiming tasks from unreachable workers.
type ClusterQueue struct {
	Queue
	store       *Store
	localNodeID string
	logger      *slog.Logger
	cfg         ClusterQueueConfig
	bus         *bus.MessageBus

	mu        sync.RWMutex
	claimed   map[string]*ClaimRecord
	stopCh    chan struct{}
	closeOnce sync.Once
	// sweepStarted guards StartReclaimSweeper against double-start.
	// Guarded by mu. NOT reset by Close: one sweeper per queue lifetime.
	sweepStarted bool
}

// attemptCompleter is the optional queue surface for attempt-scoped completion
// (audit H4). A wrapped Queue that supports claim tokens exposes it; one that
// does not falls back to the token-less Complete (the pre-H4 contract). Kept
// separate from Queue for the same reason WakeNotifier is: implementations
// without token support must stay drop-in.
type attemptCompleter interface {
	CompleteAttempt(ctx context.Context, jobID string, result any, claimToken string) error
}

// AttemptCompleter is the EXPORTED form of attemptCompleter, for callers in
// other packages (internal/worker) that must present a claim token when
// completing. Declaring the contract in one place keeps the worker's optional
// probe and ClusterQueue's forwarder from drifting into two different
// signatures — a mismatch would silently degrade the worker to the token-less
// path and lose idempotent-retry handling without any error.
type AttemptCompleter interface {
	// CompleteAttempt completes jobID on behalf of the execution attempt
	// identified by claimToken. A retry presenting the same token for an
	// already-completed job succeeds WITHOUT republishing; a superseded
	// token returns ErrJobNotClaimable.
	CompleteAttempt(ctx context.Context, jobID string, result any, claimToken string) error
}

// AttemptFailer is the failure-path twin of AttemptCompleter (bughunt H1).
//
// Declared here, beside AttemptCompleter, for the same reason: the worker's
// optional probe and ClusterQueue's forwarder must not drift into two
// signatures — a mismatch would silently drop the claim token and leave
// Store.Fail's unguarded write in place with no error anywhere.
type AttemptFailer interface {
	// FailAttempt fails jobID on behalf of the execution attempt identified by
	// claimToken. A retry presenting the same token for an already-failed job
	// succeeds WITHOUT republishing; a superseded token returns
	// ErrJobNotClaimable and leaves the live attempt's state untouched.
	FailAttempt(ctx context.Context, jobID string, err error, claimToken string) error
}

// attemptFailer is the local alias ClusterQueue forwards through.
type attemptFailer interface {
	FailAttempt(ctx context.Context, jobID string, err error, claimToken string) error
}

// attemptFreshChecker is the local alias ClusterQueue forwards the
// attempt-freshness predicate through. The CONSUMER (internal/agent) declares
// its own structurally identical interface — Go's structural typing makes the
// two satisfy each other without an import — so declaring the shape here keeps
// this forwarder from drifting into a signature the agent's assertion misses
// (which is what made the guard dead in production, bughunt H2).
type attemptFreshChecker interface {
	CompletionIsFresh(ctx context.Context, jobID, claimToken string) (fresh, ok bool)
}

// wakeNotifier is the local alias for the WakeNotifier contract ClusterQueue
// forwards to its wrapped Queue.
type wakeNotifier interface {
	WakeWaiter(ch chan<- struct{}) (unregister func())
}

// claimableSignaler is the package-internal seam for "this transition left a
// job claimable, so wake the waiters" (audit M2). ClusterQueue's reclaim is a
// fifth such transition and lives outside PersistentQueue, so it reaches the
// same fan-out through this interface rather than by duplicating it. Unexported
// on purpose: it is an internal contract between the two queue
// implementations, not a surface external Queue implementations must satisfy.
type claimableSignaler interface {
	signalClaimable()
}

// ClusterQueueConfig holds configuration for the distributed queue.
type ClusterQueueConfig struct {
	DefaultClaimTimeout     time.Duration
	NodeReachabilityTimeout time.Duration
	FullPayloadReplication  bool
}

// ClaimRecord tracks metadata for a locally claimed job.
type ClaimRecord struct {
	TaskID       string
	ClaimedBy    string
	ClaimedAt    time.Time
	TimeoutAt    time.Time
	IsReplica    bool
	ManagingNode string
	// ClaimToken is the attempt token the claim minted (audit H4). Recorded
	// so a terminal transition can present the attempt it is settling, and so
	// a reclaim knows which attempt it is retiring.
	ClaimToken string
}

// DefaultClusterQueueConfig returns a config with sensible defaults.
func DefaultClusterQueueConfig() ClusterQueueConfig {
	return ClusterQueueConfig{
		DefaultClaimTimeout:     5 * time.Minute,
		NodeReachabilityTimeout: 2 * time.Minute,
		FullPayloadReplication:  false,
	}
}

// NewClusterQueue creates a new cluster-aware queue.
func NewClusterQueue(q Queue, store *Store, localNodeID string, logger *slog.Logger, cfg ...ClusterQueueConfig) *ClusterQueue {
	config := DefaultClusterQueueConfig()
	if len(cfg) > 0 {
		config = cfg[0]
	}

	return &ClusterQueue{
		Queue:       q,
		store:       store,
		localNodeID: localNodeID,
		logger:      logger,
		cfg:         config,
		claimed:     make(map[string]*ClaimRecord),
		stopCh:      make(chan struct{}),
	}
}

// WithMessageBus attaches a message bus to the cluster queue
// for publishing cluster-wide reclaim events.
func (cq *ClusterQueue) WithMessageBus(b *bus.MessageBus) {
	cq.bus = b
}

// Claim wraps the underlying queue's Claim with cluster-aware logic.
func (cq *ClusterQueue) Claim(ctx context.Context, workerID string, caps []string, agentID string) (*Job, error) {
	// Clustered claim path: stamp claimed_by_node + timeout_at on the row so
	// OTHER nodes' sweepers can see and reclaim this claim if this node dies
	// (store_cluster_claim.go). Falls back to the embedded Queue claim when
	// no cluster store is wired (single-node degraded mode).
	var job *Job
	var err error
	if cq.store != nil {
		job, err = cq.store.ClaimNextClustered(workerID, cq.localNodeID, caps, agentID, cq.cfg.DefaultClaimTimeout)
		if err == nil {
			cq.mu.Lock()
			cq.claimed[job.ID] = &ClaimRecord{
				TaskID:       job.ID,
				ClaimedBy:    workerID,
				ClaimedAt:    time.Now().UTC(),
				TimeoutAt:    time.Now().UTC().Add(cq.cfg.DefaultClaimTimeout),
				IsReplica:    false,
				ManagingNode: cq.localNodeID,
				ClaimToken:   job.ClaimToken,
			}
			cq.mu.Unlock()
			return job, nil
		}
		if !errors.Is(err, ErrNoJobAvailable) {
			cq.logger.Warn("cluster_queue: clustered claim failed, falling back",
				"error", err)
		}
		// ErrNoJobAvailable falls through: nothing to claim either way.
		return nil, err
	}
	job, err = cq.Queue.Claim(ctx, workerID, caps, agentID)
	if err != nil {
		return nil, err
	}

	// Record the claim locally
	cq.mu.Lock()
	cq.claimed[job.ID] = &ClaimRecord{
		TaskID:       job.ID,
		ClaimedBy:    cq.localNodeID,
		ClaimedAt:    time.Now().UTC(),
		TimeoutAt:    time.Now().UTC().Add(cq.cfg.DefaultClaimTimeout),
		IsReplica:    false,
		ManagingNode: cq.localNodeID,
		ClaimToken:   job.ClaimToken,
	}
	cq.mu.Unlock()

	return job, nil
}

// Complete marks a job as completed and synchronizes the event to the cluster.
//
// The local claim record is REMOVED here (audit L10). It used to be kept, so
// Stats().LocalClaims — served straight to RPC clients as cluster.claims —
// over-counted every completed job until the next reclaim sweep happened to
// touch it. The record is terminal bookkeeping, not live-claim state: keeping a
// completed job in the claim set is what made Heartbeat able to extend the
// timeout of a job that no longer exists in flight.
func (cq *ClusterQueue) Complete(ctx context.Context, jobID string, result any) error {
	// Take AND delete the claim record: the job is terminal, so it must not
	// remain in the live-claim set.
	cq.mu.Lock()
	record, ok := cq.claimed[jobID]
	delete(cq.claimed, jobID)
	cq.mu.Unlock()

	if ok {
		// Write to cluster events store
		if cq.store != nil {
			if err := cq.store.RecordClaimEvent(ctx, jobID, record.ClaimedBy, "complete"); err != nil {
				cq.logger.Warn("cluster_queue: failed to record claim event", "job_id", jobID, "error", err)
			}
		}
	}

	// Present this attempt's token so the wrapped queue can tell an idempotent
	// retry (same attempt) from a superseded one (audit H4).
	if ok && record.ClaimToken != "" {
		if ac, isAttempt := cq.Queue.(attemptCompleter); isAttempt {
			return ac.CompleteAttempt(ctx, jobID, result, record.ClaimToken)
		}
	}
	return cq.Queue.Complete(ctx, jobID, result)
}

// CompleteAttempt completes the job on behalf of an attempt token held by the
// CALLER (the worker), rather than by the claim record this node kept (audit
// H4). A worker that claimed through the ClusterQueue holds the token; the
// token is the authority, the record is bookkeeping. Falls through to Complete
// when no token is supplied.
func (cq *ClusterQueue) CompleteAttempt(ctx context.Context, jobID string, result any, claimToken string) error {
	if claimToken == "" {
		return cq.Complete(ctx, jobID, result)
	}

	// Same terminal bookkeeping as Complete (L10): the local record goes away
	// with the completion, whether the completion came through here or through
	// the wrapped queue directly.
	cq.mu.Lock()
	record, ok := cq.claimed[jobID]
	delete(cq.claimed, jobID)
	cq.mu.Unlock()

	if ok && cq.store != nil {
		if err := cq.store.RecordClaimEvent(ctx, jobID, record.ClaimedBy, "complete"); err != nil {
			cq.logger.Warn("cluster_queue: failed to record claim event", "job_id", jobID, "error", err)
		}
	}

	if ac, isAttempt := cq.Queue.(attemptCompleter); isAttempt {
		return ac.CompleteAttempt(ctx, jobID, result, claimToken)
	}
	return cq.Queue.Complete(ctx, jobID, result)
}

// Fail marks a job as failed and synchronizes the event to the cluster.
func (cq *ClusterQueue) Fail(ctx context.Context, jobID string, err error) error {
	cq.mu.Lock()
	record, ok := cq.claimed[jobID]
	delete(cq.claimed, jobID)
	cq.mu.Unlock()

	if ok && cq.store != nil {
		if err2 := cq.store.RecordClaimEvent(ctx, jobID, record.ClaimedBy, "fail"); err2 != nil {
			cq.logger.Warn("cluster_queue: failed to record claim event", "job_id", jobID, "error", err2)
		}
	}

	return cq.Queue.Fail(ctx, jobID, err)
}

// reclaimJobUnlocked reclaims a claimed job back to pending state.
// The caller must NOT hold cq.mu — all I/O (store writes, bus publishes) is
// performed outside the lock to avoid serializing concurrent reclaimers.
func (cq *ClusterQueue) reclaimJobUnlocked(ctx context.Context, jobID, reason string) error {
	// 1. Record TASK_RECLAIM event in cluster_events table
	if cq.store != nil {
		if err := cq.store.RecordClaimEvent(ctx, jobID, cq.localNodeID, "reclaim"); err != nil {
			cq.logger.Warn("cluster_queue: failed to record reclaim event",
				"job_id", jobID, "reason", reason, "error", err)
		}
	}

	// 2. Reset job state to PENDING in the store. This retires the attempt's
	// claim_token (audit H5), so a worker still executing that attempt can no
	// longer complete the job once the job is re-executed under a new one.
	if cq.store != nil {
		if err := cq.store.ResetToPending(ctx, jobID); err != nil {
			cq.logger.Warn("cluster_queue: failed to reset job to pending",
				"job_id", jobID, "reason", reason, "error", err)
			// Non-fatal: other nodes still learned about the reclaim via the event.
		}
	} else {
		cq.logger.Warn("cluster_queue: store is nil, skipping ResetToPending",
			"job_id", jobID, "reason", reason)
	}

	// 3. Remove local claim record
	cq.mu.Lock()
	delete(cq.claimed, jobID)
	cq.mu.Unlock()

	// 3b. The job is claimable again — wake local waiters so this node's
	// workers claim it immediately instead of waiting out their idle poll
	// timer (audit M2; the bus event below is the cluster-wide signal).
	if notifier, isNotifier := cq.Queue.(claimableSignaler); isNotifier {
		notifier.signalClaimable()
	}

	// 4. Publish bus event so subscribers across the cluster are notified
	if cq.bus != nil {
		msg, err := models.NewBusMessage(models.MessageTypeEvent, "cluster_queue", map[string]any{
			"job_id":  jobID,
			"reason":  reason,
			"node_id": cq.localNodeID,
		})
		if err == nil {
			cq.bus.Publish("event.cluster.task_reclaim", msg)
		}
	}

	cq.logger.Info("cluster_queue: job reclaimed",
		"job_id", jobID,
		"reason", reason,
		"reclaimed_by", cq.localNodeID,
	)

	return nil
}

// WakeWaiter forwards wake-waiter registration to the wrapped Queue when it
// supports wake notification (audit M2).
//
// ClusterQueue embeds Queue, and WakeNotifier is deliberately NOT part of the
// Queue interface — so without this forwarder the worker's pool-side type
// assertion (internal/worker/pool.go) silently FAILS in cluster mode and the
// whole pool degrades to poll-only wake-up with no error anywhere. Declaring
// the method here is what keeps cluster mode on the same event-driven path as
// single-node mode.
//
// A wrapped Queue that does not support wake notification gets a no-op
// unregister: workers then poll, which is the pre-existing behaviour for such
// implementations, not a regression.
func (cq *ClusterQueue) WakeWaiter(ch chan<- struct{}) (unregister func()) {
	if wn, ok := cq.Queue.(wakeNotifier); ok {
		return wn.WakeWaiter(ch)
	}
	cq.logger.Debug("cluster_queue: wrapped queue does not support wake notification; worker will poll")
	return func() {}
}

// CompletionIsFresh forwards the attempt-freshness predicate to the wrapped
// Queue when it supports it (bughunt H2).
//
// ClusterQueue embeds Queue, so a capability declared only on the concrete
// *PersistentQueue is invisible through the embedded interface — without this
// forwarder the agent's stale-completion guard degrades to its state-only
// fallback in cluster mode while working in single-node mode. Same shape and
// same reason as the WakeWaiter forwarder above: a missing forwarder makes the
// consumer's type assertion fail silently, with no error anywhere.
func (cq *ClusterQueue) CompletionIsFresh(ctx context.Context, jobID, claimToken string) (fresh, ok bool) {
	if c, isAttemptAware := cq.Queue.(attemptFreshChecker); isAttemptAware {
		return c.CompletionIsFresh(ctx, jobID, claimToken)
	}
	// The wrapped queue cannot answer the attempt question. ok=false makes the
	// guard fail OPEN, preserving its documented pre-existing behaviour.
	return false, false
}

// FailAttempt forwards the attempt-aware failure to the wrapped Queue when it
// supports it (bughunt H1). A cluster worker holds the claim token for its
// in-flight attempt; without this the token is dropped and a superseded
// attempt's late failure can move the LIVE attempt's job to failed.
func (cq *ClusterQueue) FailAttempt(ctx context.Context, jobID string, err error, claimToken string) error {
	if fa, isAttemptAware := cq.Queue.(attemptFailer); isAttemptAware {
		return fa.FailAttempt(ctx, jobID, err, claimToken)
	}
	return cq.Queue.Fail(ctx, jobID, err)
}

// ReclaimJob reclaims a claimed job back to pending state due to node failure
// or claim timeout. It records the reclaim event, resets the job state in the
// store, removes the local claim record, and publishes a bus event so other
// nodes are aware the job needs to be re-handled.
func (cq *ClusterQueue) ReclaimJob(ctx context.Context, jobID, reason string) error {
	return cq.reclaimJobUnlocked(ctx, jobID, reason)
}

// CheckNodeReachability checks if a node is reachable by querying the
// cluster_members table for a recent heartbeat. Returns true if the node
// has heartbeat within the configured reachability timeout.
func (cq *ClusterQueue) CheckNodeReachability(ctx context.Context, nodeID string) bool {
	if cq.store == nil {
		return false
	}

	var lastHeartbeat int64
	row := cq.store.db.QueryRowContext(ctx,
		`SELECT last_heartbeat FROM cluster_members WHERE node_id = ?`,
		nodeID,
	)
	if err := row.Scan(&lastHeartbeat); err != nil {
		// Node not found in cluster_members — treat as unreachable.
		return false
	}

	threshold := time.Now().UnixNano() - int64(cq.cfg.NodeReachabilityTimeout)
	return lastHeartbeat > threshold
}

// Heartbeat extends the claim timeout for a locally claimed job. This
// should be called periodically by workers processing long-running jobs
// to prevent the reclaim mechanism from reclaiming in-flight work.
func (cq *ClusterQueue) Heartbeat(jobID string) {
	cq.mu.Lock()
	record, ok := cq.claimed[jobID]
	if ok {
		record.TimeoutAt = time.Now().UTC().Add(cq.cfg.DefaultClaimTimeout)
	}
	cq.mu.Unlock()
	// Extend the shared-row deadline so remote sweepers see this claim as
	// alive. Done outside the mutex: the store write is I/O.
	if ok && cq.store != nil {
		if _, err := cq.store.HeartbeatClaim(context.Background(), cq.localNodeID, jobID, cq.cfg.DefaultClaimTimeout); err != nil {
			cq.logger.Warn("cluster_queue: heartbeat row extension failed",
				"job_id", jobID, "error", err)
		}
	}
}

// IsClaimed checks if a job is currently claimed by any node.
func (cq *ClusterQueue) IsClaimed(ctx context.Context, jobID string) (string, bool) {
	cq.mu.RLock()
	defer cq.mu.RUnlock()
	if record, ok := cq.claimed[jobID]; ok {
		return record.ClaimedBy, true
	}
	return "", false
}

// ReclaimIfStale checks all locally tracked claims and reclaims any whose
// timeout has expired. It collects stale job IDs under a brief RLock, releases
// the lock, then reclaims each job individually. Each reclaim re-checks
// staleness under a write lock (CAS-style) to prevent double-reclaim when
// multiple nodes sweep concurrently.
func (cq *ClusterQueue) ReclaimIfStale(ctx context.Context) []*Job {
	now := time.Now()

	// Snapshot stale job IDs under RLock
	cq.mu.RLock()
	var staleIDs []string
	for jobID, record := range cq.claimed {
		if now.After(record.TimeoutAt) {
			staleIDs = append(staleIDs, jobID)
		}
	}
	cq.mu.RUnlock()

	// Reclaim each job individually with CAS-style re-check
	var reclaiming []*Job
	for _, jobID := range staleIDs {
		// Re-verify staleness under write lock to avoid double-reclaim
		// (another node or the original claimer may have completed/reclaimed
		// this job between our snapshot and now).
		cq.mu.Lock()
		record, ok := cq.claimed[jobID]
		if !ok || now.Before(record.TimeoutAt) {
			// Already reclaimed/completed, or no longer stale.
			cq.mu.Unlock()
			continue
		}
		// Remove the claim record now while holding the lock; the I/O
		// below (store, bus) proceeds without the lock.
		delete(cq.claimed, jobID)
		cq.mu.Unlock()

		reclaiming = append(reclaiming, &Job{ID: jobID})
		if err := cq.reclaimJobUnlocked(ctx, jobID, "claim_stale"); err != nil {
			cq.logger.Warn("cluster_queue: reclaim_if_stale: reclaim failed",
				"job_id", jobID, "error", err)
		}
	}

	return reclaiming
}

// ClusterStats returns cluster-queue statistics (local claim count + node
// ID). Named to avoid shadowing the embedded Queue.Stats: shadowing it with
// a different return type made ClusterQueue fail the queue.Queue assertion
// silently, which blocked the worker pool from ever adopting claim
// semantics (the documented reason _ Queue was "deliberately not asserted").
func (cq *ClusterQueue) ClusterStats(ctx context.Context) (*ClusterQueueStats, error) {
	cq.mu.RLock()
	defer cq.mu.RUnlock()

	return &ClusterQueueStats{
		LocalClaims: len(cq.claimed),
		LocalNode:   cq.localNodeID,
	}, nil
}

// Interface assertions for the optional surfaces ClusterQueue forwards. The
// WakeNotifier one matters: the worker's pool-side assertion on a cluster queue
// had no compile-time counterpart here, so dropping the forwarder would
// silently degrade cluster mode to poll-only wake-up with nothing failing
// (audit M2).
//
// Stats satisfies the embedded queue.Queue contract by forwarding to the
// wrapped queue (QueueStats shape). The cluster-specific counters live on
// ClusterStats above.
func (cq *ClusterQueue) Stats(ctx context.Context) (*QueueStats, error) {
	return cq.Queue.Stats(ctx)
}

// ClusterQueue is a drop-in queue.Queue as of the claim-path wiring: the
// shadowing Stats signature that broke the assertion was renamed
// ClusterStats, and Stats forwards to the wrapped queue. The worker pool
// consumes ClusterQueue claims through this interface.
var (
	_ Queue            = (*ClusterQueue)(nil)
	_ WakeNotifier     = (*ClusterQueue)(nil)
	_ attemptCompleter = (*ClusterQueue)(nil)
	_ AttemptCompleter = (*ClusterQueue)(nil)
)

// StartReclaimSweeper launches the stale-claim reclamation loop: every tick
// it reclaims locally-tracked claims whose timeout expired (worker crash
// between Claim and Complete/Fail). Interval = DefaultClaimTimeout (the
// heartbeat cadence of live workers), clamped to [1s, 60s]. Idempotent: a
// second call while one is running is a no-op. Stopped by Close.
func (cq *ClusterQueue) StartReclaimSweeper() {
	cq.mu.Lock()
	if cq.stopCh == nil {
		cq.mu.Unlock()
		return
	}
	select {
	case <-cq.stopCh:
		cq.mu.Unlock()
		return
	default:
	}
	if cq.sweepStarted {
		cq.mu.Unlock()
		return
	}
	cq.sweepStarted = true
	cq.mu.Unlock()

	interval := cq.cfg.DefaultClaimTimeout
	if interval <= 0 {
		interval = time.Second
	}
	if interval > time.Minute {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-cq.stopCh:
				return
			case <-ticker.C:
				reclaimed := cq.ReclaimIfStale(context.Background())
				if len(reclaimed) > 0 {
					cq.logger.Info("cluster_queue: reclaimed stale claims",
						"count", len(reclaimed))
				}
				// Cross-node pass: claims held by OTHER nodes whose
				// timeout_at expired (node crashed / partitioned - it can
				// no longer heartbeat its own rows).
				if cq.store != nil {
					remote, err := cq.store.ReclaimRemoteStale(context.Background(), cq.localNodeID)
					if err != nil {
						cq.logger.Warn("cluster_queue: remote stale scan failed", "error", err)
						continue
					}
					for _, jobID := range remote {
						if err := cq.store.RecordClaimEvent(context.Background(), jobID, cq.localNodeID, "reclaim"); err != nil {
							cq.logger.Warn("cluster_queue: reclaim event failed", "job_id", jobID, "error", err)
						}
						cq.logger.Info("cluster_queue: reclaimed remote stale claim",
							"job_id", jobID)
					}
					if len(remote) > 0 && cq.bus != nil {
						if msg, err := models.NewBusMessage(models.MessageTypeEvent, "cluster_queue", map[string]any{
							"job_ids": remote,
							"node_id": cq.localNodeID,
						}); err == nil {
							cq.bus.Publish("event.cluster.task_reclaim_remote", msg)
						}
					}
				}
			}
		}
	}()
}

// Close releases resources held by the cluster queue. It is safe to call
// multiple times; only the first call closes the stop channel.
func (cq *ClusterQueue) Close() error {
	cq.closeOnce.Do(func() {
		close(cq.stopCh)
	})
	return nil
}

// ClusterQueueStats holds statistics about the distributed queue.
type ClusterQueueStats struct {
	LocalClaims int    `json:"local_claims"`
	LocalNode   string `json:"local_node"`
}

// RecordClaimEvent stores a claim lifecycle event in the cluster events table.
func (s *Store) RecordClaimEvent(ctx context.Context, jobID, nodeID, action string) error {
	// Validate action against a strict allowlist to prevent log/event spoofing
	// and SQL/JSON value injection through the "TASK_"+action concatenation.
	// Values must match the strings passed by callers (Complete, Fail,
	// reclaimJobUnlocked).
	switch action {
	case "complete", "fail", "reclaim":
	default:
		return fmt.Errorf("invalid claim event action: %q", action)
	}

	// Build the JSON payload via json.Marshal so jobID cannot break out of the
	// JSON string (prevents JSON/SQL injection in the stored payload).
	payload := struct {
		JobID  string `json:"job_id"`
		Action string `json:"action"`
	}{JobID: jobID, Action: action}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal claim event payload: %w", err)
	}

	query := `
		INSERT INTO cluster_events (event_id, node_id, event_type, timestamp, vector_clock, payload, signature, received_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`
	eventID := id.Generate("claim-")
	sig := []byte(action) // placeholder: real signatures via ed25519

	_, err = s.db.ExecContext(ctx, query,
		eventID, nodeID, "TASK_"+action,
		time.Now().UnixNano(),
		`{}`,
		body, sig, time.Now().UnixNano(),
	)
	return err
}
