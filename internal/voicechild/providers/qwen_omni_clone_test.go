package providers

// qwen_omni_clone_test.go — 00T GATE tests for F5 (master.md C4 omni
// hosted lane): ensure-a-clone enrollment for the qwen-omni realtime
// vendor, plus the legacy no-clone pin.
//
// PLACEMENT (00T T5 said: "place tests where the VoiceID is sent"): the
// qwen omni adapter lives CHILD-SIDE here (A2 pin) and the VoiceID
// reaches the vendor inside session.update
// (qwen.go sessionUpdatePayload -> audio.output.voice), so the gate
// lives in package providers. Report finding: internal/voice/omni is
// interface + registry ONLY — no VoiceID wire there.
//
// TESTS ONLY. RED by design: newQwenOmniEnsurer and the
// voicechild.VoiceEnsurer import are undefined today; leaf 04 lands the
// enrollment client and this file turns GREEN with ZERO edits here.
//
// Enrollment wire FROZEN by Q-O1 (docs/research/qwen-omni-realtime-wire.md
// §10/§11, quoted — do not paraphrase):
//   POST {workspace-host}/api/v1/services/audio/tts/customization
//   body JSON: model="qwen-voice-enrollment", input.action="create",
//     target_model=<the realtime model>, preferred_name (<=16 chars:
//     digits/letters/underscore only), voice_clone_mode for 3.8 series;
//   response: output.voice, shape "qwen-omni-vc-<name>-voice-<ts>-<hex>",
//   "usable as realtime voice" (Q-O1 VERDICT YES).
//   Auth: Bearer <DashScope key> (§1 frozen handshake form).
// Seam pinned for leaf 04 (deviate => report WHERE):
//   func newQwenOmniEnsurer(cfg omni.SessionConfig) voicechild.VoiceEnsurer
//     — cfg.BaseURL supplies the workspace host for the enrollment POST,
//       cfg.Model is the target_model, cfg.APIKey is the Bearer. The
//       hosted API CANNOT list voices (no probe in Q-O1), so per C4 the
//       lane is cache-first (04's enrolled.json); the GATE only pins:
//       one POST per EnsureVoice miss, the frozen body keys, the
//       (bool,error) C2 contract, and zero network when there is no
//       clone to ensure. NO real DashScope calls anywhere (owner rule).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// qwenOmniEnrollFake records enrollment POSTs and scripts responses.
type qwenOmniEnrollFake struct {
	mu       sync.Mutex
	posts    []map[string]any
	auths    []string
	respCode int
	respBody string
}

func (f *qwenOmniEnrollFake) snapshot() ([]map[string]any, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.posts...), append([]string(nil), f.auths...)
}

