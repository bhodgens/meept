package employee

// goal_loop_register_if_absent_test.go — L5 pin (bughunt 2026-12-04,
// supervisor-core fixer 1): RegisterGoalLoopIfAbsent is the atomic
// register-if-absent primitive — the second registration for the same id
// must LOSE (return false) and the FIRST loop must stay the registered
// struct, never a silent overwrite. Non-vacuity: with the pre-fix shape
// (RegisterGoalLoop's unconditional overwrite) the second call returns
// nothing and GetGoalLoop hands back the SECOND struct — both asserts
// below fail.

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newIfAbsentTestManager builds a minimal manager (nil stores are legal
// for registry-only tests, mirroring NewManager(nil) use elsewhere).
func newIfAbsentTestManager(t *testing.T) *Manager {
	t.Helper()
	return NewManager(nil)
}

func TestRegisterGoalLoopIfAbsent_LoserDoesNotStomp(t *testing.T) {
	m := newIfAbsentTestManager(t)

	const id = "emp-toctou"
	loopA := NewGoalLoop(id, testTier1Constitution(), nil, nil)
	loopB := NewGoalLoop(id, testTier1Constitution(), nil, nil)
	require.NotNil(t, loopA)
	require.NotNil(t, loopB)
	require.NotSame(t, loopA, loopB, "the two loops must be distinct structs")

	wonA := m.RegisterGoalLoopIfAbsent(id, loopA)
	require.True(t, wonA, "the first registration wins")

	wonB := m.RegisterGoalLoopIfAbsent(id, loopB)
	assert.False(t, wonB,
		"the racing second registration must LOSE, not overwrite (L5: a lost race swapped the loop struct under an in-flight round)")

	got := m.GetGoalLoop(id)
	require.NotNil(t, got)
	assert.Same(t, loopA, got,
		"the FIRST-registered loop stays the live struct — the loser's loop is discarded")
}

func TestRegisterGoalLoopIfAbsent_ConcurrentSingleWinner(t *testing.T) {
	m := newIfAbsentTestManager(t)

	const id = "emp-toctou-race"
	const racers = 8
	wins := make([]bool, racers)
	loops := make([]*GoalLoop, racers)
	for i := range loops {
		loops[i] = NewGoalLoop(id, testTier1Constitution(), nil, nil)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			won := m.RegisterGoalLoopIfAbsent(id, loops[i])
			mu.Lock()
			wins[i] = won
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	winners := 0
	for _, won := range wins {
		if won {
			winners++
		}
	}
	assert.Equal(t, 1, winners,
		"exactly ONE racer wins under full concurrency (a check-then-register TOCTOU let all N register)")

	got := m.GetGoalLoop(id)
	require.NotNil(t, got)
	winnerIdx := -1
	for i := range loops {
		if got == loops[i] {
			winnerIdx = i
		}
	}
	require.NotEqual(t, -1, winnerIdx, "the registered loop is one of the racers")
	assert.True(t, wins[winnerIdx],
		"the registered struct is exactly the racer that reported winning")
}
