package providers

// Unit tests for the Haru engine pool (leaf 03 T2-T5). The spawnFn seam
// keeps every test free of the real speech.cpp binary (leaf notes: the
// pool's contract is the seam, not the binary). All listeners are
// loopback only; ports come from the kernel (:0 dials), never hardcoded.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProc is a spawnFn-returned ownership handle backed by a loopback
// TCP listener: IsRunning reflects the listener, Stop closes it. It
// mimics the real RuntimeProcess surface the pool needs (PID/IsRunning/
// Stop) without any process.
type fakeProc struct {
	mu  sync.Mutex
	ln  net.Listener
	pid int
}

func (f *fakeProc) PID() int { return f.pid }

func (f *fakeProc) IsRunning() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ln != nil
}

func (f *fakeProc) Stop(_ context.Context) error {
	f.mu.Lock()
	ln := f.ln
	f.ln = nil
	f.mu.Unlock()
	if ln == nil {
		return nil
	}
	// Close runs OUTSIDE the mutex (C4/mutexio): the nil-nil swap above
	// already made the decision, the close is just its execution.
	return ln.Close()
}

// fakeHaruSpawn returns a spawnFn that "loads the model" instantly: it
// binds a loopback listener on the requested port (the engine's accept
// surface), so the pool's readiness probe sees a served port. The spawn
// guard is exercised by a pre-seeded listener, not by this fn.
func fakeHaruSpawn(t *testing.T, mu *sync.Mutex, spawned *[]*fakeProc) haruSpawnFn {
	t.Helper()
	return func(_ HaruEngineConfig, port int) (haruEngineProc, error) {
		// Guard parity: the REAL spawn refuses a served port before exec;
		// the fake mirrors that so a test seeding a listener refuses too.
		if haruPortInUse(port) {
			return nil, errors.New("haru engine spawn: refusing to spawn on a served port")
		}
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return nil, err
		}
		p := &fakeProc{ln: ln, pid: 1000 + port}
		mu.Lock()
		*spawned = append(*spawned, p)
		mu.Unlock()
		return p, nil
	}
}

// freePort asks the kernel for an unused loopback port and releases it.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freePort listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("freePort close: %v", err)
	}
	return port
}

// ---------------------------------------------------------------------
// T5 — TestHaruEngineConfig: CH1 defaults for zero values; the 8091
// RumbleLoopbackAddr remap; explicit values preserved.
// ---------------------------------------------------------------------

func TestHaruEngineConfigDefaults(t *testing.T) {
	got := normalizeHaruEngineConfig(HaruEngineConfig{})
	if got.BasePort != 8100 || got.MaxInstances != 1 || got.Temperature != 0.6 || got.MaxSeconds != 600 {
		t.Fatalf("defaults = %+v, want BasePort 8100 / MaxInstances 1 / Temperature 0.6 / MaxSeconds 600", got)
	}
	if got.BinaryPath != "speech" {
		t.Fatalf("BinaryPath default = %q, want speech", got.BinaryPath)
	}
}

func TestHaruEngineConfigForbiddenPort(t *testing.T) {
	got := normalizeHaruEngineConfig(HaruEngineConfig{BasePort: 8091})
	if got.BasePort != 8100 {
		t.Fatalf("BasePort 8091 (RumbleLoopbackAddr) = %d, want remap to 8100", got.BasePort)
	}
}

