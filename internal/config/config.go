package config

import (
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/pelletier/go-toml/v2"
)

// envVarPattern matches ${VAR_NAME}, ${VAR_NAME:-default}, or $VAR_NAME
// patterns. Mirrors the 3-alternative shape in internal/llm/providers.go:
// a default-capturing braced valid name, then the legacy braced ANYTHING
// branch (placeholders like ${MODEL_PATH} / ${session_id} and other
// non-shell-name strings), then the plain $NAME form.
var envVarPattern = regexp.MustCompile(
	`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}` + // ${VAR} or ${VAR:-default}
		`|\$\{([^}]+)\}` + // legacy ${ANYTHING} (MODEL_PATH, session_id)
		`|\$([A-Za-z_][A-Za-z0-9_]*)`) // plain $VAR

// Load loads configuration from the specified TOML file.
// Environment variables in the form ${VAR_NAME} or $VAR_NAME are expanded.
// Tilde (~) paths are expanded to the user's home directory.
func Load(path string) (*Config, error) {
	path = expandPath(path)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return defaults if config doesn't exist
			cfg := DefaultConfig()
			expandConfigPaths(cfg)
			return cfg, nil
		}
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}

	// Expand environment variables in the raw config content
	content, err := ExpandEnvVars(string(data))
	if err != nil {
		return nil, err
	}

	cfg := DefaultConfig()

	// JSON5-first load: the shipped templates and the meept.json5 home
	// config are JSON5, and [tool_providers] providers maps only express
	// themselves naturally in that format (nested braces with bare keys).
	// A file that does not parse as JSON5 falls back to the legacy TOML
	// path so pre-existing meept.toml installs keep loading unchanged.
	if err := LoadJSON5Bytes([]byte(content), cfg); err == nil {
		return finalizeLoadedConfig(cfg)
	}
	if err := toml.Unmarshal([]byte(content), cfg); err != nil {
		return nil, wrapTOMLUnmarshalError(err, path)
	}

	// Leaf 10: the legacy TOML path needs the same explicit-key probe.
	// go-toml v2 decode into a generic map and walk for key presence,
	// keeping the JSON5 and TOML paths symmetric; only presence matters.
	var probe map[string]any
	if perr := toml.Unmarshal([]byte(content), &probe); perr == nil {
		if plans, ok := probe["plans"].(map[string]any); ok {
			if approval, ok := plans["approval"].(map[string]any); ok {
				if _, ok := approval["require_approval"]; ok {
					cfg.Plans.ArmRequireApprovalSentinel()
				}
			}
		}
	}

	return finalizeLoadedConfig(cfg)
}

