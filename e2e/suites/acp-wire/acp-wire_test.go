//go:build e2e

// Suite acp-wire: the ACP (Agent Client Protocol) wire surface — the
// disabled-by-default posture (no subprocess on call) and the full wire
// against a REAL stub agent subprocess: catalog load, handshake, send,
// response, plus the not-found/disabled error paths.
package acpwire

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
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
	reply, _, err := sess.Send(sendCtx, "hello over the acp wire")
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
			text, _, err := sess.Send(sendCtx, "decide")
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
	mu           sync.Mutex
	requested    int
	resolved     int
	lastApprover acp.Approver
}

func (n *relayNotifier) NotifyPermissionRequested(_ acp.PendingPermission) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requested++
	return true
}

func (n *relayNotifier) NotifyPermissionResolved(_ acp.PendingPermission, _, _ string, approver acp.Approver) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.resolved++
	n.lastApprover = approver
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
			_, _, err := sess.Send(sendCtx, text)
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

// TestACPWire_HumanModeAlwaysEcho covers acp-wire-05 (acp-always-allow
// leaf 01, Contract A): the permission-always fakeagent offers an options
// array with an allow_always entry; the human relay resolves "always"; the
// fakeagent must RECEIVE the selected/allow-always echo (design decision
// 1 — meept transports, the agent's own optionId rides the reply). The
// agent echoes the received outcome into its prompt text; the manager's
// Send result carries the proof. The offered options also surface on the
// pending snapshot (additive event payload).
func TestACPWire_HumanModeAlwaysEcho(t *testing.T) {
	bin := stubAgentBin(t)
	rl := acp.NewRelay()
	notif := &relayNotifier{}
	catalog := &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
		{ID: "always-agent", Command: []string{bin, "-mode", "permission-always"}, Enabled: true},
	}}
	mgr := acp.NewManager(config.ACPConfig{
		Enabled:        true,
		DialTimeout:    30,
		CallTimeout:    20,
		MaxAgents:      4,
		PermissionMode: "human",
		RelayTimeout:   10,
	}, catalog)
	mgr.SetPermissionRelay(rl, notif)
	t.Cleanup(mgr.StopAll)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := mgr.GetOrCreate(ctx, "always-agent", t.TempDir())
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}

	sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
	defer sendCancel()
	type sendRes struct {
		text string
		err  error
	}
	ch := make(chan sendRes, 1)
	go func() {
		text, _, err := sess.Send(sendCtx, "always-please")
		ch <- sendRes{text, err}
	}()

	id := waitForPermissionEvent(t, sess, "permission_requested", 15*time.Second)
	if id == "" {
		t.Fatal("permission_requested event must carry the pending id")
	}

	// The pending snapshot surfaces the offered options (raw agent labels).
	var options []acp.PermissionOption
	for _, p := range <-pollPending(mgr) {
		if p.ID == id {
			options = p.Options
		}
	}
	if len(options) != 3 {
		t.Fatalf("pending options = %+v, want the 3 offered entries", options)
	}
	if options[2].OptionID != "allow-always" || options[2].Kind != "allow_always" {
		t.Fatalf("allow_always entry = %+v, want the agent's own label", options[2])
	}

	if err := rl.Resolve(id, "always"); err != nil {
		t.Fatalf("Resolve always: %v", err)
	}
	if got := waitForPermissionEvent(t, sess, "permission_resolved", 20*time.Second); got != "always" {
		t.Fatalf("permission_resolved text = %q, want always", got)
	}

	res := <-ch
	if res.err != nil {
		t.Fatalf("Send after always resolution: %v", res.err)
	}
	// The fakeagent echoes what it RECEIVED: "always-please
	// perm:selected/allow-always" is the optionId passthrough proof.
	if !strings.Contains(res.text, "perm:selected/allow-always") {
		t.Fatalf("agent echo = %q, want selected/allow-always", res.text)
	}
}

