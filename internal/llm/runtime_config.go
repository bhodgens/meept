package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/pathutil"
)

// RuntimeLifecycleConfig holds configuration for local LLM runtime management.
type RuntimeLifecycleConfig struct {
	Runtime    string            `json:"runtime"`     // "llama-cpp" or "mlx"
	ModelPath  string            `json:"model_path"`  // Legacy single-model path
	ModelPaths map[string]string `json:"model_paths"` // Multi-model map: modelKey -> path
	AutoStart  bool              `json:"auto_start"`  // Auto-start on daemon startup
	// AutoStopOnExit controls whether the platform stops this runtime when it
	// shuts down. It is a pointer so an ABSENT key can be told apart from an
	// explicit `false`: absent (nil) means true via AutoStopOnExitOrDefault,
	// and only an explicit `false` opts out. As a plain bool an absent key
	// decoded to false, so an endpoint that omits the key was neither stopped
	// by the shutdown path nor reaped by the boot-time orphan sweep — it kept
	// its model loaded and its port held after a clean shutdown and after a
	// crash alike.
	AutoStopOnExit *bool `json:"auto_stop_on_exit,omitempty"` // Stop on daemon shutdown; absent means true
	// Supervise controls whether the runtime is spawned under the supervisor
	// process (see supervisor.go), which terminates it when the daemon dies
	// hard. Like AutoStopOnExit it is a pointer so an ABSENT key can be told
	// apart from an explicit `false`: absent (nil) means true via
	// SuperviseOrDefault, and only an explicit `false` opts out.
	Supervise     *bool               `json:"supervise,omitempty"` // Spawn under the supervisor; absent means true
	PIDFile       string              `json:"pid_file"`            // Path to PID file
	SpawnCommand  []string            `json:"spawn_command"`       // Command and args to spawn runtime
	SpawnTimeout  int                 `json:"spawn_timeout_seconds"`
	HealthCheck   HealthCheckConfig   `json:"health_check"`
	RestartPolicy RestartPolicyConfig `json:"restart_policy"`
}

// AutoStopOnExitOrDefault reports whether the platform should stop this
// runtime when it shuts down. An absent key (nil pointer) defaults to true:
// a managed runtime holds a model and a port, so silence must not mean "leave
// it running". Only an explicit `false` opts out.
func (c RuntimeLifecycleConfig) AutoStopOnExitOrDefault() bool {
	return c.AutoStopOnExit == nil || *c.AutoStopOnExit
}

// SuperviseOrDefault reports whether this runtime should be spawned under the
// supervisor process. An absent key (nil pointer) defaults to true: a runtime
// whose daemon dies hard holds a model and a port until the next boot sweep, so
// silence must not mean "leave it unsupervised". Only an explicit `false` opts
// out (e.g. a hand-managed server the user wraps themselves).
func (c RuntimeLifecycleConfig) SuperviseOrDefault() bool {
	return c.Supervise == nil || *c.Supervise
}

// HealthCheckConfig holds health check configuration.
type HealthCheckConfig struct {
	Endpoint           string       `json:"endpoint"`
	IntervalSeconds    int          `json:"interval_seconds"`
	TimeoutSeconds     int          `json:"timeout_seconds"`
	UnhealthyThreshold int          `json:"unhealthy_threshold"`
	Canary             CanaryConfig `json:"canary"`
}

// CanaryConfig holds the inference-canary probe configuration (Contract 1 of
// the llama-hang-watchdog tree). The canary detects a HUNG runtime: /health
// keeps answering 200 while inference itself no longer completes. Enabled is a
// pointer so an ABSENT key can be told apart from an explicit false: nil means
// "true iff the endpoint address is loopback AND a lifecycle block exists"
// (resolved in ValidateAndNormalize); an explicit value always wins in both
// directions.
type CanaryConfig struct {
	Enabled         *bool  `json:"enabled"` // nil => loopback-lifecycle default (true)
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	Threshold       int    `json:"threshold"`
	Prompt          string `json:"prompt"`
}

