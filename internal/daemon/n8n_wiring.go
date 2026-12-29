package daemon

// n8n_wiring.go — leaf 09-bridge-cli daemon wiring for the n8n promotion
// subsystem (plan 20261224-n8n-promotion, master.md §Architecture + C9).
// Everything here is opt-in dark: [n8n].enabled=false (the shipped default)
// leaves N8nClient/N8nRegistry/N8nPromotionSweeper nil, starts no
// goroutine, and the approval bridge's promote branch answers
// "n8n not configured" (job 2). When enabled, the daemon runs:
//
//   - the C1 client + C3 probe loop (StartProbeLoop)
//   - the C4/C6 preview sweeper (pending promote plans -> dry-run trace)
//   - the C5 drift loop (published rows re-checked against the instance)
//   - the breaker-recovery auto-retry hook (RetryTransientApproved,
//     exactly one attempt per outage episode, episode id = outage-start
//     RFC3339 so the bookkeeping survives daemon restarts, R2)
//
// Secret resolution mirrors the [github] token source exactly
// (github_wiring.go:99-158): promoter_token is a SELECTOR — an existing
// file path (owner-only perms) or a [secrets] broker name — never inline
// secret material, and the value is never logged.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
)

// n8nClientTimeout is the per-request client timeout (leaf brief job 2).
const n8nClientTimeout = 15 * time.Second

// n8nBootRecoverySettleDefault is how long the boot recovery pass (F3) waits
// before its first sweep: the breaker probe + sweeper goroutines are still
// starting, and the plan files a just-completed shutdown may have mid-flight
// written need their locks to be released. One pass per boot, delayed — never
// on the critical boot path.
//
// The wait is a const so it can never be mutated at runtime; a gating test
// shortens it through Components.N8nBootRecoverySettle (delta-C C-08 — the
// package var it used to be was test-order dependent under t.Parallel() or a
// -count rerun that left it shortened).
const n8nBootRecoverySettleDefault = 5 * time.Second

// n8nBootSettleDelay resolves the settle wait for this Components instance.
func (c *Components) n8nBootSettleDelay() time.Duration {
	if c != nil && c.N8nBootRecoverySettle > 0 {
		return c.N8nBootRecoverySettle
	}
	return n8nBootRecoverySettleDefault
}

// n8nSweepClient is the daemon-local seam the recovery + drift ticker
// goroutines gate and drive through: promotion.PublishClient (every verb
// the two sweeps issue) plus BreakerState (the gate's only input).
// Production binds the concrete *n8n.Client (compile assertion at the
// bottom of this file); the breaker-state tests inject a stub, because
// Components.N8nClient is a concrete *n8n.Client field that tests cannot
// stand in for without a fake instance parked in halfOpen.
type n8nSweepClient interface {
	promotion.PublishClient
	BreakerState() string
}

