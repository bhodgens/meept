package providers

// Haru engine instance pool (plan 20261129-haru-voice-leg, leaf 03;
// contract CH4 in master.md): speech.cpp serves ONE conversation per
// process (a second dial gets HTTP 409 conversation_in_progress), so
// the pool turns engine instances into a managed lease resource:
// Acquire returns a READY loopback address, release marks it idle,
// instances past the MaxSeconds uptime cap are recycled, and dead
// instances respawn lazily on the next Acquire.
//
// Daemon runtime lifecycle rules (internal/daemon/AGENTS.md) are
// honored by delegation, not reimplementation: the real spawn path
// (haru_engine_proc.go) probes the port BEFORE exec (spawn guard),
// wraps the process in llm.RuntimeProcess — which writes a pid file
// carrying this instance's ownership token, refuses to signal any pid
// it does not own (llm.ErrRuntimeNotOwned), and spawns under the
// supervisor when one is available. The pool only ever stops procs its
// own spawnFn returned; no foreign-kill path exists.
//
// Concurrency rules (repo C4): no network I/O under the pool mutex —
// spawns, readiness probes and stops all run outside the lock, with
// slot reservation done under the lock so two concurrent Acquires can
// never share an address (the one-conversation limit makes lease
// exclusivity a correctness property, not a performance one).
//
// Mount: cmd/meept-voice factory injection behind
// voicechild.HaruEngineSource (leaf 04; A2 placement — voicechild may
// NOT import this package). No production caller inside providers.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// HaruEngineConfig is the CH4 pool config (verbatim fields; the values
// mirror the CH1 VoiceHaruConfig fields the daemon wiring decodes).
type HaruEngineConfig struct {
	BinaryPath   string  // speech.cpp binary; default "speech"
	ModelPath    string  // GGUF model path; REQUIRED at spawn
	VoiceRef     string  // clone reference wav ("--add-voice me=<wav>"); "" = none
	BasePort     int     // first instance port; default 8100; MUST NOT be 8091
	MaxInstances int     // pool cap; default 1 (~10.2 GB RSS each, spike 00)
	Temperature  float64 // serve-level flag; default 0.6 (cold default = 100% silence)
	MaxSeconds   int     // per-instance session cap; default 600 (KV growth)
}

// haruForbiddenPort is 8091 = RumbleLoopbackAddr
// (internal/config/schema.go): a real collision on co-resident
// deployments, so a config naming it is remapped to the default with a
// warning, never honored.
const haruForbiddenPort = 8091

// Pool timing constants. The readiness/acquire caps keep Acquire
// bounded even under context.Background(); real callers pass a ctx
// with their own deadline and the shorter of the two wins.
const (
	// haruSpawnProbeTimeout bounds the pre-exec spawn guard dial (a
	// local listener answers or refuses in microseconds).
	haruSpawnProbeTimeout = 300 * time.Millisecond
	// haruReadyPollInterval is the readiness probe backoff step.
	haruReadyPollInterval = 100 * time.Millisecond
	// haruReadyMaxWait caps readiness waiting under a context without
	// a deadline (a F16 model load takes minutes; the caller's ctx
	// deadline governs when one is set).
	haruReadyMaxWait = 10 * time.Minute
	// haruAcquireMaxWait caps the all-leases-held wait under a context
	// without a deadline; the caller's ctx deadline wins when shorter.
	haruAcquireMaxWait = 10 * time.Minute
	// haruStopGrace bounds each instance stop (SIGTERM, then the
	// runtime's own group kill).
	haruStopGrace = 10 * time.Second
)

// Pool errors. ErrPoolExhausted wraps the ctx/timeout cause when every
// lease is held; ErrPoolStopped is returned after Pool.Stop.
var (
	// ErrPoolExhausted reports that every instance is leased and the
	// acquire wait expired before one was released.
	ErrPoolExhausted = errors.New("haru engine pool exhausted: every instance is leased")
	// ErrPoolStopped reports an Acquire (or a spawn completing) after
	// Pool.Stop.
	ErrPoolStopped = errors.New("haru engine pool stopped")
)

