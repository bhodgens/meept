package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/callerid"
	"github.com/bhodgens/meept/internal/code/ast"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// ErrGateBlocked is the sentinel wrapped into the error an execution takes
// when the centralized registry gate (G1-G4) blocks the tool call. Callers
// classify it with errors.Is to distinguish policy blocks from tool
// failures (blocks are deterministic and never retried).
var ErrGateBlocked = errors.New("tool execution blocked by gate")

// ToolConcurrencyProfile categorizes tools by their resource profile to drive
// adaptive parallelism (Phase 3 of parallel-tool-execution plan).
type ToolConcurrencyProfile uint8

const (
	// ProfileIOBound: network, file I/O. High parallelism safe.
	ProfileIOBound ToolConcurrencyProfile = iota
	// ProfileCPUBound: AST parsing, code analysis. Limited parallelism.
	ProfileCPUBound
	// ProfileStateful: shell sessions, DB connections. Sequential per resource.
	ProfileStateful
	// ProfileExclusive: git commit, global mutations. One at a time.
	ProfileExclusive
)

// String returns the human-readable name of the profile.
func (p ToolConcurrencyProfile) String() string {
	switch p {
	case ProfileIOBound:
		return "io_bound"
	case ProfileCPUBound:
		return "cpu_bound"
	case ProfileStateful:
		return "stateful"
	case ProfileExclusive:
		return "exclusive"
	default:
		return "unknown"
	}
}

// toolProfiles maps tool names to their concurrency profiles.
// Tools not listed here default to ProfileIOBound.
var toolProfiles = map[string]ToolConcurrencyProfile{
	"web_search":    ProfileIOBound,
	"web_fetch":     ProfileIOBound,
	"file_read":     ProfileIOBound,
	"file_write":    ProfileIOBound,
	"file_edit":     ProfileIOBound,
	"memory_search": ProfileIOBound,
	"ast_parse":     ProfileCPUBound,
	"ast_query":     ProfileCPUBound,
	"shell":         ProfileStateful,
	"bash":          ProfileStateful,
	"git_diff":      ProfileExclusive,
	"git_commit":    ProfileExclusive,
}

// maxAdaptiveLimit is the ceiling for any profile's limit after runtime
// adjustment via AdjustLimits.
const maxAdaptiveLimit = 20

// ExecutionMetrics captures runtime statistics for adaptive parallelism tuning.
type ExecutionMetrics struct {
	AvgLatency       time.Duration `json:"avg_latency"`
	ErrorRate        float64       `json:"error_rate"`
	ActiveGoroutines int           `json:"active_goroutines"`
	Throughput       float64       `json:"throughput"`
}

// AdaptiveParallelismLimiter limits concurrency per ToolConcurrencyProfile.
// Each profile has its own semaphore channel; tools within the same profile
// share that profile's slot pool.
type AdaptiveParallelismLimiter struct {
	mu     sync.Mutex
	slots  map[ToolConcurrencyProfile]chan struct{}
	limits map[ToolConcurrencyProfile]int
	logger *slog.Logger
}

// NewAdaptiveParallelismLimiter creates a limiter where baseParallelism is the
// IO-bound slot limit. CPU-bound gets max(1, baseParallelism/2); stateful and
// exclusive each get 1.
func NewAdaptiveParallelismLimiter(baseParallelism int) *AdaptiveParallelismLimiter {
	if baseParallelism < 1 {
		baseParallelism = 1
	}
	cpuBoundLimit := max(baseParallelism/2, 1)

	limits := map[ToolConcurrencyProfile]int{
		ProfileIOBound:   baseParallelism,
		ProfileCPUBound:  cpuBoundLimit,
		ProfileStateful:  1,
		ProfileExclusive: 1,
	}
	slots := make(map[ToolConcurrencyProfile]chan struct{}, len(limits))
	for profile, lim := range limits {
		slots[profile] = make(chan struct{}, lim)
	}

	return &AdaptiveParallelismLimiter{
		slots:  slots,
		limits: limits,
	}
}

// Acquire blocks until a slot for the given profile is available or ctx is
// cancelled.
func (l *AdaptiveParallelismLimiter) Acquire(ctx context.Context, profile ToolConcurrencyProfile) error {
	ch := l.slotChannel(profile)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case ch <- struct{}{}:
		return nil
	}
}

// Release frees a slot for the given profile. It is non-blocking; calling
// Release without a matching Acquire is a programming error.
func (l *AdaptiveParallelismLimiter) Release(profile ToolConcurrencyProfile) {
	ch := l.slotChannel(profile)
	select {
	case <-ch:
	default:
		// Slot already free; this should not happen in correct usage.
	}
}

// ProfileForTool returns the concurrency profile for the given tool name.
// Unknown tools default to ProfileIOBound.
func (l *AdaptiveParallelismLimiter) ProfileForTool(toolName string) ToolConcurrencyProfile {
	if profile, ok := toolProfiles[toolName]; ok {
		return profile
	}
	return ProfileIOBound
}

// Limit returns the concurrency limit for the given profile.
func (l *AdaptiveParallelismLimiter) Limit(profile ToolConcurrencyProfile) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lim, ok := l.limits[profile]; ok {
		return lim
	}
	return 0
}

// slotChannel returns the semaphore channel for the profile, initializing it
// lazily if missing (defensive).
func (l *AdaptiveParallelismLimiter) slotChannel(profile ToolConcurrencyProfile) chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	ch, ok := l.slots[profile]
	if !ok {
		// Unknown profile: create a single-slot channel as a safe default.
		ch = make(chan struct{}, 1)
		l.slots[profile] = ch
		l.limits[profile] = 1
	}
	return ch
}

// SetLogger sets the logger used for recording limit adjustments.
// Nil is ignored per the CLAUDE.md setter-nil-guard convention.
func (l *AdaptiveParallelismLimiter) SetLogger(logger *slog.Logger) {
	if logger != nil {
		l.logger = logger
	}
}

// AdjustLimits tunes the IO-bound and CPU-bound concurrency limits based on
// runtime execution metrics. The adjustment replaces the semaphore channel
// pointer under the write lock so that the change only affects NEW Acquire
// calls; goroutines already holding slots on the old channel are unaffected.
// Old channels are garbage-collected once all holders drain.
//
// Rules:
//   - High error rate (> 0.5): reduce ioBoundLimit and cpuBoundLimit by 1 (floor 1).
//   - Healthy system (error rate < 0.05 AND avg latency < 500ms): increase
//     ioBoundLimit by 1 (cap at maxAdaptiveLimit).
//   - ProfileStateful and ProfileExclusive are never adjusted (always limit 1).
func (l *AdaptiveParallelismLimiter) AdjustLimits(metrics ExecutionMetrics) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if metrics.ErrorRate > 0.5 {
		l.shrinkLimit(ProfileIOBound)
		l.shrinkLimit(ProfileCPUBound)
		if l.logger != nil {
			l.logger.Debug("adjustlimits: reduced concurrency due to high error rate",
				"error_rate", metrics.ErrorRate,
				"io_bound_limit", l.limits[ProfileIOBound],
				"cpu_bound_limit", l.limits[ProfileCPUBound])
		}
		return
	}

	if metrics.ErrorRate < 0.05 && metrics.AvgLatency < 500*time.Millisecond {
		l.growLimit(ProfileIOBound)
		if l.logger != nil {
			l.logger.Debug("adjustlimits: increased io-bound concurrency due to healthy metrics",
				"error_rate", metrics.ErrorRate,
				"avg_latency_ms", metrics.AvgLatency.Milliseconds(),
				"io_bound_limit", l.limits[ProfileIOBound])
		}
	}
}

// shrinkLimit decrements the profile's limit by 1 (floor 1) and rebuilds the
// semaphore channel. Caller must hold l.mu.
func (l *AdaptiveParallelismLimiter) shrinkLimit(profile ToolConcurrencyProfile) {
	current := l.limits[profile]
	if current <= 1 {
		return // already at floor
	}
	newLimit := current - 1
	l.limits[profile] = newLimit
	l.slots[profile] = make(chan struct{}, newLimit)
}

// growLimit increments the profile's limit by 1 (cap maxAdaptiveLimit) and
// rebuilds the semaphore channel. Caller must hold l.mu.
func (l *AdaptiveParallelismLimiter) growLimit(profile ToolConcurrencyProfile) {
	current := l.limits[profile]
	if current >= maxAdaptiveLimit {
		return // already at ceiling
	}
	newLimit := current + 1
	l.limits[profile] = newLimit
	l.slots[profile] = make(chan struct{}, newLimit)
}

// autoPassTools is the #304 confirm-gate auto-pass set, keyed by TOOL
// NAME (never action): several distinct tools share the send_message
// action, and an operator may re-map a tool onto send_message later, so
// the policy — "the tell-the-user surface completes without a
// confirmation prompt; outbound agent/team messaging parks" — must
// travel with the tool identity, not the action row. Edit this ONE map
// to move a tool between auto-pass and confirm; pkg/security's
// defaultSendConfirmAutoPass mirrors the defaults (the two lists must
// stay aligned — pkg/security decides NeedsConfirm, this map decides
// the park-vs-hard-deny at execution time).
//
// Why reply_to_user is here: parking the reply surface would hang the
// conversation (the operator's answer would arrive at a turn that
// already ended). ask and exit_plan_mode stay hard-deny-safe by the
// same #304-era reasoning as before: they END with operator input by
// construction. Everything else mapped to send_message
// (send_agent_message, team_message, request_handoff) is outbound
// traffic and parks when the gate demands confirmation.
var autoPassTools = map[string]bool{
	"reply_to_user": true,
}

// unattendedReadOnlyDeniedTools is the C6 read-only deny set (leaf
// 03-unattended-perms/02, orchestrator-pinned NAME set — never an
// IsReadOnly() predicate: the shell tool's IsReadOnly is input-dependent
// and a read-only unattended turn must hard-deny the TOOL, and never a
// category sweep: the read-side schedule_* tools stay callable). A
// read-only automation also cannot spawn more automation
// (schedule_create/cron_create) or escape the posture through an
// unattended shell child (job_start).
//
// bughunt 2026-12-27 B-H1: the SCHEDULING-MUTATION family joins the set.
// schedule_run_now fires any job now (a shell job included), and
// schedule_update rewrites another job's row — its permission ("full"
// un-latches the posture on this very job) and its command (a shell job's
// argv, i.e. arbitrary command execution from a read-only turn). Omitting
// them made "read-only" and "cannot spawn more automation" both escapable.
// The read-side schedule_* tools (schedule_list / schedule_get /
// schedule_history) stay OUT of this set by explicit pin.
var unattendedReadOnlyDeniedTools = map[string]bool{
	"shell": true, "file_write": true, "file_edit": true,
	"file_delete": true, "remember": true, "schedule_create": true,
	"cron_create": true, "job_start": true, "job_stop": true,
	// B-H1: mutating schedule_* tools (internal/tools/builtin
	// tool_schedule_update.go:31, tool_schedule_delete.go:24/95/166/237).
	"schedule_update": true, "schedule_delete": true,
	"schedule_pause": true, "schedule_resume": true,
	"schedule_run_now": true,
	// B-H2 (same class, read-only lane): the document/spreadsheet
	// writers are file_write-action mutations under a different tool
	// NAME; leaving them out made "read-only" a file-WRITE posture.
	"spreadsheet_write": true, "office_docx": true,
	"office_pptx": true, "office_workbook": true,
	// C-06 (bughunt 2026-12-27): a read-only job cannot hand its work to
	// a child at all — the in-process child would only re-hit this same
	// deny, and the acp child (an external process running its own
	// tools) escapes every posture this gate enforces.
	"delegate_task": true,
}

// unattendedDelegateInProcessModes is the DelegateRequest.Mode vocabulary
// (internal/agent/delegate.go:560-570 — "spawn"|"fork"|"acp", empty defaults
// to spawn) that keeps the child INSIDE this process, where the tool-context
// posture it inherits still binds its tools. "acp" is the escape: delegate.go
// runChild routes Mode=="acp" to runACPChild, an external harness that
// executes its own tools.
var unattendedDelegateInProcessModes = map[string]bool{
	"": true, "spawn": true, "fork": true,
}

// unattendedDelegateChildMode resolves the mode a delegate_task call will
// run its child under. The tool's own schema exposes no mode argument: it
// maps delegate_context ("full"|"task") onto fork|spawn (platform.go
// executeAsync). The DelegateRequest mode keys are still read first so a
// future/other surface cannot smuggle "acp" past this gate, and an
// unrecognized delegate_context fails closed as its own (non-in-process)
// mode.
func unattendedDelegateChildMode(args map[string]any) string {
	if m := firstNonEmptyArg(args, "mode", "delegate_mode"); m != "" {
		return m
	}
	switch ctxMode, _ := args["delegate_context"].(string); ctxMode {
	case "full":
		return "fork"
	case "", "task":
		return "spawn"
	default:
		return ctxMode
	}
}

// unattendedWorkspaceWriteJailedTools is the filesystem/shell mutation set
// judged against the posture's SessionRoot under workspace-write (the
// write lane only — read-class tools never reach this set, and scheduling
// tools are not filesystem mutations, so they are unaffected, matching the
// orchestrator's per-posture table).
//
// bughunt 2026-12-27 B-H2: the set is keyed the way ToolActionMap is — every
// tool that maps to action file_write and takes a path argument belongs
// here, or workspace-write silently stops jailing that file class. The
// document/spreadsheet writers were missing: spreadsheet_write (Required
// ["path"], internal/tools/builtin/spreadsheet_write.go:77) and the office
// trio (Required ["path","action"], office_docx.go:93, office_pptx.go:98,
// office_workbook.go:100).
var unattendedWorkspaceWriteJailedTools = map[string]bool{
	"shell": true, "file_write": true, "file_edit": true,
	"file_delete": true, "remember": true,
	// B-H2: the document/spreadsheet writers (file_write action, path arg).
	"spreadsheet_write": true, "office_docx": true,
	"office_pptx": true, "office_workbook": true,
}

// checkUnattendedPosture enforces the C6 posture stamped by leaf 03/01 at
// the ONE existing dispatch gate (D7). Returns nil to fall through
// (posture absent, Source != "scheduler", or permission ""/full — every
// interactive turn keeps today's behavior byte-identically), or a deny
// ExecutionResult (no ToolCallID yet; the caller stamps it).
//
// Refusal vocabulary (FROZEN wire strings):
//   - "tool_not_permitted_unattended_read_only" (read-only deny set)
//   - "permission denied: <fence reason>"      (workspace-write jail)
//   - "permission denied: no session root recorded for this job"
//     (workspace-write with an empty persisted root — fail-closed)
//   - "permission denied: unattended delegate requires an in-process child
//     (mode %q)"                                   (C-06 out-of-process delegate)
func (e *Executor) checkUnattendedPosture(ctx context.Context, p tools.UnattendedPosture, toolName string, args map[string]any) *ExecutionResult {
	if p.Source != "scheduler" {
		return nil
	}
	switch p.Permission {
	case "", "full":
		return nil
	case "read-only":
		if unattendedReadOnlyDeniedTools[toolName] {
			return &ExecutionResult{Success: false, Error: "tool_not_permitted_unattended_read_only"}
		}
		return nil
	case "workspace-write":
		// C-06 (bughunt 2026-12-27): a postured job may delegate only to
		// an IN-PROCESS child. A spawn/fork child inherits this tool
		// context through the manager's WithoutCancel value chain, so the
		// posture keeps binding the child's own tool calls; an acp child
		// (delegate.go runChild -> runACPChild) is an external harness
		// executing its own tools, where no ctx-value jail can reach —
		// deny it rather than hand a postured job an unbounded writer.
		// An unrecognized mode fails closed as out-of-process.
		if toolName == "delegate_task" {
			if mode := unattendedDelegateChildMode(args); !unattendedDelegateInProcessModes[mode] {
				return &ExecutionResult{Success: false,
					Error: fmt.Sprintf("permission denied: unattended delegate requires an in-process child (mode %q)", mode)}
			}
			return nil
		}
		if !unattendedWorkspaceWriteJailedTools[toolName] {
			return nil
		}
		root := strings.TrimSpace(p.SessionRoot)
		if root == "" {
			// Legacy row with no persisted creator root: fail CLOSED for
			// the mutation lane (never an accidental allow-everything jail).
			return &ExecutionResult{Success: false,
				Error: "permission denied: no session root recorded for this job"}
		}
		// Same production mint the scheduler shell-job fire lane uses
		// (components_boot_runtime2 FenceFactory): NewSessionFenceExtra-
		// Stage on the job root, jail semantics included. Pre-judging the
		// call through the stage (doc T4's cheaper option) keeps the
		// shared daemon checker untouched — no SetFence anywhere here.
		stage := NewSessionFenceExtraStage(root, nil, false, "", nil, e.logger)
		if stage == nil {
			return &ExecutionResult{Success: false,
				Error: "permission denied: no session root recorded for this job"}
		}
		wd := tools.WorkingDirFromContext(ctx)
		if toolName == "shell" {
			command, _ := args["command"].(string)
			workDir := resolveUnattendedWorkDir(args, wd)
			if workDir == "" {
				// No resolvable run dir: the tool itself fails on
				// ErrNoWorkingDir; the jail question has no subject.
				return nil
			}
			if err := stage.CheckCommand(command, workDir); err != nil {
				return &ExecutionResult{Success: false,
					Error: fmt.Sprintf("permission denied: %s", err)}
			}
			return nil
		}
		// File-mutation tools: judge the resolved target path (the same
		// Abs/join posture checkPermission applies before the base
		// checker, mirrored here so relative args jail against the tool's
		// real resolution). A call with no path arg is judged against the
		// turn dir (remember's queue file lands there).
		target := firstNonEmptyArg(args, "path", "file_path")
		if target == "" {
			target = wd
		}
		if target == "" {
			return nil
		}
		if !filepath.IsAbs(target) {
			if wd != "" {
				target = filepath.Join(wd, target)
			} else if abs, err := filepath.Abs(target); err == nil {
				target = abs
			}
		}
		if err := stage.CheckPath(target, "write"); err != nil {
			return &ExecutionResult{Success: false,
				Error: fmt.Sprintf("permission denied: %s", err)}
		}
		return nil
	}
	// Permission outside the enum (only reachable from a hand-built
	// posture — the handler clamps wire values): enforce nothing beyond
	// the read-only deny set, fail-closed to the strictest known shape.
	if unattendedReadOnlyDeniedTools[toolName] {
		return &ExecutionResult{Success: false, Error: "tool_not_permitted_unattended_read_only"}
	}
	return nil
}

