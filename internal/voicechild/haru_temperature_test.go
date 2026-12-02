package voicechild

// Haru session-temperature resolution pin (bughunt 2026-11-30 H6).
// The keys wire's haru_temperature is omitempty (voice_keys.go), so an
// absent selector decodes 0 and MUST NOT reach the session as 0 - the
// #204 silence class. The rows, exactly as decided:
//
//	keys frame WITHOUT haru_temperature => start message carries 0.6
//	keys frame WITH 0.05                => session gets 0.6 + WARN
//	keys frame WITH 0.7                 => 0.7 verbatim
//
// All rows ride the REAL production path: live child, real keys-frame
// decode, the real haruAttach, the real speechcpp Connect against the
// committed fake CA server; the start JSON is asserted verbatim at the
// fake's recorded traffic.
//
// UNTAGGED (bughunt 2026-11-30 RG3-H2): this pin previously carried
// //go:build e2e INSIDE internal/voicechild/, a tag no make target
// compiles (every -tags e2e target scopes ./e2e/ only) — the pin was
// unreachable dead weight. It now runs in the plain
// `go test ./internal/voicechild/` tier.

import (
	"strings"
	"testing"
	"time"
)

// haruStartTemperatureOf extracts the recorded start message's
// temperature value from the fake conn's recorded traffic.
func haruStartTemperatureOf(t *testing.T, rec *fakeHaruConnRecord) string {
	t.Helper()
	start := rec.startJSON()
	if start == "" {
		t.Fatalf("fake recorded no start message (session never dialed the start)")
	}
	idx := strings.Index(start, `"temperature":`)
	if idx < 0 {
		t.Fatalf("start message carries no temperature: %s", start)
	}
	rest := start[idx+len(`"temperature":`):]
	end := strings.IndexAny(rest, ",}")
	if end < 0 {
		t.Fatalf("start temperature unterminated: %s", start)
	}
	return strings.TrimSpace(rest[:end])
}

// TestHaruSessionTemperatureRows pins the three H6 rows through the
// real attach path.
func TestHaruSessionTemperatureRows(t *testing.T) {
	cases := []struct {
		name string
		sel  map[string]string // haru selectors for the keys line
		want string            // temperature value in the start message
		warn bool              // expect the speak-floor WARN
	}{
		{
			name: "absent selector falls back to the frozen default",
			sel:  map[string]string{"haru_addr": "PLACEHOLDER"},
			want: "0.6",
		},
		{
			name: "sub-floor selector is floored to the default with the WARN",
			sel:  map[string]string{"haru_addr": "PLACEHOLDER", "haru_temperature": "0.05"},
			want: "0.6",
			warn: true,
		},
		{
			name: "healthy selector rides verbatim",
			sel:  map[string]string{"haru_addr": "PLACEHOLDER", "haru_temperature": "0.7"},
			want: "0.7",
		},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakeHaruServerNew(t)
			ccid := "harutemp" + string(rune('a'+i))
			sel := map[string]string{"haru_addr": fake.addr()}
			for k, v := range tc.sel {
				if k != "haru_addr" {
					sel[k] = v
				}
			}
			h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, sel))
			writeMicChunk(t, h.micIn, 2)
			fakeHaruAwait(t, 10*time.Second, "haru leg attach (fake CA server never dialed)", func() bool {
				return fake.connCount() >= 1
			})
			rec := fake.connsSnapshot()[0]
			// Wait until the start message has landed (attach dials
			// asynchronously now - H4 made the attach async).
			fakeHaruAwait(t, 10*time.Second, "start message recorded", func() bool {
				return rec.startJSON() != ""
			})
			if got := haruStartTemperatureOf(t, rec); got != tc.want {
				t.Fatalf("session start temperature = %s, want %s (start=%s)", got, tc.want, rec.startJSON())
			}
			if tc.warn && !h.capLog.contains("speak floor renders silence") {
				t.Fatalf("sub-floor temperature produced no speak-floor WARN")
			}
			if !tc.warn && h.capLog.contains("speak floor renders silence") {
				t.Fatalf("healthy temperature produced a spurious speak-floor WARN")
			}
		})
	}
}