// finalizeLoadedConfig applies the shared load-boundary normalizations
// used by every Load path (TOML legacy and JSON5). Split out so Load's
// JSON5-first branch and its TOML fallback stay byte-identical to the
// pre-seam behavior for existing configs.
func finalizeLoadedConfig(cfg *Config) (*Config, error) {
	// Clamp invalid quota_retry values to defaults (leaf 02 contract:
	// negatives clamp, zeros take defaults). Applied at the load boundary
	// so every consumer sees normalized values.
	NormalizeQuotaRetryDefaults(&cfg.LLM.QuotaRetry)

	// Clamp the tiered-iteration planning knobs (tiered-iteration leaf 02:
	// non-positive critique-round cap -> default 2). Load-boundary
	// normalization so every consumer sees normalized values.
	NormalizePlansDefaults(&cfg.Plans)

	// Clamp invalid context_discovery values to defaults (tree 05 leaf 01:
	// zero/negative interval -> 6h). Same load-boundary rationale.
	NormalizeContextDiscoveryDefaults(&cfg.LLM.ContextDiscovery)

	// Clamp invalid metrics.otlp values to defaults (opt-in OTLP export:
	// zero/negative interval -> 30s, empty endpoint -> localhost:4317).
	// Load-boundary normalization so the daemon wiring sees final values.
	NormalizeOTLPMetricsDefaults(&cfg.Metrics.OTLP)

	// Cluster security defaults (leaf 08 / C9: require_node_signatures
	// defaults ON with cluster.enabled; explicit false is honored).
	NormalizeClusterSecurityDefaults(&cfg.Cluster)

	// Clamp invalid metrics.otlp_traces values to defaults (leaf 07:
	// zero/negative interval -> 5s, empty endpoint -> localhost:4318,
	// sample_rate outside (0,1] -> 1.0). Load-boundary normalization so
	// the daemon wiring sees final values.
	NormalizeOTLPTracesDefaults(&cfg.Metrics.OTLPTraces)

	// Clamp invalid failure_policy values to defaults (tree 02 leaf 02:
	// zero/negative durations, non-positive ShortRetries). Load-boundary
	// normalization so every consumer sees normalized values.
	NormalizeFailurePolicyDefaults(&cfg.LLM.FailurePolicy)

	// Clamp invalid [ledger] values to defaults (leaf 04-ops/01:
	// non-positive interval_hours -> 168). Load-boundary normalization
	// so the integrity-job wiring sees final values.
	NormalizeLedgerDefaults(&cfg.Ledger)

	// Clamp invalid [awareness] values to defaults (plan
	// 20261110-situational leaf 01/01: non-positive refresh_minutes ->
	// 30; Enabled NEVER forced). Load-boundary normalization so the
	// awareness wiring sees final values.
	NormalizeAwarenessDefaults(&cfg.Awareness)

	// Clamp llm.tiers to defaults (llm-serving-tiers leaf 01, Contract
	// C1: enabled + unset max_depth -> DefaultTierPolicyMaxDepth; a
	// disabled policy stays inert with MaxDepth 0). Load-boundary
	// normalization so every consumer sees normalized values.
	NormalizeTierPolicyDefaults(&cfg.LLM.Tiers)

	// Clamp llm.cache.semantic to defaults (llm-serving-tiers leaf 02:
	// threshold -> 0.95 per the R0 addendum, max_entries -> 1024,
	// negative ttl_min -> 0). Load-boundary normalization so the daemon
	// wiring sees normalized values.
	NormalizeSemanticCacheDefaults(&cfg.LLM.Cache.Semantic)

	// Clamp memory.tiers to defaults (wiring-gap leaf 03-tierpolicy-
	// daemon T1: an enabled config resolves unset ratios/interval/
	// retention/demotion thresholds; a disabled config stays a zero
	// value). Load-boundary normalization so the daemon adapter sees
	// final values.
	NormalizeMemoryTiersDefaults(&cfg.Memory.Tiers)

	// Restore the default unapproved-caller tool list when [voice]
	// unapproved_caller_allowed_tools loaded empty (plan 20261110-
	// caller-authz O3: an explicit `[]` must never ship zero message
	// rights to unknown callers). Load-boundary normalization so the
	// step-1c enforcement seam sees final values. Non-empty user lists
	// pass through in order.
	NormalizeUnapprovedCallerAllowedTools(&cfg.Voice)

	// Clamp negative acoustic-gate values to their disabled defaults
	// (voice-peragent leaf 01). Load-boundary normalization so every
	// consumer (profile resolver, keys frame, talk loop) sees final
	// values, globally and per employee_leg row.
	NormalizeVoiceAcousticDefaults(&cfg.Voice)

	// Validate the [hygiene] block (plan 20261221-worktree-hygiene,
	// contract C1): an unknown closeout_gate enum or a negative
	// scratch_max_age_days is a named load error, never a silently
	// ignored knob. The default block ("warn", 14) always passes, so
	// configs without the block stay byte-identical. Tilde expansion of
	// the roots happens below in expandConfigPaths (fs_roots posture).
	if err := cfg.Hygiene.Validate(); err != nil {
		return nil, err
	}

	// Clamp omni timeout values + validate the omni enums (plan
	// 20261128-voice-omni-leg, C-O2/C-O7). Load-boundary so every
	// consumer sees final values; an unknown enum errors the load.
	NormalizeVoiceOmniDefaults(&cfg.Voice)
	if err := ValidateVoiceOmni(&cfg.Voice); err != nil {
		return nil, err
	}

	// Clamp + validate the refusal_supervisor block (refusal-supervisor
	// leaf 01/01, C-RS1/A1). Load-boundary so every consumer sees final
	// values; an unknown enum errors the load. Flag-off stays untouched
	// (byte-identical inertness).
	NormalizeRefusalSupervisorDefaults(&cfg.RefusalSupervisor)
	if err := ValidateRefusalSupervisor(&cfg.RefusalSupervisor); err != nil {
		return nil, err
	}

	// Clamp the [n8n] sweep intervals to the C9 defaults (zero/negative
	// -> 5m / 24h). Load-boundary normalization so the promotion wiring
	// sees final values; Enabled is never forced.
	NormalizeN8nDefaults(&cfg.N8n)

	// Normalize the evolver plan sink (empty -> user-scoped default,
	// ~ expansion, relative rejection) at the load boundary so every
	// consumer sees an absolute path (evolver plan-sink leaf 01).
	if err := NormalizeEvolverDefaults(&cfg.Skills.Evolver); err != nil {
		return nil, err
	}

	// Normalize + validate the [sessions] auto-project knobs
	// (project-model proposal §2). Load-boundary so the daemon wiring
	// sees a final enum; an unknown value errors the load (ValidateVoiceOmni
	// posture). The default block ("off", empty root) always passes.
	NormalizeSessionsAutoProject(&cfg.Session)
	if err := ValidateSessionsAutoProject(&cfg.Session); err != nil {
		return nil, err
	}
	NormalizeSessionAgingDefaults(&cfg.Session.Aging)
	if err := ValidateSessionAging(&cfg.Session); err != nil {
		return nil, err
	}

	// Normalize the decision-log knob (agent-groups branch-01 leaf 02:
	// empty or invalid security.groups.decision_log_level -> "deny-warn").
	// Load-boundary normalization so every consumer sees a valid level.
	NormalizeDecisionLogDefaults(&cfg.Security.Groups)

	// Expand tilde paths in the loaded config
	expandConfigPaths(cfg)

	warnDeprecatedConfig(cfg)

	return cfg, nil
}

// wrapTOMLUnmarshalError provides detailed, user-friendly error messages for TOML unmarshaling failures.
func wrapTOMLUnmarshalError(err error, configPath string) error {
	errMsg := err.Error()

	// Extract line information if available
	var lineInfo string
	if strings.Contains(errMsg, "line:") {
		if idx := strings.Index(errMsg, "line:"); idx != -1 {
			remainder := errMsg[idx:]
			parts := strings.Fields(remainder)
			if len(parts) >= 2 {
				lineInfo = parts[1]
			}
		}
	}

	// Build context-aware error messages
	var detailMsg string
	var hintMsg string

	switch {
	case strings.Contains(errMsg, "cannot unmarshal") && strings.Contains(errMsg, "into"):
		detailMsg = extractTypeMismatch(errMsg)
		hintMsg = "Hint: Check that the value type matches what the field expects."

	case strings.Contains(errMsg, "unexpected"):
		detailMsg = "unexpected token or syntax issue"
		hintMsg = "Hint: Check for missing quotes, unclosed strings, or invalid TOML syntax."

	case strings.Contains(errMsg, "duplicate"):
		detailMsg = "duplicate field or key"
		hintMsg = "Hint: Each configuration key should appear only once."

	default:
		detailMsg = errMsg
		hintMsg = "Hint: Review the TOML syntax at the reported location."
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "failed to parse TOML config %s:\n", configPath)
	if lineInfo != "" {
		fmt.Fprintf(&sb, "  Line: %s\n", lineInfo)
	}
	fmt.Fprintf(&sb, "  Detail: %s\n", detailMsg)
	fmt.Fprintf(&sb, "  %s", hintMsg)

	return fmt.Errorf("%s", sb.String())
}