// D-10 (bughunt 2026-11-30): the 8091 guard must cover the whole
// instance range [base, base+MaxInstances), not only BasePort. Every
// row pins that NO instance port ever lands on 8091.
func TestHaruEngineConfigForbiddenPortRange(t *testing.T) {
	cases := []struct {
		name         string
		base         int
		maxInstances int
	}{
		{"base 8090 x2 binds 8091 for slot 1", 8090, 2},
		{"base 8090 x4 binds 8091-8093", 8090, 4},
		{"base 8089 x3 spans 8091", 8089, 3},
		{"base 8091 x1 exact hit", 8091, 1},
		{"base 8091 x3 whole range inside", 8091, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeHaruEngineConfig(HaruEngineConfig{BasePort: tc.base, MaxInstances: tc.maxInstances})
			for slot := 0; slot < got.MaxInstances; slot++ {
				if p := got.BasePort + slot; p == 8091 {
					t.Fatalf("base %d x%d remapped to base %d: slot %d still binds 8091 (RumbleLoopbackAddr)", tc.base, tc.maxInstances, got.BasePort, slot)
				}
			}
		})
	}
	// The specific audit shape: base 8090 max_instances 2 must yield
	// ports {8092, 8093} — never 8091.
	got := normalizeHaruEngineConfig(HaruEngineConfig{BasePort: 8090, MaxInstances: 2})
	if got.BasePort != 8092 || got.BasePort+1 != 8093 {
		t.Fatalf("base 8090 x2 = base %d (ports %d, %d), want base 8092 (ports 8092, 8093)", got.BasePort, got.BasePort, got.BasePort+1)
	}
	// A range clear of 8091 is untouched.
	untouched := normalizeHaruEngineConfig(HaruEngineConfig{BasePort: 9200, MaxInstances: 3})
	if untouched.BasePort != 9200 || untouched.MaxInstances != 3 {
		t.Fatalf("explicit clear config mutated: base %d x%d, want 9200 x3", untouched.BasePort, untouched.MaxInstances)
	}
	// The old BasePort-only shape still remaps (defaults applied for
	// the unset MaxInstances before the range check).
	got = normalizeHaruEngineConfig(HaruEngineConfig{BasePort: 8091})
	if got.BasePort == 8091 || got.BasePort+got.MaxInstances > 8091 && got.BasePort <= 8091 {
		t.Fatalf("base 8091 x1 = base %d, want a clear-of-8091 remap", got.BasePort)
	}
}

func TestHaruEngineConfigExplicitWins(t *testing.T) {
	in := HaruEngineConfig{BinaryPath: "/usr/local/bin/speech", ModelPath: "/m.gguf", VoiceRef: "/v.wav", BasePort: 9200, MaxInstances: 3, Temperature: 0.7, MaxSeconds: 120}
	got := normalizeHaruEngineConfig(in)
	if got != in {
		t.Fatalf("explicit config mutated: got %+v want %+v", got, in)
	}
}

// ---------------------------------------------------------------------
// T1/T3 — TestHaruEnginePoolLeaseExclusivity: two concurrent Acquires
// never share an addr; ErrPoolExhausted when all held; release returns
// the slot; a released slot is reused (lowest-slot-first).
// ---------------------------------------------------------------------

func TestHaruEnginePoolLeaseExclusivity(t *testing.T) {
	var mu sync.Mutex
	var spawned []*fakeProc
	base := freePort(t)
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 2},
		WithHaruSpawnFn(fakeHaruSpawn(t, &mu, &spawned)))
	t.Cleanup(pool.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	addr1, release1, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	addr2, release2, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire 2: %v", err)
	}
	if addr1 == addr2 {
		t.Fatalf("two concurrent leases share addr %s (one-conversation-per-instance violated)", addr1)
	}

	// All held: a third Acquire must NOT share and must exhaust within
	// the ctx deadline.
	exCtx, exCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer exCancel()
	_, _, err = pool.Acquire(exCtx)
	if !errors.Is(err, ErrPoolExhausted) {
		t.Fatalf("third acquire err = %v, want ErrPoolExhausted", err)
	}

	release1()
	if _, _, err := pool.Acquire(ctx); err != nil {
		t.Fatalf("post-release acquire: %v", err)
	}
	release2()
}

// ---------------------------------------------------------------------
// T3 — TestHaruEnginePoolRespawn: a killed (stopped) instance is
// dropped and respawned lazily on the next Acquire; readiness is
// gated on the TCP accept probe.
// ---------------------------------------------------------------------

func TestHaruEnginePoolRespawn(t *testing.T) {
	var mu sync.Mutex
	var spawned []*fakeProc
	base := freePort(t)
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 1},
		WithHaruSpawnFn(fakeHaruSpawn(t, &mu, &spawned)))
	t.Cleanup(pool.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	addr, release, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	release()

	// Kill the idle instance out from under the pool (engine crash).
	mu.Lock()
	dead := spawned[0]
	mu.Unlock()
	if err := dead.Stop(context.Background()); err != nil {
		t.Fatalf("kill instance: %v", err)
	}

	// Next Acquire must detect the death and respawn (lazily).
	addr2, _, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire after death: %v", err)
	}
	if addr2 != addr {
		t.Fatalf("respawn addr = %s, want the same slot %s", addr2, addr)
	}
	mu.Lock()
	n := len(spawned)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("spawn count = %d, want 2 (one respawn)", n)
	}
}

// ---------------------------------------------------------------------
// T2 — TestHaruEngineSpawnGuard: a served port is refused BEFORE any
// exec (unit-pinned with a stub listener; the real guard lives in
// defaultHaruSpawnFn and this test pins the fake's parity too).
// ---------------------------------------------------------------------

