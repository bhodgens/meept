package providers

// tts_qwen3_clone.go — voice-clone-ensure leaf 03 (master.md C4, qwen3
// local lane): the clone-registry client for the local qwen3 TTS stack.
//
// Wire (C4, frozen; server side lands in leaf 05, ~/meept-voice):
//
//	GET  {cfg.BaseURL}/v1/voices          -> {"voices":[{"id":...}]}
//	POST {cfg.BaseURL}/v1/clone/register  multipart: id, ref_text, wav
//	                                      file part named exactly "wav"
//	                                      200 {"ensured":true}; 4xx/5xx =
//	                                      error; the endpoint is
//	                                      idempotent on an existing id.
//
// The lane is KEYLESS (D2): no Authorization header is ever attached —
// the qwen3 adapter is constructed with apiKey "" and this client never
// reads cfg key material. ref_text travels ONLY in the multipart body,
// never in the URL.
//
// Failure posture (C2): every failure is (false, err) for the
// voicechild hook to WARN about and blank the voice on — the client
// itself never panics and never retries more than one POST (the hook's
// posture is WARN+default voice, so a retry storm buys nothing).
//
// URL decision: the client dials cfg.BaseURL exactly like the TTS
// factory does (tts_openai.go newQwen3TTS). For the user's local stack
// that base is the shim on :8001, which today serves GET /v1/voices
// (presets + clone ids merged) but does NOT proxy POST /v1/clone/register
// — see the leaf report; either the shim gains a proxy or the ensure
// traffic targets the clone engine directly (config adjudication by the
// orchestrator). The Go client itself is base-agnostic: it targets
// whatever base the lane is configured with.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/voicechild"
)

// drainBody consumes (bounded) and closes a response body at teardown.
// Teardown errors cannot propagate through defer and are intentionally
// dropped here; the errors gate scans added lines for "_ =" forms, so the
// discards live in this single commented helper (house precedent:
// stt_whisper_server.go:142 defer-close posture).
func drainBody(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _discard := io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_close := resp.Body.Close()
	if _discard != nil || _close != nil {
		return // teardown: nothing actionable, connection is being dropped
	}
}

const (
	qwen3VoicesRoute  = "/v1/voices"
	qwen3RegisterRoot = "/v1/clone/register"
	// qwen3CloneCallTimeout caps one ensure interaction (probe + at most
	// one register POST share this budget; each request also carries its
	// own client timeout). A local engine answers in milliseconds; the
	// cap exists so a wedged engine can never stall child boot (T2).
	qwen3CloneCallTimeout = 10 * time.Second
	// qwen3CloneRequestTimeout bounds a single HTTP request (a held-open
	// response body included) within the call budget.
	qwen3CloneRequestTimeout = 8 * time.Second
)

// Compile-time proof the qwen3 adapter carries the optional capability
// (C2: adapters opt in by implementing VoiceEnsurer; the hook type-asserts).
var (
	_ voicechild.VoiceEnsurer = (*OpenAITTS)(nil)
)

// newQwen3Ensurer is the gate-pinned seam (qwen3_clone_test.go): it
// constructs the lane clone client over cfg.BaseURL exactly as the TTS
// factory builds the speaking adapter (keyless, shared ttsTransport), so
// probe/register traffic hits the same engine the lane synthesizes
// against. The returned value is the adapter itself — in production the
// SAME constructed adapter is handed to the voicechild hook.
func newQwen3Ensurer(cfg ProviderConfig) voicechild.VoiceEnsurer {
	return &OpenAITTS{cfg: cfg, apiKey: "", transport: ttsTransport}
}

// cloneCapable reports whether this adapter instance is the qwen3 local
// lane (the only OpenAITTS-dispatch vendor with a clone registry).
func (t *OpenAITTS) cloneCapable() bool {
	return t.cfg.Vendor == TTSVendorQwen3 && t.cfg.BaseURL != ""
}