// initializeN8nPromotion constructs the promotion subsystem when
// [n8n].enabled && base_url != "". Called from daemon.go beside
// initializeSkillEvolver (same ordering: the plan managers must exist —
// the sweeper lists plans through them). Failure posture is the repo's
// opt-in degrade: log and leave everything nil, never fail the boot —
// a misconfigured n8n block must not take the daemon down (R1 intent).
func (c *Components) initializeN8nPromotion(cfg *config.Config, logger *slog.Logger) {
	if c == nil || cfg == nil || !cfg.N8n.Enabled {
		return
	}
	if strings.TrimSpace(cfg.N8n.BaseURL) == "" {
		// F6a: enabled=true without base_url is a misconfiguration, not
		// a disabled feature — say so once at boot instead of silently
		// building nothing (the shipped default enabled=false stays
		// silent above).
		logger.With("component", "n8n-promotion").
			Warn("n8n promotion enabled but base_url empty; feature inactive")
		return
	}
	log := logger.With("component", "n8n-promotion")

	token, err := c.resolveN8nPromoterToken(cfg.N8n.PromoterToken, log)
	if err != nil {
		log.Error("n8n promotion disabled: promoter token unresolved", "error", err)
		return
	}

	registry, err := promotion.OpenRegistry(config.MeeptPath("n8n-registry.db"))
	if err != nil {
		log.Error("n8n promotion disabled: registry open failed", "error", err)
		return
	}

	client := n8n.NewClient(n8n.Config{
		BaseURL:  cfg.N8n.BaseURL,
		APIToken: token,
		Timeout:  n8nClientTimeout,
	})
	client.StartProbeLoop(c.ctx)
	c.N8nClient = client
	c.N8nRegistry = registry
	c.N8nScan = n8nScanConfig(cfg, log)

	// Plan source: the sink directory's file scan (pending, C4 stage
	// listing) extended with approved-plan enumeration from the plan
	// managers, so RetryTransientApproved sees approved candidates
	// (candidates are re-verified from disk; over-inclusive is safe —
	// publishTransientCandidate, leaf 07 note to 09).
	source := &n8nPlanSource{
		dir: cfg.Skills.Evolver.PlanDir,
		managers: func() []*plan.PlanManager {
			return []*plan.PlanManager{c.EvolverPlanManager, c.PlanManager}
		},
	}
	c.N8nPlanSource = source

	sweeper := promotion.NewPreviewSweeper(client, source, promotion.PreviewConfig{
		Interval: cfg.N8n.PreviewInterval,
		Scan:     c.N8nScan,
		Logger:   log,
	})
	sweeper.Start(c.ctx)
	c.N8nPromotionSweeper = sweeper

	// Breaker-recovery hook: one auto-retry pass per outage episode.
	// The hook fires on the goroutine that closed the breaker and must
	// not block, so the re-drive runs detached on the components ctx.
	client.OnRecovery(func(episodeID string) {
		go func() {
			attempts, err := promotion.RetryTransientApproved(
				c.ctx, c.N8nClient, c.N8nRegistry, c.N8nPlanSource, c.N8nScan, episodeID)
			if err != nil {
				log.Warn("n8n promotion auto-retry pass failed", "episode", episodeID, "error", err)
				return
			}
			if attempts > 0 {
				log.Info("n8n promotion auto-retry pass ran after breaker recovery",
					"episode", episodeID, "attempts", attempts)
			}
		}()
	})

	c.startN8nDriftLoop(client, cfg.N8n.DriftInterval, log)
	c.startN8nRecoverySweep(client, source, cfg.N8n.PreviewInterval, log)

	log.Info("n8n promotion sweepers started",
		"interval", cfg.N8n.PreviewInterval,
		"drift_interval", cfg.N8n.DriftInterval,
		"base_url", cfg.N8n.BaseURL)
}

// startN8nRecoverySweep runs the F3 crash-recovery machinery: one boot
// pass after a short settle delay (re-drive stranded approvals + F4
// orphan-live detection), then a periodic pass on the preview_interval
// cadence. Kept separate from the preview sweeper (its own goroutine)
// per the leaf-09 separation ruling — the preview tick must stay
// single-flight for its own stage machine, and a recovery failure must
// never starve previewing. C3 fail-open: while the breaker is open,
// passes are skipped silently (the breaker owns episode logging); an
// open breaker means every client call would short-circuit anyway.
// Goroutine exits with c.ctx and is joined by stopN8nPromotion
// through n8nLoops BEFORE the registry Close (F6b). Breaker gate: passes
// are skipped ONLY while the breaker is "open" — halfOpen is worth one
// attempt (see the recoverOnce gate comment for the live finding).
func (c *Components) startN8nRecoverySweep(cl n8nSweepClient, pr promotion.PlanSource, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = config.DefaultN8nPreviewInterval
	}
	recoverOnce := func() {
		// halfOpen is NOT skipped (live finding 2026-12-28, T6):
		// halfOpen only closes when a real METHOD call succeeds
		// (breaker.go — the trial admitted by callWithBreaker's gate
		// closes the episode), and in a quiet daemon the only callers
		// left are these sweeps. Gating on "closed" parked the breaker
		// at halfOpen forever after an outage and the approved-unapplied
		// plans were never re-driven. Skipping ONLY on "open" is safe
		// against spam: callWithBreaker admits exactly one trial per
		// halfOpen episode (breaker.go trial flag) and every other call
		// short-circuits with breaker_open — halfOpen+fail re-opens
		// silently (same episode), halfOpen+success closes and the
		// publish lands.
		if cl.BreakerState() == "open" {
			return // fail-open: no traffic against an open breaker
		}
		n, err := promotion.RecoverApprovedPromotions(
			c.ctx, cl, c.N8nRegistry, pr, c.N8nScan)
		if err != nil {
			logger.Warn("n8n promotion recovery sweep failed to list plans", "error", err)
			return
		}
		if n > 0 {
			logger.Info("n8n promotion recovery sweep re-drove stranded approvals", "plans", n)
		}
	}
	c.n8nLoops.Add(1)
	go func() {
		defer c.n8nLoops.Done()
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(c.n8nBootSettleDelay()):
		}
		recoverOnce()
		// F4 boot detection pass (log-only, owner rule: never act).
		// Same halfOpen rule as recoverOnce above: halfOpen is worth
		// one attempt, only "open" skips.
		if cl.BreakerState() != "open" {
			if _, err := promotion.ScanOrphanLivePromotions(c.ctx, cl, c.N8nRegistry); err != nil {
				logger.Debug("n8n promotion orphan scan skipped", "error", err)
			}
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-ticker.C:
				recoverOnce()
			}
		}
	}()
}