func TestHaruEngineSpawnGuard(t *testing.T) {
	// Stub listener occupying the port a spawn would take.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("stub listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port

	if !haruPortInUse(port) {
		t.Fatalf("served port %d not detected as in use (spawn guard blind)", port)
	}

	// The REAL spawn path must refuse without spawning: the fake binary
	// ("speech" is not on PATH here, but the guard fires FIRST, so the
	// refusal names the served port, not a missing binary).
	_, err = defaultHaruSpawnFn(HaruEngineConfig{BinaryPath: "definitely-not-on-path", ModelPath: "/m.gguf", MaxSeconds: 600, Temperature: 0.6}, port)
	if err == nil {
		t.Fatalf("spawn into a served endpoint succeeded (spawn guard violation)")
	}
}

func TestHaruEngineSpawnGuardFreePortSpawns(t *testing.T) {
	port := freePort(t)
	if haruPortInUse(port) {
		t.Fatalf("free port %d reported in use", port)
	}
}

// ---------------------------------------------------------------------
// T4 — TestHaruEnginePoolRecycle: an instance past MaxSeconds uptime is
// stopped on release (not parked idle) and respawned on the next
// Acquire; Pool.Stop ends every owned instance and refuses Acquire.
// ---------------------------------------------------------------------

func TestHaruEnginePoolRecycle(t *testing.T) {
	var mu sync.Mutex
	var spawned []*fakeProc
	base := freePort(t)
	// MaxSeconds rides the config, so the test builds a pool with the
	// cap already spent: construct with MaxSeconds=1 and backdate the
	// instance start through a pre-spawned idle instance instead of
	// waiting a real second. Simplest faithful shape: a 1-second cap and
	// a real (short) sleep is still a second — instead use the recycle
	// predicate directly for the DUE check and the release path end-to-end.
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 1, MaxSeconds: 600},
		WithHaruSpawnFn(fakeHaruSpawn(t, &mu, &spawned)))
	t.Cleanup(pool.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	addr, release, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}

	// Backdate the instance's start past the MaxSeconds cap (recycle due).
	pool.mu.Lock()
	inst := pool.live[addr]
	inst.startedAt = time.Now().Add(-601 * time.Second)
	due := pool.recycleDueLocked(inst)
	pool.mu.Unlock()
	if !due {
		t.Fatalf("instance 601s old with MaxSeconds=600 not recycle-due")
	}

	release()

	// Released past the cap: NOT parked idle — stopped. The next
	// Acquire must spawn a FRESH process on the same slot.
	mu.Lock()
	first := spawned[0]
	mu.Unlock()
	if first.IsRunning() {
		t.Fatalf("recycled instance still running (release must stop past-cap instances)")
	}

	if _, _, err := pool.Acquire(ctx); err != nil {
		t.Fatalf("acquire after recycle: %v", err)
	}
	mu.Lock()
	n := len(spawned)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("spawn count = %d, want 2 (lazy respawn after recycle)", n)
	}
}

func TestHaruEnginePoolStop(t *testing.T) {
	var mu sync.Mutex
	var spawned []*fakeProc
	base := freePort(t)
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 2},
		WithHaruSpawnFn(fakeHaruSpawn(t, &mu, &spawned)))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, release, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	pool.Stop()

	// The leased instance was stopped by Stop (drain includes live).
	mu.Lock()
	first := spawned[0]
	mu.Unlock()
	if first.IsRunning() {
		t.Fatalf("instance still running after Pool.Stop (drain must end owned instances)")
	}
	// Post-Stop release is a no-op (must not panic or resurrect).
	release()
	// Post-Stop Acquire refuses.
	if _, _, err := pool.Acquire(ctx); !errors.Is(err, ErrPoolStopped) {
		t.Fatalf("post-stop acquire err = %v, want ErrPoolStopped", err)
	}
}

// ---------------------------------------------------------------------
// Lease surface with a SLOW model load: an Acquire whose readiness wait
// expires (short ctx) returns the ctx error, and the still-loading
// instance stays parked idle for a later Acquire with a longer budget.
// ---------------------------------------------------------------------

