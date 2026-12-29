package llm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// RuntimeProcess manages a spawned LLM runtime process.
// All fields are protected by mu to prevent data races between Start, Stop,
// PID, and IsRunning callers (e.g. RuntimeManager.Status runs concurrently
// with StartProvider/StopProvider).
type RuntimeProcess struct {
	mu      sync.Mutex
	config  *RuntimeConfig
	cmd     *exec.Cmd
	pid     int
	pidFile string
	// instanceToken identifies the manager INSTANCE that constructed this
	// RuntimeProcess (a fresh 16-byte random token per construction — i.e.
	// per daemon boot, or per short-lived constructing process). It is
	// written into pidfiles this instance spawns and checked on adoption:
	// a pidfile whose token matches ours was written by this same instance
	// (same-boot re-Start path) and its process may be adopted as OWNED;
	// a foreign token (a second daemon, a test binary, a CLI process —
	// anything sharing the run dir) or a legacy tokenless pidfile is adopted
	// as OBSERVED, NOT OWNED. Such a process must never be killed through
	// Stop()/StopAll(); only its live state and endpoint health are this
	// instance's business.
	instanceToken string
	// spawnedByUs records whether THIS instance spawned or owned-adopted the
	// runtime process. Only an owner may Stop it: a secondary process (CLI
	// invocation, eval harness, tool subprocess) that constructed the LLM
	// stack and exits must never kill the daemon's healthy llama-server via
	// the shared PID file.
	spawnedByUs bool
	// waitDone receives the result of cmd.Wait() exactly once.
	// Created in Start(); consumed by Stop() to avoid a double-Wait race.
	waitDone chan error
	// listProcesses is the process-table scan the recovered-pid identity check
	// uses. Nil means the real `ps` scan; tests inject one — including a scan
	// that FAILS, which must fail closed (audit finding F79) and is otherwise
	// unreachable without breaking the host's process table.
	listProcesses RuntimeProcLister
	// aliveProbe overrides the pid-liveness probe. Nil means the real
	// zombie-aware sysutil check; tests inject one to land a state change
	// (the exit path zeroing pid) inside a single status observation without
	// racing a real child.
	aliveProbe func(pid int) bool
}

// runtimeProcesses runs the recovered-pid identity scan through its seam.
func (p *RuntimeProcess) runtimeProcesses() ([]RuntimeProcInfo, error) {
	if p.listProcesses != nil {
		return p.listProcesses()
	}
	return ListRuntimeProcesses()
}

// pidfileEntry is the on-disk pidfile record. The current format is a JSON
// object: {"pid":1234,"token":"<hex>"} written atomically (temp file +
// rename). Pidfiles written before instance tokens existed are a bare
// decimal integer; parsePIDFile still accepts that legacy format, and an
// entry with an empty Token is treated as OBSERVED-NOT-OWNED on adoption.
type pidfileEntry struct {
	PID   int    `json:"pid"`
	Token string `json:"token,omitempty"`
}

// ParsePIDFile reads and parses a runtime pidfile, returning its PID.
// Accepts both the current JSON format and the legacy bare-int format.
// Exported for CLI consumers (cmd/meept runtime start/stop) that inspect
// the same pidfiles without owning a RuntimeProcess.
func ParsePIDFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var entry pidfileEntry
	if err := json.Unmarshal(data, &entry); err == nil && entry.PID > 0 {
		return entry.PID, nil
	}
	// Legacy bare-int pidfile.
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("invalid pidfile %s: %w", path, err)
	}
	return pid, nil
}

// NewRuntimeProcess creates a new process manager.
func NewRuntimeProcess(cfg *RuntimeConfig) *RuntimeProcess {
	return &RuntimeProcess{
		config:        cfg,
		pidFile:       cfg.PIDFile,
		instanceToken: newInstanceToken(),
	}
}

// newInstanceToken generates the identity token for one manager instance:
// 16 crypto/rand bytes, hex-encoded. There is no predictable fallback: a
// guessable token would defeat the ownership guarantee, so rand failure
// degrades to the empty token, which adoption treats as
// observed-not-owned (the safe direction).
func newInstanceToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// AlreadyRunning reports whether the runtime process is already running
// according to the PID file. Returns true when the PID file exists, parses,
// and the identified process is alive (signal-0 succeeds). Callers use this
// to decide whether to truncate the process log before calling Start: an
// already-running process should not have its log truncated because no new
// subprocess will be spawned.
func (p *RuntimeProcess) AlreadyRunning() bool {
	entry, err := p.readPIDFile()
	if err != nil || entry.PID <= 0 {
		return false
	}
	return p.isProcessRunning(entry.PID)
}