// resolveUnattendedWorkDir mirrors the shell tool's working_dir precedence
// (checkPermission's H2 arm): args working_dir, the legacy workdir alias,
// then the turn's session dir, with "~" expansion.
func resolveUnattendedWorkDir(args map[string]any, wd string) string {
	raw := firstNonEmptyArg(args, "working_dir", "workdir")
	if raw != "" {
		if strings.HasPrefix(raw, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				raw = filepath.Join(home, raw[1:])
			}
		}
		if !filepath.IsAbs(raw) && wd != "" {
			raw = filepath.Join(wd, raw)
		}
		return raw
	}
	return wd
}

// schedulingRefusedForDelegated is the C7 delegated-agent predicate
// (leaf 02-manage-surface/03): a tool in the "scheduling" category called
// inside a delegated CHILD turn's tool dispatch (delegateDepthFromContext
// > 0 — the stamp Spawn threads onto the child's own context,
// delegate.go) is refused. File-local and tiny so a later session-id-
// based marker can replace the depth heuristic without touching the gate
// site. A nil tool (unknown name) never matches: the unknown-tool path
// owns it. tools.GetCategory's "general" fallback for non-Categorizer
// tools cannot trip the exact "scheduling" match.
func schedulingRefusedForDelegated(ctx context.Context, tool tools.Tool) bool {
	if tool == nil || delegateDepthFromContext(ctx) <= 0 {
		return false
	}
	return tools.GetCategory(tool) == "scheduling"
}

// ToolActionMap maps tool names to permission action categories.
var ToolActionMap = map[string]string{
	// File operations
	"shell":           ToolShellExecute,
	ToolFileRead:      ToolFileRead,
	ToolFileWrite:     ToolFileWrite,
	ToolFileDelete:    ToolFileDelete,
	ToolListDirectory: ToolFileRead,
	// Read-only search/discovery: same SAFE file_read class as
	// list_directory above. Both tools are granted in agent configs
	// (file_grep x4, file_find x3) but were hard-denied at runtime
	// before these entries (bughunt H7 class).
	"file_grep": ToolFileRead,
	"file_find": ToolFileRead,
	// Precise file patching: MEDIUM file_write class (it modifies files,
	// like WriteFileTool, but does not create/replace them wholesale).
	"file_edit": ToolFileWrite,
	// remember appends improvement notes to a local markdown queue file
	// (.meept/improvements.md): a plain local file write, MEDIUM.
	"remember": ToolFileWrite,
	// tool_view (leaf 02): read-only schema introspection — expands an
	// indexed-schema stub back into the full definition from the registry.
	// No side effects beyond the LRU read; platform_read is the family.
	"tool_view": "platform_read",

	// Network operations
	ToolWebSearch: "network_request",
	ToolWebFetch:  "network_request",
	// transcript_fetch (skill-authoring-and-media-ingest leaf 01):
	// observation-only YouTube transcript fetch; seeds as LOW
	// network_request in the security engine (seed_rules.go). Without
	// this mapping the tool name itself becomes the action and the
	// engine's lookup fails ("Unknown action"), blocking the tool.
	"transcript_fetch": "network_request",
	// json_extract (bughunt H7, same class as transcript_fetch above):
	// runs a dedicated local extraction model over HTTP (optionally
	// reading an input file first). The HTTP round-trip is the security-
	// relevant surface, so it maps to network_request (RiskLow in
	// BuiltinRules + seed_rules.go). Without this entry the fallback
	// action "json_extract" has no BuiltinRules rule and every call is
	// denied with "Unknown action" despite being registered and granted.
	"json_extract": "network_request",

	// GitHub PR/CI family (github-pr-ci tree leaves 02/03/04): all eight
	// tools make external API calls against the (user-configured) GitHub
	// endpoint, so the HTTP round-trip is the security-relevant surface -
	// network_request (RiskLow in BuiltinRules + seed_rules.go). Read-only
	// tools (pr_status / issue_get) ride the same class as transcript_fetch:
	// the egress is still a network call. Without these entries the tool
	// name becomes the fallback action, BuiltinRules has no rule, and every
	// call is denied "Unknown action" despite registration + grant (bughunt
	// H7 class - the same gap that hit json_extract and transcript_fetch).
	"github_pr_create":     "network_request",
	"github_pr_status":     "network_request",
	"github_ci_wait":       "network_request",
	"github_pr_comment":    "network_request",
	"github_pr_review":     "network_request",
	"github_pr_merge":      "network_request",
	"github_issue_get":     "network_request",
	"github_issue_comment": "network_request",

	// Memory operations
	ToolMemorySearch:     "memory_read",
	ToolMemoryGetContext: "memory_read",
	ToolMemoryStore:      "memory_write",
	ToolMemoryDelete:     "memory_write",
	// Knowledge-asset family (tree 04): same read/write split as the
	// core memory tools. Without these entries the tool name becomes the
	// action and BuiltinRules denies it ("Unknown action", bughunt H7
	// class).
	"knowledge_search": "memory_read",
	"knowledge_read":   "memory_read",
	"knowledge_ingest": "memory_write",
	"knowledge_impact": "memory_read",
	// Memory claim-curation family (granted to librarian/verifier-style
	// agents): writes mutate claim state, reads only query it. Same
	// read/write split as the core memory tools above (bughunt H7 class:
	// all were "Unknown action"-denied before these entries). The bare
	// short names (retain/recall/reflect — the deleted RetainTool/
	// RecallTool/ReflectTool from builtin/memory_curation.go) and
	// promote_claim (no such tool ever registered) are NOT mapped: a
	// mapping whose tool does not exist is a dead risk-class entry.
	"retain_claim":      "memory_write",
	"retain_decision":   "memory_write",
	"retain_prediction": "memory_write",
	"mark_superseded":   "memory_write",
	"mark_resolved":     "memory_write",
	"record_review":     "memory_write",
	"reject_claim":      "memory_write",

	// Platform introspection (read-only, safe)
	ToolPlatformStatus: "platform_read",
	ToolPlatformAgents: "platform_read",
	ToolPlatformTools:  "platform_read",
	"project_info":     "platform_read",

	// Codemode sandbox (token-efficiency branch 02 leaf 02): runs model
	// JS that batch-calls the agent's already-filtered tool registry
	// through the C3 sandbox bridges. The sandbox has no fs/net surface of
	// its own and the bridge set equals the agent's filtered scope
	// exactly, so it never widens access — MEDIUM like shell_execute
	// (executes model-generated code), below HIGH so the e2e
	// require_confirmation_high gate does not block it. Without this
	// entry the tool name becomes the fallback action, BuiltinRules has a
	// codemode rule (RiskMedium) but the fallback maps to the name, so the
	// explicit entry keeps the mapping unambiguous (bughunt H7 class).
	"codemode": "codemode",

	// Task management
	"task_create": "task_write",
	"task_get":    "task_read",
	"task_list":   "task_read",
	"task_update": "task_write",

	// Scheduled jobs (scheduler agent grants schedule_*): reads vs
	// writes follow the task_read/task_write split (bughunt H7 class —
	// previously "Unknown action"-denied for the scheduler).
	"schedule_create": "task_write",
	"schedule_list":   "task_read",
	"schedule_get":    "task_read",
	"schedule_delete": "task_write",
	// schedule_history (leaf 02-manage-surface/02): a pure Store read —
	// task_read, mirroring schedule_get exactly.
	"schedule_history": "task_read",

	// Agent delegation
	"delegate_task":   "agent_delegate",
	ToolRequestReview: "agent_delegate",

	// Speak router (leaf 11): mid-turn user replies ride the messaging
	// surface — bus publish on employee.notify, no side effects beyond it.
	"reply_to_user": "send_message",
	// ask surfaces a question to the user and waits for their reply;
	// request_handoff is a pure bus publish (spec.go BaselineTools
	// comment). Both are messaging-surface, no filesystem/network side
	// effects (bughunt H7 class: previously "Unknown action"-denied —
	// ask is granted to the chat agent, request_handoff is baseline).
	"ask":             "send_message",
	"request_handoff": "send_message",

	// Voice sidecar (voice-sidecar leaf 14): the employee-callable
	// outbound dial has its OWN BuiltinRules action row (unknown actions
	// DENY by default, so a mapping to a nonexistent action would dead-map
	// exactly like the H7 entries above).
	"voice_call": "voice_call",

	// PDF reading is a local file read at heart (URL inputs pass the
	// same SSRF guard as web_fetch and land in the same result shape).
	// Granted by the analyst agent; previously hard-denied (H7 class).
	"pdf_read": ToolFileRead,

	// Skill authoring: agent-authored instruction files (granted to
	// doc-keeper). skill_execute is the closest existing action family.
	// NOTE: the DB-engine seed (internal/security/seed_rules.go) rates
	// these HIGH self-modification with confirmation; BuiltinRules has
	// no HIGH skill action, so the operative gate here is skill_execute
	// MEDIUM. f1d15b6d claimed no entry was needed — true only for the
	// DB engine, not for the production pkg/security checker.
	"skills_create": "skill_execute",
	"skills_patch":  "skill_execute",

	// Code intelligence - AST (read-only source analysis) and LSP
	// (read-only, requires server). The original entries pointed at
	// action "code_read", which has NO BuiltinRules rule — a dead
	// mapping that denied every call anyway (found by
	// TestToolActionMapEntriesAreKnownActions). Remapped to file_read:
	// these tools read source, they never write.
	"ast_parse":             ToolFileRead,
	"ast_symbols":           ToolFileRead,
	"ast_query":             ToolFileRead,
	"lsp_goto_definition":   ToolFileRead,
	"lsp_find_references":   ToolFileRead,
	"lsp_hover":             ToolFileRead,
	"lsp_workspace_symbols": ToolFileRead,
	"lsp_diagnostics":       ToolFileRead,
	// lsp_navigate (dsh-convergence 04/02-lsp-navigation): read-only LSP nav
	// with the same code_read -> file_read remap as the sibling lsp_* tools.
	"lsp_navigate": ToolFileRead,
	// timeout_probe (tool-surface 01, e2e F9): a read-only sleep probe used
	// exclusively by the hermetic tool-surface gate to exercise the declared
	// TOOL_TIMEOUT path through the live executor. Maps to file_read (a grant
	// the coder lane holds), not tool_shell, so the test never squeaks past a
	// shell-command gate.
	"timeout_probe": ToolFileRead,

	// Remaining registered builtins (found by the completeness test
	// enumerating builtin constructors — every entry below was a latent
	// "Unknown action" denial of the H7 class):
	"memory_retain":       "memory_write",
	"memory_recall":       "memory_read",
	"memory_reflect":      "memory_write",
	"memory_vote":         "memory_write", // vote mutates a claim's usefulness score
	"list_expired_claims": "memory_read",
	"purge_auto_claims":   "memory_write", // purges auto-generated claims only
	"entity_create":       "memory_write", // knowledge graph = memory store
	"entity_link":         "memory_write",
	"entity_query":        "memory_read",
	"graph_stats":         "memory_read",
	"compute_pagerank":    "memory_read",
	"detect_communities":  "memory_read",
	"community_siblings":  "memory_read",
	"resolve":             "task_write", // resolves a pending change
	"spreadsheet_write":   "file_write",
	// Office authoring tools (dsh-convergence leaf 06, contract C11.2-C11.4):
	// model-facing docx/pptx/xlsx writers registered like spreadsheet_write
	// (components.go registrar) and backed by requires-tools-gated skills in
	// config/skills/office. create/edit write files in the session working
	// directory (same file_write class as spreadsheet_write); read/validate
	// are read-only but ride the same per-tool mapping (bughunt H7 class —
	// without these entries the tool name becomes the action and
	// BuiltinRules denies every call "Unknown action").
	"office_docx":          "file_write",
	"office_pptx":          "file_write",
	"office_workbook":      "file_write",
	"git_validate":         "file_read",     // read-only validation
	"git_split":            "shell_execute", // runs git via subprocess; risk elevation applies
	"template_invoke":      "skill_execute", // executes a stored template
	"template_clear":       "task_write",    // discards pending template state
	"mcp_servers":          "platform_read", // read-only MCP introspection
	"workspace_yield":      "platform_read", // cooperative pacing, no side effects
	"send_agent_message":   "send_message",  // bus publish to a teammate
	"inbox":                "platform_read", // reads the agent's message queue
	"team_status":          "platform_read",
	"team_message":         "send_message",
	"team_assign":          "task_write",
	"team_result":          "task_write",
	"platform_team_create": "task_write",
	"team_preset_create":   "task_write",
	// Plan mode (dsh-convergence 02-goals-plans, 04-plan-mode leaf): exit_plan_mode
	// presents the Approve / Keep-planning decision on the messaging surface and,
	// on interactive approval, lands a plan on the durable plan gate. It has no
	// fs/network/exec surface of its own, so send_message (the ask/reply_to_user
	// family) is the least-privileged consistent mapping. Without this entry the
	// tool name becomes the fallback action and BuiltinRules denies every call
	// "Unknown action" despite registration + grant (bughunt H7 class — the exact
	// gap that hit ask / json_extract / the GitHub family before their entries).
	"exit_plan_mode": "send_message",

	// Goal tools (dsh-convergence 02-goals-plans, 02-model-goal-tools + the
	// goal provider): goal_get reads the persistent employee goal store
	// (goal_read, RiskSafe); goal_create / goal_update persist goal records
	// (goal_write, RiskLow — the same read/write split as the memory/task
	// families). Both actions are mandatory BuiltinRules rows (unknown actions
	// DENY by default); without the ToolActionMap entries the tool name
	// becomes the fallback action and BuiltinRules denies every call "Unknown
	// action" despite registration + grant (bughunt H7 class).
	"goal_get":    "goal_read",
	"goal_create": "goal_write",
	"goal_update": "goal_write",

	// Kanban board tools (plans/kanban-board 06/01 provider + the 07/01
	// daemon registration behind [kanban].enabled): the kanban_read /
	// kanban_write rows mirror the goal split (reads are RiskSafe
	// board introspection; create/move/takeover/assign/comment persist
	// local board state, RiskLow). Without these entries the tool names
	// become fallback actions with no BuiltinRules row and every call
	// denies "Unknown action" despite registration + grant (bughunt H7
	// class, same as the goal family above).
	"kanban_list":     "kanban_read",
	"kanban_show":     "kanban_read",
	"kanban_create":   "kanban_write",
	"kanban_move":     "kanban_write",
	"kanban_takeover": "kanban_write",
	"kanban_assign":   "kanban_write",
	"kanban_comment":  "kanban_write",

	// Employee ledger (plan 20261109-employee-ledger, H7-class gap pinned
	// by the caller-authz matrix): ledger_append writes immutable rows +
	// guarded subject state (ledger_write, RiskLow); ledger_query is a
	// read-only projection of the caller employee's own log (ledger_read,
	// RiskSafe). Explicit entries matter beyond the platform category
	// fallback: step-1c grants unapproved callers ledger_append for the
	// message lane, and that lane must land on a low-risk action, not on
	// the read-only platform bucket.
	"ledger_append": "ledger_write",
	"ledger_query":  "ledger_read",
	// intake_save (leaf 05, guided intake): one CONFIRMED ledger append
	// per intake record. Same ledger_write row as ledger_append (RiskLow,
	// no generic confirmation gate — intake_save carries its own stricter
	// confirm-flag gate at the tool layer, a full caller turn later by
	// design).
	"intake_save": "ledger_write",

	// Delegate provider family (bughunt C32, the H7 "Unknown action"
	// class): the delegate toolprov provider's five tools were registered
	// and granted but had NO ToolActionMap entry, so checkPermission fell
	// back to the tool name, BuiltinRules had no matching row, and every
	// call DENIED "Unknown action" — all five dead on arrival. Mappings:
	// workflow_status and subagent_list_children are read-only
	// introspection (platform_read, RiskSafe); subagent_send_message and
	// subagent_interrupt steer/interrupt child agents (the dedicated
	// subagent_control row, RiskMedium — same dedicated-row pattern as
	// voice_call); workflow fans out delegate children (agent_delegate,
	// RiskLow, consistent with delegate_task).
	"workflow":               "agent_delegate",
	"workflow_status":        "platform_read",
	"subagent_send_message":  "subagent_control",
	"subagent_interrupt":     "subagent_control",
	"subagent_list_children": "platform_read",

	// Contact chain (bughunt C33, same H7 class): the contact tool rides
	// the voice provider group and has its OWN BuiltinRules row (unknown
	// actions DENY by default, so a mapping to a nonexistent action would
	// dead-map exactly like the H7 entries above). RiskMedium like
	// send_message/voice_call — outbound third-party communication.
	"contact": "contact",

	// RP-01..RP-11 (registry-parity gate internal/daemon/
	// registry_parity_completeness_test.go): fifteen registered/produced
	// tools with NO ToolActionMap row — the name-fallback action was
	// unknown to BuiltinRules, so every model call died "Unknown action"
	// (deny-by-default) despite registration + grant (bughunt H7 class).
	// Every tool resolves to an EXISTING action class below: no new
	// BuiltinRules rows were needed and no existing rule's risk was
	// lowered or allowance broadened.
	//
	// RP-01/RP-02 code-intelligence AST lane. The read-only siblings
	// (ast_parse / ast_query / ast_symbols) map to file_read above, but
	// ast_edit applies rewrites to source files when preview_only=false
	// and resolve_ast_edit writes on action="apply" — file mutation is the
	// security-relevant surface, so they ride file_write (RiskMedium) like
	// spreadsheet_write / the office_* writers. The tools' own fence
	// checker still enforces the project boundary at Execute time.
	"ast_edit":         ToolFileWrite,
	"resolve_ast_edit": ToolFileWrite,
	// RP-03/RP-04 scheduler family: schedule_create/schedule_delete are
	// task_write and schedule_list/schedule_get are task_read above.
	// cron_create creates a job; pause/resume mutate a job's state and
	// run_now triggers an execution — all job writes, so task_write,
	// following the schedule_create precedent exactly.
	"cron_create":      "task_write",
	"schedule_update":  "task_write",
	"schedule_pause":   "task_write",
	"schedule_resume":  "task_write",
	"schedule_run_now": "task_write",
	// job-tools (job_start/status/stop): dedicated BuiltinRules rows carry
	// the exact same risk classes as the generic actions below (job_start
	// RiskMedium like shell_execute, job_status RiskSafe like task_read,
	// job_stop RiskLow like task_write). Mapping to the dedicated rules
	// keeps those rules live at runtime and makes the registry-parity gate
	// reach them through rp2ResolveAction. job_start launches a shell
	// command as a daemon child process — it is NEVER task_write.
	"job_start":  "job_start",
	"job_status": "job_status",
	"job_stop":   "job_stop",
	// RP-05 DAP debug: launches/attaches processes, sets breakpoints,
	// evaluates expressions inside a live inferior — subprocess execution
	// is the security-relevant surface, so shell_execute (RiskMedium, the
	// git_split class), deliberately NOT the read-only file_read class of
	// the LSP siblings (debug runs code, LSP only reads it).
	"debug": "shell_execute",
	// RP-06 git family: git_commit runs `git add`/`git commit` subprocess
	// mutations, the exact surface of git_split -> shell_execute;
	// git_overview is read-only porcelain (rev-parse / diff --stat) and
	// follows the sibling git_validate -> file_read precedent.
	"git_commit":   "shell_execute",
	"git_overview": ToolFileRead,
	// RP-07 hermes gateway meta-tool (chat/run/steer/stop/approve/jobs):
	// it drives a REMOTE autonomous agent that executes its own tools
	// under its own approval policy (the tool description's security
	// note) — the same delegation posture as delegate_task ->
	// agent_delegate (RiskLow), not the plain network_request class of
	// the egress-only tools above.
	"hermes": "agent_delegate",
	// RP-08/RP-09 memory read lane: memory_fact_search queries stored
	// facts; memory_get_version / memory_get_version_history read a
	// memory entry's version records. All are read-only over the memory
	// store -> memory_read (RiskSafe) like memory_search /
	// knowledge_search above; nothing here reaches the memory_write rows.
	"memory_fact_search":         "memory_read",
	"memory_get_version":         "memory_read",
	"memory_get_version_history": "memory_read",
	// RP-10 task_summarize: loads a task and summarizes it via the
	// agent's own configured model lane (the LLM call is internal
	// plumbing, not arbitrary egress); read-only over task state ->
	// task_read like task_get / task_list.
	"task_summarize": "task_read",
	// RP-11 tool_search: deferred-schema capability discovery registered
	// next to tool_view -> platform_read (read-only introspection).
	"tool_search": "platform_read",
}

