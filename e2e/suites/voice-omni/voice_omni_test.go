//go:build e2e

// Suite voice-omni (plan docs/plans/20261128-voice-omni-leg, branch 06,
// gate leaf 00T): the whole HOSTED omni leg, hermetic end to end - a real
// daemon + the REAL meept-voice child binary (not the fake child: the
// omni leg strategy switch lives in the real pipeline) driving the C-O2
// keys line's omni selectors against an in-suite FAKE Gemini Live
// (BidiGenerateContent) WS server double, scripted per branch 02's frozen
// scenario tables.
//
// GATE SKELETON (00T): this file pins the scenario SHAPE + the assertions
// the implementing leaves (06/01, 06/02) must make pass. Tests fail RED
// on MISSING SCENARIO BEHAVIOR (the assertion messages name the leg
// surface that did not appear), never on setup errors. Bodies are
// deliberately left at skeleton depth where the brief says so (S6-S9 per
// amendment A7); do not weaken or delete assertions when filling them.
//
// PROVENANCE + PARITY (orchestrator addendum 2026-11-29, binding): the
// fake Live server below is COPIED from internal/voicechild/providers/
// fakelive_test.go + internal/voicechild/fakelive_child_test.go (the
// scenario-table pattern). Copying is allowed; DIVERGENCE IS NOT: the
// frozen line builders (setup / serverContent / goAway / toolCall
// shapes) are byte-identical to branch 02's. e2e tests NEVER import
// internal packages except through the built binaries + public seams the
// harness uses (repo tier rule) - hence the copy, not an import.
//
// Hermetic: no real vendor, temp MEEPT_HOME per harness.Start, the fake
// bound to a 127.0.0.1 ephemeral port handed to the daemon through the
// user models.json5 overlay (the google provider baseURL override), and
// cascade-fallback shims (whisper/piper) on PATH exactly like the
// voice-local suite. No sleeps-as-sync: every wait is a deadline-bounded
// poll (the voice-local precedent).

package voiceomni

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon): calls.db reads

	"github.com/bhodgens/meept/e2e/harness"
)

// ---------------------------------------------------------------------------
// Frozen wire constants - values verbatim from
// docs/research/gemini-live-wire.md (copied from providers/fakelive_test.go).
// ---------------------------------------------------------------------------

const (
	// omniFakeLiveBidiPath is the frozen WS path the real gemini adapter
	// composes onto omni_base_url (C-O2 full-URL semantics); the fake
	// accepts every path but records it so scenarios can pin the shape.
	// (06/01+06/02 scenario bodies assert it via the fake's recorded path.)
	//
	//lint:ignore U1000 consumed by 06/01+06/02 scenario bodies
	omniFakeLiveBidiPath = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	// omniFakeLiveAssistantText is the scripted assistant transcript the
	// audio_out scenario emits (S1's assistant-row source).
	omniFakeLiveAssistantText = "hello from the assistant"
	// omniFakeLiveGoAwayLeft per §Pins (~60 s notice; frozen builder value).
	omniFakeLiveGoAwayLeft = "60s"
	// omniEventWait bounds ONE wire/frame event on loopback: microseconds
	// when the wiring exists, so it bounds FAILURE, never load.
	omniEventWait = 15 * time.Second
)

// ---------------------------------------------------------------------------
// Fake whisper/piper subprocess shims + piper model (copied from the
// voice-local suite conventions; S5 cascade fallback needs a working
// local TTS on PATH).
// ---------------------------------------------------------------------------

func omniWriteFakeWhisper(t *testing.T, binDir string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"cat \"$4\" > /dev/null 2>&1 || true\n" +
		"echo \"local utterance one\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "whisper-cli"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake whisper-cli: %v", err)
	}
}