// endpointProbeTimeout bounds the pre-spawn duplicate check. A local listener
// answers or refuses in microseconds; the timeout only protects against a
// firewall that drops packets.
const endpointProbeTimeout = 300 * time.Millisecond

// endpointAddr returns the host:port this runtime is expected to serve, derived
// from the base URL the manager resolved. Empty means "unknown" (CLI paths):
// the duplicate-spawn pre-check is then skipped.
func (p *RuntimeProcess) endpointAddr() string {
	if p.config == nil || p.config.BaseURL == "" {
		return ""
	}
	host, port := hostPortFromBaseURL(p.config.BaseURL)
	if host == "" || port == "" {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// endpointProbeTarget returns the address the duplicate-spawn pre-check must
// probe, and whether the check applies at all. It applies only when both are
// known: the endpoint address (from the resolved base URL) and that the spawn
// command itself declares the endpoint port. A command that never mentions the
// port is not the thing that binds it, so refusing there would be wrong.
func (p *RuntimeProcess) endpointProbeTarget() (string, bool) {
	addr := p.endpointAddr()
	if addr == "" {
		return "", false
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return "", false
	}
	if p.config == nil || !spawnCommandBindsPort(p.config.SpawnCommand, port) {
		return "", false
	}
	return addr, true
}

// spawnCommandBindsPort reports whether the spawn command declares the given
// port as a standalone argument (e.g. "--port", "8082") or an assignment
// ("--port=8082", "ROUTER_PORT=8082"). Matching whole tokens keeps paths and
// hosts that merely contain the digits from counting.
func spawnCommandBindsPort(spawn []string, port string) bool {
	if port == "" {
		return false
	}
	for _, token := range spawn {
		if token == port || strings.HasSuffix(token, "="+port) {
			return true
		}
	}
	return false
}

// endpointInUse reports whether another process already accepts TCP
// connections on addr. Only a completed dial counts as "in use"; a refused or
// timed-out dial means the address looks free, so the caller may spawn.
func endpointInUse(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, endpointProbeTimeout)
	if err != nil {
		return false
	}
	if cerr := conn.Close(); cerr != nil {
		slog.Debug("endpoint probe: close", "addr", addr, "error", cerr)
	}
	return true
}

// Start spawns the runtime process. stdout and stderr are used for the
// subprocess's output streams; nil falls back to os.Stdout/os.Stderr.
//
// In the daemon the runtime is spawned under the supervisor process
// (supervisor.go), so a hard-killed daemon cannot leave it orphaned; the
// recorded PID is the runtime's in both paths (see the supervisor wiring
// below). `supervise: false` or a non-daemon executable spawns directly.
//
// Adoption semantics (docs/bugs-and-gaps.md "Runtime adoption ownership
// race"): if the PID file names a live process,
//   - a pidfile carrying THIS instance's token (same-boot re-Start) is
//     adopted as OWNED — spawnedByUs stays true and Stop() remains
//     authorized;
//   - anything else (a foreign instance sharing the run dir, or a legacy
//     tokenless pidfile) is adopted as OBSERVED, NOT OWNED — this instance
//     records the PID and lets health checks verify the endpoint, but
//     Stop()/StopAll() refuse to kill a process it never spawned.
func (p *RuntimeProcess) Start(ctx context.Context, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	// Serialize the whole probe + adopt + spawn + PID-file-write sequence with
	// the endpoint start lock, so a second meept process cannot slip a spawn
	// into the window between the probe and the new PID file. The lock is
	// released on return and is not held across the health wait.
	unlockStart, lockErr := acquireStartLock(p.pidFile)
	if lockErr != nil {
		return lockErr
	}
	defer unlockStart()

	// Duplicate-spawn pre-check. The probe runs BEFORE p.mu is taken (network
	// I/O under the mutex breaks the mutex-scope rule) and only when the spawn
	// command declares the endpoint port (see endpointProbeTarget). An endpoint
	// owned by another meept instance still looks busy here; that case is
	// handled by the PID-file adoption branch below, which returns before the
	// refusal.
	probeAddr, probeApplies := p.endpointProbeTarget()
	endpointBusy := probeApplies && endpointInUse(probeAddr)
	p.mu.Lock()
	defer p.mu.Unlock()
	// Check if already running via PID file
	if entry, err := p.readPIDFile(); err == nil && entry.PID > 0 {
		if p.isProcessRunning(entry.PID) {
			if entry.Token == p.instanceToken {
				// Same-instance re-Start: the live process carries THIS
				// boot's token (e.g. a health-driven restart of a runtime
				// we spawned earlier in this boot). Adopt as OWNED so
				// Stop() remains authorized.
				p.pid = entry.PID
				p.spawnedByUs = true
				return nil // Already running (ours)
			}
			// Cross-instance adoption (second daemon boot, test binary,
			// CLI process — anything sharing this run dir) or a legacy
			// tokenless pidfile: adopt as OBSERVED, NOT OWNED. Record the
			// PID so Start is a no-op and health checks can verify the
			// endpoint, but do NOT grant kill rights: Stop() skips
			// non-owned processes, so a foreign instance's StopAll can no
			// longer take down a runtime it never spawned.
			p.pid = entry.PID
			p.spawnedByUs = false
			slog.Info("adopted external runtime (observed, not owned)",
				"pid", entry.PID,
				"pid_file", p.pidFile,
				"legacy_format", entry.Token == "")
			return nil // Already running (foreign)
		}
		// Stale PID file
		os.Remove(p.pidFile)
	}

	// Validate spawn command
	if len(p.config.SpawnCommand) == 0 {
		return fmt.Errorf("no spawn command configured")
	}

	name := p.config.SpawnCommand[0]
	args := p.config.SpawnCommand[1:]

	// Refuse to spawn into an endpoint port this spawn command declares but
	// another process already serves. The child would fail to bind; for
	// script-based runtimes (mlx_lm) the process then survives as a loaded
	// model with no socket, and the periodic health check cannot see the
	// failure because the foreign listener answers it. Failing loudly here is
	// the only way an operator learns the port is taken.
	if endpointBusy {
		return fmt.Errorf("refusing to spawn %s: endpoint %s already has a listener "+
			"(a runtime from an earlier run, a hand-started server, or another "+
			"service on that port); stop that process or move this runtime to a "+
			"free port", name, probeAddr)
	}

	// Detach the runtime process from the caller's context. Callers pass
	// request-scoped contexts (e.g. the daemon's StartAll goroutine whose
	// ctx is cancelled the moment StartAll returns after WaitForHealthy);
	// binding exec.CommandContext to such a ctx SIGKILLs the freshly loaded
	// llama-server ~1s after it becomes healthy. The runtime's lifetime is
	// governed by explicit Stop()/StopAll and the health checker instead —
	// both of which SIGTERM/SIGKILL the process group on real shutdown.
	spawnCtx := context.WithoutCancel(ctx)

	// Supervisor resolution. A runtime spawned by the daemon runs under the
	// supervisor process (supervisor.go), which terminates it when the daemon
	// dies hard - macOS has no parent-death signal, so nothing else would.
	// Two conditions must both hold for the wrapped spawn:
	//   - the endpoint did not opt out (`supervise: false`, default true);
	//   - this executable carries the supervisor entry point, i.e. it is the
	//     daemon binary. A CLI or eval process spawns directly: its own exit is
	//     not the runtime's death.
	// Otherwise the direct spawn below runs, byte-identically to before.
	supervisorBin := ""
	if p.config.Supervised() {
		supervisorBin = supervisorBinary()
		if supervisorBin == "" {
			// Expected outside the daemon (the CLI, an eval harness): their own
			// exit is not the runtime's death, so they spawn directly.
			slog.Debug("runtime supervisor unavailable; spawning directly",
				"endpoint_key", p.config.EndpointKey)
		}
	}

	// deathPipe is the write end of the supervisor's parent-death pipe: this
	// process holding it open is what tells the supervisor to keep supervising.
	// It is closed when the supervisor exits, and by the kernel if this process
	// dies hard - which is the whole mechanism.
	var deathPipe *os.File
	if supervisorBin != "" {
		report, death, err := p.startSupervised(spawnCtx, stdout, stderr, supervisorBin)
		if err != nil {
			return err
		}
		deathPipe = death
		// The reported pid is the RUNTIME's, not the wrapper's: the PID file,
		// the sweep's command-line match and the ownership-token identity check
		// must all keep naming the process that holds the model and the port.
		pid, reportErr := readSupervisorReport(report)
		if reportErr != nil {
			// Never leave a wrapper behind: SIGTERM (not KILL) so the
			// supervisor takes its runtime down with it. Closing the death
			// pipe tells it the same thing.
			closeFileQuietly(deathPipe)
			if killErr := killProcessGroup(p.cmd, syscall.SIGTERM); killErr != nil {
				slog.Debug("runtime: best-effort stop after a failed spawn report", "error", killErr)
			}
			return fmt.Errorf("failed to spawn runtime: %w", reportErr)
		}
		p.pid = pid
	} else {
		p.cmd = exec.CommandContext(spawnCtx, name, args...)
		// SpawnEnv (empty for every llama/MLX config) replaces the child's
		// whole environment; empty keeps the inherited one.
		if len(p.config.SpawnEnv) > 0 {
			p.cmd.Env = p.config.SpawnEnv
		}
		p.cmd.Stdout = stdout
		p.cmd.Stderr = stderr
		// SpawnStdin (nil for every llama/MLX config) feeds the child's STDIN:
		// the voice child's start token arrives only this way. A read error
		// surfaces through the child's exit, not here.
		p.cmd.Stdin = p.config.SpawnStdin //nolint:mutexio // field read only here, before Wait
		p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

		if err := p.cmd.Start(); err != nil {
			return fmt.Errorf("failed to spawn runtime: %w", err)
		}

		p.pid = p.cmd.Process.Pid
	}

	// Write PID file (atomic; carries this instance's identity token).
	// The recorded pid is the runtime's in both paths: under the supervisor the
	// wrapper's pid is deliberately not recorded, so every consumer of this
	// file (AlreadyRunning, StopAsOperator identity, `meept runtime status`,
	// the orphan sweep's pid-file cleanup) still looks at the runtime.
	if err := p.writePIDFile(pidfileEntry{PID: p.pid, Token: p.instanceToken}); err != nil {
		// Best-effort stop: the spawn is being abandoned. SIGTERM rather
		// than SIGKILL so a supervisor can take its runtime down with it;
		// either way the wait goroutine reaps the wrapper.
		closeFileQuietly(deathPipe)
		if killErr := killProcessGroup(p.cmd, syscall.SIGTERM); killErr != nil {
			slog.Debug("runtime: best-effort stop after a failed PID-file write", "error", killErr)
		}
		return fmt.Errorf("failed to write PID file: %w", err)
	}

	// Apply the ownership flag ONLY now that a real, live child of ours exists
	// and its PID file is on disk. Setting it earlier (before the "no spawn
	// command" error and the duplicate-spawn refusal) left a REFUSED spawn
	// owning the endpoint: spawnedByUs=true with cmd==nil is exactly the state
	// that makes the next Stop take the PID-file recovery branch, so a daemon
	// that refused to spawn onto an occupied port would claim kill rights on
	// whatever later serves that endpoint.
	p.spawnedByUs = true

	// Durable spawn record: written beside the PID file so the startup orphan
	// sweep can still match this runtime after the config drifts (unmounted
	// model volume, renamed provider) — exactly when a leak would otherwise be
	// unreapable. Best-effort: a record failure must not fail the spawn.
	if p.pidFile != "" {
		recErr := WriteSpawnRecord(SpawnRecord{
			EndpointKey: p.config.EndpointKey,
			PIDFile:     p.pidFile,
			Argv:        p.config.SpawnCommand,
			AutoStop:    p.config.AutoStop,
			PID:         p.pid,
		})
		if recErr != nil {
			slog.Warn("spawn record: write failed; the orphan sweep will rely on the config",
				"pid", p.pid, "pid_file", p.pidFile, "error", recErr)
		}
	}

	// Start a goroutine to wait for the process to exit and prevent zombies.
	// This is necessary because Setpgid=true creates a new process group,
	// and without waiting, exited processes become defunct (zombies).
	waitCmd := p.cmd
	waitPID := p.pid
	p.waitDone = make(chan error, 1)
	go func() {
		err := waitCmd.Wait() //nolint:mutexio // Wait runs BEFORE Lock; no I/O under mutex
		p.waitDone <- err
		p.mu.Lock()
		// Only clear the shared handle when it still refers to THIS child: a
		// health-driven restart may already have spawned a fresh command.
		if p.cmd == waitCmd {
			p.pid = 0
			p.cmd = nil
		}
		p.mu.Unlock()
		// The runtime exited on its own: leave no stale PID file/record behind
		// for a later Stop's recovery branch to misread (audit finding F97). A
		// restart that already rewrote them for a new pid is untouched.
		p.clearStalePIDFilesForPid(waitPID)
		// The supervisor is gone (it exits when its runtime exits, and the
		// kernel closes the pipe on a hard death), so the parent-death pipe
		// has no reader left to release with.
		closeFileQuietly(deathPipe)
		if err != nil {
			slog.Warn("runtime process wait returned error", "error", err)
		}
	}()

	return nil
}

// ErrRuntimeNotOwned reports that Stop refused to stop a runtime this instance
// did not spawn: the PID file names a runtime another meept process owns, which
// this instance may have adopted as observed-not-owned. Operator surfaces that
// deliberately stop it anyway (the `meept runtime stop` CLI) must use
// StopAsOperator instead of ignoring this error — reporting "stopped" while the
// process keeps running and holding the endpoint port is a false success.
var ErrRuntimeNotOwned = errors.New("runtime not owned by this instance")

// Stop gracefully terminates the runtime process.
// Non-owners are refused with ErrRuntimeNotOwned: a RuntimeProcess that neither
// spawned nor owned-adopted the runtime (e.g. the LLM stack constructed inside a
// short-lived CLI or eval subprocess, or an instance that adopted a foreign
// instance's runtime as observed-not-owned) must not kill the daemon's healthy
// llama-server through the shared PID file.
func (p *RuntimeProcess) Stop(ctx context.Context) error {
	return p.stopProcess(ctx, false)
}

// StopAsOperator stops the runtime recorded in this process's PID file even when
// this instance did not spawn it. Use it only for an explicit operator request:
// the error message on the refusal path tells the operator the runtime is owned
// by another meept process, and the automatic LLM-stack paths (StopAll, health
// restart) must keep using Stop so a short-lived CLI or eval process can never
// take down the daemon's runtime.
//
// Stays a no-op when there is nothing to stop (no live process behind the PID
// file), matching Stop.
func (p *RuntimeProcess) StopAsOperator(ctx context.Context) error {
	return p.stopProcess(ctx, true)
}

func (p *RuntimeProcess) stopProcess(ctx context.Context, asOperator bool) error {
	p.mu.Lock()
	if !asOperator && !p.spawnedByUs {
		p.mu.Unlock()
		return ErrRuntimeNotOwned
	}
	if p.cmd == nil || p.cmd.Process == nil {
		// Recover the handle from the PID file. The file is per-endpoint in the
		// shared run dir and OUTLIVES the process that wrote it, so it is only a
		// safe handle when it names something we can verify is OUR runtime.
		entry, err := p.readPIDFile()
		if err != nil || entry.PID <= 0 {
			p.mu.Unlock()
			return nil // Not running
		}
		// A pid file carrying a FOREIGN instance token was written by another
		// meept process (a second daemon, `meept runtime start`, an eval harness
		// sharing the run dir). The automatic paths — StopAll at daemon shutdown,
		// the health-driven restart — must not signal it: that is exactly the
		// cross-instance kill the ownership guard exists to prevent. An explicit
		// operator stop is the ONE caller allowed to address a foreign instance's
		// runtime (that is what `meept runtime stop` does), and it is still
		// identity-checked below.
		if entry.Token != "" && entry.Token != p.instanceToken && !asOperator {
			p.mu.Unlock()
			return ErrRuntimeNotOwned
		}
		// Identity check for EVERY caller, automatic (Stop/StopAll) and operator
		// alike — the automatic path used to signal whatever pid the file named
		// (audit finding F12). The pid may have been reused since our child died.
		status, verifyErr := p.classifyRecoveredPID(entry.PID)
		switch status {
		case recoveredPIDAbsent:
			// The pid is not in the process table (a scan that SUCCEEDED and
			// did not list it): nothing to signal. Drop the stale file so the
			// next Start spawns fresh instead of adopting a dead pid.
			p.mu.Unlock()
			p.clearPIDFileAndRecord()
			return nil
		case recoveredPIDScanFailed:
			// Fail closed (audit finding F79): a failed scan proves nothing
			// about the pid, and treating it as absent returned success while
			// deleting the PID file AND the durable record — destroying the
			// handles of a runtime that was still live and serving, so every
			// later stop surface reported "not running". Keep every handle and
			// surface the failure: only a successful scan may conclude
			// "nothing to signal".
			p.mu.Unlock()
			slog.Warn("runtime stop: process scan unavailable; keeping the PID file and record",
				"pid", entry.PID, "pid_file", p.pidFile, "error", verifyErr)
			return verifyErr
		case recoveredPIDForeign:
			p.mu.Unlock()
			if asOperator {
				return verifyErr
			}
			slog.Warn("runtime stop: refusing to signal a pid that is not this runtime",
				"pid", entry.PID, "pid_file", p.pidFile, "error", verifyErr)
			return ErrRuntimeNotOwned
		case recoveredPIDUnverifiable:
			// Fail closed (audit finding F16): with neither a durable spawn
			// record nor a configured spawn command there is nothing to compare,
			// so signalling would be a blind kill. Leave the file for a caller
			// that can supply an identity.
			p.mu.Unlock()
			if asOperator {
				return verifyErr
			}
			slog.Warn("runtime stop: refusing to signal a pid with no verifiable identity",
				"pid", entry.PID, "pid_file", p.pidFile, "error", verifyErr)
			return ErrRuntimeNotOwned
		}
		proc, err := os.FindProcess(entry.PID)
		if err != nil {
			p.mu.Unlock()
			return nil
		}
		p.cmd = &exec.Cmd{}
		p.cmd.Process = proc
	}

	// Snapshot the fields we need after releasing the lock. pid is the
	// RUNTIME's pid: under a supervised spawn p.cmd is the supervisor
	// wrapper while p.pid names the process that holds the model and the
	// port (see Start). supervised marks that split; a direct spawn and a
	// PID-file recovery both have cmd.Process.Pid == pid.
	cmd := p.cmd
	waitDone := p.waitDone
	pid := p.pid
	supervised := cmd != nil && cmd.Process != nil && pid > 0 && cmd.Process.Pid != pid
	fromPIDFile := cmd != nil && cmd.Process != nil && pid == 0 // recovered from PID file, no Wait goroutine
	p.mu.Unlock()

	// Send SIGTERM to the entire process group for a clean shutdown.
	// Setpgid=true in Start() isolates the child; killing the group
	// ensures no grandchild survives the daemon's death.
	//
	// Under a supervised spawn the runtime leads its OWN process group
	// (the supervisor gives it one, supervisor.go), while p.cmd is the
	// wrapper. The group signal must therefore target the runtime's pid,
	// not the wrapper's: a group kill on the wrapper can never reach a
	// runtime in a different group. The wrapper itself needs no signal
	// here — it exits as soon as its runtime exits (and it forwards this
	// SIGTERM to the runtime anyway), so it will die with the runtime.
	killTarget := cmd
	if supervised {
		killTarget = &exec.Cmd{Process: &os.Process{Pid: pid}}
	}
	if err := killProcessGroup(killTarget, syscall.SIGTERM); err != nil {
		// Already dead — verified before the handles are dropped.
		p.clearPIDFileAndRecordIfDead(pid)
		return nil
	}

	// Wait for process to exit (outside the lock — Wait blocks).
	if fromPIDFile || waitDone == nil {
		// No Wait() goroutine (recovered from PID file). Poll until
		// the process exits or the context expires.
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				// Best-effort kill + cleanup on cancellation: a Kill error
				// after ctx.Done cannot be surfaced to a caller that has
				// already given up, and the returned nil IS the signal.
				_ = killProcessGroup(killTarget, syscall.SIGKILL)
				p.clearPIDFileAndRecordIfDead(pid) // ctx already cancelled; nothing to report to
				return nil
			case <-ticker.C:
				if !p.isProcessRunning(killTarget.Process.Pid) {
					p.clearPIDFileAndRecord() // process already exited; stale file removal is best-effort
					return nil
				}
			}
		}
	}

	select {
	case <-ctx.Done():
		// Force-kill on context cancellation. Target the RUNTIME's own
		// process group (audit finding F23): under the supervisor,
		// cmd points at the wrapper while the reported pid in the PID
		// file is the runtime, which leads its own group — killing the
		// wrapper's group never reaches it.
		_ = killProcessGroup(killTarget, syscall.SIGKILL)
	case <-waitDone:
	}

	// Terminal cleanup — but only when the runtime pid is verifiably dead
	// (audit finding F23). Under the supervisor, waitDone fires when the
	// WRAPPER exits, which happens both when the runtime is dead AND when
	// the wrapper was killed while the runtime keeps serving; and a ctx
	// cancellation above raced a health-driven restart that may already
	// have rewritten the handles for a fresh runtime. Mirror the sweep's
	// pid re-validation discipline: clear the handles only if the recorded
	// runtime pid is really gone and the PID file still names it.
	p.clearPIDFileAndRecordIfDead(pid)
	return nil
}