// WorkingDirSetter is implemented by tools that accept a session-scoped
// working directory resolver (e.g. ProjectInfoTool). The agent layer uses
// this interface to avoid importing the builtin package (which imports agent).
type WorkingDirSetter interface {
	SetWorkingDirFunc(fn func() string)
}

// ToolRegistry provides access to available tools.
//
// This is the agent-layer interface for looking up and listing tools. It is
// intentionally narrower than the production [tools.Registry] so that unit
// tests can substitute [PlaceholderToolRegistry] without dragging in the
// full tool registry graph.
//
// Relationship to other interfaces:
//   - [tools.Tool]           -- interface for a single tool (Name, Description, Parameters, Execute)
//   - agent.ToolRegistry     -- this interface: a collection of tools with lookup (Get, List, GetDefinitions)
//   - [tools.Registry]       -- production implementation that satisfies agent.ToolRegistry
//   - [tools.ToolExecutor]   -- interface for executing a tool by name with permission checks
//
// The production [tools.Registry] satisfies this interface; see
// [tools.Registry.GetDefinitions] which is an alias for compatibility.
type ToolRegistry interface {
	// Get retrieves a tool by name.
	Get(name string) tools.Tool
	// List returns all available tools.
	List() []tools.Tool
	// GetDefinitions returns tool definitions for the LLM.
	GetDefinitions() []llm.ToolDefinition
}

// GatedExecutionRegistry is the OPTIONAL capability the executor probes for
// at execution time (05-e2e-gate.md live-path finding, 2026-10-31): the
// executor calls tool handles directly, so a gate armed on the production
// [tools.Registry] is dead unless the executor brackets every execution
// with the registry's GateCheck/GateComplete pair. The production
// *tools.Registry implements this; placeholder test registries do not and
// keep the un-gated legacy path (nil gate = both methods are no-ops
// anyway).
type GatedExecutionRegistry interface {
	GateCheck(ctx context.Context, name string, tool tools.Tool, args map[string]any) error
	GateComplete(ctx context.Context, name string, tool tools.Tool, args map[string]any, result any, execErr error)
}

// ExecutionResult represents the result of a tool execution.
type ExecutionResult struct {
	ToolCallID string            `json:"tool_call_id"`
	Success    bool              `json:"success"`
	Result     any               `json:"result,omitempty"`
	Error      string            `json:"error,omitempty"`
	Cached     bool              `json:"cached,omitempty"`    // True if result came from cache
	Evidence   []models.Evidence `json:"evidence,omitempty"`  // Evidence of tool side-effects
	Terminate  bool              `json:"terminate,omitempty"` // Advisory: hint that result is final and needs no LLM follow-up
	// TaintLabel is the provenance taint propagated from ToolResult.
	// When non-empty, downstream policy checks can apply stricter rules
	// (e.g., blocking the tainted value from reaching shell_exec).
	TaintLabel taint.TaintLabel `json:"taint_label,omitempty"`
	// CascadeFrom is the tool call ID that caused this failure (if cascading).
	CascadeFrom string `json:"cascade_from,omitempty"`
	// IsCascading is true when this failure is a downstream effect of an earlier failure.
	IsCascading bool `json:"is_cascading,omitempty"`
	// IsBreakableRepeat marks a failure as a real tool-execution failure (as
	// opposed to a deterministic pre-execution deny such as "permission
	// denied" or "unknown tool"). Only these feed the repeat-error breaker,
	// so a guard-only harness that fails every call identically by policy —
	// not by the tool's own logic — never trips breaker terminalization.
	IsBreakableRepeat bool `json:"is_breakable_repeat,omitempty"`
	// ErrCode is a machine-readable error class for classified failures.
	// Today only a declared-TimeoutMs budget expiry stamps it
	// ("TOOL_TIMEOUT"); every other path leaves the zero value "" — purely
	// additive, mirroring tools.ToolResult.ErrCode (contract B1,
	// 01-tool-timeout).
	ErrCode string `json:"err_code,omitempty"`
}

// ErrorSeverity classifies the severity of a parallel execution error.
type ErrorSeverity string

const (
	ErrorSeverityCritical ErrorSeverity = "critical"
	ErrorSeverityWarning  ErrorSeverity = "warning"
	ErrorSeverityInfo     ErrorSeverity = "info"
)

// ParallelExecutionError aggregates errors from multiple tool calls in a parallel batch.
type ParallelExecutionError struct {
	ToolCallID    string        `json:"tool_call_id"`
	Message       string        `json:"error"`
	IsCascading   bool          `json:"is_cascading"`
	CascadeSource string        `json:"cascade_source"`
	RelatedErrors []string      `json:"related_errors"`
	Severity      ErrorSeverity `json:"severity"`
}

// detectCascadingErrors marks downstream failures caused by an upstream failure.
// When a tool call fails and other calls depended on it, those dependent calls
// would have been skipped or received no data — their failures are cascading
// symptoms rather than independent root causes.
func detectCascadingErrors(results []*ExecutionResult, graph *ToolDependencyGraph) []*ExecutionResult {
	if graph == nil || len(results) == 0 {
		return results
	}

	// Build a set of failed tool call IDs.
	failedIDs := make(map[string]bool)
	for _, r := range results {
		if r == nil {
			continue
		}
		if !r.Success {
			failedIDs[r.ToolCallID] = true
		}
	}

	// For each failed result, check if it had upstream dependencies that also failed.
	// If so, mark it as cascading.
	for _, r := range results {
		if r == nil || r.Success {
			continue
		}
		deps := graph.GetDependencies(r.ToolCallID)
		for _, depID := range deps {
			if failedIDs[depID] {
				// This failure is downstream of another failure.
				r.IsCascading = true
				r.CascadeFrom = depID
				break
			}
		}
	}

	return results
}

// ToJSON converts the result to a JSON string.
func (r *ExecutionResult) ToJSON() string {
	data, err := json.Marshal(r)
	if err != nil {
		return fmt.Sprintf(`{"success":false,"error":"failed to marshal result: %s"}`, err)
	}
	return string(data)
}

// ToCompressedJSON converts the result to a JSON string, compressing if over maxTokens.
// Uses 3 chars/token estimation (appropriate for JSON/code content). Large results are truncated with a summary.
func (r *ExecutionResult) ToCompressedJSON(maxTokens int) string {
	full := r.ToJSON()
	const charsPerToken = 3
	maxChars := maxTokens * charsPerToken

	if len(full) <= maxChars {
		return full
	}

	// Compress by truncating the result content
	compressed := &ExecutionResult{
		ToolCallID: r.ToolCallID,
		Success:    r.Success,
		Error:      r.Error,
		Cached:     r.Cached,
		TaintLabel: r.TaintLabel,
		// Small fields ride along: dropping them lost cascade/finality
		// bookkeeping on large (compressed) results.
		Evidence:    r.Evidence,
		Terminate:   r.Terminate,
		CascadeFrom: r.CascadeFrom,
		IsCascading: r.IsCascading,
	}

	// Handle the result based on type
	switch result := r.Result.(type) {
	case string:
		if looksLikeCode(result) {
			compressed.Result = compressCodeResult(result, maxChars-200)
		} else {
			compressed.Result = truncateWithMarker(result, maxChars-200) // Reserve space for JSON wrapper
		}
	case map[string]any:
		compressed.Result = compressMapResult(result, maxChars-200)
	default:
		// For other types, marshal and truncate the raw JSON
		if data, err := json.Marshal(r.Result); err == nil && len(data) > maxChars-200 {
			compressed.Result = string(data[:maxChars-200]) + "...[truncated]"
		} else {
			compressed.Result = r.Result
		}
	}

	data, err := json.Marshal(compressed)
	if err != nil {
		return fmt.Sprintf(`{"success":false,"error":"failed to marshal result: %s"}`, err)
	}
	return string(data)
}

// truncateWithMarker truncates a string and adds a truncation marker.
func truncateWithMarker(s string, maxLen int) string {
	if maxLen <= 0 {
		return "...[truncated]"
	}
	if len(s) <= maxLen {
		return s
	}
	// Keep first and last portions for context
	keepStart := maxLen * 2 / 3
	keepEnd := maxLen / 6
	marker := fmt.Sprintf("\n\n...[truncated %d chars]...\n\n", len(s)-keepStart-keepEnd)

	return s[:keepStart] + marker + s[len(s)-keepEnd:]
}

// compressMapResult compresses a map result deterministically while
// preserving metadata integrity:
//
//   - Primary selection: the first present string value among "content",
//     "output", "result"; otherwise the longest string value (ties broken by
//     the lexicographically first key). No string values -> primary is ""
//     and every key is copied whole (copy-all path).
//   - Keys are processed in sorted ascending order, with the primary last,
//     so output is reproducible run to run (Go map iteration is randomized).
//   - Non-primary STRING values larger than metadataKeyMaxChars are clipped
//     with the same truncation marker the primary uses. Small metadata
//     (paths, offsets, counts) stays whole. Without the cap, two large
//     secondary blobs (e.g. content 300KB + raw 250KB) would both ship past
//     ToolResultMaxTokens because only the primary was ever truncated.
//     2KB keeps every realistic metadata value (transcript paths, page
//     offsets, even sizeable error strings) whole while bounding worst-case
//     metadata to a few KB per key — the marker preserves truncation
//     visibility so consumers can detect the clip.
//   - Non-primary keys are counted against maxChars. If the non-primary keys
//     alone exceed maxChars, they are all kept anyway and _truncated is set
//     (metadata integrity outranks the budget).
//   - The primary truncates with the existing marker mechanics when the
//     remaining budget is smaller than its length; it is copied whole when
//     it fits.
//   - _truncated is set exactly when anything (primary, metadata overflow,
//     or a metadata clip) was modified relative to the input.
//
// metadataKeyMaxChars caps the byte length of any single non-primary string
// value in a compressed map result (2KB). See compressMapResult.
const metadataKeyMaxChars = 2048

func compressMapResult(m map[string]any, maxChars int) map[string]any {
	compressed := make(map[string]any)
	totalChars := 0
	primaryClipped := false
	metadataClipped := false

	// --- Primary selection -----------------------------------------------
	// First present string value among the well-known content keys; else the
	// longest string value (ties -> lexicographically first key — a total
	// order, so map iteration randomness cannot affect the choice).
	primary := ""
	primaryKey := ""
	primarySet := false
	for _, key := range []string{"content", "output", "result"} {
		if v, ok := m[key].(string); ok {
			primary = v
			primaryKey = key
			primarySet = true
			break
		}
	}
	if !primarySet {
		for k, v := range m {
			s, ok := v.(string)
			if !ok {
				continue
			}
			if !primarySet || len(s) > len(primary) || (len(s) == len(primary) && k < primaryKey) {
				primary = s
				primaryKey = k
				primarySet = true
			}
		}
	}

	// --- Deterministic pass: sorted non-primary keys, then primary --------
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != primaryKey {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	metadataOverflow := false
	for _, k := range keys {
		switch val := m[k].(type) {
		case string:
			if len(val) > metadataKeyMaxChars {
				compressed[k] = truncateWithMarker(val, metadataKeyMaxChars)
				totalChars += len(compressed[k].(string))
				metadataClipped = true
			} else {
				compressed[k] = val
				totalChars += len(val)
			}
		default:
			compressed[k] = m[k]
			if data, err := json.Marshal(m[k]); err == nil {
				totalChars += len(data)
			}
		}
	}
	if totalChars > maxChars {
		// Metadata integrity outranks the budget: every non-primary key is
		// kept (large strings clipped to metadataKeyMaxChars, small values
		// whole); only flag the overflow.
		metadataOverflow = true
	}

	// --- Primary last ------------------------------------------------------
	if primarySet {
		remaining := maxChars - totalChars
		if len(primary) > remaining {
			if looksLikeCode(primary) {
				compressed[primaryKey] = compressCodeResult(primary, remaining)
			} else {
				compressed[primaryKey] = truncateWithMarker(primary, remaining)
			}
			primaryClipped = true
		} else {
			compressed[primaryKey] = primary
		}
	}

	if primaryClipped || metadataOverflow || metadataClipped {
		compressed["_truncated"] = true
	}

	return compressed
}

// looksLikeCode performs a heuristic check to determine if a string resembles
// source code. It checks for common code indicators like keywords, braces,
// and structural patterns.
func looksLikeCode(s string) bool {
	if len(s) < 20 {
		return false
	}

	// Check for common code keywords/patterns
	codeIndicators := []string{
		"func ", "package ", "import ", "type ", "struct ", "interface ",
		"func(", "func (",
		"def ", "class ", "async def ",
		"fn ", "impl ", "pub fn ", "pub struct ",
		"void ", "int main(", "public class ", "private ",
		"function ", "const ", "let ", "var ",
		"module ", "require(", "#include",
	}

	// Count how many indicators match
	matches := 0
	for _, indicator := range codeIndicators {
		if strings.Contains(s, indicator) {
			matches++
		}
	}

	// If we find 2 or more indicators, it's likely code
	if matches >= 2 {
		return true
	}

	// Check for structural patterns: balanced braces with content
	braceCount := 0
	hasStructuralContent := false
	lines := strings.SplitSeq(s, "\n")
	for line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		for _, ch := range trimmed {
			switch ch {
			case '{':
				braceCount++
			case '}':
				braceCount--
			}
		}
		// Check for lines that look like declarations
		if strings.HasSuffix(trimmed, "{") ||
			strings.HasPrefix(trimmed, "//") ||
			(strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#!")) {
			hasStructuralContent = true
		}
	}

	// Balanced braces with structural content suggests code
	return braceCount == 0 && hasStructuralContent && matches >= 1
}

// compressCodeResult compresses a code string using AST-aware compression.
// It detects the language from content heuristics, then uses tree-sitter
// to preserve function signatures and type definitions while compressing bodies.
// Falls back to simple truncation if the language cannot be detected or parsed.
func compressCodeResult(code string, maxChars int) string {
	if len(code) <= maxChars {
		return code
	}

	lang := detectLanguageFromContent(code)
	if lang == ast.LangUnknown {
		return truncateWithMarker(code, maxChars)
	}

	compressed := ast.CompressCodeAtBoundaries([]byte(code), lang, maxChars)
	if len(compressed) > maxChars+50 {
		// AST compression produced something still too large; fallback
		return truncateWithMarker(code, maxChars)
	}
	return compressed
}

// detectLanguageFromContent attempts to determine the programming language
// of a code string using content-based heuristics.
func detectLanguageFromContent(s string) ast.Language {
	// Go indicators
	if strings.Contains(s, "package ") && (strings.Contains(s, "func ") || strings.Contains(s, "func(")) {
		return ast.LangGo
	}
	if strings.Contains(s, "func (") && strings.Contains(s, "type ") {
		return ast.LangGo
	}

	// Python indicators
	if (strings.HasPrefix(s, "def ") || strings.Contains(s, "\ndef ")) &&
		!strings.Contains(s, "func ") {
		return ast.LangPython
	}
	if strings.Contains(s, "class ") && strings.Contains(s, "def ") &&
		strings.Contains(s, "self") {
		return ast.LangPython
	}

	// Rust indicators
	if strings.Contains(s, "fn ") && (strings.Contains(s, "let ") || strings.Contains(s, "impl ") || strings.Contains(s, "pub ")) {
		return ast.LangRust
	}
	if strings.Contains(s, "pub fn ") || strings.Contains(s, "pub struct ") {
		return ast.LangRust
	}

	// JavaScript/TypeScript indicators
	if (strings.Contains(s, "function ") || strings.Contains(s, "= function") || strings.Contains(s, "=> ")) &&
		(strings.Contains(s, "const ") || strings.Contains(s, "let ") || strings.Contains(s, "var ")) {
		return ast.LangJavaScript
	}

	// Java indicators
	if (strings.Contains(s, "public class ") || strings.Contains(s, "private ")) && strings.Contains(s, "void ") {
		return ast.LangJava
	}

	// C/C++ indicators
	if strings.Contains(s, "#include") && (strings.Contains(s, "int main") || strings.Contains(s, "void ")) {
		return ast.LangC
	}

	// Ruby indicators
	if strings.Contains(s, "def ") && strings.Contains(s, "end") && !strings.Contains(s, "func ") {
		return ast.LangRuby
	}

	return ast.LangUnknown
}

