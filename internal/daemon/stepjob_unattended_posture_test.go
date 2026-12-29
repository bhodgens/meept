package daemon

// C6 async-lane posture pins (leaf 03-unattended-perms multi-lane
// follow-up; bughunt 2026-12-27 C-01). The step-job processor must deliver
// the task's unattended_posture metadata (the channel
// StrategicPlanner.Plan writes, beside model_override/turn_difficulty) to
// the executor posture gate for THAT execution.
//
// C-01 class: the task-scoped loop is SHARED by every concurrent step job
// of one task (registry.GetForTask returns the same *AgentLoop), so the
// posture may never be a latch on the loop — a sibling job's arm or
// deferred clear would silently (dis)arm a running step. It therefore
// rides the Process call's context, and the loop latch stays zero on this
// lane. Three pins:
//   - the turn context carries the posture and the loop latch stays zero
//   - a task row with no posture block stamps nothing (D2)
//   - two CONCURRENT Process calls on one loop each see their OWN posture,
//     in both directions (postured job mid-turn vs an unpostured sibling;
//     postured job returning while a postured sibling is still mid-turn)

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
)

// postureObservation is one Chat call's view of the posture: the value on
// the TURN CONTEXT (the per-execution carrier) and the loop latch beside it
// (which must stay zero on the step-job lane). call is the 1-based global
// call index, which is how the concurrent pins identify a job's turn even
// when the two turns RECORD out of arrival order (a gated turn records when
// it is released, not when it entered).
type postureObservation struct {
	call       int
	ctxPosture tools.UnattendedPosture
	ctxStamped bool
	loopLatch  tools.UnattendedPosture
	// ctxDifficulty is the per-execution routing difficulty read from the
	// turn ctx (B-11: it must ride the execution, like the posture, not a
	// latch on the task-scoped loop the concurrent step jobs share).
	ctxDifficulty        int
	ctxDifficultyStamped bool
}

// postureStepChatter records what each run sees and answers with plain text
// (no tools — the turn completes in one call). onCall, when set, runs at the
// START of the 1-based call index so a test can hold a turn mid-flight and
// overlap two Process calls deterministically (no sleeps).
type postureStepChatter struct {
	loop   *agent.AgentLoop
	onCall func(call int)

	mu    sync.Mutex
	calls int
	seen  []postureObservation
}

func (c *postureStepChatter) Chat(ctx context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	c.calls++
	n := c.calls
	c.mu.Unlock()
	if c.onCall != nil {
		c.onCall(n)
	}
	posture, ok := tools.UnattendedPostureFromContext(ctx)
	diff, diffOK := agent.TurnDifficultyFromContext(ctx)
	var latch tools.UnattendedPosture
	if c.loop != nil {
		latch = c.loop.GetUnattendedPosture()
	}
	c.mu.Lock()
	c.seen = append(c.seen, postureObservation{
		call:                 n,
		ctxPosture:           posture,
		ctxStamped:           ok,
		loopLatch:            latch,
		ctxDifficulty:        diff,
		ctxDifficultyStamped: diffOK,
	})
	c.mu.Unlock()
	return &llm.Response{Content: "step done", Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (c *postureStepChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *postureStepChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "posture-step-chatter"}
}

// observations returns a snapshot of the recorded calls.
func (c *postureStepChatter) observations() []postureObservation {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]postureObservation, len(c.seen))
	copy(out, c.seen)
	return out
}

