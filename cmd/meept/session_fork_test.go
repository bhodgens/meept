package main

// Focused CLI tests for `meept session fork` (leaf 02-fork-surfaces/01).

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
)

type forkRPC struct {
	method string
	params map[string]any
}

type forkFakeClient struct {
	transport.Client
	calls      []forkRPC
	forkResp   string
	recentResp string
	callErr    error
}

func (f *forkFakeClient) Call(method string, params any) (json.RawMessage, error) {
	rec := forkRPC{method: method}
	if m, ok := params.(map[string]any); ok {
		rec.params = m
	}
	f.calls = append(f.calls, rec)
	if f.callErr != nil {
		return nil, f.callErr
	}
	switch method {
	case "session.get_most_recent":
		resp := f.recentResp
		if resp == "" {
			resp = `{"id":"session-recent"}`
		}
		return json.RawMessage(resp), nil
	case "session.fork":
		resp := f.forkResp
		if resp == "" {
			resp = `{"new_session_id":"session-forked","session":{"id":"session-forked","name":"x"}}`
		}
		return json.RawMessage(resp), nil
	default:
		return nil, errors.New("unexpected rpc: " + method)
	}
}

func (f *forkFakeClient) Close() error { return nil }

func forkExec(t *testing.T, client *forkFakeClient, args ...string) (string, error) {
	t.Helper()
	orig := sessionForkConnectDaemon
	sessionForkConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionForkConnectDaemon = orig })

	var buf bytes.Buffer
	cmd := newSessionForkCmd()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	execErr := cmd.Execute()
	return buf.String(), execErr
}

func forkFindCall(calls []forkRPC, method string) *forkRPC {
	for i := range calls {
		if calls[i].method == method {
			return &calls[i]
		}
	}
	return nil
}

func TestSessionForkCmdRegistered(t *testing.T) {
	root := newSessionCmd()
	found := false
	for _, c := range root.Commands() {
		if c.Name() == "fork" {
			found = true
			if c.Flags().Lookup("session") == nil {
				t.Errorf("`session fork` missing --session flag")
			}
			if c.Flags().Lookup("name") == nil {
				t.Errorf("`session fork` missing --name flag")
			}
		}
	}
	if !found {
		t.Fatalf("`session fork` subcommand not registered under session")
	}
}

func TestSessionForkCmdExplicitSession(t *testing.T) {
	fake := &forkFakeClient{
		forkResp: `{"new_session_id":"session-new","session":{"id":"session-new","name":"x"}}`,
	}
	out, err := forkExec(t, fake, "42", "--session", "s1", "--name", "x")
	if err != nil {
		t.Fatalf("session fork: %v (out=%s)", err, out)
	}

	forkCall := forkFindCall(fake.calls, "session.fork")
	if forkCall == nil {
		t.Fatalf("session.fork was not called; calls=%+v", fake.calls)
	}
	if got, _ := forkCall.params["session_id"].(string); got != "s1" {
		t.Errorf("session_id param = %v, want s1", forkCall.params["session_id"])
	}
	if got, _ := forkCall.params["from_message_id"].(int64); got != 42 {
		t.Errorf("from_message_id param = %v, want 42", forkCall.params["from_message_id"])
	}
	if got, _ := forkCall.params["name"].(string); got != "x" {
		t.Errorf("name param = %v, want x", forkCall.params["name"])
	}
	if forkFindCall(fake.calls, "session.get_most_recent") != nil {
		t.Errorf("explicit --session should not resolve most recent")
	}
	if !strings.Contains(out, "session-new") {
		t.Errorf("output missing new session id: %q", out)
	}
	if !strings.Contains(out, "forked session from message 42") {
		t.Errorf("output missing fork header: %q", out)
	}
}

func TestSessionForkCmdDefaultsToMostRecent(t *testing.T) {
	fake := &forkFakeClient{
		recentResp: `{"id":"session-recent"}`,
		forkResp:   `{"new_session_id":"session-new","session":{"id":"session-new","name":""}}`,
	}
	out, err := forkExec(t, fake, "7")
	if err != nil {
		t.Fatalf("session fork default session: %v (out=%s)", err, out)
	}

	if forkFindCall(fake.calls, "session.get_most_recent") == nil {
		t.Fatalf("session.get_most_recent was not called; calls=%+v", fake.calls)
	}
	forkCall := forkFindCall(fake.calls, "session.fork")
	if forkCall == nil {
		t.Fatalf("session.fork was not called; calls=%+v", fake.calls)
	}
	if got, _ := forkCall.params["session_id"].(string); got != "session-recent" {
		t.Errorf("session_id param = %v, want session-recent", forkCall.params["session_id"])
	}
	if got, _ := forkCall.params["from_message_id"].(int64); got != 7 {
		t.Errorf("from_message_id param = %v, want 7", forkCall.params["from_message_id"])
	}
}

func TestSessionForkCmdInvalidMessageID(t *testing.T) {
	fake := &forkFakeClient{}
	if _, err := forkExec(t, fake, "abc"); err == nil {
		t.Fatalf("invalid message id = nil error, want error")
	} else if !strings.Contains(err.Error(), "invalid message id") {
		t.Errorf("error = %v, want invalid message id", err)
	}
	if len(fake.calls) != 0 {
		t.Errorf("invalid message id should not call RPC; calls=%+v", fake.calls)
	}
}

func TestSessionForkCmdTransportError(t *testing.T) {
	fake := &forkFakeClient{callErr: errors.New("daemon unavailable")}
	if _, err := forkExec(t, fake, "42", "--session", "s1"); err == nil {
		t.Fatalf("transport error = nil error, want error")
	}
}
