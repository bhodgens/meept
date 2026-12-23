package rpc

// groups.go — the C5 membership mutation gate (agent-groups plan tree,
// docs/plans/20261030-agent-groups/03-membership/03-mutation-gate.md).
//
// Contract C5 (verbatim): RPC groups.list / groups.explain(agent_id) /
// groups.assign / groups.remove. Write gate: caller is (a) agent id in
// security.groups.admin_agents (default ["agent-update"]) OR (b) a human
// key whose STORE identity is in security.groups.admin_users. Everyone
// else: denied at the seam with a deny reason.
//
// Identity discipline (issue #76 class — review blocker if violated):
// the gate NEVER derives identity from raw key strings. The two accepted
// identity sources are:
//   - a validated *auth.Identity attached to the request context by the
//     HTTP boundary (store-backed; see ContextWithCallerIdentity — the
//     HTTP auth middleware produced it via auth.Store.Validate), checked
//     against admin_users; and
//   - a caller_agent_id request parameter accepted ONLY from a
//     kernel-verified daemon-descendant socket peer (PeerIdentity.
//     SpawnedByDaemon — an agent-controlled process). A caller_agent_id
//     from any other peer is a self-declared identity and is REJECTED.
// Fail closed: an unverifiable caller (no identity, no peer) is denied.
//
// Every successful mutation lands one hash-chained audit record
// (internal/auditlog). Every assign/remove runs groups.ValidatePolicyTools
// (C6) against the LIVE registry tool set BEFORE persisting — a policy
// with an unregistered tool is rejected and nothing is persisted.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
)

// callerIdentityKey carries the store-validated principal from the HTTP
// boundary into RPC handlers. The HTTP auth middleware validated the key
// via auth.Store.Validate; the boundary attaches the RESULT (an Identity,
// never key material) here before in-process dispatch.
type callerIdentityKey struct{}

// ContextWithCallerIdentity attaches a store-validated identity to ctx.
// Nil identities are ignored (typed-nil rule).
//
// STATUS (deadcode wave-3): the HTTP bridge this seam exists for was never
// built — zero production callers (tests only). internal/comm/http does not
// attach a validated Identity to the dispatch ctx today, so RPC handlers
// currently see only the socket/no-identity case. Wire the bridge in the
// HTTP auth middleware (attach via this func after auth.Store.Validate)
// when the human-privilege groups path goes live.
func ContextWithCallerIdentity(ctx context.Context, idn *auth.Identity) context.Context {
	if idn == nil {
		return ctx
	}
	return context.WithValue(ctx, callerIdentityKey{}, idn)
}

// CallerIdentityFromContext extracts the attached identity; ok is false
// when none is present (single-user installs, socket callers).
func CallerIdentityFromContext(ctx context.Context) (*auth.Identity, bool) {
	if ctx == nil {
		return nil, false
	}
	idn, ok := ctx.Value(callerIdentityKey{}).(*auth.Identity)
	if idn == nil {
		return nil, false
	}
	return idn, ok
}

// ErrGroupsDenied is the seam-level deny error. The message intentionally
// names the gate so deny-shaped assertions (and humans) can tell a
// permission refusal from a validation failure.
var ErrGroupsDenied = fmt.Errorf("groups mutation denied: caller is neither a groups admin agent nor an admin user (denied at the seam)")

