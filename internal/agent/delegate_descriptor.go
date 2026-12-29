package agent

// delegate_descriptor.go implements the B6 durable child descriptor and the
// cold-resume path (01-delegation leaf 06). A ChildDescriptor is a versioned,
// JSON-durable snapshot of a delegated child (mode/provider/model/reasoning/
// persona/seed) stamped onto every spawn's ChildRecord and persisted through
// the daemon-owned session store. DelegateManager.Resume re-spawns an
// interrupted/idle child from its durable descriptor — replaying its frozen
// fork seed and re-pinning its model/route — without loading a live Agent.
//
// Contract: .hermes/contracts/01-delegation.md B6; leaf
// docs/plans/20261102-dsh-convergence/01-delegation/06-descriptor-resume.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/id"
)

// childDescriptorVersion is the only descriptor version this build understands.
// A descriptor stamped by a future build (version > 2) is rejected on
// UnmarshalChildDescriptor / Validate rather than silently resumed with wrong
// semantics (same posture as the session schema_version contract).
//
// Version history:
//
//	1 — original B6 shape (SeedPayload brief only, no fork-seed snapshot).
//	2 — adds SeedMessages: the bounded parent-context fork seed captured at
//	    spawn, so cold resume replays the seed a v1 descriptor lost. v1
//	    descriptors remain valid and resume brief-only (identical to pre-v2
//	    behavior), matching the version-pinning pattern: old versions stay
//	    READABLE, only future versions are rejected.
const childDescriptorVersion = 2

// Descriptor seed bounds. The fork seed can be large (the parent's whole
// completed-turn transcript); the durable descriptor must stay bounded, so the
// capture keeps at most the LAST seedDescriptorMaxMessages messages under
// seedDescriptorMaxBytes total (newest context first — the tail of the
// transcript is what orients the child). Bounds are descriptor-local constants
// (no config knob): consistent with the descriptor's existing fixed-shape
// posture, and the in-memory record keeps the FULL seed for the live run.
const (
	seedDescriptorMaxMessages = 40
	seedDescriptorMaxBytes    = 128 * 1024
)

// captureSeed materializes the spawn-time fork seed into the descriptor
// (bounded; newest-tail kept). nil/empty seed is a no-op (spawn-mode and
// degraded-fork children carry no seed).
//
// C7: the shrink boundary is aligned to a TURN boundary. A blind front-drop
// can leave a tool-role result as the seed's FIRST message (its preceding
// assistant tool_calls dropped), and the resumed child's first LLM call then
// 400s (tool result with no preceding tool call). The shrink drops whole
// turns: it walks forward from the cut using lastCompletedTurn on the
// remaining suffix until both caps fit, so the kept seed always starts on a
// non-tool message with balanced tool calls.
func (d *ChildDescriptor) captureSeed(seed []llm.ChatMessage) {
	if len(seed) == 0 {
		return
	}
	msgs := append([]llm.ChatMessage(nil), seed...)
	// Keep the newest whole turns under both caps. lastCompletedTurn finds
	// the LAST balanced cut; the shrink needs the LARGEST balanced cut that
	// FITS the caps, so it re-cuts on the prefix progressively: drop the
	// head turn-by-turn until the suffix fits, keeping turn alignment.
	for len(msgs) > seedDescriptorMaxMessages || seedJSONBytes(msgs) > seedDescriptorMaxBytes {
		// Find the smallest balanced cut > 0 (the first completed turn's
		// end): dropping exactly one head turn per iteration keeps the
		// remainder's tool calls balanced (cut points are balanced
		// prefixes).
		cut := -1
		outstanding := make(map[string]struct{}, 8)
		for i, m := range msgs {
			if len(m.ToolCalls) > 0 {
				for _, tc := range m.ToolCalls {
					outstanding[tc.ID] = struct{}{}
				}
			}
			if m.Role == llm.RoleTool && m.ToolCallID != "" {
				delete(outstanding, m.ToolCallID)
			}
			if m.Role == llm.RoleAssistant && len(outstanding) == 0 {
				cut = i + 1
				break
			}
		}
		if cut <= 0 {
			// No complete head turn in the remainder: drop leading messages
			// up to the next non-tool message (never leave an orphan tool
			// result as the seed's head) and re-check the caps.
			drop := 0
			for drop < len(msgs) && msgs[drop].Role == llm.RoleTool {
				drop++
			}
			if drop == 0 {
				drop = 1 // assistant/user head still over-cap: drop it
			}
			msgs = msgs[drop:]
			if len(msgs) == 0 {
				break
			}
			continue
		}
		msgs = msgs[cut:]
	}
	if len(msgs) == 0 {
		return
	}
	// Final safety: the seed must never START on an orphan tool result (a
	// tool result whose assistant tool_calls precede the seed). The turn-
	// aligned shrink above guarantees it structurally; this drops any
	// leading tool messages defensively.
	for len(msgs) > 0 && msgs[0].Role == llm.RoleTool {
		msgs = msgs[1:]
	}
	if len(msgs) == 0 {
		return
	}
	d.SeedMessages = msgs
	if d.Version < childDescriptorVersion {
		d.Version = childDescriptorVersion
	}
}