// ToChatMessage converts the result to a tool role chat message.
func (r *ExecutionResult) ToChatMessage() llm.ChatMessage {
	return llm.ChatMessage{
		Role:        llm.RoleTool,
		Content:     r.ToJSON(),
		ToolCallID:  r.ToolCallID,
		IsToolError: !r.Success,
	}
}

// Executor handles tool execution with security checks.
type Executor struct {
	mu                 sync.RWMutex
	registry           ToolRegistry
	security           *security.PermissionChecker
	logger             *slog.Logger
	parallelism        int
	agentID            string // Identifier for the agent/worker using this executor
	conversationID     string // Current conversation/session ID for bus event routing
	cache              *ResultCache
	bus                *bus.MessageBus // Optional: for publishing streaming progress events
	depInferrer        *DependencyInferrer
	parallelismLimiter *AdaptiveParallelismLimiter
	retryMetrics       *RetryMetrics
	// decisionLogLevel gates the C2 permission decision-audit lines
	// (agent-groups branch-01 leaf 02). "" means the default
	// (deny-warn). Guarded by mu; set via SetDecisionLogLevel.
	decisionLogLevel string
	// groupResolution is the loop-carried group policy record (agent-groups
	// leaf 04 T3): the call-time gate consults it AFTER the employee
	// PreExecChecker and BEFORE the default policy routing. Nil record =
	// unmanaged (legacy skip). Guarded by mu; set via WithGroupResolution /
	// SetGroupResolution.
	groupResolution *groups.Resolved
	// turnTokensProvider reports the current turn's token count so
	// checkPermission can inject details["turn_tokens"] for the employee
	// constitution's MaxTokensPerTurn cap guard
	// (internal/employee/enforcement.go). Nil provider = key never
	// injected (guard inert, pre-seam behavior). Guarded by mu; set via
	// SetTurnTokensProvider.
	turnTokensProvider func() int
	// idempotency holds the tool-call dedupe layer (issue #298 first
	// slice). Nil store = flag off = byte-identical legacy path.
	idempotency *ToolIdempotency
	// confirmRegistry is the #304 mid-turn HITL confirm sink: NeedsConfirm
	// tool calls park here (as operator-confirmable pending calls) when
	// wired, and the parked rows surface on the attention feed resolved
	// through tool_calls.confirm. Nil registry = standalone executor =
	// the legacy fail-closed hard-deny on NeedsConfirm (never a silent
	// allow). Set via SetConfirmSink (loop-level twin).
	confirmRegistry *ConfirmPendingRegistry
	// workingDirResolver re-binds an approved parked call's context to
	// the original turn's session working dir (tool_calls.confirm
	// approve path). Nil resolver = the call runs sessionless (the
	// tools' own ErrNoWorkingDir posture). Guarded by mu; set via
	// SetWorkingDirResolver.
	workingDirResolver func(sessionID string) string
	// (dynamic-tools leaf 06 / bughunt agent-core F-3: the per-episode
	// ExposurePlan no longer lives on the executor. One executor field
	// cannot adjudicate interleaved conversations on a session-long loop
	// — episode A's earned promotions would go invisible to B's stamped
	// plan and vice versa. The plan now rides the TURN CONTEXT
	// (WithExposurePlan in tool_exposure.go); the §6 row-4 gate below
	// reads it per call.)
}

// ExecutorOption is a functional option for configuring an Executor.
type ExecutorOption func(*Executor)

// WithExecutorLogger sets the logger for the executor.
func WithExecutorLogger(logger *slog.Logger) ExecutorOption {
	return func(e *Executor) {
		e.logger = logger
	}
}

// WithParallelism sets the maximum number of parallel tool executions.
func WithParallelism(n int) ExecutorOption {
	return func(e *Executor) {
		if n > 0 {
			e.parallelism = n
		}
	}
}

// WithExecutorAgentID sets an identifier for logging which agent/worker is executing.
func WithExecutorAgentID(id string) ExecutorOption {
	return func(e *Executor) {
		e.agentID = id
	}
}

// WithExecutorCache sets the result cache for the executor.
func WithExecutorCache(cache *ResultCache) ExecutorOption {
	return func(e *Executor) {
		if cache != nil {
			e.cache = cache
		}
	}
}

// WithExecutorIdempotency wires the tool-call dedupe layer (issue #298
// first slice). Nil-safe per setter convention.
func WithExecutorIdempotency(idem *ToolIdempotency) ExecutorOption {
	return func(e *Executor) {
		if idem != nil {
			e.idempotency = idem
		}
	}
}

// handleConfirmPark is the #304 mid-turn HITL confirm sink: called when
// checkPermission returned NeedsConfirm (which implies Allowed=false, so
// this MUST run before the deny path). Shapes:
//   - sink wired + tool on autoPassTools: log the auto-pass and RETURN —
//     the caller falls through (the deny arm is skipped via the returned
//     allow override) and the tool executes normally.
//   - sink wired + tool not auto-passed: PARK the call (attention feed
//     -> tool_calls.confirm) and return the actionable awaiting-
//     confirmation error; the turn ends here (async-turn tolerant).
//   - no sink (standalone executor): the legacy fail-closed hard-deny,
//     byte-identical.
//
// The park/auto-pass decision is by TOOL NAME (autoPassTools), never by
// action: several tools share send_message and an operator may re-map a
// tool onto it later.
func (e *Executor) handleConfirmPark(ctx context.Context, toolCall llm.ToolCall, toolName string, args map[string]any, result security.CheckResult) *ExecutionResult {
	if e.confirmRegistry == nil {
		// Fail-closed, unchanged text (the standalone posture).
		return &ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      "action requires user confirmation",
		}
	}
	if autoPassTools[toolName] {
		e.logger.Info("reply_to_user auto-passed confirm gate",
			"agent", e.agentID,
			"tool", toolName,
			"risk", result.EffectiveRisk.String(),
		)
		return nil // not a result: the caller falls through to execution
	}
	// C6 no-interactive-approvals guard (leaf 03-unattended-perms/02 T5):
	// a scheduler turn must never park waiting for an operator who will
	// never come — the daemon arms the confirm sink MANAGER-wide
	// (manager.go SetConfirmSink), so the confirmRegistry==nil fail-closed
	// above does not cover the production posture. Deny in-result BEFORE
	// ParkToolCall (the doc's "top" placement, adjusted to sit after the
	// auto-pass branch so reply_to_user keeps auto-passing on unattended
	// turns — deviation reported). The token is frozen wire vocabulary.
	if p, ok := tools.UnattendedPostureFromContext(ctx); ok && p.Source == "scheduler" {
		e.logger.Warn("Unattended turn refused a confirm park",
			"agent", e.agentID,
			"tool", toolName,
			"job", p.JobID,
			"risk", result.EffectiveRisk.String(),
		)
		return &ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      "action denied: unattended turn cannot await confirmation",
		}
	}
	confID := e.ParkToolCall(ctx, toolCall, toolName, args,
		actionNameForTool(toolName), result.EffectiveRisk.String())
	if confID == "" {
		// Park failed (registry refused): fail closed.
		return &ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      "action requires user confirmation",
		}
	}
	e.logger.Info("Tool call parked for operator confirmation",
		"agent", e.agentID,
		"tool", toolName,
		"confirmation_id", confID,
		"risk", result.EffectiveRisk.String(),
	)
	// Actionable, not a bare deny: the id lets the model reference the
	// parked call, and the wording tells it the turn ends here — the
	// async-turn architecture tolerates ending the turn with the call
	// unresolved (the operator completes it from the feed).
	return &ExecutionResult{
		ToolCallID: toolCall.ID,
		Success:    false,
		Error: fmt.Sprintf(
			"action requires operator confirmation (confirmation_id: %s). "+
				"The turn ends here; the operator will approve or reject the call via the attention feed. "+
				"Do not retry this call.", confID),
	}
}

// SetConfirmSink arms (or, with nil, disarms) the confirm sink after
// construction — the daemon wiring seam, mirroring SetSecurityChecker.
// Nil-safe: nil keeps the current sink (never disarms a live one
// accidentally from a partial wiring site).
func (e *Executor) SetConfirmSink(reg *ConfirmPendingRegistry) {
	if e == nil || reg == nil {
		return
	}
	e.mu.Lock()
	e.confirmRegistry = reg
	e.mu.Unlock()
}

// WithExecutorBus sets the message bus for streaming progress events.
func WithExecutorBus(msgBus *bus.MessageBus) ExecutorOption {
	return func(e *Executor) {
		if msgBus != nil {
			e.bus = msgBus
		}
	}
}

// WithExecutorInferrer sets the dependency inferrer for dependency-aware parallel
// scheduling. If nil (or not provided), the executor lazily initializes one from
// the registry when ExecuteAll is first called.
func WithExecutorInferrer(inferrer *DependencyInferrer) ExecutorOption {
	return func(e *Executor) {
		if inferrer != nil {
			e.depInferrer = inferrer
		}
	}
}

// WithExecutorParallelismLimiter sets a custom adaptive parallelism limiter.
// If nil (or not provided), the executor initializes a default limiter with
// baseParallelism matching the parallelism setting.
func WithExecutorParallelismLimiter(limiter *AdaptiveParallelismLimiter) ExecutorOption {
	return func(e *Executor) {
		if limiter != nil {
			e.parallelismLimiter = limiter
		}
	}
}

// WithExecutorRetryMetrics sets the retry metrics collector for the executor.
// If nil (or not provided), retry events are not recorded.
func WithExecutorRetryMetrics(m *RetryMetrics) ExecutorOption {
	return func(e *Executor) {
		if m != nil {
			e.retryMetrics = m
		}
	}
}

// NewExecutor creates a new tool executor.
func NewExecutor(registry ToolRegistry, permChecker *security.PermissionChecker, opts ...ExecutorOption) *Executor {
	e := &Executor{
		registry:           registry,
		security:           permChecker,
		logger:             slog.Default(),
		parallelism:        4, // Default parallelism
		parallelismLimiter: NewAdaptiveParallelismLimiter(4),
	}

	for _, opt := range opts {
		opt(e)
	}

	return e
}

// SetRegistry updates the tool registry used by this executor.
// This is used when the registry needs to be swapped (e.g., for skill execution
// with filtered tools). AGENT-6 fix.
func (e *Executor) SetRegistry(registry ToolRegistry) {
	if registry == nil {
		return
	}
	e.mu.Lock()
	e.registry = registry
	e.mu.Unlock()
}

// SetRetryMetrics sets the retry metrics collector after executor construction.
// Nil-guarded per CLAUDE.md setter convention.
func (e *Executor) SetRetryMetrics(m *RetryMetrics) {
	if m == nil {
		return
	}
	e.mu.Lock()
	e.retryMetrics = m
	e.mu.Unlock()
}

// SetSecurityChecker swaps the permission checker used by checkPermission
// (agent-groups leaf 01 T2): session-loop creation injects a per-session
// clone carrying the session's own fence stage. Nil-safe per setter
// convention (nil is a no-op, keeping the current checker).
func (e *Executor) SetSecurityChecker(checker *security.PermissionChecker) {
	if e == nil || checker == nil {
		return
	}
	e.mu.Lock()
	e.security = checker
	e.mu.Unlock()
}

// SetTurnTokensProvider arms the details["turn_tokens"] injection used by
// the employee constitution's MaxTokensPerTurn cap guard: the provider
// reports the current turn's token count at each checkPermission call. A
// provider returning 0 (or no provider at all) leaves the key absent, so
// the enforcement guard stays inert exactly as before (zero = no cap
// check). Nil-safe per setter convention (nil is a no-op, mirroring
// SetSecurityChecker).
func (e *Executor) SetTurnTokensProvider(fn func() int) {
	if e == nil || fn == nil {
		return
	}
	e.mu.Lock()
	e.turnTokensProvider = fn
	e.mu.Unlock()
}

// Decision-log levels for the C2 permission decision-audit lines
// (agent-groups branch-01 leaf 02). Values match
// security.groups.decision_log_level in the config.
const (
	// DecisionLogLevelDenyWarn is the default: denies at WARN, allows
	// at DEBUG. The empty level on the executor means this default.
	DecisionLogLevelDenyWarn = "deny-warn"
	// DecisionLogLevelAll logs every decision at INFO.
	DecisionLogLevelAll = "all"
	// DecisionLogLevelOff suppresses the decision lines entirely.
	DecisionLogLevelOff = "off"
)

// SetDecisionLogLevel sets the level for the permission decision-audit
// lines: "deny-warn" (default), "all", or "off". The empty string keeps
// the deny-warn default; unknown values are ignored (the config loader
// already normalizes, so this only defends direct callers). Nil-safe per
// setter convention.
func (e *Executor) SetDecisionLogLevel(level string) {
	if e == nil {
		return
	}
	switch level {
	case DecisionLogLevelDenyWarn, DecisionLogLevelAll, DecisionLogLevelOff, "":
		e.mu.Lock()
		e.decisionLogLevel = level
		e.mu.Unlock()
	}
}

// GroupResolution returns the executor's group policy record snapshot
// (nil = unmanaged). Test/diagnosis seam.
func (e *Executor) GroupResolution() *groups.Resolved {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.groupResolution
}

// SetGroupResolution swaps the group policy record after construction
// (agent-groups leaf 04 T1/T3; loop.SetGroupResolution forwards here).
// Nil-safe per setter convention: nil clears the record (ungrouped legacy
// posture), keeping the current one only when BOTH are nil.
func (e *Executor) SetGroupResolution(res *groups.Resolved) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.groupResolution = res
	e.mu.Unlock()
}

// WithGroupResolutionOption carries the group policy record onto the
// executor at construction (loop.go wires it after the executor exists,
// so the setter is the primary seam; the option exists for direct
// executor tests).
func WithGroupResolutionOption(res *groups.Resolved) ExecutorOption {
	return func(e *Executor) {
		e.groupResolution = res
	}
}

// SetAgentID updates the agent/employee identifier used by this executor.
// The agentID is injected into the permission check details map so the
// PermissionChecker can route to the registered PreExecChecker (employee
// constitution gate). This is safe to call per-invocation from the agent
// loop; the value is snapshotted under a read lock in checkPermission.
func (e *Executor) SetAgentID(id string) {
	e.mu.Lock()
	e.agentID = id
	e.mu.Unlock()
}

// SetConversationID updates the conversation/session identifier included in
// bus progress events so the WS filter can route them to the correct client.
// Safe to call per-invocation from the agent loop.
func (e *Executor) SetConversationID(id string) {
	e.mu.Lock()
	e.conversationID = id
	e.mu.Unlock()
}

// SetParallelismConfig adjusts the adaptive parallelism limiter from config.
// baseParallelism sets the IO-bound limit (and derives CPU-bound as base/2
// when no explicit cpu_bound profile is given). Profiles map keys: "io_bound",
// "cpu_bound", "stateful", "exclusive". Nil-guarded per CLAUDE.md.
func (e *Executor) SetParallelismConfig(baseParallelism int, profiles map[string]int) {
	if e == nil || e.parallelismLimiter == nil || baseParallelism <= 0 {
		return
	}

	// Build the resize map from profile name strings to ToolConcurrencyProfile.
	resizeMap := make(map[ToolConcurrencyProfile]int, 4)

	// Apply explicit profile values.
	for name, parallelism := range profiles {
		if parallelism < 1 {
			parallelism = 1
		}
		switch name {
		case "io_bound":
			resizeMap[ProfileIOBound] = parallelism
		case "cpu_bound":
			resizeMap[ProfileCPUBound] = parallelism
		case "stateful":
			resizeMap[ProfileStateful] = parallelism
		case "exclusive":
			resizeMap[ProfileExclusive] = parallelism
		}
	}

	// If io_bound wasn't explicitly set, use baseParallelism.
	if _, ok := resizeMap[ProfileIOBound]; !ok {
		resizeMap[ProfileIOBound] = baseParallelism
	}
	// If cpu_bound wasn't explicitly set, derive from base.
	if _, ok := resizeMap[ProfileCPUBound]; !ok {
		resizeMap[ProfileCPUBound] = max(baseParallelism/2, 1)
	}

	e.mu.Lock()
	e.parallelism = baseParallelism
	limiter := e.parallelismLimiter
	e.mu.Unlock()

	limiter.Resize(resizeMap)
}

