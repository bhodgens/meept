package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/config"
)

// n8nConnectDaemon is the CLI's daemon-dial seam for the n8n command tree
// (plansConnectDaemon pattern, cmd/meept/plans.go).
var n8nConnectDaemon = connectDaemon

// newN8nCmd builds the `meept n8n` command tree: the operator reattempt
// controls for the skill-to-workflow promotion subsystem (plan
// 20261224-n8n-promotion, R2). Output lines always name the plan id, the
// C4 stage, and the reason — that triple is the reattempt UX.
func newN8nCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "n8n",
		Short: "n8n workflow promotions: status and reattempt controls",
		Long: "Inspect and re-drive n8n skill-to-workflow promotions.\n" +
			"retry/abandon take a plan id (see `meept plans list`).\n" +
			"With [n8n].enabled=false the daemon reports not-configured.",
	}
	cmd.AddCommand(newN8nStatusCmd())
	cmd.AddCommand(newN8nRetryCmd())
	cmd.AddCommand(newN8nRetryAllCmd())
	cmd.AddCommand(newN8nAbandonCmd())
	cmd.AddCommand(newN8nRevokeCmd())
	return cmd
}

// n8nCall dials the daemon, invokes method, and returns the decoded map.
func n8nCall(method string, params map[string]any) (map[string]any, error) {
	client, err := n8nConnectDaemon()
	if err != nil {
		return nil, fmt.Errorf("failed to connect to daemon: %w", err)
	}
	defer client.Close()

	raw, err := client.Call(method, params)
	if err != nil {
		return nil, fmt.Errorf("%s failed: %w", method, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return out, nil
}

func newN8nStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "report promotion config, breaker state, workflow + registry counts",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runN8nStatus(cmd.OutOrStdout())
		},
	}
}

// runN8nStatus reports the subsystem's state, DAEMON FIRST.
//
// The daemon is the authority: it may be running with a different
// MEEPT_HOME, a --config flag, or a config file edited since it booted, so a
// CLI-local short circuit can report a healthy daemon as dark (bughunt0927
// B-L1 — this verb used to print "no sweeper, registry, or breaker is
// running" without ever asking). Ask n8n.status first; only when the daemon
// cannot be reached does the CLI's own config get a say, and then the output
// says so instead of claiming liveness.
func runN8nStatus(w io.Writer) error {
	out, err := n8nCall("n8n.status", nil)
	if err != nil {
		return reportN8nStatusUnreachable(w, err)
	}
	printN8nStatus(w, out)
	return nil
}

// reportN8nStatusUnreachable renders the fallback view when the daemon could
// not be asked. A local [n8n].enabled=false is not evidence that nothing is
// running, so the note names the config source and the dial failure; an
// enabled local block keeps returning the dial error (same contract as the
// retry/abandon verbs).
func reportN8nStatusUnreachable(w io.Writer, dialErr error) error {
	cfg, cfgErr := config.LoadDefault()
	if cfgErr != nil || cfg.N8n.Enabled {
		return dialErr
	}
	fmt.Fprintln(w, "meept n8n status")
	fmt.Fprintln(w, "----------------")
	fmt.Fprintf(w, "  configured:  unknown (daemon not reachable)\n")
	fmt.Fprintf(w, "  note:        %v; this CLI's own config has [n8n].enabled=false, which says nothing about a daemon started with another config or an edited file\n", dialErr)
	return nil
}

// printN8nStatus renders the daemon's n8n.status reply.
func printN8nStatus(w io.Writer, out map[string]any) {
	fmt.Fprintln(w, "meept n8n status")
	fmt.Fprintln(w, "----------------")
	configured, _ := out["configured"].(bool)
	if !configured {
		note, _ := out["note"].(string)
		if note == "" {
			note = "n8n not configured"
		}
		fmt.Fprintf(w, "  configured:  false\n  note:        %s\n", note)
		return
	}
	fmt.Fprintf(w, "  configured:  true\n")
	fmt.Fprintf(w, "  breaker:     %s\n", getStringOr(out, "breaker", "unknown"))
	if w2, ok := out["workflows"].(float64); ok && w2 >= 0 {
		fmt.Fprintf(w, "  workflows:   %d (instance search probe)\n", int(w2))
	} else if n := getStringOr(out, "note", ""); n != "" {
		fmt.Fprintf(w, "  workflows:   not probed — %s\n", n)
	}
	if reg, ok := out["registry"].(map[string]any); ok {
		pub, _ := reg["published"].(float64)
		drift, _ := reg["drift"].(float64)
		fmt.Fprintf(w, "  registry:    %d published, %d drifted\n", int(pub), int(drift))
	}
	if e := getStringOr(out, "error", ""); e != "" {
		fmt.Fprintf(w, "  error:       %s\n", e)
	}
}