// seedJSONBytes sizes a seed snapshot the way it will be serialized (JSON
// encode), so the byte budget matches the durable payload, not a heuristic.
func seedJSONBytes(msgs []llm.ChatMessage) int {
	raw, err := json.Marshal(msgs)
	if err != nil {
		// Unencodable seed can never be persisted; report oversize so the
		// shrink loop drops messages until it empties.
		return seedDescriptorMaxBytes + 1
	}
	return len(raw)
}

// validateChildDescriptor enforces the B6 descriptor contract: the version
// must be a readable one (1 = pre-seed, 2 = carries the bounded fork-seed
// snapshot) and the mode must be present. Mode is the one field every
// legitimate descriptor must carry; Provider/AgentModel/etc. are routing pins
// that may legitimately be empty for the identity-route default.
func validateChildDescriptor(d ChildDescriptor) error {
	if d.Version < 1 || d.Version > childDescriptorVersion {
		return fmt.Errorf("unsupported child descriptor version %d (build supports 1..%d)", d.Version, childDescriptorVersion)
	}
	if d.Mode == "" {
		return fmt.Errorf("child descriptor: mode is required")
	}
	return nil
}

// MarshalChildDescriptor serializes a descriptor to its durable JSON form. It is
// strict: an invalid descriptor (wrong version or missing mode) refuses to
// marshal so a corrupt record can never be persisted.
func MarshalChildDescriptor(d ChildDescriptor) ([]byte, error) {
	if err := validateChildDescriptor(d); err != nil {
		return nil, err
	}
	return json.Marshal(d)
}

// ErrDescriptorUnknownVersion reports a descriptor from an unsupported (newer)
// build. It is returned by UnmarshalChildDescriptor so callers can distinguish
// a version mismatch from malformed JSON.
var ErrDescriptorUnknownVersion = fmt.Errorf("child descriptor: unsupported version")

// UnmarshalChildDescriptor rehydrates a descriptor from its durable JSON form.
// It is strict: an unknown/newer version is an error (never silently downgraded
// or resumed with wrong semantics). Older-but-readable versions (v1) unmarshal
// fine — they simply carry no SeedMessages and resume brief-only. Malformed
// JSON is also an error.
func UnmarshalChildDescriptor(b []byte) (ChildDescriptor, error) {
	var d ChildDescriptor
	if err := json.Unmarshal(b, &d); err != nil {
		return ChildDescriptor{}, fmt.Errorf("child descriptor: %w", err)
	}
	if d.Version < 1 || d.Version > childDescriptorVersion {
		return ChildDescriptor{}, fmt.Errorf("%w: got %d, build supports 1..%d", ErrDescriptorUnknownVersion, d.Version, childDescriptorVersion)
	}
	return d, nil
}