// Execute runs a single tool call with security checks.
func (e *Executor) Execute(ctx context.Context, toolCall llm.ToolCall) *ExecutionResult {
	toolName := toolCall.Function.Name

	// Parse arguments
	args, err := toolCall.ParsedArguments()
	if err != nil {
		e.logger.Warn("Failed to parse tool arguments",
			"tool", toolName,
			"error", err,
		)
		return &ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      fmt.Sprintf("invalid JSON in tool arguments: %v", err),
		}
	}

	// DM-2 (UAC 2026-12-27): every exit path publishes tool.execution.complete,
	// not just success/replay/cache. Denied, blocked, refused and failed calls
	// are the ledger's error context for the step timeline; funnel them through
	// one closure so the payload keys stay identical to the success path
	// (publishToolComplete supplies args_summary/result_size/error/duration_ms/
	// timestamp). Non-executed deny paths pass duration_ms=0 (honest "not
	// measured"); the toolErr path passes its measured exec duration.
	finish := func(res *ExecutionResult, durationMS int64) *ExecutionResult {
		e.publishToolComplete(toolCall.ID, toolName, res, args, durationMS)
		return res
	}

	// Snapshot the mutable executor fields ONCE per call under the lock
	// (bughunt A2-2): e.security is written by SetSecurityChecker (per-
	// session fence clone swap) and was previously read bare both at the
	// fail-closed nil-check below and again inside checkPermission — a
	// data race whenever a swap landed mid-call, and worse, one call
	// could mix two different checkers. The locals thread through every
	// use in this call (same posture as the e.agentID snapshot in
	// checkPermission). The cache field is only set at construction, but
	// it rides the same snapshot so the read sites stay uniform.
	e.mu.RLock()
	securityChecker := e.security
	cache := e.cache
	registry := e.registry
	e.mu.RUnlock()

	// dynamic-tools §6 row 4 HARD gate (bughunt agent-core F-1): the plan
	// rides the turn context, and when an ENFORCING (search/predicted)
	// plan is armed, a tool that is known to the registry but NOT active
	// in this episode is refused BEFORE execution — with the actionable
	// recovery directive. Before this fix the branch sat inside
	// `if tool == nil`, where it was unreachable (the executor holds the
	// same registry knownNames came from), so the promotion protocol was
	// advisory-only. Flag off / full / indexed modes carry no enforcing
	// plan: byte-identical legacy.
	if plan := exposurePlanFromContext(ctx); plan.Enforcing() &&
		plan.IsKnown(toolName) && !plan.IsActive(toolName) {
		e.logger.Warn("Known tool not active in this episode; refusing execution",
			"agent", e.agentID, "tool", toolName)
		return finish(&ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      fmt.Sprintf("tool %q is not active in this episode; call tool_view{%q} first", toolName, toolName),
		}, 0)
	}

	if registry == nil {
		return finish(&ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      "tool registry not configured",
		}, 0)
	}

	tool := registry.Get(toolName)

	// dsh parity (tree 20261224-dsh-autoparity 02/03): a delegated
	// subagent cannot use scheduled tasks. CATEGORY-keyed, so
	// schedule_update/schedule_history and any future scheduling tool are
	// covered without touching the provider (the doc's census includes
	// job_start/job_status/job_stop — all 13 share the category, verified
	// against the builtin Category() sites). Refusal happens BEFORE the
	// permission check and any execution side effect; the token is frozen
	// wire vocabulary (master F6). Parent/top-level turns carry no depth
	// stamp: the block is unreachable for them, byte-identical behavior.
	// Composes with the C6 posture gate below: identity refusal beats
	// posture refusal (leaf 03/02's Notes adjudication).
	if schedulingRefusedForDelegated(ctx, tool) {
		e.logger.Warn("Scheduling tool refused for delegated agent",
			"agent", e.agentID, "tool", toolName)
		e.logPermissionDecision(ctx, security.CheckResult{
			Allowed:    false,
			RuleSource: "delegation_guard",
			Reason:     "scheduled tasks are a parent-session capability",
		}, actionNameForTool(toolName), toolName, e.agentID, args)
		return finish(&ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error: fmt.Sprintf("tool %q is not_available_for_delegated_agents: "+
				"scheduled tasks are a parent-session capability", toolName),
		}, 0)
	}

	if tool == nil {
		// dynamic-tools leaf 06 (design §6 row 4): the known-but-inactive
		// case is refused BEFORE this lookup by the hard execution gate in
		// Execute (bughunt agent-core F-1), so reaching here with a plan
		// that KNOWS this name means the registry itself no longer serves
		// it (post-arm drift: MCP disconnect, skill-filter swap). The
		// row-4 recovery directive would be misleading in that case - the
		// tool genuinely vanished - so it falls through to the group-gate
		// / legacy unknown-tool errors below. A nil plan (flag off) never
		// took the gate and lands here on a plain unknown name, exactly
		// as before: byte-identical legacy.

		// Group gate on the unknown-tool path (agent-groups leaf 04 T3,
		// F7): a grouped agent calling a tool the dispatch intersection
		// removed must get the group_deny verdict (with its C2 decision
		// line), not the bare unknown-tool error — the call still
		// attempted the parent registry's tool, and the audit surface
		// must say WHY it was refused. `action` here maps the tool name
		// for the audit line only.
		actionName, mapped := ToolActionMap[toolName]
		if !mapped {
			actionName = toolName
		}
		if denied := e.groupDenyVerdict(toolName); denied != nil {
			e.logPermissionDecision(ctx, *denied, actionName, toolName, e.agentID, args)
			return finish(&ExecutionResult{
				ToolCallID: toolCall.ID,
				Success:    false,
				Error:      fmt.Sprintf("permission denied: %s", denied.Reason),
			}, 0)
		}
		e.logger.Warn("Unknown tool requested", "tool", toolName)
		return finish(&ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			Error:      fmt.Sprintf("unknown tool: %s", toolName),
		}, 0)
	}

	// Security check - FAIL CLOSED: require security to be configured
	if securityChecker == nil {
		// Fail-closed: security not configured, block all tool execution except safe introspection
		allowedSafeTools := map[string]bool{
			ToolPlatformStatus:   true,
			ToolPlatformAgents:   true,
			ToolPlatformTools:    true,
			ToolMemorySearch:     true,
			ToolMemoryGetContext: true,
			"project_info":       true,
		}
		if !allowedSafeTools[toolName] {
			e.logger.Error("Tool execution blocked: security not configured (fail-closed)",
				"agent", e.agentID,
				"tool", toolName,
			)
			return finish(&ExecutionResult{
				ToolCallID: toolCall.ID,
				Success:    false,
				Error:      "security system not configured - tool execution blocked by fail-closed policy",
			}, 0)
		}
	} else {
		result := e.checkPermission(ctx, toolName, args, securityChecker)
		// #304: operator-approved dispatch (tool_calls.confirm approve
		// path). The stamp is produced ONLY by ExecuteApproved — the
		// approval already happened, so the confirm/deny verdict does
		// not re-run. The stamp never reaches a live model turn (the
		// only producer is this package's approve path), so a model
		// call can never smuggle itself past the gate.
		if confirmBypassFromContext(ctx) {
			e.logger.Info("Tool call dispatched on operator approval",
				"agent", e.agentID,
				"tool", toolName,
			)
			// The approval already happened: override the checker's
			// confirm-class verdict entirely (Allowed was false).
			result.Allowed = true
			result.NeedsConfirm = false
		} else {
			// NeedsConfirm is NOT a deny. The confirmation_gate
			// verdict marks the call as confirm-class; with a sink
			// wired (and the tool not auto-passed) the call PARKS as
			// an operator-confirmable pending call instead of taking
			// the deny path below. This branch MUST precede
			// !result.Allowed: NeedsConfirm implies Allowed=false, so
			// the deny arm would shadow it (the exact
			// unreachability #304 documented).
			// handleConfirmPark returns nil ONLY for the auto-pass
			// shape — the call proceeds to normal execution below
			// (the deny arm is explicitly bypassed for that one
			// verdict).
			if result.NeedsConfirm {
				if parked := e.handleConfirmPark(ctx, toolCall, toolName, args, result); parked != nil {
					return finish(parked, 0)
				}
				// Auto-pass: force the allow so the deny arm below
				// cannot re-deny a verdict the operator policy just
				// exempted. The check result keeps its NeedsConfirm
				// stamp for the audit log; only the gate outcome is
				// overridden.
				result.Allowed = true
			}
		}
		// C6 unattended posture gate (leaf 03-unattended-perms/02): the ONE
		// dispatch gate, extended (D7) — placed after checkPermission's
		// NeedsConfirm handling and immediately BEFORE the !Allowed deny
		// return (the leaf doc's pinned placement: a posture refusal wins
		// the vocabulary over a coincident base-rule deny), before any
		// execution side effect. posture absent / Source != "scheduler" /
		// permission ""|full => nil: every interactive turn is byte-
		// identical.
		if p, ok := tools.UnattendedPostureFromContext(ctx); ok {
			if denied := e.checkUnattendedPosture(ctx, p, toolName, args); denied != nil {
				denied.ToolCallID = toolCall.ID
				// Auditability parity with the "Tool blocked by security"
				// deny: name the tool and the frozen reason.
				e.logger.Warn("Tool blocked by unattended posture",
					"agent", e.agentID,
					"tool", toolName,
					"reason", denied.Error,
					"permission", p.Permission,
					"job", p.JobID,
				)
				return finish(denied, 0)
			}
		}

		if !result.Allowed {
			// Include the path (and args) in the deny log: an opaque deny
			// reason cost a full e2e debugging run (2026-09-10) because the
			// checked path form (relative Abs-ed against daemon PWD) was
			// invisible next to the reason string.
			e.logger.Info("Tool blocked by security",
				"agent", e.agentID,
				"tool", toolName,
				"reason", result.Reason,
				"risk", result.EffectiveRisk.String(),
				// H9 class: lsp_*/ast_* tools carry the path under file_path;
				// log whichever key the call actually used.
				"path", firstNonEmptyArg(args, "path", "file_path"),
				"args_summary", summarizeArgs(args),
			)
			return finish(&ExecutionResult{
				ToolCallID: toolCall.ID,
				Success:    false,
				Error:      fmt.Sprintf("permission denied: %s", result.Reason),
			}, 0)
		}

		// Unreachable: handleConfirmPark already returned for every
		// NeedsConfirm shape (park result, auto-pass fall-through,
		// hard-deny). Kept as a defensive fallback only.
	}

	// Tool-call idempotency (issue #298 first slice, tools.idempotency.enabled).
	// Consulted AFTER every authorization gate (same placement rule as the
	// result cache below: a replay must never bypass authorization) and
	// BEFORE the cache lookup. Nil layer = flag off = byte-identical
	// legacy. Only the protected first-slice tools (file_write,
	// reply_to_user) reach the store; a completed prior returns the
	// RECORDED outcome marked idempotent_replay without re-executing, and
	// an in-flight row inside the lease window refuses re-execution.
	var idemKey string
	if e.idempotency != nil && IdempotentToolNames[toolName] {
		idemScope := ""
		if e.idempotency.scopeNow != nil {
			idemScope = e.idempotency.scopeNow()
		}
		out := e.idempotency.beginKey(ctx, toolName, idemScope, IdempotencyKey(toolName, idemScope, args))
		if out.replay != nil {
			out.replay.ToolCallID = toolCall.ID
			e.logger.Info("Idempotent replay of prior tool result",
				"agent", e.agentID,
				"tool", toolName,
			)
			return finish(out.replay, 0)
		}
		idemKey = out.key
	}

	// Result-cache lookup (agent.cache.enabled, opt-in, default off).
	// bughunt A2-5: this block USED to sit at the very top of Execute,
	// before the exposure-plan hard gate, the group gate, and
	// checkPermission — a poisoned/earlier cache entry let a tool that
	// the agent is NOT allowed to call return a success verdict without
	// ever touching a permission check. The read now runs only after
	// every gate the miss path runs (fail-closed security check,
	// exposure plan gate, registry lookup, permission/group gate above),
	// so a cache hit can never bypass authorization.
	if cache != nil {
		if cachedResult, hit := cache.Get(toolName, args); hit {
			e.logger.Debug("Tool result cache hit",
				"agent", e.agentID,
				"tool", toolName,
			)
			// Emit synthetic cache-hit progress event
			e.publishToolProgress(ctx, toolCall.ID, toolName, tools.ProgressUpdate{
				Message:    "cache hit",
				Percent:    100,
				ToolCallID: toolCall.ID,
			})
			cachedExecResult := &ExecutionResult{
				ToolCallID: toolCall.ID,
				Success:    true,
				Result:     cachedResult,
				Cached:     true,
			}
			return finish(cachedExecResult, 0)
		}
	}

	// Execute the tool
	e.logger.Info("Executing tool",
		"agent", e.agentID,
		"tool", toolName,
		"args_summary", summarizeArgs(args),
	)

	// Execute with retry on retryable errors. Only the actual tool execution
	// call is retried — all earlier exit paths (cache hit, unknown tool,
	// permission denied, security block) are deterministic failures that
	// bypass this code entirely.
	retryConfig := e.getRetryConfigForTool(toolName)
	execStart := time.Now()
	toolResult, toolErr := e.executeToolWithRetry(ctx, tool, retryConfig, toolCall.ID, toolName, args, registry)
	execDurationMS := time.Since(execStart).Milliseconds()
	if toolErr != nil {
		e.logger.Error("Tool execution failed",
			"agent", e.agentID,
			"tool", toolName,
			"error", toolErr,
		)
		res := &ExecutionResult{
			ToolCallID: toolCall.ID,
			Success:    false,
			// A failure surfaced by the tool itself: this is exactly the
			// evidence the repeat-error breaker keys on (a repeated
			// "tool execution failed: X" means the input is doomed).
			// A declared-budget timeout is NOT one: it is the tool's
			// cooperative timer expiring, not evidence the input is
			// doomed — it must never trip the breaker (contract B1).
			IsBreakableRepeat: !isToolTimeoutErr(toolErr),
			Error:             fmt.Sprintf("tool execution failed: %v", toolErr),
		}
		if isToolTimeoutErr(toolErr) {
			res.ErrCode = toolTimeoutErrCode
		}
		// Idempotency: a FAILED execution records nothing — the claim row
		// stays result-less, and the next identical call re-executes after
		// the lease window (retry semantics preserved, issue #298).
		if idemKey != "" {
			e.idempotency.abandon(ctx, idemKey, toolName)
		}
		return finish(res, execDurationMS)
	}

	// Extract evidence from ToolResult if present
	var evidence []models.Evidence
	var terminate bool
	var label taint.TaintLabel
	// execSuccess / execErr carry the tool's OWN verdict when it reports
	// failure through ToolResult{Success:false, Error:...} instead of a
	// non-nil Go error (file_edit's stale-anchor rejection is this shape).
	// They default to success so the pre-existing envelope is unchanged for
	// tools that never set the flag.
	execSuccess := true
	var execErr string
	var resultErrCode string
	// executeToolWithRetry dispatches tool.Execute DIRECTLY (registry
	// normalization at Registry.Execute never runs on this path), so file
	// tools that return value-type ToolResult arrive here unboxed. Accept
	// BOTH shapes or their Evidence/Terminate/TaintLabel is silently
	// dropped and the evidence-review gate fail-closes every file step
	// even when the write succeeded (usability acceptance run 3, 07-bench).
	tr, ok := toolResult.(*tools.ToolResult)
	if !ok && toolResult != nil {
		if v, vok := toolResult.(tools.ToolResult); vok {
			tr = &v
			ok = true
		}
	}
	if ok && tr != nil {
		if len(tr.Evidence) > 0 {
			evidence = tr.Evidence
			e.logger.Debug("Tool produced evidence",
				"agent", e.agentID,
				"tool", toolName,
				"evidence_count", len(evidence),
			)
		}
		// Check ToolResult-level Terminate flag
		if tr.Terminate {
			terminate = true
		}
		// Propagate the taint label so downstream policy checks apply.
		label = tr.TaintLabel
		// Honor the tool's OWN failure verdict. A tool can report failure
		// via ToolResult{Success:false, Error:...} while returning a nil
		// Go error (file_edit's stale-anchor rejection is this shape).
		// Dropping tr.Error here and hardcoding Success:true below
		// fabricated success at the envelope: the model received
		// {"success":true} with no error text (tools-filesystem-03 RED;
		// introduced when value-type unwrapping landed -- pre-unwrap, the
		// raw struct leaked into Result and the verdict survived by luck).
		if !tr.Success {
			execSuccess = false
			execErr = tr.Error
			if tr.ErrCode != "" {
				resultErrCode = tr.ErrCode
			}
		}
		// Use the actual result from ToolResult
		toolResult = tr.Result
	}

	// Check TerminatingTool interface for per-call terminate hint
	if tt, ok := tool.(tools.TerminatingTool); ok {
		if tt.TerminateHint(args) {
			terminate = true
		}
	}

	// Store in cache after successful execution (cache the result, not evidence)
	if cache != nil && execSuccess {
		cache.Put(toolName, args, toolResult)
		e.logger.Debug("Cached tool result",
			"agent", e.agentID,
			"tool", toolName,
		)
	}

	result := &ExecutionResult{
		ToolCallID: toolCall.ID,
		Success:    execSuccess,
		Result:     toolResult,
		Error:      execErr,
		Cached:     false, // Fresh result, not from cache
		Evidence:   evidence,
		Terminate:  terminate,
		TaintLabel: label,
	}
	if execErr != "" {
		// A tool-internal failure (nil Go error, ToolResult{Success:false}).
		// Flag it breakable-repeat like the toolErr path so a repeated bad
		// input trips the repeat-error breaker instead of looping. Carry the
		// tool's machine-readable class through to the envelope too.
		result.IsBreakableRepeat = true
		result.ErrCode = resultErrCode
		// Idempotency: a failed verdict records NOTHING (abandon the
		// claim) — the next identical call re-executes after the lease.
		if idemKey != "" {
			e.idempotency.abandon(ctx, idemKey, toolName)
		}
	} else if idemKey != "" {
		// Idempotency: record the successful outcome so any retried
		// identical call replays it without re-executing (issue #298).
		e.idempotency.complete(ctx, idemKey, toolName, result)
	}

	// Publish tool.execution.complete event after successful execution
	e.publishToolComplete(toolCall.ID, toolName, result, args, execDurationMS)

	return result
}

