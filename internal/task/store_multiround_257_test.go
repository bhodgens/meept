package task

// Issue #257 pins for the boot sweep's reclaim predicate: an open journal
// run can now legitimately coexist with an already-COMPLETED first
// step-job while a LATER job of the same task is the resumable crashed
// round (the run close moved to task terminalization). projectTaskResumable
// scans ALL project_task jobs and answers on the first non-terminal one;
// the pre-#257 first-job-only predicate misread that shape as settled and
// let RecoverStaleTasks force-fail a task the rehydrate was about to
// resume.

import (
	"testing"

	"github.com/bhodgens/meept/internal/queue"
)

func mk257Job(state queue.JobState) *queue.Job {
	return &queue.Job{Type: queue.JobTypeProjectTask, State: state}
}

func TestProjectTaskResumableScansAllJobs(t *testing.T) {
	cases := []struct {
		name string
		jobs []*queue.Job
		want bool
	}{
		{
			// The #257 shape: round 1 completed, round 2 pending.
			name: "completed first + pending later is a resume",
			jobs: []*queue.Job{mk257Job(queue.StateCompleted), mk257Job(queue.StatePending)},
			want: true,
		},
		{
			name: "completed first + failed later is a resume",
			jobs: []*queue.Job{mk257Job(queue.StateCompleted), mk257Job(queue.StateFailed)},
			want: true,
		},
		{
			name: "pending first stays a resume",
			jobs: []*queue.Job{mk257Job(queue.StatePending), mk257Job(queue.StateCompleted)},
			want: true,
		},
		{
			name: "all completed is settled",
			jobs: []*queue.Job{mk257Job(queue.StateCompleted), mk257Job(queue.StateCompleted)},
			want: false,
		},
		{
			name: "non-project rows are skipped",
			jobs: []*queue.Job{{Type: "other", State: queue.StatePending}},
			want: false,
		},
		{
			name: "nil rows are skipped",
			jobs: []*queue.Job{nil, mk257Job(queue.StatePending)},
			want: true,
		},
		{name: "empty list is not a resume", jobs: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := projectTaskResumable(tc.jobs); got != tc.want {
				t.Fatalf("projectTaskResumable = %v, want %v", got, tc.want)
			}
		})
	}
}
