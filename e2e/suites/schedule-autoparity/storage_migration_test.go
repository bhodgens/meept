//go:build e2e

// autoparity-03 (leaf 05-timing-storage/03 T5): the jobs.json ->
// scheduler_jobs.db backbone migration at the daemon boundary.
//
// Scenario: a legacy jobs.json is planted in the state dir BEFORE the first
// boot. On boot the scheduler store must (a) migrate its rows into
// scheduler_jobs.db, (b) rename the legacy file to jobs.json.migrated-<ts>
// — never delete it, (c) keep scheduler_claims.db co-located (derived from
// FilePath(), which now returns the jobs db path), and after a SIGTERM +
// restart over the SAME MEEPT_HOME: (d) not re-migrate (still exactly one
// migrated file, jobs.json stays gone), (e) load the job from the db and
// fire it post-restart (marker file proves the row survived and the cron
// entry was rebuilt from the SQLite store).

package scheduleautoparity

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go sqlite driver for the jobs-db assertions

	"github.com/bhodgens/meept/e2e/harness"
)

// ---------------------------------------------------------------------------
// restart primitives (same shape as e2e/suites/scheduler/delivery_test.go)
// ---------------------------------------------------------------------------

// stopDaemonByPid SIGTERMs the pid and waits for exit (SIGKILL after 10s).
func stopDaemonByPid(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = proc.Kill()
		<-done
	}
}

// bootScratchDaemon spawns a fresh daemon against the SAME sandbox and waits
// for /health. Same flags/env as harness.Daemon.boot.
func bootScratchDaemon(t *testing.T, s *harness.Stack) *os.Process {
	t.Helper()

	bin := harness.DaemonPath(t)
	logPath := filepath.Join(s.Work, "daemon-restart.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open restart daemon log: %v", err)
	}
	defer logFile.Close()

	cmd := exec.Command(bin,
		"-c", filepath.Join(s.MeeptHome, "meept.json5"),
		"-d", s.StateDir,
		"-s", s.SocketPath,
	)
	cmd.Dir = s.Work
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = s.Env()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start re-boot daemon: %v", err)
	}

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
			ForceAttemptHTTP2: false,
		},
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(s.HTTPBaseURL() + "/health") //nolint:noctx // bounded poll in test harness
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return cmd.Process
			}
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("re-booted daemon not healthy within 60s; restart log tail:\n%s", tailFile(t, logPath))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// tailFile returns the last ~4KB of a file for failure diagnostics.
func tailFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return "(unreadable: " + err.Error() + ")"
	}
	if len(data) > 4096 {
		data = data[len(data)-4096:]
	}
	return string(data)
}

// ---------------------------------------------------------------------------
// autoparity-03: legacy jobs.json -> scheduler_jobs.db across a restart
// ---------------------------------------------------------------------------

// seedLegacyJobsFile plants the PRE-migration jobs.json shape (the StoreData
// interchange format) with one enabled every-minute shell job whose command
// touches a marker file inside the project dir.
func seedLegacyJobsFile(t *testing.T, s *harness.Stack, jobID, marker string) {
	t.Helper()
	doc := map[string]any{
		"version":    1,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
		"jobs": []any{map[string]any{
			"id":         jobID,
			"name":       "e2e " + jobID,
			"type":       "shell",
			"schedule":   "* * * * *",
			"enabled":    true,
			"created_at": time.Now().UTC().Format(time.RFC3339Nano),
			"shell_config": map[string]any{
				"command":        "/bin/sh",
				"args":           []string{"-c", "touch " + marker},
				"work_dir":       s.ProjectDir,
				"capture_output": false,
			},
		}},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("encode legacy jobs.json: %v", err)
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		t.Fatalf("mkdir state dir: %v", err)
	}
	if err := os.WriteFile(jobsDBPath(s), out, 0o600); err != nil {
		t.Fatalf("write legacy jobs.json: %v", err)
	}
}