// haruEngineProc is the ownership handle one spawned engine instance
// hands back to the pool (haru_engine_proc.go for the real process).
// Stop is ONLY ever called on a proc this pool's spawnFn returned —
// there is no path from a pid file the pool did not write to a signal.
type haruEngineProc interface {
	PID() int
	IsRunning() bool
	Stop(ctx context.Context) error
}

// haruSpawnFn is the spawn seam (leaf 03 T2): NewHaruEnginePool takes
// an optional override so tests never spawn the real 10 GB binary.
// Implementations must honor the daemon spawn guard: probe the port
// FIRST and refuse into a served endpoint, before any exec.
type haruSpawnFn func(cfg HaruEngineConfig, port int) (haruEngineProc, error)

// haruInstance is one engine slot: a speech.cpp process bound to
// 127.0.0.1:(BasePort+slot).
type haruInstance struct {
	slot      int
	port      int
	addr      string // ws://127.0.0.1:<port> (the CH1 HaruAddr shape)
	proc      haruEngineProc
	startedAt time.Time
}

// HaruEnginePool leases READY speech.cpp instances. All state mutations
// happen under mu; every I/O (spawn, probe, stop) happens outside it.
type HaruEnginePool struct {
	cfg   HaruEngineConfig
	spawn haruSpawnFn

	mu       sync.Mutex
	idle     []*haruInstance          // ready/idle instances, LIFO reuse
	live     map[string]*haruInstance // addr -> leased instance
	spawning map[int]bool             // slots reserved for in-flight spawns
	stopped  bool                     // set by Stop; Acquire refuses after
	notify   chan struct{}            // closed (and replaced) on any capacity change
	spawned  int                      // monotonically increasing proc id (telemetry only)
}

// NewHaruEnginePool builds a pool with the CH1 defaults applied for
// zero values (BasePort 8100, MaxInstances 1, Temperature 0.6,
// MaxSeconds 600; BinaryPath "speech"). A BasePort of 8091 is remapped
// to the default with a warning: 8091 is RumbleLoopbackAddr and the
// daemon may already hold it. The real spawn path is used unless
// WithHaruSpawnFn overrides it (tests never spawn the real binary).
func NewHaruEnginePool(cfg HaruEngineConfig, opts ...HaruEnginePoolOption) *HaruEnginePool {
	normalized := normalizeHaruEngineConfig(cfg)
	o := &haruEnginePoolOpts{spawn: defaultHaruSpawnFn}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}
	if o.spawn == nil {
		o.spawn = defaultHaruSpawnFn
	}
	return &HaruEnginePool{
		cfg:      normalized,
		spawn:    o.spawn,
		live:     make(map[string]*haruInstance),
		spawning: make(map[int]bool),
		notify:   make(chan struct{}),
	}
}

// HaruEnginePoolOption customizes pool construction (the spawnFn seam).
type HaruEnginePoolOption func(*haruEnginePoolOpts)

// haruEnginePoolOpts is the resolved option set.
type haruEnginePoolOpts struct {
	spawn haruSpawnFn
}

// WithHaruSpawnFn overrides the spawn seam. Tests inject a fake that
// binds a loopback listener; the real binary is never exec'd (leaf 03
// notes: the pool's contract is the seam, not the binary). A nil fn is
// ignored, keeping the default spawn path.
func WithHaruSpawnFn(fn haruSpawnFn) HaruEnginePoolOption {
	return func(o *haruEnginePoolOpts) {
		if fn != nil {
			o.spawn = fn
		}
	}
}