// clearPIDFileAndRecordIfDead removes the PID file and durable spawn record
// only when the given runtime pid is verifiably gone AND the PID file (when it
// still exists) still names that pid. A live runtime keeps its handles — the
// next Stop must still be able to find and stop it — and a PID file rewritten
// for a replacement runtime (a health-driven restart) is never touched. The
// re-validation mirrors the sweep's discipline (ReapRuntimeProcesses reports a
// pid gone only after the process table confirms it).
func (p *RuntimeProcess) clearPIDFileAndRecordIfDead(pid int) {
	if pid <= 0 {
		return
	}
	if p.isProcessRunning(pid) {
		slog.Warn("runtime stop: keeping the PID file and record; the runtime pid is still alive",
			"pid", pid, "pid_file", p.pidFile)
		return
	}
	if entry, err := p.readPIDFile(); err == nil && entry.PID != pid {
		// A replacement runtime was installed; its handles are not ours.
		return
	}
	p.clearPIDFileAndRecord()
}

// clearPIDFileAndRecord removes the runtime's PID file and its durable spawn
// record. Called where the process is known gone, or where the daemon has given
// up waiting: leaving the record behind would make the orphan sweep chase a pid
// that no longer exists.
func (p *RuntimeProcess) clearPIDFileAndRecord() {
	if p.pidFile == "" {
		return
	}
	if err := os.Remove(p.pidFile); err != nil && !os.IsNotExist(err) {
		slog.Debug("runtime pid file removal failed", "pid_file", p.pidFile, "error", err)
	}
	RemoveSpawnRecord(p.pidFile)
}

