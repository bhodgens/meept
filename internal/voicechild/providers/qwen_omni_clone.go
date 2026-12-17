package providers

// qwen_omni_clone.go — voice-clone-ensure leaf 04 (master.md C4, hosted
// omni lane): the qwen-voice-enrollment client + the enrolled-id reuse
// cache for the DashScope qwen-omni realtime vendor.
//
// ENROLLMENT WIRE (FROZEN by Q-O1, docs/research/qwen-omni-realtime-wire.md
// §10/§11 — quoted, not paraphrased):
//
//	POST https://{WorkspaceId}.<region>.maas.aliyuncs.com
//	     /api/v1/services/audio/tts/customization
//	body: model="qwen-voice-enrollment", input.action="create",
//	      target_model=<the realtime model>, preferred_name (<=16 chars,
//	      digits/letters/underscore only), plus the audio payload
//	  (§11 pin row: "Clone enrollment | POST .../api/v1/services/audio/
//	   tts/customization, model: qwen-voice-enrollment, input.action:
//	   create, target_model: qwen3.8-omni-flash-realtime,
//	   parameters.voice_clone_mode: normal|dialect|crosslingual,
//	   preferred_name (<=16 chars); response output.voice (shape
//	   qwen-omni-vc-<name>-voice-...) usable as realtime voice")
//	auth: exactly one "Authorization: Bearer <DashScope key>" header (§1
//	      frozen form); the key NEVER rides the body.
//
// The realtime hookup: response output.voice is "which can be used as the
// `voice` parameter in subsequent Omni API calls" (§10 [clone-api]
// response quote) — the leg sends it verbatim as session.update
// audio.output.voice (qwen.go sessionUpdatePayload; the A9 passthrough
// landed with voice-omni-leg leaf 05/03).
//
// PROBE + CACHE (why enrolled.json is MANDATORY, leaf 04 Notes): the
// hosted API exposes no voice-list probe in the Q-O1 evidence, so the
// lane "cannot cheaply probe" (C4) and the hook's voiceLister is absent.
// Idempotency is therefore lane-owned (voicechild/clone.go:41-43): the
// enrolled-id cache at <MEEPT_HOME>/voice/enrolled.json (config.MeeptPath,
// so MEEPT_HOME isolates rigs) maps (host|target_model|config id) ->
// vendor id. A cache HIT enrolls nothing (zero POST); a SUCCESS enrolls
// exactly once and records the id "created only on success" (leaf 04
// context). A configured id already carrying the vendor naming shape
// ("qwen-omni-vc-...") is an operator-provisioned enrollment (the live
// config's manual `qwen-omni-vc-caimlas-voice-20261211135444588-0f46`):
// it is trusted and recorded WITHOUT a POST — re-enrolling it on every
// launch would burn the 1000-voice/account quota (§10 Quota) for an id
// that already works; a stale/deleted id is the vendor's loud degrade
// (EventError per A9), never a silent rewrite.
//
// FAILURE POSTURE (C2, FROZEN): every failure path returns (false, err)
// after a SINGLE bounded attempt — no retry loop (the hook WARNs and the
// leg keeps the configured omni voice; a call never dies here). The
// cache is best-effort: a corrupt/absent file WARNs and rebuilds (never
// a hardline — TestNoKeyLogs discipline; this file logs ids, hosts, and
// paths only, NEVER key material and never wav bytes).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice/omni"
	"github.com/bhodgens/meept/internal/voicechild"
)

const (
	// qwenOmniEnrollRoute is the §10/§11 frozen customization path.
	qwenOmniEnrollRoute = "/api/v1/services/audio/tts/customization"
	// qwenOmniEnrollModel: "Set to `qwen-voice-enrollment`." (§10)
	qwenOmniEnrollModel = "qwen-voice-enrollment"
	// qwenOmniClonePrefix: the frozen response naming shape
	// "qwen-omni-vc-<name>-voice-..." (§10 preferred_name example).
	qwenOmniClonePrefix = "qwen-omni-vc-"
	// qwenOmniPreferredNameMax: "maximum 16 characters" (§10).
	qwenOmniPreferredNameMax = 16
	// qwenOmniEnrollTimeout caps ONE enrollment interaction (no retry:
	// a single POST under this budget). Enrollment uploads the full
	// reference clip (<10 MB per §10 audio requirements), so the cap is
	// looser than the local-lane probe budget — but it still bounds the
	// hosted ensure so a wedged vendor can never stall a leg open
	// beyond this window.
	qwenOmniEnrollTimeout = 30 * time.Second
	// qwenOmniCloneMaxBytes is the §10 audio requirement cap
	// ("File size | < 10 MB").
	qwenOmniCloneMaxBytes = 10 << 20
)