// LoadDefault loads configuration from the default location.
// Prefers JSON5, falls back to TOML for backward compatibility.
// The location is MeeptHome() (MEEPT_HOME override or ~/.meept).
func LoadDefault() (*Config, error) {
	// Try JSON5 first
	json5Path := MeeptPath("meept.json5")
	if _, err := os.Stat(json5Path); err == nil {
		return LoadJSON5Config(json5Path)
	}

	// Fall back to TOML
	tomlPath := MeeptPath("meept.toml")
	return Load(tomlPath)
}

// LoadJSON5Config loads configuration from a JSON5 file.
func LoadJSON5Config(path string) (*Config, error) {
	path = expandPath(path)

	cfg := DefaultConfig()
	if err := LoadJSON5(path, cfg); err != nil {
		if os.IsNotExist(err) {
			expandConfigPaths(cfg)
			return cfg, nil
		}
		// Error already includes path from LoadJSON5
		return nil, err
	}

	// Clamp invalid quota_retry values to defaults (leaf 02 contract:
	// negatives clamp, zeros take defaults). Applied at the load boundary
	// so every consumer sees normalized values.
	NormalizeQuotaRetryDefaults(&cfg.LLM.QuotaRetry)

	// Clamp the tiered-iteration planning knobs (tiered-iteration leaf 02:
	// non-positive critique-round cap -> default 2). Load-boundary
	// normalization so every consumer sees normalized values.
	NormalizePlansDefaults(&cfg.Plans)

	// Clamp invalid context_discovery values to defaults (tree 05 leaf 01:
	// zero/negative interval -> 6h). Same load-boundary rationale.
	NormalizeContextDiscoveryDefaults(&cfg.LLM.ContextDiscovery)

	// Clamp invalid metrics.otlp values to defaults (opt-in OTLP export:
	// zero/negative interval -> 30s, empty endpoint -> localhost:4317).
	// Load-boundary normalization so the daemon wiring sees final values.
	NormalizeOTLPMetricsDefaults(&cfg.Metrics.OTLP)

	// Cluster security defaults (leaf 08 / C9: require_node_signatures
	// defaults ON with cluster.enabled; explicit false is honored).
	NormalizeClusterSecurityDefaults(&cfg.Cluster)

	// Clamp invalid metrics.otlp_traces values to defaults (leaf 07:
	// zero/negative interval -> 5s, empty endpoint -> localhost:4318,
	// sample_rate outside (0,1] -> 1.0). Load-boundary normalization so
	// the daemon wiring sees final values.
	NormalizeOTLPTracesDefaults(&cfg.Metrics.OTLPTraces)

	// Clamp invalid failure_policy values to defaults (tree 02 leaf 02:
	// zero/negative durations, non-positive ShortRetries). Load-boundary
	// normalization so every consumer sees normalized values.
	NormalizeFailurePolicyDefaults(&cfg.LLM.FailurePolicy)

	// Clamp invalid [ledger] values to defaults (leaf 04-ops/01).
	// Same load-boundary rationale as finalizeLoadedConfig above.
	NormalizeLedgerDefaults(&cfg.Ledger)

	// Clamp invalid [awareness] values to defaults (plan
	// 20261110-situational leaf 01/01). Same load-boundary rationale as
	// finalizeLoadedConfig above.
	NormalizeAwarenessDefaults(&cfg.Awareness)

	// Clamp llm.tiers to defaults (llm-serving-tiers leaf 01, Contract
	// C1). Same load-boundary rationale as finalizeLoadedConfig above.
	NormalizeTierPolicyDefaults(&cfg.LLM.Tiers)

	// Clamp llm.cache.semantic to defaults (llm-serving-tiers leaf 02:
	// threshold -> 0.95 per the R0 addendum, max_entries -> 1024,
	// negative ttl_min -> 0). Load-boundary normalization so the daemon
	// wiring sees normalized values.
	NormalizeSemanticCacheDefaults(&cfg.LLM.Cache.Semantic)

	// Clamp memory.tiers to defaults (wiring-gap leaf 03-tierpolicy-
	// daemon T1). Same load-boundary rationale as finalizeLoadedConfig
	// above.
	NormalizeMemoryTiersDefaults(&cfg.Memory.Tiers)

	// Restore the default unapproved-caller tool list when [voice]
	// unapproved_caller_allowed_tools loaded empty (plan 20261110-
	// caller-authz O3). Same load-boundary rationale as
	// finalizeLoadedConfig above.
	NormalizeUnapprovedCallerAllowedTools(&cfg.Voice)

	// Clamp negative acoustic-gate values (voice-peragent leaf 01).
	// Same load-boundary rationale as finalizeLoadedConfig above.
	NormalizeVoiceAcousticDefaults(&cfg.Voice)

	// Validate the [hygiene] block (plan 20261221-worktree-hygiene,
	// contract C1). Same load-boundary rationale as finalizeLoadedConfig
	// above: an unknown closeout_gate enum or negative scratch_max_age_
	// days errors the load; the default block always passes.
	if err := cfg.Hygiene.Validate(); err != nil {
		return nil, err
	}

	// Clamp omni timeout values + validate the omni enums (plan
	// 20261128-voice-omni-leg, C-O2/C-O7). Same load-boundary
	// rationale as finalizeLoadedConfig above.
	NormalizeVoiceOmniDefaults(&cfg.Voice)
	if err := ValidateVoiceOmni(&cfg.Voice); err != nil {
		return nil, err
	}

	// Clamp the [n8n] sweep intervals to the C9 defaults (plan
	// 20261224-n8n-promotion leaf 09). Same load-boundary rationale as
	// finalizeLoadedConfig above.
	NormalizeN8nDefaults(&cfg.N8n)

	// Normalize the evolver plan sink (empty -> user-scoped default,
	// ~ expansion, relative rejection) at the load boundary so every
	// consumer sees an absolute path (evolver plan-sink leaf 01).
	if err := NormalizeEvolverDefaults(&cfg.Skills.Evolver); err != nil {
		return nil, err
	}

	// [session.aging] load-boundary normalization + validation
	// (session-fidelity C-H3): zero knobs take documented defaults, negatives
	// and grace_days >= cold_grace_days error the load.
	NormalizeSessionsAutoProject(&cfg.Session)
	if err := ValidateSessionsAutoProject(&cfg.Session); err != nil {
		return nil, err
	}
	NormalizeSessionAgingDefaults(&cfg.Session.Aging)
	if err := ValidateSessionAging(&cfg.Session); err != nil {
		return nil, err
	}

	expandConfigPaths(cfg)
	warnDeprecatedConfig(cfg)
	return cfg, nil
}

