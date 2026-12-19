package mcp

import (
	"context"
	"fmt"
	"time"
)

// C5 bounded-respawn policy (mission-control-foundation leaf 09): the MCP
// health monitor respawns enabled-but-disconnected servers automatically,
// capped at maxRespawnAttempts per rolling respawnWindow per server. Past
// the cap the manager gives up: the server stays StateError with the
// operator-visible RespawnGivenUp flag set, and one slog.Warn fires at the
// give-up transition (never per tick).

const (
	// maxRespawnAttempts is the C5-frozen restart cap per server.
	maxRespawnAttempts = 3
	// respawnWindow is the rolling window the cap is measured over.
	respawnWindow = time.Hour
)

// clockNow returns the manager's respawn clock (time.Now in production;
// white-box tests override respawnNow to age out the rolling window).
func (m *Manager) clockNow() time.Time {
	if m.respawnNow != nil {
		return m.respawnNow()
	}
	return time.Now()
}

// claimRespawnAttempt consults the rolling respawn budget for a server and,
// if a restart attempt is allowed, records it. Counter slices live on
// m.restarts under m.mu (next to stats); the lock is never held across the
// restart I/O itself — callers do the I/O after this returns.
//
// Returns allowed=false when the cap is reached. When capped, the server's
// stats entry is pinned to StateError with RespawnGivenUp=true; gaveUpNow
// reports the first transition into give-up so the caller can warn exactly
// once per give-up episode. A fresh allowed attempt (window rolled past
// the old failures) clears the give-up latch again.
func (m *Manager) claimRespawnAttempt(name string) (allowed bool, gaveUpNow bool) {
	now := m.clockNow()
	cutoff := now.Add(-respawnWindow)

	m.mu.Lock()
	defer m.mu.Unlock()

	// Prune attempts that have aged out of the rolling window.
	kept := m.restarts[name][:0]
	for _, t := range m.restarts[name] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= maxRespawnAttempts {
		m.restarts[name] = kept
		st := m.stats[name]
		if st == nil {
			st = &ServerStats{}
			m.stats[name] = st
		}
		gaveUpNow = !st.RespawnGivenUp
		st.State = StateError
		st.RespawnGivenUp = true
		return false, gaveUpNow
	}
	m.restarts[name] = append(kept, now)
	if st, ok := m.stats[name]; ok && st != nil {
		st.RespawnGivenUp = false
	}
	return true, false
}

// RestartServer (re)starts a configured MCP server by name. This is the
// single exported restart knob (C5): the health monitor's only respawn path
// goes through it, and the 3-per-rolling-hour cap is enforced here, so
// manual and automatic restarts share one budget policy.
//
// Semantics: an existing (dead or stale) client entry for the name is
// stopped and removed first, then StartServer re-creates it. StartServer's
// own guards stay authoritative — disabled servers and unpinned npx/uvx
// commands (issue #166) are refused with the same errors as before.
// Returns an error when the server is unknown/disabled, when the respawn
// budget is exhausted (give-up), or when the underlying start fails.
func (m *Manager) RestartServer(ctx context.Context, name string) error {
	m.mu.RLock()
	cfg, known := m.configs[name]
	m.mu.RUnlock()
	if !known {
		return fmt.Errorf("server %q not configured", name)
	}
	if !cfg.IsEnabled() {
		return fmt.Errorf("server %q is disabled", name)
	}

	allowed, gaveUpNow := m.claimRespawnAttempt(name)
	if !allowed {
		if gaveUpNow {
			m.logger.Warn("giving up on MCP respawn: restart cap reached",
				"server", name,
				"max_restart_attempts", maxRespawnAttempts,
				"window", respawnWindow.String(),
			)
		}
		return fmt.Errorf("server %q: respawn cap reached (%d per %s); giving up until the window rolls",
			name, maxRespawnAttempts, respawnWindow)
	}

	// Stop a stale/dead client before the fresh start. Snapshot + delete
	// under the lock, Close (subprocess I/O) outside it.
	m.mu.Lock()
	stale := m.clients[name]
	if stale != nil {
		delete(m.clients, name)
	}
	m.mu.Unlock()
	if stale != nil {
		if err := stale.Close(); err != nil {
			m.logger.Warn("error closing stale MCP client during restart", "server", name, "error", err)
		}
	}

	return m.StartServer(ctx, cfg)
}