// recoveredPIDStatus classifies the process named by a runtime PID file when
// this instance holds no live handle on it (p.cmd == nil). The PID file outlives
// the process that wrote it, so its pid can have been reused or the file can
// have been rewritten by another instance.
type recoveredPIDStatus int

const (
	// recoveredPIDVerified: the pid is in the process table and runs this
	// runtime's command line — safe to signal.
	recoveredPIDVerified recoveredPIDStatus = iota
	// recoveredPIDAbsent: the pid is not in the process table (or the scan
	// failed): nothing to signal.
	recoveredPIDAbsent
	// recoveredPIDForeign: the pid is in the process table but runs a different
	// command line (a reused pid): must not be signalled.
	recoveredPIDForeign
	// recoveredPIDUnverifiable: no durable spawn record and no configured spawn
	// command, so identity cannot be compared: fail closed.
	recoveredPIDUnverifiable
	// recoveredPIDScanFailed: the process-table scan itself FAILED, so whether
	// the pid is alive is unknown. Deliberately distinct from
	// recoveredPIDAbsent — "absent" is a successful scan's conclusion (nothing
	// to signal, so the stale handles may be cleared) while this verdict must
	// never clear anything (audit finding F79).
	recoveredPIDScanFailed
)

// classifyRecoveredPID decides whether the pid named by the runtime PID file may
// be signalled. Identity comes from the durable spawn record when one exists,
// otherwise from the config's spawn command; when NEITHER is available it fails
// CLOSED (recoveredPIDUnverifiable) rather than signalling a pid it cannot
// identify — a pid file from a build older than the durable records, or whose
// record write failed, is exactly the stale-handle case the guard exists for.
//
// A FAILED process-table scan is UNVERIFIABLE, never "absent" (audit finding
// F79): the caller's absent branch returns success and deletes the PID file and
// the durable record, so a transient `ps` failure used to strip the handles off
// a runtime that was still live and serving — leaving `meept runtime stop`
// reporting "not running" and the sweep able to match only by config. Only a
// SCAN THAT SUCCEEDED may conclude there is nothing to signal.
func (p *RuntimeProcess) classifyRecoveredPID(pid int) (recoveredPIDStatus, error) {
	procs, err := p.runtimeProcesses()
	if err != nil {
		return recoveredPIDScanFailed, fmt.Errorf("cannot verify pid %d: process scan unavailable, keeping its handles: %w", pid, err)
	}
	var found *RuntimeProcInfo
	for i := range procs {
		if procs[i].PID == pid {
			found = &procs[i]
			break
		}
	}
	if found == nil {
		return recoveredPIDAbsent, nil // not in the process table: nothing to signal
	}
	want := p.identityWanted()
	if len(want) == 0 {
		return recoveredPIDUnverifiable, fmt.Errorf("cannot verify pid %d identity: no durable spawn record and no configured spawn command, refusing to signal it", pid)
	}
	if !matchesSpawnCommand(found.Command, want) {
		return recoveredPIDForeign, fmt.Errorf("pid %d runs %q, not this runtime's %q: refusing to signal it (the pid file may name a reused pid)",
			pid, found.Command, strings.Join(want, " "))
	}
	return recoveredPIDVerified, nil
}