// RestartPolicyConfig holds restart policy configuration.
type RestartPolicyConfig struct {
	Enabled           bool `json:"enabled"`             // Enable auto-restart on unhealthy
	MaxAttempts       int  `json:"max_attempts"`        // Max restart attempts (default: 3)
	CooldownSeconds   int  `json:"cooldown_seconds"`    // Seconds between restart attempts (default: 30)
	ResetAfterSeconds int  `json:"reset_after_seconds"` // Reset failure count after this many seconds of healthy (default: 300)
}

// RuntimeType represents a supported LLM runtime.
type RuntimeType string

const (
	RuntimeLlamaCpp RuntimeType = "llama-cpp"
	RuntimeMLX      RuntimeType = "mlx"
)

// RuntimeConfig holds validated runtime configuration.
type RuntimeConfig struct {
	Type        RuntimeType
	ModelPath   string            // Backward-compat: first declared path (or legacy path)
	ModelPaths  map[string]string // modelKey -> path, used for spawn-command variable expansion. For legacy single-model configs the key is "default".
	ModelKeys   []string          // authoritative provider model IDs; used for the in-use gate and per-model logger naming. Populated by RegisterConfig from the provider's models map; falls back to ModelPaths keys when the caller does not supply real model IDs.
	EndpointKey string
	// BaseURL is the endpoint base URL the caller resolved for this runtime
	// (RegisterConfig takes it from the provider options). It is the address
	// the duplicate-spawn pre-check probes before spawning. Empty when the
	// caller has no base URL (CLI construction paths): the probe is skipped.
	BaseURL   string
	PIDFile   string
	AutoStart bool
	AutoStop  bool
	// Supervise runs this runtime under the supervisor process (supervisor.go)
	// so a hard-killed daemon cannot leave it orphaned. It is a pointer so an
	// ABSENT value (every literal-constructed config) defaults to supervised
	// via Supervised(): silence must not mean "leave a runtime behind". Only an
	// explicit false opts out.
	Supervise       *bool
	SpawnCommand    []string
	SpawnTimeout    time.Duration
	HealthEndpoint  string
	HealthInterval  time.Duration
	HealthTimeout   time.Duration
	HealthThreshold int
	// Canary* are the resolved inference-canary fields (Contract 1 of the
	// llama-hang-watchdog tree). CanaryEnabled is false unless the operator
	// explicitly enabled it or the lifecycle-visible endpoint address is
	// loopback (see ValidateAndNormalize). CanaryEnabledExplicit records
	// whether the lifecycle block carried an explicit `canary.enabled`
	// value: an explicit value always wins, while the absent (nil) case is
	// re-resolved by RuntimeManager.RegisterConfig from the stamped
	// absolute baseURL (plan delta log, leaf-01 review F1).
	CanaryEnabled         bool
	CanaryEnabledExplicit bool
	CanaryInterval        time.Duration
	CanaryTimeout         time.Duration
	CanaryThreshold       int
	CanaryPrompt          string
	RestartEnabled        bool
	RestartMaxAttempts    int
	RestartCooldown       time.Duration
	RestartResetAfter     time.Duration
	// ToolConstraint is the grammar-constraint wire mode this managed
	// runtime auto-declares ("llamacpp" for llama.cpp, "" for MLX).
	ToolConstraint string
	// SpawnStdin is an optional stream wired to the child's STDIN. It exists
	// for the voice child (internal/voice ChildProc): its start token arrives
	// via stdin ONLY (never argv, never env - the leaf-07 secret contract),
	// and the child reads stdin before it connects its socket, so the stream
	// must exist at spawn time. Nil (every existing config literal) spawns
	// byte-identically to before: stdin stays nil and nothing is read.
	SpawnStdin io.Reader
	// SpawnEnv is the child's COMPLETE environment when non-empty (the voice
	// child gets no daemon env: only VOICE_ONNX_LIB, a path, never a
	// secret). Empty/nil keeps the previous behavior: the child inherits the
	// parent's environment.
	SpawnEnv []string
	// SwapGlobalTTL carries the llama_swap.global_ttl_seconds value the
	// endpoint was registered with (llama-swap-runtime 03-verification/01):
	// the idle-unload driver's per-endpoint TTL. Zero on every non-swap
	// registration (and on a swap registration with no explicit value —
	// the default 600 resolves in the daemon wiring) and 0 stays 0 =
	// never unload, matching config.ResolvedGlobalTTLSeconds' contract.
	SwapGlobalTTL int
}

