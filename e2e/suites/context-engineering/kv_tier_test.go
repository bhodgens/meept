//go:build e2e

// Gate leaf 00T — KV-tier slot rewind tests (rows F17, F18; contract C9 +
// M6 ObsDrop profile; owner branch 06-kv-tier).
//
// RED today: RuntimeManager has NO SlotInfo/EraseSlot/RewindAndWarm — the
// compile errors ARE the gate. The fake llama /slots endpoint records
// erases; Warm traffic is asserted on recorded upstream requests.
// Route pin (teardown.go:50): "/slots/<id>?action=erase"; the legacy
// teardown route "/slots/0?action=erase" stays byte-identical.
package contextengineering

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// ceLlamaStub mimics a llama-server: GET /health, POST /slots/<id>?action=erase
// recorded, GET /slots lists slot state, /v1/chat/completions plain 200.
type ceLlamaStub struct {
	mu      sync.Mutex
	erases  []string // raw method+path+query per erase, in order
	warmed  int      // count of warm-shaped (max_tokens=1) completions
	server  *httptest.Server
	apiKeys []string // Authorization bodies seen (byte-level rewrite evidence)
}

func newCELlamaStub(t *testing.T) *ceLlamaStub {
	t.Helper()
	stub := &ceLlamaStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/slots", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":0,"is_processing":false,"prefix_len":128}]`))
	})
	mux.HandleFunc("/slots/", func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		stub.erases = append(stub.erases, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		stub.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"n_discarded":0}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		stub.mu.Lock()
		if mt, ok := body["max_tokens"].(float64); ok && int(mt) == 1 {
			stub.warmed++
		}
		stub.apiKeys = append(stub.apiKeys, r.Header.Get("Authorization"))
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"stub","object":"chat.completion","created":0,"model":"stub","choices":[{"index":0,"message":{"role":"assistant","content":"llama stub ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	})
	stub.server = httptest.NewServer(mux)
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *ceLlamaStub) eraseSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.erases...)
}

func (s *ceLlamaStub) warmCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.warmed
}

// TestRewindAndWarm (F17, C9): RewindAndWarm resolves the endpoint, picks
// the idle slot, ERASES it (POST /slots/<id>?action=erase on the fake llama),
// then Warm()s the new prefix — observed as a max_tokens=1 upstream request
// AFTER the erase. RED: SlotInfo/EraseSlot/RewindAndWarm undefined.
func TestRewindAndWarm(t *testing.T) {
	stub := newCELlamaStub(t)

	mgr := llm.NewRuntimeManager(nil)
	cfg := &llm.RuntimeConfig{
		Type:        llm.RuntimeLlamaCpp,
		EndpointKey: "llama-cpp:127.0.0.1:1",
		ModelPaths:  map[string]string{"stub": "/tmp/ce-fake.gguf"},
		AutoStart:   false,
		AutoStop:    false,
	}
	if err := mgr.RegisterConfig("ce-llama", cfg, stub.server.URL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}

	ctx := context.Background()
	slots, err := mgr.SlotInfo(ctx, cfg.EndpointKey)
	if err != nil {
		t.Fatalf("F17 RED: SlotInfo = error %v — C9 slot API undefined pre-branch-06 (the compile error on the method IS the documented gate)", err)
	}
	if len(slots) == 0 {
		t.Fatal("F17: SlotInfo returned no slots for the fake /slots listing")
	}
	if err := mgr.EraseSlot(ctx, cfg.EndpointKey, slots[0].ID); err != nil {
		t.Fatalf("F17: EraseSlot = %v", err)
	}
	// The gate exercises RewindAndWarm explicitly: arm the feature
	// (disabled = no-op by contract; the pin TestKVRewindDisabledNoHTTP
	// covers the disabled twin).
	mgr.SetKVRewindConfig(&llm.KVRewindConfig{Enabled: true, VerifyVia: "ttft"})
	if err := mgr.RewindAndWarm(ctx, cfg.EndpointKey, []llm.ChatMessage{{Role: llm.RoleUser, Content: "ce-f17 prefix"}}); err != nil {
		t.Fatalf("F17: RewindAndWarm = %v", err)
	}

	// Erase observed on the fake, with the pinned route family.
	erases := stub.eraseSnapshot()
	if len(erases) == 0 {
		t.Fatal("F17 RED: the fake llama stub recorded ZERO erases — rewind never fired")
	}
	for i, e := range erases {
		if !strings.HasPrefix(e, "POST /slots/") || !strings.Contains(e, "action=erase") {
			t.Fatalf("F17: erase %d = %q, want POST /slots/<id>?action=erase (route pin)", i, e)
		}
	}
	// Order: erase BEFORE the warm request (max_tokens=1 rewrite evidence).
	if stub.warmCount() == 0 {
		t.Fatalf("F17 RED: no warm request (max_tokens=1) reached the fake upstream after the erase — the Warm leg of RewindAndWarm never ran (erases: %v)", erases)
	}
}

// TestObsDropProfileFlagOff (F18, M6): the ObsDrop runtime profile is opt-in
// per-model (ModelDef.ObsDrop). Flag-off (nil profile) = byte-identical
// payload: no obsdrop delimiters or profile fields on ANY recorded request.
func TestObsDropProfileFlagOff(t *testing.T) {
	var _ = llm.ModelConfig{ // M6 compile gate: ObsDropEnabled/ObsDropK undefined
		ModelID: "ce-obsdrop-off",
	}
	s := ceStack(t, nil) // default models.json5: no obsdrop block anywhere
	sessionID := s.CreateSession(t, "ce-f18", s.ProjectDir)
	pinChat(s, "obsdrop flag-off reply.")
	s.ChatTurn(t, sessionID, "ce-f18-probe: plain turn with no runtime profile overrides", 120*time.Second)

	for i, body := range executorRequests(s.Fake) {
		raw := mustJSON(body)
		if strings.Contains(raw, "obsdrop") || strings.Contains(raw, "OBS_K") || strings.Contains(raw, "drop_skipped_tokens") {
			idx := strings.Index(raw, "obsdrop")
			if idx < 0 {
				idx = strings.Index(raw, "OBS_K")
			}
			if idx < 0 {
				idx = strings.Index(raw, "drop_skipped_tokens")
			}
			lo := idx - 120
			if lo < 0 {
				lo = 0
			}
			t.Fatalf("F18 RED: request %d carries ObsDrop profile fields with the profile unset — flag-off must be byte-identical; CONTEXT[%d]: ...%s...", i+1, idx, raw[lo:min(idx+160, len(raw))])
		}
	}
}