func TestLegacyJobsFileMigratesIntoSqliteAcrossRestart(t *testing.T) {
	const jobID = "e2e-ap-migration-03"
	marker := ""
	s := harness.Start(t,
		harness.WithPreBootHook(func(st *harness.Stack) error {
			marker = filepath.Join(st.ProjectDir, "ap03-fired.txt")
			seedLegacyJobsFile(t, st, jobID, marker)
			return nil
		}),
	)

	// --- first boot: migration happened at store open ---
	legacyPath := jobsDBPath(s)
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy jobs.json still live after boot (err %v) — backlog migration must rename it aside", err)
	}
	migrated, err := filepath.Glob(legacyPath + ".migrated-*")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(migrated) != 1 {
		t.Fatalf("jobs.json.migrated-* copies = %d, want exactly 1", len(migrated))
	}

	dbPath := jobsDBPathResolved(s)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("scheduler_jobs.db missing at %s after boot: %v", dbPath, err)
	}

	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open scheduler_jobs.db: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var count int
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err := db.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&count); err == nil && count >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jobs table empty after boot: %v (log tail:\n%s)", err, s.Daemon.LogTail())
		}
		time.Sleep(250 * time.Millisecond)
	}

	// The row decodes to the seeded JobConfig (whole-unit value column).
	var value string
	if err := db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, jobID).Scan(&value); err != nil {
		t.Fatalf("migrated job row %s missing: %v", jobID, err)
	}
	var row struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Schedule string `json:"schedule"`
		Enabled  bool   `json:"enabled"`
	}
	if err := json.Unmarshal([]byte(value), &row); err != nil {
		t.Fatalf("decode migrated row: %v", err)
	}
	if row.ID != jobID || row.Type != "shell" || row.Schedule != "* * * * *" || !row.Enabled {
		t.Fatalf("migrated row drifted from the seeded job: %+v", row)
	}

	// Claims db co-location pin (scheduler.go derives
	// filepath.Dir(store.FilePath()) with FilePath() = the .db path).
	if _, err := os.Stat(filepath.Join(s.StateDir, "scheduler_claims.db")); err != nil {
		t.Fatalf("scheduler_claims.db not co-located with the jobs db: %v", err)
	}

	// --- restart over the SAME MEEPT_HOME: no re-migrate, job still fires ---
	oldPID := s.Daemon.Pid()
	if oldPID == 0 {
		t.Fatal("harness daemon pid not recorded; cannot restart")
	}
	s.Daemon.Stop()
	socketGone := time.Now().Add(15 * time.Second)
	for time.Now().Before(socketGone) {
		if _, err := os.Stat(s.SocketPath); os.IsNotExist(err) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Kill the marker so the post-restart fire is unambiguous: the old
	// daemon's cron may have already touched it before SIGTERM landed.
	_ = os.Remove(marker)

	proc := bootScratchDaemon(t, s)
	t.Cleanup(func() { stopDaemonByPid(t, proc.Pid) })

	// Exactly one migrated copy still — the second open must NOT re-migrate,
	// and jobs.json must stay absent from the live path.
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatal("jobs.json reappeared at the live path after restart")
	}
	migrated2, _ := filepath.Glob(legacyPath + ".migrated-*")
	if len(migrated2) != 1 {
		t.Fatalf("post-restart migrated copies = %d, want still exactly 1 (no double-migration)", len(migrated2))
	}

	// The migrated job is LIVE again: cron rebuilt from the db row, marker
	// touched on the next minute boundary (second-optional cron at minute
	// granularity; allow a generous fire window like scheduler-01).
	fireDeadline := time.Now().Add(100 * time.Second)
	fired := false
	for time.Now().Before(fireDeadline) {
		if _, err := os.Stat(marker); err == nil {
			fired = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !fired {
		t.Fatalf("migrated job never fired post-restart (marker %s absent); restart log tail:\n%s",
			marker, tailFile(t, filepath.Join(s.Work, "daemon-restart.log")))
	}

	// And the daemon's own bookkeeping landed back in the db, proving the
	// post-restart store wrote through SQLite, not a legacy file.
	var runCount float64
	bookDeadline := time.Now().Add(20 * time.Second)
	for {
		if err := db.QueryRow(`SELECT json_extract(value, '$.run_count') FROM jobs WHERE key = ?`, jobID).Scan(&runCount); err == nil && runCount >= 1 {
			break
		}
		if time.Now().After(bookDeadline) {
			var raw string
			_ = db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, jobID).Scan(&raw)
			t.Fatalf("run accounting never landed in the db row after the post-restart fire: %v (row: %s)", err, strings.TrimSpace(raw))
		}
		time.Sleep(500 * time.Millisecond)
	}
}
