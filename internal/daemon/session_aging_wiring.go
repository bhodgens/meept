package daemon

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/bhodgens/meept/internal/session/archive"
)

// sessions.db aging maintenance (session-fidelity C-H3 / master GC10).
//
// Boot always runs Manager.Recover (crash recovery is not optional even when
// the feature is opt-in). When session.aging.enabled is true a periodic
// ticker runs Recover -> Rollover(eligible) -> VacuumHot every
// interval_hours. The wiring mirrors the tool-spill sweep
// (internal/daemon/spill_wiring.go): a done channel captured locally, panic
// recovery with debug.Stack() per internal/daemon/AGENTS.md, and a stop that
// waits for the goroutine and is safe when the ticker never started.
const defaultSessionAgingIntervalHours = 24

// runSessionAgingRecover performs one crash-recovery pass and logs the
// outcome. Errors are logged and never returned to a fatal path: a failed
// recovery must not take the daemon down.
func (c *Components) runSessionAgingRecover() {
	if c == nil || c.SessionArchive == nil {
		return
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	rep, err := c.SessionArchive.Recover(ctx)
	if err != nil {
		c.Logger.Warn("session aging recovery failed", "error", err)
		return
	}
	if rep == nil {
		return
	}
	if len(rep.CompletedRollovers) > 0 || len(rep.CompletedThaws) > 0 || len(rep.OrphanArchiveSessions) > 0 {
		c.Logger.Info("session aging recovery complete",
			"completed_rollovers", len(rep.CompletedRollovers),
			"completed_thaws", len(rep.CompletedThaws),
			"orphan_archive_sessions", len(rep.OrphanArchiveSessions))
	}
}

// runSessionAgingTick executes one maintenance cycle: Recover first (so an
// interrupted transition is completed before new work is attempted), then
// Rollover over all eligible sessions, then VacuumHot to reclaim hot space.
// Each step logs errors and continues; a tick never panics the daemon.
func (c *Components) runSessionAgingTick() {
	if c == nil || c.SessionArchive == nil {
		return
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	c.runSessionAgingRecover()

	rep, err := c.SessionArchive.Rollover(ctx, archive.RolloverOptions{})
	if err != nil {
		c.Logger.Warn("session aging rollover failed", "error", err)
	} else if rep != nil && (len(rep.Rolled) > 0 || len(rep.Skipped) > 0) {
		c.Logger.Info("session aging rollover complete",
			"rolled", len(rep.Rolled),
			"skipped", len(rep.Skipped),
			"archives", len(rep.Archives),
			"bytes_archived", rep.Bytes)
	}

	if err := c.SessionArchive.VacuumHot(ctx); err != nil {
		c.Logger.Warn("session aging hot vacuum failed", "error", err)
	}
}

// sessionAgingInterval resolves the ticker period: the test override field
// wins, then config interval_hours, then the 24h default.
func (c *Components) sessionAgingInterval() time.Duration {
	if c.SessionAgingInterval > 0 {
		return c.SessionAgingInterval
	}
	hours := c.SessionAgingConfig.IntervalHours
	if hours <= 0 {
		hours = defaultSessionAgingIntervalHours
	}
	return time.Duration(hours) * time.Hour
}

// startSessionAging runs the boot recovery pass unconditionally and, when
// session.aging.enabled is true, arms the periodic maintenance ticker. Called
// from Components.Start beside startToolSpillSweep.
func (c *Components) startSessionAging() {
	if c == nil || c.SessionArchive == nil {
		return
	}

	// Boot recovery always (even when the feature is disabled): an
	// interrupted rollover/thaw from a previous daemon run must be completed
	// before the store is served.
	c.runSessionAgingRecover()

	if !c.SessionAgingConfig.Enabled {
		c.Logger.Debug("session aging ticker disabled; boot recovery complete")
		return
	}

	interval := c.sessionAgingInterval()
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	done := make(chan struct{})
	c.SessionAgingTickerDone = done
	ticker := time.NewTicker(interval)
	go func() { //nolint:gosec // daemon-lifetime goroutine, exits via c.ctx like its siblings
		defer close(done)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				func() {
					defer func() {
						if r := recover(); r != nil {
							c.Logger.Error("session aging ticker panic recovered",
								"recovered", r, "stack", string(debug.Stack()))
						}
					}()
					c.runSessionAgingTick()
				}()
			case <-ctx.Done():
				return
			}
		}
	}()
	c.Logger.Info("session aging ticker started",
		"interval_seconds", int(interval.Seconds()),
		"grace_days", c.SessionAgingConfig.GraceDays,
		"cold_grace_days", c.SessionAgingConfig.ColdGraceDays)
}

// stopSessionAging waits for the maintenance ticker goroutine to exit after
// lifecycle ctx cancellation. Safe to call when it was never started. Must be
// called before SessionStore.Close().
func (c *Components) stopSessionAging() {
	if c == nil || c.SessionAgingTickerDone == nil {
		return
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-c.SessionAgingTickerDone:
	case <-timer.C:
		c.Logger.Warn("session aging ticker did not stop within 5s")
	}
}
