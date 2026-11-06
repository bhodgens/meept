package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// Map key constants for worker events.
const (
	KeyCapabilities = "capabilities"
)

// Pool manages a collection of workers.
type Pool struct {
	workers   map[string]*Worker
	queue     queue.Queue
	processor JobProcessor
	bus       *bus.MessageBus
	logger    *slog.Logger

	// wakeUnregister maps worker ID → the unregister func returned by
	// WakeNotifier.WakeWaiter, so RemoveWorker/Stop can deregister the
	// worker's wake channel (no waiter/channel leak). Guarded by mu.
	wakeUnregister map[string]func()

	mu        sync.RWMutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startOnce sync.Once

	// Configuration
	defaultCaps []string
	idleTimeout time.Duration
}

// PoolConfig holds pool configuration.
type PoolConfig struct {
	Queue       queue.Queue
	Processor   JobProcessor
	MessageBus  *bus.MessageBus
	Logger      *slog.Logger
	DefaultCaps []string
	IdleTimeout time.Duration
}

// NewPool creates a new worker pool.
func NewPool(cfg PoolConfig) (*Pool, error) {
	if cfg.Queue == nil {
		return nil, fmt.Errorf("queue is required")
	}
	if cfg.Processor == nil {
		return nil, fmt.Errorf("processor is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 5 * time.Minute
	}

	return &Pool{
		workers:        make(map[string]*Worker),
		wakeUnregister: make(map[string]func()),
		queue:          cfg.Queue,
		processor:      cfg.Processor,
		bus:            cfg.MessageBus,
		logger:         cfg.Logger,
		defaultCaps:    cfg.DefaultCaps,
		idleTimeout:    cfg.IdleTimeout,
	}, nil
}

// Start initializes the worker pool with the specified number of workers.
func (p *Pool) Start(ctx context.Context, workerCount int) error {
	var startErr error
	p.startOnce.Do(func() {
		ctx, p.cancel = context.WithCancel(ctx)
		p.ctx = ctx

		// Start workers
		for i := range workerCount {
			if _, err := p.AddWorker(p.defaultCaps, ""); err != nil {
				p.logger.Error("Failed to add worker", "index", i, "error", err)
				if startErr == nil {
					startErr = fmt.Errorf("failed to add worker %d: %w", i, err)
				}
			}
		}

		// Start the pool context with all workers
		for _, worker := range p.workers {
			worker.wg = &p.wg
			if err := worker.Start(ctx); err != nil {
				p.logger.Error("Worker failed to start", "id", worker.ID, "error", err)
				if startErr == nil {
					startErr = fmt.Errorf("worker %s failed to start: %w", worker.ID, err)
				}
			}
		}

		// Start monitoring. Tracked in p.wg so Stop() waits for the monitor
		// goroutine to return (prevents goroutine leak on shutdown).
		p.wg.Go(func() {
			p.monitor(ctx)
		})

		p.logger.Info("Worker pool started", "workers", workerCount)
		p.publishEvent("worker.pool.started", map[string]any{
			"worker_count": workerCount,
		})
	})
	if startErr != nil {
		// Partial start: some workers may be running, context is set,
		// and startOnce has fired. The caller can either proceed with
		// the workers that succeeded (call Start again — it will be a
		// no-op returning nil since startOnce already fired) or call
		// Stop to reset the pool and retry cleanly.
		return startErr
	}
	if p.cancel == nil {
		return fmt.Errorf("pool already started")
	}
	return nil
}

// Stop gracefully stops all workers. After Stop returns, Start can be
// called again without requiring a new NewPool — the startOnce guard,
// context, and worker map are all reset.
func (p *Pool) Stop(ctx context.Context) error {
	// Unregister every remaining worker's wake channel up front (Stop's
	// cleanup; no waiter/channel leak into the queue). Done before the
	// cancel==nil early return so workers added without Start() are also
	// cleaned up.
	p.mu.Lock()
	for id, unregister := range p.wakeUnregister {
		unregister()
		delete(p.wakeUnregister, id)
	}
	p.mu.Unlock()

	p.mu.Lock()
	if p.cancel == nil {
		p.mu.Unlock()
		return nil
	}
	p.cancel()
	p.cancel = nil
	p.ctx = nil
	p.mu.Unlock()

	// Wait for all workers with timeout
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		p.logger.Info("Worker pool stopped gracefully")
	case <-ctx.Done():
		p.logger.Warn("Worker pool shutdown timed out")
		return ctx.Err()
	}

	// Reset the pool so Start() can be called again (A-16). Wake
	// channels were already unregistered above.
	p.mu.Lock()
	p.workers = make(map[string]*Worker)
	p.startOnce = sync.Once{}
	p.mu.Unlock()

	p.publishEvent("worker.pool.stopped", nil)
	return nil
}