// normalizeHaruEngineConfig applies the CH1 frozen defaults for zero
// values and refuses (by remap + warning) any base_port range that
// contains the forbidden 8091: 8091 is RumbleLoopbackAddr and the
// daemon may already hold it. The range check (bughunt 2026-11-30
// D-10) covers [base, base+MaxInstances): instance ports are
// BasePort+slot, so a base_port of 8090 with MaxInstances >= 2 used to
// bind 8091 for slot 1 while the old BasePort-only guard passed. The
// remap lands the WHOLE range clear of 8091: the candidate base moves
// to 8092+MaxInstances when 8091 sits inside the original range (a
// forward shift is unambiguous — shifting backward could pull a lower
// base back INTO a range whose tail touches 8091 when MaxInstances
// spans it), keeping the rest of the operator's config (an explicit
// high base like 9200 far from 8091) untouched.
func normalizeHaruEngineConfig(cfg HaruEngineConfig) HaruEngineConfig {
	if cfg.BinaryPath == "" {
		cfg.BinaryPath = "speech"
	}
	if cfg.BasePort == 0 {
		cfg.BasePort = config.DefaultHaruBasePort
	}
	if cfg.MaxInstances <= 0 {
		cfg.MaxInstances = config.DefaultHaruMaxInstances
	}
	// Port-range normalization must see the RESOLVED MaxInstances, so
	// the default application above runs first (an explicit
	// MaxInstances wins either way). A base_port naming 8091 directly
	// keeps the CH1 posture — remap to the frozen default (8100) —
	// while the generalized guard below catches the ADJACENT shapes
	// the old BasePort-only check missed (base 8090 x2 binding 8091
	// for slot 1): those shift the base minimally forward of 8091.
	if cfg.BasePort == haruForbiddenPort {
		slog.Warn("haru engine pool: base_port 8091 is RumbleLoopbackAddr; remapping to the default",
			"default", config.DefaultHaruBasePort)
		cfg.BasePort = config.DefaultHaruBasePort
	}
	if lo, hi := cfg.BasePort, cfg.BasePort+cfg.MaxInstances; lo <= haruForbiddenPort && haruForbiddenPort < hi {
		newBase := haruForbiddenPort + 1
		slog.Warn("haru engine pool: base_port range contains 8091 (RumbleLoopbackAddr); remapping the base clear of it",
			"base", cfg.BasePort, "max_instances", cfg.MaxInstances,
			"new_base", newBase)
		cfg.BasePort = newBase
	}
	if cfg.Temperature == 0 {
		cfg.Temperature = config.DefaultHaruTemperature
	}
	if cfg.MaxSeconds <= 0 {
		cfg.MaxSeconds = config.DefaultHaruMaxSeconds
	}
	// Issue #204: Haru's speak/not-speak head collapses to total silence
	// at temperatures <= 0.15 (spike 20261128: every cold/low-temp session
	// produced zero audible output). 0 stays = the frozen default (0.6);
	// an EXPLICIT low value is an operator choice that mutes the leg, so
	// warn — never silently spawn a mute engine.
	if cfg.Temperature > 0 && cfg.Temperature < 0.5 {
		slog.Warn("haru engine pool: temperature below the speak floor renders silence (issue #204)",
			"temperature", cfg.Temperature, "speak_floor", 0.5,
			"frozen_default", config.DefaultHaruTemperature)
	}
	return cfg
}

// Temperature returns the pool's NORMALIZED serve-level temperature
// (the frozen CH1 default 0.6 applied for zero values at construction).
// Consumed by cmd/meept-voice's child mount (bughunt 2026-11-30 H6):
// the keys wire's haru_temperature is omitempty, so the leg needs this
// same default as its session fallback - one number, one source.
func (p *HaruEnginePool) Temperature() float64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg.Temperature
}

// haruAddr renders the CH1 address shape for an instance port.
func haruAddr(port int) string {
	return "ws://127.0.0.1:" + strconv.Itoa(port)
}