// GroupsHandler provides the groups.* RPC surface (C5). All fields are
// nil-safe per the ReasoningHandler pattern: nil backing stores degrade
// the corresponding capability to a descriptive error, never a panic.
type GroupsHandler struct {
	cfg      *config.Config
	cfgPath  string // meept.json5 path for atomic persistence
	registry *agent.AgentRegistry
	users    *auth.Store // nil when multi-user is disabled
	audit    *auditlog.Store
	// mu guards the shared live config's group table (policies +
	// bindings) across concurrent assign/remove RPC calls: one goroutine
	// per connection, and the persist path marshals the same live
	// struct — without it a concurrent mutation tears the slice
	// mid-marshal. The lock covers the table copy-then-swap plus the
	// config JSON marshal (M8/D-2: marshal must observe the mutated
	// instant) AND the acquisition of cfgSaveMu (RG-3/R2-1: a writer
	// claims the save lock BEFORE releasing mu, so it can never sit
	// marshalled-but-unwritten behind a later mutation); the FILE WRITE
	// itself happens outside mu (write runs after mu.Unlock), so
	// readers (list/explain/other mutation) block for microseconds of
	// CPU, never for disk I/O.
	mu sync.Mutex
	// cfgSaveMu serializes config FILE WRITES across concurrent
	// mutations (M8) and is shared with the reasoning handler's budget
	// save (RG-8/R2-2) so every meept.json5 writer lands its file in
	// mutation order: each writer mutates + marshals under mu, claims
	// cfgSaveMu WHILE STILL HOLDING mu, releases mu, writes, releases
	// cfgSaveMu. Because the claim happens before mu is released, a
	// later mutation can never complete its own save in the window
	// between an earlier writer's marshal and its write — the
	// last-mutation-wins guarantee the single-mutex version had (the
	// pre-RG-3 shape released mu first, leaving a window where a slow
	// writer could persist an OLDER marshal after a NEWER one).
	// Lock order is uniformly mu -> cfgSaveMu; no path takes them in
	// the opposite order.
	cfgSaveMu sync.Mutex
	// auditRefusal logs denied mutation attempts at debug when non-nil.
	auditRefusal func(action, reason string)
	// knownTools is the live registry tool-name set for C6 validation
	// (ValidatePolicyTools); normalize maps grant spellings to
	// registered names ("shell_execute" -> "shell"). Nil knownTools
	// disables tool validation (policy persistence then trusts boot
	// validation alone).
	//
	// STALE-SNAPSHOT FIX (daemon wiring audit, fix 2): knownTools set
	// eagerly via SetToolValidation is a SNAPSHOT taken when the daemon
	// wires RPC handlers — BEFORE Components.Start registers the
	// scheduler/ledger/platform/employee-messaging/voice tools — so a
	// valid voice_call assignment would be rejected forever against the
	// stale set. When knownToolsProvider is wired it wins: the set is
	// resolved from the LIVE registry per request (same ordering the
	// Start-time boot check relies on). knownTools remains the fallback
	// for callers that never wire the provider.
	knownTools map[string]struct{}
	normalize  func(string) string
	// knownToolsProvider resolves the live tool set per request; wired
	// by the daemon registration site. Nil = use the knownTools snapshot.
	knownToolsProvider func() map[string]struct{}
	// bundledAgentsDir is the bundled roster root used when a user-tier
	// AGENT.md is absent (agent definition writes).
	bundledAgentsDir string
	// checkSvc is the diagnosis surface (leaf 06-diagnosis): per-entry
	// source attribution for explain + the defect-enumerating check.
	// Declared as the local DiagnosisService interface (satisfied by
	// *services.GroupsService — wired at daemon registration) because
	// internal/rpc can import neither internal/services nor the engine's
	// service wrapper (services -> scheduler -> rpc cycle, pre-existing).
	// Nil until SetDiagnosisService; nil degrades BOTH explain and check
	// to a descriptive error — there is no legacy explain fallback (it
	// bypassed default-managed routing and was unreachable in the daemon,
	// which wires the service before registration).
	checkSvc DiagnosisService
	// overridesLoader is the leaf-07 reader seam (leaf 07-overrides):
	// groups.check loads the overrides THROUGH this func at request time
	// (fresh per call — an operator's add/prune between checks is seen
	// without a daemon restart; nil = zero overrides + the reader-not-
	// wired note). Set via SetOverridesLoader.
	overridesLoader func() (groups.OverridesReader, error)
}

// NewGroupsHandler constructs the handler. Any dependency may be nil;
// the corresponding method degrades with a descriptive error.
func NewGroupsHandler(
	cfg *config.Config,
	cfgPath string,
	registry *agent.AgentRegistry,
	users *auth.Store,
	audit *auditlog.Store,
) *GroupsHandler {
	h := &GroupsHandler{
		cfg:      cfg,
		cfgPath:  cfgPath,
		registry: registry,
		users:    users,
		audit:    audit,
	}
	if cfg != nil && cfg.Daemon.DataDir != "" {
		// Bundled roster ships beside the daemon binary / repo root; the
		// user tier wins, this is the fallback location.
		h.bundledAgentsDir = "config/agents"
	}
	return h
}

// SetToolValidation wires the C6 live-registry validation inputs.
// knownTools is the canonical registered-name set; normalize maps a
// declared name to its registered form (nil = identity). Typed-nil safe.
// This is a SNAPSHOT: the daemon constructs the handler before
// Components.Start registers the later tools, so prefer
// SetKnownToolsProvider for the daemon wiring path.
func (h *GroupsHandler) SetToolValidation(knownTools map[string]struct{}, normalize func(string) string) {
	if h == nil {
		return
	}
	h.knownTools = knownTools
	h.normalize = normalize
}

// SetKnownToolsProvider wires a LAZY resolver for the C6 live set: the
// daemon registry fills throughout Components.Start (scheduler, ledger,
// platform, employee messaging, voice all register after construction),
// so an eager snapshot taken at handler registration is permanently
// stale. The provider is consulted per request and wins over any
// SetToolValidation snapshot. Typed-nil safe.
func (h *GroupsHandler) SetKnownToolsProvider(provider func() map[string]struct{}) {
	if h == nil {
		return
	}
	h.knownToolsProvider = provider
}

// liveKnownTools returns the validation set in effect: the provider's
// live resolution when wired (nil resolution falls back to the snapshot
// so a racing shutdown never widens the gate), else the snapshot.
func (h *GroupsHandler) liveKnownTools() map[string]struct{} {
	if h.knownToolsProvider != nil {
		if known := h.knownToolsProvider(); known != nil {
			return known
		}
	}
	return h.knownTools
}

// RegisterGroupsMethods registers the groups.* methods on the server.
// groups.check rides the same read-only surface (leaf 06-diagnosis);
// checkSvc is nil-safe (nil degrades check to a descriptive error).
func (h *GroupsHandler) RegisterGroupsMethods(server *Server) {
	server.RegisterHandler("groups.list", h.handleList)
	server.RegisterHandler("groups.explain", h.handleExplain)
	server.RegisterHandler("groups.assign", h.handleAssign)
	server.RegisterHandler("groups.remove", h.handleRemove)
	server.RegisterHandler("groups.check", h.handleCheck)
}

