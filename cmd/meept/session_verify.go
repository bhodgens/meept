package main

// session_verify.go implements contract C-F2 / master GC8 (feature F7b):
//
//	meept session verify [id|--all] [--json] [--fix]
//
// Default read-only. `--fix` applies ONLY the safe repair set from
// internal/session/verify_fix.go, then re-verifies and prints repair counts.
// Exit code 0 when zero error findings (warnings allowed), 1 when errors
// exist. `--json` emits the VerifyReport shape
// {findings,sessions,messages,errors,warnings} plus, with --fix, a top-level
// {"repaired":{code:count}} map.
//
// Store resolution: the session store lives under the daemon data dir
// (config.Daemon.DataDir, MEEPT_HOME-aware): sessions.db (or legacy
// local.db). Read-only verification asks the live daemon's session.verify
// RPC first when a daemon is reachable (identical VerifyReport JSON), then
// falls back to opening the store directly so offline/scratch-MEEPT_HOME use
// works without a daemon. --fix works on the local store, and REFUSES while a
// live daemon owns it (delta-C C-04): a repair under the daemon's open handle
// would leave its projection cache and activity tracker serving stale rows,
// and session.verify carries no daemon-side fix verb to route to.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/session"
)

// sessionVerifyConnectDaemon is the session verify command's dial seam for
// tests (same pattern as sessionListConnectDaemon). Read-only verification
// dials the daemon first and falls back to the local store on any failure;
// tests swap it to a fake client and restore it on cleanup.
var sessionVerifyConnectDaemon = connectDaemon

// sessionVerifyExit is the process-exit seam for tests: the real command
// exits 1 when error findings remain (after flushing output); tests swap it
// to capture the code without terminating the test process.
var sessionVerifyExit = os.Exit

// verifyJSONPayload is the CLI --json payload. It mirrors the C-F1
// VerifyReport JSON exactly and adds the optional repaired map for --fix.
type verifyJSONPayload struct {
	Findings []session.Finding `json:"findings"`
	Sessions int               `json:"sessions"`
	Messages int               `json:"messages"`
	Errors   int               `json:"errors"`
	Warnings int               `json:"warnings"`
	Repaired map[string]int    `json:"repaired,omitempty"`
}

