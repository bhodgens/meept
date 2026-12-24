//go:build e2e

// Suite schedule-autoparity — the 01-delivery-targets branch e2e gate
// (leaf 03-fences-notify T5). Two manifest rows:
//
//   - autoparity-01: a new_once target job (pre-seeded jobs.json row — the
//     scheduler RPC/HTTP add surfaces do not carry C1 target fields yet,
//     R6 lands them on the tool layer) delivers through the daemon-wired
//     C2 minter: the first fire mints a daemon-origin session (verified in
//     sessions.db), persists it into target.session_id, and the second fire
//     (after the [scheduler] delivery_floor_seconds = 1 knob lapses) REUSES
//     the same session id — both receipts carry it.
//   - autoparity-02: with the default 60s floor, back-to-back run-nows hit
//     the C4 refusal: the scheduler.run_job RPC error carries "delivery
//     floor active" (the substring the HTTP run route maps to 409), the
//     persisted row carries floor_ends_at ~now+60s, and the daemon log
//     shows the refusal line. A second fire minted nothing: the receipt
//     history stays at one record.
//
// Harness shape is copied from e2e/suites/scheduler (fresh binaries,
// throwaway MEEPT_HOME, fake LLM in-test); that suite is not edited.
package scheduleautoparity

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go sqlite driver for the sessions.db origin probe

	"github.com/bhodgens/meept/e2e/harness"
)

// rpc runs one JSON-RPC call against the sandbox daemon and returns the
// unwrapped result object (failing the test on an RPC error envelope).
func rpc(t *testing.T, s *harness.Stack, method string, params any) map[string]any {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	return client.CallResult(method, params)
}

// rpcError runs a call that is EXPECTED to fail and returns the error
// message from the JSON-RPC envelope (failing if it succeeded instead).
func rpcError(t *testing.T, s *harness.Stack, method string, params any) string {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	resp := client.CallError(method, params)
	e, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("rpc %s: expected error envelope, got %v", method, resp)
	}
	msg, _ := e["message"].(string)
	return msg
}

// jobsDBPath resolves the scheduler's persisted-jobs file (same shape the
// scheduler suite asserts on). Leaf 05/03: the daemon migrates the pre-boot
// jobs.json seed into scheduler_jobs.db at first open and renames the legacy
// file aside, so the live read surface is the SQLite jobs table.
func jobsDBPath(s *harness.Stack) string {
	return filepath.Join(s.StateDir, "jobs.json")
}

// jobsDBPathResolved is the live jobs store path after a daemon boot.
func jobsDBPathResolved(s *harness.Stack) string {
	return filepath.Join(s.StateDir, "scheduler_jobs.db")
}

// seedTargetJob pre-writes a jobs.json carrying one enabled agent job with
// the given C1 target BEFORE the daemon boots (the RPC/HTTP add surfaces
// gain target params in leaf 02/01; until then the durable store is the
// suite's create path — the same row format the scheduler itself writes).
// The @yearly cron keeps the engine from firing unsolicited deliveries:
// every delivery in these scenarios is an explicit run-now.
func seedTargetJob(t *testing.T, s *harness.Stack, jobID, kind string) {
	t.Helper()
	doc := map[string]any{
		"version":    1,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
		"jobs": []any{map[string]any{
			"id":         jobID,
			"name":       "e2e " + jobID,
			"type":       "agent",
			"schedule":   "@yearly",
			"enabled":    true,
			"created_at": time.Now().UTC().Format(time.RFC3339),
			"run_count":  0,
			"agent_config": map[string]any{
				"prompt": "autoparity probe " + jobID,
			},
			"target": map[string]any{"kind": kind},
		}},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("encode seed jobs.json: %v", err)
	}
	if err := os.WriteFile(jobsDBPath(s), out, 0o600); err != nil {
		t.Fatalf("write seed jobs.json: %v", err)
	}
}

// seededJob is the decoded jobs.json JobConfig shape this suite asserts on.
type seededJob struct {
	ID        string `json:"id"`
	RunCount  int64  `json:"run_count"`
	LastError string `json:"last_error,omitempty"`
	Target    *struct {
		Kind      string `json:"kind"`
		SessionID string `json:"session_id"`
	} `json:"target"`
	LastRunSessionID string     `json:"last_run_session_id,omitempty"`
	FloorEndsAt      *time.Time `json:"floor_ends_at"`
	LastDelivery     *struct {
		TargetSessionID string `json:"target_session_id"`
		Status          string `json:"status"`
	} `json:"last_delivery"`
	DeliveryHistory *struct {
		Records []struct {
			TargetSessionID string `json:"target_session_id"`
			Status          string `json:"status"`
		} `json:"records"`
	} `json:"delivery_history"`
}

