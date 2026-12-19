package agent

import "github.com/bhodgens/meept/internal/bus"

// TopicTurnTerminal is the typed declaration for the turn.terminal bus
// topic (typed-bus-topics leaf 02). Publishers MUST use bus.PublishT with
// this declaration; future subscribers MUST use bus.SubscribeT with it.
// Payload is the frozen TurnTerminalEvent - see its doc comment (CLOSED
// field set).
//
// Placement note: the declaration lives IN package agent (not pkg/models
// or internal/bus) because TurnTerminalEvent lives here and agent already
// imports bus; the reverse imports would be a cycle.
var TopicTurnTerminal = bus.NewTopic[TurnTerminalEvent]("turn.terminal")

// TopicCompressSaved is the typed declaration for the compress.saved bus
// topic (mission-control-foundation C5, leaf 11). The agent loop publishes
// this ONCE PER TURN at turn end, carrying only the delta of the context
// firewall's cumulative CompressionTokensSaved counter since the previous
// publish (zero delta = no publish). The in-process consumer is the metrics
// Collector (internal/metrics/collector.go), which turns each event into a
// compression.tokens_saved metric row + compression.saved event row.
var TopicCompressSaved = bus.NewTopic[CompressSavedEvent]("compress.saved")

// CompressSavedEvent is the C5-frozen compress.saved payload. Key names are
// pinned by the contract and parsed by the metrics collector's
// recordCompression — the collector MUST stay in sync with these json tags.
type CompressSavedEvent struct {
	TokensSaved int64  `json:"tokens_saved"`
	SessionID   string `json:"session_id"`
}

// RAW TOPIC (polymorphic payload): "agent.quota_wait" carries QuotaEvent
// (internal/agent/loop.go quota tracker wiring + quota_episode.go episode
// publishers), ParkTurnEvent (internal/agent/parked_turn.go throttle
// park/resume), and a job-level map payload
// (internal/daemon/components.go publishQuotaWait). Do NOT wrap it in
// Topic[T] until the shapes unify - a single T silently zero-fills the
// other shapes' fields. Consumers (services/quota_notifier.go,
// comm/http/server.go WS classifier, tui/app.go) decode to
// map[string]any and discriminate by class/reason keys.
