package daemon

// Issue #184 (bughunt 2026-11-25 A1-6) — the STRICT parent==turn-span pin.
//
// The fix itself (TurnSpanID: ev.TurnSpanID in wireOTLPTracesWithObserver)
// is pinned byte-presence by bughunt_1126_otlp_turnspan_export_test.go.
// This test closes the remaining gap: it decodes the exported OTLP protobuf
// wire (same field-number walk as e2e/harness/otlpreceiver.go, kept local so
// internal/daemon tests do not couple to the e2e harness) and asserts the
// EXACT match the receiver uses to build the tree:
//
//  1. the chat.turn span's own span_id EQUALS the minted TurnSpanID from the
//     terminal event (no random fill), and
//  2. every llm.call hop span's parent_span_id EQUALS that same
//     chat.turn.span_id — the parent==turn-span match; and
//  3. the fallback posture survives: a terminal WITHOUT a minted TurnSpanID
//     still exports chat.turn with a non-zero (exporter-random-filled) span
//     id — the fill path must never become an error or a dropped span.

import (
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

// --- minimal lenient protobuf walk (OTLP trace.proto field numbers only),
// mirroring e2e/harness/otlpreceiver.go: ExportTraceServiceRequest{1:
// ResourceSpans{2: ScopeSpans{2: Span{1: trace_id, 2: span_id,
// 4: parent_span_id, 5: name}}}}.
type pinPBField struct {
	field int
	bytes []byte
}

func pinWalkPB(data []byte) []pinPBField {
	var out []pinPBField
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 {
			return out
		}
		data = data[n:]
		field, wire := int(key>>3), int(key&7)
		switch wire {
		case 0: // varint
			_, n := binary.Uvarint(data)
			if n <= 0 {
				return out
			}
			data = data[n:]
		case 1: // fixed64
			if len(data) < 8 {
				return out
			}
			data = data[8:]
		case 5: // fixed32
			if len(data) < 4 {
				return out
			}
			data = data[4:]
		case 2: // length-delimited
			l, n := binary.Uvarint(data)
			if n <= 0 || l > uint64(len(data[n:])) {
				return out
			}
			data = data[n:]
			out = append(out, pinPBField{field: field, bytes: data[:l]})
			data = data[l:]
		default:
			return out
		}
	}
	return out
}

func pinFields(fs []pinPBField, field int) []pinPBField {
	var out []pinPBField
	for _, f := range fs {
		if f.field == field {
			out = append(out, f)
		}
	}
	return out
}

type pinSpan struct {
	name     string
	traceHex string
	spanHex  string
	parentHz string // "" when the parent field is absent (root span)
}

func pinDecodeSpans(body []byte) []pinSpan {
	var out []pinSpan
	for _, rsf := range pinFields(pinWalkPB(body), 1) { // resource_spans
		for _, ssf := range pinFields(pinWalkPB(rsf.bytes), 2) { // scope_spans
			for _, spf := range pinFields(pinWalkPB(ssf.bytes), 2) { // spans
				var sp pinSpan
				for _, f := range pinWalkPB(spf.bytes) {
					switch f.field {
					case 1:
						sp.traceHex = hex.EncodeToString(f.bytes)
					case 2:
						sp.spanHex = hex.EncodeToString(f.bytes)
					case 4:
						sp.parentHz = hex.EncodeToString(f.bytes)
					case 5:
						sp.name = string(f.bytes)
					}
				}
				out = append(out, sp)
			}
		}
	}
	return out
}

