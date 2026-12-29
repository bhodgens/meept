package main

// Branch 08 test gate (00T-aging-tests.md, F9e) - CLI `meept session
// rollover [--dry-run] [--all] [--json]` (contract C-H3).
//
// RED intent: newSessionRolloverCmd and the test seam
// `sessionRolloverConnectDaemon` (same pattern as sessionListConnectDaemon at
// session.go:42) do not exist yet (compile RED).
//
// Wire contract pinned by C-H3:
//
//	`meept session rollover --dry-run --json` calls RPC session.rollover with
//	{dry_run:true} and prints the RolloverReport JSON shape
//	{rolled, skipped, archives, bytes_archived}; `--all` passes all:true.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
	"github.com/spf13/cobra"
)

type sfAgingRolloverClient struct {
	transport.Client // nil-embedded; only Call/Close are used
	lastMethod       string
	lastParams       map[string]any
	reply            map[string]any
}

func (f *sfAgingRolloverClient) Call(method string, params any) (json.RawMessage, error) {
	f.lastMethod = method
	if m, ok := params.(map[string]any); ok {
		f.lastParams = m
	}
	return json.Marshal(f.reply)
}

func (f *sfAgingRolloverClient) Close() error { return nil }

func sfAgingExecRollover(t *testing.T, client *sfAgingRolloverClient, args ...string) (string, error) {
	t.Helper()
	orig := sessionRolloverConnectDaemon
	sessionRolloverConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionRolloverConnectDaemon = orig })

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w

	var buf bytes.Buffer
	cmd := newSessionCmd()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(append([]string{"rollover"}, args...))
	execErr := cmd.Execute()

	_ = w.Close()
	os.Stdout = oldStdout
	pipeOut, _ := io.ReadAll(r)

	out := string(pipeOut)
	if strings.TrimSpace(out) == "" {
		out = buf.String()
	}
	return out, execErr
}

func sfAgingExtractJSONObject(t *testing.T, out string) string {
	t.Helper()
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		t.Fatalf("CLI output contains no JSON object: %q", out)
	}
	return out[start : end+1]
}

func TestGateAgingRolloverCLIJSON(t *testing.T) {
	client := &sfAgingRolloverClient{reply: map[string]any{
		"rolled":         []string{"s-old"},
		"skipped":        []string{"s-recent"},
		"archives":       map[string]int{"sessions-202601.db": 1},
		"bytes_archived": int64(1234),
	}}

	out, err := sfAgingExecRollover(t, client, "--dry-run", "--json")
	if err != nil {
		t.Fatalf("session rollover --dry-run --json: %v (output %q)", err, out)
	}
	if client.lastMethod != "session.rollover" {
		t.Fatalf("RPC method = %q, want session.rollover", client.lastMethod)
	}
	if got, ok := client.lastParams["dry_run"].(bool); !ok || !got {
		t.Errorf("session.rollover params dry_run = %#v, want true (params %v)", client.lastParams["dry_run"], client.lastParams)
	}

	raw := sfAgingExtractJSONObject(t, out)
	var got struct {
		Rolled   []string       `json:"rolled"`
		Skipped  []string       `json:"skipped"`
		Archives map[string]int `json:"archives"`
		Bytes    int64          `json:"bytes_archived"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("CLI --json output is not a RolloverReport: %v (raw %q)", err, raw)
	}
	if len(got.Rolled) != 1 || got.Rolled[0] != "s-old" {
		t.Errorf("rolled = %v, want [s-old]", got.Rolled)
	}
	if len(got.Skipped) != 1 || got.Skipped[0] != "s-recent" {
		t.Errorf("skipped = %v, want [s-recent]", got.Skipped)
	}
	if got.Archives["sessions-202601.db"] != 1 {
		t.Errorf("archives = %v, want sessions-202601.db:1", got.Archives)
	}
	if got.Bytes != 1234 {
		t.Errorf("bytes_archived = %d, want 1234", got.Bytes)
	}
}

func TestGateAgingRolloverCLIFlags(t *testing.T) {
	cmd := newSessionCmd()
	var rollover *cobra.Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "rollover" {
			rollover = sub
			break
		}
	}
	if rollover == nil {
		t.Fatalf("meept session rollover subcommand is missing")
	}
	for _, flag := range []string{"dry-run", "all", "json"} {
		if rollover.Flags().Lookup(flag) == nil {
			t.Errorf("session rollover missing --%s flag", flag)
		}
	}

	empty := map[string]any{
		"rolled":         []string{},
		"skipped":        []string{},
		"archives":       map[string]int{},
		"bytes_archived": int64(0),
	}

	clientAll := &sfAgingRolloverClient{reply: empty}
	if _, err := sfAgingExecRollover(t, clientAll, "--all"); err != nil {
		t.Fatalf("session rollover --all: %v", err)
	}
	if clientAll.lastMethod != "session.rollover" {
		t.Errorf("--all RPC method = %q, want session.rollover", clientAll.lastMethod)
	}
	if got, ok := clientAll.lastParams["all"].(bool); !ok || !got {
		t.Errorf("--all params all = %#v, want true (params %v)", clientAll.lastParams["all"], clientAll.lastParams)
	}

	clientPlain := &sfAgingRolloverClient{reply: empty}
	if _, err := sfAgingExecRollover(t, clientPlain); err != nil {
		t.Fatalf("session rollover: %v", err)
	}
	if dry, ok := clientPlain.lastParams["dry_run"].(bool); ok && dry {
		t.Errorf("no-flag rollover sent dry_run=true (params %v)", clientPlain.lastParams)
	}
}
