//go:build e2e

// Suite acp-wire: the ACP (Agent Client Protocol) wire surface — the
// disabled-by-default posture (no subprocess on call) and the full wire
// against a REAL stub agent subprocess: catalog load, handshake, send,
// response, plus the not-found/disabled error paths.
package acpwire

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// stubAgentBin builds the fake ACP agent from internal/acp testdata —
// the same subprocess the package's own tests use, exercised here from
// OUTSIDE the package over its exported surface.
func stubAgentBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakeagent")
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/fakeagent")
	cmd.Dir = filepath.Join(repoRoot(), "internal", "acp")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fakeagent: %v\n%s", err, out)
	}
	return bin
}

// repoRoot resolves the module root relative to this file's location.
func repoRoot() string {
	_, thisFile, _, _ := runtime.Caller(0) //nolint:dogsled // identity probe
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
}

// TestACPWire_DisabledByDefault covers acp-wire-01: with [acp] enabled
// unset (the default), GetOrCreate returns the disabled sentinel and —
// the core safety property — NO subprocess is spawned even when a
// command is configured in the catalog.
func TestACPWire_DisabledByDefault(t *testing.T) {
	// Build a stub agent we can PROVE never ran: its argv points at a
	// sentinel file that would be created on spawn.
	sentinel := filepath.Join(t.TempDir(), "spawned.marker")
	stub := filepath.Join(t.TempDir(), "noop-agent.sh")
	script := "#!/bin/sh\ntouch " + sentinel + "\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}

	catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{{
		ID:      "e2e-agent",
		Command: []string{stub},
		Enabled: true,
	}}}
	// ACPConfig zero value: Enabled=false — the default posture.
	mgr := acp.NewManager(config.ACPConfig{}, catalog)

	if mgr.Enabled() {
		t.Fatal("ACP must be disabled by default")
	}
	// The catalog snapshot still lists entries (surface introspection),
	// but GetOrCreate refuses before any lookup happens.

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := mgr.GetOrCreate(ctx, "e2e-agent", t.TempDir())
	if sess != nil {
		_ = sess.Close()
		t.Fatal("disabled manager returned a live session")
	}
	if !errors.Is(err, acp.ErrDisabled) {
		t.Fatalf("GetOrCreate error = %v, want ErrDisabled", err)
	}
	// The subprocess proof: the sentinel file was never created.
	if _, statErr := os.Stat(sentinel); !os.IsNotExist(statErr) {
		t.Fatalf("a subprocess WAS spawned while ACP is disabled (sentinel: %v)", statErr)
	}
	if live := mgr.LiveSessions(); len(live) != 0 {
		t.Fatalf("disabled manager reports live sessions: %+v", live)
	}
	// Stop/StopAll are no-ops while disabled (no panic, no error surface).
	if err := mgr.Stop("e2e-agent"); err != nil {
		t.Fatalf("disabled Stop errored: %v", err)
	}
	mgr.StopAll()
}