// snapshotGroupTables copies the policy and binding tables under ONE lock
// acquisition (bughunt 2026-11-27 M7 / audit D-1): taking h.mu separately
// per table let a concurrent groups.assign land between the two copies and
// yield a combined response whose bindings post-date its policies — a
// binding naming a policy the same response does not contain (the exact
// dangling-binding shape C6 rejects at assign time). Both copies here read
// the same lock-held instant; no I/O happens under the lock (AGENTS.md
// mutex-IO rule — the copies are pure CPU).
func (h *GroupsHandler) snapshotGroupTables() ([]groups.Policy, []groups.Binding) {
	if h.cfg == nil {
		return nil, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.cfg.Security.Groups

	policies := make([]groups.Policy, 0, len(g.Policies))
	for _, p := range g.Policies {
		policies = append(policies, groups.Policy{
			Name:           p.Name,
			ToolsAllowed:   p.ToolsAllowed,
			ToolsDenied:    p.ToolsDenied,
			MemoryMaxScope: p.MemoryMaxScope,
			FSRoots:        p.FSRoots,
			NetworkClass:   p.NetworkClass,
			AllowedModels:  p.AllowedModels,
		})
	}

	bindings := make([]groups.Binding, 0, len(g.Bindings))
	for _, b := range g.Bindings {
		bindings = append(bindings, groups.Binding{Subject: b.Subject, Policy: b.Policy, Scope: b.Scope})
	}
	return policies, bindings
}

// groupsPolicies returns the handler's policy table as model rows.
// Read under mu for the whole iteration (issue #183): applyPolicyBinding
// upserts g.Policies IN PLACE, so an early unlock here would let a
// concurrent groups.assign mutate an element while this loop reads it.
// No I/O happens under this lock (AGENTS.md mutex-IO rule).
// groups.list itself uses snapshotGroupTables (M7: one instant for both
// tables); this helper remains for single-table readers.
//
// Pre-existing HEAD state, not a wave regression: 727abb6c7 (M7)
// migrated groups.list's last caller to snapshotGroupTables and left
// this helper for single-table readers; no caller has re-appeared
// since. Disclosed in the fixwave report.
//
//lint:ignore U1000 single-table reader retained alongside snapshotGroupTables (M7); no current caller
func (h *GroupsHandler) groupsPolicies() []groups.Policy {
	if h.cfg == nil {
		return nil
	}
	policies, _ := h.snapshotGroupTables()
	return policies
}

// groupsBindings returns the handler's binding table as model rows.
// Read under mu for the whole iteration (issue #183), same reason as
// groupsPolicies: the header copy must not race applyPolicyBinding's
// swap of g.Bindings. Single-table readers only — groups.list must use
// snapshotGroupTables so both tables come from one instant (M7).
//
// Pre-existing HEAD state, not a wave regression (see groupsPolicies).
//
//lint:ignore U1000 single-table reader retained alongside snapshotGroupTables (M7); no current caller
func (h *GroupsHandler) groupsBindings() []groups.Binding {
	if h.cfg == nil {
		return nil
	}
	_, bindings := h.snapshotGroupTables()
	return bindings
}

// GroupsView returns a consistent snapshot of the live groups table for
// readers OUTSIDE this package (issue #183 cross-package reader half). The
// daemon wires it into the diagnosis service (*GroupsService
// SetGroupsSectionProvider) — services cannot import rpc (pre-existing
// services -> scheduler -> rpc cycle), so the seam is a plain func value
// assigned at daemon wiring, the same injection shape as
// SetEmployeeExplainResolver / SetDiagnosisService.
//
// Why a snapshot is required: groups.explain / groups.check resolve
// THROUGH the service on request, reading cfg.Security.Groups.Policies/
// .Bindings while a concurrent per-connection assign/remove mutates the
// same fields under h.mu. h.mu cannot help a reader that never takes it,
// and the issue's own condition applies (config read elsewhere unlocked =>
// the handler mutex alone does not fix the race). The snapshot here clones
// both tables under h.mu, so a reader observes ONE lock-held instant and
// is immune to the later copy-then-swap writes (the clones own their
// backing arrays; writers only ever swap whole slices or whole elements
// under mu — they never mutate a published element's inner array in
// place, so the one-level clone is a detached instant).
func (h *GroupsHandler) GroupsView() config.SecurityGroupsConfig {
	if h == nil || h.cfg == nil {
		return config.SecurityGroupsConfig{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.cfg.Security.Groups
	out := g
	out.Policies = append([]config.GroupsPolicyConfig(nil), g.Policies...)
	out.Bindings = append([]config.GroupsBindingConfig(nil), g.Bindings...)
	return out
}

// handleList returns the policy + binding tables from ONE lock-held
// instant (M7/D-1: snapshotGroupTables takes h.mu once for both copies —
// the previous shape locked separately per table, so an assign landing
// between the two copies produced a bindings list naming a policy the
// same response's policy table lacked).
func (h *GroupsHandler) handleList(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cfg == nil {
		return nil, fmt.Errorf("groups.list: config not available")
	}
	policies, bindings := h.snapshotGroupTables()
	return map[string]any{
		"policies":        policies,
		"bindings":        bindings,
		"default_managed": h.cfg.Security.Groups.DefaultManaged,
		"admin_agents":    h.cfg.Security.Groups.AdminAgents,
		"admin_users":     h.cfg.Security.Groups.AdminUsers,
	}, nil
}

// handleExplain returns the effective resolution for one agent: the
// subject's bound policies and the layering result with per-entry sources
// (which binding brought each policy in). The diagnosis service owns this
// path (leaf 06): it resolves through the SHARED groups.Explain engine —
// the same resolution the gates enforce, including default-managed
// routing and the spec's full grant vocabulary.
func (h *GroupsHandler) handleExplain(ctx context.Context, params json.RawMessage) (any, error) {
	if h.checkSvc == nil {
		return nil, fmt.Errorf("groups.explain: diagnosis service not wired (SetDiagnosisService)")
	}
	var req struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("groups.explain: %w", err)
	}
	req.AgentID = strings.TrimSpace(req.AgentID)
	if req.AgentID == "" {
		return nil, fmt.Errorf("groups.explain: agent_id is required")
	}

	res, err := h.checkSvc.Explain(ctx, req.AgentID)
	if err != nil {
		return nil, fmt.Errorf("groups.explain: %w", err)
	}
	// "policy" is a stable F8 RPC key: the FIRST selecting binding's
	// policy (the subject-matching view; nil when nothing selected).
	var firstPolicy any
	for _, src := range res.Bindings {
		firstPolicy = src.Policy
		break
	}
	return map[string]any{
		"agent_id":           res.AgentID,
		"frontmatter_groups": res.Groups,
		"groups":             res.Groups,
		"bindings":           res.Bindings,
		"policy":             firstPolicy,
		"managed":            res.Managed,
		"allowed_tools":      res.AllowedTools,
		"denied_tools":       res.DeniedTools,
		"grants":             res.Grants,
		"resolved":           res.Resolved,
	}, nil
}

// assignRequest is the groups.assign/groups.remove param shape. subject
// is the canonical form; the legacy {agent_id} spelling normalizes to
// "agent:<id>". policy names an EXISTING policy (assign) — policy
// DEFINITION rides the config file/boot validation, not the RPC surface
// (F3's policy object is validated structurally + by tool name so the
// error can name the offender, but only the BINDING persists if the
// policy already exists; a new policy table entry is persisted too,
// validated first — C6: assignment-time validation against the live
// registry).
type assignRequest struct {
	Subject    string         `json:"subject"`
	AgentID    string         `json:"agent_id"`
	UserID     string         `json:"user_id"`
	Policy     *groups.Policy `json:"policy"`
	PolicyName string         `json:"policy_name"`
	Scope      string         `json:"scope"`
	// FSRoots amends the NAMED policy's additive fence roots (owner
	// ruling D1 feature, bughunt H6 follow-on): with groups.assign these
	// roots are ADDED to policy_name's fs_roots (deduped); with
	// groups.remove they are REMOVED. The mutation lands on the policy
	// entry, persists through the same atomic config save as bindings,
	// and passes the SAME C5 write gate (admin agent or admin-user
	// identity), so a planner/orchestrator that is a groups admin can
	// amend fs_roots for the agents bound to that policy. The daemon's
	// resolver reads this same config table at boot (M9-known boot
	// snapshot: a daemon restart picks the change up for already-built
	// loops — no hot-reload is built here, by ruling).
	FSRoots []string `json:"fs_roots,omitempty"`
}

// callerAgentOK reports whether the request may carry a trusted
// caller_agent_id: ONLY daemon-descendant socket peers (agent-controlled
// processes, kernel-verified at accept time). Everyone else's
// self-declared agent id is refused.
func callerAgentOK(ctx context.Context) bool {
	peer, ok := PeerIdentityFromContext(ctx)
	if !ok {
		// In-process dispatch (HTTP boundary): the identity seam is the
		// store identity, not an agent id. Agent self-identification
		// over HTTP is untrusted (issue #76 class).
		return false
	}
	return peer.SpawnedByDaemon
}

// resolveCaller applies the C5 write gate. Returns nil when the caller is
// privileged; a wrapped ErrGroupsDenied otherwise (deny reason attached).
func (h *GroupsHandler) resolveCaller(ctx context.Context, req *assignRequest) error {
	adminAgents := map[string]struct{}{}
	var adminUsers []string
	if h.cfg != nil {
		for _, a := range h.cfg.Security.Groups.AdminAgents {
			if a != "" {
				adminAgents[a] = struct{}{}
			}
		}
		adminUsers = h.cfg.Security.Groups.AdminUsers
	}

	// (a) agent caller: kernel-verified daemon descendant whose
	// self-declared id is in admin_agents.
	if req.AgentID != "" && callerAgentOK(ctx) {
		if _, ok := adminAgents[req.AgentID]; ok {
			return nil
		}
	}
	// Agent-shaped subjects being mutated BY their own admin: the subject
	// itself is not privilege. Never gate on the subject.

	// (b) human caller: STORE identity (validated by the HTTP auth
	// middleware through auth.Store.Validate) whose user id is in
	// admin_users. Never derived from key material.
	if idn, ok := CallerIdentityFromContext(ctx); ok && idn.UserID != "" {
		if slices.Contains(adminUsers, idn.UserID) {
			return nil
		}
	}

	return fmt.Errorf("%w: caller identity=%s", ErrGroupsDenied, describeCaller(ctx, req))
}

// describeCaller renders a non-credential caller attribution for the deny
// reason (what the seam saw, never raw keys).
func describeCaller(ctx context.Context, req *assignRequest) string {
	parts := []string{}
	if peer, ok := PeerIdentityFromContext(ctx); ok {
		parts = append(parts, fmt.Sprintf("peer(pid=%d,daemon_descendant=%t)", peer.PID, peer.SpawnedByDaemon))
	} else {
		parts = append(parts, "no-socket-peer")
	}
	if idn, ok := CallerIdentityFromContext(ctx); ok {
		parts = append(parts, "user="+idn.UserID)
	}
	if req.AgentID != "" {
		parts = append(parts, "declared_agent="+req.AgentID)
	}
	return strings.Join(parts, " ")
}

// normalizeSubject resolves the request's subject to "agent:<id>" |
// "user:<id>" | "group:<name>" plus the legacy agent_id/user_id spellings.
func normalizeSubject(req *assignRequest) (string, error) {
	subject := strings.TrimSpace(req.Subject)
	if subject == "" {
		if id := strings.TrimSpace(req.AgentID); id != "" {
			subject = "agent:" + id
		} else if id := strings.TrimSpace(req.UserID); id != "" {
			subject = "user:" + id
		}
	}
	if subject == "" {
		return "", fmt.Errorf("groups: subject is required (agent:<id>|user:<id>|group:<name>, or agent_id/user_id)")
	}
	switch {
	case strings.HasPrefix(subject, "agent:"),
		strings.HasPrefix(subject, "user:"),
		strings.HasPrefix(subject, "group:"):
		if strings.TrimSpace(subject) != subject || len(strings.SplitN(subject, ":", 2)[1]) == 0 {
			return "", fmt.Errorf("groups: malformed subject %q", subject)
		}
		return subject, nil
	default:
		return "", fmt.Errorf("groups: subject %q must be agent:<id>, user:<id>, or group:<name>", subject)
	}
}

// handleAssign applies a membership mutation: bind subject->policy (and
// optionally define the policy first), or set group LABELS for the
// subject's native store (frontmatter for agents, users store for users).
// Order: param validation (F3's tool-name error must fire on malformed
// input regardless of privilege) -> C5 gate -> persist -> audit.
func (h *GroupsHandler) handleAssign(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cfg == nil {
		return nil, fmt.Errorf("groups.assign: config not available")
	}
	var req assignRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("groups.assign: %w", err)
	}
	subject, err := normalizeSubject(&req)
	if err != nil {
		return nil, fmt.Errorf("groups.assign: %w", err)
	}

	// F3/F4 normalization: a policy OBJECT in the request means
	// define-or-update the policy, then bind it to the subject.
	policyName := strings.TrimSpace(req.PolicyName)
	if req.Policy != nil {
		policyName = req.Policy.Name
	}

	// C6 assignment-time validation (T4): validate the policy's tool
	// names against the LIVE registry BEFORE any persistence. A policy
	// with an unregistered tool is rejected naming the offender and
	// nothing is persisted. The set resolves through the lazy provider
	// when wired (the eager snapshot predates Start-time registration
	// of scheduler/ledger/voice/employee-messaging tools).
	if req.Policy != nil && h.liveKnownTools() != nil {
		if err := groups.ValidatePolicyTools([]groups.Policy{*req.Policy}, h.liveKnownTools(), h.normalize); err != nil {
			return nil, fmt.Errorf("groups.assign: %w", err)
		}
	}

	// C5 write gate — AFTER param validation, BEFORE persistence.
	if err := h.resolveCaller(ctx, &req); err != nil {
		if h.auditRefusal != nil {
			h.auditRefusal("assign", err.Error())
		}
		return nil, err
	}

	// Label-membership lanes (C4 stores).
	labels := labelMembership(&req, policyName)
	if len(labels) > 0 && policyName == "" {
		if err := h.setSubjectLabels(ctx, subject, labels); err != nil {
			return nil, fmt.Errorf("groups.assign: %w", err)
		}
		h.emitAudit(ctx, "groups.assign", subject, strings.Join(labels, ","))
		return map[string]any{"assigned": true, "subject": subject, "groups": labels}, nil
	}

	// fs_roots AMEND lane (owner ruling D1 feature): an fs_roots list on
	// the request ADDS those roots to the named policy's additive fence
	// roots (the policy the subject is bound to / about to be bound to).
	// Gated identically (past resolveCaller), persisted through the same
	// atomic save path as bindings. With a policy OBJECT riding the
	// request the roots merge into the object being upserted (one save);
	// with a bare policy_name the existing entry is amended directly. The
	// binding lane below still runs — an assign with fs_roots both
	// amends the policy and binds it.
	if len(req.FSRoots) > 0 {
		if policyName == "" {
			return nil, fmt.Errorf("groups.assign: fs_roots amendment requires policy_name (roots live on the policy bundle)")
		}
		if req.Policy != nil {
			req.Policy.FSRoots = mergeFSRoots(req.Policy.FSRoots, req.FSRoots)
		} else {
			if _, err := h.amendPolicyFSRoots(policyName, req.FSRoots, true); err != nil {
				return nil, fmt.Errorf("groups.assign: %w", err)
			}
		}
		h.emitAudit(ctx, "groups.assign.fs_roots", subject, fmt.Sprintf("%s:+%v", policyName, req.FSRoots))
	}

	// Binding lane: policy must be named (validated above) and known.
	if policyName == "" {
		return nil, fmt.Errorf("groups.assign: policy or policy_name is required")
	}
	if err := h.applyPolicyBinding(subject, policyName, req.Policy, req.Scope, true); err != nil {
		return nil, fmt.Errorf("groups.assign: %w", err)
	}
	h.emitAudit(ctx, "groups.assign", subject, policyName)
	return map[string]any{
		"assigned":             true,
		"subject":              subject,
		"policy":               policyName,
		"effective_at_restart": true,
		"note":                 "existing sessions keep boot-time enforcement until restart",
	}, nil
}

// handleRemove removes a membership: the subject's binding for the named
// policy (or ALL its bindings when no policy is named), or clears its
// label membership. Gated identically to assign.
func (h *GroupsHandler) handleRemove(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cfg == nil {
		return nil, fmt.Errorf("groups.remove: config not available")
	}
	var req assignRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("groups.remove: %w", err)
	}
	subject, err := normalizeSubject(&req)
	if err != nil {
		return nil, fmt.Errorf("groups.remove: %w", err)
	}
	policyName := strings.TrimSpace(req.PolicyName)
	if req.Policy != nil {
		policyName = req.Policy.Name
	}

	if err := h.resolveCaller(ctx, &req); err != nil {
		if h.auditRefusal != nil {
			h.auditRefusal("remove", err.Error())
		}
		return nil, err
	}

	labels := labelMembership(&req, policyName)
	if len(labels) > 0 && policyName == "" {
		if err := h.setSubjectLabels(ctx, subject, nil); err != nil {
			return nil, fmt.Errorf("groups.remove: %w", err)
		}
		h.emitAudit(ctx, "groups.remove", subject, "cleared")
		return map[string]any{"removed": true, "subject": subject}, nil
	}

	// fs_roots REMOVE lane (owner ruling D1 feature, mirror of the
	// assign amendment): remove the listed roots from the named policy
	// WITHOUT touching the subject's binding. Requires a policy_name —
	// roots live on the policy bundle, not the binding.
	if len(req.FSRoots) > 0 {
		if policyName == "" {
			return nil, fmt.Errorf("groups.remove: fs_roots removal requires policy_name (roots live on the policy bundle)")
		}
		removed, err := h.amendPolicyFSRoots(policyName, req.FSRoots, false)
		if err != nil {
			return nil, fmt.Errorf("groups.remove: %w", err)
		}
		h.emitAudit(ctx, "groups.remove.fs_roots", subject, fmt.Sprintf("%s:-%v", policyName, req.FSRoots))
		return map[string]any{
			"removed":              true,
			"subject":              subject,
			"policy":               policyName,
			"fs_roots_removed":     removed,
			"effective_at_restart": true,
			"note":                 "existing sessions keep boot-time enforcement until restart",
		}, nil
	}

	if err := h.applyPolicyBinding(subject, policyName, nil, req.Scope, false); err != nil {
		return nil, fmt.Errorf("groups.remove: %w", err)
	}
	h.emitAudit(ctx, "groups.remove", subject, policyName)
	return map[string]any{
		"removed":              true,
		"subject":              subject,
		"policy":               policyName,
		"effective_at_restart": true,
		"note":                 "existing sessions keep boot-time enforcement until restart",
	}, nil
}