// AddWorker adds a new worker to the pool.
func (p *Pool) AddWorker(caps []string, agentID string) (*Worker, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// If the queue supports wake notification, register a buffered wake
	// channel for this worker so Enqueue signals it directly (event-driven
	// claim instead of the 1s poll). The unregister func is tracked per
	// worker and invoked in RemoveWorker/Stop.
	var wakeCh chan struct{}
	var unregister func()
	if wn, ok := p.queue.(queue.WakeNotifier); ok {
		wakeCh = make(chan struct{}, 1)
		unregister = wn.WakeWaiter(wakeCh)
	}

	worker, err := NewWorker(Config{
		Capabilities: caps,
		AgentID:      agentID,
		Queue:        p.queue,
		Processor:    p.processor,
		Logger:       p.logger,
		WakeCh:       wakeCh,
	})
	if err != nil {
		if unregister != nil {
			unregister()
		}
		return nil, fmt.Errorf("failed to create worker: %w", err)
	}

	p.workers[worker.ID] = worker
	if unregister != nil {
		p.wakeUnregister[worker.ID] = unregister
	}
	p.logger.Info("Worker added to pool", "id", worker.ID)

	p.publishEvent("worker.started", map[string]any{
		"worker_id":     worker.ID,
		KeyCapabilities: caps,
	})

	return worker, nil
}

// RemoveWorker removes a worker from the pool.
func (p *Pool) RemoveWorker(workerID string) error {
	p.mu.Lock()
	worker, exists := p.workers[workerID]
	if !exists {
		p.mu.Unlock()
		return fmt.Errorf("worker not found: %s", workerID)
	}
	delete(p.workers, workerID)
	// Deregister the worker's wake channel before stopping it so the
	// queue stops signaling a dead worker.
	if unregister, ok := p.wakeUnregister[workerID]; ok {
		unregister()
		delete(p.wakeUnregister, workerID)
	}
	p.mu.Unlock()

	// Stop the worker
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := worker.Stop(ctx); err != nil {
		p.logger.Error("Error stopping worker", "id", workerID, "error", err)
	}

	p.publishEvent("worker.stopped", map[string]any{
		"worker_id": workerID,
	})

	return nil
}

// GetWorkers returns all workers.
func (p *Pool) GetWorkers() []*Worker {
	p.mu.RLock()
	defer p.mu.RUnlock()

	workers := make([]*Worker, 0, len(p.workers))
	for _, w := range p.workers {
		workers = append(workers, w)
	}
	return workers
}

// GetWaitGroup returns the pool's WaitGroup so externally added workers
// can be tracked for graceful shutdown.
func (p *Pool) GetWaitGroup() *sync.WaitGroup {
	return &p.wg
}

// GetContext returns the pool's long-lived context, or nil if the pool
// has not been started yet.
func (p *Pool) GetContext() context.Context {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.ctx
}

// GetStats returns pool statistics.
func (p *Pool) GetStats() PoolStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := PoolStats{
		TotalWorkers: len(p.workers),
		WorkerStats:  make([]WorkerStats, 0, len(p.workers)),
	}

	for _, w := range p.workers {
		ws := w.GetStats()
		stats.WorkerStats = append(stats.WorkerStats, ws)

		switch ws.State {
		case StateIdle:
			stats.IdleWorkers++
		case StateProcessing:
			stats.BusyWorkers++
		case StateError:
			stats.ErrorWorkers++
		}
	}

	return stats
}

