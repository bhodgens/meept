package daemon

import (
	"log/slog"
	"path/filepath"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/validator"
)

// wireOutputFilterChain builds the milter-style output-filter chain from
// the effective filter config (output-filters tree, leaf 04 Task 3) and
// hands it to the tactical scheduler via SetFilterChain — ONLY when the
// stage is enabled and at least one filter is configured. A disabled
// config means SetFilterChain is never called, so the completion path is
// byte-identical to the pre-filter behavior (frozen zero-behavior
// default). The config snapshot is also wired as the filter-retry limiter
// so max_filter_retries comes from config.
func wireOutputFilterChain(c *Components, cfg *config.Config, scheduler *agent.TacticalScheduler, logger *slog.Logger) {
	if cfg == nil || scheduler == nil {
		return
	}
	ofs := cfg.Daemon.OutputFilters
	if !ofs.Enabled {
		return
	}
	// An empty filters list means "the sensible defaults for this host":
	// the always-safe content filters plus every script linter whose
	// toolchain is resolvable here. A host without node never sees
	// lint_js rejections caused by the missing binary rather than the
	// content.
	names := ofs.Filters
	if len(names) == 0 {
		names = validator.DefaultFilters()
	}
	if len(names) == 0 {
		return
	}

	// Load user-supplied language word tables ($MEEPT_HOME/validator/lang)
	// BEFORE the chain is built so detection sees them on the first step.
	// Per-file problems Warn but never disable the stage.
	langDir := filepath.Join(config.MeeptHome(), "validator", "lang")
	if err := validator.LoadLanguageWordTables(langDir); err != nil {
		logger.Warn("some user language word tables failed to load; they are skipped",
			"dir", langDir,
			"error", err,
		)
	}

	// Resolve each configured name against the builtin registry; an
	// unknown name is a config error logged at Warn with the valid set,
	// and skips the whole stage (never a partial chain).
	filters := make([]validator.OutputFilter, 0, len(names))
	for _, name := range names {
		f, err := validator.NewBuiltinFilter(name, validator.BuiltinConfig{
			ExpectedLang: ofs.ExpectedLanguage,
		})
		if err != nil {
			logger.Warn("invalid output_filters entry; filter stage disabled",
				"filter", name,
				"error", err,
			)
			return
		}
		filters = append(filters, f)
	}

	scheduler.SetFilterChain(validator.NewFilterChain(filters, ofs.MaxPasses))
	scheduler.SetFilterRetryLimiter(configFilterRetryLimiter{maxRetries: ofs.MaxFilterRetries})
	logger.Info("output filter chain wired",
		"filters", names,
		"max_passes", ofs.MaxPasses,
		"max_filter_retries", ofs.MaxFilterRetries,
	)
}

// configFilterRetryLimiter adapts the configured cap to the
// TacticalScheduler's filterRetryLimiter seam: a single method on the
// config value. 0/negative resolves to the contract default 2 via
// MaxFilterRetriesOrDefault.
type configFilterRetryLimiter struct {
	maxRetries int
}

func (l configFilterRetryLimiter) MaxFilterRetries() int {
	return agent.FilterConfig{MaxFilterRetries: l.maxRetries}.MaxFilterRetriesOrDefault()
}