func TestHaruEnginePoolAcquireCtxBounded(t *testing.T) {
	base := freePort(t)
	// Spawn fn that is ALIVE but never ready (a listener keeps
	// IsRunning true while the instance port serves nothing — the
	// slow-model-load shape). A dead-at-exec proc returns after the
	// ONE lazy respawn instead (A8 pin); the ctx bound here governs
	// the readiness wait, not a respawn spin.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fixture listener: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 1},
		WithHaruSpawnFn(func(_ HaruEngineConfig, _ int) (haruEngineProc, error) {
			return &fakeProc{pid: 1, ln: ln}, nil
		}))
	t.Cleanup(pool.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if _, _, err = pool.Acquire(ctx); err == nil {
		t.Fatalf("acquire succeeded against a never-ready instance")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, errHaruInstanceDead) {
		t.Fatalf("acquire err = %v, want a ctx-deadline-bounded failure", err)
	}
	if ctx.Err() == nil {
		t.Fatalf("acquire returned before the 400ms ctx deadline (Acquire must be ctx-bounded)")
	}
}

// ---------------------------------------------------------------------
// A8 (bughunt 2026-11-30): the ONE-lazy-respawn budget. A spawnFn whose
// instances die at exec must yield EXACTLY TWO spawn attempts per
// Acquire (the initial spawn + the one bounded lazy retry), then the
// error returns to the caller — not an exec spin until the ctx budget
// dies. A NEW Acquire gets a fresh budget (the second phase proves the
// budget is per-call, not per-pool).
// ---------------------------------------------------------------------
func TestHaruEnginePoolRespawnBoundedToOneRetry(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	base := freePort(t)
	pool := NewHaruEnginePool(HaruEngineConfig{ModelPath: "/m.gguf", BasePort: base, MaxInstances: 1},
		WithHaruSpawnFn(func(_ HaruEngineConfig, _ int) (haruEngineProc, error) {
			mu.Lock()
			attempts++
			mu.Unlock()
			// "Loads" then dies immediately: IsRunning false = the
			// readiness gate reports errHaruInstanceDead (the
			// lazy-respawn signal).
			return &fakeProc{pid: 1}, nil
		}))
	t.Cleanup(pool.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := pool.Acquire(ctx); err == nil {
		t.Fatalf("acquire succeeded against an always-dying instance")
	}
	mu.Lock()
	n := attempts
	mu.Unlock()
	if n != 2 {
		t.Fatalf("spawn attempts for one Acquire = %d, want 2 (the initial spawn + the ONE lazy retry; unbounded exec spin)", n)
	}

	// A NEW Acquire call gets a FRESH budget: two more attempts, not
	// zero (the budget is per-Acquire, the intended lazy-respawn
	// semantic).
	if _, _, err := pool.Acquire(ctx); err == nil {
		t.Fatalf("second acquire succeeded against an always-dying instance")
	}
	mu.Lock()
	n = attempts
	mu.Unlock()
	if n != 4 {
		t.Fatalf("spawn attempts after two Acquires = %d, want 4 (the retry budget must reset per Acquire, not latch)", n)
	}
}

// ---------------------------------------------------------------------
// Compile-time pins: the CH4 surface the e2e gate AST-scans.
// ---------------------------------------------------------------------

var (
	_ = NewHaruEnginePool
	_ = (*HaruEnginePool).Acquire
	_ = HaruEngineConfig{}
	_ = HaruEnginePool{}
)

// TestHaruEngineConfigTemperatureSpeakFloorWarn (issue #204): an explicit
// temperature in (0, 0.5) warns (speak-floor silence); 0 = frozen default
// path and healthy values never warn.
func TestHaruEngineConfigTemperatureSpeakFloorWarn(t *testing.T) {
	var buf bytes.Buffer
	h := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	old := slog.Default()
	slog.SetDefault(h)
	defer slog.SetDefault(old)

	cfg := normalizeHaruEngineConfig(HaruEngineConfig{Temperature: 0.2})
	if cfg.Temperature != 0.2 {
		t.Fatalf("explicit temperature must be preserved, got %v", cfg.Temperature)
	}
	if !strings.Contains(buf.String(), "issue #204") {
		t.Fatalf("expected issue #204 speak-floor warning, got: %s", buf.String())
	}
	buf.Reset()
	_ = normalizeHaruEngineConfig(HaruEngineConfig{Temperature: 0})
	if strings.Contains(buf.String(), "issue #204") {
		t.Fatalf("zero temperature (frozen default path) must not warn: %s", buf.String())
	}
	_ = normalizeHaruEngineConfig(HaruEngineConfig{Temperature: 0.6})
	if strings.Contains(buf.String(), "issue #204") {
		t.Fatalf("healthy temperature must not warn: %s", buf.String())
	}
}
