package main

// Branch 05 test gate (00T-lineage-tests.md): CLI lineage surface
// (contract C-E4, F6d).
//
// RED intent: newSessionLineageCmd (and its sessionLineageConnectDaemon dial
// seam, following the sessionListConnectDaemon pattern) does not exist yet.
// Fails RED on compile until leaf 04-lineage-surfaces lands.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/transport"
)

const sfLineageCLIResponse = `{
  "ancestors": [{
    "id": "session-parent01", "name": "root", "description": "root desc",
    "origin": "cli", "parent_kind": "",
    "created_at": "2026-12-28T00:00:00Z", "last_activity": "2026-12-28T00:00:00Z"
  }],
  "children": [{
    "id": "session-kid01", "name": "kid one", "description": "kid desc",
    "origin": "agent", "parent_kind": "delegate",
    "created_at": "2026-12-28T00:00:01Z", "last_activity": "2026-12-28T00:00:02Z"
  }]
}`

// sfLineageCLIClient records session.lineage calls and returns a fixed
// ancestors/children payload.
type sfLineageCLIClient struct {
	transport.Client // nil-embedded; only Call/Close are used
	lastMethod       string
	lastParams       map[string]any
}

func (f *sfLineageCLIClient) Call(method string, params any) (json.RawMessage, error) {
	f.lastMethod = method
	if m, ok := params.(map[string]any); ok {
		f.lastParams = m
	}
	return json.RawMessage(sfLineageCLIResponse), nil
}

func (f *sfLineageCLIClient) Close() error { return nil }

// sfLineageRunCommand executes cmd with args, capturing both cobra's SetOut
// writer and raw os.Stdout (the session commands print with fmt.Println).
func sfLineageRunCommand(t *testing.T, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("sfLineage: os.Pipe: %v", err)
	}
	os.Stdout = w
	execErr := cmd.Execute()
	_ = w.Close()
	os.Stdout = oldStdout
	piped, _ := io.ReadAll(r)
	_ = r.Close()
	return buf.String() + string(piped), execErr
}

func sfLineageExec(t *testing.T, client *sfLineageCLIClient, args ...string) (string, error) {
	t.Helper()
	orig := sessionLineageConnectDaemon
	sessionLineageConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionLineageConnectDaemon = orig })
	return sfLineageRunCommand(t, newSessionLineageCmd(), args...)
}

// TestGateLineageCLICommandRegistered pins the subcommand wiring:
// `meept session lineage` exists under session with a --json flag.
func TestGateLineageCLICommandRegistered(t *testing.T) {
	root := newSessionCmd()
	var lineage *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "lineage" {
			lineage = c
			break
		}
	}
	if lineage == nil {
		t.Fatalf("RED: `session lineage` subcommand not registered under session")
	}
	if lineage.Flags().Lookup("json") == nil {
		t.Errorf("`session lineage` missing --json flag")
	}
}

// TestGateLineageCLIJSON pins the --json shape: SessionRef arrays for
// ancestors and children, and the session.lineage request shape.
func TestGateLineageCLIJSON(t *testing.T) {
	fake := &sfLineageCLIClient{}
	out, err := sfLineageExec(t, fake, "session-child01", "--json")
	if err != nil {
		t.Fatalf("session lineage --json: %v (output: %s)", err, out)
	}
	if fake.lastMethod != "session.lineage" {
		t.Errorf("RPC method = %q, want session.lineage", fake.lastMethod)
	}
	if got, _ := fake.lastParams["session_id"].(string); got != "session-child01" {
		t.Errorf("session_id param = %v, want session-child01 (params %v)", fake.lastParams["session_id"], fake.lastParams)
	}
	for _, want := range []string{`"ancestors"`, `"children"`, "session-parent01", "session-kid01", "parent_kind"} {
		if !strings.Contains(out, want) {
			t.Errorf("--json output missing %q:\n%s", want, out)
		}
	}
}

// TestGateLineageCLIPretty pins the human default output: parent + children
// ids/names are printed.
func TestGateLineageCLIPretty(t *testing.T) {
	fake := &sfLineageCLIClient{}
	out, err := sfLineageExec(t, fake, "session-child01")
	if err != nil {
		t.Fatalf("session lineage: %v (output: %s)", err, out)
	}
	for _, want := range []string{"session-parent01", "session-kid01"} {
		if !strings.Contains(out, want) {
			t.Errorf("pretty output missing %q:\n%s", want, out)
		}
	}
}
