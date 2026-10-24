package bus

import (
	"github.com/bhodgens/meept/internal/comm/wsclass"
)

// ACPPermissionOption mirrors the internal/acp PermissionOption wire shape
// ({optionId,name,kind}) — bus must NOT import internal/acp (the daemon
// does the adaptation), so the tags are duplicated here deliberately: keep
// them in sync with internal/acp/session.go. Raw agent labels pass through
// untouched; acp-always-allow leaf 01 renders the allow_always affordance
// from the kind.
type ACPPermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// ACPPermissionEvent is the frozen bus/WS payload for the human permission
// relay (acp-human-permission-relay leaf 03, Contract C). The daemon-side
// notifier (internal/daemon/acp_notifier.go) adapts the internal/acp
// PendingPermission value into this shape and publishes it on
// TopicACPPermissionRequested / TopicACPPermissionResolved.
//
// The payload lives in internal/bus — NOT internal/acp — so HTTP/WS/TUI/GUI
// consumers can decode it without pulling the ACP client into their
// dependency closure (internal/acp must not gain a bus dep; the daemon does
// the adaptation, per the leaf's import-cycle note). wsclass imports
// nothing from internal/, so bus -> wsclass is cycle-free (same direction
// as agent -> wsclass).
//
// Wire keys are frozen (leaf 03 task 1): id, agent_id, session_id, summary,
// created_at (+ decision/reason on the resolved frame). Options is the
// additive acp-always-allow key (leaf 01): present on frames whose agent
// offered options, omitted otherwise — old consumers decode by key and are
// unaffected. Persona is likewise additive (permission surfaces phase 2):
// the multi-session persona that asked, omitted on the no-persona lane so
// old-frame publishers keep their exact prior wire shape.
type ACPPermissionEvent struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	Persona   string `json:"persona,omitempty"`
	SessionID string `json:"session_id"`
	Summary   string `json:"summary"`
	CreatedAt string `json:"created_at"` // RFC3339 stamp of registration
	// Options are the agent-offered permission options (raw labels),
	// bounded by the relay at register time (omitted when none).
	Options []ACPPermissionOption `json:"options,omitempty"`
	// Decision + Reason are empty on the requested frame and carry the
	// terminal answer ("allow"/"always"/"deny", "answered"/"timeout"/
	// "no_relay"/"full") on the resolved frame.
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Approver identifies WHO answered (audit M5 attribution): the
	// rendered acp.Approver ("peercred:pid=…,uid=…", "http-key:<sha256
	// prefix>", "in-process"). Empty on the requested frame and on
	// timeout/no-relay resolutions; never carries raw credentials.
	// Additive like Options — old consumers decode by key and are
	// unaffected.
	Approver string `json:"approver,omitempty"`
}

// WSClass implements wsclass.WSClassified: ACP permission frames are
// lifecycle signals and MUST render as progress — never chat_message
// (AGENTS.md WS classification invariant: a chat_message frame opens a
// blank bubble in the Flutter GUI).
func (ACPPermissionEvent) WSClass() wsclass.WSClass { return wsclass.WSProgress }

// TopicACPPermissionRequested fires when a permission_mode "human" (or
// decision-lane escalated) session/requestPermission enters the pending
// registry. TopicACPPermissionResolved fires when the wait terminates
// (answered, timeout, or fail-closed rejections). Typed Topic[T] per
// internal/comm/AGENTS.md: the payload is stable and single-shape.
var (
	TopicACPPermissionRequested = NewTopic[ACPPermissionEvent]("acp.permission.requested")
	TopicACPPermissionResolved  = NewTopic[ACPPermissionEvent]("acp.permission.resolved")
)