// identityWanted returns the command line this instance expects the runtime to
// be running: the durable spawn record's argv when one exists (it records the
// exact spawn even after the config drifts), otherwise the configured spawn
// command. Empty means identity cannot be established.
func (p *RuntimeProcess) identityWanted() []string {
	if rec, err := ReadSpawnRecord(p.pidFile); err == nil && len(rec.Argv) > 0 {
		return rec.Argv
	}
	if p.config != nil {
		return p.config.SpawnCommand
	}
	return nil
}

// PID returns the process ID.
func (p *RuntimeProcess) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pid
}

// Snapshot returns the process id and its liveness as ONE consistent
// observation: the pid is taken under the lock and the liveness probe is run
// against THAT pid, so a caller can never pair a "running" verdict with a pid
// from a different instant. The pid is zeroed by the exit path (the wait
// goroutine), so two independent reads — IsRunning() then PID() — can report
// running=true with pid=0 when the child dies between them: a status surface
// then advertises a live runtime with no pid to stop. Deriving both fields
// from one snapshot makes "running" imply a usable, non-zero pid.
//
// The probe runs OUTSIDE p.mu (it shells out to the process table), mirroring
// IsRunning.
func (p *RuntimeProcess) Snapshot() (pid int, running bool) {
	p.mu.Lock()
	pid = p.pid
	p.mu.Unlock()
	if pid == 0 {
		return 0, false
	}
	return pid, p.isProcessRunning(pid)
}

