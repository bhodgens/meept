package scheduler

// Map key constants for scheduler event payloads.
const (
	SchedulerKeyJobID       = "job_id"
	SchedulerKeySuccess     = "success"
	SchedulerKeyEvent       = "event"
	SchedulerKeyMissedCount = "missed_count"
)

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