// observationFor returns the observation recorded by the 1-based call index
// (a gated turn records when the test releases it, so slice order is
// release order, not turn order).
func observationFor(seen []postureObservation, call int) (postureObservation, bool) {
	for _, obs := range seen {
		if obs.call == call {
			return obs, true
		}
	}
	return postureObservation{}, false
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

// postureMeta is the scheduler posture block StrategicPlanner.Plan writes.
func postureMeta(jobID, permission string) map[string]any {
	return map[string]any{
		"unattended_posture": map[string]any{
			"source":     "scheduler",
			"job_id":     jobID,
			"permission": permission,
		},
	}
}

// newPostureStepLoop builds the shared task-scoped loop the way the
// registry does on this lane: ONE loop serves every job the test
// dispatches, exactly as GetForTask does for concurrent step jobs of a
// task.
func newPostureStepLoop(t *testing.T, ts *task.Store, chatter *postureStepChatter) *agent.AgentLoop {
	t.Helper()
	loop := agent.NewAgentLoop("sess-c6-step", t.TempDir(),
		agent.WithLoopLogger(testLogger(t)),
		agent.WithTaskStore(ts),
		agent.WithLLMChatter(chatter),
	)
	t.Cleanup(loop.Close)
	chatter.loop = loop
	return loop
}

func TestStepJobStampsUnattendedPostureOnTurnContext(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)

	const taskID = "task-c6-step"
	seedTestTask(t, ts, taskID, nil)
	stepTaskWithMetadata(t, ts, taskID, postureMeta("job-c6-async", "read-only"))

	chatter := &postureStepChatter{}
	loop := newPostureStepLoop(t, ts, chatter)
	p.agentLoop = loop

	job := &queue.Job{
		ID:      "job-c6-step",
		TaskID:  taskID,
		Payload: stepJobPayload(t, "step-c6-1", taskID, "run the c6 probe"),
	}
	if _, err := p.Process(context.Background(), job); err != nil {
		t.Fatalf("Process: %v", err)
	}

	seen := chatter.observations()
	if len(seen) == 0 {
		t.Fatal("chatter never ran — the step loop was never exercised")
	}
	for i, obs := range seen {
		if !obs.ctxStamped {
			t.Fatalf("call %d: step turn context carried NO posture; want the scheduler posture the executor gate reads", i)
		}
		if obs.ctxPosture.Source != "scheduler" || obs.ctxPosture.JobID != "job-c6-async" || obs.ctxPosture.Permission != "read-only" {
			t.Errorf("call %d: turn-context posture = %+v, want the scheduler posture", i, obs.ctxPosture)
		}
		// C-01: the shared loop must never carry the step's posture.
		if obs.loopLatch.Source != "" {
			t.Errorf("call %d: loop latch = %+v during a step job, want zero (per-execution ctx only)", i, obs.loopLatch)
		}
	}
	if after := loop.GetUnattendedPosture(); after.Source != "" {
		t.Errorf("loop latch after Process = %+v, want zero (never armed on this lane)", after)
	}
}

func TestStepJobNoPostureLeavesLoopUnarmed(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)

	const taskID = "task-c6-clean"
	seedTestTask(t, ts, taskID, nil)
	// Metadata WITHOUT the posture block (every interactive task).
	stepTaskWithMetadata(t, ts, taskID, map[string]any{"turn_difficulty": 2})

	chatter := &postureStepChatter{}
	loop := newPostureStepLoop(t, ts, chatter)
	p.agentLoop = loop

	job := &queue.Job{
		ID:      "job-c6-clean",
		TaskID:  taskID,
		Payload: stepJobPayload(t, "step-c6-2", taskID, "run the interactive probe"),
	}
	if _, err := p.Process(context.Background(), job); err != nil {
		t.Fatalf("Process: %v", err)
	}
	seen := chatter.observations()
	if len(seen) == 0 {
		t.Fatal("chatter never ran")
	}
	for i, obs := range seen {
		if obs.ctxStamped || obs.ctxPosture.Source != "" {
			t.Errorf("call %d: interactive step stamped a posture: %+v (D2 violation)", i, obs.ctxPosture)
		}
		if obs.loopLatch.Source != "" {
			t.Errorf("call %d: loop latch = %+v, want zero", i, obs.loopLatch)
		}
	}
	if after := loop.GetUnattendedPosture(); after.Source != "" {
		t.Errorf("loop posture after Process = %+v, want zero", after)
	}
}