// descriptorFromRecord normalizes a ChildRecord into a durable ChildDescriptor,
// filling any gaps from the record so a descriptor factory that left a field
// empty still yields a persistable, valid descriptor. The seed payload is taken
// from the record's Descriptor when present (capture-once, B2), else falls back
// to the recorded result/mode as available.
func descriptorFromRecord(rec ChildRecord) ChildDescriptor {
	d := rec.Descriptor
	if d.Version == 0 {
		d.Version = childDescriptorVersion
	}
	if d.Mode == "" {
		d.Mode = rec.Mode
	}
	if d.ParentSessionID == "" {
		d.ParentSessionID = rec.ParentSessionID
	}
	if d.Provider == "" && rec.Provider != "" {
		d.Provider = rec.Provider
	}
	if d.AgentProvider == "" && rec.Provider != "" && rec.Mode != "acp" {
		d.AgentProvider = rec.Provider
	}
	if d.AgentModel == "" {
		d.AgentModel = rec.Model
	}
	if d.Reasoning == "" {
		d.Reasoning = rec.ReasoningEffort
	}
	if d.Budget == nil && rec.Budget != nil {
		b := *rec.Budget
		d.Budget = &b
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = rec.CreatedAt
	}
	return d
}

// ErrChildNotResumable is returned by Resume when the child's current state
// does not permit a cold resume (e.g. it is already running or completed).
var ErrChildNotResumable = errors.New("delegate: child not resumable")

// ChildDescriptorLister is the optional enumeration capability a durable
// store may expose for the daemon's startup cold-resume sweep (C13). Both
// production stores (session.SQLiteStore / session.MemoryStore) satisfy it;
// session.Store itself does not require it, so test fakes stay untouched.
type ChildDescriptorLister interface {
	ListChildDescriptors(ctx context.Context) ([]session.ChildDescriptorRecord, error)
}

// ResumeInFlightDescriptors scans the durable child-descriptor store for
// in-flight rows (state running/interrupted — a child executing or cancelled
// when its parent/daemon died) and cold-resumes each, up to maxResumeSweep.
// This is the production entry point for the startup sweep (C13): without it
// the cold-resume machinery is unreachable after a restart.
//
// Contract: bounded (maxResumeSweep rows per call), logged, best-effort — a
// row that cannot be resumed (corrupt descriptor, unknown agent, parent
// mismatch) is logged at Warn and skipped, never fatal to the sweep or the
// daemon boot. Resumed children settle asynchronously like any other child.
// parentSessionID is passed through to Resume verbatim ("" = skip the
// parent-match check — the sweep runs with daemon authority at boot).
func (m *DelegateManager) ResumeInFlightDescriptors(ctx context.Context, parentSessionID string) (resumed []string, failed []string) {
	lister, ok := m.store.(ChildDescriptorLister)
	if !ok || m.store == nil {
		return nil, nil
	}
	rows, err := lister.ListChildDescriptors(ctx)
	if err != nil {
		m.log().Warn("delegate resume sweep: list failed", "error", err)
		return nil, nil
	}
	for _, row := range rows {
		if len(resumed) >= maxResumeSweep {
			m.log().Warn("delegate resume sweep: cap reached; remaining in-flight rows left for manual resume",
				"cap", maxResumeSweep)
			break
		}
		switch ChildState(row.State) {
		case ChildStateRunning, ChildStateInterrupted:
			// in-flight: eligible for cold resume
		default:
			continue
		}
		if _, err := m.Resume(ctx, parentSessionID, row.ChildID); err != nil {
			m.log().Warn("delegate resume sweep: cold resume failed",
				"child_id", row.ChildID, "state", row.State, "error", err)
			failed = append(failed, row.ChildID)
			continue
		}
		m.log().Info("delegate resume sweep: cold-resumed in-flight child",
			"child_id", row.ChildID, "state", row.State, "agent_id", row.AgentID)
		resumed = append(resumed, row.ChildID)
	}
	return resumed, failed
}

// maxResumeSweep bounds one startup sweep's cold resumes (C13: "bounded").
const maxResumeSweep = 32

// ErrResumeParentMismatch is returned by Resume when the caller is not the
// child's parent session. Auth contract: only the parent may resume a child.
var ErrResumeParentMismatch = errors.New("delegate: resume denied: caller is not the child's parent")