// newSessionVerifyCmd returns `meept session verify [id|--all] [--json] [--fix]`.
func newSessionVerifyCmd() *cobra.Command {
	var (
		all        bool
		outputJSON bool
		fix        bool
	)

	cmd := &cobra.Command{
		Use:   "verify [session-id | --all]",
		Short: "Verify session store integrity (read-only unless --fix)",
		Long: `Verify session store integrity: message tree parents and cycles, leaf pointers,
tool calls, FTS mirror parity, timestamps, orphan side-table rows and session
format versions. Default scope is --all when no session id is given.

Exit codes: 0 when zero errors are found (warnings allowed), 1 when errors
exist. Read-only by default; --fix applies ONLY the safe repair set
(TREE_PARENT_MISSING, LEAF_DANGLING/LEAF_CROSS_SESSION, FTS_MISSING_ROW/
FTS_ORPHAN_ROW, ORPHAN_PROJECTION/ORPHAN_DESCRIPTOR/ORPHAN_VECTOR,
SCHEMA_VERSION_RANGE), re-verifies, and reports {"repaired":{code:count}}.
Cycles and cross-session parents are report-only and never auto-repaired.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := ""
			if len(args) == 1 {
				sessionID = args[0]
			}
			if all && sessionID != "" {
				return fmt.Errorf("cannot combine a session id with --all")
			}

			opts := session.VerifyOptions{SessionID: sessionID, IncludeWarnings: true}
			out := cmd.OutOrStdout()

			var (
				report   *session.VerifyReport
				repaired map[string]int
			)

			if fix {
				// A repair writes sessions.db in place, so it must never run
				// behind a live daemon's back: the daemon holds its own SQLite
				// handle, projection cache and activity tracker, all of which
				// keep serving (and can re-flush) the pre-repair rows.
				if err := refuseFixUnderLiveDaemon(); err != nil {
					return err
				}
				store, err := openVerifyStore()
				if err != nil {
					return err
				}
				rp, rep, fixErr := session.VerifyAndFix(context.Background(), store, opts)
				closeErr := store.Close()
				if fixErr != nil {
					return fixErr
				}
				if closeErr != nil {
					return fmt.Errorf("close session store: %w", closeErr)
				}
				report, repaired = rep, rp
			} else if rep, ok := verifyViaDaemon(sessionID); ok {
				report = rep
			} else {
				store, err := openVerifyStore()
				if err != nil {
					return err
				}
				rep, verifyErr := session.VerifyStore(context.Background(), store.DB(), opts)
				closeErr := store.Close()
				if verifyErr != nil {
					return verifyErr
				}
				if closeErr != nil {
					return fmt.Errorf("close session store: %w", closeErr)
				}
				report = rep
			}

			if outputJSON {
				payload := verifyJSONPayload{
					Findings: report.Findings,
					Sessions: report.Sessions,
					Messages: report.Messages,
					Errors:   report.Errors,
					Warnings: report.Warnings,
				}
				if payload.Findings == nil {
					payload.Findings = []session.Finding{}
				}
				if fix {
					if repaired == nil {
						repaired = map[string]int{}
					}
					payload.Repaired = repaired
				}
				data, err := json.MarshalIndent(payload, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal verify report: %w", err)
				}
				fmt.Fprintln(out, string(data))
			} else if err := writeVerifyHuman(out, report, repaired, fix); err != nil {
				return err
			}

			// Exit 1 directly (after flushing output) so stderr carries no
			// extra error text and --json stays parseable.
			if report.Errors > 0 {
				sessionVerifyExit(1)
				return nil
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&all, "all", false, "verify every session (default when no session id is given)")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "output the VerifyReport as JSON")
	cmd.Flags().BoolVar(&fix, "fix", false, "apply only the safe repair set, then re-verify")

	return cmd
}

// verifyViaDaemon asks a live daemon for session.verify. It returns ok=false
// on any dial, transport, decode, or RPC-error condition so the caller falls
// back to the local store.
func verifyViaDaemon(sessionID string) (*session.VerifyReport, bool) {
	client, err := sessionVerifyConnectDaemon()
	if err != nil {
		return nil, false
	}
	raw, callErr := client.Call("session.verify", map[string]any{
		"session_id":       sessionID,
		"include_warnings": true,
	})
	closeErr := client.Close()
	if callErr != nil || closeErr != nil {
		return nil, false
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, false
	}
	if msgRaw, ok := envelope["error"]; ok {
		var errMsg string
		if json.Unmarshal(msgRaw, &errMsg) == nil && errMsg != "" {
			return nil, false
		}
	}
	// Require the VerifyReport marker keys so an unrelated payload (e.g. a
	// method-not-found error object without "error") never decodes as a report.
	if _, ok := envelope["findings"]; !ok {
		return nil, false
	}
	if _, ok := envelope["sessions"]; !ok {
		return nil, false
	}
	var rep session.VerifyReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, false
	}
	if rep.Findings == nil {
		rep.Findings = []session.Finding{}
	}
	return &rep, true
}

// refuseFixUnderLiveDaemon returns an error when a live daemon owns this
// home's session store, so `session verify --fix` can never mutate rows behind
// the daemon's back.
//
// Shape: a PRE-FLIGHT REFUSAL, not a daemon RPC. The session.verify RPC carries
// only {session_id, include_warnings} (internal/session/session.go
// handleVerify), so there is no daemon-side fix verb to route a repair to; the
// operator's path is to stop the daemon, repair offline, then start it again.
//
// Detection is the repo's existing liveness signal — the daemon pidfile, read
// through the read-only probe doctor uses (checkPIDFileClient), so a stale
// pidfile is left in place for `meept doctor --fix` to clear rather than being
// removed from a verification command. The pidfile is trustworthy for this
// purpose because a daemon writes it in Run BEFORE it starts the RPC server or
// the HTTP listener (internal/daemon/daemon.go writePIDFile precedes
// registry.StartAll), so any daemon a client can reach has one.
func refuseFixUnderLiveDaemon() error {
	pidFile := sessionVerifyPIDFile()
	alive, exists := checkPIDFileClient(pidFile)
	if !alive || !exists {
		return nil
	}
	pid := 0
	if data, err := os.ReadFile(pidFile); err == nil {
		if parsed, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil {
			pid = parsed
		}
	}
	return fmt.Errorf("refusing session verify --fix: a daemon is running (pid %d, %s) and owns the session store; "+
		"repairing sessions.db underneath its open handle, projection cache and activity tracker would leave it serving stale rows. "+
		"Stop the daemon first (meept daemon stop), or run the read-only `meept session verify`, which asks the live daemon", pid, pidFile)
}

// sessionVerifyPIDFile resolves the daemon pidfile for the home this command
// inspects --state-dir when given, else MEEPT_HOME. Same resolution as
// `meept daemon start` and `meept doctor`, so an isolated MEEPT_HOME rig is
// guarded by ITS daemon and never by the operator's.
func sessionVerifyPIDFile() string {
	if stateDir != "" {
		return filepath.Join(stateDir, "meept.pid")
	}
	return filepath.Join(config.MeeptHome(), "meept.pid")
}

// openVerifyStore opens the local session store through NewSQLiteStore so the
// idempotent migrate-on-open runs exactly as it does for every other store
// consumer. Verification itself stays read-only unless --fix.
func openVerifyStore() (*session.SQLiteStore, error) {
	dbPath, err := resolveSessionsDBPath()
	if err != nil {
		return nil, err
	}
	store, err := session.NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		return nil, fmt.Errorf("open session store %s: %w", dbPath, err)
	}
	return store, nil
}

// resolveSessionsDBPath resolves the session store file under the daemon
// data dir (MEEPT_HOME-aware): sessions.db, else legacy local.db.
func resolveSessionsDBPath() (string, error) {
	dataDir := ""
	if cfg, err := config.LoadDefault(); err == nil && cfg != nil {
		dataDir = cfg.Daemon.DataDir
	}
	if dataDir == "" {
		dataDir = config.MeeptHome()
	}
	for _, name := range []string{"sessions.db", "local.db"} {
		p := filepath.Join(dataDir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("session store not found under %s (looked for sessions.db, local.db)", dataDir)
}

// writeVerifyHuman renders the default human-readable verify table.
func writeVerifyHuman(out io.Writer, report *session.VerifyReport, repaired map[string]int, fix bool) error {
	fmt.Fprintf(out, "sessions: %d  messages: %d  errors: %d  warnings: %d\n",
		report.Sessions, report.Messages, report.Errors, report.Warnings)
	if fix {
		if len(repaired) == 0 {
			fmt.Fprintln(out, "repaired: none")
		} else {
			keys := make([]string, 0, len(repaired))
			for code := range repaired {
				keys = append(keys, code)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, code := range keys {
				parts = append(parts, fmt.Sprintf("%s=%d", code, repaired[code]))
			}
			fmt.Fprintf(out, "repaired: %s\n", strings.Join(parts, " "))
		}
	}
	if len(report.Findings) == 0 {
		fmt.Fprintln(out, "ok: no findings")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CODE\tSEVERITY\tSESSION\tMESSAGE\tDETAIL")
	for _, f := range report.Findings {
		msg := ""
		if f.MessageID != 0 {
			msg = strconv.FormatInt(f.MessageID, 10)
		}
		sid := f.SessionID
		if sid == "" {
			sid = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", f.Code, f.Severity, sid, msg, f.Detail)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("write verify table: %w", err)
	}
	return nil
}
