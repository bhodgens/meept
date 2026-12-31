package tui

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/tui/models"
)

// TestEveryBuiltinCommandHasHandler pins that every command registered in
// sharedclient.builtinCommands (what IsBuiltin gates on and autocomplete
// offers) is actually handled: executeSync must never fall into the
// "unknown command" default for a registered builtin. This is the /task
// regression (registered + documented but unhandled, returning
// "unknown command: task"). A nil-RPC handler returning "not connected to
// daemon" counts as handled; only the unknown-command default fails.
func TestEveryBuiltinCommandHasHandler(t *testing.T) {
	h := NewCommandHandler(nil, WithChatModelGetter(func() *models.ChatModel { return nil }))
	for _, name := range sharedclient.BuiltinCommands() {
		t.Run(name, func(t *testing.T) {
			res := h.executeSync(&SlashCommand{Name: name})
			if res == nil {
				t.Fatalf("executeSync(/%s) = nil result", name)
			}
			if strings.HasPrefix(res.Output, "unknown command") {
				t.Fatalf("/%s is registered in builtinCommands but unhandled: %q", name, res.Output)
			}
		})
	}
}

// TestTaskAliasMatchesTasks pins that /task and /tasks produce identical
// results (docs/reference/cli.md advertises /task as an alias of /tasks).
func TestTaskAliasMatchesTasks(t *testing.T) {
	h := NewCommandHandler(nil)
	args := []string{"running"}
	taskRes := h.executeSync(&SlashCommand{Name: "task", Args: args})
	tasksRes := h.executeSync(&SlashCommand{Name: "tasks", Args: args})
	if taskRes.Output != tasksRes.Output || taskRes.IsError != tasksRes.IsError {
		t.Fatalf("/task = {%q,%v}, /tasks = {%q,%v}; alias must match",
			taskRes.Output, taskRes.IsError, tasksRes.Output, tasksRes.IsError)
	}
	if strings.HasPrefix(taskRes.Output, "unknown command") {
		t.Fatalf("/task still unhandled: %q", taskRes.Output)
	}
}