// warnDeprecatedConfig keys emits slog warnings for deprecated config keys
// that the user has explicitly set. Each check compares the current value
// against the known default; non-default values trigger a warning.
//
// This is called from Load and LoadJSON5Config after user config is merged
// onto defaults, so any value differing from the default was set by the user.
func warnDeprecatedConfig(cfg *Config) {
	// orchestrator.max_plan_steps: replaced by max_steps_per_phase * max_phases
	// (Thread C+F). Default is 10 (set in DefaultConfig). Any other value means
	// the user explicitly set it in their config file.
	if cfg.Orchestrator.MaxPlanSteps != 0 && cfg.Orchestrator.MaxPlanSteps != 10 {
		slog.Warn("orchestrator.max_plan_steps is deprecated; use max_steps_per_phase + max_phases. Ignoring value.",
			"value", cfg.Orchestrator.MaxPlanSteps)
	}

	// projects.worktree_per_plan + projects.worktree_isolation_threshold:
	// DEPRECATED (worktree-hygiene plan, contract C7). The keys stay
	// parseable but have no effect; the [hygiene] block is the successor
	// posture for worktree placement. warnDeprecatedConfig runs ONCE per
	// Load/LoadJSON5Config call (not per subconfig), so each set key emits
	// exactly one Warn naming the successor.
	if cfg.Projects.WorktreePerPlan != "" {
		slog.Warn("projects.worktree_per_plan is deprecated and has no effect; the hygiene block is its successor",
			"value", cfg.Projects.WorktreePerPlan)
	}
	if cfg.Projects.WorktreeIsolationThreshold != 0 {
		slog.Warn("projects.worktree_isolation_threshold is deprecated and has no effect; the hygiene block is its successor",
			"value", cfg.Projects.WorktreeIsolationThreshold)
	}
}

// EnvVarCycleError is returned when environment variable expansion detects a cycle.
type EnvVarCycleError struct {
	Input string
}

func (e EnvVarCycleError) Error() string {
	return fmt.Sprintf("environment variable expansion detected a cycle: %s", e.Input)
}

// Is reports whether err is an EnvVarCycleError.
func (EnvVarCycleError) Is(err error) bool {
	_, ok := err.(EnvVarCycleError)
	return ok
}

// EnvVarResolver resolves one config env-var reference the env-script way:
// the process environment first (the resolver's own job), then a fallback
// source (for the llm resolver: the executable `env` script in the meept
// home). Structural interface: *llm.envScriptResolver satisfies it without
// an import (internal/config cannot import internal/llm — cycle via
// tools/mcp), the same adapter direction internal/llm already uses to avoid
// importing config.
type EnvVarResolver interface {
	Resolve(varName string) (value string, found bool)
}

// envVarResolver is the process-wide fallback consulted by ExpandEnvVars
// when the process environment lacks a variable. Nil (the default) keeps
// the pure-os.LookupEnv behavior byte-identical: tests and non-daemon
// callers never consult the script. The daemon installs the resolver once
// at boot, BEFORE the first models.json5 load, mirroring
// llm.SetEnvScriptResolver.
var envVarResolver EnvVarResolver

// SetEnvVarResolver installs the config-wide env-var fallback. Call once
// at daemon boot; nil (or never calling) preserves the env-only behavior.
func SetEnvVarResolver(r EnvVarResolver) {
	envVarResolver = r
}

