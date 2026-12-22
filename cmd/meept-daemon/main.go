// Command meept-daemon runs the Meept daemon server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	_ "modernc.org/sqlite" // Ensure sqlite driver is registered for side effects
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/bhodgens/meept/internal/sysutil"
	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/version"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/daemon"
)

var (

	// Flags
	configPath string
	socketPath string
	stateDir   string
	debug      bool
)

func main() {
	// Supervisor mode: the daemon binary is re-executed as the supervisor of a
	// spawned runtime (see supervisor_main.go). Handled before cobra so the
	// runtime's argv after `--` is never parsed as daemon flags.
	if code, handled := runSupervisorMode(os.Args[1:]); handled {
		os.Exit(code)
	}

	rootCmd := &cobra.Command{
		Use:   "meept-daemon",
		Short: "Meept daemon server",
		Long:  "The Meept daemon provides the core message bus, RPC server, and component registry.",
		RunE:  runDaemon,
	}

	homeDir, _ := os.UserHomeDir()
	defaultStateDir := filepath.Join(homeDir, ".meept")

	rootCmd.Flags().StringVarP(&configPath, "config", "c", "", "Config file path (default: ~/.meept/meept.toml)")
	rootCmd.Flags().StringVarP(&socketPath, "socket", "s", "", "Unix socket path (default: ~/.meept/meept.sock)")
	rootCmd.Flags().StringVarP(&stateDir, "state-dir", "d", defaultStateDir, "State directory")
	rootCmd.Flags().BoolVar(&debug, "debug", false, "Enable debug logging")
	// -f is accepted for backward compatibility with existing launchd plists.
	// The daemon always runs in the foreground (daemon.Run() blocks).
	var foreground bool
	rootCmd.Flags().BoolVarP(&foreground, "foreground", "f", false, "Run in foreground (default, no-op)")

	// Version command
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version",
		Run: func(cmd *cobra.Command, args []string) {
			slog.Info("meept-daemon version", "version", version.String())
		},
	})

	// Status command
	rootCmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Check daemon status",
		RunE:  checkStatus,
	})

	// Service management subcommand (uses kardianos/service)
	serviceCmd := &cobra.Command{
		Use:   "service",
		Short: "Manage system service (install/uninstall/start/stop/status)",
	}
	serviceCmd.AddCommand(
		&cobra.Command{
			Use:   "install",
			Short: "Install daemon as a system service",
			RunE:  runServiceInstall,
		},
		&cobra.Command{
			Use:   "uninstall",
			Short: "Uninstall the system service",
			RunE:  runServiceUninstall,
		},
		&cobra.Command{
			Use:   "start",
			Short: "Start the system service",
			RunE:  runServiceStart,
		},
		&cobra.Command{
			Use:   "stop",
			Short: "Stop the system service",
			RunE:  runServiceStop,
		},
		&cobra.Command{
			Use:   "status",
			Short: "Query system service status",
			RunE:  runServiceStatus,
		},
	)
	rootCmd.AddCommand(serviceCmd)

	// Set up error handling to suppress usage for config errors
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "\n")
		// Config errors should not print usage, just the error message
		if _, ok := errors.AsType[configError](err); ok {
			fmt.Fprintf(os.Stderr, "Configuration Error:\n")
			fmt.Fprintf(os.Stderr, "  %v\n\n", err)
			fmt.Fprintf(os.Stderr, "Configuration file locations:\n")
			fmt.Fprintf(os.Stderr, "  - Main config: ~/.meept/meept.json5 (or ~/.meept/meept.toml)\n")
			fmt.Fprintf(os.Stderr, "  - Models config: ~/.meept/models.json5\n")
			fmt.Fprintf(os.Stderr, "  - MCP servers: ~/.meept/mcp_servers.json5\n")
			fmt.Fprintf(os.Stderr, "\nTip: Run 'meept config' to edit configuration interactively.\n")
		} else {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		}
		fmt.Fprintf(os.Stderr, "\n")
		os.Exit(1)
	}
}

