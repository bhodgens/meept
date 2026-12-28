package promotion

// publish_redrive_test.go — A4 (bughunt 2026-12-27): the post-approval
// transient re-drive must not re-issue publish_workflow for a version that
// is already live or whose activation is still in progress. The pre-fix
// path published on every recovery tick, contradicting the once-per-episode
// contract (and re-requesting an activation that was already underway).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
)

// TestPublishRedriveSkipsPublishingWhileActivating: a plan parked
// transient with the activation still in_progress must finish (or fail)
// via polls, never via a second publish request.
func TestPublishRedriveSkipsPublishingWhileActivating(t *testing.T) {
	prevCap, prevInt := activationPollCap, activationPollInterval
	activationPollCap, activationPollInterval = 150*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { activationPollCap, activationPollInterval = prevCap, prevInt })

	// Activation never completes: the plan stays re-drivable.
	srv := fake.New(t, fake.Options{PublishActivationPolls: 100000})
	dir := t.TempDir()
	path, _, vid := testedFixture(t, srv, dir, "evo-promote_workflow-rd-000041", "rd")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	pr := publishTestSource{Dir: dir}

	// Attempt 1: publishes once, parks transient at the poll cap.
	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err == nil ||
		!strings.Contains(err.Error(), "in_progress") {
		t.Fatalf("attempt 1 err = %v, want activation pending", err)
	}
	if pub.calls() != 1 {
		t.Fatalf("attempt 1 publish calls = %d, want 1", pub.calls())
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Fatalf("attempt 1 stage = %q, want approved-unapplied", got)
	}

	// Attempt 2 (the recovery-tick re-drive): the instance still reports
	// in_progress for the pinned version, so it must NOT publish again.
	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err == nil ||
		!strings.Contains(err.Error(), "in_progress") {
		t.Fatalf("attempt 2 err = %v, want activation pending", err)
	}
	if pub.calls() != 1 {
		t.Fatalf("attempt 2 publish calls = %d, want 1 (a re-drive must not re-publish an activating version)", pub.calls())
	}
	if pub.pinned() != vid {
		t.Errorf("attempt 2 touched version %q, want %q", pub.pinned(), vid)
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Errorf("attempt 2 stage = %q, want approved-unapplied", got)
	}
	if !PromoErrorIsTransientPublish(metaOf(t, path, MetaKeyPromoError)) {
		t.Errorf("attempt 2 promo-error = %q, want transient marker", metaOf(t, path, MetaKeyPromoError))
	}
}

// TestPublishRedriveSkipsPublishingWhenAlreadyLive: the crash window the
// transient stage exists for — publish landed, bookkeeping did not. The
// re-drive must complete the plan from the fetched live state, not publish
// the same version a second time.
func TestPublishRedriveSkipsPublishingWhenAlreadyLive(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-rd-live-000042", "rd-live")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	pr := publishTestSource{Dir: dir}

	// First publish succeeds (immediate activation on the fake).
	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err != nil {
		t.Fatalf("attempt 1: %v", err)
	}
	if pub.calls() != 1 {
		t.Fatalf("attempt 1 publish calls = %d, want 1", pub.calls())
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("attempt 1 stage = %q, want published", got)
	}

	// Rewind the plan to the post-approval transient parking state: the
	// workflow IS live for the pin, only the plan bookkeeping is behind.
	if err := WritePromoMeta(path, map[string]string{
		MetaKeyPromoStage: PromoStageApprovedUnapplied,
		MetaKeyPromoError: PromoErrorTransientTag(""),
	}); err != nil {
		t.Fatalf("rewind meta: %v", err)
	}

	// Re-drive: must short-circuit on the live publication.
	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err != nil {
		t.Fatalf("re-drive: %v", err)
	}
	if pub.calls() != 1 {
		t.Fatalf("re-drive publish calls = %d, want 1 (already live for the pinned version)", pub.calls())
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("re-drive stage = %q, want published", got)
	}
	if metaOf(t, path, MetaKeyPromoApplied) == "" {
		t.Error("re-drive must stamp promo-applied")
	}
	rec, ok, err := reg.Get("evo-promote_workflow-rd-live-000042")
	if err != nil || !ok || rec.Status != StatusPublished {
		t.Fatalf("registry row = (%+v, %v, %v), want published", rec, ok, err)
	}
	if rec.WorkflowID != wfid || rec.ApprovedVersionID != vid {
		t.Fatalf("registry row pins (%q,%q), want (%q,%q)", rec.WorkflowID, rec.ApprovedVersionID, wfid, vid)
	}
	// The instance stayed on the pinned version (no second activation).
	if w := srv.Workflows()[wfid]; w == nil || w.ActiveVersionID == nil || *w.ActiveVersionID != vid {
		t.Fatalf("instance live version changed on the re-drive: %+v", w)
	}
}

// TestClassifyPublishState pins the decision table the short-circuit rests
// on, including the pre-2.50 activeVersionId fallback and the "in_progress
// for a DIFFERENT version" case that must still publish the pin.
func TestClassifyPublishState(t *testing.T) {
	const pin = "ver_pin"
	cases := []struct {
		name string
		wf   *n8n.Workflow
		want publishState
	}{
		{
			name: "published for the pin is live",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "published", LiveVersionID: pin}},
			want: publishStateLive,
		},
		{
			name: "published for another version still publishes",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "published", LiveVersionID: "ver_other"}},
			want: publishStateNeedsPublish,
		},
		{
			name: "in_progress for the pin is activating",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "in_progress", PendingVersionID: pin}},
			want: publishStateActivating,
		},
		{
			name: "in_progress with no pending id is activating",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "in_progress"}},
			want: publishStateActivating,
		},
		{
			name: "in_progress for another version still publishes the pin",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "in_progress", PendingVersionID: "ver_other"}},
			want: publishStateNeedsPublish,
		},
		{
			name: "failed publication needs a publish",
			wf:   &n8n.Workflow{PublicationStatus: &n8n.PublicationStatus{Status: "failed", LiveVersionID: "ver_other"}},
			want: publishStateNeedsPublish,
		},
		{
			name: "pre-2.50 activeVersionId equals the pin",
			wf:   &n8n.Workflow{ActiveVersionID: pin},
			want: publishStateLive,
		},
		{
			name: "pre-2.50 activeVersionId differs",
			wf:   &n8n.Workflow{ActiveVersionID: "ver_other"},
			want: publishStateNeedsPublish,
		},
		{
			name: "nothing live yet",
			wf:   &n8n.Workflow{},
			want: publishStateNeedsPublish,
		},
		{
			name: "nil workflow needs a publish",
			wf:   nil,
			want: publishStateNeedsPublish,
		},
		{
			name: "publication status present wins over activeVersionId",
			// The fake/instance sets activeVersionId early; only the
			// publication status may call the pin live.
			wf: &n8n.Workflow{
				ActiveVersionID:   pin,
				PublicationStatus: &n8n.PublicationStatus{Status: "in_progress", PendingVersionID: pin},
			},
			want: publishStateActivating,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyPublishState(tc.wf, pin); got != tc.want {
				t.Fatalf("classifyPublishState = %s, want %s", got, tc.want)
			}
		})
	}
}