// ExpandEnvVars expands environment variables in a string.
// Uses a regex rather than os.ExpandEnv because configs use both $VAR and
// ${VAR} syntax (os.ExpandEnv only supports the former).
// Implements recursion depth limiting to detect cyclic env var references.
// Returns EnvVarCycleError when a cycle is detected.
func ExpandEnvVars(s string) (string, error) {
	const maxPasses = 5
	result := s
	for range maxPasses {
		prev := result
		result = envVarPattern.ReplaceAllStringFunc(result, func(match string) string {
			// Re-parse the match to get the submatch groups (the callback
			// only receives the matched string). Group layout:
			//   1 = braced valid name (${VAR} / ${VAR:-default})
			//   2 = the ":-default" capture (non-empty when a default was declared)
			//   3 = the default value itself
			//   4 = legacy braced ANYTHING (${MODEL_PATH}, ${session_id}, ...)
			//   5 = plain $VAR
			m := envVarPattern.FindStringSubmatch(match)
			var varName, defVal string
			hasDefault := false
			switch {
			case m[1] != "":
				varName = m[1]
				hasDefault = m[2] != ""
				defVal = m[3]
			case m[4] != "":
				varName = m[4]
			case m[5] != "":
				varName = m[5]
			}

			val, ok := os.LookupEnv(varName)
			if ok && val != "" {
				return val
			}
			// Not in the process environment (or empty): consult the
			// installed fallback resolver (the daemon's env-script
			// resolver — envscript.go's process-env-first chain means a
			// set env var already won above). Nil = legacy env-only
			// behavior, unchanged. A resolved EMPTY value keeps the
			// default/warn flow below (a script that does not know the
			// variable is indistinguishable from an unset env var).
			if envVarResolver != nil && !ok {
				if scriptVal, found := envVarResolver.Resolve(varName); found && scriptVal != "" {
					return scriptVal
				}
			}
			// Unset or empty with a declared default: use the default.
			// No undefined-var warning — the config author supplied a
			// fallback on purpose. A default containing a nested $REF is
			// expanded on a later pass of the loop.
			if hasDefault {
				return defVal
			}
			if ok {
				// Set but empty, no default: preserve existing behavior
				// (empty substitution, no warning).
				return val
			}
			// Log a warning for undefined env vars so empty substitutions
			// are visible. Return empty string to preserve existing behavior.
			slog.Warn("config references undefined environment variable", "var", varName)
			return ""
		})
		// If no more env vars to expand, we're done
		if result == prev {
			break
		}
		// Post-replacement check: if result still contains ${...} patterns
		// after multiple passes, we may have a cycle
		if !envVarPattern.MatchString(result) {
			break
		}
	}
	if envVarPattern.MatchString(result) {
		return result, EnvVarCycleError{Input: s}
	}
	return result, nil
}

// expandPath expands ~ to the home directory.
func expandPath(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		// Fallback to user.Current
		if u, err := user.Current(); err == nil {
			homeDir = u.HomeDir
		} else {
			return path
		}
	}

	// MEEPT_HOME override (config-home consistency): a leading "~/.meept"
	// prefix — the shipped default for every meept path — is redirected to
	// the override directory. MEEPT_HOME="/x" turns "~/.meept/memory" into
	// "/x/memory". Other ~ paths expand normally.
	if override := os.Getenv(EnvMeeptHome); override != "" {
		override = expandTilde(override)
		if path == "~/"+DefaultHomeRel {
			return override
		}
		if strings.HasPrefix(path, "~/"+DefaultHomeRel+"/") {
			return filepath.Join(override, path[len("~/"+DefaultHomeRel+"/"):])
		}
	}

	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}

