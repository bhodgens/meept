// Command meept is the CLI entry point for the Meept assistant.
package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/transport"
	"github.com/bhodgens/meept/internal/version"
)

var (
	// Global flags
	socketPath    string
	rootCwd       string // working directory for session
	stateDir      string
	debugFile     string // Empty = no debug, "-" = stderr, "filename" = file
	transportFlag string // "rpc" or "http"
	httpURLFlag   string // HTTP base URL (e.g. "https://localhost:8081")
)

// debugEnabled returns whether debug mode is active.
func debugEnabled() bool {
	return debugFile != ""
}

func main() {
	// Defaults resolve through config.MeeptHome() so MEEPT_HOME applies to the
	// RPC client: an isolated rig dials <MEEPT_HOME>/meept.sock, never the
	// operator's ~/.meept/meept.sock. Explicit --socket / --state-dir flags
	// still win because cobra binds them into socketPath / stateDir.
	defaultStateDir := resolveDefaultStateDir()
	defaultSocket := resolveDefaultSocketPath()

	// We need to parse flags early to configure logging before command execution.
	// Cobra's PersistentPreRunE runs after flag parsing but before the command.
	var debugWriter io.WriteCloser

	rootCmd := &cobra.Command{
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Configure logging based on debug flag
			if debugFile == "" {
				// No debug: discard all logs
				slog.SetDefault(slog.New(slog.DiscardHandler))
			} else {
				var output io.Writer
				if debugFile == "-" {
					output = os.Stderr
				} else {
					f, err := os.OpenFile(debugFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644) //nolint:gosec // workspace plan/data files are user-readable
					if err != nil {
						return fmt.Errorf("failed to open debug file: %w", err)
					}
					debugWriter = f
					output = f
				}
				slog.SetDefault(slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{
					Level: slog.LevelDebug,
				})))
			}
			return nil
		},
		PersistentPostRunE: func(cmd *cobra.Command, args []string) error {
			if debugWriter != nil {
				return debugWriter.Close()
			}
			return nil
		},
		Use:   "meept [message]",
		Short: "Meept AI assistant",
		Long: `Meept is an AI assistant with multi-agent task orchestration, memory, and skill capabilities.

Running 'meept' without arguments launches the interactive TUI.
Running 'meept "message"' sends a single message and prints the response.

Examples:
  meept                                  # Interactive TUI
  meept "What's the weather like?"       # Single message
  meept chat "message"                   # Explicit chat subcommand

Core Commands:
  meept status                           # Check daemon status
  meept daemon start/stop                # Manage daemon
  meept chat                             # Interactive chat

Multi-Agent Orchestration:
  meept task list/create/get/delete      # Manage background tasks
  meept queue status/list/retry          # View job queue
  meept workers                          # Manage worker pool

Memory & Skills:
  meept memory                           # Search memory
  meept jobs                             # View scheduled jobs
  meept config                           # View/edit configuration

Analytics:
  meept analytics summary                # Performance summary by agent
  meept analytics errors                 # Error breakdown by type
  meept analytics models                 # Model performance comparison
  meept analytics export                 # Export analytics as JSON`,
		SilenceErrors: true,
		SilenceUsage:  true,
		// MaximumNArgs(1) applies to the bare `meept [message]` form only;
		// subcommand invocations (`meept worktree audit ...`) are consumed by
		// the matching child command and never reach this validator.
		Args: cobra.MaximumNArgs(1),
		// root.RunE delegates to runChat to preserve `meept --project X` style
		// flags without requiring `meept chat`. The `chat` subcommand exists for
		// explicit invocation and shares the same handler.
		RunE: func(cmd *cobra.Command, args []string) error {
			// Propagate root --cwd to chatCwd so runChat/runTUI pick it up
			if chatCwd == "" && rootCwd != "" {
				chatCwd = rootCwd
			}
			// Detect `meept /path/to/dir` syntax - if first arg looks like a path
			if len(args) == 1 {
				potentialPath := args[0]
				// Check if it's an absolute path or starts with ~ or .
				if len(potentialPath) > 0 && (potentialPath[0] == '/' || potentialPath[0] == '~' || potentialPath[0] == '.') {
					// Check if it's a valid directory
					if info, err := os.Stat(potentialPath); err == nil && info.IsDir() {
						// It's a directory, use it as --cwd and open TUI (no chat message)
						chatCwd = potentialPath
						args = nil // clear args so runChat opens TUI instead of chatting the path
					}
				}
			}
			return runChat(cmd, args)
		},
	}

	// Global flags
	rootCmd.PersistentFlags().StringVarP(&socketPath, "socket", "s", defaultSocket, "Unix socket path (for RPC)")
	rootCmd.PersistentFlags().StringVarP(&stateDir, "state-dir", "d", defaultStateDir, "State directory")
	rootCmd.PersistentFlags().StringVar(&rootCwd, "cwd", "", "set working directory for session")
	rootCmd.PersistentFlags().StringVar(&debugFile, "debug", "", "Enable debug output (--debug or --debug=file, use '-' for stderr)")
	rootCmd.PersistentFlags().StringVar(&transportFlag, "transport", "rpc", "Transport: rpc or http")
	rootCmd.PersistentFlags().StringVar(&httpURLFlag, "http-url", "https://localhost:8081", "HTTP base URL for daemon")
	rootCmd.PersistentFlags().Lookup("debug").NoOptDefVal = "debug.log"

	// Add subcommands
	rootCmd.AddCommand(newChatCmd())
	rootCmd.AddCommand(newStatusCmd())
	rootCmd.AddCommand(newDoctorCmd())
	rootCmd.AddCommand(newDaemonCmd())
	rootCmd.AddCommand(newJobsCmd())
	rootCmd.AddCommand(newMemoryCmd())
	rootCmd.AddCommand(newCacheCmd())
	rootCmd.AddCommand(newTaskCmd())
	rootCmd.AddCommand(newQueueCmd())
	rootCmd.AddCommand(newWorkersCmd())
	rootCmd.AddCommand(newSkillsCmd())
	rootCmd.AddCommand(newInstructionsCmd())
	rootCmd.AddCommand(newSessionCmd())
	rootCmd.AddCommand(newTemplatesCmd())
	rootCmd.AddCommand(newSelfImproveCmd())
	rootCmd.AddCommand(newBenchmarkCmd())
	rootCmd.AddCommand(newShadowCmd())
	rootCmd.AddCommand(newDevCmd())
	rootCmd.AddCommand(newConfigCmd())
	rootCmd.AddCommand(newVersionCmd())
	rootCmd.AddCommand(newQCmd())
	rootCmd.AddCommand(newCalendarCmd())
	rootCmd.AddCommand(newBranchCmd())
	rootCmd.AddCommand(newRuntimeCmd())
	rootCmd.AddCommand(newModelCmd())
	rootCmd.AddCommand(newProjectsCmd())
	rootCmd.AddCommand(newPlansCmd())
	rootCmd.AddCommand(newThreadCmd())
	rootCmd.SetHelpCommand(newHelpCmd(rootCmd))
	rootCmd.AddCommand(newMCPChatServerCmd())
	rootCmd.AddCommand(newTokenCmd())
	rootCmd.AddCommand(newClusterCmd())
	rootCmd.AddCommand(newDispatchCmd())
	rootCmd.AddCommand(newBotsCmd())
	rootCmd.AddCommand(newAgentsCmd())
	rootCmd.AddCommand(newGithubCmd())
	rootCmd.AddCommand(newIntakeCmd())
	rootCmd.AddCommand(newN8nCmd())
	rootCmd.AddCommand(newLanesCmd())
	rootCmd.AddCommand(newGroupsCmd())
	rootCmd.AddCommand(newInitCmd())
	rootCmd.AddCommand(newAnalyticsCmd())
	rootCmd.AddCommand(newTTSCmd())
	rootCmd.AddCommand(newImprovementsCmd())
	rootCmd.AddCommand(newPromptsCmd())
	rootCmd.AddCommand(newBackupCmd())
	rootCmd.AddCommand(newSyncCmd())
	rootCmd.AddCommand(newChangesCmd())
	rootCmd.AddCommand(newEffectsCmd())
	rootCmd.AddCommand(newACPCmd())
	rootCmd.AddCommand(newRoutingCmd())
	rootCmd.AddCommand(newMigrateCmd())
	rootCmd.AddCommand(newLearningCmd())
	rootCmd.AddCommand(newHaloCmd())
	rootCmd.AddCommand(newUsersCmd())
	rootCmd.AddCommand(newKeysCmd())
	rootCmd.AddCommand(newEvalCmd())
	rootCmd.AddCommand(newSoulCmd())
	rootCmd.AddCommand(newKnowledgeCmd())
	rootCmd.AddCommand(newVoiceCmd())
	rootCmd.AddCommand(newKanbanCmd())
	rootCmd.AddCommand(newWorktreeCmd())

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "\nError: %v\n\n", err)
		// Provide helpful context for common errors
		errStr := err.Error()
		if containsAny(errStr, "connection", "connect", "socket", "dial") {
			fmt.Fprintf(os.Stderr, "Hint: The daemon may not be running. Try:\n")
			fmt.Fprintf(os.Stderr, "  meept-daemon -f      # Start daemon in foreground\n")
			fmt.Fprintf(os.Stderr, "  meept daemon start   # Install and start as system service\n\n")
		}
		os.Exit(1)
	}
}