// Acquire returns a READY instance address (server listening) and a
// release func, bounded by ctx. Lease exclusivity: a leased instance
// lives in the live map until release, so two concurrent Acquires can
// never share an address. When every lease is held, Acquire waits
// (ctx-bounded) and returns an error wrapping ErrPoolExhausted when the
// wait expires; on spawn failure it wraps the cause. A reused idle
// instance past the MaxSeconds uptime cap is stopped instead (KV-cache
// recycle) and a fresh one is spawned lazily; an idle instance that
// died is dropped and respawned the same way.
func (p *HaruEnginePool) Acquire(ctx context.Context) (string, func(), error) {
	if p == nil {
		return "", nil, errors.New("haru engine pool: Acquire on nil pool")
	}
	// The ONE-lazy-respawn budget (bughunt 2026-11-30 A8): declared
	// OUTSIDE the loop so it survives the retry iteration — inside the
	// per-iteration var block it reset every pass and the gate below
	// could never fire twice, letting a load-then-die binary spin exec
	// until the caller's ctx expired. A NEW Acquire call starts a fresh
	// budget (that is the intended lazy-respawn semantic).
	retried := false
	for {
		var (
			reuse    *haruInstance
			recycle  *haruInstance
			slot     = -1
			notified <-chan struct{}
		)
		p.mu.Lock()
		if p.stopped {
			p.mu.Unlock()
			return "", nil, ErrPoolStopped
		}
		if n := len(p.idle); n > 0 {
			cand := p.idle[n-1]
			p.idle = p.idle[:n-1]
			if p.recycleDueLocked(cand) {
				recycle = cand // past the uptime cap: stop, respawn lazily
			} else {
				reuse = cand
			}
		}
		if reuse == nil && recycle == nil {
			if s, ok := p.freeSlotLocked(); ok {
				slot = s
				p.spawning[s] = true // reserve BEFORE releasing the lock
			} else {
				notified = p.notify // all held / spawning: wait bounded
			}
		}
		p.mu.Unlock()

		if recycle != nil {
			p.stopInstance(recycle) // I/O outside the mutex (C4)
			continue                // the freed slot is picked up next pass
		}
		if reuse != nil {
			addr, release, err := p.leaseReady(ctx, reuse)
			if err == nil {
				return addr, release, nil
			}
			if errors.Is(err, errHaruInstanceDead) {
				continue // lazy respawn: loop finds/creates a fresh slot
			}
			return "", nil, err
		}
		if slot >= 0 {
			addr, release, err := p.spawnSlot(ctx, slot)
			if err == nil {
				return addr, release, nil
			}
			// A freshly spawned instance that died before ready gets ONE
			// lazy respawn per Acquire (bounded: a binary that dies at
			// exec cannot spin spawn->dead->spawn forever); the caller's
			// ctx still bounds the retry.
			if errors.Is(err, errHaruInstanceDead) && ctx.Err() == nil && !retried {
				retried = true
				continue
			}
			return "", nil, err
		}
		if err := p.awaitNotify(ctx, notified); err != nil {
			return "", nil, fmt.Errorf("%w: %w", ErrPoolExhausted, err)
		}
	}
}

// leaseReady gates a (reused) instance on readiness and returns the
// lease. Called with the instance already exclusively ours.
func (p *HaruEnginePool) leaseReady(ctx context.Context, inst *haruInstance) (string, func(), error) {
	if err := p.awaitReady(ctx, inst); err != nil {
		if errors.Is(err, errHaruInstanceDead) {
			p.dropDead(inst)
			return "", nil, fmt.Errorf("haru engine pool: %w", err)
		}
		// Wait expired with the process alive: it may still be loading
		// the model — park it idle so a later Acquire reuses the load
		// instead of paying it again (Stop() still reclaims it).
		p.parkIdle(inst)
		return "", nil, err
	}
	addr := inst.addr
	release := func() { p.release(addr) }
	return addr, release, nil
}

// spawnSlot runs the spawnFn for a reserved slot and leases the fresh
// instance. The spawn runs OUTSIDE the mutex; the reservation made in
// Acquire keeps a concurrent Acquire from double-spawning the slot.
func (p *HaruEnginePool) spawnSlot(ctx context.Context, slot int) (string, func(), error) {
	port := p.cfg.BasePort + slot
	proc, err := p.spawn(p.cfg, port)
	p.mu.Lock()
	delete(p.spawning, slot)
	if err != nil {
		p.broadcastLocked()
		p.mu.Unlock()
		return "", nil, fmt.Errorf("haru engine pool: spawn instance on port %d: %w", port, err)
	}
	if p.stopped {
		p.broadcastLocked()
		p.mu.Unlock()
		p.stopProc(port, proc)
		return "", nil, ErrPoolStopped
	}
	p.spawned++
	inst := &haruInstance{
		slot:      slot,
		port:      port,
		addr:      haruAddr(port),
		proc:      proc,
		startedAt: time.Now(),
	}
	p.live[inst.addr] = inst
	p.broadcastLocked()
	p.mu.Unlock()
	slog.Info("haru engine pool: instance spawned", "port", port, "pid", proc.PID())
	return p.leaseReady(ctx, inst)
}