// expandConfigPaths expands all path fields in the config.
func expandConfigPaths(cfg *Config) {
	cfg.Daemon.SocketPath = expandPath(cfg.Daemon.SocketPath)
	cfg.Daemon.PIDFile = expandPath(cfg.Daemon.PIDFile)
	cfg.Daemon.DataDir = expandPath(cfg.Daemon.DataDir)
	cfg.Session.Aging.ArchiveDir = expandPath(cfg.Session.Aging.ArchiveDir)
	cfg.Memory.DataDir = expandPath(cfg.Memory.DataDir)
	cfg.Memory.Knowledge.IngestDir = expandPath(cfg.Memory.Knowledge.IngestDir)
	// CodeDirs is a slice; expand each entry like the other path slices below.
	// Without this a "~/git/meept" entry reaches codeindex.IndexGoDirs
	// unexpanded, os.Stat fails, and the whole code-index pass dies with a
	// warn on every consolidation tick.
	for i, p := range cfg.Memory.Knowledge.CodeDirs {
		cfg.Memory.Knowledge.CodeDirs[i] = expandPath(p)
	}
	cfg.Queue.DBPath = expandPath(cfg.Queue.DBPath)
	cfg.Isolation.BaseDir = expandPath(cfg.Isolation.BaseDir)
	cfg.MCP.ConfigFile = expandPath(cfg.MCP.ConfigFile)
	cfg.Plugins.Directory = expandPath(cfg.Plugins.Directory)
	cfg.Workspace.BaseDir = expandPath(cfg.Workspace.BaseDir)
	cfg.SelfImprove.DataDir = expandPath(cfg.SelfImprove.DataDir)
	cfg.SelfImprove.Sandbox.WorktreeDir = expandPath(cfg.SelfImprove.Sandbox.WorktreeDir)
	cfg.SelfImprove.Detection.LogFile = expandPath(cfg.SelfImprove.Detection.LogFile)

	// Expand backup paths
	if cfg.Backup.CheckoutDir != "" {
		cfg.Backup.CheckoutDir = expandPath(cfg.Backup.CheckoutDir)
	}

	// Expand shadow paths
	cfg.Shadow.DataDir = expandPath(cfg.Shadow.DataDir)
	cfg.Shadow.Export.OutputDir = expandPath(cfg.Shadow.Export.OutputDir)
	cfg.Shadow.Adapters.AdapterDir = expandPath(cfg.Shadow.Adapters.AdapterDir)

	// Expand TLS cert/key paths
	cfg.Transport.HTTP.TLSCertFile = expandPath(cfg.Transport.HTTP.TLSCertFile)
	cfg.Transport.HTTP.TLSKeyFile = expandPath(cfg.Transport.HTTP.TLSKeyFile)
	cfg.MultiUser.UsersFile = expandPath(cfg.MultiUser.UsersFile)

	// Expand allowed/blocked paths
	for i, p := range cfg.Security.AllowedPaths {
		cfg.Security.AllowedPaths[i] = expandPath(p)
	}
	for i, p := range cfg.Security.BlockedPaths {
		cfg.Security.BlockedPaths[i] = expandPath(p)
	}
	for i, p := range cfg.SelfImprove.Safety.BlockedPaths {
		cfg.SelfImprove.Safety.BlockedPaths[i] = expandPath(p)
	}

	// Expand additional path fields
	cfg.Projects.BaseDir = expandPath(cfg.Projects.BaseDir)
	cfg.OAuth.TokenDir = expandPath(cfg.OAuth.TokenDir)
	cfg.Bots.DataDir = expandPath(cfg.Bots.DataDir)

	// Expand LoRA learning pipeline paths
	cfg.Learning.DataDir = expandPath(cfg.Learning.DataDir)
	cfg.Learning.AdaptersDir = expandPath(cfg.Learning.AdaptersDir)
	cfg.Media.OutputDir = expandPath(cfg.Media.OutputDir)

	// Expand hygiene paths (plan 20261221-worktree-hygiene, contract C1):
	// worktree root, big-scratch root, and every scratch_roots entry are
	// ~-expanded at load (the fs_roots tilde posture) so every consumer
	// sees an absolute path — an unexpanded "~/.meept/scratch2" entry
	// would defeat the path-jail prefix match.
	cfg.Hygiene.WorktreeRoot = expandPath(cfg.Hygiene.WorktreeRoot)
	cfg.Hygiene.BigScratchRoot = expandPath(cfg.Hygiene.BigScratchRoot)
	for i, p := range cfg.Hygiene.ScratchRoots {
		cfg.Hygiene.ScratchRoots[i] = expandPath(p)
	}
}

// ModelsConfig represents the models.json5 configuration structure.
type ModelsConfig struct {
	Model           string `json:"model"`
	SmallModel      string `json:"small_model"`
	ClassifierModel string `json:"classifier_model"` // Model for intent classification (empty = use model)
	SummarizerModel string `json:"summarizer_model"` // Model for session summarization (empty = use model)
	VisionModel     string `json:"vision_model"`
	ImageModel      string `json:"image_model"`
	VideoModel      string `json:"video_model"`
	ExtractModel    string `json:"extract_model"` // Model for json_extract extraction (empty = json_extract reports not-configured)
	// MemoryModel is the model for ambient epistemic extraction + distill
	// summarization (empty = falls back to the general chat client).
	MemoryModel string `json:"memory_model"`
	// PlannerModel is the dedicated model for the strategic planner; empty
	// = planner uses its agent default (local 8B).
	PlannerModel string `json:"planner_model"`
	// CriticModel is the dedicated model for the fresh-context plan
	// critic round 1 (plan-20261101-fresh-context-critic contract C9);
	// empty = the critic uses the planner chatter (the C2 fallback that
	// is allowed for round 1 only).
	CriticModel string `json:"critic_model"`
	// HostileCriticModel is the dedicated model for the hostile
	// second-pass critic (contract C9); empty = the pass is SKIPPED
	// (C5), never a planner fallback. Same model as the planner is also
	// a skip (C5, evaluated at runtime).
	HostileCriticModel string `json:"hostile_critic_model"`
	// DecisionModel is the dedicated decision model (Jev-style typed
	// decision endpoint: fixed labels, calibrated probabilities, no
	// generated tokens). Empty = decision-model features disabled (gates
	// confirmation-only, compaction summarizer). Never defaults to
	// small_model (decision-model tree leaf 01).
	DecisionModel string `json:"decision_model"`
	// DecisionEscalationThreshold is the confidence above which a
	// decision-model answer is trusted without escalation. 0 = treat every
	// answer as below-threshold (escalate).
	DecisionEscalationThreshold float64 `json:"decision_escalation_threshold"`
	// DecisionGateEnabled is the opt-in irreversibility gate hook on
	// destructive tool calls. Requires decision_model. Default false.
	DecisionGateEnabled bool `json:"decision_gate_enabled"`
	// DecisionGateTools lists the tool names the gate consults. Empty =
	// sensible defaults chosen by the gate implementation.
	DecisionGateTools []string `json:"decision_gate_tools"`
	// RefusalModel is the global default refusal fallback target
	// (provider/model ref or alias name; refusal-fallback tree 02).
	// Empty = no global default; a per-agent spec refusal_model overrides
	// this; both empty = refusal fallback disabled for that agent.
	RefusalModel string `json:"refusal_model"`
	// SupervisorModel is the global default refusal-supervisor judge
	// model (provider/model ref or alias name; refusal-supervisor plan
	// C-RS1, A1/D2). Empty = the classifier_model alias lane — the slot
	// EXISTS independently but defaults to the classifier. A per-agent
	// spec supervisor_model overrides this; precedence:
	// AgentSpec.SupervisorModel > this slot > classifier lane.
	SupervisorModel   string              `json:"supervisor_model"`
	DisabledProviders []string            `json:"disabled_providers"`
	DefaultTimeout    int                 `json:"default_timeout"` // Default timeout in seconds
	Providers         map[string]Provider `json:"providers"`
	// LlamaSwap configures the llama-swap process supervisor for local
	// model serving. Absent block = feature disabled (inert-absent
	// invariant); defaults resolve through the Resolved* methods.
	LlamaSwap LlamaSwapConfig `json:"llama_swap,omitempty"`
}