// deliveredReceipts returns the DELIVERED-status receipt rows (one
// delivery transitions pending->in_flight->delivered, appending three
// rows per recordDelivery call — the delivered rows are the per-fire
// proof, indexed in fire order).
func (j seededJob) deliveredReceipts() []string {
	var out []string
	if j.DeliveryHistory == nil {
		return out
	}
	for _, r := range j.DeliveryHistory.Records {
		if r.Status == "delivered" {
			out = append(out, r.TargetSessionID)
		}
	}
	return out
}

func readSeededJob(t *testing.T, s *harness.Stack, jobID string) (seededJob, bool) {
	t.Helper()
	dbPath := jobsDBPathResolved(s)
	if _, err := os.Stat(dbPath); err != nil {
		return seededJob{}, false
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open scheduler_jobs.db: %v", err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, jobID).Scan(&value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seededJob{}, false
		}
		t.Fatalf("read job row %s: %v", jobID, err)
	}
	var job seededJob
	if err := json.Unmarshal([]byte(value), &job); err != nil {
		t.Fatalf("decode job row: %v", err)
	}
	return job, true
}

// runNow triggers one manual delivery through the scheduler RPC surface.
func runNow(t *testing.T, s *harness.Stack, jobID string) {
	t.Helper()
	rpc(t, s, "scheduler.run_job", map[string]any{"job_id": jobID})
}

// ---------------------------------------------------------------------------
// autoparity-01: new_once target — mint once, reuse forever, daemon origin
// ---------------------------------------------------------------------------

func TestNewOnceTargetMintsOnceAndReuses(t *testing.T) {
	const jobID = "e2e-ap-newonce"
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			seedTargetJob(t, st, jobID, "new_once")
			return nil
		}),
		// Fast floor so the second fire is a repeat DELIVERY (reuse lane),
		// not a refusal — the refusal lane is autoparity-02's job.
		harness.WithConfigOverlay(map[string]any{
			"scheduler.delivery_floor_seconds": 1,
		}),
	)
	s.Fake.SetChatText("autoparity reply")

	// Fire 1: lazy fire-time mint (the seed bypasses create-time D9).
	runNow(t, s, jobID)
	// The floor stamp rides executeJob's success bookkeeping, strictly
	// AFTER the delivered receipt write — polling on both covers the
	// accepted-delivery lane. Each fire appends pending/in_flight/delivered
	// rows, so the per-fire proof counts DELIVERED-status rows.
	harness.WaitFor(t, 30*time.Second, "first delivery stamped + recorded", func() bool {
		job, ok := readSeededJob(t, s, jobID)
		delivered := job.deliveredReceipts()
		return ok && job.FloorEndsAt != nil && len(delivered) >= 1 && delivered[0] != ""
	})
	job, _ := readSeededJob(t, s, jobID)
	if job.Target == nil || job.Target.Kind != "new_once" || job.Target.SessionID == "" {
		t.Fatalf("target after first fire = %+v, want new_once with persisted session_id", job.Target)
	}
	firstSID := job.Target.SessionID

	// The minted session must be a daemon-origin row in sessions.db
	// (C2 minter wiring proof — the session was created BY the daemon).
	origin := sessionOrigin(t, s, firstSID)
	if origin != "daemon" {
		t.Fatalf("minted session %s origin = %q, want daemon", firstSID, origin)
	}

	// Wait out the 1s floor, then fire again: reuse, not a new mint.
	time.Sleep(1500 * time.Millisecond)
	runNow(t, s, jobID)
	harness.WaitFor(t, 30*time.Second, "second delivered receipt on the same session", func() bool {
		j, ok := readSeededJob(t, s, jobID)
		return ok && len(j.deliveredReceipts()) >= 2
	})
	job, _ = readSeededJob(t, s, jobID)
	if job.Target.SessionID != firstSID {
		t.Fatalf("target.session_id changed on second fire: %q -> %q (new_once must reuse)", firstSID, job.Target.SessionID)
	}
	if got := job.deliveredReceipts()[1]; got != firstSID {
		t.Fatalf("second delivery target_session_id = %q, want reuse of %q", got, firstSID)
	}
	if fakeRequestCount(s.Fake, "autoparity probe "+jobID) < 2 {
		t.Fatalf("fake LLM did not see both delivered turns; log tail:\n%s", s.Daemon.LogTail())
	}
}