// Resume re-spawns an interrupted/idle child from its durable descriptor. It
// works in two layers:
//
//   - Live: the child still exists in this daemon run -> it must be in an
//     Interrupted (or Pending) state, and it is re-run under its recorded
//     descriptor.
//   - Cold: the child's record is gone from the run-state (parent/daemon
//     restart) -> it is rehydrated from the durable store, re-registered under
//     its original childID, and re-run from its persisted descriptor. The
//     durable record's OWN state gates the resume exactly like the live path
//     (C5): only Interrupted/Pending rows are resumable — a terminal
//     (completed/failed) row is refused, so a completed child can never
//     re-execute from its frozen seed.
//
// Both paths replay the frozen fork seed — the descriptor's SeedMessages
// snapshot when present (v2, stamped onto the child's conversation before the
// first turn), else brief-only as v1 always did — re-pin the descriptor's
// model/route, set the record back to running, and re-publish the settlement
// on completion. Only the parent (record.ParentSessionID == caller) may resume.
//
// Claiming (C11): the in-map claim happens atomically under the manager lock
// inside resumeRegister — the first Resume inserts the running entry before
// launching the goroutine; a concurrent second caller observes the entry and
// joins the existing execution instead of double-spawning.
func (m *DelegateManager) Resume(ctx context.Context, parentSessionID, childID string) (DelegateResult, error) {
	// C11 claim reservation: taken BEFORE any lookup/store read and held
	// until the run is registered (or the resume fails), so two concurrent
	// post-restart Resumes can never both reach the execution launch —
	// the map-insert claim inside resumeRegister alone is too late (both
	// callers pass Lookup/store before either inserts).
	m.mu.Lock()
	if _, claimed := m.resuming[childID]; claimed {
		m.mu.Unlock()
		return DelegateResult{}, fmt.Errorf("delegate: resume: child %s is already being resumed", childID)
	}
	if m.resuming == nil {
		m.resuming = make(map[string]struct{})
	}
	m.resuming[childID] = struct{}{}
	m.mu.Unlock()
	releaseClaim := func() {
		m.mu.Lock()
		delete(m.resuming, childID)
		m.mu.Unlock()
	}

	// Live path.
	if rec, ok := m.Lookup(childID); ok {
		res, err := m.resumeRecord(ctx, parentSessionID, rec)
		if err != nil {
			releaseClaim()
		}
		// Success: the C11 claim is SUPERSEDED by the children-map entry
		// (resumeRegister inserted the running entry before returning), so
		// the reservation must be released here too. Keeping it held made
		// every future Resume of the child refuse with "already being
		// resumed" after one success + later cancel (R3 regression): the
		// stale claim outlived the run it guarded.
		return res, err
	}
	// Cold path: rehydrate from the durable store.
	if m.store == nil {
		releaseClaim()
		return DelegateResult{}, ErrChildNotFound
	}
	stored, err := m.store.GetChildDescriptor(ctx, childID)
	if err != nil {
		releaseClaim()
		if errors.Is(err, session.ErrChildDescriptorNotFound) {
			return DelegateResult{}, ErrChildNotFound
		}
		return DelegateResult{}, fmt.Errorf("delegate: resume: load %s: %w", childID, err)
	}
	// C5: the durable row's state is authoritative — enforce the same
	// resumable-state contract the live path enforces (Interrupted/Pending
	// only). Without this gate a completed child would re-execute from its
	// frozen seed on every cold resume.
	switch ChildState(stored.State) {
	case ChildStateInterrupted, ChildStatePending:
		// resumable
	case "":
		// A legacy row with no state recorded: treat as pending (the
		// schema default), resumable.
	default:
		releaseClaim()
		return DelegateResult{}, fmt.Errorf("%w: %s is in state %s", ErrChildNotResumable, childID, stored.State)
	}
	d, err := UnmarshalChildDescriptor(stored.DescriptorJSON)
	if err != nil {
		releaseClaim()
		return DelegateResult{}, fmt.Errorf("delegate: resume: %w", err)
	}
	rec := ChildRecord{
		ChildID:         stored.ChildID,
		ParentSessionID: stored.ParentSessionID,
		Mode:            d.Mode,
		Model:           d.AgentModel,
		Provider:        d.Provider,
		ReasoningEffort: d.Reasoning,
		ConversationID:  id.Generate("delegate-"),
		State:           ChildStatePending,
		CreatedAt:       stored.CreatedAt,
		Descriptor:      d,
		Budget:          d.Budget,
	}
	// AgentID is recovered from the durable record (persisted alongside the
	// descriptor) — and PRESERVED on the resume-time persist (C12): the
	// upsert replaces every column, so an omitted AgentID would blank the
	// NOT NULL DEFAULT '' column and permanently refuse any second resume.
	rec.AgentID = stored.AgentID
	// C17: the spawn-request context rides the descriptor fields; the resume
	// brief is re-rendered through childPrompt (spawn context + Context
	// prefix + output_schema directive) exactly like a fresh fork's.
	rec.Context = d.Context
	rec.OutputSchema = d.OutputSchema
	res, err := m.resumeRegister(ctx, parentSessionID, rec, d, stored.AgentID)
	if err != nil {
		releaseClaim()
	}
	return res, err
}