// resolveN8nPromoterToken resolves the promoter_token selector to token
// material, mirroring resolveGitHubTokenSource's precedence
// (github_wiring.go:126): 1) an existing regular file path (~ and
// MEEPT_HOME expanded) with owner-only perms read as a token file;
// 2) a named secret in the [secrets] broker (built on demand through
// ensureSecretBroker). The token value is NEVER logged.
func (c *Components) resolveN8nPromoterToken(selector string, logger *slog.Logger) (string, error) {
	if strings.TrimSpace(selector) == "" {
		return "", errors.New("n8n.promoter_token is required when n8n.enabled (a token file path or a [secrets] broker name)")
	}
	path := config.ExpandMeeptPath(selector)
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		if fi.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("n8n token file %s has group/other access bits; chmod it to 0600 or use a [secrets] broker name", path)
		}
		data, err := os.ReadFile(path) //nolint:gosec // owner-only token file, same posture as the github token source
		if err != nil {
			return "", fmt.Errorf("read n8n token file: %w", err)
		}
		token := strings.TrimSpace(string(data))
		if token == "" {
			return "", fmt.Errorf("n8n token file %s is empty", path)
		}
		logger.Info("n8n promoter token resolved", "source", "file")
		return token, nil
	}
	if c.SecretBroker == nil {
		c.SecretBroker = c.ensureSecretBroker(logger)
	}
	if c.SecretBroker != nil {
		token, err := c.SecretBroker.Value(selector)
		if err != nil {
			return "", fmt.Errorf("secrets broker: resolve n8n promoter token %q: %w", selector, err)
		}
		if strings.TrimSpace(token) == "" {
			return "", fmt.Errorf("secrets broker: n8n promoter token %q resolved empty", selector)
		}
		logger.Info("n8n promoter token resolved", "source", "secrets-broker")
		return token, nil
	}
	return "", fmt.Errorf("n8n promoter token %q is not a file path and no [secrets] broker is configured", selector)
}

// n8nScanConfig maps the C9 [n8n.promotion] block onto the C6 ScanConfig.
// The scanner's "meept-daemon" special token is expanded HERE (leaf 04
// ruling: the scanner stays host-name dumb) to the daemon's HTTP listener
// hosts, the callback targets of the promotion round trip (C10).
func n8nScanConfig(cfg *config.Config, logger *slog.Logger) promotion.ScanConfig {
	hosts := make([]string, 0, len(cfg.N8n.Promotion.AllowedHosts)+3)
	for _, h := range cfg.N8n.Promotion.AllowedHosts {
		if h == "meept-daemon" {
			hosts = append(hosts, daemonCallbackHosts(cfg)...)
			continue
		}
		hosts = append(hosts, h)
	}
	scan := promotion.ScanConfig{
		AllowedHosts: hosts,
		BlockedNodes: cfg.N8n.Promotion.BlockedNodes,
		MinInterval:  cfg.N8n.Promotion.MinInterval,
		MaxNodes:     cfg.N8n.Promotion.MaxNodes,
	}
	if logger != nil && len(scan.AllowedHosts) == 0 {
		logger.Warn("n8n promotion: empty allowed_hosts — every http_request workflow will fail the policy scan; set n8n.promotion.allowed_hosts")
	}
	return scan
}