// labelMembership extracts requested group LABELS (C4 lane). Only present
// when the request carries an explicit groups list.
func labelMembership(req *assignRequest, policyName string) []string {
	if policyName != "" || req.Policy != nil {
		return nil
	}
	return nil
}

// setSubjectLabels routes a label mutation to the subject's native store:
// agent subjects -> AGENT.md frontmatter (parse round-trip writer);
// user subjects -> auth.Store.SetUserGroups. Unknown subjects error.
func (h *GroupsHandler) setSubjectLabels(ctx context.Context, subject string, labels []string) error {
	switch {
	case strings.HasPrefix(subject, "user:"):
		id := strings.TrimPrefix(subject, "user:")
		if h.users == nil {
			return fmt.Errorf("users store unavailable (multi-user disabled); user membership cannot be mutated")
		}
		if err := h.users.SetUserGroups(id, labels); err != nil {
			return err
		}
		return nil
	case strings.HasPrefix(subject, "agent:"):
		id := strings.TrimPrefix(subject, "agent:")
		path, ok := h.agentDefinitionPath(id)
		if !ok {
			return fmt.Errorf("agent %s: no AGENT.md definition found", id)
		}
		return groups.SetAgentGroups(path, labels)
	default:
		return fmt.Errorf("subject %q carries no label membership store (group labels are set on agent/user subjects)", subject)
	}
}