func omniWriteFakePiper(t *testing.T, binDir string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"cat > /dev/null\n" +
		"awk 'BEGIN{for(i=0;i<1280;i++){printf \"%c%c\", i%251, (i*7)%251}}' | head -c 2560\n"
	if err := os.WriteFile(filepath.Join(binDir, "piper"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake piper: %v", err)
	}
}

func omniWritePiperModel(t *testing.T, dir string) string {
	t.Helper()
	onnx := filepath.Join(dir, "model.onnx")
	if err := os.WriteFile(onnx, []byte("fake-onnx"), 0o600); err != nil {
		t.Fatalf("write model: %v", err)
	}
	conf := `{"audio": {"sample_rate": 16000}}`
	if err := os.WriteFile(filepath.Join(dir, "model.json"), []byte(conf), 0o600); err != nil {
		t.Fatalf("write model config: %v", err)
	}
	return onnx
}

// omniShimPath prepends a shim dir to the TEST process PATH (inherited by
// the daemon -> child chain).
func omniShimPath(t *testing.T) (binDir, modelDir string) {
	t.Helper()
	binDir = t.TempDir()
	modelDir = t.TempDir()
	omniWriteFakeWhisper(t, binDir)
	omniWriteFakePiper(t, binDir)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	return binDir, modelDir
}

// buildRealVoiceChild compiles the REAL cmd/meept-voice (the production
// child): its pipeline carries the omni leg-strategy switch + the
// registered gemini/qwen adapters (providers' init), so a keys line with
// omni selectors dials the fake Live server for real. The cascade
// fallback (posture-denied calls, S5) still needs the subprocess shims -
// kept on PATH by omniShimPath.
func buildRealVoiceChild(t *testing.T, dir string) string {
	t.Helper()
	out := filepath.Join(dir, "meept-voice-e2e")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/meept-voice")
	cmd.Dir = repoRootFromSuite()
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go build cmd/meept-voice (real child): %v", err)
	}
	return out
}

// buildFakeAudioChild compiles the voice-lifecycle fakechild in
// REAL-AUDIO mode (the voice-local precedent) for the scenarios that
// drive the CASCADE leg by control socket (S5 posture fallback).
//
//lint:ignore U1000 consumed by 06/01 S5 posture-fallback driver
func buildFakeAudioChild(t *testing.T, dir string) string {
	t.Helper()
	src := filepath.Join(repoRootFromSuite(), "e2e", "suites", "voice-lifecycle", "testdata", "fakechild", "main.go")
	out := filepath.Join(dir, "fakechild-real-audio")
	cmd := exec.Command("go", "build",
		"-ldflags", "-X main.realAudio=true -X main.realProviders=true",
		"-o", out, src)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go build fakechild (real audio): %v", err)
	}
	return out
}

// repoRootFromSuite resolves the module root from this suite's directory.
func repoRootFromSuite() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

// ---------------------------------------------------------------------------
// fakeTelnyx: the signed call-control double (copied per-suite from the
// voice-local tier convention). The omni suite needs it for the same
// reasons voice-local does: the arming gate's telnyx_api_key env secret
// and the throwaway warm call that spawns the child before the local
// open's frames flow.
// ---------------------------------------------------------------------------

//lint:ignore U1000 consumed by 06/02 control-lane driver
type omniC1Frame struct {
	CallID string `json:"call_id"`
	Event  string `json:"event"`
	Text   string `json:"text,omitempty"`
	Last   *bool  `json:"last,omitempty"`
	Reason string `json:"reason,omitempty"`
}

//lint:ignore U1000 consumed by 06/02 control-lane driver
type omniCtrlMsg struct {
	Ctrl   string       `json:"ctrl"`
	CallID string       `json:"call_id,omitempty"`
	Text   string       `json:"text,omitempty"`
	Note   string       `json:"note,omitempty"` // speak-mic: base64 PCM payload
	Last   *bool        `json:"last,omitempty"`
	Frame  *omniC1Frame `json:"frame,omitempty"`
}

type omniFakeTelnyx struct {
	t *testing.T

	pub  ed25519.PublicKey
	priv ed25519.PrivateKey

	srv *httptest.Server

	mu sync.Mutex
	//lint:ignore U1000 consumed by 06/02 control-lane driver
	logs    []omniC1Frame // mirrored control frames (log + prompt + say + ...)
	actions []string
	//lint:ignore U1000 consumed by 06/02 control-lane driver
	childMu sync.Mutex
	//lint:ignore U1000 consumed by 06/02 control-lane driver
	ctrlConn net.Conn
}