// TestStepJobConcurrentPosturesArePerExecution is the C-01 pin (bughunt
// 2026-12-27): two CONCURRENT Process calls on ONE task-scoped loop must
// each see their own posture.
//
// Leg 1 (reverse direction) — a postured job is held mid-turn while an
// unpostured job of another task runs to completion on the same loop: the
// unpostured turn must see NO posture. A loop latch armed by the postured
// sibling leaks into it (the audit's "B's tools get denied
// tool_not_permitted_unattended_read_only" direction).
//
// Leg 2 (primary direction) — two postured jobs of ONE task are mid-turn at
// once; the first RETURNS (running its whole teardown) before the second
// observes its posture: the second must still see its own posture. A
// deferred clear on the shared loop disarms it (a running step losing
// enforcement mid-turn).
func TestStepJobConcurrentPosturesArePerExecution(t *testing.T) {
	t.Run("postured sibling does not leak into an unpostured job", func(t *testing.T) {
		p, _, ts := newTestAgentJobProcessor(t)

		const posturedTask, plainTask = "task-c6-conc-a", "task-c6-conc-b"
		seedTestTask(t, ts, posturedTask, nil)
		seedTestTask(t, ts, plainTask, nil)
		stepTaskWithMetadata(t, ts, posturedTask, postureMeta("job-c6-a", "read-only"))
		stepTaskWithMetadata(t, ts, plainTask, nil)

		arrived := make(chan string, 4)
		gateA := make(chan struct{})
		chatter := &postureStepChatter{}
		chatter.onCall = func(call int) {
			if call == 1 { // the postured job: hold it mid-turn
				arrived <- "postured"
				<-gateA
			}
		}
		loop := newPostureStepLoop(t, ts, chatter)
		p.agentLoop = loop

		jobA := &queue.Job{ID: "job-c6-a", TaskID: posturedTask,
			Payload: stepJobPayload(t, "step-c6-a", posturedTask, "postured step")}
		jobB := &queue.Job{ID: "job-c6-b", TaskID: plainTask,
			Payload: stepJobPayload(t, "step-c6-b", plainTask, "plain step")}

		var wg sync.WaitGroup
		doneA := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(doneA)
			if _, err := p.Process(context.Background(), jobA); err != nil {
				t.Errorf("postured Process: %v", err)
			}
		}()
		if got := <-arrived; got != "postured" {
			t.Fatalf("unexpected arrival %q", got)
		}
		// The postured job is mid-turn RIGHT NOW: the shared loop must not
		// carry its posture (that latch is what leaks into the sibling).
		if latch := loop.GetUnattendedPosture(); latch.Source != "" {
			t.Errorf("loop latch while a postured step is mid-turn = %+v, want zero (C-01)", latch)
		}

		// The unpostured job runs to completion while the postured one is
		// still mid-turn on the SAME loop (its call index is 2, so onCall
		// gates nothing).
		doneB := make(chan struct{})
		go func() {
			defer close(doneB)
			if _, err := p.Process(context.Background(), jobB); err != nil {
				t.Errorf("plain Process: %v", err)
			}
		}()
		<-doneB

		close(gateA)
		<-doneA
		wg.Wait()

		seen := chatter.observations()
		if len(seen) != 2 {
			t.Fatalf("chatter ran %d times, want 2 (one per job)", len(seen))
		}
		postured, ok := observationFor(seen, 1)
		if !ok {
			t.Fatal("no observation for the postured job's turn (call 1)")
		}
		if !postured.ctxStamped || postured.ctxPosture.Permission != "read-only" {
			t.Errorf("postured job saw %+v (stamped=%v), want the read-only posture", postured.ctxPosture, postured.ctxStamped)
		}
		// The unpostured job ran to completion while the postured one was
		// still mid-turn, and its turn must see no posture.
		plain, ok := observationFor(seen, 2)
		if !ok {
			t.Fatal("no observation for the unpostured job's turn (call 2)")
		}
		if plain.ctxStamped || plain.ctxPosture.Source != "" {
			t.Errorf("unpostured sibling saw posture %+v (stamped=%v), want none (sibling leak)", plain.ctxPosture, plain.ctxStamped)
		}
	})

	t.Run("returning postured job does not disarm a running sibling", func(t *testing.T) {
		p, _, ts := newTestAgentJobProcessor(t)

		const taskID = "task-c6-conc-c"
		seedTestTask(t, ts, taskID, nil)
		stepTaskWithMetadata(t, ts, taskID, postureMeta("job-c6-c", "workspace-write"))

		arrived := make(chan string, 4)
		gateA := make(chan struct{})
		gateB := make(chan struct{})
		chatter := &postureStepChatter{}
		chatter.onCall = func(call int) {
			switch call {
			case 1:
				arrived <- "A"
				<-gateA
			case 2:
				arrived <- "B"
				<-gateB
			}
		}
		loop := newPostureStepLoop(t, ts, chatter)
		p.agentLoop = loop

		jobA := &queue.Job{ID: "job-c6-c1", TaskID: taskID,
			Payload: stepJobPayload(t, "step-c6-c1", taskID, "first postured step")}
		jobB := &queue.Job{ID: "job-c6-c2", TaskID: taskID,
			Payload: stepJobPayload(t, "step-c6-c2", taskID, "second postured step")}

		var wg sync.WaitGroup
		doneA := make(chan struct{})
		doneB := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(doneA)
			if _, err := p.Process(context.Background(), jobA); err != nil {
				t.Errorf("Process A: %v", err)
			}
		}()
		if got := <-arrived; got != "A" {
			t.Fatalf("unexpected arrival %q", got)
		}

		// Two CONCURRENT step jobs of ONE task on ONE loop (the production
		// shape: Workers.PoolSize > 1, tactical enqueues every ready step).
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(doneB)
			if _, err := p.Process(context.Background(), jobB); err != nil {
				t.Errorf("Process B: %v", err)
			}
		}()
		if got := <-arrived; got != "B" {
			t.Fatalf("unexpected arrival %q", got)
		}

		// A RETURNS first — running its whole teardown — while B is still
		// mid-turn. Any deferred clear on the shared loop lands here.
		close(gateA)
		<-doneA

		close(gateB)
		<-doneB
		wg.Wait()

		seenB := chatter.observations()
		if len(seenB) != 2 {
			t.Fatalf("chatter ran %d times, want 2", len(seenB))
		}
		// B records AFTER A's teardown: the running sibling must still see
		// its own posture.
		running, ok := observationFor(seenB, 2)
		if !ok {
			t.Fatal("no observation for the running sibling's turn (call 2)")
		}
		if !running.ctxStamped || running.ctxPosture.Permission != "workspace-write" || running.ctxPosture.JobID != "job-c6-c" {
			t.Errorf("running sibling saw posture %+v (stamped=%v) after the first job returned, want its own workspace-write posture",
				running.ctxPosture, running.ctxStamped)
		}
	})
}

