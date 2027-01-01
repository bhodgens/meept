package rpc

import (
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/strictjson"
)

// benchHotPathID is the claim id the {id} response benchmarks marshal.
const benchHotPathID = "claim_9f3c2a41"

// benchHotPathExtraKey is the single unknown top-level key in
// benchHotPathRetainClaimExtra.
const benchHotPathExtraKey = "client_version"

// benchHotPathRetainClaim is the fixed retainClaim params payload: the
// retainClaimParams keys (3 premises, 2 tags, 169 bytes). Built once at
// package level. Byte-identical to benchPayloadClean in
// internal/strictjson/decode_bench_test.go.
var benchHotPathRetainClaim = []byte(`{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"]}`)

// benchHotPathRetainClaimExtra is benchHotPathRetainClaim plus the unknown key
// (194 bytes), so the Warn/Strict detection paths are measured on the same
// bytes as the map[string]any baseline. Byte-identical to benchPayload in
// internal/strictjson/decode_bench_test.go.
var benchHotPathRetainClaimExtra = []byte(`{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"],"client_version":"1.4.0"}`)

var benchHotPathRetainClaimPayloads = []struct {
	name     string
	data     []byte
	extraKey bool
}{
	{name: "clean", data: benchHotPathRetainClaim},
	{name: "extra_key", data: benchHotPathRetainClaimExtra, extraKey: true},
}

// benchHotPathSilenceSlog swaps the default slog handler for a discard handler
// for the duration of the benchmark, so Warn's one log line per unknown key
// does not drown the measured path in stderr writes. The handler Enabled check
// stays inside the measured path.
func benchHotPathSilenceSlog(b *testing.B) {
	b.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
}

func benchHotPathTypedDecode(b *testing.B, mode strictjson.Mode, data []byte, extraKey bool) {
	b.ReportAllocs()
	wantErr := mode == strictjson.Strict && extraKey
	wantUnknown := mode == strictjson.Warn && extraKey

	// Pre-flight outside the timed loop: the seam decodes into the handler's own
	// target type (retainClaimParams, internal/rpc/epistemic.go).
	var probe retainClaimParams
	unknown, err := strictjson.Decode(data, &probe, mode)
	if wantErr {
		var ufe *strictjson.UnknownFieldsError
		if !errors.As(err, &ufe) || len(ufe.Fields) != 1 || ufe.Fields[0] != benchHotPathExtraKey {
			b.Fatalf("pre-flight: want *UnknownFieldsError for %q, got err=%v unknown=%v", benchHotPathExtraKey, err, unknown)
		}
	} else if err != nil {
		b.Fatalf("pre-flight: unexpected decode error: %v", err)
	}
	if wantUnknown {
		if len(unknown) != 1 || unknown[0] != benchHotPathExtraKey {
			b.Fatalf("pre-flight: want unknown=[%q], got %v", benchHotPathExtraKey, unknown)
		}
	} else if len(unknown) != 0 {
		b.Fatalf("pre-flight: want no unknown keys, got %v", unknown)
	}
	if err == nil && probe.Text == "" {
		b.Fatal("pre-flight: decode did not populate the typed target")
	}

	b.SetBytes(int64(len(data)))
	for b.Loop() {
		var p retainClaimParams
		_, err := strictjson.Decode(data, &p, mode)
		if (err != nil) != wantErr {
			b.Fatalf("decode outcome changed mid-benchmark: %v", err)
		}
	}
}

// BenchmarkRPC_HotPath_Typed measures the memory.retainClaim params decode on
// the rpc.epistemic seam: strictjson.Decode into retainClaimParams
// (internal/rpc/epistemic.go), at each C1 mode and over both payload variants.
func BenchmarkRPC_HotPath_Typed(b *testing.B) {
	benchHotPathSilenceSlog(b)
	modes := []struct {
		name string
		mode strictjson.Mode
	}{
		{name: "lenient", mode: strictjson.Lenient},
		{name: "warn", mode: strictjson.Warn},
		{name: "strict", mode: strictjson.Strict},
	}
	for _, m := range modes {
		b.Run(m.name, func(b *testing.B) {
			for _, tc := range benchHotPathRetainClaimPayloads {
				b.Run(tc.name, func(b *testing.B) {
					benchHotPathTypedDecode(b, m.mode, tc.data, tc.extraKey)
				})
			}
		})
	}
}

// BenchmarkRPC_HotPath_EncodeStruct marshals the typed {"id": ...} response
// (rpcIDResult, internal/rpc/epistemic.go) returned by memory.retainClaim.
func BenchmarkRPC_HotPath_EncodeStruct(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := json.Marshal(rpcIDResult{ID: benchHotPathID}); err != nil {
			b.Fatal(err)
		}
	}
}
