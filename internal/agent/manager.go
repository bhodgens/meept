// Package agent provides the agent loop implementation.
package agent

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"

	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/security"
)

// DetectionContext captures client-side context for session creation.
type DetectionContext struct {
	CWD               string   `json:"cwd,omitempty"`
	DetectedProjectID string   `json:"detected_project_id,omitempty"`
	CLIArgs           []string `json:"cli_args,omitempty"`
}

// Manager manages per-session AgentLoop instances.
type Manager struct {
	mu           sync.RWMutex
	loops        map[string]*AgentLoop // sessionID → loop
	sessionStore session.Store
	projectMgr   *project.ProjectManager
	// fenceFactory (bughunt H4/S-3, via SetSessionFenceFactory) arms the
	// #138 per-session jail on loops built by GetOrCreateWired. The
	// voice lane (loopTurnRunner.Run) and every other manager consumer
	// previously received clones carrying the template's UN-fenced base
	// checker — the chat/dispatch/step lanes fenced, these did not.
	// Nil (default/tests) keeps the legacy posture byte-identical: no
	// fence is ever installed by the manager itself.
	fenceFactory sessionFenceFactory
}

// ManagerConfig holds configuration for the manager.
type ManagerConfig struct {
	SessionStore session.Store
	ProjectMgr   *project.ProjectManager
}

// NewManager creates a new AgentLoop manager.
func NewManager(cfg ManagerConfig) *Manager {
	return &Manager{
		loops:        make(map[string]*AgentLoop),
		sessionStore: cfg.SessionStore,
		projectMgr:   cfg.ProjectMgr,
	}
}

// GetSessionLoop returns the cached loop for a session id (ok=false when
// none is cached). The #304 confirm lane reads loops through this — the
// parked row's executor lives on the loop the session's turn ran on,
// never on a freshly created one.
func (m *Manager) GetSessionLoop(sessionID string) (*AgentLoop, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	loop, ok := m.loops[sessionID]
	return loop, ok
}

// SetConfirmSink arms the #304 confirm sink on the template loop AND on
// every cached loop, and — critically — on every loop this manager
// BUILDS from now on (GetOrCreateWired mirrors it from the template at
// creation, but clones built before this call would otherwise keep the
// legacy hard-deny). Nil-safe per setter convention.
func (m *Manager) SetConfirmSink(reg *ConfirmPendingRegistry) {
	if m == nil || reg == nil {
		return
	}
	m.mu.RLock()
	loops := make([]*AgentLoop, 0, len(m.loops))
	for _, l := range m.loops {
		loops = append(loops, l)
	}
	m.mu.RUnlock()
	for _, l := range loops {
		l.SetConfirmSink(reg)
	}
}

// GetOrCreate returns existing loop or creates new one for session.
// workingDir is the project path for agent execution context.
func (m *Manager) GetOrCreate(sessionID string, workingDir string, opts ...LoopOption) (*AgentLoop, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Return existing
	if loop, ok := m.loops[sessionID]; ok {
		return loop, nil
	}

	// Validate inputs
	if sessionID == "" {
		return nil, fmt.Errorf("sessionID required")
	}
	if workingDir == "" {
		return nil, fmt.Errorf("workingDir required")
	}

	// Create new loop with explicit session context
	loop := NewAgentLoop(sessionID, workingDir, opts...)
	m.loops[sessionID] = loop

	return loop, nil
}

// cacheKey namespaces the session-loop map by agent identity. Loops built
// from the daemon template (agentID "" or "default" — the ChatHandler
// interactive lane) keep the legacy bare-session key; loops built from a
// real registry agent spec get a per-(session, agent) key.
//
// Why this exists (named-agent routing): with a bare-session key, "have bob
// ..." on a conversation whose loop was first created for the chat template
// returned the CACHED chat loop — the turn executed with the wrong persona
// and, worse, the wrong AgentSpec, so an executor: acp target never entered
// the ACP branch and the reply silently came from the local LLM loop. The
// agent's spec/tool grants are loop identity, not session identity. Two
// agents alternating on one conversation no longer evict/rebuild each
// other's loop (each key is built once and reused).
func cacheKey(sessionID, templateAgentID string) string {
	if templateAgentID == "" || templateAgentID == "default" {
		return sessionID
	}
	return sessionID + "\x00" + templateAgentID
}

