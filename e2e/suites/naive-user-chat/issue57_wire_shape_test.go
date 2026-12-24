//go:build e2e

// Issue #57 close-out scenario (manifest scenario naive-user-chat-11).
//
// The live-model naive-user T1/A4 failures had ONE measured dominant
// cause (2026-09-22/23 campaign): the local LFM2.5-8B answered the
// "create hello.txt" step in prose instead of calling file_write, the
// unbacked guard nudged, the model repeated, convergence aborted. The
// landed fixes: config-tier (temperature 0.1 + tool_choice "required",
// ce6dfbdda) and loop-tier (exemplar section, iteration-1 prefill,
// nudge-time prefill retry — 6bf9b3ca2/70ade51c2).
//
// A LIVE N-run pass rate is not reproducible at close-out (endpoint down;
// booting runtimes out of scope), so this scenario runs the FULL daemon
// stack against an LFM-shaped fake and records what actually reaches the
// wire:
//
//	G1  the config-tier fix DOES reach the executor request (temp 0.1 on
//	    the wire through the resolver -> SwitchModel lane);
//	G2  the artifact lands (T1/A4 shape holds on the hermetic twin);
//	G3  RESIDUAL PIN (documented wiring gap, follow-up filed): the
//	    loop-side executor gates never fire on registry-created step
//	    loops — createLoop (internal/agent/registry.go) builds the loop
//	    WITHOUT WithAgentSpec(spec), so l.spec is nil for every
//	    dispatched step job and the three spec.Role == RoleExecutor gates
//	    (tool_choice=required mark, LFM exemplar section, iteration-1
//	    assistant prefill) are dead in production. If the wiring is
//	    fixed, THIS test fails at the residual assertions — update it to
//	    the desired shape then (they are marked with FIX-AFTER-WIRING).
package naiveuserchat

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// lfmShapedModelsHook renames the harness fake to the shipped LFM GGUF
// name and pins the production sampling keys, so the daemon behaves like
// the live local-gguf/lfm-8b-gguf entry (internal/llm/issue57_closeout_pins_test.go
// asserts the REAL config carries the same values).
func lfmShapedModelsHook(models string) string {
	out := strings.Replace(models, `"name": "fake-model"`, `"name": "LFM2.5-8B-A1B-Q4_K_M.gguf"`, 1)
	out = strings.Replace(out, `"temperature": 0.7`, `"temperature": 0.1, "tool_choice": "required"`, 1)
	if out == models || !strings.Contains(out, `"tool_choice": "required"`) {
		panic("issue57 hook: harness models template drifted — update the replacement anchors")
	}
	return out
}

// execReqFor finds the coder step's streaming request: tools include
// file_write AND the last user message carries the step description.
// (The planner loop also ships tool definitions; the step-text filter
// disambiguates.) Returns nil when no request matches.
func execReqFor(s *harness.Stack) map[string]any {
	for _, req := range s.Fake.Requests() {
		stream, _ := req["stream"].(bool)
		if !stream {
			continue
		}
		tools, _ := req["tools"].([]any)
		found := false
		for _, tdef := range tools {
			m, _ := tdef.(map[string]any)
			fn, _ := m["function"].(map[string]any)
			if name, _ := fn["name"].(string); name == "file_write" {
				found = true
			}
		}
		if !found {
			continue
		}
		msgs, _ := req["messages"].([]any)
		if len(msgs) == 0 {
			continue
		}
		last, _ := msgs[len(msgs)-1].(map[string]any)
		text, _ := last["content"].(string)
		if strings.Contains(text, "hello.txt") {
			return req
		}
	}
	return nil
}

