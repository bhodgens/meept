package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/bhodgens/meept/internal/employeemd"
	"github.com/spf13/cobra"
)

// newAgentsExportCmd implements `meept agents export <id> [path]`: fetches an
// employee definition from the daemon (agents.get) and renders it back into
// an EMPLOYEE.md via employeemd.Render (the inverse of employeemd.Parse).
// With no path (or "-") the markdown bytes go to stdout and nothing else, so
// the output is pipeable; with a path the file is written and a lowercase
// confirmation line is printed.
func newAgentsExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <id> [path]",
		Short: "export an employee as an EMPLOYEE.md",
		Long: `Export an employee definition as an EMPLOYEE.md (YAML frontmatter + markdown body).

The definition is fetched from the running daemon via the agents.get RPC
and rendered by the employeemd renderer — the exact inverse of
'meept agents create' from an .md file, so exports re-import cleanly.

With no path argument (or '-') the markdown is printed to stdout only.
Otherwise it is written to the given file.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]
			path := ""
			if len(args) > 1 {
				path = args[1]
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.get", map[string]any{"id": agentID})
			if err != nil {
				return fmt.Errorf("failed to get agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			out, err := employeemd.Render(resultMap)
			if err != nil {
				return fmt.Errorf("failed to render employee markdown: %w", err)
			}

			if path == "" || path == "-" {
				fmt.Print(string(out))
				return nil
			}

			if err := os.WriteFile(path, out, 0o644); err != nil {
				return fmt.Errorf("failed to write %s: %w", path, err)
			}
			fmt.Printf("exported agent %s -> %s\n", agentID, path)
			return nil
		},
	}
}