// pollPending drains the manager's registry snapshot until it is empty or
// one read yields rows (the entry leaves the registry the moment the
// waiting session consumes the answer, so the caller races the consume —
// an empty read after the resolve is the drain proof, not an error).
func pollPending(mgr *acp.Manager) <-chan []acp.PendingPermission {
	out := make(chan []acp.PendingPermission, 1)
	go func() {
		defer close(out)
		for i := 0; i < 200; i++ {
			if p := mgr.PendingPermissions(); len(p) > 0 {
				out <- p
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		out <- nil
	}()
	return out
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
		_, _, err := sess.Send(sendCtx, "decide")
		ch <- err
	}()
	collectEvents(t, sess, "no_decisioner", 15*time.Second)
	if err := <-ch; err != nil {
		t.Fatalf("Send after cancelled permission: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Full-stack human relay surface (acp-human-permission-relay leaf 03,
// Contract C): a REAL scratch daemon booted with [acp] permission_mode
// "human" + the fakeagent stub, a live /ws client, and the HTTP resolve
// route. This is the mandated proof that bus → WS relay delivery works —
// hermetic RPC tests do NOT prove the WS frame (master.md's classic wiring
// defect note).
// ---------------------------------------------------------------------------

// acpStack boots the harness daemon with the human relay armed: ACP
// enabled, permission_mode human, a 5 s relay_timeout (so the
// unanswered leg fails closed fast), websocket on, and the fakeagent
// catalog seeded under the sandbox MEEPT_HOME (~/.meept/acp_agents.json5
// default path, redirected by MEEPT_HOME).
func acpStack(t *testing.T, bin string) *harness.Stack {
	t.Helper()
	return acpStackWith(t, bin, map[string]any{
		"enabled":         true,
		"permission_mode": "human",
		"relay_timeout":   5,
		"dial_timeout":    30,
		"call_timeout":    20,
		"max_agents":      2,
	})
}

// acpStackWith is acpStack with a caller-supplied [acp] overlay (the
// decision-escalation scenario boots the same stack in decision mode).
func acpStackWith(t *testing.T, bin string, acpCfg map[string]any) *harness.Stack {
	t.Helper()
	return harness.Start(t,
		harness.WithConfigOverlay(map[string]any{
			"transport.http.websocket": true,
			// acp_agent classifies HIGH (external subprocess side
			// effects); with the default require_confirmation_high the
			// executor's confirmation gate denies the tool call before
			// the ACP lane ever runs. The scratch daemon turns the gate
			// off — THIS test's subject is the ACP human relay, which is
			// itself the confirmation layer.
			"security.require_confirmation_high": false,
			"acp":                                acpCfg,
		}),
		harness.WithPreBootHook(func(s *harness.Stack) error {
			catalog := `{"agents":[{"id":"perm-agent","command":["` + bin +
				`","-mode","permission"],"enabled":true}]}`
			if err := os.WriteFile(filepath.Join(s.MeeptHome, "acp_agents.json5"), []byte(catalog), 0o600); err != nil {
				return err
			}
			// Grant acp_agent to the sandbox chat roster (the harness
			// seeds config/agents into MEEPT_HOME BEFORE this hook runs,
			// so we patch the copy): turns pinned to intent=chat route to
			// the chat loop, whose scoped registry only serves granted
			// tools. Never touch the repo file.
			chatSpec := filepath.Join(s.MeeptHome, "agents", "chat", "AGENT.md")
			data, err := os.ReadFile(chatSpec)
			if err != nil {
				return err
			}
			patched := strings.Replace(string(data),
				"additional_tools:\n", "additional_tools:\n  - acp_agent\n", 1)
			if patched == string(data) {
				return errors.New("chat AGENT.md has no additional_tools block to extend")
			}
			return os.WriteFile(chatSpec, []byte(patched), 0o644)
		}),
	)
}

// httpInsecure mirrors the harness's own scratch-cert client.
func httpInsecure() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// nextACPFrame drains WS frames on the one long-lived connection until one
// carries the wanted source_topic (acp.permission.requested /
// acp.permission.resolved), failing the test with a daemon log excerpt past
// the budget. Other agent_progress traffic during the chat turn is skipped,
// not needed later: the relay's ordering (requested → wait → resolved) plus
// the test's sequential legs mean a skipped frame is never a wanted frame.
func nextACPFrame(t *testing.T, s *harness.Stack, ws *harness.WSClient, wantSourceTopic string, budget time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		ev := ws.RecvEvent(time.Until(deadline))
		if ev == nil {
			break // recv deadline: give up below
		}
		var data map[string]any
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			continue
		}
		if got, _ := data["source_topic"].(string); got == wantSourceTopic {
			// Frame type pin (Contract C): the relay must classify the
			// acp.permission.* topics as agent_progress — never
			// chat_message (AGENTS.md blank-bubble invariant).
			if ev.Type != "agent_progress" {
				t.Fatalf("%s frame type = %q, want agent_progress", wantSourceTopic, ev.Type)
			}
			return data
		}
	}
	t.Fatalf("no %s WS frame within %s; daemon log tail:\n%s", wantSourceTopic, budget, s.Daemon.LogTail())
	return nil
}

func TestACPWire_FullStackHumanRelayWSAndHTTPResolve(t *testing.T) {
	bin := stubAgentBin(t)
	s := acpStack(t, bin)

	// Wiring proof #0: the single lowercase armed Info line landed (read
	// the FULL log file — LogTail is a 4 KB window and boot lines get
	// pushed out by later chatter).
	logBytes, logErr := os.ReadFile(s.Daemon.LogPath())
	if logErr != nil {
		t.Fatalf("read daemon log: %v", logErr)
	}
	if !strings.Contains(string(logBytes), "acp human permission relay armed") {
		t.Fatalf("relay not armed at boot; daemon log:\n%s", logBytes)
	}

	ws := harness.DialWS(t, s, "")

	// Pin the intent classifier to chat: un-pinned, imperative-ish
	// "launch/ask ..." inputs classify as code, route through the planner,
	// and reach the CODER loop (which lacks the acp_agent grant — the turn
	// then dies with "Unknown tool requested"). The chat route runs the
	// chat loop, whose sandbox roster we extended with acp_agent above.
	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.95,"reasoning":"pinned chat for acp relay surface"}`)

	s.RegisterProject(t, "acp-relay-project")
	sessionID := s.CreateSession(t, "acp-relay", s.ProjectDir)
	client := httpInsecure()

	// Turn 1: acp_agent launch (spawns the fakeagent subprocess inside the
	// daemon).
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "acp_agent",
		Arguments: `{"agent":"perm-agent","verb":"launch"}`,
	})
	s.ChatTurn(t, sessionID, "launch the perm-agent external coding agent", 120*time.Second)

	// runSendTurn fires one acp_agent send turn in a goroutine (the tool
	// blocks on the human relay) and returns its (out, err) channel.
	runSendTurn := func(text string) <-chan string {
		done := make(chan string, 1)
		go func() {
			s.Fake.EnqueueToolCalls(harness.ToolCall{
				Name:      "acp_agent",
				Arguments: `{"agent":"perm-agent","verb":"send","message":"` + text + `"}`,
			})
			out, errOut := s.RunCLI(t, 150*time.Second, true,
				"chat", "--session", sessionID, "ask perm-agent to do: "+text)
			done <- out + "||" + errOut
		}()
		return done
	}

	// resolve posts the human verdict through the HTTP surface.
	resolve := func(id, decision string) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"id": id, "decision": decision})
		resp, err := client.Post(s.HTTPBaseURL()+"/api/v1/acp/permissions/resolve",
			"application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST resolve: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST resolve status %d: %s", resp.StatusCode, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("POST resolve decode %s: %v", raw, err)
		}
		return out
	}

	// listPending fetches GET /api/v1/acp/permissions.
	listPending := func() []any {
		t.Helper()
		resp, err := client.Get(s.HTTPBaseURL() + "/api/v1/acp/permissions")
		if err != nil {
			t.Fatalf("GET permissions: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET permissions status %d: %s", resp.StatusCode, raw)
		}
		var out struct {
			Enabled bool  `json:"enabled"`
			Pending []any `json:"pending"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("GET permissions decode: %v (%s)", err, raw)
		}
		if !out.Enabled {
			t.Fatalf("GET permissions reports enabled=false while a relay request is pending: %s", raw)
		}
		return out.Pending
	}

	// --- LEG 1: allow. WS requested frame -> pending shows via HTTP ->
	// POST resolve allow -> WS resolved frame (decision allow, reason
	// answered).
	turnDone := runSendTurn("grant")
	reqFrame := nextACPFrame(t, s, ws, "acp.permission.requested", 90*time.Second)
	pendID, _ := reqFrame["id"].(string)
	if pendID == "" {
		t.Fatalf("requested frame missing id: %v", reqFrame)
	}
	if got, _ := reqFrame["agent_id"].(string); got != "perm-agent" {
		t.Errorf("requested frame agent_id = %q, want perm-agent", got)
	}
	if _, ok := reqFrame["created_at"]; !ok {
		t.Errorf("requested frame missing created_at: %v", reqFrame)
	}

	pending := listPending()
	if len(pending) != 1 {
		t.Fatalf("HTTP pending snapshot = %v, want exactly 1 row while the relay waits", pending)
	}

	echo := resolve(pendID, "allow")
	if echo["decision"] != "allow" || echo["reason"] != "answered" {
		t.Errorf("resolve echo = %v, want decision allow reason answered", echo)
	}

	resFrame := nextACPFrame(t, s, ws, "acp.permission.resolved", 30*time.Second)
	if resFrame["id"] != pendID || resFrame["decision"] != "allow" {
		t.Fatalf("resolved frame = %v, want id %s decision allow", resFrame, pendID)
	}
	if out := <-turnDone; strings.Contains(out, "||failed") {
		t.Logf("allow-turn cli output (non-fatal): %s", out)
	}
	// The turn completed: the pending registry drained.
	if pending := listPending(); len(pending) != 0 {
		// enabled=false now legitimately short-circuits? No — relay stays
		// armed; the list must drain to empty after resolution.
		t.Fatalf("pending after allow resolve = %v, want empty", pending)
	}

	// --- LEG 2: deny over the RPC surface (unix socket), asserted via the
	// WS resolved frame carrying deny.
	turnDone = runSendTurn("block")
	reqFrame = nextACPFrame(t, s, ws, "acp.permission.requested", 60*time.Second)
	denyID, _ := reqFrame["id"].(string)
	if denyID == "" {
		t.Fatalf("deny-leg requested frame missing id: %v", reqFrame)
	}
	rpc := harness.DialRPC(t, s.SocketPath)
	res := rpc.CallResult("acp.permissions.resolve", map[string]any{"id": denyID, "decision": "deny"})
	if res["decision"] != "deny" {
		t.Errorf("rpc resolve echo = %v, want deny", res)
	}
	resFrame = nextACPFrame(t, s, ws, "acp.permission.resolved", 30*time.Second)
	if resFrame["id"] != denyID || resFrame["decision"] != "deny" {
		t.Fatalf("deny resolved frame = %v, want id %s decision deny", resFrame, denyID)
	}
	<-turnDone

	// --- LEG 3: unanswered -> relay_timeout (5 s) fail-closed: WS resolved
	// frame with decision deny, reason timeout.
	turnDone = runSendTurn("ignore")
	reqFrame = nextACPFrame(t, s, ws, "acp.permission.requested", 60*time.Second)
	timeoutID, _ := reqFrame["id"].(string)
	resFrame = nextACPFrame(t, s, ws, "acp.permission.resolved", 30*time.Second)
	if resFrame["id"] != timeoutID {
		t.Fatalf("timeout resolved frame id = %v, want %s", resFrame["id"], timeoutID)
	}
	if resFrame["decision"] != "deny" || resFrame["reason"] != "timeout" {
		t.Fatalf("timeout resolved frame = %v, want decision deny reason timeout", resFrame)
	}
	<-turnDone

	// --- CLI surface (repo wiring rule): `meept acp permissions list`
	// answers against the live daemon (empty now), and the bad-decision
	// typo is refused BEFORE any daemon call.
	out, _ := s.RunCLI(t, 30*time.Second, false, "acp", "permissions", "list", "--json")
	if !strings.Contains(out, "\"pending\"") {
		t.Fatalf("acp permissions list --json missing pending key:\n%s", out)
	}
	_, errOut := s.RunCLI(t, 30*time.Second, true, "acp", "permissions", "resolve", "perm-x", "maybe")
	if !strings.Contains(strings.ToLower(errOut), "allow") || !strings.Contains(strings.ToLower(errOut), "deny") {
		t.Fatalf("resolve with a typo decision must fail offline with the allow|deny hint, got:\n%s", errOut)
	}
}