// LlamaSwapConfig is the llama_swap block of models.json5. All fields
// zero-valued when the block is absent; the Resolved* methods supply
// defaults at use time (explicit values win).
type LlamaSwapConfig struct {
	Enabled          bool   `json:"enabled"`
	Port             int    `json:"port,omitempty"`
	GlobalTTLSeconds int    `json:"global_ttl_seconds,omitempty"`
	ConfigPath       string `json:"config_path,omitempty"`
	BinaryPath       string `json:"binary_path,omitempty"`
}

// ResolvedPort returns the llama-swap proxy port; default 8090.
func (c LlamaSwapConfig) ResolvedPort() int {
	if c.Port != 0 {
		return c.Port
	}
	return 8090
}

// ResolvedGlobalTTLSeconds returns the global idle TTL in seconds before
// a model is unloaded; default 600. An explicit 0 stays 0 = never unload.
func (c LlamaSwapConfig) ResolvedGlobalTTLSeconds() int {
	if c.GlobalTTLSeconds != 0 {
		return c.GlobalTTLSeconds
	}
	return 600
}

// ResolvedConfigPath returns the llama-swap routing config path; default
// $MEEPT_HOME/run/llama-swap.yaml.
func (c LlamaSwapConfig) ResolvedConfigPath() string {
	if c.ConfigPath != "" {
		return c.ConfigPath
	}
	return MeeptPath("run", "llama-swap.yaml")
}

// ResolvedBinaryPath returns the llama-swap binary path; default
// "llama-swap" (resolved from PATH by the caller).
func (c LlamaSwapConfig) ResolvedBinaryPath() string {
	if c.BinaryPath != "" {
		return c.BinaryPath
	}
	return "llama-swap"
}

// RefusalSupervisorConfig is the refusal_supervisor block of meept.json5
// (refusal-supervisor plan C-RS1, amended by A1 — owner rulings D1-D4).
// All fields zero-valued when the block is absent; the zero struct IS
// the disabled posture (flag-off = byte-identical loads and turns), and
// defaults resolve through the Resolved* methods at use time
// (LlamaSwapConfig precedent above).
type RefusalSupervisorConfig struct {
	// Enabled arms the supervisor judge lane. Default false; the feature
	// is opt-in and inert-absent.
	Enabled bool `json:"enabled"`
	// Model is the judge model (provider/model ref or alias name).
	// "" = the classifier_model alias lane (A1/D2: an independent slot
	// exists but defaults to the classifier).
	Model string `json:"model"`
	// TimeoutMs bounds one judge call (fail-open budget; a timeout
	// degrades to not-refusal, never stalls a turn). Default 1500.
	TimeoutMs int `json:"timeout_ms"`
	// RetryBudget caps supervisor-armed retries (one_hop / sanitize)
	// per turn. Default 1; per-agent overridable via
	// AgentSpec.SupervisorRetryBudget (A1/D1).
	RetryBudget int `json:"retry_budget"`
	// Actions lists the enabled supervisor actions, each individually
	// opt-in (C-RS1): "disclose" | "one_hop" | "surface" |
	// "sanitize_retry" (A1/D3, partial_boundary only). Unknown value =
	// config load error. Default ["disclose"].
	Actions []string `json:"actions"`
	// SanitizeModel is the dedicated sanitization model used by the
	// sanitize_retry action (A1/D3). REQUIRED whenever Actions includes
	// "sanitize_retry" — never silently defaulted to the judge or
	// serving model; the load error forces an explicit choice.
	SanitizeModel string `json:"sanitize_model"`
	// SanitizeTarget is where sanitize_retry re-dispatches the
	// sanitized work (A1/D3): "fallback" (default) = the
	// refusal-fallback model chain, "same" = the same serving model.
	SanitizeTarget string `json:"sanitize_target"`
}

// Default supervisor knob values (C-RS1): 1500ms fail-open judge budget,
// one retry per turn, disclose-only actions, fallback sanitize target.
const (
	DefaultSupervisorTimeoutMs   = 1500
	DefaultSupervisorRetryBudget = 1
)

// ResolvedTimeoutMs returns the judge-call fail-open budget; default
// 1500. Zero and negative values resolve to the default (load-time
// normalization posture — a knob typo is a default, never an error).
func (c RefusalSupervisorConfig) ResolvedTimeoutMs() int {
	if c.TimeoutMs > 0 {
		return c.TimeoutMs
	}
	return DefaultSupervisorTimeoutMs
}

// ResolvedRetryBudget returns the per-turn supervisor retry cap;
// default 1. Zero and negative values resolve to the default.
func (c RefusalSupervisorConfig) ResolvedRetryBudget() int {
	if c.RetryBudget > 0 {
		return c.RetryBudget
	}
	return DefaultSupervisorRetryBudget
}

// ResolvedActions returns the enabled action list; default
// ["disclose"]. An explicit empty list resolves empty — the
// enabled-with-no-actions posture is rejected at load, never defaulted
// here (the zero-value block stays disabled, so empty Actions with
// Enabled=false never reaches a consumer).
func (c RefusalSupervisorConfig) ResolvedActions() []string {
	if len(c.Actions) > 0 {
		return c.Actions
	}
	return []string{"disclose"}
}