// TestStepJobStampsTurnDifficultyOnExecutionContext is the B-11 pin: the
// step-job processor must deliver the task's turn_difficulty to THIS
// execution through the ctx, not by arming the shared task-scoped loop. The
// ctx is the only carrier that two concurrent jobs of one task cannot
// clobber (a latch armed/consumed by a sibling zeroed the loser's level and
// left the sticky difficulty predicate inert).
//
// Revert probe: arming the loop latch instead of stamping the ctx leaves
// ctxDifficulty unstamped and fails here.
func TestStepJobStampsTurnDifficultyOnExecutionContext(t *testing.T) {
	p, _, ts := newTestAgentJobProcessor(t)

	const taskID = "task-c11-diff"
	seedTestTask(t, ts, taskID, nil)
	stepTaskWithMetadata(t, ts, taskID, map[string]any{"turn_difficulty": 4})

	chatter := &postureStepChatter{}
	loop := newPostureStepLoop(t, ts, chatter)
	p.agentLoop = loop

	job := &queue.Job{
		ID:      "job-c11-diff",
		TaskID:  taskID,
		Payload: stepJobPayload(t, "step-c11-1", taskID, "run the R7 probe"),
	}
	if _, err := p.Process(context.Background(), job); err != nil {
		t.Fatalf("Process: %v", err)
	}

	seen := chatter.observations()
	if len(seen) == 0 {
		t.Fatal("chatter never ran")
	}
	for i, obs := range seen {
		if !obs.ctxDifficultyStamped || obs.ctxDifficulty != 4 {
			t.Errorf("call %d: ctx difficulty = %d (stamped=%v), want 4 on the execution context (B-11)",
				i, obs.ctxDifficulty, obs.ctxDifficultyStamped)
		}
	}
}