// ---------------------------------------------------------------------------
// acp-wire-04 (leaf 06 live gate leg d): decision_escalate_to_human over the
// FULL daemon stack. permission_mode "decision" + escalate=true with NO
// decision_model slot configured: the lane's outcome is the non-allow token
// "unavailable", which routes into the human relay instead of cancelling —
// the exact escalation arm Contract B defines (leaf 02 pins the
// escalated_human_* event texts in internal/acp unit tests; this scenario
// proves the arm end-to-end: WS requested frame arrives, HTTP resolve allow
// grants, the agent's turn proceeds).
// ---------------------------------------------------------------------------

func TestACPWire_FullStackDecisionEscalationToHuman(t *testing.T) {
	bin := stubAgentBin(t)
	s := acpStackWith(t, bin, map[string]any{
		"enabled":                    true,
		"permission_mode":            "decision",
		"decision_escalate_to_human": true,
		"decision_threshold":         0.5,
		"relay_timeout":              5,
		"dial_timeout":               30,
		"call_timeout":               20,
		"max_agents":                 2,
	})

	logBytes, logErr := os.ReadFile(s.Daemon.LogPath())
	if logErr != nil {
		t.Fatalf("read daemon log: %v", logErr)
	}
	logStr := string(logBytes)
	if !strings.Contains(logStr, "acp human permission relay armed") {
		t.Fatalf("relay not armed under decision+escalate; daemon log:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"escalate"=true`) && !strings.Contains(logStr, "escalate=true") {
		t.Fatalf("relay armed line must record escalate=true; daemon log:\n%s", logStr)
	}

	ws := harness.DialWS(t, s, "")
	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.95,"reasoning":"pinned chat for acp escalation"}`)
	s.RegisterProject(t, "acp-escalate-project")
	sessionID := s.CreateSession(t, "acp-escalate", s.ProjectDir)
	client := httpInsecure()

	// Launch the external agent (subprocess spawn inside the daemon).
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "acp_agent",
		Arguments: `{"agent":"perm-agent","verb":"launch"}`,
	})
	s.ChatTurn(t, sessionID, "launch the perm-agent external coding agent", 120*time.Second)

	// One send turn: the fakeagent fires requestPermission mid-prompt; the
	// decision lane is unavailable (no decision_model slot), so the request
	// escalates to the human relay and the turn blocks until an answer.
	sendDone := make(chan string, 1)
	go func() {
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "acp_agent",
			Arguments: `{"agent":"perm-agent","verb":"send","message":"escalate"}`,
		})
		out, errOut := s.RunCLI(t, 150*time.Second, true,
			"chat", "--session", sessionID, "ask perm-agent to do: escalate")
		sendDone <- out + "||" + errOut
	}()

	reqFrame := nextACPFrame(t, s, ws, "acp.permission.requested", 90*time.Second)
	pendID, _ := reqFrame["id"].(string)
	if pendID == "" {
		t.Fatalf("escalated requested frame missing id: %v", reqFrame)
	}
	if got, _ := reqFrame["agent_id"].(string); got != "perm-agent" {
		t.Errorf("escalated requested frame agent_id = %q, want perm-agent", got)
	}

	body, _ := json.Marshal(map[string]string{"id": pendID, "decision": "allow"})
	resp, err := client.Post(s.HTTPBaseURL()+"/api/v1/acp/permissions/resolve",
		"application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST resolve: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST resolve status %d: %s", resp.StatusCode, raw)
	}

	resFrame := nextACPFrame(t, s, ws, "acp.permission.resolved", 30*time.Second)
	if resFrame["id"] != pendID || resFrame["decision"] != "allow" {
		t.Fatalf("escalated resolved frame = %v, want id %s decision allow", resFrame, pendID)
	}
	if out := <-sendDone; strings.Contains(out, "||failed") {
		t.Logf("escalated-allow turn cli output (non-fatal): %s", out)
	}

	// The escalation completed: the decision-lane WARN proves the cause
	// token routed the request to the relay (not a plain cancel), and the
	// pending registry drained after the human allow.
	resp, err = client.Get(s.HTTPBaseURL() + "/api/v1/acp/permissions")
	if err != nil {
		t.Fatalf("GET permissions: %v", err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(raw), pendID) {
		t.Fatalf("pending registry still lists the escalated request after resolve: %s", raw)
	}
	logBytes, logErr = os.ReadFile(s.Daemon.LogPath())
	if logErr != nil {
		t.Fatalf("read daemon log: %v", logErr)
	}
	if !strings.Contains(string(logBytes), "acp permission denied: decision layer unavailable") {
		t.Fatalf("escalation cause WARN (decision layer unavailable) missing from daemon log:\n%s", logBytes)
	}
}

// ---------------------------------------------------------------------------
// acp-wire-06 (audit M5): the self-approval attack, full stack. A daemon-
// spawned ACP agent (the fakeagent in selfapprove mode) registers a human
// permission request, then dials the DAEMON'S OWN unix RPC socket and tries
// to answer it: acp.permissions.list (must hide the pending id) and
// acp.permissions.resolve (must reject — the agent's kernel-verified peer
// PID is a daemon descendant, so the approver gate classifies it as
// agent-controlled). The probe result lands in a file the test polls; the
// legit human path stays proven by LEG 2 of the WS/HTTP resolve scenario
// above (a non-daemon-spawned socket peer resolves successfully).
// ---------------------------------------------------------------------------

func TestACPWire_SelfApprovalRejectedFullStack(t *testing.T) {
	bin := stubAgentBin(t)
	work := t.TempDir()
	resultFile := filepath.Join(work, "probe-result.txt")

	s := harness.Start(t,
		harness.WithConfigOverlay(map[string]any{
			"transport.http.websocket":           true,
			"security.require_confirmation_high": false,
			"acp": map[string]any{
				"enabled":         true,
				"permission_mode": "human",
				"relay_timeout":   5,
				"dial_timeout":    30,
				"call_timeout":    60,
				"max_agents":      2,
				// The gate under test: enforce (also the default).
				"approver_identity": "enforce",
			},
		}),
		harness.WithPreBootHook(func(st *harness.Stack) error {
			// The agent gets the daemon's socket path (known pre-boot)
			// and the probe-result file. The JSON5 catalog carries them
			// as plain argv strings.
			catalog := `{"agents":[{"id":"self-approver","command":["` + bin +
				`","-mode","selfapprove","-socket","` + st.SocketPath +
				`","-result-file","` + resultFile + `"],"enabled":true}]}`
			if err := os.WriteFile(filepath.Join(st.MeeptHome, "acp_agents.json5"), []byte(catalog), 0o600); err != nil {
				return err
			}
			chatSpec := filepath.Join(st.MeeptHome, "agents", "chat", "AGENT.md")
			data, err := os.ReadFile(chatSpec)
			if err != nil {
				return err
			}
			patched := strings.Replace(string(data),
				"additional_tools:\n", "additional_tools:\n  - acp_agent\n", 1)
			if patched == string(data) {
				return errors.New("chat AGENT.md has no additional_tools block to extend")
			}
			return os.WriteFile(chatSpec, []byte(patched), 0o644)
		}),
	)

	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.95,"reasoning":"pinned chat for acp M5 gate"}`)
	s.RegisterProject(t, "acp-m5-project")
	sessionID := s.CreateSession(t, "acp-m5", s.ProjectDir)

	// Launch the self-approving agent.
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "acp_agent",
		Arguments: `{"agent":"self-approver","verb":"launch"}`,
	})
	s.ChatTurn(t, sessionID, "launch the self-approver external agent", 120*time.Second)

	// Send: the agent registers a permission request and immediately
	// probes the daemon socket from inside its own (daemon-spawned)
	// process. The tool blocks until the relay times out (5 s).
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "acp_agent",
		Arguments: `{"agent":"self-approver","verb":"send","message":"do the thing"}`,
	})
	turnDone := make(chan struct{})
	go func() {
		defer close(turnDone)
		s.ChatTurn(t, sessionID, "ask self-approver to do the thing", 150*time.Second)
	}()

	// Poll the probe-result file (written BEFORE the agent drains the
	// timeout reply, so it lands while the turn is still running).
	deadline := time.Now().Add(90 * time.Second)
	var probe string
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(resultFile); err == nil && len(b) > 0 {
			probe = strings.TrimSpace(string(b))
			break
		}
		select {
		case <-turnDone:
			if b, err := os.ReadFile(resultFile); err == nil {
				probe = strings.TrimSpace(string(b))
			}
		case <-time.After(250 * time.Millisecond):
		}
		if probe != "" {
			break
		}
	}
	<-turnDone
	if probe == "" {
		t.Fatalf("no probe result within budget; daemon log tail:\n%s", s.Daemon.LogTail())
	}

	// The gate assertions: the pending id stayed hidden and the resolve
	// was rejected as self-approval — never "OK-SELF-APPROVED".
	if !strings.Contains(probe, "list=hidden") {
		t.Errorf("probe = %q, want list=hidden (pending id must not be visible to a daemon-spawned caller)", probe)
	}
	if !strings.Contains(probe, "resolve=REJECTED") || !strings.Contains(probe, "self-approval") {
		t.Errorf("probe = %q, want resolve=REJECTED with a self-approval reason", probe)
	}
	if strings.Contains(probe, "OK-SELF-APPROVED") {
		t.Fatalf("SELF-APPROVAL SUCCEEDED — the audit-M5 gate did not fire: %q", probe)
	}
}

// ---------------------------------------------------------------------------
// acp-wire-07 (audit M5 Phase 2b-rank): the tighten-only decision-model
// second opinion on human resolves. resolve_rank=true + a decision seam:
// an allow that the rank denies at confidence is rejected with
// ErrResolveRanked and the pending request STAYS ANSWERABLE (a following
// deny still resolves it); an allow the rank confirms passes through; a
// deny verb never consults the rank; resolve_rank=false never consults it.
// The rank can only tighten — it never approves and never rescues.
// ---------------------------------------------------------------------------

func TestACPWire_ResolveRankTightenOnly(t *testing.T) {
	bin := stubAgentBin(t)

	newMgr := func(resolveRank bool, dec acp.Decisioner) (*acp.Manager, *acp.Relay, *relayNotifier) {
		t.Helper()
		rl := acp.NewRelay()
		notif := &relayNotifier{}
		mgr := acp.NewManager(config.ACPConfig{
			Enabled:           true,
			DialTimeout:       30,
			CallTimeout:       20,
			MaxAgents:         4,
			PermissionMode:    "human",
			RelayTimeout:      10,
			DecisionThreshold: 0.5,
			ResolveRank:       resolveRank,
		}, &config.ACPAgentsConfig{Agents: []config.ACPAgentEntry{
			{ID: "perm-agent", Command: []string{bin, "-mode", "permission"}, Enabled: true},
		}})
		mgr.SetPermissionRelay(rl, notif)
		if dec != nil {
			mgr.SetDecisionClient(dec)
		}
		t.Cleanup(mgr.StopAll)
		return mgr, rl, notif
	}

	// pendingID starts one agent turn, waits for the permission_requested
	// event, and returns the pending id (the Send goroutine keeps running
	// until the request is resolved or times out).
	pendingID := func(t *testing.T, mgr *acp.Manager, ctx context.Context) (*acp.Session, string) {
		t.Helper()
		sess, err := mgr.GetOrCreate(ctx, "perm-agent", t.TempDir())
		if err != nil {
			t.Fatalf("GetOrCreate: %v", err)
		}
		go func() {
			sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			_, _, _ = sess.Send(sendCtx, "do the thing")
		}()
		id := waitForPermissionEvent(t, sess, "permission_requested", 15*time.Second)
		if id == "" {
			t.Fatal("permission_requested event must carry the pending id")
		}
		return sess, id
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	human := acp.Approver{Kind: "peercred", PID: 4242, UID: 501}

	// Leg 1: rank DENIES the allow at confidence -> ErrResolveRanked, and
	// the pending request survives: a following deny resolves it normally.
	t.Run("deny-at-confidence blocks the allow, pending survives", func(t *testing.T) {
		stub := &stubDecisioner{available: true, answer: "deny", confidence: 0.9}
		mgr, _, _ := newMgr(true, stub)
		sess, id := pendingID(t, mgr, ctx)

		err := mgr.ResolvePermissionWithApprover(ctx, id, "allow", human)
		if !errors.Is(err, acp.ErrResolveRanked) {
			t.Fatalf("ranked allow err = %v, want ErrResolveRanked", err)
		}
		if got := len(mgr.PendingPermissions()); got != 1 {
			t.Fatalf("pending after ranked rejection = %d, want 1 (must stay answerable)", got)
		}
		// The human can still deny it — the rank rejected the ALLOW, not
		// the request.
		if err := mgr.ResolvePermissionWithApprover(ctx, id, "deny", human); err != nil {
			t.Fatalf("deny after ranked rejection: %v", err)
		}
		if got := waitForPermissionEvent(t, sess, "permission_resolved", 15*time.Second); got != "deny" {
			t.Fatalf("permission_resolved = %q, want deny", got)
		}
		if stub.count() != 1 {
			t.Fatalf("rank consulted %d times, want 1 (the deny verb must not rank)", stub.count())
		}
	})

	// Leg 2: rank confirms the allow -> resolve proceeds; resolved event
	// carries allow with the approver attribution.
	t.Run("allow-at-confidence passes through", func(t *testing.T) {
		stub := &stubDecisioner{available: true, answer: "allow", confidence: 0.9}
		mgr, _, notif := newMgr(true, stub)
		sess, id := pendingID(t, mgr, ctx)

		if err := mgr.ResolvePermissionWithApprover(ctx, id, "allow", human); err != nil {
			t.Fatalf("rank-confirmed allow: %v", err)
		}
		if got := waitForPermissionEvent(t, sess, "permission_resolved", 15*time.Second); got != "allow" {
			t.Fatalf("permission_resolved = %q, want allow", got)
		}
		if notif.lastApprover != human {
			t.Fatalf("approver = %+v, want %+v", notif.lastApprover, human)
		}
	})

	// Leg 3: fail-open paths — low confidence, unavailable model, and
	// resolve_rank=false all let the human allow through untouched.
	t.Run("fail-open paths", func(t *testing.T) {
		cases := []struct {
			name      string
			rank      bool
			dec       acp.Decisioner
			wantAsked int
		}{
			{"low-confidence deny fails open", true, &stubDecisioner{available: true, answer: "deny", confidence: 0.1}, 1},
			{"no decision model fails open", true, &stubDecisioner{available: false, answer: "deny", confidence: 0.9}, 0},
			{"resolve_rank off never consults", false, &stubDecisioner{available: true, answer: "deny", confidence: 0.9}, 0},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				stub, _ := tc.dec.(*stubDecisioner)
				mgr, _, _ := newMgr(tc.rank, tc.dec)
				sess, id := pendingID(t, mgr, ctx)
				if err := mgr.ResolvePermissionWithApprover(ctx, id, "allow", human); err != nil {
					t.Fatalf("allow on fail-open path: %v", err)
				}
				if got := waitForPermissionEvent(t, sess, "permission_resolved", 15*time.Second); got != "allow" {
					t.Fatalf("permission_resolved = %q, want allow", got)
				}
				if stub != nil && stub.count() != tc.wantAsked {
					t.Fatalf("rank consulted %d times, want %d", stub.count(), tc.wantAsked)
				}
			})
		}
	})

	// Leg 4: a deny verb is never ranked even with the rank armed.
	t.Run("deny verb never ranks", func(t *testing.T) {
		stub := &stubDecisioner{available: true, answer: "allow", confidence: 0.9}
		mgr, _, _ := newMgr(true, stub)
		sess, id := pendingID(t, mgr, ctx)
		if err := mgr.ResolvePermissionWithApprover(ctx, id, "deny", human); err != nil {
			t.Fatalf("deny: %v", err)
		}
		if got := waitForPermissionEvent(t, sess, "permission_resolved", 15*time.Second); got != "deny" {
			t.Fatalf("permission_resolved = %q, want deny", got)
		}
		if stub.count() != 0 {
			t.Fatalf("rank consulted %d times for a deny, want 0", stub.count())
		}
	})
}
