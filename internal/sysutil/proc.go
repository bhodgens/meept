// Package sysutil provides small, dependency-free OS process utilities
// shared across meept packages.
//
// The liveness probes here are ZOMBIE-AWARE (issue #267): a bare
// Signal(0)/kill(0) probe SUCCEEDS on an unreaped zombie child of this
// process, so a bare probe loop reads a dead-but-unreaped child (refuse-boot
// death, SIGKILL, SIGTERM-during-teardown) as alive for the whole poll
// deadline. PIDAlive pairs the signal probe with a process-table zombie
// check (`ps -o stat= -p PID`, state prefix Z) and treats a zombie as dead.
package sysutil

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// psStatRun reads the process-table state for pid (`ps -o stat= -p <pid>`).
// A var so tests can drive both failure classes without a real process table.
var psStatRun = func(pid int) ([]byte, error) {
	return exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
}

// PIDAlive reports whether pid runs as a LIVE (non-zombie) process, and
// ProcessAlive is its *os.Process twin. Both pair the classic
// Signal(syscall.Signal(0)) probe with a process-table zombie check:
// Signal(0) also SUCCEEDS on a zombie — a child this process spawned but
// nobody has Wait()ed yet — so a bare Signal(0) check misreads a
// dead-but-unreaped child as alive (issue #267). A zombie is dead: its
// parent reaps it asynchronously. The ps state probe is the portable zombie
// signal (procfs-free, works on macOS and Linux).
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	// The signal probe answers "does the pid exist" on non-children of this
	// process too; the ps zombie check below is what actually rejects the
	// dead-but-unreaped case. Both must agree for "alive".
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if err := proc.Signal(syscall.Signal(0)); err != nil {
		return false // signal 0 failed: the pid is gone
	}
	out, err := psStatRun(pid)
	if err != nil {
		// Two different failures hide in this error, and conflating them
		// reports live runtimes as dead:
		//
		//   - ps RAN and exited non-zero: no row for this pid, so the pid is
		//     gone. That is an *exec.ExitError.
		//   - ps could not be STARTED at all (fork/exec failure under
		//     process-table or memory pressure returns EAGAIN/ENOMEM before
		//     ps runs). That says nothing about the pid, and the caller may
		//     be a per-tick liveness probe: the health checker calls this
		//     every HealthInterval, so one unanswerable probe must not flip a
		//     live runtime to "dead" — that misread stalls health waits for
		//     as long as the pressure lasts and can trigger restarts.
		//
		// The signal probe above already established that the pid exists, so
		// an unanswerable table probe defers to it.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return false // ps ran: no such pid
		}
		return true // could not ask the question; trust the signal probe
	}
	stat := strings.TrimSpace(string(out))
	if stat == "" {
		// ps succeeded but printed no state row: same meaning as a non-zero
		// exit — the pid is not in the table.
		return false
	}
	// Z (zombie) prefix = dead, awaiting reaping by its parent.
	// A leading +/+/- (foreground/session) still prefixes live states.
	return !strings.HasPrefix(stat, "Z")
}

// ProcessAlive is PIDAlive for a cmd.Process handle (see PIDAlive).
func ProcessAlive(p *os.Process) bool {
	if p == nil {
		return false
	}
	return PIDAlive(p.Pid)
}