// ValidateAndNormalize validates the config and expands paths.
// Supports both legacy `model_path` (single) and `model_paths` (multi-model).
// When `model_paths` is empty and `model_path` is set, the latter is mirrored
// under the "default" key for a uniform downstream representation.
func ValidateAndNormalize(cfg RuntimeLifecycleConfig) (*RuntimeConfig, error) {
	// Validate runtime type
	var rt RuntimeType
	switch cfg.Runtime {
	case "llama-cpp":
		rt = RuntimeLlamaCpp
	case "mlx":
		rt = RuntimeMLX
	default:
		return nil, fmt.Errorf("unsupported runtime: %s", cfg.Runtime)
	}

	// Build normalized ModelPaths (modelKey -> expanded path).
	// Backward compat: if model_paths empty and model_path set, synthesize {"default": model_path}.
	modelPaths := make(map[string]string)
	for k, v := range cfg.ModelPaths {
		if v == "" {
			continue
		}
		modelPaths[k] = pathutil.ExpandMeeptPath(v)
	}
	if len(modelPaths) == 0 && cfg.ModelPath != "" {
		modelPaths["default"] = pathutil.ExpandMeeptPath(cfg.ModelPath)
	}
	if len(modelPaths) == 0 {
		return nil, fmt.Errorf("no model_path or model_paths configured")
	}

	// Stat every declared path; error on the first missing one.
	for key, p := range modelPaths {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("model file not found (key=%s): %s: %w", key, p, err)
		}
	}

	// Determine "first" path for backward-compat (sorted for determinism).
	sortedKeys := make([]string, 0, len(modelPaths))
	for k := range modelPaths {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)
	firstPath := modelPaths[sortedKeys[0]]

	// Expand PID file path. ExpandMeeptPath (not ExpandPath) so the shipped
	// "~/.meept/run/..." default is redirected under MEEPT_HOME: the pid file,
	// its durable spawn record (written beside it) and the daemon's run-dir
	// sweep scan must all resolve to ONE directory in a rig.
	pidFile := pathutil.ExpandMeeptPath(cfg.PIDFile)
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o700); err != nil {
		return nil, fmt.Errorf("failed to create PID directory: %w", err)
	}

	// Build spawn command with extended variable expansion.
	spawnCmd := make([]string, len(cfg.SpawnCommand))
	for i, part := range cfg.SpawnCommand {
		spawnCmd[i] = expandSpawnVar(part, modelPaths, sortedKeys, firstPath)
	}

	// Set defaults
	spawnTimeout := 60 * time.Second
	if cfg.SpawnTimeout > 0 {
		spawnTimeout = time.Duration(cfg.SpawnTimeout) * time.Second
	}

	healthInterval := 10 * time.Second
	if cfg.HealthCheck.IntervalSeconds > 0 {
		healthInterval = time.Duration(cfg.HealthCheck.IntervalSeconds) * time.Second
	}

	healthTimeout := 5 * time.Second
	if cfg.HealthCheck.TimeoutSeconds > 0 {
		healthTimeout = time.Duration(cfg.HealthCheck.TimeoutSeconds) * time.Second
	}

	healthThreshold := 3
	if cfg.HealthCheck.UnhealthyThreshold > 0 {
		healthThreshold = cfg.HealthCheck.UnhealthyThreshold
	}

	// Canary resolution (Contract 1, llama-hang-watchdog tree). Zero values
	// resolve to the contract defaults: 60s interval / 15s timeout / 3
	// threshold / "ping" prompt. An explicit `enabled` always wins; an absent
	// (nil) key defaults to true iff the endpoint address visible to this
	// stage is loopback. ValidateAndNormalize sees ONLY the lifecycle block —
	// the provider options' baseURL is stamped later by RegisterConfig — so
	// loopback is resolved from health_check.endpoint when it carries an
	// absolute address (the gate fixture declares it in both places; shipped
	// configs typically use the relative "/health", which resolves non-
	// loopback and therefore defaults the canary OFF unless explicitly
	// enabled). A lifecycle block always exists at this point (this function
	// is only reached with one), so the loopback check alone gates the
	// default. Reuses IsLoopbackBaseURL — the same helper the F-D8
	// classifier boot gate uses.
	canaryInterval := 60 * time.Second
	if cfg.HealthCheck.Canary.IntervalSeconds > 0 {
		canaryInterval = time.Duration(cfg.HealthCheck.Canary.IntervalSeconds) * time.Second
	}
	canaryTimeout := 15 * time.Second
	if cfg.HealthCheck.Canary.TimeoutSeconds > 0 {
		canaryTimeout = time.Duration(cfg.HealthCheck.Canary.TimeoutSeconds) * time.Second
	}
	canaryThreshold := 3
	if cfg.HealthCheck.Canary.Threshold > 0 {
		canaryThreshold = cfg.HealthCheck.Canary.Threshold
	}
	canaryPrompt := "ping"
	if cfg.HealthCheck.Canary.Prompt != "" {
		canaryPrompt = cfg.HealthCheck.Canary.Prompt
	}
	canaryEnabled := IsLoopbackBaseURL(cfg.HealthCheck.Endpoint)
	canaryEnabledExplicit := cfg.HealthCheck.Canary.Enabled != nil
	if canaryEnabledExplicit {
		canaryEnabled = *cfg.HealthCheck.Canary.Enabled
	}

	restartMaxAttempts := 3
	if cfg.RestartPolicy.MaxAttempts > 0 {
		restartMaxAttempts = cfg.RestartPolicy.MaxAttempts
	}
	restartCooldown := 30 * time.Second
	if cfg.RestartPolicy.CooldownSeconds > 0 {
		restartCooldown = time.Duration(cfg.RestartPolicy.CooldownSeconds) * time.Second
	}
	restartResetAfter := 300 * time.Second
	if cfg.RestartPolicy.ResetAfterSeconds > 0 {
		restartResetAfter = time.Duration(cfg.RestartPolicy.ResetAfterSeconds) * time.Second
	}

	// Resolved supervisor decision: an absent `supervise` key means true (see
	// SuperviseOrDefault), and the resolved value is stored as a pointer so a
	// literal-constructed RuntimeConfig keeps the same absent-means-true rule.
	//
	// Precedence with auto_stop_on_exit (audit finding F24): supervision
	// exists to terminate a runtime whose daemon died HARD. A normal daemon
	// exit closes the parent-death pipe too, so a supervised runtime is
	// killed on EVERY daemon exit — which must not defeat an explicit
	// auto_stop_on_exit:false (the operator opted to preserve the runtime;
	// StopAll's skip and the boot sweep's auto_stop gate both assume it
	// survives). An ABSENT supervise key is a default, not a choice, so
	// default-on supervision yields to the explicit preserve opt-out and
	// the runtime is spawned DIRECT. An explicit `supervise: true` with
	// `auto_stop_on_exit: false` keeps supervision: the operator overrode
	// the default knowingly. Full table:
	//
	//	supervise        auto_stop_on_exit   spawn
	//	absent           absent / true       supervised
	//	absent           explicit false      DIRECT (default yields to opt-out)
	//	explicit true    absent / true       supervised
	//	explicit true    explicit false      supervised (operator override)
	//	explicit false   any                 DIRECT (supervise opt-out)
	supervise := cfg.SuperviseOrDefault()
	if cfg.Supervise == nil && !cfg.AutoStopOnExitOrDefault() {
		supervise = false
	}

	return &RuntimeConfig{
		Type:                  rt,
		ModelPath:             firstPath,
		ModelPaths:            modelPaths,
		PIDFile:               pidFile,
		AutoStart:             cfg.AutoStart,
		AutoStop:              cfg.AutoStopOnExitOrDefault(),
		Supervise:             &supervise,
		SpawnCommand:          spawnCmd,
		SpawnTimeout:          spawnTimeout,
		HealthEndpoint:        cfg.HealthCheck.Endpoint,
		HealthInterval:        healthInterval,
		HealthTimeout:         healthTimeout,
		HealthThreshold:       healthThreshold,
		CanaryEnabled:         canaryEnabled,
		CanaryEnabledExplicit: canaryEnabledExplicit,
		CanaryInterval:        canaryInterval,
		CanaryTimeout:         canaryTimeout,
		CanaryThreshold:       canaryThreshold,
		CanaryPrompt:          canaryPrompt,
		RestartEnabled:        cfg.RestartPolicy.Enabled,
		RestartMaxAttempts:    restartMaxAttempts,
		RestartCooldown:       restartCooldown,
		RestartResetAfter:     restartResetAfter,
	}, nil
}

