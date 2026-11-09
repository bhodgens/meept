package cluster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"

	"github.com/cespare/xxhash/v2"
)

// GossipEngine handles peer-to-peer event gossip within the cluster.
// It runs periodic heartbeats, publishes events to connected peers,
// and processes events received from other nodes via the message bus.
type GossipEngine struct {
	cfg       *Config
	localNode string
	msgBus    *bus.MessageBus
	logger    *slog.Logger

	mu      sync.RWMutex
	peers   map[string]*PeerInfo
	running bool
	sub     *bus.Subscriber
	stopCh  chan struct{}
	doneCh  chan struct{}
	eventID string //lint:ignore U1000 reserved for future gossip event correlation

	// wg tracks background goroutines (run and retryLoop) so Stop can
	// wait for both to fully exit before returning (S6-16).
	wg sync.WaitGroup

	// Signing key for this node (ed25519)
	signingPriv ed25519.PrivateKey
	signingPub  map[string]ed25519.PublicKey // indexed by peer nodeID

	// signingPrev keeps a replaced (or registry-removed) peer key until
	// signingKeyGrace elapses, so a rotation does not lock out in-flight
	// dispatches signed with the previous key. Not a second trust root:
	// verification still uses ed25519.Verify against this registry.
	signingPrev        map[string]priorSigningKey
	signingKeyGraceDur time.Duration // test override; 0 uses defaultSigningKeyGrace

	// Database handle for event persistence
	db *sql.DB

	// TCP transport for peer-to-peer event delivery
	transport       *GossipTransport
	membersProvider MembersProvider

	// Retry queue for failed broadcasts
	retryQueue chan *models.ClusterEvent

	// retryAttempts is the PERSISTENT per-EventID re-broadcast count. It
	// lives on the engine (not in retryLoop's locals) and survives a drop:
	// the re-queue path (gossip_transport.sendToPeer → QueueForRetry) used
	// to restore a FRESH budget after every drop, so an undeliverable event
	// burned 3 attempts per cycle forever (audit finding L5). Entries are
	// deleted on successful re-publish (the delivery ack goes to the
	// transport's sentEvents tracker, invisible here) and bounded by
	// retryAttemptsCap otherwise.
	retryAttempts   map[string]int
	retryAttemptsMu sync.Mutex

	// Deduplication cache (xxhash of event_id -> expiration time)
	dedupCache map[string]time.Time
	dedupMu    sync.RWMutex

	// Vector clock (local state)
	vectorClock map[string]int64
	vcMu        sync.RWMutex

	// Handler dispatch (Phase 4). Registered handlers are called after
	// an event is persisted and verified. Errors from handlers are logged
	// but do not stop the gossip pipeline.
	handlers   []GossipHandler
	handlersMu sync.RWMutex

	// conflictResolver arbitrates between two events targeting the same
	// resource (e.g. same memory ID from different nodes). When nil the
	// engine falls back to first-writer-wins via INSERT OR IGNORE / REPLACE.
	conflictResolver *ConflictResolver

	// metrics exposes gossip-engine observability counters (Task 4.8).
	// Nil-safe: every call site nil-guards dereferences, so a daemon that
	// never wires metrics pays no cost.
	metrics *Metrics
}

// GossipHandler is implemented by types that want to dispatch incoming
// cluster events for domain-specific handling (sessions, memories, etc.).
//
//nolint:revive // GossipHandler matches the naming convention for interface
type GossipHandler interface {
	OnEvent(event *models.ClusterEvent) error
}

// RegisterHandler registers a GossipHandler on the engine. Handlers are
// called in registration order after an event passes signature verification
// and persistence. Handler panics are recovered and logged.
func (g *GossipEngine) RegisterHandler(h GossipHandler) {
	if b, ok := h.(interface{ bindGossipEngine(*GossipEngine) }); ok {
		b.bindGossipEngine(g)
	}
	g.handlersMu.Lock()
	defer g.handlersMu.Unlock()
	g.handlers = append(g.handlers, h)
}

// PublishClusterEvent serializes an event type and payload into a ClusterEvent,
// signs it, and publishes it to the gossip network. This method satisfies the
// memory.GossipPublisher interface so the dual store can broadcast local writes.
func (g *GossipEngine) PublishClusterEvent(eventType models.ClusterEventType, payload any) error {
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("gossip: marshal payload: %w", err)
	}

	event := &models.ClusterEvent{
		EventType: eventType,
		// VectorClock and NodeID will be populated by Publish.
		Payload: json.RawMessage(payloadJSON),
	}

	g.Publish(event)
	return nil
}

// PeerInfo describes a connected cluster peer.
type PeerInfo struct {
	NodeID   string
	Endpoint string
	JoinedAt time.Time
	LastSeen time.Time
	Status   string // "active" | "inactive" | "syncing"
}

// GossipOption configures a GossipEngine via functional options.
type GossipOption func(*GossipEngine)