// TestACPWire_CatalogStubAgentHandshakeSendErrors covers acp-wire-02:
// with ACP enabled, the catalog loads, the stub agent handshakes to
// ready, send round-trips the response, and the not-found/disabled agent
// errors are distinct.
func TestACPWire_CatalogStubAgentHandshakeSendErrors(t *testing.T) {
	bin := stubAgentBin(t)
	catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
		{ID: "echo-agent", Command: []string{bin, "-mode", "echo"}, Enabled: true},
		{ID: "off-agent", Command: []string{bin, "-mode", "echo"}, Enabled: false},
	}}
	mgr := acp.NewManager(config.ACPConfig{
		Enabled:        true,
		DialTimeout:    30,
		CallTimeout:    20,
		MaxAgents:      8,
		PermissionMode: "permissive",
	}, catalog)

	if !mgr.Enabled() {
		t.Fatal("manager must report enabled")
	}
	agents := mgr.Agents()
	if len(agents) != 2 {
		t.Fatalf("catalog snapshot = %d agents, want 2", len(agents))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	workdir := t.TempDir()

	// Distinct error paths first: unknown id vs disabled entry.
	if _, err := mgr.GetOrCreate(ctx, "no-such-agent", workdir); !errors.Is(err, acp.ErrAgentNotFound) {
		t.Fatalf("unknown agent = %v, want ErrAgentNotFound", err)
	}
	if _, err := mgr.GetOrCreate(ctx, "off-agent", workdir); !errors.Is(err, acp.ErrAgentDisabled) {
		t.Fatalf("disabled agent = %v, want ErrAgentDisabled", err)
	}
	if live := mgr.LiveSessions(); len(live) != 0 {
		t.Fatalf("failed lookups must not leave sessions: %+v", live)
	}

	// The happy wire: handshake → ready → send → response.
	sess, err := mgr.GetOrCreate(ctx, "echo-agent", workdir)
	if err != nil {
		t.Fatalf("GetOrCreate echo-agent: %v", err)
	}
	if sess.State() != acp.StateReady {
		t.Fatalf("post-handshake state = %v, want ready", sess.State())
	}
	sendCtx, sendCancel := context.WithTimeout(ctx, 20*time.Second)
	defer sendCancel()
	reply, err := sess.Send(sendCtx, "hello over the acp wire")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if reply != "hello over the acp wire" {
		t.Fatalf("echo reply = %q", reply)
	}

	// GetOrCreate returns the SAME live session (no second subprocess).
	again, err := mgr.GetOrCreate(ctx, "echo-agent", workdir)
	if err != nil {
		t.Fatalf("second GetOrCreate: %v", err)
	}
	if again != sess {
		t.Fatal("GetOrCreate minted a second session for a live agent")
	}
	if live := mgr.LiveSessions(); len(live) != 1 || live["echo-agent"] != acp.StateReady {
		t.Fatalf("LiveSessions = %+v, want echo-agent ready", live)
	}

	// Stop closes the session and drops it from the registry.
	if err := mgr.Stop("echo-agent"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if live := mgr.LiveSessions(); len(live) != 0 {
		t.Fatalf("sessions after Stop: %+v", live)
	}
	// StopAll idempotent.
	mgr.StopAll()
}

// stubDecisioner is the injected decision layer for the decision-mode
// scenario: scripted answer + confidence, recording the questions asked.
// It satisfies acp.Decisioner from OUTSIDE the package — the same shape
// *llm.DecisionClient satisfies (contract B: no adapter needed).
type stubDecisioner struct {
	available  bool
	answer     string
	confidence float64

	mu    sync.Mutex
	calls int
}

func (d *stubDecisioner) Available() bool { return d.available }

func (d *stubDecisioner) Ask(_ context.Context, _ llm.DecisionQuestion) (*llm.DecisionResult, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return &llm.DecisionResult{Answer: d.answer, Confidence: d.confidence}, nil
}

func (d *stubDecisioner) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// collectEvents drains a session's event stream until the given text shows
// up on a permission_decision event (or the deadline passes), returning
// everything it saw.
func collectEvents(t *testing.T, sess *acp.Session, want string, timeout time.Duration) []acp.SessionEvent {
	t.Helper()
	deadline := time.After(timeout)
	var seen []acp.SessionEvent
	for {
		select {
		case ev := <-sess.Events():
			seen = append(seen, ev)
			if ev.Kind == "permission_decision" && ev.Text == want {
				return seen
			}
		case <-deadline:
			t.Fatalf("no permission_decision %q event within %v (saw %+v)", want, timeout, seen)
			return seen
		}
	}
}

// TestACPWire_DecisionModeAllowDeny extends acp-wire-02's surface: the fake
// agent sends session/requestPermission during a prompt; the manager is in
// permission_mode "decision" with an injected stub Decisioner. An allow
// answer must select allow-once on the wire (the agent's prompt completes
// and echoes); a deny answer must cancel the request (the fake agent
// still completes its turn with a cancelled outcome — the contract is the
// reply frame, so we assert the permission_decision event + Send result).
func TestACPWire_DecisionModeAllowDeny(t *testing.T) {
	bin := stubAgentBin(t)

	run := func(t *testing.T, answer string, wantEvent string) {
		t.Helper()
		stub := &stubDecisioner{available: true, answer: answer, confidence: 1.0}
		catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
			{ID: "perm-agent", Command: []string{bin, "-mode", "permission"}, Enabled: true},
		}}
		mgr := acp.NewManager(config.ACPConfig{
			Enabled:           true,
			DialTimeout:       30,
			CallTimeout:       20,
			MaxAgents:         4,
			PermissionMode:    "decision",
			DecisionThreshold: 0.5,
		}, catalog)
		mgr.SetDecisionClient(stub)
		t.Cleanup(mgr.StopAll)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		sess, err := mgr.GetOrCreate(ctx, "perm-agent", t.TempDir())
		if err != nil {
			t.Fatalf("GetOrCreate: %v", err)
		}

		// The fake agent fires requestPermission mid-prompt; the lane's
		// decision must be observable both on the event stream and via a
		// completed wire round trip.
		sendCtx, sendCancel := context.WithTimeout(ctx, 20*time.Second)
		defer sendCancel()
		type sendRes struct {
			text string
			err  error
		}
		ch := make(chan sendRes, 1)
		go func() {
			text, err := sess.Send(sendCtx, "decide")
			ch <- sendRes{text, err}
		}()
		seen := collectEvents(t, sess, wantEvent, 15*time.Second)
		res := <-ch
		if res.err != nil {
			t.Fatalf("Send: %v", res.err)
		}
		if stub.count() != 1 {
			t.Fatalf("decisioner asked %d times, want 1", stub.count())
		}
		// The permission_request event must still be on the stream (stays,
		// now carrying the decision text on this lane).
		var sawReq bool
		for _, ev := range seen {
			if ev.Kind == "permission_request" {
				sawReq = true
			}
		}
		if !sawReq {
			t.Fatalf("permission_request event missing: %+v", seen)
		}
	}

	t.Run("allow", func(t *testing.T) { run(t, "allow", "allow") })
	t.Run("deny", func(t *testing.T) { run(t, "deny", "deny") })
}