// release marks a leased instance idle (or recycles it when its
// MaxSeconds uptime is spent). Double release and post-Stop release are
// no-ops. Never blocks the caller on I/O: any stop runs here, after the
// lock, with a bounded grace.
func (p *HaruEnginePool) release(addr string) {
	if p == nil {
		return
	}
	var toStop *haruInstance
	p.mu.Lock()
	inst, ok := p.live[addr]
	if !ok {
		p.mu.Unlock()
		return
	}
	delete(p.live, addr)
	switch {
	case p.stopped, p.recycleDueLocked(inst):
		toStop = inst
	default:
		p.idle = append(p.idle, inst)
		p.broadcastLocked()
	}
	p.mu.Unlock()
	if toStop != nil {
		p.stopInstance(toStop) // I/O outside the mutex (C4)
	}
}

// recycleDueLocked reports whether an instance's total uptime has
// passed the MaxSeconds cap (KV-cache growth bound): it must be stopped
// instead of reused and respawned lazily on the next Acquire.
func (p *HaruEnginePool) recycleDueLocked(inst *haruInstance) bool {
	return p.cfg.MaxSeconds > 0 && time.Since(inst.startedAt) >= time.Duration(p.cfg.MaxSeconds)*time.Second
}

// freeSlotLocked returns the lowest slot that is neither leased, idle,
// nor mid-spawn.
func (p *HaruEnginePool) freeSlotLocked() (int, bool) {
	for slot := 0; slot < p.cfg.MaxInstances; slot++ {
		if p.spawning[slot] {
			continue
		}
		if !p.slotBusyLocked(slot) {
			return slot, true
		}
	}
	return -1, false
}

// slotBusyLocked reports whether any instance holds the slot.
func (p *HaruEnginePool) slotBusyLocked(slot int) bool {
	for _, inst := range p.idle {
		if inst.slot == slot {
			return true
		}
	}
	for _, inst := range p.live {
		if inst.slot == slot {
			return true
		}
	}
	return false
}

// awaitReady is the READY gate: the process must be alive AND its port
// must accept a TCP connection, probed with backoff until the caller's
// ctx deadline or haruReadyMaxWait. The probe is plain network I/O and
// runs OUTSIDE the pool mutex. A dead process fails with
// errHaruInstanceDead (lazy-respawn signal); an expired wait returns a
// ctx/timeout error and leaves the still-loading instance parked idle.
func (p *HaruEnginePool) awaitReady(ctx context.Context, inst *haruInstance) error {
	deadline := time.Now().Add(haruReadyMaxWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	hostPort := net.JoinHostPort("127.0.0.1", strconv.Itoa(inst.port))
	for {
		if !inst.proc.IsRunning() {
			// Prefer the caller's ctx error when the ctx is already done:
			// a dead instance AND an expired budget must report the bound
			// the caller set, and the lazy-respawn loop must not spin on
			// spawn->dead->spawn against a never-coming readiness.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("instance on port %d died before ready: %w", inst.port, ctxErr)
			}
			return fmt.Errorf("instance on port %d died before ready: %w", inst.port, errHaruInstanceDead)
		}
		if tcpAccepts(hostPort) {
			return nil
		}
		if !time.Now().Before(deadline) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("instance on port %d not ready: %w", inst.port, ctxErr)
			}
			return fmt.Errorf("instance on port %d not ready within %s: %w", inst.port, haruReadyMaxWait, errHaruReadyTimeout)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("instance on port %d not ready: %w", inst.port, ctx.Err())
		case <-time.After(haruReadyPollInterval):
		}
	}
}

// tcpAccepts reports whether a TCP listener answers on hostPort (the
// /health-style accept: only a completed dial counts). The probe conn
// is closed immediately; a speech.cpp 409-on-second-dial is an HTTP
// layer condition and never seen at this layer.
func tcpAccepts(hostPort string) bool {
	conn, err := net.DialTimeout("tcp", hostPort, haruSpawnProbeTimeout)
	if err != nil {
		return false
	}
	if cerr := conn.Close(); cerr != nil {
		slog.Debug("haru engine pool: probe close", "addr", hostPort, "error", cerr)
	}
	return true
}