// expandSpawnVar expands variables in a single spawn-command token.
// Supported variables (in addition to environment):
//
//	${MODEL_PATH}         - first declared model path (deterministic order)
//	${MODEL_PATHS}        - space-separated list of all paths (sorted by key)
//	${MODEL_PATHS_JSON}   - JSON array string e.g. ["/a","/b"]
//	${MODEL_PATH:<key>}   - specific model's path
//
// Unknown ${VAR} tokens fall through to os.Getenv.
func expandSpawnVar(token string, modelPaths map[string]string, sortedKeys []string, firstPath string) string {
	return os.Expand(token, func(key string) string {
		switch {
		case key == "MODEL_PATH":
			return firstPath
		case key == "MODEL_PATHS":
			paths := make([]string, 0, len(sortedKeys))
			for _, k := range sortedKeys {
				paths = append(paths, modelPaths[k])
			}
			return strings.Join(paths, " ")
		case key == "MODEL_PATHS_JSON":
			paths := make([]string, 0, len(sortedKeys))
			for _, k := range sortedKeys {
				paths = append(paths, modelPaths[k])
			}
			b, err := json.Marshal(paths)
			if err != nil {
				return ""
			}
			return string(b)
		case strings.HasPrefix(key, "MODEL_PATH:"):
			specific := strings.TrimPrefix(key, "MODEL_PATH:")
			if p, ok := modelPaths[specific]; ok {
				return p
			}
			return ""
		default:
			return os.Getenv(key)
		}
	})
}