// agentDefinitionPath resolves an agent's AGENT.md (user tier first, then
// the bundled roster).
func (h *GroupsHandler) agentDefinitionPath(id string) (string, bool) {
	home := config.MeeptHome()
	return groups.AgentDefinitionPath(home, h.bundledAgentsDir, id)
}

// applyPolicyBinding mutates the in-memory binding table and persists the
// config atomically. assign=true adds (with policy upsert when a policy
// object rode the request); assign=false removes the subject's binding
// for policyName (or all its bindings when empty). Unknown policy on
// assign is an error (dangling bindings fail boot validation).
//
// M8/D-2 lock discipline: the table mutation AND the config marshal both
// happen under h.mu (marshal must see the mutated instant and pure CPU
// work under a mutex is fine), but the FILE WRITE happens outside the
// lock (AGENTS.md no-I/O-under-mutex rule; saveConfigAtomic's write side
// is CreateTemp/Write/Close/Chmod/Rename). Concurrency safety without
// holding the lock across the write: h.cfgSaveMu serializes writers so
// two interleaved mutations cannot land their file writes out of order
// (last-lock-winner); the bytes a writer puts in flight are always a
// complete superset-consistent instant of the config, so a reader of the
// file sees a valid config either way.
func (h *GroupsHandler) applyPolicyBinding(subject, policyName string, policy *groups.Policy, scope string, assign bool) error {
	h.mu.Lock()
	g := &h.cfg.Security.Groups

	// Policy upsert (assign with a policy object only).
	if assign && policy != nil {
		found := false
		for i := range g.Policies {
			if g.Policies[i].Name == policy.Name {
				g.Policies[i] = config.GroupsPolicyConfig{
					Name:           policy.Name,
					ToolsAllowed:   policy.ToolsAllowed,
					ToolsDenied:    policy.ToolsDenied,
					MemoryMaxScope: policy.MemoryMaxScope,
					FSRoots:        policy.FSRoots,
					NetworkClass:   policy.NetworkClass,
					AllowedModels:  policy.AllowedModels,
				}
				found = true
				break
			}
		}
		if !found {
			g.Policies = append(g.Policies, config.GroupsPolicyConfig{
				Name:           policy.Name,
				ToolsAllowed:   policy.ToolsAllowed,
				ToolsDenied:    policy.ToolsDenied,
				MemoryMaxScope: policy.MemoryMaxScope,
				FSRoots:        policy.FSRoots,
				NetworkClass:   policy.NetworkClass,
				AllowedModels:  policy.AllowedModels,
			})
		}
	}

	if assign {
		if policyName == "" {
			h.mu.Unlock()
			return fmt.Errorf("policy name is required")
		}
		known := false
		for _, p := range g.Policies {
			if p.Name == policyName {
				known = true
				break
			}
		}
		if !known {
			h.mu.Unlock()
			return fmt.Errorf("policy %q does not exist; define it before assigning", policyName)
		}
		if scope == "" {
			scope = "daemon"
		}
		// Duplicate binding is a no-op success (idempotent assign).
		for _, b := range g.Bindings {
			if b.Subject == subject && b.Policy == policyName {
				h.mu.Unlock()
				return nil
			}
		}
		// Copy-then-swap (issue #183): build a NEW slice rather than
		// appending in place so a concurrent reader never sees a
		// half-built list; the swap is a single pointer write under the
		// mutex.
		next := make([]config.GroupsBindingConfig, 0, len(g.Bindings)+1)
		next = append(next, g.Bindings...)
		next = append(next, config.GroupsBindingConfig{
			Subject: subject,
			Policy:  policyName,
			Scope:   scope,
		})
		g.Bindings = next
	} else {
		// Copy-then-swap (issue #183): filter a copy rather than
		// in-place (kept := g.Bindings[:0] aliasing) so the old slice
		// stays intact for any reader that already holds it.
		copies := append([]config.GroupsBindingConfig(nil), g.Bindings...)
		kept := make([]config.GroupsBindingConfig, 0, len(copies))
		removed := 0
		for _, b := range copies {
			match := b.Subject == subject && (policyName == "" || b.Policy == policyName)
			if match {
				removed++
				continue
			}
			kept = append(kept, b)
		}
		g.Bindings = kept
		if removed == 0 && policyName != "" {
			h.mu.Unlock()
			return fmt.Errorf("no binding of policy %q for %s", policyName, subject)
		}
	}

	// Persist (F3 legacy call shape rides this path too; cfgPath empty
	// keeps the mutation in-memory only — tests construct handlers
	// without a config path). Marshal UNDER the lock (the bytes must be
	// the post-mutation instant), then claim cfgSaveMu WHILE STILL
	// HOLDING mu (RG-3/R2-1: claiming after releasing mu leaves a
	// window where a slower earlier writer can land its write after
	// this one), release mu, and write outside it (M8/D-2): readers
	// never block on disk I/O, and writers land in mutation order.
	if h.cfgPath != "" {
		data, err := marshalConfigJSON(h.cfg)
		if err != nil {
			h.mu.Unlock()
			return fmt.Errorf("marshal groups config: %w", err)
		}
		h.cfgSaveMu.Lock()
		h.mu.Unlock()
		if err := h.persistLockedLockedConfig(data); err != nil {
			h.cfgSaveMu.Unlock()
			return fmt.Errorf("persist groups config: %w", err)
		}
		h.cfgSaveMu.Unlock()
	} else {
		h.mu.Unlock()
	}
	return nil
}