// ---------------------------------------------------------------------------
// autoparity-02: C4 floor refusal on back-to-back run-nows
// ---------------------------------------------------------------------------

func TestRunNowRefusedInsideDeliveryFloor(t *testing.T) {
	const jobID = "e2e-ap-floor"
	// No overlay: the default 60s delivery floor applies.
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			seedTargetJob(t, st, jobID, "new_once")
			return nil
		}),
	)
	s.Fake.SetChatText("autoparity floor reply")

	runNow(t, s, jobID)
	harness.WaitFor(t, 30*time.Second, "first delivery stamped the floor", func() bool {
		job, ok := readSeededJob(t, s, jobID)
		return ok && job.FloorEndsAt != nil && job.FloorEndsAt.After(time.Now())
	})
	job, _ := readSeededJob(t, s, jobID)
	if remaining := time.Until(*job.FloorEndsAt); remaining < 45*time.Second {
		t.Fatalf("floor_ends_at remaining = %v, want ~60s default", remaining)
	}

	// Immediate second run-now: refused with the pinned substring (the
	// HTTP run route maps 'delivery floor active' to 409) and the
	// earliest-retry instant in the message. Retry briefly through the
	// µs window where the first execution has stamped the floor but has
	// not yet cleared the in-memory overlap flag (that refusal reads
	// "already running" — still correct, just not the C4 lane).
	msg := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		msg = rpcError(t, s, "scheduler.run_job", map[string]any{"job_id": jobID})
		if strings.Contains(msg, "delivery floor active") {
			break
		}
		if !strings.Contains(msg, "already running") {
			t.Fatalf("second run-now failed with unexpected error: %q", msg)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(msg, "delivery floor active") {
		t.Fatalf("second run-now never hit the floor refusal; last = %q", msg)
	}
	if !strings.Contains(msg, job.FloorEndsAt.Format(time.RFC3339)) {
		t.Fatalf("refusal message = %q, want the RFC3339 earliest-retry instant %s",
			msg, job.FloorEndsAt.Format(time.RFC3339))
	}

	// The refusal minted/published nothing: still exactly one DELIVERED
	// receipt (three status rows per fire), and the daemon log carries the
	// refusal evidence line.
	if got := len(job.deliveredReceipts()); got != 1 {
		t.Fatalf("delivered receipts = %d, want 1 (refusal must not deliver)", got)
	}
	harness.WaitFor(t, 10*time.Second, "daemon log floor-refusal line", func() bool {
		return strings.Contains(s.Daemon.LogTail(), "delivery floor active")
	})
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// sessionOrigin reads sessions.db and returns the origin column for the
// given session id (fails the test when the row is absent).
func sessionOrigin(t *testing.T, s *harness.Stack, sessionID string) string {
	t.Helper()
	dbPath := filepath.Join(s.StateDir, "sessions.db")
	deadline := time.Now().Add(15 * time.Second)
	var qErr error
	for {
		db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&mode=ro")
		if err == nil {
			var origin string
			qErr = db.QueryRow("SELECT origin FROM sessions WHERE id = ?", sessionID).Scan(&origin)
			db.Close()
			if qErr == nil {
				return origin
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s not found in %s: %v (log tail:\n%s)", sessionID, dbPath, qErr, s.Daemon.LogTail())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// fakeRequestCount counts fake-LLM completion requests whose user message
// carries the needle (the model-boundary proof of delivery).
func fakeRequestCount(f *harness.FakeLLM, needle string) int {
	count := 0
	for _, body := range f.Requests() {
		msgs, _ := body["messages"].([]any)
		for _, m := range msgs {
			msg, ok := m.(map[string]any)
			if !ok {
				continue
			}
			if role, _ := msg["role"].(string); role == "user" {
				if c, _ := msg["content"].(string); strings.Contains(c, needle) {
					count++
					break
				}
			}
		}
	}
	return count
}
