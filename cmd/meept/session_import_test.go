package main

// Focused tests for `meept session import` (session-fidelity C-G6, leaf
// 07/06).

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

const impTestDoc = `{
  "schema_version": 1,
  "format": "meept-session-v1",
  "exported_at": "2026-12-28T00:00:00.000000000Z",
  "session": {"id": "session-src", "name": "demo"},
  "messages": [],
  "lineage": {"parent_session_id": "", "parent_kind": "", "parent_message_id": 0, "children_ids": []}
}
`

type impFakeClient struct {
	transport.Client
	lastMethod string
	lastParams map[string]any
	resp       string
	callErr    error
	called     bool
}

func (f *impFakeClient) Call(method string, params any) (json.RawMessage, error) {
	f.called = true
	f.lastMethod = method
	if m, ok := params.(map[string]any); ok {
		f.lastParams = m
	}
	if f.callErr != nil {
		return nil, f.callErr
	}
	return json.RawMessage(f.resp), nil
}

func (f *impFakeClient) Close() error { return nil }

func impExec(t *testing.T, client *impFakeClient, stdin string, args ...string) (string, error) {
	t.Helper()
	orig := sessionImportConnectDaemon
	sessionImportConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionImportConnectDaemon = orig })

	var buf bytes.Buffer
	cmd := newSessionImportCmd()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	if stdin != "" {
		cmd.SetIn(strings.NewReader(stdin))
	}
	cmd.SetArgs(args)
	execErr := cmd.Execute()
	return buf.String(), execErr
}

func impWriteDoc(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write import file: %v", err)
	}
	return path
}

func TestSessionImportCLICommandRegistered(t *testing.T) {
	root := newSessionCmd()
	var imp *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "import" {
			imp = c
			break
		}
	}
	if imp == nil {
		t.Fatalf("`session import` subcommand not registered under session")
	}
	if imp.Flags().Lookup("id-policy") == nil {
		t.Errorf("`session import` missing --id-policy flag")
	}
	if imp.Flags().Lookup("json") == nil {
		t.Errorf("`session import` missing --json flag")
	}
}

func TestSessionImportCLIFile(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{resp: `{"session_id":"session-new","imported":true,"skipped":false}`}
	out, err := impExec(t, fake, "", path)
	if err != nil {
		t.Fatalf("session import: %v (out=%s)", err, out)
	}
	if fake.lastMethod != "session.import" {
		t.Errorf("RPC method = %q, want session.import", fake.lastMethod)
	}
	if got, _ := fake.lastParams["json"].(string); got != impTestDoc {
		t.Errorf("json param = %q, want document content", got)
	}
	if got, _ := fake.lastParams["id_policy"].(string); got != "new" {
		t.Errorf("default id_policy = %q, want new", got)
	}
	if !strings.Contains(out, "Imported session: session-new") {
		t.Errorf("stdout = %q, want imported session line", out)
	}
}

func TestSessionImportCLIPolicyFlagAndJSONOutput(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{resp: `{"session_id":"session-src","imported":true,"skipped":false,"reason":""}`}
	out, err := impExec(t, fake, "", path, "--id-policy", "preserve", "--json")
	if err != nil {
		t.Fatalf("session import --json: %v (out=%s)", err, out)
	}
	if got, _ := fake.lastParams["id_policy"].(string); got != "preserve" {
		t.Errorf("id_policy param = %q, want preserve", got)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("--json output is not valid JSON: %q", out)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("decode --json output: %v", err)
	}
	if got, _ := parsed["session_id"].(string); got != "session-src" {
		t.Errorf("json session_id = %v, want session-src", parsed["session_id"])
	}
	if imported, _ := parsed["imported"].(bool); !imported {
		t.Errorf("json imported = %v, want true", parsed["imported"])
	}
}

func TestSessionImportCLISkipped(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{resp: `{"session_id":"session-existing","imported":false,"skipped":true,"reason":"session already imported from session-src as session-existing"}`}
	out, err := impExec(t, fake, "", path)
	if err != nil {
		t.Fatalf("session import skipped: %v (out=%s)", err, out)
	}
	if !strings.Contains(out, "Skipped import:") || !strings.Contains(out, "session-existing") {
		t.Errorf("stdout = %q, want skipped report with session id", out)
	}
}

func TestSessionImportCLIStdinDash(t *testing.T) {
	fake := &impFakeClient{resp: `{"session_id":"session-new","imported":true,"skipped":false}`}
	out, err := impExec(t, fake, impTestDoc, "-")
	if err != nil {
		t.Fatalf("session import -: %v (out=%s)", err, out)
	}
	if got, _ := fake.lastParams["json"].(string); got != impTestDoc {
		t.Errorf("json param = %q, want stdin document", got)
	}
}

func TestSessionImportCLIInvalidPolicy(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{resp: `{"session_id":"session-new","imported":true,"skipped":false}`}
	_, err := impExec(t, fake, "", path, "--id-policy", "bogus")
	if err == nil {
		t.Fatalf("invalid --id-policy = nil error, want error")
	}
	if !strings.Contains(err.Error(), "id-policy") {
		t.Errorf("invalid policy error = %v, want --id-policy usage error", err)
	}
	if fake.called {
		t.Errorf("daemon dialed despite invalid --id-policy")
	}
}

func TestSessionImportCLIErrorEnvelope(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{resp: `{"error":"import session: validation: format: got \"x\", want \"meept-session-v1\""}`}
	called := false
	orig := sessionImportConnectDaemon
	sessionImportConnectDaemon = func() (transport.Client, error) { called = true; return fake, nil }
	t.Cleanup(func() { sessionImportConnectDaemon = orig })
	var buf bytes.Buffer
	cmd := newSessionImportCmd()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{path})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("error envelope = nil error, want error")
	}
	if !called {
		t.Fatalf("dial seam not called")
	}
	if !strings.Contains(err.Error(), "validation") {
		t.Errorf("error = %v, want validation error text", err)
	}
}

func TestSessionImportCLITransportError(t *testing.T) {
	path := impWriteDoc(t, impTestDoc)
	fake := &impFakeClient{callErr: errors.New("daemon unavailable")}
	if _, err := impExec(t, fake, "", path); err == nil {
		t.Fatalf("transport error = nil error, want error")
	}
}

func TestSessionImportCLIMissingFileAndArg(t *testing.T) {
	fake := &impFakeClient{resp: `{"session_id":"session-new","imported":true,"skipped":false}`}
	if _, err := impExec(t, fake, ""); err == nil {
		t.Fatalf("missing arg = nil error, want error")
	}
	if _, err := impExec(t, fake, "", filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatalf("missing file = nil error, want error")
	}
}