// persistLockedLockedConfig writes already-marshalled config bytes whose
// writer holds cfgSaveMu (claimed under mu before it was released — the
// RG-3 ordering) and releases NOTHING: the caller owns the save lock's
// release, because the write must complete while the claim is held and
// error paths differ per call site. Unexported so the ordering contract
// cannot be bypassed by accident.
func (h *GroupsHandler) persistLockedLockedConfig(data []byte) error {
	return atomicWrite(h.cfgPath, data) //nolint:mutexio // the caller holds cfgSaveMu (claimed under mu, RG-3): this exact write is what cfgSaveMu serializes
}

// marshalConfigJSON renders the live config as JSON bytes (the persist
// side of saveConfigAtomic, split out for M8/D-2 so groups mutations can
// run it UNDER h.mu — pure CPU — while the file write happens outside).
// Uses JSON (not JSON5) — the JSON5 loader accepts plain JSON, so the
// round-trip works.
func marshalConfigJSON(cfg *config.Config) ([]byte, error) {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return data, nil
}

// persistConfigAtomic writes already-marshalled config bytes to h.cfgPath
// atomically (temp file + rename) under cfgSaveMu. It serves two shapes:
//
//   - the INTRA-handler groups mutation path uses persistLockedLockedConfig
//     instead (the write half without re-taking the lock) because there the
//     writer claimed cfgSaveMu while still holding h.mu (RG-3/R2-1) —
//     re-taking it here would self-deadlock;
//   - STAND-ALONE writers (reasoning budgets via SaveConfigUnderHandlerMu,
//     and the persist-lock pins) call this directly with no ordering
//     counterpart: ordering against groups writers holds because every
//     groups writer claims cfgSaveMu under h.mu, so a stand-alone writer
//     that holds h.mu across its cfgSaveMu claim+write (the pin shape)
//     can never be overtaken.
//
// The write runs OUTSIDE h.mu so groups.list readers never block on disk
// I/O (M8/D-2).
func (h *GroupsHandler) persistConfigAtomic(data []byte) error {
	h.cfgSaveMu.Lock()
	defer h.cfgSaveMu.Unlock()
	return atomicWrite(h.cfgPath, data) //nolint:mutexio // cfgSaveMu serializes this exact write (M8/RG-3: ordered saves); no table lock is held here
}