// NewGossipEngine creates a new gossip engine.
func NewGossipEngine(cfg *Config, localNode string, msgBus *bus.MessageBus, logger *slog.Logger, opts ...GossipOption) *GossipEngine {
	// Guard against nil config to prevent nil-pointer dereference when
	// accessing cfg.Security.RequireNodeSignatures below.
	if cfg == nil {
		cfg = &Config{}
		cfg.setDefault()
	}

	g := &GossipEngine{
		cfg:           cfg,
		localNode:     localNode,
		msgBus:        msgBus,
		logger:        logger,
		peers:         make(map[string]*PeerInfo),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
		signingPub:    make(map[string]ed25519.PublicKey),
		retryQueue:    make(chan *models.ClusterEvent, 64),
		retryAttempts: make(map[string]int),
		dedupCache:    make(map[string]time.Time),
		vectorClock:   make(map[string]int64),
	}

	for _, opt := range opts {
		opt(g)
	}

	// Stable node identity: prefer a key persisted beside the membership
	// repo (never inside it) so a restart does not rotate the key peers
	// already learned. Fall back to an ephemeral key only when signatures
	// are required and no registry can name a key directory.
	if g.signingPriv == nil {
		if reg, ok := g.membersProvider.(memberSigningRegistry); ok {
			if pub, priv, err := loadOrCreateNodeSigningKey(reg.SigningKeyDir()); err != nil {
				if g.logger != nil {
					g.logger.Error("gossip: failed to load signing key", "error", err)
				}
			} else if priv != nil {
				g.signingPriv = priv
				g.signingPub[localNode] = pub
			}
		}
	}
	if g.signingPriv == nil && cfg.Security.RequireNodeSignatures {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			if g.logger != nil {
				g.logger.Error("gossip: failed to generate signing key, events will be unsigned", "error", err)
			}
		} else {
			g.signingPriv = priv
			g.signingPub[localNode] = pub
		}
	}

	// Register our own public key under our nodeID if we have a signing key
	if g.signingPriv != nil {
		g.signingPub[localNode] = g.signingPriv.Public().(ed25519.PublicKey)
	}

	return g
}

// WithSigningKey sets the ed25519 signing key pair on the gossip engine.
func WithSigningKey(priv ed25519.PrivateKey, pub ed25519.PublicKey) GossipOption {
	return func(g *GossipEngine) {
		g.signingPriv = priv
		if pub != nil {
			g.signingPub[pubKeyID(pub)] = pub
		}
	}
}

// pubKeyID returns a short hex identifier for a public key.
func pubKeyID(key ed25519.PublicKey) string {
	return fmt.Sprintf("%08x", xxhash.Sum64(key))
}

// WithMembersProvider sets the members provider for TCP transport peer resolution.
func WithMembersProvider(mp MembersProvider) GossipOption {
	return func(g *GossipEngine) {
		g.membersProvider = mp
	}
}

// SetMetrics sets the gossip-engine observability counters on an
// already-constructed engine. Nil values are ignored per CLAUDE.md
// nil-guard convention.
func (g *GossipEngine) SetMetrics(m *Metrics) {
	if m == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.metrics = m
}

// Metrics returns the engine's observability counters, or nil if none has
// been wired. Exposed so HTTP/RPC handlers can render a snapshot.
func (g *GossipEngine) Metrics() *Metrics {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.metrics
}

// SetConflictResolver sets the conflict resolver on an already-constructed
// engine. Nil values are ignored to preserve the nil-guard guarantee.
func (g *GossipEngine) SetConflictResolver(r *ConflictResolver) {
	if r == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conflictResolver = r
}

// ConflictResolver returns the engine's attached conflict resolver, or
// nil if none has been wired. Exposed so registered GossipHandlers can
// access the resolver without holding a separate reference.
func (g *GossipEngine) ConflictResolver() *ConflictResolver {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.conflictResolver
}

// NodeID returns the gossip engine's local node identifier.
func (g *GossipEngine) NodeID() string {
	return g.localNode
}

// SigningPrivate returns the gossip engine's ed25519 private signing key, or nil if none was set.
func (g *GossipEngine) SigningPrivate() ed25519.PrivateKey {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.signingPriv
}

// PublicSigningKey returns the gossip engine's signing public key, or nil if none was set.
func (g *GossipEngine) PublicSigningKey() ed25519.PublicKey {
	if g.signingPriv == nil {
		return nil
	}
	return g.signingPriv.Public().(ed25519.PublicKey)
}

// defaultSigningKeyGrace is how long a replaced peer signing key still
// verifies in-flight dispatches and gossip events. A rotation must not
// lock out jobs signed before the new key was published.
const defaultSigningKeyGrace = time.Hour

// priorSigningKey is a retired ed25519 public key kept only for the grace
// window. The bytes are a copy owned by the engine.
type priorSigningKey struct {
	pub        ed25519.PublicKey
	validUntil time.Time
}

// memberSigningRegistry is optionally implemented by a MembersProvider
// that can publish this node's signing pubkey into the membership
// registry and list peers' pubkeys already on disk. GitSync implements
// it. Key bytes are never logged by either side.
type memberSigningRegistry interface {
	// SigningKeyDir is a directory OUTSIDE the git repo for this node's
	// private signing key. Empty means "do not persist".
	SigningKeyDir() string
	// PublishSigningPub writes pub onto the existing member record for
	// nodeID. It does not create a member (WireGuard sync treats every
	// active member as a tunnel peer).
	PublishSigningPub(nodeID string, pub ed25519.PublicKey) error
	// ListedSigningPubs returns nodeID → signing pubkey from the local
	// registry without a network pull. Invalid-length keys are omitted.
	ListedSigningPubs() (map[string]ed25519.PublicKey, error)
}