// resumeRegister registers a child under its original childID and launches the
// resume run. It is the shared tail of both the live and cold Resume paths.
func (m *DelegateManager) resumeRegister(ctx context.Context, parentSessionID string, rec ChildRecord, d ChildDescriptor, agentID string) (DelegateResult, error) {
	// Auth: only the parent may resume.
	if parentSessionID != "" && rec.ParentSessionID != parentSessionID {
		return DelegateResult{}, ErrResumeParentMismatch
	}
	payload := d.SeedPayload
	if payload == "" {
		return DelegateResult{}, fmt.Errorf("%w: %s has no seed payload to resume", ErrChildNotResumable, rec.ChildID)
	}
	// Cold-resume seed carry: a v2 descriptor holds the spawn-time fork seed,
	// so the resumed child replays the parent-context seed the original had
	// instead of only the brief. The restored snapshot rides the record like
	// a fresh spawn's; resumeChild re-stamps it through the seedWriter and
	// prepends the same fork preamble.
	if len(d.SeedMessages) > 0 {
		rec.seed = append([]llm.ChatMessage(nil), d.SeedMessages...)
		m.log().Debug("delegate resume: restored fork seed from descriptor",
			"child_id", rec.ChildID,
			"seed_messages", len(rec.seed),
			"seed_bytes", seedJSONBytes(rec.seed))
	}
	if agentID != "" {
		rec.AgentID = agentID
	}
	if rec.AgentID == "" {
		return DelegateResult{}, fmt.Errorf("%w: %s has no agent to resume", ErrChildNotResumable, rec.ChildID)
	}

	// Canonicalize the parent session id (descriptors written from a
	// conversation-id caller would otherwise carry conv-* into the lineage
	// join). Best-effort and unchanged for an unknown id.
	rec.ParentSessionID = m.canonicalParentSessionID(rec.ParentSessionID)
	d.ParentSessionID = rec.ParentSessionID
	rec.Descriptor.ParentSessionID = rec.ParentSessionID

	// Cold resume mints a fresh delegate-* conversation id with no sessions
	// row; mint its backing row (origin agent + delegate lineage) so the
	// child_descriptors.session_id join points at a real row. Mint-branch
	// only, matching Spawn; acp children run through the persona lane.
	if rec.Mode != "acp" && m.ensureChildSessionRow(rec.ConversationID, rec.AgentID) {
		m.stampChildSessionParent(rec.ConversationID, rec.ParentSessionID)
	}

	// Re-register / update to running under the SAME childID. The map write
	// is the RESUME CLAIM (C11): it happens atomically under the lock before
	// any goroutine launches, so a concurrent second Resume observes the
	// claimed entry and is refused with a clear error instead of
	// double-executing the child (the first execution owns the settle).
	//
	// SUPERSEDE (R3-1): inserting the children entry also releases the
	// Resume entry claim in the SAME critical section. The claim's job is
	// only to serialize pre-registration; once the entry exists, the entry's
	// own running/settled state gates every future Resume. Returning with
	// the claim still held permanently refused all later Resumes of the
	// child ("already being resumed") after one success + later cancel.
	m.mu.Lock()
	if e, exists := m.children[rec.ChildID]; exists {
		if e.rec.State == ChildStateRunning && !e.settled {
			m.mu.Unlock()
			return DelegateResult{}, fmt.Errorf("delegate: resume: child %s is already resuming/running", rec.ChildID)
		}
		// A stale terminal/interrupted entry is replaced by the claim.
	}
	delete(m.resuming, rec.ChildID)
	ctx2, cancel := context.WithCancel(ctx)
	e := &childEntry{rec: rec, settle: make(chan struct{}), cancel: cancel}
	e.rec.State = ChildStateRunning
	m.children[rec.ChildID] = e
	m.mu.Unlock()

	// Mark the durable record running (best-effort; the settle path
	// overwrites). AgentID is carried (C12): the store upsert replaces every
	// column, so omitting it would blank the agent_id column and make the
	// NEXT cold resume permanently refuse ("no agent to resume").
	// SessionID is carried too (C-E1): the child_descriptors.session_id join
	// column must name the RESUMED child's conversation id from this
	// running-state persist onward, not the stale id the killed run left
	// behind. The store's upsert preserves a previously recorded non-empty
	// session id only when the incoming value is empty (leaf 05/01), so the
	// explicit stamp updates it to the resumed conversation id.
	if m.store != nil {
		dRunning := rec.Descriptor
		dRunning.Version = childDescriptorVersion
		_ = m.store.SaveChildDescriptor(ctx, session.ChildDescriptorRecord{
			ChildID:         rec.ChildID,
			ParentSessionID: rec.ParentSessionID,
			SessionID:       rec.ConversationID,
			AgentID:         agentID,
			State:           string(ChildStateRunning),
			DescriptorJSON:  mustDescriptorJSON(dRunning, rec),
			CreatedAt:       rec.CreatedAt,
		})
	}

	if m.reg != nil {
		go m.resumeChild(ctx2, rec.ChildID, rec, payload)
	} else {
		go func() { <-ctx2.Done() }()
	}
	return DelegateResult{AgentID: rec.AgentID, ChildID: rec.ChildID, Status: "running", Success: true}, nil
}