// relayNotifier is the exported PermissionNotifier seam for the human
// relay scenario: records publishes, always reports a listener (the test
// resolves directly via the registry).
type relayNotifier struct {
	mu        sync.Mutex
	requested int
	resolved  int
}

func (n *relayNotifier) NotifyPermissionRequested(_ acp.PendingPermission) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requested++
	return true
}

func (n *relayNotifier) NotifyPermissionResolved(_ acp.PendingPermission, _, _ string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.resolved++
}

func (n *relayNotifier) counts() (requested, resolved int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.requested, n.resolved
}

// waitForPermissionEvent drains events until the given kind arrives
// (deadline fails the test) and returns the event text.
func waitForPermissionEvent(t *testing.T, sess *acp.Session, kind string, timeout time.Duration) string {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-sess.Events():
			if ev.Kind == kind {
				return ev.Text
			}
		case <-deadline:
			t.Fatalf("no %q event within %v", kind, timeout)
			return ""
		}
	}
}

// TestACPWire_HumanModeAllowDenyTimeout extends the decision-mode scenario
// shape across the subprocess path for permission_mode "human"
// (acp-human-permission-relay leaf 02): three prompts over one session —
// relay-answered allow proceeds, relay-answered deny cancels (the fake
// agent still completes its turn — the contract is the reply frame), and
// an unanswered request times out fail-closed after relay_timeout.
func TestACPWire_HumanModeAllowDenyTimeout(t *testing.T) {
	bin := stubAgentBin(t)
	rl := acp.NewRelay()
	notif := &relayNotifier{}
	catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
		{ID: "perm-agent", Command: []string{bin, "-mode", "permission"}, Enabled: true},
	}}
	mgr := acp.NewManager(config.ACPConfig{
		Enabled:        true,
		DialTimeout:    30,
		CallTimeout:    20,
		MaxAgents:      4,
		PermissionMode: "human",
		RelayTimeout:   2, // seconds — the unanswered third prompt fails closed
	}, catalog)
	mgr.SetPermissionRelay(rl, notif)
	t.Cleanup(mgr.StopAll)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sess, err := mgr.GetOrCreate(ctx, "perm-agent", t.TempDir())
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}

	// runPrompt sends one turn and waits for the relay round trip. answer
	// is the verb relayed from the harness ("" = never answer -> timeout).
	// Returns the permission_resolved event text.
	runPrompt := func(t *testing.T, text, answer string) string {
		t.Helper()
		sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
		defer sendCancel()
		ch := make(chan error, 1)
		go func() {
			_, err := sess.Send(sendCtx, text)
			ch <- err
		}()
		// The lane surfaces the pending id BEFORE the reply frame lands,
		// so the harness answerer never races the agent's block.
		id := waitForPermissionEvent(t, sess, "permission_requested", 15*time.Second)
		if id == "" {
			t.Fatal("permission_requested event must carry the pending id")
		}
		if answer != "" {
			if err := rl.Resolve(id, answer); err != nil {
				t.Fatalf("Resolve(%q, %q): %v", id, answer, err)
			}
		}
		resolvedText := waitForPermissionEvent(t, sess, "permission_resolved", 20*time.Second)
		if err := <-ch; err != nil {
			t.Fatalf("Send(%q) after %q resolution: %v", text, resolvedText, err)
		}
		return resolvedText
	}

	t.Run("allow", func(t *testing.T) {
		if got := runPrompt(t, "grant", "allow"); got != "allow" {
			t.Fatalf("permission_resolved text = %q, want allow", got)
		}
	})
	t.Run("deny", func(t *testing.T) {
		if got := runPrompt(t, "block", "deny"); got != "deny" {
			t.Fatalf("permission_resolved text = %q, want deny", got)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		if got := runPrompt(t, "ignore", ""); got != "timeout" {
			t.Fatalf("permission_resolved text = %q, want timeout", got)
		}
	})

	if got := len(mgr.PendingPermissions()); got != 0 {
		t.Fatalf("PendingPermissions after round trips = %d, want 0", got)
	}
	nReq, nRes := notif.counts()
	if nReq != 3 || nRes != 3 {
		t.Fatalf("notifier calls = %d/%d, want 3/3", nReq, nRes)
	}
}

