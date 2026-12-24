package tools

// C6 unattended posture carrier pins (leaf 03-unattended-perms/01): the
// context carrier mirrors workdir_ctx.go exactly — an unexported struct{}
// key, an empty posture stores nothing, and any untouched context reads
// back (zero, false) so every consumer keeps today's interactive behavior.

import (
	"context"
	"testing"
)

func TestUnattendedPostureContext_RoundTrip(t *testing.T) {
	p := UnattendedPosture{
		Source:      "scheduler",
		JobID:       "sched-1",
		Permission:  "workspace-write",
		SessionRoot: "/srv/creator",
	}
	ctx := ContextWithUnattendedPosture(context.Background(), p)
	got, ok := UnattendedPostureFromContext(ctx)
	if !ok {
		t.Fatal("posture missing after ContextWithUnattendedPosture")
	}
	if got != p {
		t.Fatalf("posture = %+v, want %+v", got, p)
	}
}

func TestUnattendedPostureContext_EmptyStoresNothing(t *testing.T) {
	// Zero posture: no stamp, reader reports false (legacy interactive
	// posture — byte-identical behavior for every consumer).
	base := context.Background()
	ctx := ContextWithUnattendedPosture(base, UnattendedPosture{})
	if ctx != base {
		t.Fatal("empty posture must return the SAME context (stores nothing)")
	}
	got, ok := UnattendedPostureFromContext(base)
	if ok {
		t.Fatal("untouched context must report ok=false")
	}
	if got != (UnattendedPosture{}) {
		t.Fatalf("untouched context returned nonzero posture %+v", got)
	}
	// Source is the emptiness discriminator: a posture without a source
	// is not unattended and stores nothing.
	ctx2 := ContextWithUnattendedPosture(base, UnattendedPosture{Permission: "read-only"})
	if ctx2 != base {
		t.Fatal("sourceless posture must store nothing")
	}
	if _, ok := UnattendedPostureFromContext(ctx2); ok {
		t.Fatal("sourceless posture must read back false")
	}
	// Source alone IS a stamp: a scheduler delivery with no declared
	// posture (default full) is still an unattended turn.
	ctx3 := ContextWithUnattendedPosture(base, UnattendedPosture{Source: "scheduler", JobID: "j"})
	got3, ok := UnattendedPostureFromContext(ctx3)
	if !ok || got3.JobID != "j" || got3.Permission != "" {
		t.Fatalf("source-only posture lost: %+v ok=%v", got3, ok)
	}
}

func TestUnattendedPostureContext_NestedIndependence(t *testing.T) {
	// Two stamped contexts never share state (no mutable shared field —
	// the same immutability the working-dir carrier relies on).
	a := ContextWithUnattendedPosture(context.Background(),
		UnattendedPosture{Source: "scheduler", JobID: "a", Permission: "read-only"})
	b := ContextWithUnattendedPosture(a,
		UnattendedPosture{Source: "scheduler", JobID: "b", Permission: "workspace-write"})
	pa, _ := UnattendedPostureFromContext(a)
	pb, _ := UnattendedPostureFromContext(b)
	if pa.JobID != "a" || pa.Permission != "read-only" {
		t.Fatalf("inner stamp leaked into outer: %+v", pa)
	}
	if pb.JobID != "b" || pb.Permission != "workspace-write" {
		t.Fatalf("latest stamp wrong: %+v", pb)
	}
}