// SaveConfigUnderHandlerMu is the reasoning handler's budget-save seam
// (RG-8/R2-2): it mutates nothing, but orders the caller's already-done
// marshal-then-write against every groups writer by claiming cfgSaveMu
// while the CALLER still holds GroupsHandler.mu (the caller acquires
// h.mu, marshals the post-mutation instant, then calls this). The shared
// lock is what makes the two handlers' meept.json5 writes mutually
// ordered; see GroupsHandler.cfgSaveMu for the ordering contract.
func (h *GroupsHandler) SaveConfigUnderHandlerMu(data []byte) error {
	h.cfgSaveMu.Lock()
	defer h.cfgSaveMu.Unlock()
	return atomicWrite(h.cfgPath, data) //nolint:mutexio // cfgSaveMu serializes this exact write (RG-8: the caller's marshal ran under h.mu before this call)
}

// mergeFSRoots unions two fs_root lists preserving order, trimming blanks
// and deduplicating (exact-string dedup — config roots are the operator's
// spellings; the fence side normalizes at check time).
func mergeFSRoots(existing, add []string) []string {
	out := make([]string, 0, len(existing)+len(add))
	seen := make(map[string]struct{}, len(existing)+len(add))
	for _, r := range append(append([]string{}, existing...), add...) {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if _, dup := seen[r]; dup {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	return out
}

// amendPolicyFSRoots mutates the named policy's fs_roots in the in-memory
// config table and persists atomically (same save path as bindings).
// add=true unions the roots in; add=false removes every exact match. An
// unknown policy is an error (mirrors the binding lane: no silent entry
// creation through the amendment path — define the policy first). Returns
// the number of roots added/removed. cfgPath empty keeps the mutation
// in-memory only (test shape).
//
// M8/D-2 lock discipline (same shape as applyPolicyBinding): mutate +
// marshal under h.mu, claim cfgSaveMu while still holding h.mu (RG-3),
// release, write the file outside both locks.
func (h *GroupsHandler) amendPolicyFSRoots(policyName string, roots []string, add bool) (int, error) {
	if h.cfg == nil {
		return 0, fmt.Errorf("config not available")
	}
	h.mu.Lock()
	g := &h.cfg.Security.Groups
	idx := -1
	for i := range g.Policies {
		if g.Policies[i].Name == policyName {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.mu.Unlock()
		return 0, fmt.Errorf("policy %q does not exist; define it before amending fs_roots", policyName)
	}
	before := len(g.Policies[idx].FSRoots)
	if add {
		g.Policies[idx].FSRoots = mergeFSRoots(g.Policies[idx].FSRoots, roots)
	} else {
		drop := make(map[string]struct{}, len(roots))
		for _, r := range roots {
			if r = strings.TrimSpace(r); r != "" {
				drop[r] = struct{}{}
			}
		}
		kept := make([]string, 0, before)
		for _, r := range g.Policies[idx].FSRoots {
			if _, gone := drop[r]; gone {
				continue
			}
			kept = append(kept, r)
		}
		g.Policies[idx].FSRoots = kept
	}
	changed := len(g.Policies[idx].FSRoots) - before
	if changed < 0 {
		changed = -changed
	}
	if h.cfgPath != "" {
		data, err := marshalConfigJSON(h.cfg)
		if err != nil {
			h.mu.Unlock()
			return 0, fmt.Errorf("marshal groups config: %w", err)
		}
		h.cfgSaveMu.Lock()
		h.mu.Unlock()
		if err := h.persistLockedLockedConfig(data); err != nil {
			h.cfgSaveMu.Unlock()
			return 0, fmt.Errorf("persist groups config: %w", err)
		}
		h.cfgSaveMu.Unlock()
	} else {
		h.mu.Unlock()
	}
	return changed, nil
}

// emitAudit lands one hash-chained membership-change record. Best-effort:
// a failed append logs via the refusal hook channel and never fails the
// mutation (the mutation already happened; failing it retroactively would
// lie about state).
func (h *GroupsHandler) emitAudit(ctx context.Context, action, subject, detail string) {
	if h.audit == nil {
		return
	}
	rec := auditlog.Record{
		Type:       "groups_membership_change",
		EmployeeID: subject,
		Payload: auditlog.SanitizePayload(map[string]any{
			"action":  action,
			"subject": subject,
			"target":  detail,
			"caller":  describeCaller(ctx, &assignRequest{}),
		}),
	}
	// auditlog.EmitContext threads the RPC request ctx into the hash-chain
	// Append (#270); the append stays best-effort — a failed/cancelled
	// append is logged via auditRefusal and never mutates the RPC answer.
	if err := h.audit.EmitContext(ctx, rec); err != nil {
		if h.auditRefusal != nil {
			h.auditRefusal(action, "audit append failed: "+err.Error())
		}
	}
}

// SortAdminAgents is a small helper for deterministic admin listings in
// tests/diagnostics.
func SortAdminAgents(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
