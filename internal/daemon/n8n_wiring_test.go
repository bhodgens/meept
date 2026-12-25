package daemon

// n8n_wiring_test.go — fix-wave A (F6) daemon hygiene pins: the
// enabled=false boot constructs NOTHING and stays silent; enabled=true
// with an empty base_url warns instead of silently doing nothing (F6a);
// an unresolvable token degrades (fields stay nil, no panic); the stop
// path joins the ticker goroutines before closing the registry (F6b) and
// is double-stop safe; Configured() refuses post-stop via the explicit
// stopped flag while the handle fields stay non-nil (F6c).

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
)

// memHandler collects every slog record (message + level) for
// assertions. Mutex-guarded: the enabled-boot test has ticker goroutines
// logging while the main goroutine reads.
type memHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *memHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *memHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recs = append(h.recs, r.Clone())
	return nil
}
func (h *memHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *memHandler) WithGroup(string) slog.Handler      { return h }

func wiringTestComponents(t *testing.T) (*Components, *memHandler) {
	t.Helper()
	h := &memHandler{}
	c := &Components{
		Logger: slog.New(h),
		Config: config.DefaultConfig(),
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	t.Cleanup(c.cancel)
	return c, h
}

// TestN8nWiringDisabledConstructsNothing: the shipped default
// (enabled=false) must leave every handle nil, start no goroutine, and
// log nothing at all.
func TestN8nWiringDisabledConstructsNothing(t *testing.T) {
	c, h := wiringTestComponents(t)
	cfg := config.DefaultConfig() // Enabled false by default
	c.initializeN8nPromotion(cfg, c.Logger)
	if c.N8nClient != nil || c.N8nRegistry != nil || c.N8nPromotionSweeper != nil || c.N8nPlanSource != nil {
		t.Fatal("enabled=false must leave the whole subsystem nil")
	}
	if len(h.recs) != 0 {
		for _, r := range h.recs {
			t.Errorf("disabled boot logged %q at boot; must be silent", r.Message)
		}
	}
	// Stop on a never-constructed subsystem: nil-safe, double-safe.
	c.stopN8nPromotion()
	c.stopN8nPromotion()
}

// TestN8nWiringEmptyBaseURLWarns (F6a): enabled=true without base_url is
// a misconfiguration — exactly one Warn naming it, everything nil.
func TestN8nWiringEmptyBaseURLWarns(t *testing.T) {
	c, h := wiringTestComponents(t)
	cfg := config.DefaultConfig()
	cfg.N8n.Enabled = true
	cfg.N8n.BaseURL = "   "
	c.initializeN8nPromotion(cfg, c.Logger)
	if c.N8nClient != nil || c.N8nRegistry != nil {
		t.Fatal("empty base_url must construct nothing")
	}
	warns := 0
	h.mu.Lock()
	for _, r := range h.recs {
		if r.Level == slog.LevelWarn && strings.Contains(r.Message, "base_url empty; feature inactive") {
			warns++
		}
	}
	h.mu.Unlock()
	if warns != 1 {
		t.Errorf("base_url-empty warnings = %d, want exactly 1 (recs: %v)", warns, msgList(h))
	}
}

// TestN8nWiringTokenUnresolvableDegrades: enabled + base_url but a token
// selector that is neither a file nor a broker secret must log an Error,
// construct nothing, and never panic (opt-in degrade posture).
func TestN8nWiringTokenUnresolvableDegrades(t *testing.T) {
	c, h := wiringTestComponents(t)
	t.Setenv("MEEPT_HOME", t.TempDir())
	cfg := config.DefaultConfig()
	cfg.N8n.Enabled = true
	cfg.N8n.BaseURL = "http://127.0.0.1:5678"
	cfg.N8n.PromoterToken = filepath.Join(t.TempDir(), "definitely-missing-token")
	c.initializeN8nPromotion(cfg, c.Logger)
	if c.N8nClient != nil || c.N8nRegistry != nil || c.N8nPromotionSweeper != nil {
		t.Fatal("unresolvable token must degrade the subsystem to nil")
	}
	errs := 0
	h.mu.Lock()
	for _, r := range h.recs {
		if r.Level == slog.LevelError && strings.Contains(r.Message, "promoter token unresolved") {
			errs++
		}
	}
	h.mu.Unlock()
	if errs != 1 {
		t.Errorf("token-unresolved errors = %d, want 1 (recs: %v)", errs, msgList(h))
	}
}

// TestN8nWiringEnabledStopJoinsAndDoubleStopSafe (F6b): a fully enabled
// boot starts the drift + recovery loops; stop must join them before
// closing the registry, be double-stop safe, and leave the fields
// non-nil-but-closed (F6c: Configured flips false via the flag, no
// nil-write racing RPC reads).
func TestN8nWiringEnabledStopJoinsAndDoubleStopSafe(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	c, _ := wiringTestComponents(t)
	cfg := c.Config
	cfg.N8n.Enabled = true
	cfg.N8n.BaseURL = srv.URL()
	tok := filepath.Join(home, "n8n_token")
	if err := os.WriteFile(tok, []byte("tok-material\n"), 0o600); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	cfg.N8n.PromoterToken = tok
	// Tiny intervals so the tickers actually arm and fire while the
	// lifecycle ctx is still live; stop must then join them.
	cfg.N8n.DriftInterval = 5 * time.Millisecond
	cfg.N8n.PreviewInterval = 5 * time.Millisecond

	c.initializeN8nPromotion(cfg, c.Logger)
	if c.N8nClient == nil || c.N8nRegistry == nil || c.N8nPromotionSweeper == nil || c.N8nPlanSource == nil {
		t.Fatal("enabled boot must construct the full subsystem")
	}
	ops := &n8nOps{c: c, logger: c.Logger}
	if !ops.Configured() {
		t.Fatal("Configured() must be true on a live boot")
	}
	// Let the drift + recovery tickers fire at least once, then stop.
	time.Sleep(60 * time.Millisecond)
	c.cancel()
	c.stopN8nPromotion()

	// F6c: handles stay non-nil (no unsynchronised nil-write race) but
	// Configured() reports false, so every RPC verb keeps the
	// not-configured refusal posture after stop.
	if c.N8nRegistry == nil || c.N8nClient == nil {
		t.Error("stop path must NOT nil the handle fields (F6c race)")
	}
	if ops.Configured() {
		t.Error("Configured() must be false after stopN8nPromotion")
	}
	// Post-stop RPC reads must not panic: the registry is closed, so a
	// Status call surfaces an error view, never a crash. If the drift
	// goroutine had raced the Close (F6b), -race flags this run.
	if _, _, err := ops.registryCounts(); err == nil {
		t.Error("registry query after Close should error, not silently succeed")
	}
	// Double stop: sql.DB.Close is idempotent; nothing panics or hangs.
	done := make(chan struct{})
	go func() { c.stopN8nPromotion(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("second stopN8nPromotion hung (loop join deadlock?)")
	}
}

// TestN8nOpsConfiguredNilPaths (F6d): nil Components, partial wiring,
// and the fully-nil handler all answer Configured false without panic.
func TestN8nOpsConfiguredNilPaths(t *testing.T) {
	cases := []struct {
		name string
		c    *Components
	}{
		{"nil components", nil},
		{"dark boot", &Components{}},
		{"partial: client only", &Components{N8nClient: n8n.NewClient(n8n.Config{BaseURL: "http://127.0.0.1:1"})}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &n8nOps{c: tc.c, logger: slog.New(slog.DiscardHandler)}
			if ops.Configured() {
				t.Error("Configured() must be false without the full triad")
			}
			view, err := ops.Status(context.Background())
			if err != nil {
				t.Fatalf("Status on unconfigured ops: %v", err)
			}
			if view.Note != "n8n not configured" {
				t.Errorf("note = %q, want the not-configured envelope", view.Note)
			}
		})
	}
	// (the nil-ops handler envelope posture belongs to the rpc package's
	// own tests; here the seam-level Configured/Status refusal is enough)
}

func msgList(h *memHandler) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, r := range h.recs {
		out = append(out, r.Level.String()+": "+r.Message)
	}
	return out
}

// compile-time proof the recovery seams used by the wiring exist.
var (
	_ = promotion.RecoverApprovedPromotions
	_ = promotion.ScanOrphanLivePromotions
)