// TestACPWire_DecisionModeFailClosed pins the fail-closed posture end to
// end: decision mode
// WITHOUT a configured Decisioner (nil seam — the daemon never wired one)
// must fail CLOSED: the request is cancelled ("no_decisioner") yet the
// wire round trip still completes (a cancelled outcome is a valid reply).
func TestACPWire_DecisionModeFailClosed(t *testing.T) {
	bin := stubAgentBin(t)
	catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
		{ID: "perm-agent", Command: []string{bin, "-mode", "permission"}, Enabled: true},
	}}
	mgr := acp.NewManager(config.ACPConfig{
		Enabled:           true,
		DialTimeout:       30,
		CallTimeout:       20,
		MaxAgents:         4,
		PermissionMode:    "decision",
		DecisionThreshold: 0.5,
	}, catalog)
	// No SetDecisionClient call — the fail-closed posture.
	t.Cleanup(mgr.StopAll)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := mgr.GetOrCreate(ctx, "perm-agent", t.TempDir())
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	sendCtx, sendCancel := context.WithTimeout(ctx, 20*time.Second)
	defer sendCancel()
	ch := make(chan error, 1)
	go func() {
		_, err := sess.Send(sendCtx, "decide")
		ch <- err
	}()
	collectEvents(t, sess, "no_decisioner", 15*time.Second)
	if err := <-ch; err != nil {
		t.Fatalf("Send after cancelled permission: %v", err)
	}
}