// Compile-time proof the hosted lane carries the optional capability
// (C2: adapters opt in; the hook type-asserts).
var _ voicechild.VoiceEnsurer = (*qwenOmniEnsurer)(nil)

// newQwenOmniEnsurer is the gate-pinned seam (qwen_omni_clone_test.go):
// the hosted enrollment client over cfg — cfg.BaseURL supplies the
// workspace host for the enrollment POST, cfg.Model is the target_model,
// cfg.APIKey is the Bearer. In production the omni leg builds it from the
// SAME SessionConfig it hands the session (omni_leg.go, narrow-interface
// NewCloneEnsurer), so the clone is ensured BEFORE the first Connect.
func newQwenOmniEnsurer(cfg omni.SessionConfig) voicechild.VoiceEnsurer {
	return &qwenOmniEnsurer{cfg: cfg}
}

// NewCloneEnsurer is the qwenAdapter's hosted-lane capability, reached
// by the child omni leg through a NARROW INTERFACE assertion (the repo
// idiom — rumbleFlusher/EventSource: a type assert, never a compile
// dependency; voicechild cannot import providers, providers imports
// voicechild one-way, so the returned interface is exactly
// voicechild.VoiceEnsurer and the leg re-asserts it for the optional
// EnrolledVoiceID rebind reader). Adapters without hosted enrollment
// (gemini presets) simply do not implement it: the leg skips and the
// session config stays byte-identical to legacy.
func (qwenAdapter) NewCloneEnsurer(cfg omni.SessionConfig) voicechild.VoiceEnsurer {
	return newQwenOmniEnsurer(cfg)
}

// qwenOmniEnsurer is the hosted-lane VoiceEnsurer. The cache is loaded
// lazily on first EnsureVoice and guarded by mu so concurrent legs in
// one child process share one enrolled.json view.
type qwenOmniEnsurer struct {
	cfg omni.SessionConfig

	mu       sync.Mutex
	cache    map[string]string // loaded enrolled.json entries (nil = not yet read)
	cacheDir string            // test seam; "" = config.MeeptPath("voice")
}

// EnsureVoice implements voicechild.VoiceEnsurer for the hosted omni
// lane (C2): cache-first reuse, else exactly ONE enrollment POST.
// refText is accepted for the C2 signature but is NOT part of the
// frozen create body — §10 quotes no text field (the enrollment derives
// the sample server-side), and inventing wire keys is out of scope.
func (e *qwenOmniEnsurer) EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error) {
	if e.cfg.BaseURL == "" || e.cfg.Model == "" {
		return false, fmt.Errorf("providers: qwen omni enrollment needs base URL + model, got %q/%q", e.cfg.BaseURL, e.cfg.Model)
	}
	if id == "" {
		return false, fmt.Errorf("providers: qwen omni enrollment needs a voice id")
	}
	enrollURL, err := qwenOmniEnrollURL(e.cfg.BaseURL)
	if err != nil {
		return false, err
	}
	key := qwenOmniCacheKey(enrollURL, e.cfg.Model, id)

	e.mu.Lock()
	if e.cache == nil {
		e.cache = loadEnrolledCache(e.cacheDir)
	}
	cached, hit := e.cache[key]
	e.mu.Unlock()
	// Cache-first (C4: the lane cannot probe the hosted registry):
	// a recorded non-empty enrollment means zero re-enroll POSTs on
	// relaunch. (An empty recorded value is treated as a miss, never a
	// hit — corrupt entries self-heal via re-enrollment.)
	if hit && cached != "" {
		return true, nil
	}

	// Operator-provisioned vendor-shaped id (live config case): trusted,
	// recorded, ZERO POSTs — see the PROBE + CACHE header.
	if strings.HasPrefix(id, qwenOmniClonePrefix) {
		e.record(key, id)
		return true, nil
	}

	vendorID, err := e.enroll(ctx, enrollURL, id, wavPath)
	if err != nil {
		// Single bounded attempt (gate pin): the hook WARNs and the leg
		// keeps the configured omni voice; never retried here.
		return false, err
	}
	e.record(key, vendorID)
	return true, nil
}

