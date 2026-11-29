package daemon

// T4 fixture seams: frameForOmniPosture + readOmniKeysWire. These are
// TEST helpers defined here (the gate file's own plumbing, not
// production code); they compile against today's symbols except for the
// keysWire omni_* fields, which land with the implementing leaf.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
)

// frameForOmniPosture builds the setup frame whose keys emission the
// posture gate observes. promptText is the turn text the SAME
// sensitivity signal the text lane consults scans (the marker makes the
// turn sensitive through the reused scanner double); it is the caller's
// content that decides sensitivity — never a hand-set boolean inline in
// the emit path.
func frameForOmniPosture(ccid, promptText string) voice.Frame {
	return voice.Frame{CallID: ccid, Event: voice.EventSetup, Text: promptText}
}

// readOmniKeysWire drains the fixture socket's next keys line and decodes
// it into a keysWire — the exact wire shape the child would receive. The
// omni_* fields decode as "" until the implementing leaf emits them,
// which is precisely what the zero-field assertions pin.
func readOmniKeysWire(t *testing.T, lines <-chan string) (kw keysWire) {
	t.Helper()
	select {
	case line := <-lines:
		if err := json.Unmarshal([]byte(line), &kw); err != nil {
			t.Fatalf("keys line decode: %v: %s", err, line)
		}
		return kw
	case <-time.After(5 * time.Second):
		t.Fatal("no keys line emitted within 5s (sendKeysFrame did not run on setup)")
		return keysWire{}
	}
}

// TestReadOmniKeysWireFixtureSanity guards the fixture seams themselves
// (RED only for missing implementation: today the posture tests fail at
// the omni field references, never here).
func TestReadOmniKeysWireFixtureSanity(t *testing.T) {
	kw := readOmniKeysWireFromLine(t, `{"call_id":"cc-x","event":"keys","stt_vendor":"deepgram"}`)
	if kw.CallID != "cc-x" || kw.Event != keysEvent || kw.STTVendor != "deepgram" {
		t.Fatalf("keys wire decode broken in the gate fixture: %+v", kw)
	}
}

// readOmniKeysWireFromLine decodes one raw keys line through the same
// shape the child decoder uses.
func readOmniKeysWireFromLine(t *testing.T, line string) keysWire {
	t.Helper()
	var kw keysWire
	if err := json.Unmarshal([]byte(line), &kw); err != nil {
		t.Fatalf("keys line decode: %v: %s", err, line)
	}
	return kw
}

// omniPostureProvidersConfigForTest builds the provider registry the
// posture fixture injects into VoiceWiring.omniProvidersConfig (the
// SAME shape resolveOmniPostureModelForTest constructs — provider row
// "google", model gemini-live-omni-gate at the given posture). The
// helper verifies the ref resolves through the text-lane lookup before
// handing the config over.
func omniPostureProvidersConfigForTest(t *testing.T, posture llm.Posture) *llm.ProvidersConfig {
	t.Helper()
	cfg := &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"google": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "https://generativelanguage.googleapis.com",
					APIKey:  "${OMN...Y}",
					NoAuth:  false,
				},
				Models: map[string]llm.ModelDef{
					"gemini-live-omni-gate": {
						Name:         "gemini-live-omni-gate",
						DataPosture:  posture,
						Capabilities: []string{"realtime", "audio"},
					},
				},
			},
		},
	}
	if llm.ResolveModelRef(omniPostureModelRef, cfg) == nil {
		t.Fatalf("ResolveModelRef(%s) = nil through the text-lane registry lookup", omniPostureModelRef)
	}
	return cfg
}