// ResolvedSanitizeTarget returns the sanitize_retry re-dispatch target;
// default "fallback" (the refusal-fallback model chain). "same" retries
// the same serving model.
func (c RefusalSupervisorConfig) ResolvedSanitizeTarget() string {
	if c.SanitizeTarget != "" {
		return c.SanitizeTarget
	}
	return "fallback"
}

// Provider represents a provider configuration in models.json5.
type Provider struct {
	API     string           `json:"api"`
	Options ProviderOptions  `json:"options"`
	Models  map[string]Model `json:"models"`
}

// ProviderOptions holds provider-specific options.
type ProviderOptions struct {
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"` //nolint:gosec // field name, not a secret
	Timeout int    `json:"timeout"`
	NoAuth  bool   `json:"noAuth"` // FIX #0004 - true for providers that don't require API key (e.g., local LLMs)
	// DefaultModel names the model this provider serves by default in the
	// ProviderManager failover pool. Without it, buildProviderConfigs picks
	// the sorted-first model id (deterministic; map order is random and once
	// registered a stale agnes-2.0-flash instead of the configured default).
	// Mirror of llm.ProviderOptionsConfig.DefaultModel — keep the JSON tags
	// in sync.
	DefaultModel string `json:"defaultModel,omitempty"`
}

// Model represents a model configuration.
type Model struct {
	Name             string         `json:"name"`
	Capabilities     []string       `json:"capabilities"`
	InputCost        float64        `json:"input_cost"`
	OutputCost       float64        `json:"output_cost"`
	ContextLimit     int            `json:"context_limit"`
	MaxOutput        int            `json:"max_output"`
	Temperature      float64        `json:"temperature"`
	TopP             float64        `json:"top_p,omitempty"`
	FrequencyPenalty float64        `json:"frequency_penalty,omitempty"`
	PresencePenalty  float64        `json:"presence_penalty,omitempty"`
	API              string         `json:"api,omitempty"`
	Workflow         string         `json:"workflow,omitempty"`
	GenerationURL    string         `json:"generation_url,omitempty"`
	BodyTemplate     map[string]any `json:"body_template,omitempty"`
	ResponseURLPath  string         `json:"response_url_json_path,omitempty"`
	ResponseB64Path  string         `json:"response_b64_json_path,omitempty"`
	ImageApp         string         `json:"image_app,omitempty"`
	VideoApp         string         `json:"video_app,omitempty"`
	// DecisionType selects the decision-model wire transport for this
	// model ("systemone" = the C1 typed-decision endpoint; see
	// llm.ModelDef.DecisionType). Empty = prompt-parse fallback.
	DecisionType string `json:"decision_type,omitempty"`
	// TransientRetries: per-model same-provider re-dial budget for
	// connection-level failures (proxy worker death: EOF/reset, no HTTP
	// status). Mirrors llm.ModelDef.transient_retries; consumed by
	// buildProviderConfigs into llm.ModelConfig.TransientRetries.
	TransientRetries int `json:"transient_retries,omitempty"`
}

// LoadModelsConfig loads models configuration from a JSON5 file.
func LoadModelsConfig(path string) (*ModelsConfig, error) {
	var cfg ModelsConfig
	if err := LoadJSON5(path, &cfg); err != nil {
		return nil, fmt.Errorf("failed to load models config %s: %w", path, err)
	}

	// Apply default timeout to providers that don't specify one
	if cfg.DefaultTimeout > 0 {
		for providerID, provider := range cfg.Providers {
			if provider.Options.Timeout == 0 {
				provider.Options.Timeout = cfg.DefaultTimeout
				cfg.Providers[providerID] = provider
			}
		}
	}

	return &cfg, nil
}

// LoadModelsConfigDefault loads models config from the default location.
// Priority: user config ($MEEPT_HOME/models.json5, default ~/.meept) >
// project config (config/models.json5)
func LoadModelsConfigDefault() (*ModelsConfig, error) {
	// Try user config first (FIX #0001 - user config takes precedence)
	userPath := MeeptPath("models.json5")
	if _, err := os.Stat(userPath); err == nil {
		return LoadModelsConfig(userPath)
	}

	// Fall back to project-local config
	if _, err := os.Stat("config/models.json5"); err == nil {
		return LoadModelsConfig("config/models.json5")
	}

	return nil, fmt.Errorf("models.json5 not found in %s or config/", MeeptHome())
}

// EnsureDataDir creates the data directory if it doesn't exist.
func EnsureDataDir(cfg *Config) error {
	if err := os.MkdirAll(cfg.Daemon.DataDir, 0o700); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}
	return nil
}

// expandEnvVars expands environment variables in a string.
// Internal helper that ignores errors (used where error propagation is not needed).
func expandEnvVars(s string) string {
	result, _ := ExpandEnvVars(s)
	return result
}

// stripJSON5Comments is an alias for StripJSON5Comments.
func stripJSON5Comments(s string) string {
	return StripJSON5Comments(s)
}

// StripJSON5Comments converts JSON5 to strict JSON, handling comments,
// trailing commas, and unquoted keys. It delegates to hujson.Standardize
// for full JSON5 spec compliance.
func StripJSON5Comments(s string) string {
	stdJSON, err := hujson.Standardize([]byte(s))
	if err != nil {
		// Fallback: return input unchanged on parse error
		return s
	}
	return string(stdJSON)
}