// daemonCallbackHosts are the hosts a promoted workflow may POST back to
// on the unified HTTP/WS listener (C10 envelope target). The listener
// binds loopback by default, so "localhost" and "127.0.0.1" are always
// accepted for the callback pattern; an explicit non-loopback operator
// bind adds its host too.
func daemonCallbackHosts(cfg *config.Config) []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	addr := cfg.Transport.HTTP.ListenAddr()
	if h, _, err := splitHostPort(addr); err == nil && h != "" {
		hosts = append(hosts, h)
	}
	return hosts
}

// splitHostPort parses a listen address into host/port, tolerating a
// bare ":port" (empty host).
func splitHostPort(addr string) (string, string, error) {
	if addr == "" {
		return "", "", nil
	}
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, "", nil
	}
	return addr[:i], addr[i+1:], nil
}

// ---------------------------------------------------------------------------
// Drift loop (master C3/C5)
// ---------------------------------------------------------------------------

// n8nDriftAdapter projects the concrete *n8n.Workflow (C1) onto the
// registry's promotion.WorkflowView and translates the leaf-05 404
// contract: APIError{Code:"HTTP_404"} -> promotion.ErrWorkflowNotFound
// so CheckDrift marks not_found instead of skipping (registry.go:38).
type n8nDriftAdapter struct {
	client n8nSweepClient
}

func (a n8nDriftAdapter) GetWorkflowDetails(ctx context.Context, id, detail string) (*promotion.WorkflowView, error) {
	wf, err := a.client.GetWorkflowDetails(ctx, id, detail)
	if err != nil {
		var api *n8n.APIError
		if errors.As(err, &api) && api.Code == "HTTP_404" {
			return nil, fmt.Errorf("%w: %v", promotion.ErrWorkflowNotFound, err)
		}
		return nil, err
	}
	if wf == nil {
		return nil, fmt.Errorf("%w: empty details for %s", promotion.ErrWorkflowNotFound, id)
	}
	return &promotion.WorkflowView{
		ActiveVersionID: wf.ActiveVersionID,
		IsArchived:      wf.IsArchived,
	}, nil
}

// startN8nDriftLoop runs CheckDrift every drift_interval on the
// components lifecycle context. The tick is SKIPPED only while the
// breaker is "open" (C3 fail-open: outage -> no traffic, single episode
// log, next tick re-checks). halfOpen ticks run: the drift check is
// itself one of the few calls that can close a halfOpen breaker on a
// quiet daemon (live finding 2026-12-28 — same deadlock as the recovery
// sweep; callWithBreaker admits exactly one trial, so no spam). Exits
// with c.ctx and is joined through n8nLoops by stopN8nPromotion BEFORE
// the registry Close, so a tick can never query a closed SQLite handle
// mid-race (F6b).
func (c *Components) startN8nDriftLoop(cl n8nSweepClient, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = config.DefaultN8nDriftInterval
	}
	adapter := n8nDriftAdapter{client: cl}
	c.n8nLoops.Add(1)
	go func() {
		defer c.n8nLoops.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-ticker.C:
				if cl.BreakerState() == "open" {
					logger.Debug("n8n drift check skipped (breaker open)")
					continue
				}
				drifted, err := c.N8nRegistry.CheckDrift(c.ctx, adapter)
				if err != nil {
					logger.Warn("n8n drift check failed", "error", err)
					continue
				}
				if drifted > 0 {
					logger.Warn("n8n promotion drift marked", "newly_drifted", drifted)
				}
			}
		}
	}()
}

// ---------------------------------------------------------------------------
// PlanSource adapter (preview.go FROZEN seam: "leaf 09 implements
// PlanSource against the sink store")
// ---------------------------------------------------------------------------

// n8nPlanSource lists promote_workflow candidates for the sweeper and the
// retry paths. Pending plans come from the sink directory scan through
// promotion.DefaultPlanSource (the reference implementation: provenance +
// candidate extraction); approved plans are enumerated from the plan
// managers' stores (RetryTransientApproved needs them — leaf 07 note) and
// carry path-only records: every consumer re-verifies stage/provenance
// from disk before acting, so over-inclusion is safe by construction.
// Write methods delegate verbatim to DefaultPlanSource (the surgical
// stage.go helpers).
type n8nPlanSource struct {
	dir string
	// managers snapshots the (possibly nil) plan managers fresh per call
	// so a late-configured evolver sink is still visible.
	managers func() []*plan.PlanManager
}