func newOmniFakeTelnyx(t *testing.T) *omniFakeTelnyx {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("fakeTelnyx: generate keypair: %v", err)
	}
	f := &omniFakeTelnyx{t: t, pub: pub, priv: priv}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20)) //nolint:errcheck // test sink drain
		f.mu.Lock()
		f.actions = append(f.actions, r.URL.Path)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"call_control_id":"cc-fake-out"}}`)) //nolint:errcheck // test sink
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *omniFakeTelnyx) publicKeyB64() string {
	return base64.StdEncoding.EncodeToString(f.pub)
}

func (f *omniFakeTelnyx) signHeaders(msg []byte) http.Header {
	ts := fmt.Sprintf("%d", time.Now().Unix())
	signed := append(append([]byte(ts), '|'), msg...)
	sig := ed25519.Sign(f.priv, signed)
	h := http.Header{}
	h.Set("Telnyx-Signature-Ed25519", base64.StdEncoding.EncodeToString(sig))
	h.Set("Telnyx-Timestamp", ts)
	return h
}

func (f *omniFakeTelnyx) baseURL() string { return f.srv.URL }

func (f *omniFakeTelnyx) extraEnv() map[string]string {
	return map[string]string{
		"MEEPT_TELNYX_TEST_BASE_URL": f.baseURL(),
		"MEEPT_E2E_TELNYX_API_KEY":   "fake-telnyx-key",
	}
}

// overlayOptions merges extra into the [voice] block (nested object, the
// dotted-overlay caveat from the lifecycle suite).
func (f *omniFakeTelnyx) overlayOptions(extra map[string]any) harness.StartOption {
	return harness.WithConfigHook(func(cfg map[string]any) {
		voice := map[string]any{}
		if v, ok := cfg["voice"].(map[string]any); ok {
			voice = v
		} else {
			cfg["voice"] = voice
		}
		voice["enabled"] = true
		voice["telnyx_public_key"] = f.publicKeyB64()
		voice["connection_id"] = "conn-e2e"
		voice["from_number"] = "+155****0001"
		voice["filler"] = []string{"One moment."}
		voice["idle_stop_seconds"] = 3
		voice["supervisor_timeout_ms"] = 400
		voice["onnx_runtime_lib"] = ""
		voice["supervisor_enabled"] = false
		addr := ""
		if tr, ok := cfg["transport"].(map[string]any); ok {
			if h, ok := tr["http"].(map[string]any); ok {
				if a, ok := h["addr"].(string); ok {
					addr = a
				}
			}
		}
		if addr == "" {
			f.t.Fatal("fakeTelnyx: overlay could not resolve the daemon http addr from the harness config")
		}
		voice["public_stream_url"] = "wss://" + addr + "/api/v1/voice/media"
		for k, v := range extra {
			voice[k] = v
		}
	})
}

//lint:ignore U1000 consumed by 06/02 control-lane driver
func (f *omniFakeTelnyx) connectChild(socketPath string, within time.Duration) {
	f.t.Helper()
	var conn net.Conn
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		c, err := net.Dial("unix", socketPath)
		if err == nil {
			conn = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		f.t.Fatalf("control socket %s never appeared within %s", socketPath, within)
	}
	f.childMu.Lock()
	f.ctrlConn = conn
	f.childMu.Unlock()
	go f.readChildFrames(conn)
}

//lint:ignore U1000 consumed by 06/02 control-lane driver
func (f *omniFakeTelnyx) readChildFrames(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for sc.Scan() {
		var m omniCtrlMsg
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil || m.Frame == nil {
			continue
		}
		f.mu.Lock()
		f.logs = append(f.logs, *m.Frame)
		f.mu.Unlock()
	}
}

// awaitLog polls the mirrored control logs until one contains substr.
//
//lint:ignore U1000 consumed by 06/02 control-lane driver
func (f *omniFakeTelnyx) awaitLog(ccid, substr string, within time.Duration) string {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		for _, fr := range f.controlLogs(ccid) {
			if strings.Contains(fr.Text, substr) {
				return fr.Text
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("child control logs for %s never showed %q within %s; logs: %v",
		ccid, substr, within, f.controlLogs(ccid))
	return ""
}

func (f *omniFakeTelnyx) controlLogs(ccid string) []omniC1Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []omniC1Frame
	for _, fr := range f.logs {
		if fr.CallID == ccid && fr.Event == "log" && fr.Text != "" {
			out = append(out, fr)
		}
	}
	return out
}

//lint:ignore U1000 consumed by 06/02 control-lane driver
func (f *omniFakeTelnyx) childCommand(m omniCtrlMsg) {
	f.t.Helper()
	f.childMu.Lock()
	conn := f.ctrlConn
	f.childMu.Unlock()
	if conn == nil {
		f.t.Fatalf("child control connection not established")
	}
	b, err := json.Marshal(m)
	if err != nil {
		f.t.Fatalf("encode ctrl: %v", err)
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		f.t.Fatalf("child ctrl write: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Suite boot plumbing (the voice-local shapes).
// ---------------------------------------------------------------------------

// omniAwaitLogLine polls the daemon log for a substring, bounded.
func omniAwaitLogLine(t *testing.T, s *harness.Stack, substr string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(s.Daemon.LogPath())
		if err == nil && strings.Contains(string(data), substr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("daemon log never showed %q within %s; tail:\n%s", substr, within, s.Daemon.LogTail())
}

func shortenTmpdirForSockets() {
	if runtime.GOOS != "darwin" {
		return
	}
	dir := os.TempDir()
	probe := filepath.Join(dir, "meept-e2e-1234567890", "home", ".meept", "voice", "sock", "text.sock")
	if len(probe) < 100 {
		return
	}
	short := "/tmp/mv"
	if err := os.MkdirAll(short, 0o755); err != nil {
		return
	}
	_ = os.Setenv("TMPDIR", short+string(os.PathSeparator)) //nolint:errcheck // best-effort test-env shaping
}

func init() {
	shortenTmpdirForSockets()
}

// omniApplyModelsOverlay rewrites the sandbox user models.json5 with a
// google/qwen provider row whose baseURL points at the FAKE
// server(s). Applied AFTER harness.Start (the harness's own write pins
// the fake LLM URL, which only exists once Start built it) and BEFORE
// the scenario's call opens: the daemon's omni keys resolution loads the
// user overlay PER CALL (providersConfig -> llm.LoadProvidersConfigDefault,
// "per-call I/O is acceptable" per voice_keys.go), so the omni rows are
// live for every keys emit without touching config/models.json5.
//
//	geminiBase: ws:// host for the fake Live ("" = omit the google row).
//	qwenBase:   ws:// host for the fake DashScope ("" = omit qwen).
//
// NAMING (06/02 fix): the overlay's provider row is named "qwen" — the
// adapter registry key the child resolves omni_vendor against — NOT the
// vendor name "dashscope". resolveOmniLeg stamps ProviderID straight
// onto the keys line, so a "dashscope" row would select a vendor no
// adapter registers and the leg would WARN-fallback to cascade. The
// omni_provider SELECTOR in the [voice] block stays "qwen" too, so the
// model ref qwen/qwen3.8-omni-flash-realtime resolves against this row.
func omniApplyModelsOverlay(t *testing.T, s *harness.Stack, geminiBase, qwenBase string) {
	t.Helper()
	var rows []string
	if geminiBase != "" {
		rows = append(rows, fmt.Sprintf(`
    "gemini": {
      "api": "openai",
      "options": { "baseURL": %q, "apiKey": "fake-omni-key", "noAuth": true },
      "models": {
        "gemini-3.8-live": {
          "name": "gemini-3.8-live",
          "capabilities": ["realtime", "audio"]
        }
      }
    },`, geminiBase))
	}
	if qwenBase != "" {
		rows = append(rows, fmt.Sprintf(`
    "qwen": {
      "api": "openai",
      "options": { "baseURL": %q, "apiKey": "fake-omni-key", "noAuth": true },
      "models": {
        "qwen3.8-omni-flash-realtime": {
          "name": "qwen3.8-omni-flash-realtime",
          "capabilities": ["realtime", "audio"]
        }
      }
    },`, qwenBase))
	}
	// The harness template's providers block is REPLACED whole: the fake
	// provider row stays (the FakeLLM serves classifier / executor
	// turns), the omni vendor rows ride beside it.
	models := `{
  "default_timeout": 300,
  "disabled_providers": [],
  "model_aliases": {
    "classifier":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "summarizer":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "small":       { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "coder":       { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "planner":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "analyst":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 }
  },
  "providers": {
    "fake": {
      "api": "openai",
      "options": { "baseURL": "PLACEHOLDER-FAKE-V1", "noAuth": true },
      "models": {
        "fake-model": {
          "name": "fake-model",
          "capabilities": ["completion", "code", "reasoning", "tool_use"],
          "input_cost": 0.0,
          "output_cost": 0.0,
          "context_limit": 65536,
          "max_output": 4096
        }
      }
    },` + strings.Join(rows, "") + `
  }
}`
	models = strings.Replace(models, "PLACEHOLDER-FAKE-V1", s.Fake.URL()+"/v1", 1)
	if err := os.WriteFile(filepath.Join(s.MeeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write omni models overlay: %v", err)
	}
}

// omniVoiceExtras is the [voice] overlay fragment every hosted-leg boot
// shares: the REAL child binary (omni strategy switch lives there), the
// cascade provider profile for fallback scenarios, and the omni selectors
// from the [voice] block. extra rides on top (per-scenario knobs:
// omni_provider/omni_model/omni_inject_mode/omni_router/hosted block).
func omniVoiceExtras(childBin, modelPath string, extra map[string]any) map[string]any {
	m := map[string]any{
		"child_binary_path": childBin,
		"default_employee":  "voice-fixture-employee",
		"stt_provider":      "whisper",
		"stt_model":         "/tmp/fake-whisper-model.bin",
		"tts_provider":      "piper",
		"tts_model":         modelPath,
		"local": map[string]any{
			"enabled":      true,
			"barge_in_rms": 3000,
		},
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// omniSecretsOverlay declares the telnyx_api_key env secret source (the
// arming gate refuses without a broker-resolvable key; the voice-local
// precedent).
func omniSecretsOverlay() map[string]any {
	return map[string]any{
		"secrets.sources.telnyx_api_key": map[string]any{
			"kind": "env",
			"name": "MEEPT_E2E_TELNYX_API_KEY",
		},
	}
}

// omniBootStack starts a scratch daemon with the hosted omni leg selected
// for the fixture employee. The optional vendor config picks the omni
// provider/model the [voice] block carries ("" = the scenario's extra
// already set them). Returns the stack + the ctrl socket path (used only
// by fake-child scenarios). The omni models.json5 overlay is applied by
// the CALLER after Start (omniApplyModelsOverlay) and before the call
// opens - the keys resolution reads the user overlay per call.
func omniBootStack(t *testing.T, fake *omniFakeTelnyx, realChild string, modelPath string, extra map[string]any) (*harness.Stack, string) {
	t.Helper()
	opts := []harness.StartOption{
		fake.overlayOptions(omniVoiceExtras(realChild, modelPath, extra)),
		harness.WithExtraEnv(fake.extraEnv()),
	}
	for k, v := range omniSecretsOverlay() {
		opts = append(opts, harness.WithConfigOverlay(map[string]any{k: v}))
	}
	s := harness.Start(t, opts...)
	omniAwaitLogLine(t, s, "voice routes armed", 30*time.Second)
	omniAwaitLogLine(t, s, "voice wiring: local leg armed", 15*time.Second)
	ctrlPath := filepath.Join(s.MeeptHome, "voice", "ctrl.sock")
	return s, ctrlPath
}

// omniCreateEmployee registers the fixture employee (the voice-local shape).
func omniCreateEmployee(t *testing.T, s *harness.Stack, employee string) {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.create", map[string]any{
		"id":      employee,
		"name":    employee,
		"prompt":  "You are " + employee + ", an e2e omni voice probe.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       "e2e omni voice probe",
			"role":          "e2e omni voice probe",
			"charter":       "Answer the caller briefly.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{"*"},
				"risk_ceiling":  "medium",
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"version":     1,
			"authored_by": "user",
		},
	})
	if created["id"] != employee {
		t.Fatalf("agents.create id = %v, want %s", created["id"], employee)
	}
}

// omniOpenLocalCall opens the local call (the omni leg rides the same
// voice.local.open RPC surface; the keys line's omni selectors select the
// hosted strategy inside the child). text rides the optional `text`
// param (the opening-text posture lane) when non-empty.
func omniOpenLocalCall(t *testing.T, s *harness.Stack, employee, label string, text ...string) map[string]any {
	t.Helper()
	params := map[string]any{
		"employee_id": employee,
		"label":       label,
	}
	if len(text) > 0 && text[0] != "" {
		params["text"] = text[0]
	}
	client := harness.DialRPC(t, s.SocketPath)
	open := client.CallResult("voice.local.open", params)
	for _, k := range []string{"call_id", "in_path", "out_path", "session_id"} {
		if v, _ := open[k].(string); v == "" {
			t.Fatalf("voice.local.open returned empty %s: %v", k, open)
		}
	}
	return open
}

// omniEndCall ends one live call through the RPC and waits for the
// registry release.
func omniEndCall(t *testing.T, s *harness.Stack, ccid string) {
	t.Helper()
	endClient := harness.DialRPC(t, s.SocketPath)
	end := endClient.CallResult("voice.local.end", map[string]any{"call_id": ccid})
	if end["ok"] != true {
		t.Fatalf("voice.local.end(%s) result = %v, want ok:true", ccid, end)
	}
	omniAwaitLogLine(t, s, "voice call ended", 20*time.Second)
}

// omniSpawnChildViaWarmCall runs one throwaway inbound call so the child
// spawns (the manager's spawn seam), then hangs it up.
//
//lint:ignore U1000 consumed by 06/02 DashScope driver
func omniSpawnChildViaWarmCall(t *testing.T, s *harness.Stack, fake *omniFakeTelnyx, warmCcid string) string {
	t.Helper()
	omniDeliverCallInitiated(t, s, fake, warmCcid)
	ctrlPath := filepath.Join(s.MeeptHome, "voice", "ctrl.sock")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(ctrlPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child control socket %s never appeared after the warm call", ctrlPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
	omniDeliverHangup(t, s, fake, warmCcid)
	omniAwaitLogLine(t, s, "voice call ended", 20*time.Second)
	return ctrlPath
}

//lint:ignore U1000 consumed by 06/02 phone-leg driver
func omniDeliverCallInitiated(t *testing.T, s *harness.Stack, fake *omniFakeTelnyx, ccid string) {
	t.Helper()
	body := omniCallEventBody("call.initiated", ccid, "incoming")
	req, err := http.NewRequest(http.MethodPost, s.HTTPBaseURL()+"/api/v1/voice/webhook", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("webhook request: %v", err)
	}
	for k, vs := range fake.signHeaders(body) {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	resp, err := omniInsecureClient().Do(req)
	if err != nil {
		t.Fatalf("webhook post: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck // bounded test response
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call.initiated for %s answered %d, want 200", ccid, resp.StatusCode)
	}
}

//lint:ignore U1000 consumed by 06/02 phone-leg driver
func omniDeliverHangup(t *testing.T, s *harness.Stack, fake *omniFakeTelnyx, ccid string) {
	t.Helper()
	body := omniCallEventBody("call.hangup", ccid, "incoming")
	req, err := http.NewRequest(http.MethodPost, s.HTTPBaseURL()+"/api/v1/voice/webhook", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("webhook request: %v", err)
	}
	for k, vs := range fake.signHeaders(body) {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	resp, err := omniInsecureClient().Do(req)
	if err != nil {
		t.Fatalf("webhook post: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck // bounded test response
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call.hangup for %s answered %d, want 200", ccid, resp.StatusCode)
	}
}

func omniInsecureClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
			ForceAttemptHTTP2: false,
		},
	}
}

func omniCallEventBody(eventType, ccid, direction string) []byte {
	body, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"event_type": eventType,
			"payload": map[string]any{
				"call_control_id": ccid,
				"call_session_id": "sess-" + ccid,
				"from":            "+155****0009",
				"to":              "+155****0001",
				"direction":       direction,
			},
		},
	})
	if err != nil {
		return []byte("{}")
	}
	return body
}

// omniTranscript reads the call's transcript rows through the
// voice.local.transcript RPC (the C-O9 read surface).
func omniTranscript(t *testing.T, s *harness.Stack, ccid string) []map[string]any {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	res := client.CallResult("voice.local.transcript", map[string]any{"call_id": ccid})
	lines, _ := res["lines"].([]any)
	var out []map[string]any
	for _, l := range lines {
		if m, ok := l.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// omniSourceAny is the EXPLICIT wildcard for omniAwaitTranscriptRow's
// source pin: only callers that genuinely don't care about provenance
// may pass it (wave 2, audit L28 — the old bare "" read as BOTH "must be
// empty" and "any source", so six call sites that intended exact-empty
// were vacuously green). A call site that wants the legacy empty stamp
// passes omniSourceEmpty.
const (
	omniSourceAny   = "*"
	omniSourceEmpty = ""
)

// omniAwaitTranscriptRow polls until a row with role+text-substr (+source
// when pinned) exists. Source semantics (wave 2, L28): omniSourceEmpty
// pins the row's source EXACTLY empty; omniSourceAny is the explicit
// wildcard. Source is read from calls.db DIRECTLY: the
// voice.local.transcript RPC surface (VoiceCallTranscriptLine) predates
// C-O9 and does not project the source field - the store row is the
// provenance-of-record.
func omniAwaitTranscriptRow(t *testing.T, s *harness.Stack, ccid, role, textSubstr, source string, within time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		rows := omniStoreTranscript(t, s, ccid)
		for _, row := range rows {
			if r, _ := row["role"].(string); r != role {
				continue
			}
			txt, _ := row["text"].(string)
			if !strings.Contains(txt, textSubstr) {
				continue
			}
			src, _ := row["source"].(string)
			if source == omniSourceAny || src == source {
				return row
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no transcript row (role=%s text~%q source=%s) for %s within %s; rows: %v",
		role, textSubstr, source, ccid, within, omniStoreTranscript(t, s, ccid))
	return nil
}

// omniStoreTranscript reads the call's transcript JSON array straight
// from calls.db (the C-O9 rows of record, source fields intact).
func omniStoreTranscript(t *testing.T, s *harness.Stack, ccid string) []map[string]any {
	t.Helper()
	dbPath := filepath.Join(s.MeeptHome, "voice", "calls.db")
	out, err := exec.Command("sqlite3", dbPath,
		"SELECT transcript FROM voice_calls WHERE call_id='"+ccid+"';").Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &rows); err != nil {
		return nil
	}
	return rows
}

// omniEventRing is the cursor accumulator over voice.local.events (the
// voice-local eventAccum shape).
type omniEventRing struct {
	t      *testing.T
	s      *harness.Stack // stack: failure diagnostics dump daemon.log/child.log tails
	c      *harness.RPCClient
	ccid   string
	cursor uint64
	mu     sync.Mutex
	kinds  []string // kinds in first-seen order
	rows   []map[string]any
}

func newOmniEventRing(t *testing.T, s *harness.Stack, ccid string) *omniEventRing {
	return &omniEventRing{t: t, s: s, c: harness.DialRPC(t, s.SocketPath), ccid: ccid}
}

func (r *omniEventRing) poll() {
	r.t.Helper()
	res := r.c.CallResult("voice.local.events", map[string]any{"call_id": r.ccid, "cursor": r.cursor})
	rows, _ := res["events"].([]any)
	cur, _ := res["cursor"].(float64)
	r.mu.Lock()
	for _, row := range rows {
		e, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if seq, ok := e["seq"].(float64); ok && uint64(seq) > r.cursor {
			r.cursor = uint64(seq)
		}
		k, _ := e["kind"].(string)
		r.kinds = append(r.kinds, k)
		r.rows = append(r.rows, e)
	}
	if c := uint64(cur); c > r.cursor {
		r.cursor = c
	}
	r.mu.Unlock()
}

// await blocks until kind k was observed.
func (r *omniEventRing) await(k string, within time.Duration) map[string]any {
	r.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		r.poll()
		r.mu.Lock()
		for _, row := range r.rows {
			if kk, _ := row["kind"].(string); kk == k {
				r.mu.Unlock()
				return row
			}
		}
		r.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Fatalf("event kind %q never surfaced via voice.local.events for %s within %v (kinds seen: %v)\n--- daemon.log tail ---\n%s\n--- child.log tail ---\n%s",
		k, r.ccid, within, r.kindsSnapshot(),
		omniTailFile(r.s.Daemon.LogPath(), 16384),
		omniTailFile(filepath.Join(r.s.MeeptHome, "voice", "child.log"), 16384))
	return nil
}

func (r *omniEventRing) kindsSnapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.kinds...)
}

// pollAll drains the ring once and returns every event row seen so far
// (the NEGATIVE assertion lane: a scenario pins a kind ABSENT).
func (r *omniEventRing) pollAll() []map[string]any {
	r.t.Helper()
	r.poll()
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]any(nil), r.rows...)
}

// ---------------------------------------------------------------------------
// fake Gemini Live server (suite-local COPY of branch 02's frozen
// scenario tables; addendum 2). Scenario names + line builders are
// byte-identical to providers/fakelive_test.go / fakelive_child_test.go.
// ---------------------------------------------------------------------------

// omniLiveTone is deterministic non-zero PCM (never math/rand).
func omniLiveTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// --- frozen line builders (copied verbatim; nothing else may appear) ---

func omniLiveSetupCompleteLine() string { return `{"setupComplete":{}}` }

func omniLiveModelTurnLine(pcm []byte) string {
	b64 := base64.StdEncoding.EncodeToString(pcm)
	const outMIME = "audio/pcm;rate=24000"
	return fmt.Sprintf(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":%q,"data":%q}}]}}}`, outMIME, b64)
}