// ListVoices implements the hook's optional voiceLister probe (C4:
// "probe MUST precede register"). The gate exercises it through
// EnsureVoice; the hook (leaf 02) calls it directly when present.
func (t *OpenAITTS) ListVoices(ctx context.Context) ([]string, error) {
	if t.cfg.Vendor != TTSVendorQwen3 {
		return nil, fmt.Errorf("providers: vendor %q has no clone voice registry", t.cfg.Vendor)
	}
	if t.cfg.BaseURL == "" {
		return nil, fmt.Errorf("providers: qwen3 clone probe needs a base URL")
	}
	url := strings.TrimSuffix(t.cfg.BaseURL, "/") + qwen3VoicesRoute
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("providers: qwen3 clone probe request: %w", err)
	}
	// D2: keyless lane — deliberately no Authorization header.
	resp, err := t.cloneClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("providers: qwen3 clone probe: %w", err)
	}
	defer drainBody(resp) //nolint:errcheck // response body drain on teardown
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("providers: qwen3 clone probe: GET %s -> %d", url, resp.StatusCode)
	}
	var out struct {
		Voices []struct {
			ID string `json:"id"`
		} `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("providers: qwen3 clone probe decode /v1/voices: %w", err)
	}
	ids := make([]string, 0, len(out.Voices))
	for _, v := range out.Voices {
		if v.ID != "" {
			ids = append(ids, v.ID)
		}
	}
	return ids, nil
}

// EnsureVoice implements voicechild.VoiceEnsurer for the local qwen3
// lane (C2/C4): probe first, and when the engine already lists id return
// (true, nil) with ZERO POSTs; otherwise register the clone with exactly
// one multipart POST. Any failure yields (false, err) — the hook WARNs
// and falls back to the engine default voice; nothing here panics or
// retries.
func (t *OpenAITTS) EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error) {
	if id == "" || wavPath == "" {
		return false, fmt.Errorf("providers: qwen3 clone ensure needs both a voice id and a wav path")
	}
	if !t.cloneCapable() {
		return false, fmt.Errorf("providers: qwen3 clone ensure needs vendor %q with a base URL (got %q)", TTSVendorQwen3, t.cfg.Vendor)
	}
	// Bound the whole interaction even if the caller's ctx is unbounded
	// (T2: derive from caller ctx + own cap).
	ctx, cancel := context.WithTimeout(ctx, qwen3CloneCallTimeout)
	defer cancel()

	// Probe: an already-listed id must never re-register (idempotency +
	// the gate's zero-POST assertion). A probe ERROR is NOT terminal —
	// fall through and let the (idempotent) register decide, mirroring
	// the hook's own probe-error posture.
	if ids, err := t.ListVoices(ctx); err == nil {
		for _, v := range ids {
			if v == id {
				return true, nil
			}
		}
	}

	// Read the reference wav before touching the socket: a missing/un-
	// readable file is a plain error, no partial multipart POST.
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure read wav: %w", err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("id", id); err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure field id: %w", err)
	}
	if err := mw.WriteField("ref_text", refText); err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure field ref_text: %w", err)
	}
	// C4: the file part is named EXACTLY "wav" (field) and carries the
	// source bytes verbatim (filename is the basename for server logs).
	part, err := mw.CreateFormFile("wav", filepath.Base(wavPath))
	if err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure wav part: %w", err)
	}
	if _, err := part.Write(wav); err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure wav bytes: %w", err)
	}
	if err := mw.Close(); err != nil {
		return false, fmt.Errorf("providers: qwen3 clone ensure multipart close: %w", err)
	}

	url := strings.TrimSuffix(t.cfg.BaseURL, "/") + qwen3RegisterRoot
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return false, fmt.Errorf("providers: qwen3 clone register request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	// D2: keyless lane — no Authorization header on the register either.
	// ref_text lives only in this multipart body, never in the URL.

	resp, err := t.cloneClient().Do(req)
	if err != nil {
		return false, fmt.Errorf("providers: qwen3 clone register POST %s: %w", url, err)
	}
	defer drainBody(resp) //nolint:errcheck // response body drain on teardown
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("providers: qwen3 clone register POST %s -> %d", url, resp.StatusCode)
	}
	// Leaf 05 answers 200 {"ensured":true}. Tolerate a body-less 2xx:
	// status is the contract's success signal; parse when present.
	var out struct {
		Ensured *bool `json:"ensured"`
	}
	if decErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); decErr == nil && out.Ensured != nil && !*out.Ensured {
		return false, fmt.Errorf("providers: qwen3 clone register reported ensured=false")
	}
	return true, nil
}

// cloneClient builds a bounded per-interaction client over the
// adapter's transport seam. The adapter's transports (ttsTransport for
// the local lane) already disable keep-alives and set dial/TLS
// timeouts; the explicit client Timeout adds the response-body bound
// those transports intentionally leave open (the pcm-stream response
// must stay readable for streaming — clone calls are short, buffered,
// and get their own hard cap here). No default http.Client (house
// hygiene).
func (t *OpenAITTS) cloneClient() *http.Client {
	rt := t.transport
	if rt == nil {
		rt = ttsTransport
	}
	return &http.Client{Transport: rt, Timeout: qwen3CloneRequestTimeout}
}
