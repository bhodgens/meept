package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
)

// Pins for bughunt 2026-12-08 D F1/F2 (CLI surface): `meept session list
// --origin` validates its values BEFORE the daemon dial — an unknown value
// is a usage error naming the valid set and never reaches the wire; a valid
// value passes through to session.list as the origin_any allow-list;
// absent --origin stays "no filter" (no origin_any key).
//
// Non-vacuous: removing the ValidateOrigins call from newSessionListCmd
// fails TestSessionListOriginFlagInvalidNeverDials (the fake then records a
// session.list call instead of the command erroring), and breaking the
// origins→origin_any passthrough fails TestSessionListOriginFlagPassesThrough.

// fakeSessionListClient records session.list params.
type fakeSessionListClient struct {
	transport.Client // nil-embedded; only Call/Close are used
	lastMethod       string
	lastParams       map[string]any
}

func (f *fakeSessionListClient) Call(method string, params any) (json.RawMessage, error) {
	f.lastMethod = method
	if m, ok := params.(map[string]any); ok {
		f.lastParams = m
	}
	return json.Marshal(map[string]any{"sessions": []any{}})
}

func (f *fakeSessionListClient) Close() error { return nil }

func execSessionList(t *testing.T, client *fakeSessionListClient, args ...string) (string, error) {
	t.Helper()
	orig := sessionListConnectDaemon
	sessionListConnectDaemon = func() (transport.Client, error) { return client, nil }
	t.Cleanup(func() { sessionListConnectDaemon = orig })

	var out bytes.Buffer
	cmd := newSessionListCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestSessionListOriginFlagInvalidNeverDials(t *testing.T) {
	f := &fakeSessionListClient{}
	_, err := execSessionList(t, f, "--origin", "nonsense")
	if err == nil {
		t.Fatal("unknown --origin must error, got nil")
	}
	if got := err.Error(); !containsAll(got, "nonsense", "valid origins") {
		t.Fatalf("error must name the bad value and the valid set, got: %v", err)
	}
	if f.lastMethod != "" {
		t.Fatalf("invalid --origin must fail BEFORE the daemon dial, but %s was called", f.lastMethod)
	}
}

func TestSessionListOriginFlagPassesThrough(t *testing.T) {
	f := &fakeSessionListClient{}
	_, err := execSessionList(t, f, "--origin", "tui,cli", "--limit", "10")
	if err != nil {
		t.Fatalf("valid --origin must succeed, got: %v", err)
	}
	if f.lastMethod != "session.list" {
		t.Fatalf("expected session.list call, got %q", f.lastMethod)
	}
	got, ok := f.lastParams["origin_any"].([]string)
	if !ok || len(got) != 2 || got[0] != "tui" || got[1] != "cli" {
		t.Fatalf("origin_any passthrough broken: %#v (params %v)", f.lastParams["origin_any"], f.lastParams)
	}
	if f.lastParams["limit"] != 10 {
		t.Fatalf("limit not passed alongside origin_any: %v", f.lastParams)
	}
}

func TestSessionListOriginFlagAbsentMeansNoFilter(t *testing.T) {
	f := &fakeSessionListClient{}
	_, err := execSessionList(t, f)
	if err != nil {
		t.Fatalf("absent --origin must succeed, got: %v", err)
	}
	if _, has := f.lastParams["origin_any"]; has {
		t.Fatalf("absent --origin must send NO origin_any (lists everything), got %v", f.lastParams)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !bytes.Contains([]byte(s), []byte(sub)) {
			return false
		}
	}
	return true
}
