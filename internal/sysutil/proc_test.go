package sysutil

import (
	"os"
	"os/exec"
	"testing"
)

// withPSStat swaps the process-table probe for the duration of a test.
func withPSStat(t *testing.T, fn func(pid int) ([]byte, error)) {
	t.Helper()
	prev := psStatRun
	psStatRun = fn
	t.Cleanup(func() { psStatRun = prev })
}

// TestPIDAlive_TableProbeCouldNotRunIsNotDeath pins the distinction between
// "ps ran and found no row" (dead) and "ps could not be executed at all"
// (unknown — defer to the signal probe). Conflating them let a fork/exec
// failure under host pressure read a LIVE runtime as dead, which stalls the
// health checker for as long as the pressure lasts (every tick re-fails) and
// can trigger a spurious restart.
func TestPIDAlive_TableProbeCouldNotRunIsNotDeath(t *testing.T) {
	self := os.Getpid()

	t.Run("ps could not be started", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) {
			// What fork/exec failure looks like: no ExitError, so ps never ran.
			return nil, &os.PathError{Op: "fork/exec", Path: "/bin/ps", Err: os.ErrPermission}
		})
		if !PIDAlive(self) {
			t.Fatal("an unanswerable process-table probe reported a live pid as dead")
		}
	})

	t.Run("ps ran and found no row", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) {
			return nil, &exec.ExitError{ProcessState: &os.ProcessState{}}
		})
		if PIDAlive(self) {
			t.Fatal("a non-zero ps exit (no row for the pid) must report dead")
		}
	})

	t.Run("ps printed no state row", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) { return []byte(""), nil })
		if PIDAlive(self) {
			t.Fatal("an empty state row must report dead")
		}
	})

	t.Run("zombie state", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) { return []byte("Z\n"), nil })
		if PIDAlive(self) {
			t.Fatal("a Z state must report dead (issue #267)")
		}
	})

	t.Run("live state", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) { return []byte("S+\n"), nil })
		if !PIDAlive(self) {
			t.Fatal("a live state must report alive")
		}
	})

	t.Run("non-positive pid", func(t *testing.T) {
		withPSStat(t, func(int) ([]byte, error) { return []byte("S\n"), nil })
		if PIDAlive(0) || PIDAlive(-1) {
			t.Fatal("non-positive pids are never alive")
		}
	})
}