// awaitNotify waits for a capacity change (release / spawn completion)
// or for the wait to expire. Bounded by the caller ctx and, failing
// that, haruAcquireMaxWait — Acquire never blocks unbounded.
func (p *HaruEnginePool) awaitNotify(ctx context.Context, ch <-chan struct{}) error {
	deadline := time.Now().Add(haruAcquireMaxWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("waited %s: %w", haruAcquireMaxWait, errHaruAcquireTimeout)
	}
}

// parkIdle returns an unleased instance to the idle set (an Acquire
// whose readiness wait expired; the model keeps loading for the next
// caller). After Stop the instance is stopped instead.
func (p *HaruEnginePool) parkIdle(inst *haruInstance) {
	var toStop *haruInstance
	p.mu.Lock()
	if p.stopped {
		toStop = inst
	} else {
		p.idle = append(p.idle, inst)
		p.broadcastLocked()
	}
	p.mu.Unlock()
	if toStop != nil {
		p.stopInstance(toStop)
	}
}

// dropDead removes an instance whose process died and drops the handle:
// the slot frees and the next Acquire spawns a fresh process. A dead
// process needs no signal, but Stop is still the single cleanup path.
func (p *HaruEnginePool) dropDead(inst *haruInstance) {
	p.mu.Lock()
	delete(p.live, inst.addr)
	for i, cand := range p.idle {
		if cand == inst {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			break
		}
	}
	p.broadcastLocked()
	p.mu.Unlock()
	p.stopInstance(inst)
}

// stopInstance stops one owned instance under the bounded grace. This
// is the ONLY signal path in the pool, and it only ever addresses procs
// this pool's spawnFn returned — the ownership rule (never kill a pid
// we did not spawn) holds structurally.
func (p *HaruEnginePool) stopInstance(inst *haruInstance) {
	p.stopProc(inst.port, inst.proc)
}

// stopProc stops one proc under a bounded grace; a failure is logged
// (naming the port, never a path) and never propagated: the instance is
// already out of the pool's bookkeeping.
func (p *HaruEnginePool) stopProc(port int, proc haruEngineProc) {
	if proc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), haruStopGrace)
	defer cancel()
	if err := proc.Stop(ctx); err != nil {
		slog.Warn("haru engine pool: instance stop failed", "port", port, "error", err)
	} else {
		slog.Info("haru engine pool: instance stopped", "port", port)
	}
}

// Stop shuts the pool down for daemon/child process exit (registered by
// the cmd wiring, leaf 04's mount): it refuses further Acquires, drains
// the bookkeeping, and stops every OWNED instance — leased and idle
// alike (their releases become no-ops). Procs the pool never spawned
// are unreachable from here by construction.
func (p *HaruEnginePool) Stop() {
	if p == nil {
		return
	}
	var all []*haruInstance
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	all = append(all, p.idle...)
	for _, inst := range p.live {
		all = append(all, inst)
	}
	p.idle = nil
	p.live = make(map[string]*haruInstance)
	p.broadcastLocked()
	p.mu.Unlock()
	for _, inst := range all {
		p.stopInstance(inst) // I/O outside the mutex (C4)
	}
}

// broadcastLocked wakes every waiter: the notify channel is closed and
// replaced, so late arrivals in Acquire's wait re-check state under the
// lock (spurious wakeups are harmless re-evaluations).
func (p *HaruEnginePool) broadcastLocked() {
	close(p.notify)
	p.notify = make(chan struct{})
}

// Sentinel errors internal to the lease loop (never escape Acquire
// unwrapped).
var (
	// errHaruInstanceDead marks an instance whose process died; the
	// Acquire loop respawns lazily.
	errHaruInstanceDead = errors.New("haru engine instance dead")
	// errHaruReadyTimeout marks the internal readiness cap firing under
	// a context without a deadline.
	errHaruReadyTimeout = errors.New("readiness wait exceeded")
	// errHaruAcquireTimeout marks the internal exhaustion-wait cap
	// firing under a context without a deadline.
	errHaruAcquireTimeout = errors.New("all instances stayed leased")
)
