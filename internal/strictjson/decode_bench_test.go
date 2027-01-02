package strictjson_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/strictjson"
)

// benchExtraKey is the single unknown top-level key in benchPayload. It makes
// Warn report an unknown field and Strict reject the payload, so the
// detection/rejection paths are measured on the same bytes as the
// map[string]any baseline.
const benchExtraKey = "client_version"

// benchPayload is the fixed hot-path payload for every benchmark below: a
// retainClaim-shaped RPC params object (retainClaimParams keys, 3 premises,
// 2 tags, 194 bytes) plus the unknown key. Built once at package level.
// Byte-identical to benchHotPathRetainClaimExtra in
// internal/rpc/hotpath_bench_test.go.
var benchPayload = []byte(`{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"],"client_version":"1.4.0"}`)

// benchPayloadClean is benchPayload without the unknown key (169 bytes): the
// success path every mode takes when a caller sends exactly the typed fields.
// Byte-identical to benchHotPathRetainClaim in internal/rpc/hotpath_bench_test.go.
var benchPayloadClean = []byte(`{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"]}`)

// benchClaimParams mirrors internal/rpc.retainClaimParams (same json tags).
type benchClaimParams struct {
	Text       string   `json:"text"`
	Premises   []string `json:"premises,omitempty"`
	Source     string   `json:"source,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

var benchPayloadCases = []struct {
	name     string
	data     []byte
	extraKey bool
}{
	{name: "extra_key", data: benchPayload, extraKey: true},
	{name: "clean", data: benchPayloadClean},
}

// benchSilenceSlog swaps the default slog handler for a discard handler for the
// duration of the benchmark, so Warn's one log line per unknown key does not
// drown the measured path in stderr writes. The handler Enabled check stays
// inside the measured path.
func benchSilenceSlog(b *testing.B) {
	b.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
}

func benchTypedDecode(b *testing.B, mode strictjson.Mode, data []byte, extraKey bool) {
	b.ReportAllocs()
	wantErr := mode == strictjson.Strict && extraKey
	wantUnknown := mode == strictjson.Warn && extraKey

	// Pre-flight outside the timed loop: pin the decode outcome the table in
	// docs/ci/typed-decode-cost.md relies on.
	var probe benchClaimParams
	unknown, err := strictjson.Decode(data, &probe, mode)
	if wantErr {
		var ufe *strictjson.UnknownFieldsError
		if !errors.As(err, &ufe) || len(ufe.Fields) != 1 || ufe.Fields[0] != benchExtraKey {
			b.Fatalf("pre-flight: want *UnknownFieldsError for %q, got err=%v unknown=%v", benchExtraKey, err, unknown)
		}
	} else if err != nil {
		b.Fatalf("pre-flight: unexpected decode error: %v", err)
	}
	if wantUnknown {
		if len(unknown) != 1 || unknown[0] != benchExtraKey {
			b.Fatalf("pre-flight: want unknown=[%q], got %v", benchExtraKey, unknown)
		}
	} else if len(unknown) != 0 {
		b.Fatalf("pre-flight: want no unknown keys, got %v", unknown)
	}
	if err == nil && probe.Text == "" {
		b.Fatal("pre-flight: decode did not populate the typed target")
	}

	b.SetBytes(int64(len(data)))
	for b.Loop() {
		var dst benchClaimParams
		_, err := strictjson.Decode(data, &dst, mode)
		if (err != nil) != wantErr {
			b.Fatalf("decode outcome changed mid-benchmark: %v", err)
		}
	}
}

func BenchmarkStrictjson_Lenient_Typed(b *testing.B) {
	for _, tc := range benchPayloadCases {
		b.Run(tc.name, func(b *testing.B) {
			benchTypedDecode(b, strictjson.Lenient, tc.data, tc.extraKey)
		})
	}
}

func BenchmarkStrictjson_Warn_Typed(b *testing.B) {
	benchSilenceSlog(b)
	for _, tc := range benchPayloadCases {
		b.Run(tc.name, func(b *testing.B) {
			benchTypedDecode(b, strictjson.Warn, tc.data, tc.extraKey)
		})
	}
}

func BenchmarkStrictjson_Strict_Typed(b *testing.B) {
	for _, tc := range benchPayloadCases {
		b.Run(tc.name, func(b *testing.B) {
			benchTypedDecode(b, strictjson.Strict, tc.data, tc.extraKey)
		})
	}
}

func BenchmarkStrictjson_MapAny_Baseline(b *testing.B) {
	for _, tc := range benchPayloadCases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				var dst map[string]any
				if err := json.Unmarshal(tc.data, &dst); err != nil {
					b.Fatalf("map decode: %v", err)
				}
				if len(dst) == 0 {
					b.Fatal("map decode: empty result")
				}
			}
		})
	}
}

// The two map-shaped hot-path baselines live in strictjson_test, not in
// internal/rpc: the mapany ratchet bans new map[string]any literals in seam
// packages, and a benchmark harness needs them to measure the pre-conversion
// cost. Payload bytes are byte-identical to the typed RPC benchmarks.

// BenchmarkRPC_HotPath_MapAny is the map[string]any baseline for the same
// retainClaim params bytes: the pre-conversion decode shape.
func BenchmarkRPC_HotPath_MapAny(b *testing.B) {
	for _, tc := range benchPayloadCases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				var dst map[string]any
				if err := json.Unmarshal(tc.data, &dst); err != nil {
					b.Fatalf("map decode: %v", err)
				}
				if len(dst) == 0 {
					b.Fatal("map decode: empty result")
				}
			}
		})
	}
}

const benchEncodeMapID = "claim_9f3c2a41"

// BenchmarkRPC_HotPath_EncodeMap marshals the map[string]any{"id": id}
// response shape; the map literal is built per response, exactly as the
// converted handler did before the typed response.
func BenchmarkRPC_HotPath_EncodeMap(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := json.Marshal(map[string]any{"id": benchEncodeMapID}); err != nil {
			b.Fatal(err)
		}
	}
}