func omniLiveVoiceActivityLine() string {
	return `{"voiceActivity":{"type":"ACTIVITY_START"}}`
}

func omniLiveInterimLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"interimInputTranscription":{"text":%q}}}`, text)
}

func omniLiveUserTurnFinalLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"inputTranscription":{"text":%q},"turnComplete":true}}`, text)
}

func omniLiveOutputTranscriptionLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"outputTranscription":{"text":%q}}}`, text)
}

func omniLiveInterruptedLine() string {
	return `{"serverContent":{"interrupted":true}}`
}

func omniLiveModelTurnCompleteLine() string {
	return `{"serverContent":{"turnComplete":true}}`
}

func omniLiveGoAwayLine(timeLeft string) string {
	return fmt.Sprintf(`{"goAway":{"timeLeft":%q}}`, timeLeft)
}

func omniLiveResumptionUpdateLine(handle string, resumable bool) string {
	return fmt.Sprintf(`{"sessionResumptionUpdate":{"newHandle":%q,"resumable":%t}}`, handle, resumable)
}

func omniLiveToolCallLine(id, name string) string {
	return fmt.Sprintf(`{"toolCall":{"functionCalls":[{"id":%q,"name":%q}]}}`, id, name)
}

// --- scenario table (names copied verbatim from branch 02) ---

const (
	omniLiveScenarioSetupOK     = "setup_ok"
	omniLiveScenarioAudioOut    = "audio_out_stream"
	omniLiveScenarioVADTurn     = "vad_turn"
	omniLiveScenarioInterruptFu = "interrupt_flush"
	omniLiveScenarioGoAway      = "goaway_resume"
	omniLiveScenarioToolCall    = "tool_call"
	omniLiveScenarioDieOnAudio  = "die_on_audio"
)

// omniLiveBehavior / omniLiveConn / omniLiveServer and the scenario
// scripts live in fakelive_suite_test.go (the WS serving half).