// firstNonEmptyArg returns the first of the named string args that is
// non-empty (used by the deny log to surface path-or-file_path, H9 class).
func firstNonEmptyArg(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := args[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// toolTimeoutErrCode is the machine-readable ErrCode stamped on the
// structured result substituted when a tool's declared TimeoutMs budget
// expires (contract B1). Deliberately NOT the generic ErrCodeTimeout
// ("timeout"): the dsh timeout-policy guard owns a stable, distinct code so
// the model-facing envelope is classifiable without string matching.
const toolTimeoutErrCode = "TOOL_TIMEOUT"

// isToolTimeoutErr reports whether err is the structured tool-timeout error
// the executor substitutes when a declared TimeoutMs budget expires.
func isToolTimeoutErr(err error) bool { return errors.Is(err, tools.ErrToolTimeout) }

// executeToolWithRetry runs a single tool's execution with exponential backoff
// retry on retryable errors. Non-retryable errors and successes return
// immediately. Streaming tools use their streaming path when the bus is
// available.
func (e *Executor) executeToolWithRetry(ctx context.Context, tool tools.Tool, config BackoffConfig, toolCallID, toolName string, args map[string]any, registry ToolRegistry) (any, error) {
	// Registry-level boundary gate (tool-boundary-hardening leaf 01; live
	// e2e 2026-09-19): the executor is the LIVE tool path — it calls
	// tool.Execute directly, never tools.Registry.Execute, so the gate must
	// run here. A declared-Required arg that is missing/empty/ill-typed is
	// rejected BEFORE the tool runs (the 45x task_create{} e2e loop).
	if err := tools.ValidateToolArgs(tool, args); err != nil {
		e.logger.Warn("tool arguments failed schema validation",
			"tool", toolName,
			"error", err,
		)
		return nil, err
	}
	// Tool-registry context seam (token-efficiency branch 02 leaf 02):
	// inject the executor's (already-filtered) registry into the tool
	// context so tools that need it — codemode builds its sandbox bridges
	// strictly from this filtered set, never widening the agent's scope —
	// can read it via ToolRegistryFromContext.
	ctx = ContextWithToolRegistry(ctx, registry)

	// Registry-owned retry lane (mission-control-foundation leaf 08 / C5):
	// when the executor's registry resolves to a retry-owning executor
	// (the production *tools.Registry, directly or through
	// FilteredToolRegistry) AND the tool name has an EXPLICIT entry in the
	// registry retry policy table, non-streaming dispatch routes through
	// Registry.ExecuteWithRetry — the single retry-ownership point.
	//
	// Retry-ownership boundary (exactly one owner per call — T2):
	//   - Lane: policy-covered name + non-streaming tool (or no bus).
	//     Total attempts == policy MaxRetries+1, never policy x loop.
	//     Retryable=false policy tools (task_create/task_update, and the
	//     "default" class reached only via HasRetryPolicy) execute exactly
	//     once — behaviorally identical to the pre-leaf single dispatch.
	//   - Legacy loop: streaming tools with a bus (progress-callback
	//     dispatch: file_read/file_write/shell/web_fetch builtins),
	//     placeholder/test registries, and names absent from the policy
	//     table. The executor backoff loop stays the sole owner there.
	//
	// Gate semantics are preserved, not doubled: Registry.Execute runs the
	// armed ExecGate BeforeExecute/AfterExecute per attempt (the registry's
	// own audited-execution shape, which this lane inherits), so the
	// bracket below is SKIPPED for lane calls. A gate block surfaces as a
	// typed
	// ErrCodeGateBlocked/ErrCodeInvalidArgs *ToolResult envelope; the
	// caller already understands that shape (tr.Success/tr.ErrCode).
	if owner, ok := registryRetryOwner(registry); ok && tools.HasRetryPolicy(toolName) {
		if _, streams := tool.(tools.StreamingTool); !streams || e.bus == nil {
			return e.executeViaRegistryRetry(ctx, owner, tool, toolName, args)
		}
	}

	// Centralized execution gate bracket (tool-provider-seam leaf 05 finding,
	// 2026-10-31): a gate armed on the production *tools.Registry is dead on
	// this path unless the executor brackets the body with
	// GateCheck/GateComplete (G1 security scan per category, G2 audit-chain
	// emission, G3 effects reservation, G4 posture). The probe is an optional
	// capability so placeholder test registries keep the legacy path; a nil
	// gate inside the registry makes both methods no-ops regardless.
	gated, _ := registry.(GatedExecutionRegistry)
	if gated != nil {
		if err := gated.GateCheck(ctx, toolName, tool, args); err != nil {
			e.logger.Warn("tool execution blocked by gate",
				"agent", e.agentID,
				"tool", toolName,
				"reason", err,
			)
			return nil, fmt.Errorf("%w: %w", ErrGateBlocked, err)
		}
	}
	backoff := NewBackoff(config)
	var lastErr error

	// Cooperative per-tool timeout (dsh convergence leaf 01-tool-timeout,
	// contract B1): a tool that declares a budget (TimeoutMs() > 0) gets a
	// context deadline around its dispatch. The deadline bounds the WHOLE
	// retry loop, not each attempt, so a retry storm cannot outlive the
	// declared budget. Zero budget = delegate unchanged (the upstream ctx
	// passes through unadorned, no derived deadline).
	execCtx := ctx
	timeoutBudget := time.Duration(0)
	if t, ok := tool.(interface{ TimeoutMs() time.Duration }); ok {
		if d := t.TimeoutMs(); d > 0 {
			timeoutBudget = d
			var cancel context.CancelFunc
			execCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}
	// Group network class (issue 71): stamp the resolved class onto the
	// tool context before launch. Empty stays unrestricted (legacy).
	// Read under the executor lock; do not hold it across Execute.
	e.mu.RLock()
	netClass := ""
	if e.groupResolution != nil {
		netClass = e.groupResolution.NetworkClass
	}
	e.mu.RUnlock()
	if netClass != "" {
		execCtx = tools.ContextWithNetworkClass(execCtx, netClass)
	}
	// dispatchToolBody runs one attempt (streaming when available) under the
	// derived deadline and substitutes the structured TOOL_TIMEOUT error ONLY
	// when THIS tool's own timer fired — turn-level cancellation from the
	// upstream ctx is never masked (T5).
	dispatchToolBody := func() (any, error) {
		var toolResult any
		var toolErr error
		if st, ok := tool.(tools.StreamingTool); ok && e.bus != nil {
			toolResult, toolErr = st.ExecuteStreaming(execCtx, args, func(pu tools.ProgressUpdate) {
				pu.ToolCallID = toolCallID
				e.publishToolProgress(execCtx, toolCallID, toolName, pu)
			})
		} else {
			toolResult, toolErr = tool.Execute(execCtx, args)
		}
		if toolErr == nil {
			return toolResult, nil
		}
		// A cooperative tool honoring its deadline surfaces ctx.Err()
		// itself (or a wrapper around it). Substitute the structured
		// timeout error only when the DERIVED timer expired — i.e. the
		// upstream ctx is still alive while the derived one is done with
		// DeadlineExceeded. An upstream cancellation (or any other error)
		// propagates verbatim.
		if timeoutBudget > 0 &&
			errors.Is(toolErr, context.DeadlineExceeded) &&
			!errors.Is(toolErr, tools.ErrToolTimeout) &&
			ctx.Err() == nil {
			return nil, fmt.Errorf("%w after %s", tools.ErrToolTimeout, timeoutBudget)
		}
		return toolResult, toolErr
	}

	for {
		// Check context before attempting.
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, err
		}

		toolResult, toolErr := dispatchToolBody()

		// AfterExecute observes every body outcome (success, tool error
		// result, Go error) - the audit tier behind the gate records the
		// execution whether or not it succeeded. Fired inside the retry
		// loop: each attempt is one audited execution.
		if gated != nil {
			gated.GateComplete(ctx, toolName, tool, args, toolResult, toolErr)
		}

		if toolErr == nil {
			return toolResult, nil
		}

		lastErr = toolErr

		// Only retry if the error is classified as retryable.
		// Declared-budget expiry is TERMINAL (contract B1): the derived
		// deadline on execCtx bounds the WHOLE retry loop, so a retry after
		// it fires re-dispatches against an already-expired context and is
		// guaranteed to fail while still paying the full backoff schedule
		// (issue #271: the default preset burned 10 attempts / ~3 minutes
		// per timed-out call, and a zero-value config hot-spun). The
		// structured TOOL_TIMEOUT envelope is already a one-shot outcome —
		// IsBreakableRepeat is false for it — and errcls.IsRetryable only
		// says the timeout CLASS is retryable on the LLM/network lanes,
		// where each attempt derives a FRESH deadline. Never here.
		if !IsRetryable(toolErr) {
			return nil, toolErr
		}
		if isToolTimeoutErr(toolErr) || (timeoutBudget > 0 && execCtx.Err() != nil) {
			e.logger.Debug("Tool timed out; not retrying (declared budget already expired)",
				"agent", e.agentID,
				"tool", toolName,
				"budget", timeoutBudget,
			)
			return nil, toolErr
		}

		e.logger.Debug("Tool execution failed (retryable), will retry",
			"agent", e.agentID,
			"tool", toolName,
			"error", toolErr,
		)

		// Honor Retry-After hint if present, otherwise use backoff.
		// Both waits ride execCtx, not the upstream ctx: the declared
		// budget (when armed) also bounds the WAIT, so a retry can never
		// sleep past the deadline that would let it dispatch (B1).
		if retryAfter := GetRetryAfter(toolErr); retryAfter > 0 {
			if e.retryMetrics != nil {
				e.retryMetrics.RecordRetry("tool", toolErr, retryAfter)
			}
			select {
			case <-execCtx.Done():
				return nil, lastErr
			case <-time.After(retryAfter):
			}
		} else {
			if e.retryMetrics != nil {
				e.retryMetrics.RecordRetry("tool", toolErr, 0)
			}
			if !backoff.Sleep(execCtx) {
				// Context cancelled or max attempts exhausted.
				return nil, lastErr
			}
		}
	}
}

// RetryOwningRegistry is the OPTIONAL capability the executor probes for
// when deciding whether a tool call can route through the registry-owned
// retry lane (mission-control-foundation leaf 08 / C5). The production
// *tools.Registry satisfies it via ExecuteWithRetry; placeholder/test
// registries do not and keep the executor-loop path unchanged.
type RetryOwningRegistry interface {
	ExecuteWithRetry(ctx context.Context, name string, args map[string]any) (*tools.ToolResult, error)
}

// registryRetryOwner resolves the retry-owning executor behind the loop's
// registry view. A direct *tools.Registry answers for itself;
// FilteredToolRegistry (agent-layer allowlist view over the shared parent)
// resolves through to its parent. denyAll filtered views never reach this
// code (their Get returns nil upstream), but the guard keeps the seam
// fail-closed. Any other registry shape (placeholder, depth/gated test
// registries) reports no owner and stays on the legacy executor-loop path.
func registryRetryOwner(registry ToolRegistry) (RetryOwningRegistry, bool) {
	switch r := registry.(type) {
	case RetryOwningRegistry:
		return r, true
	case *FilteredToolRegistry:
		if r == nil || r.denyAll {
			return nil, false
		}
		if owner, ok := r.parent.(RetryOwningRegistry); ok {
			return owner, true
		}
	}
	return nil, false
}

// executeViaRegistryRetry runs one tool dispatch through the registry's
// ExecuteWithRetry — the single retry-ownership point for policy-covered
// names (leaf 08 T1/T2). The executor backoff loop is NOT entered for
// lane calls, so total attempts == registry policy max, never
// policy x loop.
//
// Contract B1 parity: the tool's declared TimeoutMs budget bounds the
// WHOLE retry sequence (deadline derived around the ExecuteWithRetry
// call, not per attempt), and the structured TOOL_TIMEOUT substitution
// fires ONLY when the derived timer expired while the upstream ctx is
// still alive — turn cancellation never gets masked.
func (e *Executor) executeViaRegistryRetry(ctx context.Context, owner RetryOwningRegistry, tool tools.Tool, toolName string, args map[string]any) (any, error) {
	deadlineCtx := ctx
	timeoutBudget := time.Duration(0)
	if t, ok := tool.(interface{ TimeoutMs() time.Duration }); ok {
		if d := t.TimeoutMs(); d > 0 {
			timeoutBudget = d
			var cancel context.CancelFunc
			deadlineCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}
	// Group network class (issue 71): same stamp the legacy dispatch
	// applies — read under RLock, never across Execute.
	e.mu.RLock()
	netClass := ""
	if e.groupResolution != nil {
		netClass = e.groupResolution.NetworkClass
	}
	e.mu.RUnlock()
	if netClass != "" {
		deadlineCtx = tools.ContextWithNetworkClass(deadlineCtx, netClass)
	}

	result, err := owner.ExecuteWithRetry(deadlineCtx, toolName, args)

	// Go errors from the registry lane are transport/cancellation shapes
	// (the registry converts tool failures to error RESULTS). Substitute
	// the structured tool-timeout error only when THIS tool's derived
	// timer fired and the upstream ctx is still alive (T5 parity with
	// dispatchToolBody).
	if err != nil {
		if timeoutBudget > 0 &&
			errors.Is(err, context.DeadlineExceeded) &&
			!errors.Is(err, tools.ErrToolTimeout) &&
			ctx.Err() == nil {
			return nil, fmt.Errorf("%w after %s", tools.ErrToolTimeout, timeoutBudget)
		}
		return nil, err
	}
	// A tool failure arrives as a *ToolResult envelope (ExecuteWithRetry
	// normalizes via NewErrorResultErr, which keeps the typed Err). Apply
	// the same timeout substitution to the carried typed error so the
	// envelope's ErrCode/IsBreakableRepeat classification upstream stays
	// identical to the legacy loop's final-outcome shape.
	if result != nil && !result.Success && timeoutBudget > 0 &&
		result.Err != nil &&
		errors.Is(result.Err, context.DeadlineExceeded) &&
		!errors.Is(result.Err, tools.ErrToolTimeout) &&
		ctx.Err() == nil {
		return nil, fmt.Errorf("%w after %s", tools.ErrToolTimeout, timeoutBudget)
	}
	return result, nil
}

// getRetryConfigForTool returns the backoff configuration appropriate for the
// given tool. Network tools get more retries with longer delays; shell tools
// get fewer retries with shorter delays; all others use the default config.
// Per-operation config overrides (from config.Agent.Retry.PerOperation) are
// consulted for "tool_web" and "tool_shell" keys.
func (e *Executor) getRetryConfigForTool(toolName string) BackoffConfig {
	// Network tools: more retries, longer delays.
	if toolName == "web_search" || toolName == "web_fetch" {
		preset := BackoffConfig{
			BaseDelay:   2 * time.Second,
			MaxDelay:    30 * time.Second,
			Multiplier:  2.0,
			Jitter:      0.3,
			MaxAttempts: 5,
		}
		return applyOverride(preset, getPerOperationOverride("tool_web"))
	}
	// Shell commands: fewer retries, shorter delays.
	if toolName == "shell" {
		preset := BackoffConfig{
			BaseDelay:   1 * time.Second,
			MaxDelay:    10 * time.Second,
			Multiplier:  1.5,
			Jitter:      0.2,
			MaxAttempts: 2,
		}
		return applyOverride(preset, getPerOperationOverride("tool_shell"))
	}
	// Default.
	return DefaultBackoffConfig()
}

// trackCombinedTaint creates a ParallelTaintTracker, records taint labels from
// successful results, and logs a warning if the combined taint is non-none.
// This is observability-only — results are not modified.
func (e *Executor) trackCombinedTaint(results []*ExecutionResult) {
	tracker := taint.NewParallelTaintTracker()
	var successfulCallIDs []string
	for _, r := range results {
		if r == nil || !r.Success {
			continue
		}
		if r.TaintLabel != taint.TaintNone && r.TaintLabel != "" {
			tracker.RecordTaint(r.ToolCallID, r.TaintLabel)
		}
		successfulCallIDs = append(successfulCallIDs, r.ToolCallID)
	}
	combinedTaint := tracker.GetCombinedTaint(successfulCallIDs)
	if combinedTaint != taint.TaintNone && combinedTaint != "" {
		e.logger.Warn("parallel execution produced combined taint",
			"taint", combinedTaint,
			"tool_calls", successfulCallIDs,
		)
	}
}

// profileForTool returns the concurrency profile for the given tool, preferring
// tool-declared safety over the static toolProfiles map. Read-only and
// concurrency-safe tools are always ProfileIOBound (high parallelism).
func (e *Executor) profileForTool(toolName string, input map[string]any) ToolConcurrencyProfile {
	e.mu.RLock()
	registry := e.registry
	e.mu.RUnlock()
	if registry != nil {
		if tool := registry.Get(toolName); tool != nil {
			if tool.IsReadOnly(input) {
				return ProfileIOBound
			}
			if tool.IsConcurrencySafe(input) {
				return ProfileIOBound
			}
		}
	}
	if profile, ok := toolProfiles[toolName]; ok {
		return profile
	}
	return ProfileIOBound
}

// ExecuteAll runs multiple tool calls with dependency-aware scheduling.
//
// Independent tool calls are executed in parallel within each wave (group);
// dependent calls are ordered across waves. The result slice preserves the
// original input order regardless of execution grouping, so callers that
// correlate results by index (e.g., executeToolCalls) continue to work
// correctly.
func (e *Executor) ExecuteAll(ctx context.Context, toolCalls []llm.ToolCall) []*ExecutionResult {
	if len(toolCalls) == 0 {
		return nil
	}
	if len(toolCalls) == 1 {
		return []*ExecutionResult{e.Execute(ctx, toolCalls[0])}
	}

	graph := e.inferDependencies(toolCalls)
	groups := graph.IndependentGroups()

	// results preserves original index order regardless of group execution order.
	results := make([]*ExecutionResult, len(toolCalls))
	// Build ID -> original index map for fast lookup.
	idToIdx := make(map[string]int, len(toolCalls))
	for i, tc := range toolCalls {
		idToIdx[tc.ID] = i
	}

	for _, group := range groups {
		// Execute this group's calls in parallel.
		groupResults := e.executeParallelGroup(ctx, group)
		// Scatter results back to their original positions.
		for j, tc := range group {
			origIdx := idToIdx[tc.ID]
			if j < len(groupResults) {
				results[origIdx] = groupResults[j]
			}
		}
		if e.shouldTerminateEarly(groupResults) {
			// Fill remaining nil slots with skipped-error results.
			for i, tc := range toolCalls {
				if results[i] == nil {
					results[i] = &ExecutionResult{
						ToolCallID: tc.ID,
						Success:    false,
						Error:      "skipped: earlier group reported a critical error",
					}
				}
			}
			// Detect cascading errors before returning early.
			detectCascadingErrors(results, graph)
			e.trackCombinedTaint(results)
			return results
		}
	}

	// Detect cascading errors: mark downstream failures that were caused by
	// upstream failures in the dependency graph.
	detectCascadingErrors(results, graph)

	// Track combined taint from parallel execution for observability.
	e.trackCombinedTaint(results)

	return results
}

// inferDependencies builds a ToolDependencyGraph for the given calls. Falls
// back to an empty graph (all calls independent) if no inferrer is configured.
func (e *Executor) inferDependencies(toolCalls []llm.ToolCall) *ToolDependencyGraph {
	// Snapshot registry under RLock for consistency with Execute().
	e.mu.RLock()
	registry := e.registry
	e.mu.RUnlock()

	e.mu.Lock()
	if e.depInferrer == nil {
		// Lazy init if registry is available; otherwise return empty graph.
		if registry == nil {
			e.mu.Unlock()
			return NewToolDependencyGraph()
		}
		e.depInferrer = NewDependencyInferrer(registry, e.logger)
	}
	inferrer := e.depInferrer
	e.mu.Unlock()

	return inferrer.InferDependencies(toolCalls)
}

// executeParallelGroup runs a group of independent tool calls in parallel.
// Concurrency is limited per-tool via the AdaptiveParallelismLimiter when
// configured; otherwise it falls back to the executor's base parallelism.
// Results are returned in the same order as the input slice so callers can
// correlate by position within the group.
func (e *Executor) executeParallelGroup(ctx context.Context, group []llm.ToolCall) []*ExecutionResult {
	if len(group) == 0 {
		return nil
	}
	if len(group) == 1 {
		return []*ExecutionResult{e.Execute(ctx, group[0])}
	}

	results := make([]*ExecutionResult, len(group))
	var wg sync.WaitGroup

	for i, tc := range group {
		wg.Add(1)
		go func(idx int, call llm.ToolCall) {
			defer wg.Done()

			if e.parallelismLimiter != nil {
				args, _ := call.ParsedArguments()
				profile := e.profileForTool(call.Function.Name, args)
				if err := e.parallelismLimiter.Acquire(ctx, profile); err != nil {
					results[idx] = &ExecutionResult{
						ToolCallID: call.ID,
						Success:    false,
						Error:      "context cancelled acquiring slot: " + err.Error(),
					}
					return
				}
				defer e.parallelismLimiter.Release(profile)
			}

			results[idx] = e.Execute(ctx, call)
		}(i, tc)
	}

	wg.Wait()
	return results
}

// shouldTerminateEarly returns true if execution should stop due to critical
// errors in the given group's results.
func (e *Executor) shouldTerminateEarly(results []*ExecutionResult) bool {
	for _, r := range results {
		if r == nil {
			continue
		}
		if !r.Success && e.isCriticalError(r.Error) {
			return true
		}
	}
	return false
}

// isCriticalError returns true for errors that should halt execution of
// subsequent dependency groups. The check is case-insensitive so that wrapped
// errors with non-standard casing (e.g. "Permission Denied") are still caught.
func (e *Executor) isCriticalError(err string) bool {
	lower := strings.ToLower(err)
	return strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "authentication failed")
}

// ExecuteSequential runs tool calls sequentially (no parallelism).
func (e *Executor) ExecuteSequential(ctx context.Context, toolCalls []llm.ToolCall) []*ExecutionResult {
	results := make([]*ExecutionResult, len(toolCalls))
	for i, tc := range toolCalls {
		select {
		case <-ctx.Done():
			results[i] = &ExecutionResult{
				ToolCallID: tc.ID,
				Success:    false,
				Error:      "context cancelled",
			}
			return results
		default:
			results[i] = e.Execute(ctx, tc)
		}
	}
	return results
}

// checkPermission checks if a tool call is permitted. checker is the
// per-call snapshot of the executor's security checker (bughunt A2-2 —
// never read e.security bare here); a nil checker falls back to a locked
// snapshot so any future caller keeps fail-closed semantics.
func (e *Executor) checkPermission(ctx context.Context, toolName string, args map[string]any, checker *security.PermissionChecker) security.CheckResult {
	if checker == nil {
		e.mu.RLock()
		checker = e.security
		e.mu.RUnlock()
	}
	// Map tool name to action category
	action, ok := ToolActionMap[toolName]
	if !ok {
		action = toolName
	}

	// Convert args to string map for security checker
	details := make(map[string]string)
	for k, v := range args {
		switch val := v.(type) {
		case string:
			details[k] = val
		default:
			if data, err := json.Marshal(val); err == nil {
				details[k] = string(data)
			}
		}
	}

	// Issue #137 mechanism-1 shape: the path the CHECKER judges must be the
	// path the TOOL writes. pkg/security.checkPathWithReason Abs-anchors
	// relative arguments against the DAEMON PROCESS CWD, while the
	// filesystem tools resolve them against the turn's session working
	// dir (internal/tools/builtin/filesystem.go resolvePath) — so on the
	// bench rig a relative "transcript-check.txt" was fenced against
	// $DAEMON_CWD (inside the rig allowlist -> allowed) and then written
	// into the session dir, or a stale-dir relative write passed while an
	// equivalent absolute path failed. The divergence is the same class as
	// the wrong-root writes in the issue transcripts, and it made the
	// decision log's attribution (deniedPath) describe a different
	// resolution than the verdict it annotated. Normalize path/file_path
	// against tools.WorkingDirFromContext before the check — byte-
	// identical whenever the arg is already absolute or no turn dir is
	// bound.
	// Bughunt 2026-11-27 H3 (tilde join bypass): a raw "~"-prefixed arg must
	// NOT be joined against the turn dir. filepath.IsAbs("~/x") is false, so
	// the naive Join produced "<turn-dir>/~/x" — the checker judged a path
	// inside the session jail while the filesystem tools (resolvePath /
	// resolvePathSecure, internal/tools/builtin/filesystem.go) expand the
	// leading "~" to os.UserHomeDir() and touch the REAL target. The blocked
	// globs (~/.ssh/*, ~/.gnupg/*) were defeated the same way: expandPathAll
	// expands "~" on the pattern side but received "<turn>/~/.ssh/id_rsa" on
	// the path side. Mirror resolvePath exactly: expand "~" FIRST, then the
	// turn-dir join for the remainder. An unresolvable home keeps the raw
	// form (the fence/globs then judge it as-is — the pre-e3a8a3e8 posture).
	wd := tools.WorkingDirFromContext(ctx)
	if wd != "" {
		for _, key := range []string{"path", "file_path"} {
			raw := details[key]
			if raw == "" {
				continue
			}
			expanded := raw
			if strings.HasPrefix(expanded, "~") {
				if home, err := os.UserHomeDir(); err == nil {
					expanded = filepath.Join(home, expanded[1:])
				} else {
					continue
				}
			}
			if !filepath.IsAbs(expanded) {
				expanded = filepath.Join(wd, expanded)
			}
			details[key] = expanded
		}
	}

	// Bughunt 2026-11-27 H2 (fence-vs-shell key mismatch): the shell tool
	// resolves its directory via resolveShellWorkingDir
	// (internal/tools/builtin/shell.go) in the precedence:
	//
	//  1. args["working_dir"] (resolvePath: "~" -> $HOME, relative -> the
	//     turn's session dir, absolute kept);
	//  2. tools.WorkingDirFromContext(ctx) — the turn's session dir;
	//  3. the tool's explicitly-configured workingDir;
	//  4. an actionable NoWorkingDirError.
	//
	// The central fence arm (pkg/security/permissions.go) reads
	// details["working_dir"], but this details map carried neither that key
	// nor the tool's "workdir" alias, so the fence always judged "." —
	// Abs'd against the DAEMON cwd — and the model-supplied working_dir
	// passed entirely unchecked. Inject the resolution the tool will
	// actually use (steps 1+2; step 3 is construction-time and unreachable
	// on the daemon's agent-path tool, step 4 errors before permission
	// checks matter) so the fence judges the SAME directory the tool runs
	// in. Byte-identical when neither source is bound (the key stays
	// absent and the arm's own "." default applies). shell() is checked
	// first because ToolActionMap maps it to shell_execute too.
	if (toolName == "shell" || action == "shell_execute") && details["working_dir"] == "" {
		resolved := ""
		if raw := details["workdir"]; raw != "" { // legacy alias key
			if strings.HasPrefix(raw, "~") {
				if home, err := os.UserHomeDir(); err == nil {
					raw = filepath.Join(home, raw[1:])
				}
			}
			if !filepath.IsAbs(raw) {
				raw = filepath.Join(wd, raw)
			}
			resolved = raw
		}
		if resolved == "" {
			resolved = wd
		}
		if resolved != "" {
			details["working_dir"] = resolved
		}
	}

	// Bughunt 2026-11-27 M4 (git_* unjudged): the git family
	// (git_commit/git_split -> shell_execute, git_validate/git_overview ->
	// file_read) executes with cmd.Dir = the tool's construction-time
	// workingDir when the call omits working_dir, and that field is ""
	// for the daemon-registered tools (components.go NewGit*Tool("")) —
	// i.e. they run in the DAEMON PROCESS CWD (cmd.Dir == "" means "use
	// the caller's dir", exec.Cmd). The central git_ arm skips exactly
	// that case ("an absent working_dir means the tool runs in its own
	// session-bound cwd" — false premise). Inject the turn's session dir
	// so the fence judges the directory the git commands actually run in,
	// mirroring what the shell arm above now does. Byte-identical when no
	// turn dir is bound (the arm's skip stays).
	if strings.HasPrefix(toolName, "git_") && details["working_dir"] == "" && wd != "" {
		details["working_dir"] = wd
	}

	// Bughunt 2026-11-27 P1 (conservative branch — creation-time fence):
	// schedule_create and cron_create persist a shell job that the
	// scheduler will later execute. The tool-side creation fence
	// (tool_schedule_create.go fenceChecker) is inert — per-tool
	// SetFenceChecker wiring was retired (agent-groups leaf 01 T3) and
	// never re-wired for the provider-registered scheduler tools — and
	// the execution-time guard's fence phase is nil in the daemon
	// (components.go builds the shared guard with a nil FenceChecker),
	// so a shell command was never path-judged anywhere. Fix the half
	// this lane owns: inject the tool-resolved working_dir into details
	// (same resolveShellWorkingDir semantics as the shell arm above) and
	// let the permissions fence stage judge schedule_create/cron_create
	// shell commands through the SAME central seam shell_execute uses.
	// The execution-time half (threading a fence into
	// scheduler.JobDependencies at internal/daemon/components.go:5347 and
	// guard construction at :5361-5366, whose fence func is nil) needs
	// internal/daemon + internal/scheduler edits and is OUT OF SCOPE for
	// this lane; documented in
	// .hermes/audits/2026-11-27-fixwave/F2-fence-shell.md.
	if (toolName == "schedule_create" || toolName == "cron_create" || toolName == "job_start") && wd != "" {
		resolved := wd // absent arg: the tool runs the job in the session dir
		if raw := details["working_dir"]; raw != "" {
			if strings.HasPrefix(raw, "~") {
				if home, err := os.UserHomeDir(); err == nil {
					raw = filepath.Join(home, raw[1:])
				}
			}
			if !filepath.IsAbs(raw) {
				raw = filepath.Join(wd, raw)
			}
			resolved = raw
		}
		details["working_dir"] = resolved
	}

	// Inject the tool name so the pre-exec checker (employee constitution
	// gate) can match against tools_allowed / tools_forbidden entries that
	// use tool names rather than action categories. The PreExecChecker
	// receives this via details["tool_name"].
	details["tool_name"] = toolName

	// Inject agent ID so the PermissionChecker can route to the
	// registered PreExecChecker (employee constitution gate). The agentID
	// is set via the WithExecutorAgentID option or the SetAgentID method.
	e.mu.RLock()
	agentID := e.agentID
	e.mu.RUnlock()
	if agentID != "" {
		details["agent_id"] = agentID
	}

	// Inject the inbound-caller stamp (plan 20261110-caller-authz §5,
	// frozen contract): when the voice turn context carries a resolved
	// caller (callerid.With at the daemon's per-turn stamp site), add the
	// two PRESENCE-ONLY keys that the employee PreExecChecker's step-1c
	// caller gate reads. Values are strconv.FormatBool — Number/Name never
	// reach this map (details flows into prompts/logs; display-surface
	// redaction is issue #126). No stamp = non-voice turn: the keys are
	// absent and step 1c stays inert.
	if info, ok := callerid.From(ctx); ok {
		details["caller_approved"] = strconv.FormatBool(info.Approved)
		details["caller_known"] = strconv.FormatBool(info.Known)
	}

	// Inject the current turn's token count so the employee constitution's
	// MaxTokensPerTurn cap guard (internal/employee/enforcement.go) can
	// enforce the cap. Presence-only: a provider that is unset or returns
	// 0 leaves the key absent, so the guard stays inert exactly as before
	// (zero = no cap check).
	e.mu.RLock()
	ttFn := e.turnTokensProvider
	e.mu.RUnlock()
	if ttFn != nil {
		if v := ttFn(); v > 0 {
			details["turn_tokens"] = strconv.Itoa(v)
		}
	}

	result := checker.CheckPermission(action, details)
	result = e.applyGroupGate(result, action, toolName)
	e.logPermissionDecision(ctx, result, action, toolName, agentID, args)
	return result
}

// deniedPath resolves the path a permission decision was made about, for the
// decision log (issue #137, audit half). A relative path resolves against the
// turn's working dir (tools.WorkingDirFromContext, injected by
// AgentLoop.executeToolCalls); an absolute path resolves to itself. Returns ""
// when the call carries no path argument — a non-path decision logs no
// path/workdir pair (the frozen C2 key set stays exact).
func (e *Executor) deniedPath(args map[string]any, workdir string) string {
	raw, ok := args["path"].(string)
	if !ok || raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	if workdir == "" {
		return ""
	}
	return filepath.Join(workdir, raw)
}

// groupDenyVerdict returns the group_deny verdict for a tool call a
// managed subject attempted (used both in checkPermission's gate and on
// the unknown-tool path — where the dispatch intersection already removed
// the tool but the model still called it). nil = no group deny (unmanaged,
// or the tool sits inside the ceiling). Mirrors applyGroupGate's rules.
func (e *Executor) groupDenyVerdict(toolName string) *security.CheckResult {
	e.mu.RLock()
	res := e.groupResolution
	e.mu.RUnlock()
	if res == nil || !res.Managed {
		return nil
	}
	canon := CanonicalToolName(toolName)
	for _, d := range res.DeniedTools {
		if d == canon || d == toolName {
			return &security.CheckResult{
				Allowed:    false,
				Reason:     fmt.Sprintf("tool %q denied by group policy", toolName),
				RuleSource: "group_deny",
			}
		}
	}
	if !slices.Contains(res.AllowedTools, canon) && !slices.Contains(res.AllowedTools, toolName) {
		return &security.CheckResult{
			Allowed:    false,
			Reason:     fmt.Sprintf("tool %q not allowed by group policy", toolName),
			RuleSource: "group_deny",
		}
	}
	return nil
}

// applyGroupGate is the call-time group policy gate (agent-groups leaf 04
// T3, precedence C3/FROZEN): employee checker first (it already ran inside
// CheckPermission — a registered PreExecChecker's verdict above wins),
// THEN the loop's group resolution record (deny => group_deny; an allowed
// tool NOT in the record's allowlist => group_deny too — the managed
// allowlist is the ceiling), and an allowed tool inside the allowlist is
// stamped group_allow. An unmanaged record (nil) skips the gate entirely —
// today's behavior byte-identical (D7). The gate runs at the executor
// AFTER the base permission pipeline: a base-pipeline deny (financial,
// fence, backstop, confirmation) keeps ITS rule source; the group gate can
// only ever narrow.
//
// The parent-registry bypass (a tool call that never went through the
// filtered dispatch registry) is caught HERE: a denied tool named in the
// record's DeniedTools short-circuits even though GetDefinitions never
// offered it.
func (e *Executor) applyGroupGate(result security.CheckResult, action, toolName string) security.CheckResult {
	e.mu.RLock()
	res := e.groupResolution
	e.mu.RUnlock()
	if res == nil || !res.Managed {
		// Unmanaged: legacy skip (D7) — the base verdict stands.
		return result
	}
	if !result.Allowed {
		// The base pipeline already denied (fence, financial,
		// backstop, confirmation...): keep its rule source.
		return result
	}

	// canonical name: the record is normalized with the same vocabulary
	// the registry grants use (CanonicalToolName at resolve time), so
	// the lookup uses the canonical form of the tool name.
	canon := CanonicalToolName(toolName)
	for _, d := range res.DeniedTools {
		if d == canon || d == toolName {
			return security.CheckResult{
				Allowed:    false,
				Reason:     fmt.Sprintf("tool %q denied by group policy", toolName),
				RuleSource: "group_deny",
			}
		}
	}
	// Managed allowlist is the ceiling (D8: an empty allowlist denies
	// everything). Baseline platform/task tools stay reachable — they are
	// the spec's BaselineTools, present in every agent's grant set the
	// record was intersected against.
	if !slices.Contains(res.AllowedTools, canon) && !slices.Contains(res.AllowedTools, toolName) {
		return security.CheckResult{
			Allowed:    false,
			Reason:     fmt.Sprintf("tool %q not allowed by group policy", toolName),
			RuleSource: "group_deny",
		}
	}
	// Allowed inside the group ceiling: stamp the group rule source.
	return security.CheckResult{
		Allowed:       true,
		Reason:        result.Reason,
		RuleSource:    "group_allow",
		EffectiveRisk: result.EffectiveRisk,
	}
}

// logPermissionDecision emits the C2 decision-audit line (agent-groups
// branch-01 leaf 02) for one permission verdict. Shape (frozen):
//
//	msg="tool permission decision"
//	keys: decision, action, tool, agent, groups, rule_source, risk, reason
//
// Issue #137 adds the attribution pair when the decision is about a
// filesystem path: `path` (the resolved path the checker judged) and
// `workdir` (the turn's working dir it resolved against) — the rig's
// unattributable WARN said only "Path does not match any allowed path
// pattern" and never which path or which dir. Non-path decisions keep the
// frozen key set byte-identical (no path/workdir keys).
//
// Denies log at WARN, allows at DEBUG under the default "deny-warn"
// level; "all" logs every decision at INFO; "off" suppresses entirely.
// Kept at the EXECUTOR seam — pkg/security stays pure (no logging). The
// groups key carries the loop's group memberships (agent-groups leaf 04:
// the loop's resolution record supplies the subject's groups; "-" when
// ungrouped/unmanaged). No lock is held here.
func (e *Executor) logPermissionDecision(ctx context.Context, result security.CheckResult, action, toolName, agentID string, args map[string]any) {
	e.mu.RLock()
	level := e.decisionLogLevel
	e.mu.RUnlock()

	if level == DecisionLogLevelOff {
		return
	}

	decision := "deny"
	if result.Allowed {
		decision = "allow"
	}

	groupsList := "-"
	if res := e.GroupResolution(); res != nil && res.Managed && len(res.Groups) > 0 {
		groupsList = strings.Join(res.Groups, ",")
	}

	attrs := []any{
		"decision", decision,
		"action", action,
		"tool", toolName,
		"agent", agentID,
		"groups", groupsList,
		"rule_source", result.RuleSource,
		"risk", result.EffectiveRisk.String(),
		"reason", result.Reason,
	}

	// Attribution pair (issue #137): the resolved path and the working dir
	// it resolved against. Absent for non-path decisions.
	if wd := tools.WorkingDirFromContext(ctx); wd != "" {
		if p := e.deniedPath(args, wd); p != "" {
			attrs = append(attrs, "path", p, "workdir", wd)
		}
	}

	switch {
	case level == DecisionLogLevelAll:
		e.logger.Info("tool permission decision", attrs...)
	case !result.Allowed:
		e.logger.Warn("tool permission decision", attrs...)
	default:
		e.logger.Debug("tool permission decision", attrs...)
	}
}

// summarizeArgs returns a truncated string representation of arguments for logging.
func summarizeArgs(args map[string]any) string {
	const maxLen = 200

	data, err := json.Marshal(args)
	if err != nil {
		return "(failed to serialize)"
	}

	s := string(data)
	if len(s) <= maxLen {
		return s
	}
	// UAC DM-11: back the byte cut up to a rune boundary before slicing so a
	// multi-byte rune (non-ASCII path/command args) is never split — the old
	// s[:maxLen] produced invalid UTF-8 that JSON-encoded into U+FFFD in the
	// persisted args_summary. json.Marshal output is valid UTF-8, so backing
	// up to a rune start yields a valid prefix; ASCII args are unchanged
	// (s[maxLen] is always a rune start there).
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// ResultsToChatMessages converts execution results to chat messages.
func ResultsToChatMessages(results []*ExecutionResult) []llm.ChatMessage {
	messages := make([]llm.ChatMessage, len(results))
	for i, r := range results {
		messages[i] = r.ToChatMessage()
	}
	return messages
}

// publishToolProgress emits a tool execution progress event on the bus.
func (e *Executor) publishToolProgress(_ context.Context, toolCallID, toolName string, pu tools.ProgressUpdate) {
	if e.bus == nil {
		return
	}
	payload := map[string]any{
		"tool_call_id": toolCallID,
		"tool_name":    toolName,
		KeyAgentID:     e.agentID,
		"message":      pu.Message,
		"percent":      pu.Percent,
	}
	if e.conversationID != "" {
		payload[KeyConversationID] = e.conversationID
	}
	if len(pu.PartialResult) > 0 {
		payload["partial_result"] = pu.PartialResult
	}
	msg, err := models.NewBusMessage(models.MessageTypeStatusUpdate, "executor", payload)
	if err != nil {
		e.logger.Warn("Failed to create progress bus message", "error", err)
		return
	}
	e.bus.Publish("tool.execution.progress", msg)
}

// publishToolComplete emits a tool.execution.complete event on the bus.
// args and durationMS feed the additive IC1 ledger fields (args_summary,
// result_size, error, duration_ms, timestamp); blocked/denied/cached/replay
// paths pass durationMS=0 as an honest "not measured" value.
func (e *Executor) publishToolComplete(toolCallID, toolName string, result *ExecutionResult, args map[string]any, durationMS int64) {
	if e.bus == nil {
		return
	}
	payload := map[string]any{
		"tool_call_id": toolCallID,
		"tool_name":    toolName,
		KeyAgentID:     e.agentID,
		"success":      result.Success,
		"terminate":    result.Terminate,
		"cached":       result.Cached,
		// IC1 additive ledger fields (frozen names): bounded args summary
		// via the existing summarizeArgs helper, payload size of the
		// stringified result (integer only — the payload itself is never
		// carried), error text, measured duration and RFC3339 UTC stamp.
		"args_summary": summarizeArgs(args),
		"result_size":  resultPayloadSize(result.Result),
		"error":        result.Error,
		"duration_ms":  durationMS,
		"timestamp":    time.Now().UTC().Format(time.RFC3339),
	}
	if e.conversationID != "" {
		payload[KeyConversationID] = e.conversationID
	}

	// Evidence envelope (claim-vs-evidence validation, e2e run 7 rkl3Th):
	// carry the tool-issued Evidence verbatim so downstream consumers (the
	// daemon job processor's tool_evidence projection) can distinguish
	// TOOL-issued evidence from model-narrated claims. Without this the
	// only channel a report had was prose, and a hallucinated
	// file_exists array was indistinguishable from real evidence.
	if len(result.Evidence) > 0 {
		evidence := make([]map[string]any, 0, len(result.Evidence))
		for _, ev := range result.Evidence {
			evidence = append(evidence, map[string]any{
				"type":    ev.Type,
				"subject": ev.Subject,
				"value":   ev.Value,
				"source":  ev.Source,
			})
		}
		payload["evidence"] = evidence
	}

	// Extract edited files from file_edit tool results.
	// The result summary format is: "Applied N edit(s) to /path/to/file (X lines -> Y lines)"
	// For pending changes: "Created pending change ... for /path/to/file ..."
	if toolName == "file_edit" && result.Success && result.Result != nil {
		if resultStr, ok := result.Result.(string); ok {
			if files := extractEditedFiles(resultStr); len(files) > 0 {
				payload["edited_files"] = files
			}
		}
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "executor", payload)
	if err != nil {
		e.logger.Warn("Failed to create complete bus message", "error", err)
		return
	}
	e.bus.Publish("tool.execution.complete", msg)
}

// resultPayloadSize returns the byte length of the stringified tool result
// for the IC1 ledger (result_size). Strings and byte slices are measured
// directly; other values are JSON-stringified. On marshal failure the size
// is reported as 0. Only the integer crosses the wire, so the payload itself
// is never stored or forwarded.
func resultPayloadSize(result any) int {
	if result == nil {
		return 0
	}
	switch v := result.(type) {
	case string:
		return len(v)
	case []byte:
		return len(v)
	}
	data, err := json.Marshal(result)
	if err != nil {
		return 0
	}
	return len(data)
}

// extractEditedFiles parses a file_edit result summary and returns the file paths.
// Handles both direct mode ("Applied N edit(s) to /path") and pending changes mode
// ("Created pending change ... for /path").
func extractEditedFiles(summary string) []string {
	// Pending changes format: "Created pending change <id> for <path> (<edits> -> <lines> lines)..."
	if _, rest, found := strings.Cut(summary, " for "); found {
		// Extract path up to the "(" that precedes line counts
		if path, _, found := strings.Cut(rest, " ("); found {
			return []string{strings.TrimSpace(path)}
		}
		return []string{strings.TrimSpace(rest)}
	}
	// Direct mode format: "Applied N edit(s) to /path (X lines -> Y lines)"
	if _, rest, found := strings.Cut(summary, " to "); found {
		if path, _, found := strings.Cut(rest, " ("); found {
			return []string{strings.TrimSpace(path)}
		}
		return []string{strings.TrimSpace(rest)}
	}
	return nil
}

// PlaceholderToolRegistry is a simple implementation for testing.
// For production use, prefer the full tools.Registry implementation.
type PlaceholderToolRegistry struct {
	tools map[string]tools.Tool
}

// NewPlaceholderToolRegistry creates a new placeholder registry.
func NewPlaceholderToolRegistry() *PlaceholderToolRegistry {
	return &PlaceholderToolRegistry{
		tools: make(map[string]tools.Tool),
	}
}

// Register adds a tool to the registry.
func (r *PlaceholderToolRegistry) Register(tool tools.Tool) {
	r.tools[tool.Name()] = tool
}

// Get retrieves a tool by name.
func (r *PlaceholderToolRegistry) Get(name string) tools.Tool {
	return r.tools[name]
}

// List returns all available tools.
func (r *PlaceholderToolRegistry) List() []tools.Tool {
	result := make([]tools.Tool, 0, len(r.tools))
	for _, t := range r.tools {
		result = append(result, t)
	}
	return result
}

// GetDefinitions returns tool definitions for the LLM.
func (r *PlaceholderToolRegistry) GetDefinitions() []llm.ToolDefinition {
	defs := make([]llm.ToolDefinition, 0, len(r.tools))
	for _, tool := range r.tools {
		defs = append(defs, llm.ToolDefinition{
			Type: "function",
			Function: llm.FunctionDef{
				Name:        tool.Name(),
				Description: tool.Description(),
				Parameters:  tool.Parameters(),
			},
		})
	}
	return defs
}

// MockTool is a mock tool for testing.
type MockTool struct {
	name        string
	description string
	parameters  llm.FunctionParameters
	executeFunc func(ctx context.Context, args map[string]any) (any, error)
}

// NewMockTool creates a new mock tool.
func NewMockTool(name, description string, fn func(ctx context.Context, args map[string]any) (any, error)) *MockTool {
	return &MockTool{
		name:        name,
		description: description,
		parameters: llm.FunctionParameters{
			Type:       "object",
			Properties: map[string]llm.ParameterProperty{},
		},
		executeFunc: fn,
	}
}

// NewMockToolWithParams creates a new mock tool with custom parameters.
func NewMockToolWithParams(name, description string, params llm.FunctionParameters, fn func(ctx context.Context, args map[string]any) (any, error)) *MockTool {
	return &MockTool{
		name:        name,
		description: description,
		parameters:  params,
		executeFunc: fn,
	}
}

// Name returns the tool's name.
func (t *MockTool) Name() string {
	return t.name
}

// Description returns the tool's description.
func (t *MockTool) Description() string {
	return t.description
}

// Parameters returns the JSON Schema parameters for this tool.
func (t *MockTool) Parameters() llm.FunctionParameters {
	return t.parameters
}

// Execute runs the mock tool.
func (t *MockTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.executeFunc != nil {
		return t.executeFunc(ctx, args)
	}
	return map[string]any{"success": true, "mock": true}, nil
}

// IsReadOnly returns false for mock tools by default.
func (t *MockTool) IsReadOnly(map[string]any) bool { return false }

// IsConcurrencySafe returns false for mock tools by default.
func (t *MockTool) IsConcurrencySafe(map[string]any) bool { return false }

// TimeoutMs returns 0 for mock tools: no declared timeout budget.
func (t *MockTool) TimeoutMs() time.Duration { return 0 }

// FilteredToolRegistry wraps a ToolRegistry and only exposes a subset of tools.
type FilteredToolRegistry struct {
	parent  ToolRegistry
	allowed map[string]bool
	// denyAll is the D8 marker (agent-groups leaf 04 T2): an explicitly
	// EMPTY allowlist on a MANAGED subject must deny everything, not fall
	// back to FilteredToolRegistry's legacy empty=all semantics. Legacy
	// callers (skill filters, verifier children) never set it.
	denyAll bool
}

// FilteredToolRegistryOption configures NewFilteredToolRegistry.
type FilteredToolRegistryOption func(*FilteredToolRegistry)

// WithDenyAll marks the registry as an explicit deny-all (D8): Get/List/
// GetDefinitions return nothing regardless of the (empty) allowlist.
func WithDenyAll() FilteredToolRegistryOption {
	return func(r *FilteredToolRegistry) {
		r.denyAll = true
	}
}

// NewFilteredToolRegistry creates a tool registry that filters tools by allowed names.
// If allowedTools is empty, all tools from the parent are allowed.
func NewFilteredToolRegistry(parent ToolRegistry, allowedTools []string, opts ...FilteredToolRegistryOption) *FilteredToolRegistry {
	allowed := make(map[string]bool)
	for _, name := range allowedTools {
		allowed[name] = true
	}
	r := &FilteredToolRegistry{
		parent:  parent,
		allowed: allowed,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Get retrieves a tool by name, returning nil if not in the allowed set.
func (r *FilteredToolRegistry) Get(name string) tools.Tool {
	if r.denyAll {
		return nil
	}
	if len(r.allowed) > 0 && !r.allowed[name] {
		return nil
	}
	return r.parent.Get(name)
}

// List returns only allowed tools.
func (r *FilteredToolRegistry) List() []tools.Tool {
	if r.denyAll {
		return nil
	}
	all := r.parent.List()
	if len(r.allowed) == 0 {
		return all
	}

	filtered := make([]tools.Tool, 0)
	for _, t := range all {
		if r.allowed[t.Name()] {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

// GetDefinitions returns tool definitions for only allowed tools.
func (r *FilteredToolRegistry) GetDefinitions() []llm.ToolDefinition {
	if r.denyAll {
		return nil
	}
	all := r.parent.GetDefinitions()
	if len(r.allowed) == 0 {
		return all
	}

	filtered := make([]llm.ToolDefinition, 0)
	for _, def := range all {
		if r.allowed[def.Function.Name] {
			filtered = append(filtered, def)
		}
	}
	return filtered
}

// Resize adjusts per-profile concurrency limits in bulk. Only profiles present
// in the limits map are changed; omitted profiles keep their current limits.
// The semaphore channels are rebuilt under lock so that only NEW Acquire calls
// are affected; goroutines already holding slots on old channels are unaffected.
// Values are clamped to [1, maxAdaptiveLimit].
func (l *AdaptiveParallelismLimiter) Resize(limits map[ToolConcurrencyProfile]int) {
	if l == nil || len(limits) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for profile, newLimit := range limits {
		if newLimit < 1 {
			newLimit = 1
		}
		if newLimit > maxAdaptiveLimit {
			newLimit = maxAdaptiveLimit
		}
		l.limits[profile] = newLimit
		l.slots[profile] = make(chan struct{}, newLimit)
	}
}

// FilterToolsForSkill creates a filtered tool registry based on a skill's allowed-tools.
// This is used when executing skills that have restricted tool access.
func FilterToolsForSkill(registry ToolRegistry, allowedTools []string) ToolRegistry {
	if len(allowedTools) == 0 {
		return registry // No filtering needed
	}
	return NewFilteredToolRegistry(registry, allowedTools)
}

// ToolsWithoutProperties returns the names (sorted) of tools whose declared
// parameter schema carries no properties (FunctionParameters.Properties is
// empty).
//
// Such a tool is a HAZARD for grammar-constrained / forced tool calls: the
// tool-call grammar builds the arguments object from the declared properties,
// so a property-less tool emits {"arguments":{}} for every call (measured
// 5/5), and a model offered a zero-argument decoy alongside the intended tool
// picked the decoy 10/10. This function only REPORTS; it never mutates or
// hides a tool (flag, do not silently change). Run it at daemon startup over
// the full registry, or in tests as a regression gate.
func ToolsWithoutProperties(reg ToolRegistry) []string {
	if reg == nil {
		return nil
	}
	var names []string
	for _, def := range reg.GetDefinitions() {
		if len(def.Function.Parameters.Properties) == 0 {
			names = append(names, def.Function.Name)
		}
	}
	sort.Strings(names)
	return names
}

// WarnToolsWithoutProperties logs a warning listing every property-less tool
// in reg and returns the names. Nil-safe on both arguments. See
// ToolsWithoutProperties for why this is a hazard.
func WarnToolsWithoutProperties(reg ToolRegistry, logger *slog.Logger) []string {
	names := ToolsWithoutProperties(reg)
	if len(names) > 0 && logger != nil {
		logger.Warn("tools with no declared parameters: grammar/forced calls yield {} arguments (zero-argument decoys win over the intended tool)",
			"count", len(names), "tools", names)
	}
	return names
}

// ShouldTerminate checks if ALL results in the batch indicate termination.
// Returns true only if every result has Terminate=true and at least one result exists.
func ShouldTerminate(results []*ExecutionResult) bool {
	if len(results) == 0 {
		return false
	}
	for _, r := range results {
		if r == nil || !r.Terminate {
			return false
		}
	}
	return true
}

// AggregateErrors converts ExecutionResult failures into a ParallelExecutionError
// slice with severity heuristics for downstream observability.
// Cascading failures get Warning severity (they are symptoms, not root causes).
// Non-cascading failures get Critical severity.
func AggregateErrors(results []*ExecutionResult) []*ParallelExecutionError {
	var errors []*ParallelExecutionError
	for _, r := range results {
		if r == nil || r.Success {
			continue
		}
		pe := &ParallelExecutionError{
			ToolCallID:  r.ToolCallID,
			Message:     r.Error,
			IsCascading: r.IsCascading,
		}
		if r.IsCascading {
			pe.CascadeSource = r.CascadeFrom
			pe.Severity = ErrorSeverityWarning
		} else {
			pe.Severity = ErrorSeverityCritical
		}
		errors = append(errors, pe)
	}
	// Populate RelatedErrors: each cascading error references the root cause's
	// tool call ID and vice versa.
	for _, pe := range errors {
		if pe.IsCascading && pe.CascadeSource != "" {
			for _, root := range errors {
				if root.ToolCallID == pe.CascadeSource {
					root.RelatedErrors = append(root.RelatedErrors, pe.ToolCallID)
				}
			}
		}
	}
	if errors == nil {
		return nil
	}
	return errors
}

// Error returns the error string for the parallel execution error.
func (e *ParallelExecutionError) Error() string {
	if e.CascadeSource != "" {
		return fmt.Sprintf("tool %s failed (cascading from %s): %s", e.ToolCallID, e.CascadeSource, e.Message)
	}
	return fmt.Sprintf("tool %s failed: %s", e.ToolCallID, e.Message)
}