// configError wraps configuration errors to signal cobra should not print usage.
type configError struct {
	err error
}

func (e configError) Error() string {
	return e.err.Error()
}

func (e configError) Unwrap() error {
	return e.err
}

func runDaemon(cmd *cobra.Command, args []string) error {
	slog.Info("daemon starting", "version", version.String())

	// Load configuration from JSON5 file
	var appCfg *config.Config
	var err error

	if configPath != "" {
		appCfg, err = loadConfigByExtension(configPath)
	} else {
		appCfg, err = config.LoadDefault()
	}
	if err != nil {
		// Use configError to suppress usage output for configuration problems
		return configError{err: err}
	}

	// Log level (defect: daemon.log_level was inert). AGENTS.md: the level is
	// the log_level field in meept.json5, NOT an env var. Resolve it — the
	// --debug flag wins when set — then install it as the process default so
	// slog.Debug call sites and every component logger that falls back to
	// slog.Default() honour it, not just the logger daemon.New builds.
	levelName := appCfg.Daemon.LogLevel
	if debug {
		levelName = "debug"
	}

	// Cap the daemon log in-process. The spawners (cmd/meept/daemon.go:171,
	// internal/services/daemon_service.go:149) hand the child a raw O_APPEND fd,
	// which cannot be rotated from outside without the child writing to an
	// unlinked inode — the shape that let meept.log reach 145 GB on 2026-10-08.
	// Writing through a capped writer here is the only place that can actually
	// reclaim space. Teed with stderr so foreground runs still print.
	logPath := filepath.Join(stateDir, "meept.log")
	logOut, closeLog := newRotatingLogWriter(logPath, appCfg.Daemon.LogMaxBytes, consoleWriter(logPath))
	defer func() { _ = closeLog() }()
	_, logLevel := installDaemonLogger(logOut, levelName)

	// Build daemon config from app config
	daemonCfg := &daemon.Config{
		SocketPath:                  appCfg.Daemon.SocketPath,
		PIDFile:                     appCfg.Daemon.PIDFile,
		StateDir:                    appCfg.Daemon.DataDir,
		ShutdownTimeout:             appCfg.ShutdownTimeout(),
		LogLevel:                    logLevel,
		LogStream:                   logOut,
		FullConfig:                  appCfg,
		AllowedPaths:                appCfg.Security.AllowedPaths,
		BlockedPaths:                appCfg.Security.BlockedPaths,
		BlockFinancial:              appCfg.Security.BlockFinancial,
		RequireConfirmationHigh:     appCfg.Security.RequireConfirmationHigh,
		RequireConfirmationCritical: appCfg.Security.RequireConfirmationCritical,
	}

	// Override with command-line flags.
	// Use Changed() instead of `stateDir != ""` because the flag has a
	// non-empty default, so the truthy check would always fire and clobber
	// any daemon.socket_path / daemon.pid_file values from the config file.
	if cmd.Flags().Changed("state-dir") {
		daemonCfg.StateDir = stateDir
		daemonCfg.SocketPath = filepath.Join(stateDir, "meept.sock")
		daemonCfg.PIDFile = filepath.Join(stateDir, "meept.pid")
	}

	if socketPath != "" {
		daemonCfg.SocketPath = socketPath
	}

	// --debug is already folded into logLevel above (it wins over the config
	// field); the daemon config carries that same resolved level.

	// Ensure data directory exists
	if err := config.EnsureDataDir(appCfg); err != nil {
		return err
	}

	d, err := daemon.New(daemonCfg)
	if err != nil {
		return fmt.Errorf("failed to create daemon: %w", err)
	}

	return d.Run(context.Background())
}

// loadConfigByExtension loads config from JSON5 or TOML based on file extension.
func loadConfigByExtension(path string) (*config.Config, error) {
	if strings.HasSuffix(path, ".json5") || strings.HasSuffix(path, ".json") {
		return config.LoadJSON5Config(path)
	}
	return config.Load(path)
}

