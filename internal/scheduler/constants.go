package scheduler

// Map key constants for scheduler event payloads.
const (
	SchedulerKeyJobID       = "job_id"
	SchedulerKeySuccess     = "success"
	SchedulerKeyEvent       = "event"
	SchedulerKeyMissedCount = "missed_count"
	// SchedulerKeyPermission is the chat.request payload key carrying a
	// job's declared permission posture (C6, leaf 03/01). Stamped whenever
	// the resolved posture is NON-EMPTY — an explicit PermissionFull rides
	// the wire too, so the handler can tell "declared unrestricted" from
	// "never declared" and keep the [scheduler] default_permission knob off
	// an explicit declaration (bughunt C-03). An unset posture still adds no
	// key: legacy rows keep the payload byte-identical to today (D2).
	SchedulerKeyPermission = "permission"
)

// Permission posture values (C6, master 03-unattended-perms). The wire
// vocabulary is exactly ""|full|workspace-write|read-only: "" means the
// posture was never declared (legacy = today's behavior, D2); PermissionFull
// is the declared default ("explicitly no restriction") and IS stamped on the
// payload so the handler can distinguish it from "never declared" — the
// [scheduler] default_permission knob applies only to the unset case
// (bughunt C-03). Enforcement of the posture lives in leaf 03/02 — this
// branch persists, validates, delivers, and carries the declaration.
const (
	PermissionFull           = "full"
	PermissionWorkspaceWrite = "workspace-write"
	PermissionReadOnly       = "read-only"
)

// ValidPermission reports whether p is inside the C6 posture enum.
func ValidPermission(p string) bool {
	switch p {
	case "", PermissionFull, PermissionWorkspaceWrite, PermissionReadOnly:
		return true
	}
	return false
}

// DefaultDeliveryFloorSeconds is the C4 delivery floor (master
// 01-delivery-targets/03): once a target-kind delivery is accepted, the job
// cannot accept another delivery for this many seconds. The floor is the
// durable, cross-restart backstop to the in-memory runningJobs overlap
// guard. Overridden per job by JobConfig.FloorSeconds (master A1 R3) and
// globally by [scheduler] delivery_floor_seconds (R15); the effective floor
// always clamps to at least 1s.
const DefaultDeliveryFloorSeconds = 60

// floorBlockedNotificationType is the NotificationEvent.Type published on
// every floor refusal (RunNow) and timed-fire skip. Unexported: the event
// shape itself is frozen (comm/http mirrors it); only Type/Message carry
// the floor detail.
const floorBlockedNotificationType = "floor_blocked"
