package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/transport"
	"github.com/bhodgens/meept/internal/tui/types"
)

func newStatusCmd() *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:   cmdStatus,
		Short: "Show daemon status",
		Long: `Display the current status of the Meept daemon.

Shows:
  - Running state and PID
  - Uptime
  - Active model
  - Token/budget usage
  - Registered RPC methods`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStatus(jsonOutput)
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSON format")

	return cmd
}

func runStatus(jsonOutput bool) error {
	// First check if daemon is running via PID file
	pidFile := filepath.Join(stateDir, "meept.pid")
	pidData, err := os.ReadFile(pidFile)
	if os.IsNotExist(err) {
		fmt.Println("daemon is not running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read PID file: %w", err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if err != nil {
		// Invalid PID file
		fmt.Println("daemon is not running (invalid PID file)")
		return nil
	}

	// Try to connect and get detailed status
	client, err := connectDaemon()
	if err != nil {
		// Daemon PID exists but can't connect
		fmt.Printf("daemon process exists (PID %d) but not responding\n", pid)
		fmt.Println("Try restarting: meept daemon restart")
		return nil
	}
	defer client.Close()

	status, err := client.Status()
	if err != nil {
		fmt.Printf("daemon is running (PID %d) but status unavailable: %v\n", pid, err)
		return nil
	}
	if status == nil {
		fmt.Printf("daemon is running (PID %d) but returned empty status\n", pid)
		return nil
	}

	if jsonOutput {
		return printStatusJSON(status, pid, client)
	}

	printStatusText(status, pid)

	// Text output: append daemon health block when reachable (report-only).
	if err := appendHealthText(client); err != nil {
		fmt.Printf("health unavailable: %v\n", err)
	}

	return nil
}

// fetchDaemonHealth calls daemon.health over the connected client.
func fetchDaemonHealth(client transport.Client) (map[string]any, error) {
	raw, err := client.Call("daemon.health", nil)
	if err != nil {
		return nil, err
	}
	var health map[string]any
	if err := json.Unmarshal(raw, &health); err != nil {
		return nil, fmt.Errorf("failed to parse daemon.health response: %w", err)
	}
	return health, nil
}

// appendHealthText prints a lowercase health block for text status output.
// The health fetch is best-effort enrichment: a daemon without the health
// endpoint degrades to the plain status block, which is the documented
// behavior — hence the nil return despite the checked error.
func appendHealthText(client transport.Client) error {
	health, err := fetchDaemonHealth(client)
	if err != nil {
		return nil //nolint:nilerr // best-effort enrichment only: the caller already prints "health unavailable" via its own error branch
	}
	fmt.Println()
	fmt.Println("health")
	fmt.Println("------")
	fmt.Printf("  overall:    %v\n", health["ok"])
	fmt.Printf("  uptime:     %vs\n", health["uptime_s"])
	fmt.Printf("  version:    %v\n", health["version"])
	return nil
}

func printStatusText(status *types.DaemonStatusResponse, pid int) {
	// Status header
	statusColor := "\033[32m" // Green
	if status.Status != "running" {
		statusColor = "\033[31m" // Red
	}
	resetColor := "\033[0m"

	fmt.Printf("meept daemon status\n")
	fmt.Printf("===================\n\n")

	fmt.Printf("  Status:     %s%s%s\n", statusColor, status.Status, resetColor)
	fmt.Printf("  PID:        %d\n", pid)
	fmt.Printf("  Uptime:     %s\n", types.FormatUptime(status.UptimeSeconds))

	// Model
	model := status.Model
	if model == "" {
		model = status.DefaultModel
	}
	if model == "" {
		model = "n/a"
	}
	fmt.Printf("  LLM Model:  %s\n", model)

	fmt.Println()

	// Token usage. The percentage is taken against the CONFIGURED hourly
	// limit (status.HourlyTokenLimit). A limit of 0 means the budget is
	// disabled: print the used count with a "no limit" note and no percentage.
	// The previous used+remaining form printed a bogus 100.0% whenever the
	// limit was disabled, because the daemon reports remaining=0 while usage
	// keeps counting up.
	fmt.Printf("token budget\n")
	fmt.Printf("------------\n")
	tokenBudget := types.NewTokenBudget(status.TokensUsed, status.HourlyTokenLimit)
	fmt.Printf("  Used:       %s\n", tokenBudget.Text())

	// Budget usage
	budgetUsed := status.BudgetUsed
	budgetRemaining := status.BudgetRemaining
	totalBudget := budgetUsed + budgetRemaining
	if totalBudget > 0 {
		budgetPercent := budgetUsed / totalBudget * 100
		fmt.Printf("  Cost:       $%.4f / $%.4f (%.1f%%)\n", budgetUsed, totalBudget, budgetPercent)
	}

	// Dollar cost budget
	if status.DailyCostLimit > 0 || status.HourlyCostLimit > 0 {
		fmt.Println()
		fmt.Printf("cost budget\n")
		fmt.Printf("-----------\n")
		if status.DailyCostLimit > 0 {
			dailyPercent := status.DailyCostUsed / status.DailyCostLimit * 100
			fmt.Printf("  Daily:     $%.4f / $%.4f (%.1f%%)\n", status.DailyCostUsed, status.DailyCostLimit, dailyPercent)
		}
		if status.HourlyCostLimit > 0 {
			hourlyPercent := status.HourlyCostUsed / status.HourlyCostLimit * 100
			fmt.Printf("  Hourly:    $%.4f / $%.4f (%.1f%%)\n", status.HourlyCostUsed, status.HourlyCostLimit, hourlyPercent)
		}
	}

	fmt.Println()

	// RPC info
	fmt.Printf("rpc server\n")
	fmt.Printf("----------\n")
	fmt.Printf("  Methods:    %d registered\n", len(status.RegisteredMethods))
	fmt.Printf("  Bus Subs:   %d\n", status.BusSubscribers)
}

func printStatusJSON(status *types.DaemonStatusResponse, pid int, client transport.Client) error {
	out := map[string]any{
		"status":                status.Status,
		"pid":                   pid,
		"uptime_seconds":        status.UptimeSeconds,
		"model":                 status.Model,
		"tokens_used":           status.TokensUsed,
		"tokens_remaining":      status.TokensRemaining,
		"hourly_token_limit":    status.HourlyTokenLimit,
		"daily_token_limit":     status.DailyTokenLimit,
		"budget_used":           status.BudgetUsed,
		"budget_remaining":      status.BudgetRemaining,
		"daily_cost_used":       status.DailyCostUsed,
		"daily_cost_limit":      status.DailyCostLimit,
		"daily_cost_remaining":  status.DailyCostRemaining,
		"hourly_cost_used":      status.HourlyCostUsed,
		"hourly_cost_limit":     status.HourlyCostLimit,
		"hourly_cost_remaining": status.HourlyCostRemaining,
		"within_cost_budget":    status.WithinCostBudget,
		"registered_methods":    len(status.RegisteredMethods),
		"bus_subscribers":       status.BusSubscribers,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	out["health"] = buildHealthBlock(client)
	return enc.Encode(out)
}

// buildHealthBlock fetches daemon.health for JSON status; returns nil when the
// daemon doesn't expose it so the block is simply omitted.
func buildHealthBlock(client transport.Client) map[string]any {
	health, err := fetchDaemonHealth(client)
	if err != nil {
		return nil
	}
	return health
}