func TestOTLPTracesWiringHopParentEqualsTurnSpanID(t *testing.T) {
	cap := newCaptureTraces(t)
	b := bus.New(nil, nil)
	cfg := config.OTLPTracesConfig{
		Enabled:        true,
		Endpoint:       cap.srv.URL,
		SampleRate:     1.0,
		ExportInterval: 50 * time.Millisecond,
	}
	exp, _, subs, obs := wireOTLPTracesWithObserver(cfg, b, nil, slog.Default())
	if exp == nil || obs == nil {
		t.Fatal("enabled wiring returned nil exporter or nil observer")
	}
	defer stopOTLPTraces(b, exp, subs)

	const (
		turnTraceID = "c0c1c2c3c4c5c6c7c8c9cacbcccdcecf"
		turnSpanID  = "1122334455667788"
		hopSpanID   = "a1a2a3a4a5a6a7a8"
	)

	// Terminal first so the trace->turnSpan pair is recorded before the
	// hop is observed (the async typed subscription is drained by the
	// probe loop below).
	bus.PublishT(b, agent.TopicTurnTerminal, "test", agent.TurnTerminalEvent{
		ConversationID: "conv-parent-pin",
		SessionID:      "session-parent-pin",
		TurnID:         "turn-parent-pin",
		HandlerCase:    "direct",
		Status:         "completed",
		TraceID:        turnTraceID,
		TurnSpanID:     turnSpanID,
	})

	// Canary-probe: re-publish the hop until a DECODED llm.call span with
	// this hop id carries parent == the minted turn span, proving the
	// wiring map holds the pair. Byte containment alone is ambiguous (the
	// chat.turn span in the same batch carries the turn-span bytes too),
	// so the probe decodes the wire.
	deadline := time.Now().Add(3 * time.Second)
	hopPaired := false
	for time.Now().Before(deadline) && !hopPaired {
		obs(appmetrics.LLMCallRecord{
			Timestamp: time.Now(),
			Provider:  "openai",
			ModelID:   "test-model",
			SessionID: "session-parent-pin",
			LatencyMs: 1,
			TraceID:   turnTraceID,
			SpanID:    hopSpanID,
		})
		exp.Flush()
		for _, body := range cap.bodies {
			for _, sp := range pinDecodeSpans(body) {
				if sp.name == "llm.call" && sp.spanHex == hopSpanID && sp.parentHz == turnSpanID {
					hopPaired = true
					break
				}
			}
			if hopPaired {
				break
			}
		}
		if !hopPaired {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !hopPaired {
		// Wiring-failure marker (A1-6): the hop parents on an id no
		// exported span carries — the receiver renders an orphan tree.
		t.Fatal("llm.call hop never exported with parent_span_id == the minted turn span id")
	}

	// Decode every captured export body and assert the exact match.
	var turn *pinSpan
	for _, body := range cap.bodies {
		for _, sp := range pinDecodeSpans(body) {
			if sp.name == "chat.turn" && sp.traceHex == turnTraceID {
				s := sp
				turn = &s
			}
		}
	}

	// (1) chat.turn adopted the minted id — NOT an exporter random fill.
	if turn == nil {
		t.Fatalf("no chat.turn span decoded under trace %s", turnTraceID)
	}
	if turn.spanHex != turnSpanID {
		t.Errorf("chat.turn span_id = %q, want the minted %q (exporter random-filled: wiring lost TurnSpanID)",
			turn.spanHex, turnSpanID)
	}

	// (2) parent==turn-span match: a hop observed AFTER pairing (the
	// canary loop proved the map entry is live; the very first canaries
	// may precede the async terminal-sub map write, exactly the
	// pre-terminal race the pre-existing leaf-03 test tolerates) parents
	// on the chat.turn span's OWN exported span id.
	const trailingHop = "f0f1f2f3f4f5f6f7"
	obs(appmetrics.LLMCallRecord{
		Timestamp: time.Now(),
		Provider:  "openai",
		ModelID:   "test-model",
		SessionID: "session-parent-pin",
		LatencyMs: 1,
		TraceID:   turnTraceID,
		SpanID:    trailingHop,
	})
	exp.Flush()
	matched := false
	seen := map[string]bool{}
	for _, body := range cap.bodies {
		for _, sp := range pinDecodeSpans(body) {
			if sp.name != "llm.call" || sp.traceHex != turnTraceID || seen[sp.spanHex] {
				continue
			}
			seen[sp.spanHex] = true
			if sp.spanHex == trailingHop {
				matched = true
			}
			// Every hop that carries ANY parent must carry the turn span.
			if sp.parentHz != "" && sp.parentHz != turn.spanHex {
				t.Errorf("llm.call hop %s parent_span_id = %q, want chat.turn span_id %q (orphaned tree in the receiver)",
					sp.spanHex, sp.parentHz, turn.spanHex)
			}
		}
	}
	if !matched {
		t.Fatal("trailing llm.call hop never exported under the turn trace")
	}
	// The trailing hop (post-terminal, map definitely populated) must be
	// parented, and its parent must equal the chat.turn exported span id.
	for _, body := range cap.bodies {
		for _, sp := range pinDecodeSpans(body) {
			if sp.name == "llm.call" && sp.spanHex == trailingHop {
				if sp.parentHz != turn.spanHex {
					t.Errorf("post-terminal llm.call hop %s parent_span_id = %q, want chat.turn span_id %q (orphaned tree in the receiver)",
						trailingHop, sp.parentHz, turn.spanHex)
				}
			}
		}
	}
}

// TestOTLPTracesWiringNoMintedIDKeepsRandomFill pins requirement (3): an
// older publisher's terminal event (no TraceID/TurnSpanID) still exports
// chat.turn — under the exporter's random fill, never as an error or a
// dropped span.
func TestOTLPTracesWiringNoMintedIDKeepsRandomFill(t *testing.T) {
	cap := newCaptureTraces(t)
	b := bus.New(nil, nil)
	cfg := config.OTLPTracesConfig{
		Enabled:        true,
		Endpoint:       cap.srv.URL,
		SampleRate:     1.0,
		ExportInterval: 50 * time.Millisecond,
	}
	exp, _, subs, _ := wireOTLPTracesWithObserver(cfg, b, nil, slog.Default())
	if exp == nil {
		t.Fatal("enabled wiring returned nil exporter")
	}
	defer stopOTLPTraces(b, exp, subs)

	bus.PublishT(b, agent.TopicTurnTerminal, "test", agent.TurnTerminalEvent{
		ConversationID: "conv-nomint",
		SessionID:      "session-nomint",
		TurnID:         "turn-nomint",
		HandlerCase:    "direct",
		Status:         "completed",
		// TraceID and TurnSpanID intentionally absent (older publisher).
	})
	waitTraceBodies(t, cap, 1)
	exp.Flush()

	var turns []pinSpan
	for _, body := range cap.bodies {
		for _, sp := range pinDecodeSpans(body) {
			if sp.name == "chat.turn" {
				turns = append(turns, sp)
			}
		}
	}
	if len(turns) == 0 {
		t.Fatal("terminal without minted ids dropped the chat.turn span (fallback must stay random-fill, never an error)")
	}
	for _, sp := range turns {
		if len(sp.spanHex) != 16 || sp.spanHex == "0000000000000000" {
			t.Errorf("chat.turn span id = %q, want a non-zero exporter-filled 16-hex id", sp.spanHex)
		}
		if len(sp.traceHex) != 32 || sp.traceHex == "00000000000000000000000000000000" {
			t.Errorf("chat.turn trace id = %q, want a non-zero exporter-filled 32-hex id", sp.traceHex)
		}
	}
}