// EnrolledVoiceID is the leg's re-bind read (omni_leg.go): the cached
// vendor id for a config id once an ensure succeeded. A config id that
// IS a vendor id (operator-provisioned/trusted path) maps to itself.
func (e *qwenOmniEnsurer) EnrolledVoiceID(id string) (string, bool) {
	enrollURL, err := qwenOmniEnrollURL(e.cfg.BaseURL)
	if err != nil {
		return "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cache == nil {
		e.cache = loadEnrolledCache(e.cacheDir)
	}
	v, ok := e.cache[qwenOmniCacheKey(enrollURL, e.cfg.Model, id)]
	return v, ok
}

// enroll performs the ONE frozen create request and returns the
// response's output.voice. Non-200 or a malformed success body is an
// error (false, err) for the hook's WARN-not-fail posture.
func (e *qwenOmniEnsurer) enroll(ctx context.Context, enrollURL, id, wavPath string) (string, error) {
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		return "", fmt.Errorf("providers: qwen omni enrollment read clone wav: %w", err)
	}
	if len(wav) == 0 {
		return "", fmt.Errorf("providers: qwen omni enrollment: empty clone wav")
	}
	if len(wav) > qwenOmniCloneMaxBytes {
		return "", fmt.Errorf("providers: qwen omni enrollment: clone wav %d bytes exceeds the 10MB cap (§10 audio requirements)", len(wav))
	}
	body := map[string]any{
		"model":        qwenOmniEnrollModel, // §10: "Set to `qwen-voice-enrollment`."
		"target_model": e.cfg.Model,         // §10: must equal the realtime model
		"input": map[string]any{
			"action":         "create", // §11 pin row: input.action="create"
			"preferred_name": qwenOmniPreferredName(id),
			// The reference clip rides base64 (the same audio-carriage
			// posture qwen.go uses on the realtime WS: input_audio_buffer
			// .append Base64, §12 Input audio row; the gate accepts
			// input.audio OR input.url — the repo carries audio, not a
			// hosted URL, so audio it is). The exact value envelope
			// (data-URI prefix) is NOT frozen by §10; flagged in the
			// leaf report as the one non-quoted field.
			"audio": "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav),
		},
	}
	// §10 voice_clone_mode is "Conditionally required... Required when
	// using the qwen3.8-omni series models"; the §11 pin row places it
	// under parameters. Omitted for anything else (3.5-series stays on
	// the doc's legacy-default backward-compatible mode).
	if strings.Contains(e.cfg.Model, "3.8-omni") {
		body["parameters"] = map[string]any{"voice_clone_mode": "normal"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("providers: qwen omni enrollment encode body: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, qwenOmniEnrollTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("providers: qwen omni enrollment request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// §1 frozen auth form: the key rides ONLY this header, never the
	// body (SEC posture pinned by the gate).
	req.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)

	client := &http.Client{Transport: ttsTransport, Timeout: qwenOmniEnrollTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("providers: qwen omni enrollment POST: %w", err)
	}
	defer drainBody(resp) //nolint:errcheck // response body drain on teardown (helper in tts_qwen3_clone.go)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("providers: qwen omni enrollment: POST %s -> %d", enrollURL, resp.StatusCode)
	}
	var out struct {
		Output struct {
			Voice string `json:"voice"`
		} `json:"output"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("providers: qwen omni enrollment decode response: %w", err)
	}
	if out.Output.Voice == "" {
		return "", fmt.Errorf("providers: qwen omni enrollment: response carries no output.voice")
	}
	return out.Output.Voice, nil
}

// record persists one (key -> vendor id) mapping through the shared
// cache file. Best-effort: a save failure only WARNs (the enrollment
// exists vendor-side regardless; the next launch re-enrolls once).
func (e *qwenOmniEnsurer) record(key, vendorID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cache == nil {
		e.cache = loadEnrolledCache(e.cacheDir)
	}
	e.cache[key] = vendorID
	saveEnrolledCache(e.cacheDir, e.cache)
}

// qwenOmniEnrollURL derives the enrollment endpoint from the session
// base URL (gate pin: "cfg.BaseURL supplies the workspace host for the
// enrollment POST"): same scheme/host as the realtime dial, with wss/ws
// mapped to https/http, the frozen customization path substituted, and
// any ?model= query dropped. An http host stays http (fake endpoints);
// nothing else is rewritten.
func qwenOmniEnrollURL(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("providers: qwen omni enrollment: unparseable base URL %q", base)
	}
	switch u.Scheme {
	case "wss":
		u.Scheme = "https"
	case "ws":
		u.Scheme = "http"
	case "https", "http":
		// verbatim (httptest fakes + direct-https configs)
	default:
		return "", fmt.Errorf("providers: qwen omni enrollment: unsupported base URL scheme %q", u.Scheme)
	}
	u.Path = qwenOmniEnrollRoute
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// qwenOmniCacheKey namespaces enrolled ids by (endpoint, target_model,
// config id): the §10 caveat makes a clone non-transferable across
// target models ("must match the model used in subsequent ... calls;
// otherwise, the call fails"), and region/base isolation keeps test
// fakes (random httptest ports) from ever shadowing real enrollments.
func qwenOmniCacheKey(enrollURL, model, id string) string {
	return enrollURL + "|" + model + "|" + id
}

// qwenOmniPreferredName sanitizes id into the §10 frozen form: "only
// digits, uppercase and lowercase letters, and underscores are allowed;
// maximum 16 characters". '-'/'.'/' ' (house voice ids) map to '_';
// everything else is dropped; the result is truncated to 16. An id with
// no usable characters falls back to "meept" (a name is required).
func qwenOmniPreferredName(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '.' || r == ' ':
			b.WriteByte('_')
		}
		if b.Len() >= qwenOmniPreferredNameMax {
			break
		}
	}
	if b.Len() == 0 {
		return "meept"
	}
	return b.String()
}

// enrolledCacheVersion tags the file shape for forward migrations.
const enrolledCacheVersion = 1

// enrolledCacheFile is the on-disk JSON (vendor ids + cache keys only —
// NO key material, NO wav paths content; SEC posture, leaf 04 checklist).
type enrolledCacheFile struct {
	Version     int               `json:"version"`
	Enrollments map[string]string `json:"enrollments"`
}

// enrolledCachePath resolves <MEEPT_HOME>/voice/enrolled.json lazily at
// call time (so MEEPT_HOME isolation and t.Setenv in tests apply).
func enrolledCachePath(dir string) string {
	if dir == "" {
		dir = config.MeeptPath("voice")
	}
	return filepath.Join(dir, "enrolled.json")
}

// loadEnrolledCache reads the reuse map. Absent/unreadable/corrupt =>
// an empty map with a WARN (rebuild behavior: "corrupt file => rebuild,
// WARN not fail" — a broken cache can never brick a launch).
func loadEnrolledCache(dir string) map[string]string {
	path := enrolledCachePath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("providers: qwen omni enrolled cache unreadable; rebuilding", "path", path, "err", err)
		}
		return map[string]string{}
	}
	var f enrolledCacheFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != enrolledCacheVersion || f.Enrollments == nil {
		slog.Warn("providers: qwen omni enrolled cache corrupt; rebuilding", "path", path)
		return map[string]string{}
	}
	return f.Enrollments
}

// saveEnrolledCache writes the whole map ATOMICALLY (temp file in the
// same dir + rename, per leaf 04: "atomic temp+rename write, created
// only on success"). Failures are WARN-only.
func saveEnrolledCache(dir string, entries map[string]string) {
	path := enrolledCachePath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		slog.Warn("providers: qwen omni enrolled cache mkdir failed", "path", path, "err", err)
		return
	}
	raw, err := json.Marshal(&enrolledCacheFile{Version: enrolledCacheVersion, Enrollments: entries})
	if err != nil {
		slog.Warn("providers: qwen omni enrolled cache encode failed", "err", err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "enrolled-*.json.tmp")
	if err != nil {
		slog.Warn("providers: qwen omni enrolled cache temp failed", "path", path, "err", err)
		return
	}
	tmpName := tmp.Name()
	if _, wErr := tmp.Write(raw); wErr != nil {
		closeErr := tmp.Close()
		removeErr := os.Remove(tmpName)
		slog.Debug("providers: qwen omni enrolled cache temp teardown", "close", closeErr, "remove", removeErr)
		slog.Warn("providers: qwen omni enrolled cache write failed", "path", path, "err", wErr)
		return
	}
	if cErr := tmp.Close(); cErr != nil {
		removeErr := os.Remove(tmpName)
		slog.Debug("providers: qwen omni enrolled cache temp teardown", "remove", removeErr)
		slog.Warn("providers: qwen omni enrolled cache close failed", "path", path, "err", cErr)
		return
	}
	if rErr := os.Rename(tmpName, path); rErr != nil {
		removeErr := os.Remove(tmpName)
		slog.Debug("providers: qwen omni enrolled cache temp teardown", "remove", removeErr)
		slog.Warn("providers: qwen omni enrolled cache rename failed", "path", path, "err", rErr)
	}
}
