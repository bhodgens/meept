package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bhodgens/meept/internal/sysutil"
)

// DaemonController provides daemon lifecycle control.
type DaemonController interface {
	IsRunning() bool
	PID() int
	Uptime() time.Duration
	Restart(ctx context.Context) error
}

// DaemonStatus contains daemon status information.
type DaemonStatus struct {
	Status          string  `json:"status"`
	PID             int     `json:"pid,omitempty"`
	UptimeSeconds   float64 `json:"uptime_seconds,omitempty"`
	Model           string  `json:"model,omitempty"`
	TokensUsed      int     `json:"tokens_used"`
	TokensRemaining int     `json:"tokens_remaining"`
	// HourlyTokenLimit and DailyTokenLimit are the configured token caps; 0
	// means the budget is disabled (unlimited) and no percentage applies.
	HourlyTokenLimit int            `json:"hourly_token_limit"`
	DailyTokenLimit  int            `json:"daily_token_limit"`
	BudgetUsed       float64        `json:"budget_used"`
	BudgetRemaining  float64        `json:"budget_remaining"`
	Methods          int            `json:"registered_methods"`
	BusSubscribers   int            `json:"bus_subscribers"`
	Runtimes         map[string]any `json:"runtimes,omitempty"`
}

// DaemonService handles daemon lifecycle operations.
type DaemonService struct {
	pidFile    string
	stateDir   string
	binPath    string
	controller DaemonController
}

// NewDaemonService creates a daemon service.
func NewDaemonService(pidFile, stateDir, binPath string, controller DaemonController) *DaemonService {
	return &DaemonService{
		pidFile:    pidFile,
		stateDir:   stateDir,
		binPath:    binPath,
		controller: controller,
	}
}

// Status returns the current daemon status.
func (s *DaemonService) Status(ctx context.Context) (*DaemonStatus, error) {
	status := &DaemonStatus{
		Status: "stopped",
		PID:    0,
	}

	// Check if running via controller
	if s.controller != nil && s.controller.IsRunning() {
		status.Status = "running"
		status.PID = s.controller.PID()
		status.UptimeSeconds = s.controller.Uptime().Seconds()
	} else {
		// Fallback: check PID file
		if s.pidFile != "" {
			pidData, err := os.ReadFile(s.pidFile)
			if err == nil {
				pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
				if err == nil {
					// Check if process is running
					// Zombie-aware (issue #267): Signal(0) also succeeds on
					// an unreaped zombie.
					proc, err := os.FindProcess(pid)
					if err == nil && proc.Signal(syscall.Signal(0)) == nil && sysutil.PIDAlive(pid) {
						status.Status = "running"
						status.PID = pid
						// Can't get uptime without controller, but we know it's running
					}
				}
			}
		}
	}

	// Basic PID/uptime status. Richer detail (model, methods, budget) is
	// available through the daemon RPC handler which queries components directly.
	return status, nil
}

