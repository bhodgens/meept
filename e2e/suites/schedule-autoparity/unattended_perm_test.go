//go:build e2e

// Suite schedule-autoparity — C6 unattended-posture e2e row (leaf
// 03-unattended-perms/01 T7). Two pre-seeded agent jobs (the create RPC
// surface carries posture params on the tool layer; the durable row is the
// suite's create path, same shape branch 01's rows use):
//
//   - e2e-perm-readonly: permission "read-only". When it fires, the
//     captured chat.request carries "source":"scheduler" AND
//     "permission":"read-only", and the persisted row keeps the posture
//     through the fire's bookkeeping writes (UpdateBookkeeping must not
//     drop the field).
//   - e2e-perm-wsroot: permission "workspace-write" with a persisted
//     agent_config.session_root: the payload additionally carries
//     "session_root".
//
// Evidence surfaces: the RPC bus.subscribe/bus.poll capture of the
// chat.request topic (the same live-bus pattern as the bus-delivery
// suite) and scheduler_jobs.db (the leaf 05/03 migrated store).

package scheduleautoparity

import (
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// seedPermJob pre-writes a jobs.json carrying enabled agent jobs with the
// given posture (+ optional agent_config.session_root) BEFORE the daemon
// boots. @yearly keeps the engine from firing unsolicited deliveries —
// every delivery below is an explicit run-now.
func seedPermJob(t *testing.T, s *harness.Stack, jobs ...map[string]any) {
	t.Helper()
	doc := map[string]any{
		"version":    1,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
		"jobs":       jobs,
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("encode seed jobs.json: %v", err)
	}
	if err := os.WriteFile(jobsDBPath(s), out, 0o600); err != nil {
		t.Fatalf("write seed jobs.json: %v", err)
	}
}

func permAgentJob(jobID, prompt, permission, sessionRoot string) map[string]any {
	agentCfg := map[string]any{"prompt": prompt}
	if sessionRoot != "" {
		agentCfg["session_root"] = sessionRoot
	}
	job := map[string]any{
		"id":           jobID,
		"name":         "e2e perm " + jobID,
		"type":         "agent",
		"schedule":     "@yearly",
		"enabled":      true,
		"created_at":   time.Now().UTC().Format(time.RFC3339),
		"run_count":    0,
		"agent_config": agentCfg,
		"target":       map[string]any{"kind": "new_once"},
	}
	if permission != "" {
		job["permission"] = permission
	}
	return job
}

// chatRequestPayload polls the live bus capture until a chat.request whose
// job_id matches arrives (or the deadline passes), returning its payload.
func chatRequestPayload(t *testing.T, s *harness.Stack, subID string, sinceSeq *int64, wantJobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		raw := rpc(t, s, "bus.poll", map[string]any{
			"subscription_id": subID,
			"since_seq":       *sinceSeq,
		})
		data, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal poll result: %v", err)
		}
		var page struct {
			Events []struct {
				Topic   string          `json:"topic"`
				Payload json.RawMessage `json:"payload"`
				Seq     int64           `json:"seq"`
			} `json:"events"`
			NextSeq int64 `json:"next_seq"`
		}
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatalf("decode poll page: %v", err)
		}
		if page.NextSeq > *sinceSeq {
			*sinceSeq = page.NextSeq
		}
		for _, ev := range page.Events {
			if ev.Topic != "chat.request" {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				continue
			}
			if payload["job_id"] == wantJobID {
				return payload
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("no chat.request for job %s captured; log tail:\n%s", wantJobID, s.Daemon.LogTail())
	return nil
}

func TestUnattendedPermPayloadPlumbing(t *testing.T) {
	const roJob = "e2e-perm-readonly"
	const wsJob = "e2e-perm-wsroot"
	wsRoot := "/tmp/e2e-c6-creator-root"

	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			seedPermJob(t, st,
				permAgentJob(roJob, "c6 read-only probe", "read-only", ""),
				permAgentJob(wsJob, "c6 wsroot probe", "workspace-write", wsRoot),
			)
			return nil
		}),
	)
	s.Fake.SetChatText("c6 reply")

	// Capture the live bus BEFORE firing so the delivery cannot slip past.
	client := harness.DialRPC(t, s.SocketPath)
	sub := client.CallResult("bus.subscribe", map[string]any{
		"topics": []string{"chat.request"},
	})
	subID, _ := sub["subscription_id"].(string)
	if subID == "" {
		t.Fatalf("bus.subscribe returned no subscription_id: %v", sub)
	}
	var since int64

	// Fire both jobs (distinct floor lanes: run-now each, 1s+ apart to
	// stay clear of any shared timing; each job tracks its own floor).
	runNow(t, s, roJob)
	payload := chatRequestPayload(t, s, subID, &since, roJob)
	if payload["source"] != "scheduler" {
		t.Fatalf("read-only delivery lost the source stamp: %v", payload)
	}
	if payload["permission"] != "read-only" {
		t.Fatalf("read-only delivery permission = %v, want \"read-only\"", payload["permission"])
	}
	if _, ok := payload["session_root"]; ok {
		t.Fatalf("read-only delivery must not carry session_root: %v", payload)
	}

	// workspace-write: permission + the creator root ride together.
	time.Sleep(1200 * time.Millisecond)
	runNow(t, s, wsJob)
	payload = chatRequestPayload(t, s, subID, &since, wsJob)
	if payload["permission"] != "workspace-write" || payload["session_root"] != wsRoot {
		t.Fatalf("workspace-write payload = %v, want posture + root %q", payload, wsRoot)
	}

	// The persisted rows keep the posture through the fire's
	// bookkeeping writes (store round-trip, A1 R17 lane).
	harness.WaitFor(t, 15*time.Second, "postures survive fire bookkeeping", func() bool {
		ro, okRO := readSeededJob(t, s, roJob)
		ws, okWS := readSeededJob(t, s, wsJob)
		return okRO && okWS && len(ro.deliveredReceipts()) >= 1 && len(ws.deliveredReceipts()) >= 1
	})
	for _, tc := range []struct {
		jobID, want string
	}{{roJob, "read-only"}, {wsJob, "workspace-write"}} {
		db := jobsSQLiteValue(t, s, tc.jobID)
		if got := db["permission"]; got != tc.want {
			t.Fatalf("persisted row %s permission = %v, want %q", tc.jobID, got, tc.want)
		}
	}
}

// jobsSQLiteValue reads the job row JSON from the migrated SQLite store as
// a generic map (the posture key's presence is asserted on the raw wire,
// not through the typed seededJob shape).
func jobsSQLiteValue(t *testing.T, s *harness.Stack, jobID string) map[string]any {
	t.Helper()
	db, err := sql.Open("sqlite", jobsDBPathResolved(s)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open scheduler_jobs.db: %v", err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, jobID).Scan(&value); err != nil {
		t.Fatalf("read job row %s: %v", jobID, err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		t.Fatalf("decode job row: %v", err)
	}
	return out
}
