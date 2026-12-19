//go:build e2e && mission_wiring_pending

package mission_wiring

// C5/leaf-11 gate: compress.saved publish + collector consumption (T2,
// TestCompressSavedPublished).
//
// Pinned C5 semantics: "agent loop publishes bus topic 'compress.saved'
// payload {'tokens_saved': N, 'session_id': S} where contextFirewall stats
// are read; collector listener (internal/metrics/collector.go:262) is
// already live."
//
// Seam + why: three in-process legs, lightest honest pins of the pitfall-49
// findings, no daemon boot (bus delivery to a cross-process subscriber is
// not assertable without one, and the collector is in-process to the loop
// anyway):
//  1. STATIC publisher scan: >=1 non-test production line under internal/
//     referencing topic string "compress.saved" outside the listener's own
//     package file. Today: zero publishers -> RED (the exact audit finding:
//     "a bus topic no one publishes").
//  2. ROUTING pin: the collector's bus subscriptions (step.*, worker.*,
//     llm.tokens.used) include nothing that matches "compress.saved" —
//     even a publisher today would drop on the floor. A synchronous marker
//     subscriber on the wildcard "compress.*" on the same bus ride-poons
//     the real Collector's async goroutine: when the marker handler returns
//    , the collector goroutine has already dequeued the same message (the
//     bus iterates subscribers in registration order under the read lock,
//     non-blocking send). So after the marker fires, the emitted
//     compression.tokens_saved metric row (BatchSize 1 -> immediate flush)
//     must be queryable. Today: no delivery, no row -> RED.
//  3. PAYLOAD pin: the row's VALUE must equal C5's tokens_saved (4200),
//     not the legacy {"event":{"tokens_before","tokens_after"}} shape the
//     collector parses today (which yields 0 for the C5 payload) -> RED on
//     two counts today (no subscription + wrong keys).
//
// Green condition after leaf 11: collector routes the topic AND honors the
// frozen {"tokens_saved":N,"session_id":S} keys.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/pkg/models"
)

// compressSavedTopic is the C5-frozen bus topic name (verbatim from
// master.md C5; leaf 11 must publish exactly this string).
const compressSavedTopic = "compress.saved"

func TestCompressSavedPublished(t *testing.T) {
	root := repoRoot(t)

	// --- Leg 1: static publisher pin (production code, not the listener) ---
	publishers := scanInternalGoFiles(t, root,
		[]string{filepath.Join("metrics", "collector.go")}, // the dead listener itself
		func(_ string, line string) bool {
			return strings.Contains(line, `"`+compressSavedTopic+`"`)
		})
	if len(publishers) == 0 {
		t.Errorf("C5 RED (leaf 11): no production publisher references bus topic %q — "+
			"the metrics collector listens to a topic no one publishes (pitfall-49 audit)",
			compressSavedTopic)
	}

	// --- Legs 2+3: real Collector round-trip on the C5 payload shape ---
	store, dbPath := newMetricsStore(t)
	messageBus := bus.New(nil, quietLogger())

	col := metrics.NewCollector(store, messageBus, &metrics.CollectorConfig{
		CollectionInterval: time.Hour, // idle; bus legs are what's pinned
		Enabled:            true,
	})
	t.Cleanup(col.Shutdown)

	// Marker subscriber registered AFTER NewCollector, so on the same
	// topic/wildcard list the collector's goroutine is dequeued first
	// (bus.publish sends to subscribers in registration order).
	delivered := make(chan *models.BusMessage, 4)
	marker := messageBus.Subscribe("gate-compress-saved-marker", "compress.*")
	t.Cleanup(func() { messageBus.Unsubscribe(marker) })
	go func() {
		for msg := range marker.Channel {
			select {
			case delivered <- msg:
			default:
			}
		}
	}()

	payload, err := json.Marshal(map[string]any{
		"tokens_saved": 4200,
		"session_id":   "gate-session-1",
	})
	if err != nil {
		t.Fatalf("marshal C5 payload: %v", err)
	}
	n := messageBus.Publish(compressSavedTopic, &models.BusMessage{
		Type:      models.MessageTypeEvent,
		Source:    "gate-wiring-test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})
	// n==1 means ONLY the marker saw it: the collector subscribes to
	// step.*, worker.*, llm.tokens.used today, so its 'case
	// "compress.saved"' listener at collector.go:262 is unreachable even
	// when published. (The row-absence assertion below carries the RED.)
	if n <= 1 {
		t.Logf("bus delivered %q to %d subscriber(s) — collector routing is the pin below", compressSavedTopic, n)
	}

	select {
	case <-delivered:
		// marker saw it; now the collector must have produced the metric row.
	case <-time.After(2 * time.Second):
		t.Fatalf("C5 RED (leaf 11): no bus delivery observed on %q within 2s", compressSavedTopic)
	}

	// The collector's async handler needs a beat to run after the marker.
	var saved float64
	var found bool
	deadline := time.Now().Add(3 * time.Second)
	db := openMetricsDB(t, dbPath)
	for time.Now().Before(deadline) {
		err := db.QueryRow(
			`SELECT value FROM metrics_live WHERE metric_name = 'compression.tokens_saved' ORDER BY id DESC LIMIT 1`,
		).Scan(&saved)
		if err == nil {
			found = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !found {
		// Distinguish leg-2 (no routing at all) from a routing-but-no-row bug.
		var evs int
		_ = db.QueryRow(`SELECT COUNT(*) FROM events WHERE event_type = 'compression.saved'`).Scan(&evs)
		t.Errorf("C5 RED (leaf 11): metric compression.tokens_saved absent after a "+
			"published %q event (compression.saved event rows: %d) — collector does not "+
			"subscribe to the topic today", compressSavedTopic, evs)
		return
	}
	if saved != 4200 {
		t.Errorf("C5 payload pin: compression.tokens_saved = %v, want 4200 — the collector "+
			"parses {'event':{'tokens_before','tokens_after'}}; C5 freezes {'tokens_saved':N, "+
			"'session_id':S} (legacy parser yields %v for the frozen shape)", saved, saved)
	}
}