func checkStatus(cmd *cobra.Command, args []string) error {
	cfg := daemon.DefaultConfig()
	if cmd.Flags().Changed("state-dir") {
		cfg.PIDFile = filepath.Join(stateDir, "meept.pid")
	}

	data, err := os.ReadFile(cfg.PIDFile)
	if os.IsNotExist(err) {
		fmt.Println("Daemon is not running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read PID file: %w", err)
	}

	// Verify the PID is actually alive — stale PID files are left behind
	// by crashes, so reading the file alone is insufficient evidence that
	// the daemon is running.
	pidStr := strings.TrimSpace(string(data))
	pid, perr := strconv.Atoi(pidStr)
	if perr != nil {
		fmt.Printf("Daemon PID file is corrupt (expected integer, got %q)\n", pidStr)
		return nil //nolint:nilerr // corrupt PID file is reported as "not running" — the documented outcome of `status`, not a command failure
	}
	// os.FindProcess on Unix never fails for a live PID; signal(0) below is
	// the real liveness probe, so a FindProcess error only reports exotic
	// conditions. The stale/not-running diagnostics are the command's
	// documented outcome, not a failure of `meept-daemon status` itself.
	proc, ferr := os.FindProcess(pid)
	if ferr != nil {
		fmt.Printf("Daemon PID %d not found\n", pid)
		return nil //nolint:nilerr // unreachable-PID is reported as "not running" — the documented outcome of `status`, not a command failure
	}
	// Zombie-aware (issue #267): Signal(0) succeeds on an unreaped zombie,
	// which would report a dead daemon pid as running.
	if serr := proc.Signal(syscall.Signal(0)); serr != nil || !sysutil.PIDAlive(pid) {
		fmt.Printf("Daemon is not running (stale PID file: PID %d not alive)\n", pid)
		return nil //nolint:nilerr // stale-PID is reported as "not running" — the documented outcome of `status`, not a command failure
	}

	fmt.Printf("Daemon is running (PID %d)\n", pid)
	return nil
}

func newServiceMgr() (*daemon.DaemonService, error) {
	svcCfg, err := daemon.DefaultServiceConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get service config: %w", err)
	}
	if stateDir != "" {
		svcCfg.StateDir = stateDir
		svcCfg.PIDFile = filepath.Join(stateDir, "meept.pid")
	}
	return daemon.NewDaemonService(svcCfg)
}

func runServiceInstall(cmd *cobra.Command, args []string) error {
	mgr, err := newServiceMgr()
	if err != nil {
		return err
	}
	if err := mgr.Install(); err != nil {
		return fmt.Errorf("failed to install service: %w", err)
	}
	slog.Info("service installed successfully")
	return nil
}

func runServiceUninstall(cmd *cobra.Command, args []string) error {
	mgr, err := newServiceMgr()
	if err != nil {
		return err
	}
	if err := mgr.Uninstall(); err != nil {
		return fmt.Errorf("failed to uninstall service: %w", err)
	}
	slog.Info("service uninstalled successfully")
	return nil
}

func runServiceStart(cmd *cobra.Command, args []string) error {
	mgr, err := newServiceMgr()
	if err != nil {
		return err
	}
	if err := mgr.StartService(); err != nil {
		return fmt.Errorf("failed to start service: %w", err)
	}
	slog.Info("service started successfully")
	return nil
}

func runServiceStop(cmd *cobra.Command, args []string) error {
	mgr, err := newServiceMgr()
	if err != nil {
		return err
	}
	if err := mgr.StopService(); err != nil {
		return fmt.Errorf("failed to stop service: %w", err)
	}
	slog.Info("service stopped successfully")
	return nil
}

func runServiceStatus(cmd *cobra.Command, args []string) error {
	mgr, err := newServiceMgr()
	if err != nil {
		return err
	}
	status, err := mgr.Status()
	if err != nil {
		return fmt.Errorf("failed to get service status: %w", err)
	}
	switch status {
	case 0:
		fmt.Println("Service status: unknown")
	case 1:
		fmt.Println("Service status: running")
	case 2:
		fmt.Println("Service status: stopped")
	}
	return nil
}