// Scale adjusts the number of workers in the pool.
// The count is snapshotted under the lock, then AddWorker/RemoveWorker
// (which acquire the lock internally) perform the actual modifications.
// This follows the "collect under lock, release, then operate" pattern
// from CLAUDE.md, since holding the lock across AddWorker/RemoveWorker
// would deadlock.
func (p *Pool) Scale(_ context.Context, targetCount int) error {
	p.mu.RLock()
	currentCount := len(p.workers)
	poolCtx := p.ctx
	p.mu.RUnlock()

	if poolCtx == nil {
		return fmt.Errorf("pool not started")
	}

	if targetCount == currentCount {
		return nil
	}

	if targetCount > currentCount {
		// Add workers
		for range targetCount - currentCount {
			worker, err := p.AddWorker(p.defaultCaps, "")
			if err != nil {
				return fmt.Errorf("failed to add worker: %w", err)
			}

			worker.wg = &p.wg
			if err := worker.Start(poolCtx); err != nil {
				p.logger.Error("Worker failed to start", "id", worker.ID, "error", err)
			}
		}
	} else {
		// Remove workers (preferring idle ones)
		toRemove := currentCount - targetCount
		removed := 0

		p.mu.RLock()
		var idleWorkers []string
		for id, w := range p.workers {
			if w.GetState() == StateIdle {
				idleWorkers = append(idleWorkers, id)
			}
		}
		p.mu.RUnlock()

		// Remove idle workers first
		for _, id := range idleWorkers {
			if removed >= toRemove {
				break
			}
			if err := p.RemoveWorker(id); err == nil {
				removed++
			}
		}

		// If we still need to remove more, remove any worker.
		// CLI-5 FIX: The previous code rescanned p.workers under a fresh
		// RLock, which could include workers already removed by the idle pass
		// (if RemoveWorker failed mid-cycle) or workers the loop skipped due
		// to a break. We now collect a single canonical set and filter out
		// any already-attempted removals.
		if removed < toRemove {
			p.mu.Lock()
			var anyWorkers []string
			for id := range p.workers {
				anyWorkers = append(anyWorkers, id)
			}
			p.mu.Unlock()

			// Build a set of IDs already attempted in the idle pass
			attempted := make(map[string]struct{}, len(idleWorkers))
			for _, id := range idleWorkers {
				attempted[id] = struct{}{}
			}

			for _, id := range anyWorkers {
				if removed >= toRemove {
					break
				}
				// Skip workers already attempted in the idle pass
				if _, ok := attempted[id]; ok {
					continue
				}
				if err := p.RemoveWorker(id); err == nil {
					removed++
				}
			}
		}
	}

	p.logger.Info("Pool scaled", "from", currentCount, "to", targetCount)
	return nil
}

func (p *Pool) monitor(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stats := p.GetStats()
			p.publishEvent("worker.status", map[string]any{
				"total":  stats.TotalWorkers,
				"idle":   stats.IdleWorkers,
				"busy":   stats.BusyWorkers,
				"errors": stats.ErrorWorkers,
			})
		}
	}
}

func (p *Pool) publishEvent(topic string, data map[string]any) {
	if p.bus == nil {
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "worker-pool", data)
	if err != nil {
		p.logger.Error("Failed to create bus message", "error", err)
		return
	}

	p.bus.PublishExternalOnly(topic, msg)
}

// PoolStats holds pool statistics.
type PoolStats struct {
	TotalWorkers int
	IdleWorkers  int
	BusyWorkers  int
	ErrorWorkers int
	WorkerStats  []WorkerStats
}

// Handler handles worker-related requests on the message bus.
type Handler struct {
	pool   *Pool
	bus    *bus.MessageBus
	logger *slog.Logger
	cancel context.CancelFunc
}

// NewHandler creates a new worker handler.
func NewHandler(pool *Pool, msgBus *bus.MessageBus, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		pool:   pool,
		bus:    msgBus,
		logger: logger,
	}
}

// Start begins listening for worker requests.
func (h *Handler) Start(ctx context.Context) error {
	ctx, h.cancel = context.WithCancel(ctx)

	topics := []string{
		"worker.add",
		"worker.remove",
		"worker.list",
		"worker.stats",
		"worker.scale",
	}

	for _, topic := range topics {
		sub := h.bus.Subscribe("worker-handler-"+topic, topic)
		go h.handleTopic(ctx, sub, topic)
	}

	h.logger.Info("Worker handler started")
	return nil
}

// Stop stops the handler.
func (h *Handler) Stop(ctx context.Context) error {
	if h.cancel != nil {
		h.cancel()
	}
	return nil
}

func (h *Handler) handleTopic(ctx context.Context, sub *bus.Subscriber, topic string) {
	for {
		select {
		case <-ctx.Done():
			h.bus.Unsubscribe(sub)
			return
		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			h.handleMessage(ctx, topic, msg)
		}
	}
}

