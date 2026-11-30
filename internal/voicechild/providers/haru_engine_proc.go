package providers

// The REAL Haru engine spawn path (leaf 03 T2): launch one speech.cpp
// process for pool slot i on 127.0.0.1:(BasePort+i), honoring every
// daemon runtime lifecycle rule (internal/daemon/AGENTS.md) through
// composition with the existing machinery rather than a reimplementation:
//
//   - SPAWN GUARD: the port is probed BEFORE exec (haruPortInUse) and a
//     served endpoint is refused without spawning — the mlx_lm failure
//     mode (a child that stays alive with the model loaded and no
//     socket while a foreign listener answers its health probe) is
//     exactly what the guard exists to prevent.
//   - PID FILE + OWNERSHIP TOKEN: llm.RuntimeProcess writes the pid
//     file atomically with this instance's ownership token; adoption of
//     a live pid file is observed-NOT-owned, and Stop refuses a foreign
//     token (llm.ErrRuntimeNotOwned).
//   - SUPERVISOR WRAP: RuntimeProcess spawns under meept-daemon's
//     supervisor when this executable carries it (a voice-child parent
//     dies hard -> the engine's process group dies with it); an
//     explicit supervise:false escape hatch is available via
//     haruSuperviseDisabled.
//   - NO FOREIGN KILL: the pool signals only procs its own spawnFn
//     returned, and RuntimeProcess.Stop re-verifies identity before
//     every signal. There is no path from a pid file this pool did not
//     write to a signal. Sweep-before-spawn ordering belongs to the
//     daemon; the pool only owns its own children.
//
// Loopback only: the engine argv binds 127.0.0.1, never a wildcards
// address. The temperature flag is ALWAYS passed (the speech.cpp cold
// default renders 100% silence — never leave it unset at spawn).

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// haruServeArgs renders the speech.cpp serve argv for one instance port
// (frozen spike facts: serve-level --temperature only; --max-seconds
// session cap; --add-voice me=<wav>; loopback bind only).
func haruServeArgs(cfg HaruEngineConfig, port int) []string {
	args := []string{
		"serve", cfg.ModelPath,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--temperature", strconv.FormatFloat(cfg.Temperature, 'f', -1, 64),
		"--max-seconds", strconv.Itoa(cfg.MaxSeconds),
	}
	if cfg.VoiceRef != "" {
		args = append(args, "--add-voice", "me="+cfg.VoiceRef)
	}
	return args
}

// haruPortInUse is the spawn-guard probe: only a completed dial counts
// as "in use"; a refused or timed-out dial means the port looks free.
// The timeout only protects against a firewall that drops packets — a
// local listener answers or refuses in microseconds.
func haruPortInUse(port int) bool {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, haruSpawnProbeTimeout)
	if err != nil {
		return false
	}
	if cerr := conn.Close(); cerr != nil {
		slog.Debug("haru spawn guard: probe close", "addr", addr, "error", cerr)
	}
	return true
}

// haruEnginePIDFile is the per-instance pid file path, under the meept
// state dir matching the daemon's run-dir conventions
// ($MEEPT_HOME/run, the same directory the orphan sweep scans).
func haruEnginePIDFile(port int) string {
	return config.MeeptPath("run", fmt.Sprintf("haru-%d.pid", port))
}

// haruSuperviseDisabled is the documented escape hatch (per-endpoint
// `supervise: false`): flipped in tests and by operators who must not
// wrap the engine (a direct spawn, byte-identical to the pre-supervisor
// behavior).
var haruSuperviseDisabled = false

// defaultHaruSpawnFn spawns one speech.cpp instance on port with the
// daemon spawn guard FIRST: a served endpoint is refused before any
// exec, so a healthy-looking-but-foreign listener can never be adopted
// as ours and the engine can never sit loaded-and-portless beside it.
//
// The process is wrapped in llm.RuntimeProcess: pid file with this
// instance's ownership token, supervisor handoff when available, and a
// Stop that refuses any pid the token does not own.
func defaultHaruSpawnFn(cfg HaruEngineConfig, port int) (haruEngineProc, error) {
	if cfg.ModelPath == "" {
		return nil, fmt.Errorf("haru engine spawn: no model path configured")
	}
	// SPAWN GUARD — probe BEFORE exec.
	if haruPortInUse(port) {
		return nil, fmt.Errorf("haru engine spawn: refusing to spawn on 127.0.0.1:%d: a listener is already served there (an engine from an earlier run, a hand-started server, or another service); stop that process or move this instance to a free port", port)
	}
	rp := llm.NewRuntimeProcess(&llm.RuntimeConfig{
		EndpointKey:  "haru-engine",
		BaseURL:      fmt.Sprintf("http://127.0.0.1:%d", port),
		PIDFile:      haruEnginePIDFile(port),
		AutoStop:     false, // pool-owned lifecycle; the daemon sweep stays out of per-instance pools
		Supervise:    superviseFlag(!haruSuperviseDisabled),
		SpawnCommand: append([]string{cfg.BinaryPath}, haruServeArgs(cfg, port)...),
	})
	// Start detaches from the caller ctx internally (a request-scoped
	// ctx must not SIGKILL a freshly loaded engine) and writes the pid
	// file + ownership token before reporting success. The engine's
	// stdout/stderr go to the daemon/child process's streams; a per-
	// instance log file is a daemon-wiring decision (leaf 04/05), not
	// the pool's.
	if err := rp.Start(context.Background(), os.Stdout, os.Stderr); err != nil {
		return nil, fmt.Errorf("haru engine spawn: %w", err)
	}
	if !rp.IsRunning() {
		// Died immediately: stop (reclaims the pid file under the token)
		// and surface the failure — the pool's readiness loop would only
		// classify this as a lazy respawn one poll later.
		if stopErr := rp.Stop(shortHaruStopCtx()); stopErr != nil {
			slog.Debug("haru engine spawn: best-effort stop after immediate exit", "error", stopErr)
		}
		return nil, fmt.Errorf("haru engine spawn: process on port %d died immediately", port)
	}
	return rp, nil
}

// superviseFlag builds the *bool the RuntimeConfig convention wants:
// nil = supervised (the safe default), explicit false = the escape
// hatch. Passed explicitly here so the intent reads at the construction
// site.
func superviseFlag(enabled bool) *bool {
	if enabled {
		return nil
	}
	f := false
	return &f
}

// shortHaruStopCtx bounds a cleanup stop (the childproc.go shape: a
// fresh timer ctx released on completion).
func shortHaruStopCtx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	context.AfterFunc(ctx, cancel)
	return ctx
}