// newForkCommandHandler wires a CommandHandler to a gateCallStub-backed RPC
// client whose current session is sessionID. The stub records every request
// so /fork assertions can check the session.fork params.
func newForkCommandHandler(t *testing.T, stub *gateCallStub, sessionID string) *CommandHandler {
	t.Helper()
	client := NewRPCClient(stub.socketPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("connect fork stub: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return NewCommandHandler(client, WithSessionIDGetter(func() string { return sessionID }))
}

// forkCalls returns the recorded session.fork calls.
func forkCalls(stub *gateCallStub) []gateStubCall {
	var out []gateStubCall
	for _, c := range stub.recorded() {
		if c.method == "session.fork" {
			out = append(out, c)
		}
	}
	return out
}

// T1: bare /fork resolves the leaf message via session.get (leaf id 7 for
// session s1) and calls session.fork with {session_id: s1, from_message_id: 7}.
func TestCommandHandler_ForkLeaf(t *testing.T) {
	stub := newGateCallStub(t)
	stub.setResult("session.get", map[string]any{"id": "s1", "leaf_message_id": 7})
	stub.setResult("session.fork", map[string]any{"new_session_id": "s1-fork"})
	h := newForkCommandHandler(t, stub, "s1")

	res := h.executeSync(&SlashCommand{Name: "fork"})
	if res == nil {
		t.Fatal("executeSync(/fork) = nil result")
	}
	if res.IsError {
		t.Fatalf("/fork returned an error: %q", res.Output)
	}
	if !strings.Contains(res.Output, "forked session s1-fork") {
		t.Errorf("/fork output = %q, want it to name the forked session s1-fork", res.Output)
	}
	// E-01: the fork becomes the active session (the app switches to
	// SwitchSessionID and refreshes the session list).
	if res.SwitchSessionID != "s1-fork" {
		t.Errorf("/fork SwitchSessionID = %q, want s1-fork (the fork must be switched to)", res.SwitchSessionID)
	}

	sawGet := false
	for _, c := range stub.recorded() {
		if c.method == "session.get" {
			sawGet = true
			if id, _ := c.params["id"].(string); id != "s1" {
				t.Errorf("session.get id = %v, want s1", c.params["id"])
			}
		}
	}
	if !sawGet {
		t.Error("/fork without a message id must resolve the leaf via session.get")
	}

	calls := forkCalls(stub)
	if len(calls) != 1 {
		t.Fatalf("session.fork calls = %d, want 1 (%v)", len(calls), stub.recorded())
	}
	if got, _ := calls[0].params["session_id"].(string); got != "s1" {
		t.Errorf("session.fork session_id = %v, want s1", calls[0].params["session_id"])
	}
	if got, _ := calls[0].params["from_message_id"].(float64); got != 7 {
		t.Errorf("session.fork from_message_id = %v, want 7", calls[0].params["from_message_id"])
	}
	if got, _ := calls[0].params["name"].(string); got != "" {
		t.Errorf("session.fork name = %v, want empty", calls[0].params["name"])
	}
}

// T1: /fork 9 myname forks at message id 9 with name myname and does not
// fetch the session to resolve a leaf.
func TestCommandHandler_ForkMessageID(t *testing.T) {
	stub := newGateCallStub(t)
	stub.setResult("session.fork", map[string]any{"new_session_id": "s1-fork2"})
	h := newForkCommandHandler(t, stub, "s1")

	res := h.executeSync(&SlashCommand{Name: "fork", Args: []string{"9", "myname"}})
	if res == nil {
		t.Fatal("executeSync(/fork 9 myname) = nil result")
	}
	if res.IsError {
		t.Fatalf("/fork 9 myname returned an error: %q", res.Output)
	}
	if !strings.Contains(res.Output, "forked session s1-fork2") {
		t.Errorf("/fork output = %q, want it to name the forked session s1-fork2", res.Output)
	}
	if gateStubCalled(stub, "session.get") {
		t.Error("/fork <message-id> must not call session.get to resolve a leaf")
	}

	calls := forkCalls(stub)
	if len(calls) != 1 {
		t.Fatalf("session.fork calls = %d, want 1 (%v)", len(calls), stub.recorded())
	}
	if got, _ := calls[0].params["session_id"].(string); got != "s1" {
		t.Errorf("session.fork session_id = %v, want s1", calls[0].params["session_id"])
	}
	if got, _ := calls[0].params["from_message_id"].(float64); got != 9 {
		t.Errorf("session.fork from_message_id = %v, want 9", calls[0].params["from_message_id"])
	}
	if got, _ := calls[0].params["name"].(string); got != "myname" {
		t.Errorf("session.fork name = %v, want myname", got)
	}
}

// E-02: a non-numeric first argument is the new session's NAME on a leaf
// fork (previously /fork my-name failed with "invalid message id: my-name"
// even though the advertised syntax shows [name]).
func TestCommandHandler_ForkBareName(t *testing.T) {
	stub := newGateCallStub(t)
	stub.setResult("session.get", map[string]any{"id": "s1", "leaf_message_id": 7})
	stub.setResult("session.fork", map[string]any{"new_session_id": "s1-named"})
	h := newForkCommandHandler(t, stub, "s1")

	res := h.executeSync(&SlashCommand{Name: "fork", Args: []string{"my-fork", "branch"}})
	if res == nil {
		t.Fatal("executeSync(/fork my-fork branch) = nil result")
	}
	if res.IsError {
		t.Fatalf("/fork my-fork branch returned an error: %q", res.Output)
	}
	if !strings.Contains(res.Output, "forked session s1-named") {
		t.Errorf("/fork output = %q, want it to name the forked session s1-named", res.Output)
	}
	if res.SwitchSessionID != "s1-named" {
		t.Errorf("/fork SwitchSessionID = %q, want s1-named", res.SwitchSessionID)
	}
	if !gateStubCalled(stub, "session.get") {
		t.Error("/fork <name> must resolve the leaf via session.get")
	}
	calls := forkCalls(stub)
	if len(calls) != 1 {
		t.Fatalf("session.fork calls = %d, want 1 (%v)", len(calls), stub.recorded())
	}
	if got, _ := calls[0].params["from_message_id"].(float64); got != 7 {
		t.Errorf("session.fork from_message_id = %v, want 7 (leaf)", got)
	}
	if got, _ := calls[0].params["name"].(string); got != "my-fork branch" {
		t.Errorf("session.fork name = %q, want %q", got, "my-fork branch")
	}
}

// E-02: a numeric non-positive first argument is still rejected as an
// invalid message id (not silently treated as a name).
func TestCommandHandler_ForkInvalidID(t *testing.T) {
	stub := newGateCallStub(t)
	h := newForkCommandHandler(t, stub, "s1")

	res := h.executeSync(&SlashCommand{Name: "fork", Args: []string{"0"}})
	if res == nil || !res.IsError {
		t.Fatalf("/fork 0 = %#v, want an error", res)
	}
	if res.Output != "invalid message id: 0" {
		t.Errorf("/fork 0 output = %q, want invalid message id: 0", res.Output)
	}
	if len(forkCalls(stub)) != 0 {
		t.Errorf("session.fork must not be called for an invalid id; calls=%v", stub.recorded())
	}
}

// T2: a session with no messages (nil leaf_message_id) gives a clear
// "no messages to fork" error and never calls session.fork.
func TestCommandHandler_ForkNoLeaf(t *testing.T) {
	stub := newGateCallStub(t)
	stub.setResult("session.get", map[string]any{"id": "s1"})
	h := newForkCommandHandler(t, stub, "s1")

	res := h.executeSync(&SlashCommand{Name: "fork"})
	if res == nil {
		t.Fatal("executeSync(/fork) = nil result")
	}
	if !res.IsError {
		t.Fatalf("/fork without a leaf must error; got %q", res.Output)
	}
	if res.Output != "no messages to fork" {
		t.Errorf("/fork without a leaf output = %q, want %q", res.Output, "no messages to fork")
	}
	if len(forkCalls(stub)) != 0 {
		t.Errorf("session.fork must not be called without a leaf; calls=%v", stub.recorded())
	}
}

// T3: /help lists /fork, /help fork documents it (lowercase), and
// autocomplete (sharedclient.BuiltinCommands / IsBuiltin) offers it.
func TestCommandHandler_ForkHelpAndAutocomplete(t *testing.T) {
	h := NewCommandHandler(nil)

	general := h.executeSync(&SlashCommand{Name: "help"})
	if !strings.Contains(general.Output, "/fork") {
		t.Errorf("general help does not list /fork: %q", general.Output)
	}

	specific := h.executeSync(&SlashCommand{Name: "help", Args: []string{"fork"}})
	if specific.IsError {
		t.Fatalf("/help fork = error: %q", specific.Output)
	}
	if !strings.Contains(specific.Output, "usage: /fork") {
		t.Errorf("/help fork output missing usage line: %q", specific.Output)
	}
	if strings.ToLower(specific.Output) != specific.Output {
		t.Errorf("/help fork output is not lowercase (UI rule):\n%s", specific.Output)
	}

	found := false
	for _, name := range sharedclient.BuiltinCommands() {
		if name == "fork" {
			found = true
		}
	}
	if !found {
		t.Error("/fork not registered in sharedclient.builtinCommands (autocomplete will not offer it)")
	}
	if !IsBuiltin("fork") {
		t.Error("IsBuiltin(fork) = false, want true")
	}
}
