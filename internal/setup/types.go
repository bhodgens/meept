// Package setup implements the setup engine (design C1) and the setup state
// file (design C6). It is the only code that writes setup-affecting state.
package setup

import "time"

// StateVersion is the schema version written to setup.json5.
const StateVersion = 1

// Role is the meept instance role.
type Role string

const (
	RoleLocal  Role = "local"
	RoleServer Role = "server"
	RoleClient Role = "client"
)

// Exposure is the network exposure of the daemon.
type Exposure string

const (
	ExposureLoopback Exposure = "loopback"
	ExposureLAN      Exposure = "lan"
)

// ModelSource is the source kind for the configured default model.
type ModelSource string

const (
	ModelSourceLocalLlama ModelSource = "local-llama"
	ModelSourceLocalMLX   ModelSource = "local-mlx"
	ModelSourceManual     ModelSource = "manual"
	ModelSourceCloud      ModelSource = "cloud"
)

// StepKind identifies what a plan step does.
type StepKind string

const (
	StepKindConfig     StepKind = "config"
	StepKindCredential StepKind = "credential"
	StepKindRuntime    StepKind = "runtime"
	StepKindModel      StepKind = "model"
	StepKindService    StepKind = "service"
	StepKindVerify     StepKind = "verify"
	StepKindCloud      StepKind = "cloud"
)

// Action is the planned effect of a step or change.
type Action string

const (
	ActionCreate Action = "create"
	ActionUpdate Action = "update"
	ActionNoop   Action = "noop"
)

// Options is the caller-supplied setup configuration.
type Options struct {
	Role           Role           `json:"role"`
	ModelSource    ModelSource    `json:"model_source"`
	ModelID        string         `json:"model_id"`
	BaseURL        string         `json:"base_url,omitempty"`
	ProviderID     string         `json:"provider_id,omitempty"`
	API            string         `json:"api,omitempty"`
	Exposure       Exposure       `json:"exposure"`
	Service        ServiceOptions `json:"service"`
	InstallRuntime bool           `json:"install_runtime"`
	PullModels     bool           `json:"pull_models"`
	Cloud          CloudOptions   `json:"cloud"`
}

// ServiceOptions configures service installation.
type ServiceOptions struct {
	Install bool   `json:"install"`
	Scope   string `json:"scope,omitempty"`
}

// CloudOptions configures the hosted cloud connection.
type CloudOptions struct {
	Join bool   `json:"join"`
	URL  string `json:"url,omitempty"`
}

// State is persisted at $MEEPT_HOME/setup.json5. It contains no secrets.
// Complete is derived, never persisted. Local Detect sets it from the applied
// marker ONLY (updated_at non-zero) — Detect runs no Verify checks;
// SetupService.Status computes the checks-clean half of completeness. The API
// runner copies the server's Complete answer into this field so
// `--transport http status` carries the server's completeness without
// fabricating an UpdatedAt timestamp.
type State struct {
	Version    int          `json:"version"`
	InstanceID string       `json:"instance_id"`
	Role       Role         `json:"role"`
	Exposure   Exposure     `json:"exposure"`
	Cloud      CloudOptions `json:"cloud"`
	Completed  []string     `json:"completed"`
	UpdatedAt  time.Time    `json:"updated_at"`
	Complete   bool         `json:"-"`
}

// Change describes one planned diff entry. Secret changes carry Secret=true
// and a redacted New value ("***"); secret values never enter a plan.
type Change struct {
	Path   string `json:"path"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Secret bool   `json:"secret"`
}

// Step is one unit of work in a plan.
type Step struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Kind      StepKind `json:"kind"`
	Action    Action   `json:"action"`
	Changes   []Change `json:"changes,omitempty"`
	Confirm   bool     `json:"confirm"`
	LocalOnly bool     `json:"local_only"`
	Warnings  []string `json:"warnings,omitempty"`
}

// Plan is the output of BuildPlan: a single-use, 5 minute TTL diff.
type Plan struct {
	ID        string    `json:"id"`
	Options   Options   `json:"options"`
	Steps     []Step    `json:"steps"`
	Warnings  []string  `json:"warnings,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// StepResult reports the outcome of one applied step.
type StepResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// ApplyResult reports the outcome of an Apply call.
type ApplyResult struct {
	RunID   string        `json:"run_id"`
	OK      bool          `json:"ok"`
	Results []StepResult  `json:"results"`
	Verify  *VerifyResult `json:"verify,omitempty"`
}

// Check is one verification check.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Warn   bool   `json:"warn"`
	Detail string `json:"detail"`
}

// Probe is the result of a live model probe.
type Probe struct {
	OK        bool   `json:"ok"`
	Model     string `json:"model"`
	LatencyMS int64  `json:"latency_ms"`
	Detail    string `json:"detail"`
}

// VerifyResult reports engine verification.
type VerifyResult struct {
	Checks     []Check `json:"checks"`
	ModelProbe *Probe  `json:"model_probe,omitempty"`
}
