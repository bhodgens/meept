package main

// session_rollover.go implements contract C-H3 (session-fidelity master GC10):
//
//	meept session rollover [--dry-run] [--all] [--json] [session-id...]
//
// Calls RPC session.rollover with params {dry_run?, all?, session_ids?} and
// prints the RolloverReport shape {rolled, skipped, archives, bytes_archived}.
// --dry-run plans the rollover without writing archive files, ledger rows, or
// hot deletions; --all scans every eligible session (ignores positional ids).

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/session/archive"
)

// sessionRolloverConnectDaemon is the session rollover command's dial seam for
// tests (same pattern as sessionListConnectDaemon). Tests swap it to a fake
// client and restore it on cleanup.
var sessionRolloverConnectDaemon = connectDaemon

// newSessionRolloverCmd returns `meept session rollover`.
func newSessionRolloverCmd() *cobra.Command {
	var (
		dryRun     bool
		all        bool
		outputJSON bool
	)

	cmd := &cobra.Command{
		Use:   "rollover [session-id...]",
		Short: "Roll eligible sessions into monthly archive files",
		Long: `Roll eligible sessions from the hot sessions.db into monthly archive files
(sessions-YYYYMM.db under the archive directory). With no session ids, scans
every eligible session. --dry-run reports what would move without writing
anything; --all explicitly scans every eligible session; --json emits the
RolloverReport shape {rolled, skipped, archives, bytes_archived}.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && len(args) > 0 {
				return fmt.Errorf("cannot combine session ids with --all")
			}

			client, err := sessionRolloverConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{}
			if dryRun {
				params["dry_run"] = true
			}
			if all {
				params["all"] = true
			}
			if len(args) > 0 {
				params["session_ids"] = args
			}

			rawResult, err := client.Call("session.rollover", params)
			if err != nil {
				return fmt.Errorf("failed to roll over sessions: %w", err)
			}

			var envelope map[string]json.RawMessage
			if err := json.Unmarshal(rawResult, &envelope); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}
			if errRaw, ok := envelope["error"]; ok {
				var errMsg string
				if json.Unmarshal(errRaw, &errMsg) == nil && errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}
			}
			if errRaw, ok := envelope["result"]; ok {
				// Transport may wrap the handler result; unwrap when present.
				var inner json.RawMessage
				if json.Unmarshal(errRaw, &inner) == nil {
					rawResult = inner
				}
			}

			var report archive.RolloverReport
			if err := json.Unmarshal(rawResult, &report); err != nil {
				return fmt.Errorf("failed to parse rollover report: %w", err)
			}

			out := cmd.OutOrStdout()
			if outputJSON {
				output, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal rollover report: %w", err)
				}
				fmt.Fprintln(out, string(output))
				return nil
			}

			writeRolloverHuman(out, &report, dryRun)
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report eligible sessions without moving anything")
	cmd.Flags().BoolVar(&all, "all", false, "scan every eligible session")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "output the RolloverReport as JSON")

	return cmd
}

func writeRolloverHuman(out io.Writer, report *archive.RolloverReport, dryRun bool) {
	verb := "rolled"
	if dryRun {
		verb = "would roll"
	}
	fmt.Fprintf(out, "%s: %d  skipped: %d  bytes_archived: %d\n",
		verb, len(report.Rolled), len(report.Skipped), report.Bytes)
	for _, id := range report.Rolled {
		fmt.Fprintf(out, "  %s\n", id)
	}
	for _, id := range report.Skipped {
		fmt.Fprintf(out, "  skipped %s\n", id)
	}
	if len(report.Archives) > 0 {
		fmt.Fprintln(out, "archives:")
		for name, n := range report.Archives {
			fmt.Fprintf(out, "  %s: %d\n", name, n)
		}
	}
}