func (s *n8nPlanSource) ListPendingPromotions(ctx context.Context) ([]promotion.PromotionPlan, error) {
	base := promotion.DefaultPlanSource{Dir: s.dir}
	out, err := base.ListPendingPromotions(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(out))
	for _, pp := range out {
		seen[pp.Path] = true
	}
	for _, mgr := range s.managers() {
		if mgr == nil {
			continue
		}
		// Approved FAMILY, not just state=="approved": with a
		// TaskCreator wired, ApprovePlan races approved -> synthesizing
		// -> executing -> completed within seconds of the plan.approved
		// event, so a ListApprovedPlans-only scan never saw a real
		// candidate in production (live finding 2026-12-27 — every
		// RetryTransientApproved/RecoverApprovedPromotions sweep listed
		// zero plans). rejected/cancelled are excluded by construction
		// (not in this set); over-inclusion stays safe because every
		// consumer re-verifies stage/provenance from disk.
		inFamily, ferr := mgr.ListPlansInStates(ctx,
			plan.StateApproved,
			plan.StateSynthesizing,
			plan.StateExecuting,
			plan.StateCompleted,
			plan.StateConfirmed,
		)
		if ferr != nil {
			// Shared manager may not exist in degraded wiring; the sink
			// manager covers the real path. Log-level visibility belongs
			// to the caller's next tick.
			continue
		}
		for _, p := range inFamily {
			if p == nil || p.FilePath == "" || seen[p.FilePath] {
				continue
			}
			// Census filter on disk truth: only promote provenance plans
			// join the listing (lifecycle's exported reader — promotion
			// package stays untouched per leaf ownership).
			if lifecycle.EvolverPlanActionFile(p.FilePath) != string(lifecycle.ProposalPromote) {
				continue
			}
			seen[p.FilePath] = true
			out = append(out, promotion.PromotionPlan{
				Path:       p.FilePath,
				ProposalID: lifecycle.EvolverPlanProposalIDFile(p.FilePath),
			})
		}
	}
	return out, nil
}

func (s *n8nPlanSource) WriteMeta(ctx context.Context, path string, updates map[string]string) error {
	return promotion.DefaultPlanSource{Dir: s.dir}.WriteMeta(ctx, path, updates)
}

func (s *n8nPlanSource) ReplaceSection(ctx context.Context, path, heading, body string) error {
	return promotion.DefaultPlanSource{Dir: s.dir}.ReplaceSection(ctx, path, heading, body)
}

// stopN8nPromotion releases the promotion handles during stopComponents.
// Order (F6b/F6c): mark stopped (Configured() flips false immediately, so
// no NEW RPC work starts), join the sweeper loop, then join the
// daemon-owned ticker goroutines (drift + boot recovery) BEFORE closing
// the registry SQLite handle or the client pool — a tick mid-CheckDrift
// then finishes against live handles instead of racing the Close. The
// fields are deliberately NOT nil-ed afterwards (F6c): live n8n.* RPC
// handlers read them without synchronisation, and a concurrent nil write
// is a data race; post-stop refusal rides on the n8nStopped flag instead
// (see the Components field comment). Double-stop safe: every step is
// idempotent (Close on a closed registry errors — reported, not fatal).
func (c *Components) stopN8nPromotion() {
	if c == nil {
		return
	}
	c.n8nStopped.Store(true)
	if c.N8nPromotionSweeper != nil && c.N8nPromotionSweeper.Started() {
		<-c.N8nPromotionSweeper.Done()
	}
	c.n8nLoops.Wait()
	if c.N8nRegistry != nil {
		if err := c.N8nRegistry.Close(); err != nil {
			if c.Logger != nil {
				c.Logger.Warn("failed to close n8n promotion registry", "error", err)
			}
		}
	}
	if c.N8nClient != nil {
		c.N8nClient.Close()
	}
}

// compile-time proofs of the frozen seams bound here.
var (
	_ promotion.N8nClient   = (*n8n.Client)(nil)
	_ n8nSweepClient        = (*n8n.Client)(nil)
	_ promotion.DriftClient = n8nDriftAdapter{}
	_ promotion.PlanSource  = (*n8nPlanSource)(nil)
)