// SetPeerSigningKey records the ed25519 public key for a peer node.
// The key is indexed by nodeID for signature verification on receipt.
// A different key for the same node replaces the current key and keeps
// the previous one for signingKeyGrace so in-flight signatures still
// verify. Invalid lengths are ignored. Key bytes are not logged.
func (g *GossipEngine) SetPeerSigningKey(nodeID string, pubKey ed25519.PublicKey) {
	if nodeID == "" || len(pubKey) != ed25519.PublicKeySize {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.signingPub == nil {
		g.signingPub = make(map[string]ed25519.PublicKey)
	}
	if cur, ok := g.signingPub[nodeID]; ok && bytes.Equal(cur, pubKey) {
		return
	}
	if cur, ok := g.signingPub[nodeID]; ok {
		g.rememberRotatedKeyLocked(nodeID, cur)
		if g.logger != nil {
			g.logger.Info("gossip: peer signing key rotated", "node_id", nodeID)
		}
	} else if g.logger != nil {
		g.logger.Info("gossip: peer signing key installed", "node_id", nodeID)
	}
	cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cp, pubKey)
	g.signingPub[nodeID] = cp
}

// PeerSigningKey retrieves the ed25519 public key for a peer node.
// Returns the key and true if found, or nil and false otherwise.
func (g *GossipEngine) PeerSigningKey(nodeID string) (ed25519.PublicKey, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	key, ok := g.signingPub[nodeID]
	return key, ok
}

// PeerSigningKeys returns the current key and any unexpired previous key
// for nodeID. Callers must not mutate the returned slices. Empty means
// the origin is unknown (fail closed).
func (g *GossipEngine) PeerSigningKeys(nodeID string) []ed25519.PublicKey {
	g.mu.RLock()
	defer g.mu.RUnlock()
	now := time.Now()
	var out []ed25519.PublicKey
	if key, ok := g.signingPub[nodeID]; ok && len(key) == ed25519.PublicKeySize {
		out = append(out, key)
	}
	if prev, ok := g.signingPrev[nodeID]; ok && now.Before(prev.validUntil) && len(prev.pub) == ed25519.PublicKeySize {
		out = append(out, prev.pub)
	}
	return out
}

// verifyEventWithPeerKeys reports whether event verifies against the
// origin's current key or its unexpired previous key. Unsigned events
// never verify.
func verifyEventWithPeerKeys(g *GossipEngine, event *models.ClusterEvent) bool {
	if g == nil || event == nil || len(event.Signature) == 0 {
		return false
	}
	for _, pub := range g.PeerSigningKeys(event.NodeID) {
		if event.Verify(pub) {
			return true
		}
	}
	return false
}

// SyncPeerSigningKeys publishes this node's signing pubkey into the
// membership registry and installs every remote member's pubkey into
// the gossip key registry. This is the production caller of
// SetPeerSigningKey. Unsigned remote dispatches are not accepted here;
// verification stays fail-closed in the executor bridge. Key bytes are
// not logged.
func (g *GossipEngine) SyncPeerSigningKeys() {
	if g == nil || g.membersProvider == nil {
		return
	}
	if pub := g.PublicSigningKey(); len(pub) == ed25519.PublicKeySize {
		if reg, ok := g.membersProvider.(memberSigningRegistry); ok {
			if err := reg.PublishSigningPub(g.localNode, pub); err != nil && g.logger != nil {
				g.logger.Warn("gossip: publish signing key failed", "node_id", g.localNode, "error", err)
			}
		}
	}
	pubs, err := g.collectMemberSigningPubs()
	if err != nil {
		if g.logger != nil {
			g.logger.Warn("gossip: signing-key sync failed", "error", err)
		}
		return
	}
	g.installMemberSigningPubs(pubs)
}

func (g *GossipEngine) collectMemberSigningPubs() (map[string]ed25519.PublicKey, error) {
	if reg, ok := g.membersProvider.(memberSigningRegistry); ok {
		return reg.ListedSigningPubs()
	}
	members, err := g.membersProvider.GetActiveMembers()
	if err != nil {
		return nil, err
	}
	out := make(map[string]ed25519.PublicKey, len(members))
	for id, m := range members {
		if m == nil || len(m.SigningPub) != ed25519.PublicKeySize {
			continue
		}
		pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
		copy(pub, m.SigningPub)
		out[id] = pub
	}
	return out, nil
}

func (g *GossipEngine) installMemberSigningPubs(pubs map[string]ed25519.PublicKey) {
	keep := make(map[string]struct{}, len(pubs))
	for id, pub := range pubs {
		if id == "" || id == g.localNode || len(pub) != ed25519.PublicKeySize {
			continue
		}
		keep[id] = struct{}{}
		g.SetPeerSigningKey(id, pub)
	}
	g.retireMissingSigningKeys(keep)
}

