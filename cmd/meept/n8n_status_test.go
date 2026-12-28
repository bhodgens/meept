package main

// bughunt0927 B-L1: `meept n8n status` used to short-circuit on the CLI's own
// config and print "no sweeper, registry, or breaker is running" without ever
// dialing the daemon — a wrong operational claim whenever the daemon runs
// with a different MEEPT_HOME, a --config flag, or a since-edited file. These
// pins require the daemon reply to win, and require the local-config fallback
// to be labelled as such instead of claiming liveness.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
)

// fakeN8nClient is the daemon-dial stand-in (pattern: plans_state_revise_test.go).
type fakeN8nClient struct {
	transport.Client // nil-embedded; only Call/Close are reached
	responses        map[string]json.RawMessage
	calls            []string
}

func (f *fakeN8nClient) Call(method string, params any) (json.RawMessage, error) {
	f.calls = append(f.calls, method)
	if raw, ok := f.responses[method]; ok {
		return raw, nil
	}
	return json.RawMessage(`{}`), nil
}

func (f *fakeN8nClient) Close() error { return nil }

// stubN8nDaemon swaps the n8n daemon-dial seam for the duration of the test.
func stubN8nDaemon(t *testing.T, client transport.Client, dialErr error) *fakeN8nClient {
	t.Helper()
	fake, ok := client.(*fakeN8nClient)
	if ok {
		fake.calls = nil
	}
	prev := n8nConnectDaemon
	n8nConnectDaemon = func() (transport.Client, error) {
		if dialErr != nil {
			return nil, dialErr
		}
		return client, nil
	}
	t.Cleanup(func() { n8nConnectDaemon = prev })
	return fake
}

// n8nStatusHome isolates MEEPT_HOME for the config-loading fallback.
func n8nStatusHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("HOME", home)
	return home
}

// TestN8nStatusDaemonIsAuthoritative: the CLI's config says disabled (the
// default), the daemon says it is live. The daemon wins, and it was asked.
func TestN8nStatusDaemonIsAuthoritative(t *testing.T) {
	n8nStatusHome(t)
	fake := stubN8nDaemon(t, &fakeN8nClient{responses: map[string]json.RawMessage{
		"n8n.status": json.RawMessage(`{"configured":true,"breaker":"closed","workflows":2,"registry":{"published":1,"drift":0}}`),
	}}, nil)

	var out bytes.Buffer
	if err := runN8nStatus(&out); err != nil {
		t.Fatalf("runN8nStatus: %v (daemon answered, so no error is expected)", err)
	}
	got := out.String()
	if len(fake.calls) != 1 || fake.calls[0] != "n8n.status" {
		t.Fatalf("daemon calls = %v, want exactly [n8n.status]: a CLI-local short circuit must not skip the dial", fake.calls)
	}
	for _, want := range []string{"configured:  true", "breaker:     closed", "registry:    1 published, 0 drifted"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q; got %q", want, got)
		}
	}
}

// TestN8nStatusUnreachableIsLabelled: with the daemon down and the local
// config disabled, the verb still exits 0 but must not claim the subsystem is
// dark — it says it could not ask.
func TestN8nStatusUnreachableIsLabelled(t *testing.T) {
	n8nStatusHome(t)
	stubN8nDaemon(t, nil, errDialStub)

	var out bytes.Buffer
	if err := runN8nStatus(&out); err != nil {
		t.Fatalf("runN8nStatus with local enabled=false and daemon down: %v, want nil", err)
	}
	got := out.String()
	if strings.Contains(got, "no sweeper, registry, or breaker is running") {
		t.Errorf("output claims liveness from local config alone; got %q", got)
	}
	if !strings.Contains(got, "daemon not reachable") {
		t.Errorf("output must say the daemon was not reachable; got %q", got)
	}
}

// TestN8nStatusUnreachableLocalEnabledStillErrors keeps the retry/abandon
// contract: an enabled local block with no daemon is an error, not a report.
func TestN8nStatusUnreachableLocalEnabledStillErrors(t *testing.T) {
	home := n8nStatusHome(t)
	body := `{"n8n": {"enabled": true}}`
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	stubN8nDaemon(t, nil, errDialStub)

	var out bytes.Buffer
	if err := runN8nStatus(&out); err == nil {
		t.Fatalf("runN8nStatus with local enabled=true and daemon down: nil error, want the dial failure; out=%q", out.String())
	}
}

// errDialStub stands in for a refused daemon socket.
var errDialStub = errors.New("dial unix /run/meept.sock: connect: no such file or directory")
