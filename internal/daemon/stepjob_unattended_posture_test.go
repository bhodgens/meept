package daemon

// C6 async-lane posture pin (leaf 03-unattended-perms multi-lane
// follow-up). The step-job processor must arm the EXECUTING loop from the
// task's unattended_posture metadata (the channel StrategicPlanner.Plan
// writes, beside model_override/turn_difficulty) so the executor posture
// gate sees the declaration while the step's tools run, and must clear it
// when the job returns — a task-scoped loop survives the step, and a
// latched posture would silently enforce on later jobs.
//
// The processor's chatter observes the loop's posture AT the run (the
// same value executeToolCallsUngated threads onto the tool context).
// D2 half: a task row with no posture block never arms the loop.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
)

// postureStepChatter records the loop posture it runs under and answers
// with plain text (no tools — the turn completes in one call).
type postureStepChatter struct {
	loop       *agent.AgentLoop
	seenDuring []tools.UnattendedPosture
}

func (c *postureStepChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	if c.loop != nil {
		c.seenDuring = append(c.seenDuring, c.loop.GetUnattendedPosture())
	}
	return &llm.Response{Content: "step done", Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (c *postureStepChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *postureStepChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "posture-step-chatter"}
}

// stepTaskWithMetadata creates a task row carrying the given metadata.
func stepTaskWithMetadata(t *testing.T, ts *task.Store, id string, meta map[string]any) {
	t.Helper()
	tk := task.NewTask("c6 step task", "c6 step probe")
	tk.ID = id
	if meta != nil {
		raw, err := json.Marshal(meta)
		if err != nil {
			t.Fatalf("marshal metadata: %v", err)
		}
		tk.Metadata = raw
	}
	if err := ts.Update(tk); err != nil {
		t.Fatalf("update task %s metadata: %v", id, err)
	}
}

func TestStepJobArmsUnattendedPostureOneShot(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)

	const taskID = "task-c6-step"
	seedTestTask(t, ts, taskID, nil)
	stepTaskWithMetadata(t, ts, taskID, map[string]any{
		"unattended_posture": map[string]any{
			"source":     "scheduler",
			"job_id":     "job-c6-async",
			"permission": "read-only",
		},
	})

	chatter := &postureStepChatter{}
	loop := agent.NewAgentLoop("sess-c6-step", t.TempDir(),
		agent.WithLoopLogger(testLogger(t)),
		agent.WithTaskStore(ts),
		agent.WithLLMChatter(chatter),
	)
	t.Cleanup(loop.Close)
	chatter.loop = loop
	p.agentLoop = loop

	job := &queue.Job{
		ID:      "job-c6-step",
		TaskID:  taskID,
		Payload: stepJobPayload(t, "step-c6-1", taskID, "run the c6 probe"),
	}
	if _, err := p.Process(context.Background(), job); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(chatter.seenDuring) == 0 {
		t.Fatal("chatter never ran — the step loop was never exercised")
	}
	for i, posture := range chatter.seenDuring {
		if posture.Source != "scheduler" || posture.JobID != "job-c6-async" || posture.Permission != "read-only" {
			t.Errorf("call %d: step loop posture during run = %+v, want the armed scheduler posture", i, posture)
		}
	}
	// One-shot: after the job the loop must not latch the posture.
	if after := loop.GetUnattendedPosture(); after.Source != "" {
		t.Errorf("loop posture after Process = %+v, want zero (deferred clear)", after)
	}
}

func TestStepJobNoPostureLeavesLoopUnarmed(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)

	const taskID = "task-c6-clean"
	seedTestTask(t, ts, taskID, nil)
	// Metadata WITHOUT the posture block (every interactive task).
	stepTaskWithMetadata(t, ts, taskID, map[string]any{"turn_difficulty": 2})

	chatter := &postureStepChatter{}
	loop := agent.NewAgentLoop("sess-c6-clean", t.TempDir(),
		agent.WithLoopLogger(testLogger(t)),
		agent.WithTaskStore(ts),
		agent.WithLLMChatter(chatter),
	)
	t.Cleanup(loop.Close)
	chatter.loop = loop
	p.agentLoop = loop

	job := &queue.Job{
		ID:      "job-c6-clean",
		TaskID:  taskID,
		Payload: stepJobPayload(t, "step-c6-2", taskID, "run the interactive probe"),
	}
	if _, err := p.Process(context.Background(), job); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(chatter.seenDuring) == 0 {
		t.Fatal("chatter never ran")
	}
	for i, posture := range chatter.seenDuring {
		if posture.Source != "" {
			t.Errorf("call %d: interactive step armed a posture: %+v (D2 violation)", i, posture)
		}
	}
	if after := loop.GetUnattendedPosture(); after.Source != "" {
		t.Errorf("loop posture after Process = %+v, want zero", after)
	}
}