func (g *GossipEngine) retireMissingSigningKeys(keep map[string]struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for id, pub := range g.signingPub {
		if id == g.localNode {
			continue
		}
		if _, ok := keep[id]; ok {
			continue
		}
		g.rememberRotatedKeyLocked(id, pub)
		delete(g.signingPub, id)
		if g.logger != nil {
			g.logger.Info("gossip: peer signing key retired", "node_id", id)
		}
	}
}

func (g *GossipEngine) signingKeyGrace() time.Duration {
	if g.signingKeyGraceDur > 0 {
		return g.signingKeyGraceDur
	}
	return defaultSigningKeyGrace
}

// rememberRotatedKeyLocked stores pub as the grace-window key for nodeID.
// Caller holds g.mu.
func (g *GossipEngine) rememberRotatedKeyLocked(nodeID string, pub ed25519.PublicKey) {
	if nodeID == "" || len(pub) != ed25519.PublicKeySize {
		return
	}
	if g.signingPrev == nil {
		g.signingPrev = make(map[string]priorSigningKey)
	}
	now := time.Now()
	for id, prev := range g.signingPrev {
		if !now.Before(prev.validUntil) {
			delete(g.signingPrev, id)
		}
	}
	cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cp, pub)
	g.signingPrev[nodeID] = priorSigningKey{
		pub:        cp,
		validUntil: now.Add(g.signingKeyGrace()),
	}
}

// expireSigningKeyGrace marks nodeID's previous key as already expired.
// Tests use it so the grace window does not depend on wall-clock sleeps.
func (g *GossipEngine) expireSigningKeyGrace(nodeID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	prev, ok := g.signingPrev[nodeID]
	if !ok {
		return
	}
	prev.validUntil = time.Now().Add(-time.Second)
	g.signingPrev[nodeID] = prev
}

// SignDispatchJob signs job with this node's ed25519 key. An already-signed
// job is left unchanged. A missing key leaves the job unsigned — the
// receiver fail-closes; this method does not invent a signature. Key
// bytes are not logged.
func (g *GossipEngine) SignDispatchJob(job *DispatchJob) error {
	if job == nil {
		return fmt.Errorf("gossip: sign dispatch: nil job")
	}
	if len(job.Signature) > 0 {
		return nil
	}
	priv := g.SigningPrivate()
	if len(priv) != ed25519.PrivateKeySize {
		return nil
	}
	if job.OriginNode == "" {
		job.OriginNode = g.localNode
	}
	job.Signature = ed25519.Sign(priv, job.signingBytes())
	return nil
}

// incrementVC increments the vector clock entry for the given nodeID.
func (g *GossipEngine) incrementVC(nodeID string) {
	g.vcMu.Lock()
	defer g.vcMu.Unlock()
	g.vectorClock[nodeID]++
}

// getVC returns a snapshot of the current vector clock.
func (g *GossipEngine) getVC() map[string]int64 {
	g.vcMu.RLock()
	defer g.vcMu.RUnlock()
	cp := make(map[string]int64, len(g.vectorClock))
	maps.Copy(cp, g.vectorClock)
	return cp
}