func (h *Handler) handleMessage(ctx context.Context, topic string, msg *models.BusMessage) {
	var response any
	var err error

	switch topic {
	case "worker.add":
		response, err = h.handleAdd(ctx, msg)
	case "worker.remove":
		response, err = h.handleRemove(ctx, msg)
	case "worker.list":
		response, err = h.handleList(ctx, msg)
	case "worker.stats":
		response, err = h.handleStats(ctx, msg)
	case "worker.scale":
		response, err = h.handleScale(ctx, msg)
	default:
		err = fmt.Errorf("unknown topic: %s", topic)
	}

	h.sendResponse(msg.ID, "worker.result", response, err)
}

func (h *Handler) handleAdd(_ context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		Capabilities []string `json:"capabilities,omitempty"`
		AgentID      string   `json:"agent_id,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	worker, err := h.pool.AddWorker(params.Capabilities, params.AgentID)
	if err != nil {
		return nil, err
	}

	// Start the worker so it can begin claiming jobs.
	worker.wg = h.pool.GetWaitGroup()
	poolCtx := h.pool.GetContext()
	if poolCtx != nil {
		if err := worker.Start(poolCtx); err != nil {
			return nil, fmt.Errorf("worker added but failed to start: %w", err)
		}
	}

	return map[string]any{
		"worker_id":     worker.ID,
		KeyCapabilities: worker.Capabilities,
		"state":         string(worker.GetState()),
	}, nil
}

func (h *Handler) handleRemove(_ context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		WorkerID string `json:"worker_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.pool.RemoveWorker(params.WorkerID); err != nil {
		return nil, err
	}

	return map[string]string{"status": "removed"}, nil
}

func (h *Handler) handleList(_ context.Context, _ *models.BusMessage) (any, error) { //nolint:unparam // interface contract
	workers := h.pool.GetWorkers()

	workerList := make([]map[string]any, 0, len(workers))
	for _, w := range workers {
		ws := w.GetStats()
		workerList = append(workerList, map[string]any{
			"id":             ws.ID,
			"agent_id":       ws.AgentID,
			"state":          string(ws.State),
			KeyCapabilities:  ws.Capabilities,
			"start_time":     ws.StartTime.Format(time.RFC3339),
			"last_active":    ws.LastActive.Format(time.RFC3339),
			"jobs_complete":  ws.JobsComplete,
			"jobs_failed":    ws.JobsFailed,
			"current_job_id": ws.CurrentJobID,
		})
	}

	stats := h.pool.GetStats()
	return map[string]any{
		"workers": workerList,
		"stats": map[string]any{
			"total_workers": stats.TotalWorkers,
			"idle_workers":  stats.IdleWorkers,
			"busy_workers":  stats.BusyWorkers,
			"error_workers": stats.ErrorWorkers,
		},
	}, nil
}

func (h *Handler) handleStats(_ context.Context, _ *models.BusMessage) (any, error) { //nolint:unparam // interface contract
	stats := h.pool.GetStats()

	workerStats := make([]map[string]any, 0, len(stats.WorkerStats))
	for _, ws := range stats.WorkerStats {
		workerStats = append(workerStats, map[string]any{
			"id":             ws.ID,
			"agent_id":       ws.AgentID,
			"state":          string(ws.State),
			KeyCapabilities:  ws.Capabilities,
			"start_time":     ws.StartTime.Format(time.RFC3339),
			"last_active":    ws.LastActive.Format(time.RFC3339),
			"jobs_complete":  ws.JobsComplete,
			"jobs_failed":    ws.JobsFailed,
			"current_job_id": ws.CurrentJobID,
		})
	}

	return map[string]any{
		"total_workers": stats.TotalWorkers,
		"idle_workers":  stats.IdleWorkers,
		"busy_workers":  stats.BusyWorkers,
		"error_workers": stats.ErrorWorkers,
		"worker_stats":  workerStats,
	}, nil
}

func (h *Handler) handleScale(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		TargetCount int `json:"target_count"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if params.TargetCount < 0 {
		return nil, fmt.Errorf("target_count must be non-negative")
	}

	if err := h.pool.Scale(ctx, params.TargetCount); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":       "scaled",
		"target_count": params.TargetCount,
	}, nil
}

func (h *Handler) sendResponse(replyTo, topic string, response any, err error) {
	var payload []byte

	if err != nil {
		payload, _ = json.Marshal(map[string]string{"error": err.Error()})
	} else {
		payload, _ = json.Marshal(response)
	}

	respMsg := &models.BusMessage{
		ID:        id.Generate("worker-resp-"),
		Type:      models.MessageTypeResponse,
		Topic:     topic,
		Source:    "worker-handler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   replyTo,
	}

	h.bus.Publish(topic, respMsg)
}
