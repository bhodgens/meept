package task

import "testing"

// DM-10 (#470): the literal migrations() slice lists entries in strictly
// ascending Version order, matching the numeric comments (the registry sorts
// defensively, but the source order must not contradict the comments).
func TestMigrationsLiteralAscendingOrder(t *testing.T) {
	ms := migrations()
	const wantLen = 17 // versions 1..8 + appended guarded steps 31..39
	if len(ms) != wantLen {
		t.Fatalf("migrations() len = %d, want %d", len(ms), wantLen)
	}
	for i := 1; i < len(ms); i++ {
		if ms[i].Version <= ms[i-1].Version {
			t.Errorf("migrations()[%d].Version = %d after %d: literal slice must be strictly ascending",
				i, ms[i].Version, ms[i-1].Version)
		}
	}
	for i := 0; i < 8; i++ {
		if ms[i].Version != i+1 {
			t.Errorf("migrations()[%d].Version = %d, want %d", i, ms[i].Version, i+1)
		}
	}
	for i, want := range []int{31, 32, 33, 34, 35, 36, 37, 38, 39} {
		if got := ms[8+i].Version; got != want {
			t.Errorf("migrations()[%d].Version = %d, want %d", 8+i, got, want)
		}
	}
}