// IsRunning checks if the process is still alive.
func (p *RuntimeProcess) IsRunning() bool {
	_, running := p.Snapshot()
	return running
}

// clearStalePIDFilesForPid removes the runtime's PID file and its durable spawn
// record, but ONLY when the PID file still names pid — the process that just
// exited. A health-driven restart may already have rewritten both for a fresh
// runtime (a different pid), and removing them then would orphan the new
// runtime's handle. Called from the wait goroutine's exit path so a runtime
// that exits unexpectedly leaves no stale handle for a later Stop's
// PID-file recovery branch to misread (audit finding F97: the helper meant to
// express this cleanup, StalePIDRemoval, had no production caller).
//
// Two guards keep this from destroying the handles of a runtime that is still
// live (audit finding F78):
//   - the pid must be verifiably gone. Under the supervisor the process this
//     goroutine waited on is the WRAPPER while the recorded pid is the
//     runtime's, so a wrapper killed hard (SIGKILL) with a runtime that keeps
//     serving would otherwise delete the only handle a later stop has; the same
//     applies to a runtime that outlives a grace window. With the file gone
//     `meept runtime stop` reported "not running" for a live runtime holding
//     the endpoint port.
//   - compare + remove runs under the endpoint start lock, so a concurrent
//     Start that just rewrote both files for a FRESH runtime cannot have them
//     deleted: the pid comparison alone cannot tell "my child exited" from "the
//     manager already restarted" in that window. A lock held by another process
//     means a start is in flight — the starter owns those files now.
func (p *RuntimeProcess) clearStalePIDFilesForPid(pid int) {
	if p.pidFile == "" || pid <= 0 {
		return
	}
	if processAlive(pid) {
		return
	}
	unlock, locked := tryAcquireStartLock(p.pidFile)
	if !locked {
		slog.Debug("runtime exit path: start lock busy; keeping pid file and record",
			"pid", pid, "pid_file", p.pidFile)
		return
	}
	defer unlock()
	if entry, err := p.readPIDFile(); err != nil || entry.PID != pid {
		return
	}
	if rmErr := os.Remove(p.pidFile); rmErr != nil && !os.IsNotExist(rmErr) {
		slog.Debug("runtime pid file removal failed", "pid_file", p.pidFile, "error", rmErr)
	}
	RemoveSpawnRecord(p.pidFile)
}