// SetSessionFenceFactory wires the factory that mints a FRESH,
// session-owned fence stage for every loop GetOrCreateWired builds
// (bughunt H4/S-3): the voice lane and the employee clone path take their
// loops from this manager, so the #138 per-session jail must arm HERE,
// at the shared construction point, exactly like the ChatHandler and
// Dispatcher sites. A nil factory (the default) keeps the legacy
// posture: GetOrCreateWired installs no fence itself. Mirrors
// ChatHandler.SetSessionFenceFactory / Dispatcher.SetSessionFenceFactory.
func (m *Manager) SetSessionFenceFactory(factory sessionFenceFactory) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.fenceFactory = factory
	m.mu.Unlock()
}

// GetOrCreateWired returns an existing loop for (sessionID, template-agent),
// or creates a new one whose configuration (LLM client, tools, skills,
// hooks) is mirrored from template. The template is typically the daemon's
// singleton AgentLoop or a registry agent loop.
//
// workingDir is the project directory for the new loop; it overrides any
// value on the template (per-session isolation). All other config is copied
// via template.ConfigSnapshot().
//
// Bughunt H4/S-3: a newly created loop arms the per-session fence through
// composeLoopFence when a factory is wired (SetSessionFenceFactory) — the
// same compose the chat/dispatch lanes run, so the session jail AND the
// additive group fs_roots fence engage on voice/employee lanes too. The
// per-session --nofence override is honored from the session row when the
// session store is wired; an unwired store or an unknown session id falls
// back to the fence-on posture (fail closed, never open). Cached loops are
// returned untouched: they were armed at creation under the same rule.
func (m *Manager) GetOrCreateWired(sessionID, workingDir string, template *AgentLoop) (*AgentLoop, error) {
	// Collect stale loop under lock, Close it outside lock (CLAUDE.md mutex scope rule).
	var staleLoop *AgentLoop

	key := cacheKey(sessionID, template.GetAgentID())

	func() {
		m.mu.Lock()
		defer m.mu.Unlock()

		if loop, ok := m.loops[key]; ok {
			// BUG FIX: If the session's project changed (workingDir differs from
			// the cached loop's), evict the stale loop and create a fresh one.
			// Without this, /project set would keep using the old project's
			// working directory for the rest of the session.
			if loop.GetWorkingDir() != workingDir {
				slog.Default().Info("evicting session-scoped loop: project changed",
					"session", sessionID,
					"old_working_dir", loop.GetWorkingDir(),
					"new_working_dir", workingDir,
				)
				staleLoop = loop
				delete(m.loops, key)
				// Fall through to create a new loop
			} else {
				return
			}
		} else {
			return
		}
	}()

	// Close the stale loop outside the mutex — Close() calls wg.Wait() which blocks.
	// The mutexio analyzer is static and can't see the IIFE scope boundary, so suppress.
	// BUGHUNT 2026-11-24 H8: this used to be an unconditional inline
	// Close(). GetOrCreateWired is the PRODUCTION chat path
	// (ChatHandler:4142), so a /project set mid-turn closed the loop the
	// turn was executing on — the exact hazard 8af54fe5 fixed in the two
	// fallback scoped caches but missed here. The shared helper closes
	// inline when idle and defers (bounded waiter) when a turn is active.
	if staleLoop != nil {
		closeStaleScopedLoop(staleLoop, slog.Default(), sessionID) //nolint:mutexio // staleLoop is collected outside lock scope
	}

	// Bughunt H4/S-3: resolve the per-session --nofence override BEFORE
	// taking m.mu. mutexio rule (no I/O under mutex): sessionStore.Get
	// reads the store's own lock, so the lookup runs outside m.mu — the
	// value is a stable session-row flag read once at loop creation.
	noFence := false
	if m.sessionStore != nil {
		if sess := m.sessionStore.Get(sessionID); sess != nil { //nolint:mutexio // store's own lock; m.mu not held yet
			noFence = sess.NoFence
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if loop, ok := m.loops[key]; ok {
		return loop, nil
	}
	if sessionID == "" {
		return nil, fmt.Errorf("sessionID required")
	}
	if workingDir == "" {
		return nil, fmt.Errorf("workingDir required")
	}
	if template == nil {
		return nil, fmt.Errorf("template loop required")
	}

	opts := template.ConfigSnapshot()
	loop := NewAgentLoop(sessionID, workingDir, opts...)
	// Bughunt H4/S-3: arm the per-session fence on the freshly built
	// loop — the voice lane (loopTurnRunner.Run) and the employee clone
	// path run their turns on THIS loop with no other fence arm site.
	// Same compose the chat/dispatch lanes use: session jail + additive
	// group fs_roots in one pass. An unwired store or an unknown id keeps
	// the fence ON (fail closed). A nil factory leaves the loop's
	// checker untouched (legacy posture, byte-identical).
	if m.fenceFactory != nil {
		// composeLoopFence refuses a nil base (returns nil), which would
		// silently leave a nil-checker template UNFENCED. A checker-less
		// template gets a fresh empty base — the fence then rides on it
		// (fail closed: the jail exists even when no allowed_paths globs
		// are configured).
		base := loop.security
		if base == nil {
			base = security.NewPermissionChecker(security.Config{})
		}
		if fence := composeLoopFence(base, m.fenceFactory, workingDir, noFence, sessionID, loop.GroupResolution()); fence != nil {
			loop.SetSecurityChecker(fence)
		}
	}
	// #304: mirror the confirm sink from the template's executor. The
	// daemon arms the sink ON THE TEMPLATE at boot (Manager.SetConfirmSink
	// covers cached loops; this covers every loop built after); a template
	// without a sink leaves the clone on the legacy hard-deny posture.
	if template != nil {
		if reg := template.ConfirmPending(); reg != nil {
			loop.SetConfirmSink(reg)
		}
	}
	m.loops[key] = loop
	return loop, nil
}

// Get returns existing loop without creating.
func (m *Manager) Get(sessionID string) (*AgentLoop, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	loop, ok := m.loops[sessionID]
	return loop, ok
}

// Remove deletes a loop from the manager.
func (m *Manager) Remove(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.loops, sessionID)
}

// List returns all managed loops (for debugging/monitoring).
func (m *Manager) List() map[string]*AgentLoop {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]*AgentLoop, len(m.loops))
	maps.Copy(result, m.loops)
	return result
}

// LoopsForTask returns all AgentLoops whose currentTaskID matches the given
// taskID. Used by the daemon's phase-transition hook to advance budget
// hierarchies only on loops actually working on the transitioning task.
// Returns nil if no loops match. Safe for concurrent use.
func (m *Manager) LoopsForTask(taskID string) []*AgentLoop {
	if taskID == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*AgentLoop
	for _, loop := range m.loops {
		if loop == nil {
			continue
		}
		loop.mu.RLock()
		match := loop.currentTaskID == taskID
		loop.mu.RUnlock()
		if match {
			result = append(result, loop)
		}
	}
	return result
}

// ResolveProjectPath looks up a project's LocalPath by its ID using the
// project manager wired into the Manager. Returns empty string if the
// project manager is nil, the project ID is empty, or the lookup fails.
// This is used to recover the working directory for legacy sessions that
// have a ProjectID but no ProjectPath (pre-fix sessions).
func (m *Manager) ResolveProjectPath(ctx context.Context, projectID string) string {
	if m == nil || m.projectMgr == nil || projectID == "" {
		return ""
	}
	p, err := m.projectMgr.Get(ctx, projectID)
	if err != nil || p == nil {
		return ""
	}
	return p.LocalPath
}