// containsAny checks if a string contains any of the given substrings.
func containsAny(s string, substrings ...string) bool {
	for _, sub := range substrings {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("meept version %s\n", version.String())
		},
	}
}

func newHelpCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long:  "Display help information about meept and its subcommands.",
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				_ = root.Help()
				return
			}
			// Find the subcommand
			target, _, err := root.Find(args)
			if err != nil || target == nil {
				fmt.Printf("Unknown command: %s\n", args[0])
				_ = root.Help()
				return
			}
			_ = target.Help()
		},
	}
}

// resolveDefaultStateDir returns the default state directory used when the
// --state-dir flag is not given: $MEEPT_HOME when set, else ~/.meept.
// config.MeeptHome() is THE resolution point; an explicit --state-dir flag
// still wins because cobra binds it into the stateDir global.
func resolveDefaultStateDir() string {
	return config.MeeptHome()
}

// resolveDefaultSocketPath returns the default unix RPC socket path, which
// lives inside the resolved state directory: $MEEPT_HOME/meept.sock when the
// env var is set, else ~/.meept/meept.sock. An explicit --socket flag wins.
func resolveDefaultSocketPath() string {
	return filepath.Join(resolveDefaultStateDir(), "meept.sock")
}

// getSocketPath returns the socket path, applying defaults if needed.
// Precedence: explicit --socket flag (bound into socketPath by cobra), then
// the MEEPT_HOME-aware default.
func getSocketPath() string {
	if socketPath != "" {
		return socketPath
	}
	return resolveDefaultSocketPath()
}

// getTransportConfig builds a transport.Config from the CLI flags.
func getTransportConfig() *transport.Config {
	cfg := transport.DefaultConfig()
	cfg.Transport = transportFlag
	cfg.SocketPath = getSocketPath()
	if httpURLFlag != "" {
		cfg.HTTPBaseURL = httpURLFlag
		// Recompute InsecureSkipVerify based on the actual target URL,
		// not the default loopback URL from DefaultConfig.
		cfg.InsecureSkipVerify = transport.IsLoopbackBaseURL(httpURLFlag)
	}
	return cfg
}

// connectDaemon creates and connects a transport.Client based on CLI flags.
// It returns the connected client; the caller is responsible for calling Close().
func connectDaemon() (transport.Client, error) {
	cfg := getTransportConfig()
	client, err := transport.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := client.Connect(); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}