// persistEvent writes a cluster event into the cluster_events table using INSERT OR IGNORE.
// It returns the number of rows affected (1 if inserted, 0 if ignored as duplicate).
func (g *GossipEngine) persistEvent(event *models.ClusterEvent) int64 {
	if g.db == nil {
		return 0
	}

	sigB64 := ""
	if event.Signature != nil {
		sigB64 = base64.StdEncoding.EncodeToString(event.Signature)
	}

	vcJSON, _ := json.Marshal(event.VectorClock)
	payloadJSON := []byte(event.Payload)
	receivedAt := time.Now().UnixNano()

	res, err := g.db.Exec(`
		INSERT OR IGNORE INTO cluster_events
			(event_id, node_id, event_type, timestamp, vector_clock, payload, signature, received_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		event.EventID,
		event.NodeID,
		string(event.EventType),
		event.Timestamp.UnixNano(),
		string(vcJSON),
		string(payloadJSON),
		sigB64,
		receivedAt,
	)
	if err != nil {
		g.logger.Error("gossip: persist event failed", "event_id", event.EventID, "err", err)
		return 0
	}
	aff, _ := res.RowsAffected()
	return aff
}

// RecordLocalVC increments the vector clock for the local node and returns a map
// suitable for embedding into a ClusterEvent's VectorClock field.
func (g *GossipEngine) RecordLocalVC() map[string]int64 {
	g.incrementVC(g.localNode)
	return g.getVC()
}

// Publish creates, signs, persists, and broadcasts a cluster event.
// If any fields are missing they are auto-generated. Events are persisted first,
// then published to the message bus topic "cluster.event.broadcast" for peer re-gossip.
func (g *GossipEngine) Publish(event *models.ClusterEvent) {
	if event == nil {
		return
	}

	// Auto-generate required fields if missing
	if event.EventID == "" {
		event.EventID = models.GenerateEventID()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	if event.NodeID == "" {
		event.NodeID = g.localNode
	}

	// Increment local vector clock and attach
	vc := g.RecordLocalVC()
	event.VectorClock = make(map[string]int64, len(vc))
	maps.Copy(event.VectorClock, vc)

	// Sign the event
	priv := g.SigningPrivate()
	if priv != nil {
		if err := event.Sign(priv); err != nil {
			g.logger.Warn("event signing failed", "error", err)
		}
	}

	// Persist to database before broadcasting
	if g.db != nil {
		g.persistEvent(event)
	}

	// Broadcast to bus so handleClusterEvent can re-gossip to peers
	if g.msgBus != nil {
		eventPayload, _ := json.Marshal(event)
		busPayload, _ := json.Marshal(map[string]json.RawMessage{"event": eventPayload})
		body := &models.BusMessage{
			ID:        id.Generate("gossip-pub-"),
			Type:      models.MessageTypeEvent,
			Source:    "gossip",
			Timestamp: time.Now().UTC(),
			Payload:   busPayload,
		}
		g.msgBus.Publish("cluster.event.broadcast", body)
	}

	// Send to remote peers via TCP transport
	if g.transport != nil {
		g.transport.SendEvent(event)
	}

	// Observability counters (Task 4.8). Nil-safe via IncX helpers.
	switch event.EventType {
	case models.EventTypeSessionTurn:
		if g.metrics != nil {
			g.metrics.IncSessionTurnPublished()
		}
	case models.EventTypeMemoryStored:
		if g.metrics != nil {
			g.metrics.IncMemoryPublished()
		}
	}

	g.logger.Debug("gossip: published event",
		"event_id", event.EventID,
		"event_type", event.EventType,
		"node_id", event.NodeID,
	)
}

// handleClusterEvent processes an incoming cluster event from the message bus.
// It deduplicates via xxhash, verifies ed25519 signatures, persists, re-broadcasts,
// and updates peer LastSeen timestamps.
func (g *GossipEngine) handleClusterEvent(msg *models.BusMessage) {
	if msg == nil {
		return
	}

	// Unmarshal event payload
	var rawEvent map[string]json.RawMessage
	if err := json.Unmarshal(msg.Payload, &rawEvent); err != nil {
		g.logger.Debug("gossip: handleClusterEvent bad payload", "err", err)
		return
	}

	eventBytes, ok := rawEvent["event"]
	if !ok {
		return
	}

	var event models.ClusterEvent
	if err := json.Unmarshal(eventBytes, &event); err != nil {
		g.logger.Debug("gossip: handleClusterEvent unmarshal fail", "err", err)
		return
	}

	// Wire liveness (multiuser live-verification): any inbound traffic from
	// a node proves it is alive. Upsert the sender into the peers map BEFORE
	// dedup/verification so even duplicated or rejected events count — the
	// kernel of truth here is the TCP handshake itself. CLUSTER_HEARTBEAT
	// events short-circuit below: they carry no domain payload.
	g.observePeer(event.NodeID, "")
	if event.EventType == clusterHeartbeatEventType {
		g.logger.Debug("gossip: heartbeat received", "node_id", event.NodeID)
		return
	}

	// Verify signature BEFORE dedup so that a poisoned/unsigned event with
	// a known event ID cannot suppress a legitimate signed event.
	// PeerSigningKeys includes the rotation grace window; an unknown
	// origin (no current or grace key) is still rejected. Unsigned
	// events are never accepted.
	if g.cfg.Security.RequireNodeSignatures {
		if len(event.Signature) == 0 {
			g.logger.Warn("gossip: rejecting unsigned event (signatures required)",
				"event_id", event.EventID, "node_id", event.NodeID)
			return
		}
		if len(g.PeerSigningKeys(event.NodeID)) == 0 {
			g.logger.Warn("gossip: no signing key for event sender", "node_id", event.NodeID)
			return
		}
		if !verifyEventWithPeerKeys(g, &event) {
			g.logger.Warn("gossip: event signature verification failed", "event_id", event.EventID, "node_id", event.NodeID)
			return
		}
	}

	// Deduplicate via xxhash of event_id — atomic check-and-set under a
	// single write lock to prevent the TOCTOU race where two concurrent
	// handlers for the same eventID both pass the RLock check.
	checksum := fmt.Sprintf("%d", xxhash.Sum64String(event.EventID))
	g.dedupMu.Lock()
	if expiry, seen := g.dedupCache[checksum]; seen {
		if time.Now().Before(expiry) {
			g.dedupMu.Unlock()
			if g.metrics != nil {
				g.metrics.IncEventDeduped()
			}
			return // duplicate, skip
		}
	}
	g.dedupCache[checksum] = time.Now().Add(g.cfg.Gossip.EventRetention)
	g.dedupMu.Unlock()

	// Event passed dedup — count as a genuine peer receipt.
	if g.metrics != nil {
		g.metrics.IncEventReceived()
	}

	// Persist (INSERT OR IGNORE prevents duplicates)
	if g.db != nil {
		affected := g.persistEvent(&event)
		// When the insert was ignored (affected == 0), this is a durable duplicate.
		// Skip handler dispatch and re-broadcast — a replayed event_id is a no-op
		// after observePeer (which records liveness).
		if affected == 0 {
			g.logger.Debug("gossip: duplicate event_id, skipping handler dispatch", "event_id", event.EventID)
			return
		}
	}

	// Dispatch to registered domain handlers (Phase 4).
	g.emitToHandlers(&event, event.NodeID)

	// Update vector clock with source node's clock (Phase 4).
	if len(event.VectorClock) > 0 {
		g.vcMu.Lock()
		for node, count := range event.VectorClock {
			if g.vectorClock[node] < count {
				g.vectorClock[node] = count
			}
		}
		g.vcMu.Unlock()
	}

	// Peer liveness was recorded via observePeer at the top of this
	// function (covers both existing and newly-discovered peers).

	// Re-broadcast to peers via bus
	if g.msgBus != nil {
		eventPayload, _ := json.Marshal(event)
		busPayload, _ := json.Marshal(map[string]json.RawMessage{"event": eventPayload})
		body := &models.BusMessage{
			ID:        id.Generate("gossip-"),
			Type:      models.MessageTypeEvent,
			Source:    g.localNode,
			Timestamp: time.Now().UTC(),
			Payload:   busPayload,
		}
		g.msgBus.Publish("cluster.event.broadcast", body)
	}

	g.logger.Debug("gossip: processed cluster event",
		"event_id", event.EventID,
		"event_type", event.EventType,
		"node_id", event.NodeID,
	)
}

// QueueForRetry adds an event to the retry queue for later redelivery.
func (g *GossipEngine) QueueForRetry(event *models.ClusterEvent) {
	if event == nil {
		return
	}
	select {
	case g.retryQueue <- event:
		g.logger.Debug("gossip: queued event for retry", "event_id", event.EventID)
	default:
		g.logger.Warn("gossip: retry queue full, dropping event", "event_id", event.EventID)
	}
}

// cleanupDedupCache removes expired entries from the deduplication cache.
func (g *GossipEngine) cleanupDedupCache() {
	now := time.Now()
	g.dedupMu.Lock()
	defer g.dedupMu.Unlock()
	for checksum, expiry := range g.dedupCache {
		if now.After(expiry) {
			delete(g.dedupCache, checksum)
		}
	}
}

// sweepClusterEventsRetention deletes old rows from the cluster_events table
// where received_at < now - EventTableRetention. Logs the deleted count at Debug.
func (g *GossipEngine) sweepClusterEventsRetention() {
	if g.db == nil || g.cfg.Gossip.EventTableRetention <= 0 {
		return
	}
	cutoff := time.Now().UnixNano() - int64(g.cfg.Gossip.EventTableRetention)
	res, err := g.db.Exec(`DELETE FROM cluster_events WHERE received_at < ?`, cutoff)
	if err != nil {
		g.logger.Debug("gossip: cluster_events retention sweep failed", "err", err)
		return
	}
	aff, _ := res.RowsAffected()
	if aff > 0 {
		g.logger.Debug("gossip: cluster_events retention sweep", "deleted_rows", aff)
	}
}

// startRetryLoop launches a background goroutine that retries failed event broadcasts.
// Tracked via wg so Stop waits for it (S6-16).
func (g *GossipEngine) startRetryLoop(ctx context.Context) {
	g.wg.Go(func() {
		g.retryLoop(ctx)
	})
}

// retryAttemptsCap bounds the persistent per-EventID attempts map: an entry
// whose last activity is older than this is evictable, and the map is swept
// once it grows past 4x the retry queue's capacity (64). Generous — a live
// retry cycle touches an entry every tick — but never unbounded.
const retryAttemptsCap = 256

// retryLoop processes the retry queue, re-publishing events. Each event's
// re-broadcast count is tracked per EventID in the engine-persistent
// g.retryAttempts map; when cfg.Gossip.MaxRetryAttempts is positive the
// event is DROPPED (with a Warn) once its count reaches the bound. The count
// SURVIVES the drop: a re-queue (gossip_transport.sendToPeer → QueueForRetry
// after another failed send) does NOT restore a fresh budget — the event is
// dropped PERMANENTLY once its total publishes across all re-queues reach
// maxAttempts (audit finding L5; the drop used to delete the counter, so an
// undeliverable event retried in unbounded 3-attempt cycles). A zero/negative
// MaxRetryAttempts falls back to the default of 3 (config.setDefault mirrors
// this), which also keeps a hand-built &Config{} from retrying forever.
//
// An entry is deleted when a re-publish is ACCEPTED (the per-peer delivery
// ack itself lands in the transport's sentEvents tracker) or evicted by the
// size/TTL bound below, so the map cannot grow without bound.
func (g *GossipEngine) retryLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	maxAttempts := g.cfg.Gossip.MaxRetryAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-g.stopCh:
			return
		case <-ticker.C:
			g.cleanupDedupCache()
			g.cleanupRetryAttempts()
			// Drain retry queue at most once per tick
			select {
			case event := <-g.retryQueue:
				g.retryAttemptsMu.Lock()
				g.retryAttempts[event.EventID]++
				count := g.retryAttempts[event.EventID]
				g.retryAttemptsMu.Unlock()
				if count > maxAttempts {
					g.logger.Warn("gossip: dropping event after max retry attempts",
						"event_id", event.EventID, "attempts", count)
					// The counter stays: a later re-queue of the same
					// EventID must not resurrect a fresh budget, or
					// delivery failure loops forever (audit L5).
					continue
				}
				g.logger.Info("gossip: retrying event broadcast",
					"event_id", event.EventID, "attempt", count)
				// Re-broadcast via existing Publish path. The counter is
				// deliberately NOT deleted here: Publish only hands the
				// event to the transport — the per-peer ACK lands in the
				// transport's sentEvents tracker and is invisible to this
				// loop, so a "successful" publish says nothing about
				// delivery. Deleting on it would restore a fresh budget on
				// the next failed-send re-queue (the exact L5 cycle). The
				// entry is retired by the size bound in cleanupRetryAttempts.
				g.Publish(event)
			default:
				// nothing to retry
			}
		}
	}
}

// cleanupRetryAttempts bounds the persistent attempts map: past
// retryAttemptsCap entries, entries with the smallest counts (and among
// equals, map-order) are evicted until under the cap. A bound, not a leak.
func (g *GossipEngine) cleanupRetryAttempts() {
	g.retryAttemptsMu.Lock()
	defer g.retryAttemptsMu.Unlock()
	if len(g.retryAttempts) <= retryAttemptsCap {
		return
	}
	type idCount struct {
		id    string
		count int
	}
	entries := make([]idCount, 0, len(g.retryAttempts))
	for id, count := range g.retryAttempts {
		entries = append(entries, idCount{id, count})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].count < entries[j].count })
	for _, e := range entries {
		if len(g.retryAttempts) <= retryAttemptsCap {
			break
		}
		delete(g.retryAttempts, e.id)
	}
}

// Start begins the gossip heartbeat and event propagation loop.
func (g *GossipEngine) Start(ctx context.Context) error {
	g.mu.Lock()
	if g.running {
		g.mu.Unlock()
		return fmt.Errorf("gossip engine already running")
	}
	g.running = true
	g.mu.Unlock()

	g.logger.Info("gossip: starting engine", "node_id", g.localNode)

	// Note: previously the engine subscribed to "cluster.event.*" on the
	// message bus but never drained the subscriber channel. The buffer
	// filled (cap 100) and the bus started dropping every subsequent
	// publish to cluster.event.* topics — including the engine's own
	// sendHeartbeat publishes. Subscription removed pending a real
	// consumer; the heartbeat publisher at sendHeartbeat() writes to the
	// bus directly without consuming, which is fine.

	// Start background retry loop
	g.startRetryLoop(ctx)

	// Start TCP transport for peer-to-peer event delivery
	if g.membersProvider != nil {
		// Install remote signing keys before accepting peer traffic so a
		// signed dispatch from a known member is not rejected as an
		// unknown origin. Heartbeat re-syncs rotations.
		g.SyncPeerSigningKeys()
		g.transport = NewGossipTransport(g.cfg, g.localNode, g, g.membersProvider, g.logger)
		if err := g.transport.Start(ctx); err != nil {
			g.logger.Warn("gossip: TCP transport start failed (events will be local-only)", "error", err)
		}
	} else {
		g.logger.Info("gossip: no members provider, TCP transport disabled")
	}

	// Heartbeat and event propagation goroutine
	g.wg.Go(func() {
		g.run(ctx)
	})

	return nil
}

// Stop gracefully shuts down the gossip engine.
func (g *GossipEngine) Stop() error {
	g.mu.Lock()
	if !g.running {
		g.mu.Unlock()
		return nil
	}
	g.running = false
	g.mu.Unlock()

	close(g.stopCh)
	// Wait for run and retryLoop goroutines to fully exit (S6-16).
	// doneCh is closed by run when it exits; wg.Add(1)/Done() also covers
	// retryLoop. We wait on both for defense in depth — doneCh for run,
	// wg for the broader set.
	g.wg.Wait()
	<-g.doneCh

	// Stop TCP transport
	if g.transport != nil {
		if err := g.transport.Stop(); err != nil {
			g.logger.Warn("gossip: transport stop error", "error", err)
		}
	}

	// Unsubscribe from bus if applicable (defensive: subscription was
	// removed from Start, but keep the cleanup in case it is re-added).
	if g.msgBus != nil && g.sub != nil {
		g.msgBus.Unsubscribe(g.sub)
		g.sub = nil
	}

	g.mu.Lock()
	g.peers = make(map[string]*PeerInfo)
	g.mu.Unlock()

	g.logger.Info("gossip: engine stopped")
	return nil
}

// Peers returns a snapshot of known peers.
func (g *GossipEngine) Peers() []PeerInfo {
	g.mu.RLock()
	defer g.mu.RUnlock()
	result := make([]PeerInfo, 0, len(g.peers))
	for _, p := range g.peers {
		result = append(result, *p)
	}
	return result
}

// PeerCount returns the number of known peers.
func (g *GossipEngine) PeerCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.peers)
}

// run is the main gossip loop that drives heartbeats and event propagation.
func (g *GossipEngine) run(ctx context.Context) {
	defer close(g.doneCh)

	ticker := time.NewTicker(g.cfg.Gossip.HeartbeatInterval)
	defer ticker.Stop()

	// Retention sweep ticker for cluster_events table (runs every 5 minutes)
	retentionTicker := time.NewTicker(5 * time.Minute)
	defer retentionTicker.Stop()

	g.logger.Info("gossip: engine started",
		"node_id", g.localNode,
		"heartbeat_interval", g.cfg.Gossip.HeartbeatInterval,
		"peer_timeout", g.cfg.Gossip.PeerTimeout,
	)

	for {
		select {
		case <-ctx.Done():
			return
		case <-g.stopCh:
			return
		case <-ticker.C:
			g.SyncPeerSigningKeys()
			g.sendHeartbeat()
			g.pruneStalePeers()
		case <-retentionTicker.C:
			g.sweepClusterEventsRetention()
		}
	}
}

// sendHeartbeat publishes a heartbeat event to the cluster.
func (g *GossipEngine) sendHeartbeat() {
	g.logger.Debug("gossip: sending heartbeat", "node", g.localNode)
	// Broadcast to cluster bus topic for peer discovery
	body, _ := models.NewBusMessage(models.MessageTypeEvent, "cluster", map[string]any{
		"event":      "heartbeat",
		"node_id":    g.localNode,
		"peer_count": g.PeerCount(),
	})
	if g.msgBus != nil {
		g.msgBus.Publish("cluster.event.heartbeat", body)
	}

	// Send a wire heartbeat through the transport so peers observe our
	// liveness over TCP (their observePeer upserts us). Without this,
	// heartbeats never leave the node when no domain events are flowing,
	// and peer liveness never propagates (found live on the totem cluster:
	// UsersSync peer sets stayed empty and foreign users never merged).
	if g.transport != nil {
		ev := &models.ClusterEvent{
			EventID:   models.GenerateEventID(),
			NodeID:    g.localNode,
			EventType: clusterHeartbeatEventType,
			Timestamp: time.Now().UTC(),
		}
		g.transport.SendEvent(ev)
	}
}

// clusterHeartbeatEventType is the wire event type used by
// sendHeartbeat's transport heartbeat. Receivers short-circuit on it:
// liveness is recorded, nothing is persisted or dispatched to domain
// handlers. Declared here rather than pkg/models to keep the footprint
// local (same reasoning as backup.EventTypeUsersSync).
const clusterHeartbeatEventType = models.ClusterEventType("CLUSTER_HEARTBEAT")

// observePeer records liveness for a node observed on the wire. Called on
// every inbound event/heartbeat. Endpoint is best-effort: the event
// envelope does not carry a dial address, so the endpoint is only set when
// provided (e.g. by future transport-level discovery) and never
// overwritten once known.
func (g *GossipEngine) observePeer(nodeID, endpoint string) {
	if nodeID == "" || nodeID == g.localNode {
		return
	}
	now := time.Now().UTC()
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.peers[nodeID]; ok {
		p.LastSeen = now
		p.Status = "active"
		if endpoint != "" && p.Endpoint == "" {
			p.Endpoint = endpoint
		}
		return
	}
	g.peers[nodeID] = &PeerInfo{
		NodeID:   nodeID,
		Endpoint: endpoint,
		JoinedAt: now,
		LastSeen: now,
		Status:   "active",
	}
	g.logger.Info("gossip: peer discovered", "node_id", nodeID, "endpoint", endpoint)
}

// pruneStalePeers removes peers that haven't been seen within the timeout.
func (g *GossipEngine) pruneStalePeers() {
	g.mu.Lock()
	defer g.mu.Unlock()

	timeout := g.cfg.Gossip.PeerTimeout
	for nodeID, peer := range g.peers {
		if time.Since(peer.LastSeen) > timeout {
			g.logger.Info("gossip: peer timeout", "node_id", nodeID)
			delete(g.peers, nodeID)
		}
	}
}

// emitToHandlers dispatches the event to all registered domain handlers.
// Handler errors are logged; panics are recovered to protect the gossip pipeline.
func (g *GossipEngine) emitToHandlers(event *models.ClusterEvent, sourceNode string) {
	g.handlersMu.RLock()
	handlers := make([]GossipHandler, len(g.handlers))
	copy(handlers, g.handlers)
	g.handlersMu.RUnlock()

	for _, h := range handlers {
		func() {
			defer func() {
				if r := recover(); r != nil {
					g.logger.Error("gossip: handler panic recovered",
						"panic", r, "event_id", event.EventID)
				}
			}()
			// Ensure payload is not nil for handler unmarshalling
			if event.Payload == nil {
				event.Payload = json.RawMessage("{}")
			}
			if err := h.OnEvent(event); err != nil {
				g.logger.Debug("gossip: handler returned error",
					"event_id", event.EventID, "err", err)
			}
		}()
	}
}

// WithMetrics attaches a Metrics counters struct to the engine for
// observability (Task 4.8). Every metric call is nil-safe, so callers may
// pass a freshly-constructed NewMetrics() without further setup.
func WithMetrics(m *Metrics) GossipOption {
	return func(g *GossipEngine) {
		if m != nil {
			g.metrics = m
		}
	}
}

// WithDatabase sets the database handle on the gossip engine.
func WithDatabase(db *sql.DB) GossipOption {
	return func(g *GossipEngine) {
		g.db = db
	}
}