func TestIssue57_LFMWireShapeOnExecutorTurn(t *testing.T) {
	s := harness.Start(t,
		harness.WithExtraEnv(map[string]string{"MEEPT_DISABLE_DIGEST_CONTEXT": "1"}),
		harness.WithModelsHook(lfmShapedModelsHook),
	)
	s.RegisterProject(t, "e2e-project")
	sessionID := s.CreateSession(t, "e2e-issue57", s.ProjectDir)

	helloPath := s.ProjectDir + "/hello.txt"

	// T1 verbatim from the live script / naive-user-chat-01.
	classifierPin(s, "code")
	s.Fake.SetPlannerResponse(`{"steps":[{"description":"create the file hello.txt containing the word hello","tool_hint":"file_write","depends_on":[]}]}`)
	s.Fake.SetPostToolText("Created hello.txt at " + helloPath + " containing the word hello.")
	s.Fake.EnqueueFileWrite("call-i57-t1", helloPath, "hello")

	reply := s.ChatTurn(t, sessionID, turn1, 180*time.Second)
	assertReplyShape(t, "t1", reply)

	// G2: the artifact landed — the A4 core the live tier measures. The
	// hermetic fake always tool-calls, so this proves the FLOW; the live
	// coin-flip is the model tier's problem.
	data, err := os.ReadFile(helloPath)
	if err != nil {
		t.Fatalf("G2: hello.txt was not created through the LFM-shaped stack: %v\nreply: %s\ndaemon log tail:\n%s",
			err, reply, s.Daemon.LogTail())
	}
	if strings.TrimSpace(string(data)) != "hello" {
		t.Fatalf("G2: hello.txt content = %q, want %q", data, "hello")
	}

	execReq := execReqFor(s)
	if execReq == nil {
		t.Fatalf("no streaming coder-step request carrying file_write was observed\nreply: %q\ndaemon log tail:\n%s",
			reply, s.Daemon.LogTail())
	}

	// G1: the config-tier fix reaches the wire on the step request.
	if temp, _ := execReq["temperature"].(float64); temp != 0.1 {
		t.Errorf("G1: step request temperature = %v, want 0.1 (ce6dfbdda through resolver -> SwitchModel)", execReq["temperature"])
	}

	// G3: RESIDUAL — the loop-side executor gates. These assert the
	// CURRENT (broken) shape: registry createLoop never passes
	// WithAgentSpec(spec), so l.spec == nil on every dispatched step job
	// and the executor branches (internal/agent/loop_reasoning_cycle.go
	// line ~621, tool_exemplar.go line ~53) are unreachable in production.
	// FIX-AFTER-WIRING: when the follow-up wires the spec onto registry
	// loops, flip all three to the positive assertions and keep them.
	if tc, _ := execReq["tool_choice"].(string); tc == "required" {
		t.Error("FIX-AFTER-WIRING: tool_choice now reaches the step request — the spec wiring was fixed; flip this to a positive assertion (and the exemplar/prefill checks below)")
	} else {
		t.Logf("residual (documented, follow-up issue): tool_choice=%q despite cfg tool_choice=required — executor gate dead (l.spec nil on registry loops)", tc)
	}
	msgs, _ := execReq["messages"].([]any)
	sawExemplar := false
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		role, _ := mm["role"].(string)
		text, _ := mm["content"].(string)
		if role == "system" && strings.Contains(text, "How to act with tools") {
			sawExemplar = true
		}
	}
	if sawExemplar {
		t.Error("FIX-AFTER-WIRING: exemplar section now reaches the step prompt — flip this to a positive assertion")
	} else {
		t.Log("residual (documented, follow-up issue): exemplar section absent from the step system prompt — same dead executor gate")
	}
	if len(msgs) > 0 {
		last, _ := msgs[len(msgs)-1].(map[string]any)
		role, _ := last["role"].(string)
		content, _ := last["content"].(string)
		if role == "assistant" && strings.HasPrefix(content, `{"name": "file_write"`) {
			t.Error("FIX-AFTER-WIRING: iteration-1 assistant prefill now rides the step request — flip this to a positive assertion")
		} else {
			t.Logf("residual (documented, follow-up issue): no assistant prefill on the first step request (last role=%q) — executor gate dead", role)
		}
	}
}