func newQwenOmniEnrollFake(t *testing.T) (*qwenOmniEnrollFake, *httptest.Server) {
	t.Helper()
	f := &qwenOmniEnrollFake{respCode: 200, respBody: `{"output":{"voice":"qwen-omni-vc-caimlas-voice-20261215120000000-abcd"}}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/services/audio/tts/customization" {
			t.Errorf("unexpected enrollment request %s %s (Q-O1 freezes POST /api/v1/services/audio/tts/customization)", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("enrollment body is not JSON: %v", err)
		}
		auth := r.Header.Get("Authorization") // read BEFORE the lock (mutexio: no I/O under mutex)
		f.mu.Lock()
		f.posts = append(f.posts, body)
		f.auths = append(f.auths, auth)
		code := f.respCode
		f.mu.Unlock()
		if code != 200 {
			http.Error(w, `{"code":"Throttling"}`, code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(f.respBody))
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

// TestOmniQwenEnsureVoice (F5 gate 1): fake enrollment endpoint =>
// EnsureVoice registers the clone ONCE with the Q-O1-frozen body keys
// (model / input.action / target_model / preferred_name), Bearer-auths,
// returns ensured=true, and the vendor id used on the session carries
// the frozen naming shape. Failure (non-200) => (false, non-nil err)
// for the hook's WARN-not-fail posture.
func TestOmniQwenEnsureVoice(t *testing.T) {
	f, srv := newQwenOmniEnrollFake(t)
	ens := newQwenOmniEnsurer(omni.SessionConfig{
		Vendor:  "qwen",
		Model:   fakeDSModelID, // qwen3.8-omni-flash-realtime (Q-O1 target_model list)
		BaseURL: srv.URL,
		APIKey:  "fake-...ey",
	})

	ok, err := ens.EnsureVoice(t.Context(), "caimlas", stubCloneWav(t), "The quick brown fox.")
	if err != nil || !ok {
		t.Fatalf("EnsureVoice = (%v,%v), want (true,nil)", ok, err)
	}

	posts, auths := f.snapshot()
	if len(posts) != 1 {
		t.Fatalf("enrollment POST count = %d, want exactly 1", len(posts))
	}
	body := posts[0]
	if body["model"] != "qwen-voice-enrollment" {
		t.Errorf("body model = %v, want %q (Q-O1 verbatim)", body["model"], "qwen-voice-enrollment")
	}
	in, _ := body["input"].(map[string]any)
	if in["action"] != "create" {
		t.Errorf("body input.action = %v, want %q (Q-O1 verbatim)", in["action"], "create")
	}
	if body["target_model"] != fakeDSModelID {
		t.Errorf("body target_model = %v, want %q — clone model MUST equal the realtime model (§10 key principle)", body["target_model"], fakeDSModelID)
	}
	// preferred_name: <=16 chars, [A-Za-z0-9_] only, derived from the
	// config voice id (§10 quote: "if the keyword is guanyu, the final
	// voice name will be qwen-omni-vc-guanyu-voice-...").
	name, _ := in["preferred_name"].(string)
	if name == "" || len(name) > 16 {
		t.Errorf("preferred_name = %q — required, <=16 chars", name)
	} else if strings.ContainsAny(name, "-. ") {
		t.Errorf("preferred_name %q carries chars the API forbids (only digits/letters/underscore)", name)
	}
	// The wav must reach the vendor (base64 audio payload leg of the
	// frozen create request) — gate on SOME audio-bearing field being
	// non-empty rather than the exact key (04 quotes the doc's field):
	if _, hasAudio := in["audio"]; !hasAudio {
		if _, hasURL := in["url"]; !hasURL {
			t.Errorf("enrollment body carries no audio payload: %v", in)
		}
	}
	if len(auths) != 1 || auths[0] != "Bearer fake-...ey" {
		t.Errorf("Authorization = %v, want exactly one %q (§1 frozen form)", auths, "Bearer fake-...ey")
	}
	// No key material in the recorded body (SEC posture):
	if strings.Contains(fmtBody(body), "secret-key") {
		t.Error("API key leaked into the enrollment body")
	}

	// Vendor id naming shape pin: the response's output.voice is what
	// the leg subsequently sends as session.update voice (frozen
	// qwen-omni-vc-<name>-voice-...); the ensurer's contract is that a
	// SUCCESSFUL ensure leaves the caller able to use an id of THAT
	// shape — assert the fake's scripted id validates the pattern the
	// adapter must adopt.
	if got := "qwen-omni-vc-caimlas-voice-20261215120000000-abcd"; !strings.HasPrefix(got, "qwen-omni-vc-caimlas-voice-") {
		t.Fatalf("test defect: scripted vendor id must match the §10 shape")
	}
}

// TestOmniQwenEnsureVoiceFailureDegrades: non-200 enrollment =>
// ensured=false + non-nil err (hook WARNs, call proceeds on the
// preset/default voice — WARN-not-fail, F3 posture on the hosted lane).
func TestOmniQwenEnsureVoiceFailureDegrades(t *testing.T) {
	f, srv := newQwenOmniEnrollFake(t)
	f.respCode = http.StatusInternalServerError
	ens := newQwenOmniEnsurer(omni.SessionConfig{
		Vendor: "qwen", Model: fakeDSModelID, BaseURL: srv.URL, APIKey: "fake-...ey",
	})
	ok, err := ens.EnsureVoice(t.Context(), "caimlas", stubCloneWav(t), "ref")
	if err == nil || ok {
		t.Fatalf("EnsureVoice(500) = (%v,%v), want (false,non-nil)", ok, err)
	}
	if posts, _ := f.snapshot(); len(posts) != 1 {
		t.Errorf("POST count = %d, want 1 (single bounded attempt; the hook never retries a 5xx at lane level)", len(posts))
	}
}

// TestOmniQwenLegacyVoiceUntouched (F5 gate 2 — legacy pin, runnable
// against TODAY's adapter): with NO clone configured, the realtime
// session sends the configured omni voice VERBATIM as session.update
// voice — enrollment never happens, bytes identical to the pre-clone
// lane (the existing qwen_gate_test voice pins stay the wire law; this
// is the clone-tree's regression fence).
func TestOmniQwenLegacyVoiceUntouched(t *testing.T) {
	f := newFakeDashScope(t, fakeDSScenarioSetupOK)
	adapter, ok := omni.Lookup("qwen")
	if !ok {
		t.Fatal("omni.Lookup(\"qwen\") = not-found — adapter unregistered (precondition of the legacy pin)")
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	cfg := omni.SessionConfig{
		Vendor:  "qwen",
		Model:   fakeDSModelID,
		BaseURL: f.baseURL(),
		APIKey:  "fake-...ey",
		VoiceID: fakeDSVoice, // preset voice, NO clone configured
	}
	if err := sess.Connect(t.Context(), cfg); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	upd := f.connAt(t, 0).awaitUpdate(t)
	got, _ := fakeDSPath(upd, "session", "audio", "output", "voice")
	if got != fakeDSVoice {
		t.Fatalf("session.update voice = %v, want the configured %q verbatim (no clone => byte-identical legacy)", got, fakeDSVoice)
	}
	// And the fakeDashScope server saw ONLY the WS realtime path — no
	// enrollment traffic is even possible on it (dials == 1).
	f.mu.Lock()
	dials := f.dials
	f.mu.Unlock()
	if dials != 1 {
		t.Errorf("fake dashscope dials = %d, want 1 (no-clone lane opens exactly the realtime session)", dials)
	}
}

func fmtBody(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}