func (p *RuntimeProcess) isProcessRunning(pid int) bool {
	if p.aliveProbe != nil {
		return p.aliveProbe(pid)
	}
	return processAlive(pid)
}

// killProcessGroup sends a signal to the process group of cmd.
// Falls back to killing just the leader if getpgid fails.
func killProcessGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return fmt.Errorf("no process")
	}
	return killProcessGroupPID(cmd.Process.Pid, sig)
}

// killProcessGroupPID sends a signal to the process group led by pid, but only
// when pid actually leads that group. A target that is not its own group leader
// (a hand-started server whose shell is gone, a process in a shared group) is
// signalled alone: killing the group would reach processes that are not ours.
// The daemon's own runtimes are spawned with Setpgid, so they are leaders and
// keep the group behaviour (no grandchild outlives the runtime).
func killProcessGroupPID(pid int, sig syscall.Signal) error {
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid != pid {
		// Fallback: kill leader only
		return syscall.Kill(pid, sig)
	}
	return syscall.Kill(-pgid, sig)
}

func (p *RuntimeProcess) writePIDFile(entry pidfileEntry) error {
	dir := filepath.Dir(p.pidFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	// Atomic write: never let a concurrent reader (AlreadyRunning, another
	// instance adopting) observe a torn or half-written pidfile.
	tmp, err := os.CreateTemp(dir, filepath.Base(p.pidFile)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename below has succeeded
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, p.pidFile)
}

func (p *RuntimeProcess) readPIDFile() (pidfileEntry, error) {
	data, err := os.ReadFile(p.pidFile)
	if err != nil {
		return pidfileEntry{}, err
	}
	return parsePIDFile(data)
}

// parsePIDFile accepts both the current JSON pidfile format and the legacy
// bare-decimal-integer format. Legacy entries carry no token: adoption of
// the process they name is downgraded to observed-not-owned.
func parsePIDFile(data []byte) (pidfileEntry, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return pidfileEntry{}, fmt.Errorf("empty pidfile")
	}
	var entry pidfileEntry
	if trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &entry); err != nil {
			return pidfileEntry{}, fmt.Errorf("invalid pidfile JSON: %w", err)
		}
	} else {
		pid, err := strconv.Atoi(string(trimmed))
		if err != nil {
			return pidfileEntry{}, fmt.Errorf("invalid pidfile (neither JSON nor integer): %w", err)
		}
		entry.PID = pid
	}
	if entry.PID <= 0 {
		return pidfileEntry{}, fmt.Errorf("invalid pid %d in pidfile", entry.PID)
	}
	return entry, nil
}
