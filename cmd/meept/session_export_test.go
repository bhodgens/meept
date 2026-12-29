package main

// Focused tests for `meept session export` (session-fidelity C-G5, leaf 07/05).

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/transport"
)

const expTestDoc = `{
  "schema_version": 1,
  "format": "meept-session-v1",
  "exported_at": "2026-12-28T00:00:00.000000000Z",
  "session": {"id": "session-abc", "name": "demo"},
  "messages": [],
  "lineage": {"parent_session_id": "", "parent_kind": "", "parent_message_id": 0, "children_ids": []}
}
`

type expFakeClient struct {
	transport.Client
	lastMethod string
	lastParams map[string]any
	resp       string
	callErr    error
}

func (f *expFakeClient) Call(method string, params any) (json.RawMessage, error) {
	f.lastMethod = method
	if m, ok := params.(map[string]any); ok {
		f.lastParams = m
	}
	if f.callErr != nil {
		return nil, f.callErr
	}
	return json.RawMessage(f.resp), nil
}

func (f *expFakeClient) Close() error { return nil }

func expExec(t *testing.T, client *expFakeClient, args ...string) (string, error) {
	t.Helper()
	orig := sessionExportConnectDaemon
	sessionExportConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionExportConnectDaemon = orig })

	var buf bytes.Buffer
	cmd := newSessionExportCmd()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	execErr := cmd.Execute()
	return buf.String(), execErr
}

func expOKClient() *expFakeClient {
	return &expFakeClient{resp: `{"json":` + mustQuote(expTestDoc) + `}`}
}

func mustQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestSessionExportCLICommandRegistered(t *testing.T) {
	root := newSessionCmd()
	var export *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "export" {
			export = c
			break
		}
	}
	if export == nil {
		t.Fatalf("`session export` subcommand not registered under session")
	}
	if export.Flags().Lookup("out") == nil {
		t.Errorf("`session export` missing --out flag")
	}
}

func TestSessionExportCLIStdout(t *testing.T) {
	fake := expOKClient()
	out, err := expExec(t, fake, "session-abc")
	if err != nil {
		t.Fatalf("session export: %v (out=%s)", err, out)
	}
	if fake.lastMethod != "session.export" {
		t.Errorf("RPC method = %q, want session.export", fake.lastMethod)
	}
	if got, _ := fake.lastParams["session_id"].(string); got != "session-abc" {
		t.Errorf("session_id param = %v", fake.lastParams["session_id"])
	}
	if out != expTestDoc {
		t.Errorf("stdout != export document:\n got: %q\nwant: %q", out, expTestDoc)
	}
	if !json.Valid([]byte(out)) {
		t.Errorf("stdout not valid JSON")
	}
}

func TestSessionExportCLIDashStdout(t *testing.T) {
	fake := expOKClient()
	out, err := expExec(t, fake, "session-abc", "--out", "-")
	if err != nil {
		t.Fatalf("session export --out -: %v", err)
	}
	if out != expTestDoc {
		t.Errorf("stdout != export document")
	}
}

func TestSessionExportCLIOutFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "export.json")
	fake := expOKClient()
	out, err := expExec(t, fake, "session-abc", "--out", path)
	if err != nil {
		t.Fatalf("session export --out file: %v (out=%s)", err, out)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read export file: %v", err)
	}
	if string(got) != expTestDoc {
		t.Errorf("file content != export document:\n got: %q", string(got))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "export.json" {
		t.Errorf("leftover temp files in %s: %v", dir, entries)
	}
}

func TestSessionExportCLIUnknownID(t *testing.T) {
	fake := &expFakeClient{resp: `{"error":"session not found: session-nope"}`}
	out, err := expExec(t, fake, "session-nope")
	if err == nil {
		t.Fatalf("unknown id = nil error, want error (out=%s)", out)
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("unknown id error = %v, want not-found", err)
	}
}

func TestSessionExportCLITransportError(t *testing.T) {
	fake := &expFakeClient{callErr: errors.New("daemon unavailable")}
	if _, err := expExec(t, fake, "session-abc"); err == nil {
		t.Fatalf("transport error = nil error, want error")
	}
}

func TestSessionExportCLIMissingArg(t *testing.T) {
	fake := expOKClient()
	if _, err := expExec(t, fake); err == nil {
		t.Fatalf("missing arg = nil error, want error")
	}
}