func newN8nRetryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "retry <plan-id>",
		Short: "re-drive one promotion (preview sweep or publish re-drive by stage)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := n8nCall("n8n.retry", map[string]any{"plan_id": args[0]})
			if err != nil {
				return err
			}
			printN8nPlanResult(out)
			return nil
		},
	}
}

func newN8nRetryAllCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "retry-all",
		Short: "preview sweep now + re-drive every transient approved promotion",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := n8nCall("n8n.retry_all", nil)
			if err != nil {
				return err
			}
			adv, _ := out["preview_advanced"].(float64)
			retr, _ := out["auto_retries"].(float64)
			episode, _ := out["episode_id"].(string)
			fmt.Printf("  preview sweep: %d plan(s) advanced\n", int(adv))
			fmt.Printf("  publish retries: %d attempt(s) (episode %s)\n", int(retr), episode)
			if e := getStringOr(out, "error", ""); e != "" {
				fmt.Printf("  error: %s\n", e)
			}
			return nil
		},
	}
}

func newN8nAbandonCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "abandon <plan-id>",
		Short: "unpublish + archive the workflow, mark the registry abandoned, cancel the plan",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := n8nCall("n8n.abandon", map[string]any{"plan_id": args[0]})
			if err != nil {
				// The RPC returns the collected per-step errors AFTER
				// printing what happened; surface the payload first.
				if out != nil {
					printN8nAbandon(out)
				}
				return err
			}
			printN8nAbandon(out)
			return nil
		},
	}
}

func printN8nAbandon(out map[string]any) {
	fmt.Printf("  plan %s (proposal %s, workflow %s)\n",
		getStringOr(out, "plan_id", "?"),
		getStringOr(out, "proposal_id", "-"),
		getStringOr(out, "workflow_id", "-"))
	for _, step := range []struct{ key, label string }{
		{"unpublished", "unpublish"},
		{"archived", "archive"},
		{"registry_saved", "registry"},
		{"plan_cancelled", "plan"},
	} {
		v, _ := out[step.key].(bool)
		state := "skipped/failed"
		if v {
			state = "done"
		}
		fmt.Printf("  %-14s %s\n", step.label+":", state)
	}
	if errs, ok := out["errors"].([]any); ok {
		for _, e := range errs {
			if s, ok := e.(string); ok {
				fmt.Printf("  step error:  %s\n", s)
			}
		}
	}
}

func newN8nRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke-all",
		Short: "unpublish every active promotion and mark the registry revoked",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := n8nCall("n8n.revoke", nil)
			if err != nil {
				return err
			}
			items, _ := out["items"].([]any)
			if len(items) == 0 {
				fmt.Println("  no active promotions in the registry")
			}
			for _, it := range items {
				m, ok := it.(map[string]any)
				if !ok {
					continue
				}
				revoked, _ := m["revoked"].(bool)
				state := "FAILED"
				if revoked {
					state = "revoked"
				}
				line := fmt.Sprintf("  %s workflow %s: %s",
					getStringOr(m, "proposal_id", "?"), getStringOr(m, "workflow_id", "?"), state)
				if e := getStringOr(m, "error", ""); e != "" {
					line += " — " + e
				}
				fmt.Println(line)
			}
			if e := getStringOr(out, "error", ""); e != "" {
				fmt.Printf("  error: %s\n", e)
			}
			return nil
		},
	}
}

// printN8nPlanResult renders the R2 triple: plan id + stage + reason.
func printN8nPlanResult(out map[string]any) {
	success, _ := out["success"].(bool)
	tag := "REFUSED"
	if success {
		tag = "OK"
	}
	fmt.Printf("  [%s] plan %s stage=%s", tag,
		getStringOr(out, "plan_id", "?"), getStringOr(out, "stage", "none"))
	if r := getStringOr(out, "reason", ""); r != "" {
		fmt.Printf(" reason: %s", r)
	}
	fmt.Println()
}
