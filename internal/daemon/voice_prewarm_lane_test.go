package daemon

import "testing"

// TestMergePrewarmRequest pins the lane-merge fix from the leaf-08b review:
// a latest-wins slot dropped the tier-1 persistent render whenever the tier-2
// personalized line was queued immediately behind it.
func TestMergePrewarmRequest(t *testing.T) {
	t.Run("same call and class merge with a line union", func(t *testing.T) {
		got := mergePrewarmRequest(
			[]PrewarmRequest{{EmployeeID: "e1", CallID: "prewarm:e1", Class: "keyed", Lines: []string{"a", "b"}}},
			PrewarmRequest{EmployeeID: "e1", CallID: "prewarm:e1", Class: "keyed", Lines: []string{"b", "c"}},
		)
		if len(got) != 1 {
			t.Fatalf("queue length = %d, want 1 (same call and class must merge)", len(got))
		}
		want := []string{"a", "b", "c"}
		if len(got[0].Lines) != len(want) {
			t.Fatalf("lines = %v, want %v", got[0].Lines, want)
		}
		for i := range want {
			if got[0].Lines[i] != want[i] {
				t.Fatalf("lines = %v, want %v", got[0].Lines, want)
			}
		}
	})

	t.Run("a different class keeps both requests", func(t *testing.T) {
		got := mergePrewarmRequest(
			[]PrewarmRequest{{EmployeeID: "e1", CallID: "prewarm:e1", Class: "persistent", Lines: []string{"hello"}}},
			PrewarmRequest{EmployeeID: "e1", CallID: "prewarm:e1", Class: "keyed", Lines: []string{"hey ada"}},
		)
		if len(got) != 2 {
			t.Fatalf("queue length = %d, want 2 (tier 1 must survive tier 2)", len(got))
		}
		if got[0].Class != "persistent" || got[1].Class != "keyed" {
			t.Fatalf("queue order = [%s %s], want [persistent keyed]", got[0].Class, got[1].Class)
		}
	})

	t.Run("the queue is capped", func(t *testing.T) {
		var q []PrewarmRequest
		for i := 0; i < prewarmPendingCap+3; i++ {
			q = mergePrewarmRequest(q, PrewarmRequest{
				EmployeeID: "e1",
				CallID:     "prewarm:e1-" + string(rune('a'+i)),
				Class:      "ephemeral",
				Lines:      []string{"line"},
			})
		}
		if len(q) != prewarmPendingCap {
			t.Fatalf("queue length = %d, want the %d cap", len(q), prewarmPendingCap)
		}
	})
}