// resumeRecord is the live-path Resume tail: validates the child's state
// (Interrupted/Pending only) and re-reads its descriptor.
func (m *DelegateManager) resumeRecord(ctx context.Context, parentSessionID string, rec ChildRecord) (DelegateResult, error) {
	switch rec.State {
	case ChildStateInterrupted, ChildStatePending:
		// resumable
	default:
		return DelegateResult{}, fmt.Errorf("%w: %s is in state %s", ErrChildNotResumable, rec.ChildID, rec.State)
	}
	// Auth checked inside resumeRegister (shared with cold path).
	return m.resumeRegister(ctx, parentSessionID, rec, descriptorFromRecord(rec), rec.AgentID)
}

// resumeChild executes a resuming child. It replays the frozen seed snapshot
// (SeedMessages, restored from the descriptor onto the record by
// resumeRegister) exactly like a fresh spawn's runChild: the conversation is
// re-stamped via the seedWriter and the fork preamble precedes the brief —
// the resume replays the SNAPSHOT, never a re-fork of the parent's newer
// history. It settles exactly like a fresh spawn.
func (m *DelegateManager) resumeChild(ctx context.Context, childID string, rec ChildRecord, seedPayload string) {
	defer func() {
		if r := recover(); r != nil {
			m.settle(childID, ChildStateFailed, "", fmt.Sprintf("delegate child resume panicked: %v", r))
		}
	}()
	if rec.Mode == "acp" {
		m.resumeACPChild(ctx, childID, rec, seedPayload)
		return
	}
	if m.reg == nil { // unwired registry: leave the child in flight
		return
	}
	// Re-arm the per-child budget guards on the resume run (2026-12-02
	// stall watchdog): the descriptor carried the spawn budget, so the
	// resumed child gets the same stall window + tool-call guard as the
	// original run (nil budget = no stamp = legacy posture).
	ctx = ContextWithDelegateBudget(ctx, rec.Budget)
	spec, ok := m.reg.GetSpec(rec.AgentID)
	if !ok {
		m.settle(childID, ChildStateFailed, "", "agent not found: "+rec.AgentID)
		return
	}
	// Re-stamp the parent-context seed onto the child's conversation BEFORE
	// the first turn and prepend the fork preamble (same path as runChild).
	// The brief rides the recorded SeedPayload; the seed carries the parent
	// context. A seed-less resume (v1 descriptor / spawn-mode child) runs the
	// plain payload byte-identically.
	//
	// C17: the brief itself is re-rendered through the SAME childPrompt
	// pipeline a fresh spawn uses (spawn-context render + optional Context
	// prefix + optional output_schema directive), so a resumed child's brief
	// carries the spawn context and the JSON output instruction the original
	// spawn had. Pre-C17 descriptors (no Context, no OutputSchema) render
	// identically to the old raw-payload path (their payload was already the
	// rendered spawn brief).
	fullMessage, err := m.childPrompt(rec, DelegateRequest{
		Message:      seedPayload,
		Context:      rec.Context,
		OutputSchema: rec.OutputSchema,
	})
	if err != nil {
		m.settle(childID, ChildStateFailed, "", err.Error())
		return
	}
	if len(rec.seed) > 0 {
		if m.seedWriter != nil {
			m.seedWriter(spec.ID, rec.ConversationID, rec.seed)
		}
		fullMessage = forkSeedPreamble(len(rec.seed)) + fullMessage
	}
	resp, err := m.runChildTurn(ctx, rec, fullMessage)
	if err != nil {
		m.settle(childID, ChildStateFailed, "", err.Error())
		return
	}
	m.settle(childID, ChildStateCompleted, resp, "")
}