// Start starts the daemon in the background.
func (s *DaemonService) Start(ctx context.Context) error {
	if s.controller != nil && s.controller.IsRunning() {
		return fmt.Errorf("daemon is already running")
	}

	// Check PID file for existing daemon
	if s.pidFile != "" {
		if pidData, err := os.ReadFile(s.pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(pidData))); err == nil {
				// Zombie-aware (issue #267): Signal(0) also succeeds on an
				// unreaped zombie of a previously-killed daemon.
				proc, err := os.FindProcess(pid)
				if err == nil && proc.Signal(syscall.Signal(0)) == nil && sysutil.PIDAlive(pid) {
					return fmt.Errorf("daemon already running (PID %d)", pid)
				}
			}
		}
	}

	// Find daemon binary
	daemonBin := s.binPath
	if daemonBin == "" {
		var err error
		daemonBin, err = exec.LookPath("meept-daemon")
		if err != nil {
			// Check common locations
			candidates := []string{
				"./bin/meept-daemon",
				filepath.Join(s.stateDir, "bin", "meept-daemon"),
			}
			for _, candidate := range candidates {
				if _, err := os.Stat(candidate); err == nil {
					daemonBin = candidate
					break
				}
			}
		}
		if daemonBin == "" {
			return fmt.Errorf("meept-daemon binary not found")
		}
	}

	// Start daemon with -f (foreground) flag, detached
	daemonArgs := []string{"-f"}
	if s.stateDir != "" {
		daemonArgs = append([]string{"-d", s.stateDir}, daemonArgs...)
	}

	cmd := newDaemonStartCmd(daemonBin, daemonArgs)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true, // Detach from terminal
	}

	// Redirect output to log file
	logFile := filepath.Join(s.stateDir, "meept.log")
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open log file: %w", err)
	}
	cmd.Stdout = f
	cmd.Stderr = f
	defer f.Close()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start daemon: %w", err)
	}

	// Wait briefly to check if it started successfully, but respect a
	// cancelled context so the caller can abort the startup check.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}

	// Check if process is still running (zombie-aware, issue #267: the
	// spawned daemon is a child of this process — Signal(0) succeeds on its
	// unreaped zombie after a refuse-boot death).
	if !sysutil.ProcessAlive(cmd.Process) {
		return fmt.Errorf("daemon failed to start: process exited within 200ms")
	}

	return nil
}

// newDaemonStartCmd builds the detached command that launches the daemon
// binary.
//
// The daemon expands the ${VAR} provider credentials its config references
// (models.json5 `"apiKey"`, e.g. `${GALA_API_KEY}`), so it must receive THIS
// process's environment. The environment is passed explicitly instead of
// relying on exec's implicit inheritance: with a nil Env the credentials
// survive only as a side effect of the spawn call site, and any path that
// routes the spawn through a rebuilt environment starts a daemon whose first
// cloud call fails `HTTP 401: Token not provided` (starting itself looks
// healthy — the log carries `has_api_key=false`). The regression test
// (daemon_service_env_test.go) fails if Env stops being set. Values are never
// logged or printed; diagnostics assert variable NAMES only.
func newDaemonStartCmd(bin string, args []string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Env = os.Environ()
	return cmd
}

// Stop stops the running daemon.
func (s *DaemonService) Stop(ctx context.Context) error {
	var pid int

	// Try controller first
	if s.controller != nil && s.controller.IsRunning() {
		pid = s.controller.PID()
	} else if s.pidFile != "" {
		// Read PID file
		pidData, err := os.ReadFile(s.pidFile)
		if err != nil {
			return fmt.Errorf("%w (no PID file)", ErrDaemonNotRunning)
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(pidData)))
		if err != nil {
			return fmt.Errorf("invalid PID file")
		}
	} else {
		return ErrDaemonNotRunning
	}

	// Find and stop process
	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("failed to find process: %w", err)
	}

	// Send SIGTERM
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("failed to send SIGTERM: %w", err)
	}

	// Wait for process to exit
	timeout := 10 * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// Force kill
			_ = proc.Signal(syscall.SIGKILL)
			return nil
		case <-ticker.C:
			// Zombie-aware (issue #267): Signal(0) succeeds on an unreaped
			// zombie child, so a bare probe would wait the full deadline on
			// a dead daemon.
			if !sysutil.ProcessAlive(proc) {
				// Process exited
				return nil
			}
		}
	}
}

// Restart restarts the daemon.
func (s *DaemonService) Restart(ctx context.Context) error {
	if s.controller != nil {
		return s.controller.Restart(ctx)
	}

	// Manual restart
	if err := s.Stop(ctx); err != nil && !errors.Is(err, ErrDaemonNotRunning) {
		return err
	}

	// Wait for cleanup
	select {
	case <-time.After(500 * time.Millisecond):
	case <-ctx.Done():
		return ctx.Err()
	}

	return s.Start(ctx)
}
