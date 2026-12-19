package mcp

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// TestMCPHealthRespawns pins the C5 bounded-respawn semantics for leaf 09:
// max 3 restart attempts per server per rolling hour via the exported
// RestartServer knob (the health monitor's only restart path), then
// give-up: state pinned to StateError, operator-visible RespawnGivenUp
// flag, exactly one slog.Warn per give-up episode, and further calls are
// no-op cap rejections (no new process spawn).
//
// Fake dead server: Command ["/usr/bin/false"] — the stdio transport
// spawns it, it exits before the MCP handshake, Connect fails fast. The
// observable is which error came back: a connect failure means a spawn
// was attempted; "respawn cap reached" means the budget rejected it.
func TestMCPHealthRespawns(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m := NewManager(logger)
	t.Cleanup(m.StopAll)

	const name = "respawn-dead"
	cfg := ServerConfig{Name: name, Type: "stdio", Command: []string{"/usr/bin/false"}}
	m.SetConfigs([]ServerConfig{cfg})
	ctx := context.Background()

	counts := func(err error) (spawns, caps int) {
		if err != nil && strings.Contains(err.Error(), "respawn cap reached") {
			return 0, 1
		}
		return 1, 0
	}

	// --- T1: four RestartServer calls -> three real attempts, then give-up.
	var totalSpawns, totalCaps int
	for range 4 {
		err := m.RestartServer(ctx, name)
		if err == nil {
			t.Fatal("expected failing fake server to error")
		}
		s, c := counts(err)
		totalSpawns += s
		totalCaps += c
	}
	if totalSpawns != 3 {
		t.Errorf("restart attempts: got %d spawns, want 3 (cap=%d, deltas logged:\n%s)", totalSpawns, totalCaps, logs.String())
	}
	if totalCaps != 1 {
		t.Errorf("cap rejections: got %d, want 1 on the 4th call", totalCaps)
	}

	// Give-up stickiness: further calls never spawn, only reject.
	for range 3 {
		err := m.RestartServer(ctx, name)
		if err == nil {
			t.Fatal("expected capped RestartServer to keep erroring")
		}
		if s, _ := counts(err); s != 0 {
			t.Errorf("give-up not sticky: call after cap spawned a process")
		}
	}

	// Operator-visible aftermath: StateError + RespawnGivenUp.
	if _, st, ok := m.ServerStatus(name); !ok || st.State != StateError || !st.RespawnGivenUp {
		t.Errorf("post-give-up stats = %+v (ok=%v), want State=%q RespawnGivenUp=true", st, ok, StateError)
	}

	// Give-up warn fires exactly once (not per call/tick).
	if n := strings.Count(logs.String(), "giving up on MCP respawn"); n != 1 {
		t.Errorf("give-up warns: got %d, want exactly 1. Logs:\n%s", n, logs.String())
	}

	// --- T2: the window rolls — three attempts 2h ago age out and a
	// fresh budget opens (and the give-up latch clears).
	base := time.Now()
	m.respawnNow = func() time.Time { return base.Add(2 * time.Hour) }
	err := m.RestartServer(ctx, name)
	if err != nil && strings.Contains(err.Error(), "respawn cap reached") {
		t.Errorf("aged-out budget still capped: RestartServer rejected a fresh attempt")
	}
	if _, st, ok := m.ServerStatus(name); ok && st.RespawnGivenUp {
		// Give-up flag should clear on a fresh allowed attempt; the
		// failed restart re-records error state but not give-up.
		t.Errorf("RespawnGivenUp still set after fresh-budget attempt")
	}
}

// TestCheckHealthRespawnsBounded pins the monitor wiring: checkHealth
// marks dead connected-list clients as StateError AND drives respawn
// through RestartServer, honoring the same cap; the loop survives
// restart failures.
func TestCheckHealthRespawnsBounded(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelError}))
	m := NewManager(logger)
	t.Cleanup(m.StopAll)

	const name = "monitor-dead"
	cfg := ServerConfig{Name: name, Type: "stdio", Command: []string{"/usr/bin/false"}}
	m.SetConfigs([]ServerConfig{cfg})

	// Seed a client whose transport is not running (IsConnected()==false),
	// as if the server process died after a successful start.
	dead := NewClient(name, &mockTransport{}, logger)
	m.mu.Lock()
	m.clients[name] = dead
	m.stats[name] = &ServerStats{State: StateActive}
	m.mu.Unlock()

	ctx := context.Background()
	for range 5 {
		m.checkHealth(ctx) // must not panic despite every restart failing
	}

	m.mu.Lock()
	attempts := len(m.restarts[name])
	m.mu.Unlock()
	if attempts != 3 {
		t.Errorf("monitor respawn attempts: got %d, want 3 (rolling-hour cap)", attempts)
	}
	if _, st, ok := m.ServerStatus(name); !ok || st.State != StateError || !st.RespawnGivenUp {
		t.Errorf("post-cap health state = %+v (ok=%v), want State=%q RespawnGivenUp=true", st, ok, StateError)
	}
}
