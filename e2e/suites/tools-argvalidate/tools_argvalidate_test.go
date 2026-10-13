//go:build e2e

// Package toolsargvalidate exercises the registry-level argument-validation
// boundary through REAL agent turns: a scripted call with missing, ill-typed,
// or empty required arguments must be rejected BEFORE the tool runs — with an
// error text naming the argument — and with zero side effects.
//
// Coverage map (manifest scenarios):
//
//	tools-argvalidate-01  missing required arg, no side effect      — TestMissingRequiredArgRejectedBeforeExecution
//	tools-argvalidate-02  wrong-type arg text                       — TestWrongTypeArgRejectedWithTypeMismatchText
//	tools-argvalidate-03  empty-after-trim arg, no network dial     — TestEmptyRequiredArgRejectedWithoutNetworkDial
//	tools-argvalidate-04  unknown tool name                         — TestUnknownToolNameReturnsRecoverableError
//	tools-argvalidate-05  indexed schema mode + tool_view expansion — TestIndexedSchemaModeStubsAndToolViewExpands
package toolsargvalidate

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// toolResultTexts collects the content of every role=tool message the daemon
// has ever sent back to the fake LLM.
func toolResultTexts(f *harness.FakeLLM) []string {
	var out []string
	for _, body := range f.Requests() {
		msgs, _ := body["messages"].([]any)
		for _, m := range msgs {
			msg, ok := m.(map[string]any)
			if !ok {
				continue
			}
			if role, _ := msg["role"].(string); role == "tool" {
				if c, _ := msg["content"].(string); c != "" {
					out = append(out, c)
				}
			}
		}
	}
	return out
}

func toolResultsJoined(f *harness.FakeLLM) string {
	return strings.Join(toolResultTexts(f), "\n")
}

// mkCodeSession boots a stack, registers the project, binds the session.
func mkCodeSession(t *testing.T, name string) *harness.Stack {
	t.Helper()
	s := harness.Start(t)
	s.RegisterProject(t, "e2e-project")
	_ = s.CreateSession(t, name, s.ProjectDir)
	return s
}

// assertRejectionEnvelope verifies one tool-result envelope carries a failure
// (success=false) whose error text contains every given substring.
//
// Tool content arrives wrapped in the untrusted-content fence
// (<<<TOOL_OUTPUT:id>>> ... <<<END_TOOL_OUTPUT>>>, added at
// Conversation.AddToolResult by the untrusted-markers plan) — strip it
// before parsing the envelope JSON.
func assertRejectionEnvelope(t *testing.T, f *harness.FakeLLM, wantParts ...string) {
	t.Helper()
	for _, raw := range toolResultTexts(f) {
		raw = stripToolOutputFence(raw)
		var env struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil || !env.Success {
			if err == nil && env.Error != "" {
				all := true
				for _, p := range wantParts {
					if !strings.Contains(env.Error, p) {
						all = false
					}
				}
				if all {
					return // found the expected rejection
				}
			}
		}
	}
	t.Fatalf("no rejection envelope containing %v; results:\n%s", wantParts, toolResultsJoined(f))
}

// stripToolOutputFence removes a surrounding tool-output untrusted-content
// fence if present, returning the inner payload unchanged otherwise.
func stripToolOutputFence(s string) string {
	const endTag = "<<<END_TOOL_OUTPUT>>>"
	if !strings.HasPrefix(s, "<<<TOOL_OUTPUT:") || !strings.HasSuffix(s, endTag) {
		return s
	}
	interior := s[len("<<<TOOL_OUTPUT:") : len(s)-len(endTag)]
	if i := strings.Index(interior, ">>>"); i >= 0 {
		return strings.TrimSpace(interior[i+len(">>>"):])
	}
	return s
}