// ComputeEndpointKey returns a deterministic key for the (runtime, baseURL)
// triplet in the form `<runtime>:<host>:<port>`. Host defaults to 127.0.0.1
// and port defaults to 8080 when absent in baseURL.
func ComputeEndpointKey(runtime, baseURL string) string {
	host := "127.0.0.1"
	port := "8080"
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		if h := u.Hostname(); h != "" {
			host = h
		}
		if p := u.Port(); p != "" {
			port = p
		}
	}
	return fmt.Sprintf("%s:%s:%s", runtime, host, port)
}

// IsLoopbackBaseURL reports whether the baseURL's host is a loopback address.
// Returns false for empty or unparseable URLs, and for any non-loopback host
// (private ranges, public IPs, link-local, etc.).
func IsLoopbackBaseURL(baseURL string) bool {
	if baseURL == "" {
		return false
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	// Normalize via net.ParseIP so all IPv6 forms (::1, 0:0:0:0:0:0:0:1) match.
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// Supervised reports whether this runtime must be spawned under the supervisor
// process. An absent value (nil, i.e. every literal-constructed config) means
// true: only an explicit false opts out. A nil config manages no runtime and
// reports false.
//
// Precedence note (audit finding F24): ValidateAndNormalize resolves the
// default-on supervision to an explicit false when the lifecycle also sets
// auto_stop_on_exit:false WITHOUT an explicit supervise key — a default must
// not defeat an explicit preserve opt-out. Only the config-file resolution
// applies that rule; a literal-constructed RuntimeConfig (CLI flags, internal
// callers) that sets AutoStop=false by hand keeps whatever Supervise says.
func (c *RuntimeConfig) Supervised() bool {
	if c == nil {
		return false
	}
	return c.Supervise == nil || *c.Supervise
}

// AutoStopOnExitOrDefault reports whether the platform should stop this
// runtime when it shuts down, applied to a RESOLVED config (the twin of
// RuntimeLifecycleConfig.AutoStopOnExitOrDefault). RuntimeConfig.AutoStop is
// set at ValidateAndNormalize/registration time from the lifecycle block; a
// literal-constructed config that leaves AutoStop false gets the absent-key
// default (true) unless supervision resolution already ruled otherwise.
// Nil-safe.
func (c *RuntimeConfig) AutoStopOnExitOrDefault() bool {
	if c == nil {
		return false
	}
	return c.AutoStop || c.Supervise == nil
}

// SupportedRuntimes returns the list of supported runtime types.
func SupportedRuntimes() []string {
	return []string{string(RuntimeLlamaCpp), string(RuntimeMLX)}
}

// IsSupportedRuntime checks if the given runtime string is supported.
func IsSupportedRuntime(rt string) bool {
	return rt == "llama-cpp" || rt == "mlx"
}

// HasLifecycle returns true if the provider config has lifecycle management enabled.
func (p ProviderConfig) HasLifecycle() bool {
	return p.Lifecycle != nil && p.Lifecycle.AutoStart
}

// ExpandModelPath expands tilde in the model path and returns the cleaned path.
// Returns an empty string if no lifecycle config exists.
func (p ProviderConfig) ExpandModelPath() string {
	if p.Lifecycle == nil {
		return ""
	}
	return pathutil.ExpandMeeptPath(p.Lifecycle.ModelPath)
}

// ValidateModelExists checks if the model file exists for this provider's lifecycle config.
func (p ProviderConfig) ValidateModelExists() error {
	if p.Lifecycle == nil {
		return nil
	}
	modelPath := pathutil.ExpandMeeptPath(p.Lifecycle.ModelPath)
	if _, err := os.Stat(modelPath); err != nil {
		return fmt.Errorf("model file not found: %s: %w", modelPath, err)
	}
	return nil
}

// ExpandSpawnCommand expands $MODEL_PATH and environment variables in spawn command.
func (p ProviderConfig) ExpandSpawnCommand() ([]string, error) {
	if p.Lifecycle == nil {
		return nil, nil
	}

	modelPath := pathutil.ExpandMeeptPath(p.Lifecycle.ModelPath)
	cmds := make([]string, len(p.Lifecycle.SpawnCommand))
	for i, part := range p.Lifecycle.SpawnCommand {
		cmds[i] = os.Expand(part, func(key string) string {
			if key == "MODEL_PATH" {
				return modelPath
			}
			return os.Getenv(key)
		})
	}
	return cmds, nil
}

// PIDDir returns the directory of the PID file, expanding tildes.
func (p ProviderConfig) PIDDir() string {
	if p.Lifecycle == nil || p.Lifecycle.PIDFile == "" {
		return ""
	}
	return filepath.Dir(pathutil.ExpandMeeptPath(p.Lifecycle.PIDFile))
}

// DefaultSpawnTimeout returns the spawn timeout, defaulting to 60s.
func (p ProviderConfig) DefaultSpawnTimeout() time.Duration {
	if p.Lifecycle == nil || p.Lifecycle.SpawnTimeout <= 0 {
		return 60 * time.Second
	}
	return time.Duration(p.Lifecycle.SpawnTimeout) * time.Second
}

// HealthCheckInterval returns the health check interval, defaulting to 10s.
func (p ProviderConfig) HealthCheckInterval() time.Duration {
	if p.Lifecycle == nil || p.Lifecycle.HealthCheck.IntervalSeconds <= 0 {
		return 10 * time.Second
	}
	return time.Duration(p.Lifecycle.HealthCheck.IntervalSeconds) * time.Second
}

// HealthCheckTimeout returns the health check timeout, defaulting to 5s.
func (p ProviderConfig) HealthCheckTimeout() time.Duration {
	if p.Lifecycle == nil || p.Lifecycle.HealthCheck.TimeoutSeconds <= 0 {
		return 5 * time.Second
	}
	return time.Duration(p.Lifecycle.HealthCheck.TimeoutSeconds) * time.Second
}

// HealthCheckEndpoint returns the health check endpoint URL.
func (p ProviderConfig) HealthCheckEndpoint() string {
	if p.Lifecycle == nil {
		return ""
	}
	return p.Lifecycle.HealthCheck.Endpoint
}

// UnhealthyThreshold returns the unhealthy threshold, defaulting to 3.
func (p ProviderConfig) UnhealthyThreshold() int {
	if p.Lifecycle == nil || p.Lifecycle.HealthCheck.UnhealthyThreshold <= 0 {
		return 3
	}
	return p.Lifecycle.HealthCheck.UnhealthyThreshold
}

// EnsurePIDDir creates the PID directory with restricted permissions.
func (p ProviderConfig) EnsurePIDDir() error {
	dir := p.PIDDir()
	if dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o700)
}

// ValidatePIDPath checks that the PID file path starts with a slash.
func (p ProviderConfig) ValidatePIDPath() error {
	if p.Lifecycle == nil || p.Lifecycle.PIDFile == "" {
		return nil
	}
	if filepath.IsAbs(p.Lifecycle.PIDFile) {
		return nil
	}
	return fmt.Errorf("PID file path must be absolute: %s", p.Lifecycle.PIDFile)
}

// IsAutoStart returns whether the runtime should auto-start.
func (p ProviderConfig) IsAutoStart() bool {
	if p.Lifecycle == nil {
		return false
	}
	return p.Lifecycle.AutoStart
}

// IsAutoStopOnExit returns whether the runtime should auto-stop on daemon
// shutdown. An absent auto_stop_on_exit key defaults to true (see
// RuntimeLifecycleConfig.AutoStopOnExitOrDefault); only an explicit false
// opts out. A provider with no lifecycle block manages no runtime, so it
// reports false.
func (p ProviderConfig) IsAutoStopOnExit() bool {
	if p.Lifecycle == nil {
		return false
	}
	return p.Lifecycle.AutoStopOnExitOrDefault()
}

// IsSupervised returns whether the runtime should be spawned under the
// supervisor process. An absent `supervise` key defaults to true (see
// RuntimeLifecycleConfig.SuperviseOrDefault); only an explicit false opts out.
// A provider with no lifecycle block manages no runtime, so it reports false.
func (p ProviderConfig) IsSupervised() bool {
	if p.Lifecycle == nil {
		return false
	}
	return p.Lifecycle.SuperviseOrDefault()
}

// String returns a human-readable representation of the runtime type.
func (rt RuntimeType) String() string {
	return string(rt)
}

// ParseRuntimeType parses a runtime type string.
func ParseRuntimeType(s string) (RuntimeType, error) {
	switch s {
	case "llama-cpp":
		return RuntimeLlamaCpp, nil
	case "mlx":
		return RuntimeMLX, nil
	default:
		return "", fmt.Errorf("unsupported runtime: %s", s)
	}
}

// IsValid checks if the runtime type string is valid.
func (rt RuntimeType) IsValid() bool {
	return rt == RuntimeLlamaCpp || rt == RuntimeMLX
}

// FormatPIDFilePath validates and returns an absolute PID file path.
func FormatPIDFilePath(pidFile string) (string, error) {
	expanded := pathutil.ExpandMeeptPath(pidFile)
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("PID file path must be absolute: %s", pidFile)
	}
	// Prevent path traversal
	if filepath.Base(expanded) != filepath.Base(pidFile) {
		return "", fmt.Errorf("disallowed characters in PID file path: %s", pidFile)
	}
	return expanded, nil
}

// ContainsSupportedRuntime checks if any runtime in the list is supported.
func ContainsSupportedRuntime(runtimes []string) bool {
	for _, rt := range runtimes {
		if rt == "llama-cpp" || rt == "mlx" {
			return true
		}
	}
	return false
}

// ToolConstraintForRuntime returns the grammar-constraint mode a managed
// runtime endpoint auto-declares. llama.cpp's server accepts the native
// `grammar` field; MLX-server exposes an OpenAI-compatible API without any
// grammar field, so it declares none (empty).
func ToolConstraintForRuntime(rt RuntimeType) string {
	if rt == RuntimeLlamaCpp {
		return ToolConstraintLlamaCPP
	}
	return ""
}