// resumeACPChild re-runs an acp-mode child through the recorded persona lane,
// sending the frozen seed payload.
func (m *DelegateManager) resumeACPChild(ctx context.Context, childID string, rec ChildRecord, seedPayload string) {
	if m.acp == nil {
		m.settle(childID, ChildStateFailed, "", "acp provider not wired")
		return
	}
	sess, err := m.acp.GetOrCreatePersona(ctx, rec.AgentID, "", "", acp.PersonaOpts{})
	if err != nil {
		m.settle(childID, ChildStateFailed, "", fmt.Sprintf("acp session start failed: %v", err))
		return
	}
	m.mu.Lock()
	if e, ok := m.children[childID]; ok {
		e.sess = sess
	}
	m.mu.Unlock()
	resp, _, err := sess.Send(ctx, seedPayload)
	if err != nil {
		m.settle(childID, ChildStateFailed, "", fmt.Sprintf("acp session send failed: %v", err))
		return
	}
	m.settle(childID, ChildStateCompleted, resp, "")
}

// Dispose tears down a child: it removes the durable descriptor record
// (best-effort) and, if the child is terminal, evicts its run-state entry. It
// is idempotent and safe on unknown children (returns ErrChildNotFound only for
// a wholly unknown child with no durable record). Designed for the delegation
// supervisor's explicit cleanup path after settlement.
func (m *DelegateManager) Dispose(ctx context.Context, parentSessionID, childID string) error {
	if m.store != nil {
		if err := m.store.RemoveChildDescriptor(ctx, childID); err != nil {
			return err
		}
	}
	m.mu.Lock()
	e, ok := m.children[childID]
	if !ok {
		m.mu.Unlock()
		if m.store == nil {
			return ErrChildNotFound
		}
		return nil
	}
	if parentSessionID != "" && e.rec.ParentSessionID != parentSessionID {
		m.mu.Unlock()
		return ErrResumeParentMismatch
	}
	delete(m.children, childID)
	m.mu.Unlock()
	return nil
}

// mustDescriptorJSON serializes a descriptor for the resume-time running-state
// persist, falling back to the normalized record descriptor on validation
// failure (best-effort).
func mustDescriptorJSON(d ChildDescriptor, rec ChildRecord) []byte {
	if raw, err := MarshalChildDescriptor(d); err == nil {
		return raw
	}
	raw, _ := MarshalChildDescriptor(descriptorFromRecord(rec))
	return raw
}