// tools-argvalidate-01: task_create{} is rejected before execution; no task
// row may appear in tasks.db.
func TestMissingRequiredArgRejectedBeforeExecution(t *testing.T) {
	s := mkCodeSession(t, "arg-missing")
	sessionID := s.CreateSession(t, "arg-missing", s.ProjectDir)

	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "task_create",
		Arguments: `{}`,
	})

	s.ChatTurn(t, sessionID,
		"Create a report task entry for the quarterly audit file using the task tool right now",
		120*time.Second)

	assertRejectionEnvelope(t, s.Fake, "task_create", "name", "missing")

	// No side effect: the rejected create must not have landed a row.
	// (The turn itself may dispatch a bookkeeping task, so assert no row is
	// NAMED like a tool-created task — the tool-created name would be absent
	// here since no name arg existed; instead verify no row appeared with the
	// tool-create signature. We assert the envelope, plus that tasks.db was
	// not polluted with an empty-named task.)
	for _, task := range harness.Tasks(t, s.TasksDBPath()) {
		if strings.TrimSpace(task.Name) == "" {
			t.Fatalf("empty-named task row created despite rejection: %+v", task)
		}
	}
}

// tools-argvalidate-02: a wrong-typed required argument is rejected with the
// type-mismatch text.
func TestWrongTypeArgRejectedWithTypeMismatchText(t *testing.T) {
	s := mkCodeSession(t, "arg-type")
	sessionID := s.CreateSession(t, "arg-type", s.ProjectDir)

	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "memory_store",
		Arguments: `{"content":123,"type":"episodic"}`,
	})

	s.ChatTurn(t, sessionID,
		"Write a note file about the audit, but first store this in memory exactly as scripted",
		120*time.Second)

	assertRejectionEnvelope(t, s.Fake, "memory_store", "content", "wrong type", "want string", "got number")
}

