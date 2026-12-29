package agent

// B-11 pin: per-turn routing difficulty must ride the EXECUTION context, not a
// latch on the task-scoped loop that every concurrent step job of one task
// shares. With the latch, job A's consume cleared the level before job B's
// alias resolve read it, so B resolved with difficulty 0 (the sticky
// difficulty predicate went inert for the loser).

import (
	"context"
	"testing"
)

func TestTurnDifficultyContextWinsOverSharedLoopLatch(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// A sibling step job left its level on the shared loop latch.
	loop.ArmTurnDifficulty(3)

	// Each execution carries its OWN level on ctx; the reader must prefer it
	// and must not leak between executions.
	ctxA := ContextWithTurnDifficulty(context.Background(), 5)
	if got := loop.consumeTurnDifficulty(ctxA); got != 5 {
		t.Fatalf("execution A resolved difficulty %d, want 5 (ctx must win over the shared latch, B-11)", got)
	}
	// The latch is untouched by a ctx-carrying resolve, so B's own ctx value
	// is what it sees — not A's, and not a zeroed latch.
	ctxB := ContextWithTurnDifficulty(context.Background(), 7)
	if got := loop.consumeTurnDifficulty(ctxB); got != 7 {
		t.Fatalf("execution B resolved difficulty %d, want 7 (no cross-execution leak)", got)
	}

	// The dispatch lanes arm the latch one-shot and pass no ctx: the latch
	// must still work as the fallback.
	if got := loop.consumeTurnDifficulty(context.Background()); got != 3 {
		t.Fatalf("latch fallback resolved %d, want 3", got)
	}
	// One-shot: a second latch read is zero.
	if got := loop.consumeTurnDifficulty(context.Background()); got != 0 {
		t.Fatalf("latch fallback not one-shot: second read = %d, want 0", got)
	}

	// A non-positive level stores nothing.
	if _, ok := TurnDifficultyFromContext(ContextWithTurnDifficulty(context.Background(), 0)); ok {
		t.Fatal("difficulty 0 stamped onto ctx; unclassified turns must stay inert")
	}
}