// tools-argvalidate-03: a required argument that is empty after TrimSpace
// fails the gate BEFORE any network dial — the local test server must record
// zero hits. web_fetch rides the chat lane (the chat agent holds the grant).
func TestEmptyRequiredArgRejectedWithoutNetworkDial(t *testing.T) {
	s := harness.Start(t)
	s.RegisterProject(t, "e2e-project")
	sessionID := s.CreateSession(t, "arg-empty", s.ProjectDir)

	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("should never be fetched"))
	}))
	defer target.Close()

	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.95,"reasoning":"pinned chat"}`)
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "web_fetch",
		Arguments: `{"url":"   "}`,
	})

	s.ChatTurn(t, sessionID,
		"Fetch the contents of "+target.URL+" and tell me what the page says",
		120*time.Second)

	assertRejectionEnvelope(t, s.Fake, "web_fetch", "url", "empty")

	if got := hits.Load(); got != 0 {
		t.Fatalf("target server was hit %d times; the empty-arg gate must run before any dial", got)
	}
}

// tools-argvalidate-04: an unknown tool name returns a recoverable
// "unknown tool" result (not a crash, not a hang).
func TestUnknownToolNameReturnsRecoverableError(t *testing.T) {
	s := mkCodeSession(t, "arg-unknown")
	sessionID := s.CreateSession(t, "arg-unknown", s.ProjectDir)

	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "definitely_not_a_real_tool_xyz",
		Arguments: `{"path":"whatever.txt"}`,
	})

	s.ChatTurn(t, sessionID,
		"Create a report file using the definitely_not_a_real_tool_xyz tool, then finish",
		120*time.Second)

	res := toolResultsJoined(s.Fake)
	if !strings.Contains(res, "unknown tool: definitely_not_a_real_tool_xyz") {
		t.Fatalf("unknown-tool result text missing; results:\n%s", res)
	}
}

// tools-argvalidate-05: with the default indexed schema mode, non-core tools
// are stubbed to empty property schemas while always-full tools keep their
// complete parameter schemas in the offered definitions.
func TestIndexedSchemaModeStubsAndAlwaysFull(t *testing.T) {
	s := mkCodeSession(t, "arg-schema")
	sessionID := s.CreateSession(t, "arg-schema", s.ProjectDir)

	// Offered definitions: task_create (NOT in DefaultAlwaysFullTools) must
	// be stubbed; file_write (always full) must keep its real properties.
	// Scan every tool-bearing request: different lanes (planner, executor)
	// offer different tool subsets, so each assertion may be witnessed in a
	// different request.
	schemas := func() (stubProps int, fileWriteHasProps bool, offered int) {
		for _, body := range s.Fake.Requests() {
			rawTools, ok := body["tools"].([]any)
			if !ok || len(rawTools) == 0 {
				continue
			}
			seen := map[string]bool{}
			for _, rt := range rawTools {
				tool, ok := rt.(map[string]any)
				if !ok {
					continue
				}
				fn, _ := tool["function"].(map[string]any)
				name, _ := fn["name"].(string)
				if seen[name] {
					continue
				}
				seen[name] = true
				params, _ := fn["parameters"].(map[string]any)
				props, _ := params["properties"].(map[string]any)
				offered++
				switch name {
				case "task_create":
					if len(props) == 0 {
						stubProps++
					}
				case "file_write":
					if _, ok := props["path"]; ok {
						if _, ok := props["content"]; ok {
							fileWriteHasProps = true
						}
					}
				}
			}
		}
		return stubProps, fileWriteHasProps, offered
	}

	// A real turn: the scripted file_write exercises the always-full schema
	// end to end (the model's call matches the full schema the stub list
	// claims to offer).
	artifact := filepath.Join(s.ProjectDir, "schema-probe.txt")
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "file_write",
		Arguments: `{"path":"` + artifact + `","content":"schema probe","direct":true}`,
	})

	s.ChatTurn(t, sessionID,
		"Create a config report file named schema-probe.txt containing the line schema probe",
		120*time.Second)

	gotStub, gotFull, offered := schemas()
	if offered == 0 {
		t.Fatal("no tool definitions were offered to the executor turn")
	}
	if gotStub == 0 {
		t.Fatal("indexed mode did not stub task_create's offered schema to empty properties")
	}
	if !gotFull {
		t.Fatal("always-full tool file_write lost its parameter properties under indexed mode")
	}

	// End state: the write really happened.
	data, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("artifact %s not created: %v", artifact, err)
	}
	if got := strings.TrimSpace(string(data)); got != "schema probe" {
		t.Fatalf("artifact content = %q, want %q", got, "schema probe")
	}
}

// tools-argvalidate-05 (expansion leg): a mid-turn tool_view call expands the
// full schema. tool_view is granted to the coder in the default roster
// (config/agents) and mapped to platform_read in ToolActionMap, so the
// per-agent filtered registry exposes it on the pinned code lane and the
// expansion result carries the full definition JSON.
func TestToolViewExpandsStubbedSchemaMidTurn(t *testing.T) {
	s := mkCodeSession(t, "arg-toolview")
	sessionID := s.CreateSession(t, "arg-toolview", s.ProjectDir)

	// A mid-turn tool_view{task_create} call. The result envelope must carry
	// task_create's FULL definition — the required "name" property among
	// them — proving the expansion reads full fidelity from the registry
	// even while indexed mode stubs the offered schema.
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "tool_view",
		Arguments: `{"name":"task_create"}`,
	})

	s.ChatTurn(t, sessionID,
		"Before writing the report, look up the full schema of the task_create tool with tool_view, then summarize what arguments it takes",
		120*time.Second)

	// The expanded definition arrives as a JSON-escaped string inside the
	// result envelope — match on the escaped key sequences.
	res := toolResultsJoined(s.Fake)
	if strings.Contains(res, "unknown tool: tool_view") {
		t.Fatalf("tool_view not exposed to the coder roster agent; results:\n%s", res)
	}
	if !strings.Contains(res, `\"name\":\"task_create\"`) {
		t.Fatalf("tool_view result missing the expanded task_create definition; results:\n%s", res)
	}
	if !strings.Contains(res, `\"required\":[\"name\"]`) {
		t.Fatalf("tool_view result missing the required-property list of the expanded schema; results:\n%s", res)
	}
}
