//go:build e2e

// Suite voice_opening (gate leaf 01T, plan 20261130-voice-opening-prewarm):
// the opening-prewarm surface end to end, hermetic.
//
// Contracts pinned here (quoted from the tree's master.md):
//
//	CP1  clip lifecycle classes + sweeper: persistent (never swept),
//	     keyed (LRU bound), ephemeral (TTL bound); Meta.Class additive with
//	     "" resolving to keyed; Sweep(policy) + Touch on a cache hit.
//	CP2  voice.opening.* / voice.inbound.* are additive; ABSENT config is
//	     byte-identical on the C1 keys line and in the talk loop.
//	CP3  opening lane in the talk loop: the FIRST final of a call may be
//	     answered by a pool line through the EXISTING sayClip path (say
//	     carries clip_id), no turn is started for that final.
//	CP5  compose: one non-streaming completion, tools off, text normalized
//	     once before render AND say.
//	CP6  prewarm render lane: the reserved call id prefix "prewarm:" lets
//	     the child render with NO live pipeline, then answer clip_ready.
//	CP7  dial-time dispatch fires only AFTER the allowlist/effects/audit
//	     gates; a denied dial renders nothing.
//	CP8  inbound answer hold: bounded by voice.inbound.answer_hold_ms,
//	     fail-open, tier 1 (persistent pickup) always, tier 2 best effort.
//
// Hermetic shape (the voice_clips convention, copied rather than imported):
// scratch daemon with a throwaway MEEPT_HOME, Ed25519-signed fake Telnyx
// webhooks, a loopback fake qwen3 TTS endpoint that COUNTS synthesis
// requests per input text, and a suite-local child stand-in under
// testdata/clipchild that mirrors every daemon->child C1 line verbatim so
// the exact wire shapes (clip_render call ids, say clip_id) are observable.
package voiceopening

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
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

	"github.com/coder/websocket"

	"github.com/bhodgens/meept/e2e/harness"
)

const webhookPath = "/api/v1/voice/webhook"

// ---- fake qwen3 TTS endpoint (request counter is the zero-synth oracle) ----

// fakeTTS is the hermetic OpenAI-compatible speech stand-in. It COUNTS one
// request per input text: the "zero synth" assertions in this suite are
// direct counter reads, never inferences from timing (gate note: a counter
// on the fake provider, not a wall-clock guess).
type fakeTTS struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	delay time.Duration
	seen  map[string]int
	total int
}

func newFakeTTS(t *testing.T) *fakeTTS {
	t.Helper()
	f := &fakeTTS{t: t, seen: map[string]int{}}
	mux := http.NewServeMux()
	// qwen3 speaks /v1/audio/speech/pcm-stream (length-prefixed frames);
	// the legacy cloud vendor speaks /v1/audio/speech (raw PCM). Both are
	// served so the fake survives either adapter.
	synth := func(w http.ResponseWriter, r *http.Request, pcmStream bool) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck // test sink
		input, _ := body["input"].(string)
		if input == "" {
			input, _ = body["text"].(string) // qwen3 pcm-stream body shape
		}
		f.mu.Lock()
		f.seen[input]++
		f.total++
		delay := f.delay
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 20; i++ {
			chunk := make([]byte, 1920)
			for s := 0; s < 960; s++ {
				binary.LittleEndian.PutUint16(chunk[s*2:], uint16(3000+i))
			}
			if pcmStream {
				var frame [4 + 1920]byte
				binary.BigEndian.PutUint32(frame[:4], uint32(len(chunk)))
				copy(frame[4:], chunk)
				chunk = frame[:]
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		// NOTE: no zero-length terminator frame. The reader accepts a clean
		// end at a frame boundary, and a 4-byte terminator can be split
		// across the resampler's final short reads — which the reader (by
		// design) reports as a truncated header. Ending the body at the
		// frame boundary is the shape that survives every read size.
	}
	mux.HandleFunc("/v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		synth(w, r, false)
	})
	mux.HandleFunc("/v1/audio/speech/pcm-stream", func(w http.ResponseWriter, r *http.Request) {
		synth(w, r, true)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTTS) baseURL() string { return f.srv.URL }

func (f *fakeTTS) setDelay(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delay = d
}

func (f *fakeTTS) totalCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.total
}

// countFor is the zero-synth oracle: how many synthesis requests this text
// caused. A store hit must leave it unchanged.
func (f *fakeTTS) countFor(text string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[text]
}

// ---- fake carrier (Telnyx call control) + clipchild control mirror ----

// carrierAction is one call-control POST the daemon issued, with the wall
// time the fake saw it. The inbound-hold assertions read the answer action's
// timestamp: the hold is a contract quantity, not a sleep.
type carrierAction struct {
	Path string
	At   time.Time
}

type mirroredLine struct {
	CallID string
	Raw    string // verbatim wire line (keys values redacted by the child)
}

type ctrlMsg struct {
	Ctrl      string `json:"ctrl"`
	CallID    string `json:"call_id,omitempty"`
	Text      string `json:"text,omitempty"`
	Last      *bool  `json:"last,omitempty"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Direction string `json:"direction,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

type recWebhook struct {
	Event  string
	CCID   string
	Status int
}

type fakeCarrier struct {
	t     *testing.T
	stack *harness.Stack
	pub   ed25519.PublicKey
	priv  ed25519.PrivateKey
	srv   *httptest.Server

	mu       sync.Mutex
	actions  []carrierAction
	recorded []recWebhook

	childMu   sync.Mutex
	ctrlConn  net.Conn
	frames    []mirroredLine
	childLogs []ctrlMsg
	ctrlDiag  []string
}

func newFakeCarrier(t *testing.T) *fakeCarrier {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("fakeCarrier: generate keypair: %v", err)
	}
	f := &fakeCarrier{t: t, pub: pub, priv: priv}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20)) //nolint:errcheck // test sink drain
		f.mu.Lock()
		f.actions = append(f.actions, carrierAction{Path: r.URL.Path, At: time.Now()})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"call_control_id":"cc-fake-out"}}`)) //nolint:errcheck // test sink
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCarrier) publicKeyB64() string {
	return base64.StdEncoding.EncodeToString(f.pub)
}

func (f *fakeCarrier) signHeaders(msg []byte) http.Header {
	ts := fmt.Sprintf("%d", time.Now().Unix())
	signed := append(append([]byte(ts), '|'), msg...)
	sig := ed25519.Sign(f.priv, signed)
	h := http.Header{}
	h.Set("Telnyx-Signature-Ed25519", base64.StdEncoding.EncodeToString(sig))
	h.Set("Telnyx-Timestamp", ts)
	return h
}

func (f *fakeCarrier) extraEnv() map[string]string {
	return map[string]string{
		"MEEPT_TELNYX_TEST_BASE_URL": f.srv.URL,
		"MEEPT_E2E_TELNYX_API_KEY":   "fake-telnyx-key",
	}
}

func (f *fakeCarrier) secretsOverlay() map[string]any {
	return map[string]any{
		"secrets.sources.telnyx_api_key": map[string]any{
			"kind": "env",
			"name": "MEEPT_E2E_TELNYX_API_KEY",
		},
	}
}

// overlayOptions merges extra into the shared [voice] block. Extra keys ride
// at the top level of voice (same convention as the sibling voice suites);
// nested blocks (opening, inbound) are passed as map[string]any values.
func (f *fakeCarrier) overlayOptions(extra map[string]any) harness.StartOption {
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
		voice["idle_stop_seconds"] = 600 // keep the shared child warm across calls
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
			f.t.Fatal("fakeCarrier: overlay could not resolve the daemon http addr")
		}
		voice["public_stream_url"] = "wss://" + addr + "/api/v1/voice/media"
		for k, v := range extra {
			voice[k] = v
		}
	})
}

func (f *fakeCarrier) postWebhook(s *harness.Stack, eventType, ccid, direction string) int {
	f.t.Helper()
	body := callEventBody(eventType, ccid, direction)
	req, err := http.NewRequest(http.MethodPost, s.HTTPBaseURL()+webhookPath, strings.NewReader(string(body)))
	if err != nil {
		f.t.Fatalf("webhook request: %v", err)
	}
	for k, vs := range f.signHeaders(body) {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	resp, err := insecureClient().Do(req)
	if err != nil {
		f.t.Fatalf("webhook post %s for %s: %v", eventType, ccid, err)
	}
	defer resp.Body.Close() //nolint:errcheck // bounded
	status := resp.StatusCode
	f.mu.Lock()
	f.recorded = append(f.recorded, recWebhook{Event: eventType, CCID: ccid, Status: status})
	f.mu.Unlock()
	return status
}

func (f *fakeCarrier) deliverCallInitiated(s *harness.Stack, ccid, direction string) {
	f.t.Helper()
	if status := f.postWebhook(s, "call.initiated", ccid, direction); status != http.StatusOK {
		f.t.Fatalf("call.initiated for %s answered %d, want 200; daemon tail:\n%s", ccid, status, s.Daemon.LogTail())
	}
}

func (f *fakeCarrier) deliverHangup(s *harness.Stack, ccid string) {
	f.t.Helper()
	if status := f.postWebhook(s, "call.hangup", ccid, "incoming"); status != http.StatusOK {
		f.t.Fatalf("call.hangup for %s answered %d, want 200", ccid, status)
	}
}

func callEventBody(eventType, ccid, direction string) []byte {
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

// answerPath is the carrier action the daemon must NOT issue before the hold
// (and must issue before the budget expires).
func answerPath(ccid string) string { return "/calls/" + ccid + "/answer" }

// awaitAnswer waits for the answer POST for ccid and returns when the fake
// carrier saw it. This is the inbound-hold timestamp source.
func (f *fakeCarrier) awaitAnswer(ccid string, within time.Duration) time.Time {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, a := range f.actions {
			if a.Path == answerPath(ccid) {
				at := a.At
				f.mu.Unlock()
				return at
			}
		}
		f.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("carrier never received %s within %s; actions:\n%s\ndaemon tail:\n%s",
		answerPath(ccid), within, f.dumpActions(), f.tail())
	return time.Time{}
}

// answered reports whether the answer action for ccid was observed (no
// failure on absence; ordering scenarios decide from the boolean).
func (f *fakeCarrier) answered(ccid string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.actions {
		if a.Path == answerPath(ccid) {
			return true
		}
	}
	return false
}

func (f *fakeCarrier) dumpActions() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, a := range f.actions {
		fmt.Fprintf(&b, "%s @ %s\n", a.Path, a.At.Format("15:04:05.000"))
	}
	return b.String()
}

// dialMedia dials the daemon's media websocket (the child's .out pair only
// exists once media is armed).
func (f *fakeCarrier) dialMedia(s *harness.Stack, ccid string) {
	f.t.Helper()
	host := strings.TrimPrefix(s.HTTPBaseURL(), "https://")
	streamURL := "wss://" + host + "/api/v1/voice/media"
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, streamURL, &websocket.DialOptions{
		HTTPClient: insecureClient(),
		HTTPHeader: f.signHeaders([]byte(streamURL)),
	})
	dialCancel()
	if err != nil {
		f.t.Fatalf("dial media ws for %s: %v", ccid, err)
	}
	f.t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "e2e done") }) //nolint:errcheck // teardown
	writeWS(conn, `{"event":"connected"}`)
	start := fmt.Sprintf(`{"event":"start","start":{"call_control_id":%q,"media_format":{"encoding":"PCMU","sample_rate":8000}}}`, ccid)
	writeWS(conn, start)
	go func() {
		rctx, rcancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer rcancel()
		for {
			if _, _, err := conn.Read(rctx); err != nil {
				return
			}
		}
	}()
}

func writeWS(conn *websocket.Conn, payload string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(payload)); err != nil {
		panic("writeWS: " + err.Error()) //nolint:forbidigo // test helper
	}
}

// connectChild attaches the suite observer to the clipchild's control socket.
func (f *fakeCarrier) connectChild(socketPath string, within time.Duration) {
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
		f.t.Fatalf("clipchild control socket %s never appeared within %s", socketPath, within)
	}
	f.childMu.Lock()
	f.ctrlConn = conn
	f.childMu.Unlock()
	go f.readCtrl(conn)
}

func (f *fakeCarrier) readCtrl(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var m ctrlMsg
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue
		}
		f.childMu.Lock()
		switch m.Ctrl {
		case "frame":
			f.frames = append(f.frames, mirroredLine{CallID: m.CallID, Raw: m.Raw})
		case "log":
			f.childLogs = append(f.childLogs, m)
		default:
			f.ctrlDiag = append(f.ctrlDiag, string(sc.Bytes()))
		}
		f.childMu.Unlock()
	}
}

func (f *fakeCarrier) childCommand(m ctrlMsg) {
	f.t.Helper()
	f.childMu.Lock()
	conn := f.ctrlConn
	f.childMu.Unlock()
	if conn == nil {
		f.t.Fatalf("clipchild control connection not established")
	}
	b, err := json.Marshal(m)
	if err != nil {
		f.t.Fatalf("encode ctrl: %v", err)
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		f.t.Fatalf("child ctrl write: %v", err)
	}
}

func (f *fakeCarrier) armCall(ccid string) {
	f.t.Helper()
	f.childCommand(ctrlMsg{Ctrl: "setup", CallID: ccid, From: "+155****0009", To: "+155****0001", Direction: "inbound"})
	f.childCommand(ctrlMsg{Ctrl: "dial-audio", CallID: ccid})
}

// childPrompt sends a final prompt frame (last:true) through the child.
func (f *fakeCarrier) childPrompt(ccid, text string) {
	last := true
	f.childCommand(ctrlMsg{Ctrl: "prompt", CallID: ccid, Text: text, Last: &last})
}

// awaitMirrored polls the ordered mirror until one line for ccid contains
// substr; returns the mirror index.
func (f *fakeCarrier) awaitMirrored(ccid, substr string, within time.Duration) int {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		f.childMu.Lock()
		for i, ln := range f.frames {
			if ln.CallID == ccid && strings.Contains(ln.Raw, substr) {
				f.childMu.Unlock()
				return i
			}
		}
		f.childMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	f.childMu.Lock()
	var logs strings.Builder
	for _, m := range f.childLogs {
		logs.WriteString(m.Text)
		logs.WriteString("\n")
	}
	f.childMu.Unlock()
	f.t.Fatalf("mirrored %s lines never carried %q within %s; frames:\n%s\nchild logs:\n%s\ndaemon tail:\n%s",
		ccid, substr, within, f.dumpFrames(ccid), logs.String(), f.tail())
	return -1
}

// mirroredOr -1 on timeout (never fails): ordering scenarios decide from it.
func (f *fakeCarrier) mirroredOr(ccid, substr string, within time.Duration) int {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		f.childMu.Lock()
		for i, ln := range f.frames {
			if ln.CallID == ccid && strings.Contains(ln.Raw, substr) {
				f.childMu.Unlock()
				return i
			}
		}
		f.childMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	return -1
}

func (f *fakeCarrier) dumpFrames(ccid string) string {
	f.childMu.Lock()
	defer f.childMu.Unlock()
	var b strings.Builder
	for _, ln := range f.frames {
		if ccid == "" || ln.CallID == ccid {
			b.WriteString(ln.Raw)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (f *fakeCarrier) mirroredRawAt(idx int) string {
	f.childMu.Lock()
	defer f.childMu.Unlock()
	if idx < 0 || idx >= len(f.frames) {
		f.t.Fatalf("mirror index %d out of range (%d frames)", idx, len(f.frames))
	}
	return f.frames[idx].Raw
}

// framesFor returns the mirrored lines for ccid containing substr.
func (f *fakeCarrier) framesFor(ccid, substr string) []string {
	f.childMu.Lock()
	defer f.childMu.Unlock()
	var out []string
	for _, ln := range f.frames {
		if (ccid == "" || ln.CallID == ccid) && strings.Contains(ln.Raw, substr) {
			out = append(out, ln.Raw)
		}
	}
	return out
}

// awaitChildLogAny polls the child's log lines for ccid until one contains
// ANY of substrings (the CP6 render lane legitimately either renders a miss
// or skips a hit depending on store state; both prove it consumed the frame).
func (f *fakeCarrier) awaitChildLogAny(ccid string, within time.Duration, substrings ...string) string {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		f.childMu.Lock()
		for _, m := range f.childLogs {
			if m.CallID != ccid {
				continue
			}
			for _, sub := range substrings {
				if strings.Contains(m.Text, sub) {
					txt := m.Text
					f.childMu.Unlock()
					return txt
				}
			}
		}
		f.childMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	f.childMu.Lock()
	var logs strings.Builder
	for _, m := range f.childLogs {
		logs.WriteString(m.CallID + " " + m.Text)
		logs.WriteString("\n")
	}
	f.childMu.Unlock()
	f.t.Fatalf("clipchild logs for %s never showed any of %v within %s; logs:\n%s\nframes:\n%s",
		ccid, substrings, within, logs.String(), f.dumpFrames(""))
	return ""
}

// awaitChildLog polls the child's log lines until one for ccid contains
// substr; returns the log text.
func (f *fakeCarrier) awaitChildLog(ccid, substr string, within time.Duration) string {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		f.childMu.Lock()
		for _, m := range f.childLogs {
			if m.CallID == ccid && strings.Contains(m.Text, substr) {
				txt := m.Text
				f.childMu.Unlock()
				return txt
			}
		}
		f.childMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	f.childMu.Lock()
	var logs strings.Builder
	for _, m := range f.childLogs {
		logs.WriteString(m.CallID + " " + m.Text)
		logs.WriteString("\n")
	}
	f.childMu.Unlock()
	f.t.Fatalf("clipchild logs for %s never showed %q within %s; logs:\n%s\ndaemon tail:\n%s",
		ccid, substr, within, logs.String(), f.tail())
	return ""
}

// childLogHas reports presence without failing (zero-Speak assertions).
func (f *fakeCarrier) childLogHas(ccid, substr string) bool {
	f.childMu.Lock()
	defer f.childMu.Unlock()
	for _, m := range f.childLogs {
		if m.CallID == ccid && strings.Contains(m.Text, substr) {
			return true
		}
	}
	return false
}

func (f *fakeCarrier) tail() string {
	if f.stack == nil {
		return "(no stack)"
	}
	data, err := os.ReadFile(f.stack.Daemon.LogPath())
	if err != nil {
		return f.stack.Daemon.LogTail()
	}
	return string(data)
}

// ---- suite boot plumbing ----

// buildClipChild compiles this suite's testdata/clipchild.
func buildClipChild(t *testing.T, dir string) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("clipchild cwd: %v", err)
	}
	src := filepath.Join(cwd, "testdata", "clipchild", "main.go")
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("clipchild source: %v", err)
	}
	out := filepath.Join(dir, "clipchild")
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go build clipchild: %v", err)
	}
	return out
}

func awaitLogLine(t *testing.T, s *harness.Stack, substr string, within time.Duration) {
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

// shortenTmpdirForSockets keeps sandbox roots under the macOS sun_path limit.
func shortenTmpdirForSockets() {
	if runtime.GOOS != "darwin" {
		return
	}
	dir := os.TempDir()
	probe := filepath.Join(dir, "meept-e2e-1234567890", "home", ".meept", "voice", "sock", "text.sock")
	if len(probe) < 100 {
		return
	}
	short := "/tmp/mo"
	if err := os.MkdirAll(short, 0o755); err != nil {
		return
	}
	_ = os.Setenv("TMPDIR", short+string(os.PathSeparator)) //nolint:errcheck // best-effort test-env shaping
}

func init() { shortenTmpdirForSockets() }

// openingIdentity is the TTS identity every scenario uses, kept in one place
// so the C1 key mirror and the config can never drift.
func openingIdentity() (vendor, model, voice string) {
	return "qwen3", "Qwen/Qwen3-TTS-test", "vivian"
}

// bootOpeningStack starts a scratch daemon with the voice block this tree
// extends. extras rides at the top level of [voice] (opening/inbound blocks
// are nested maps).
func bootOpeningStack(t *testing.T, carrier *fakeCarrier, tts *fakeTTS, extras map[string]any) (*harness.Stack, string) {
	t.Helper()
	childBin := buildClipChild(t, t.TempDir())
	voiceExtras := map[string]any{
		"child_binary_path": childBin,
		"default_employee":  "voice-fixture-employee",
		"tts_provider":      "qwen3",
		"tts_model":         "Qwen/Qwen3-TTS-test",
		"tts_base_url":      tts.baseURL(),
		"tts_voice":         "vivian",
		"stt_provider":      "deepgram",
		"stt_model":         "nova-3",
	}
	for k, v := range extras {
		voiceExtras[k] = v
	}
	opts := []harness.StartOption{
		carrier.overlayOptions(voiceExtras),
		harness.WithExtraEnv(carrier.extraEnv()),
	}
	for k, v := range carrier.secretsOverlay() {
		opts = append(opts, harness.WithConfigOverlay(map[string]any{k: v}))
	}
	s := harness.Start(t, opts...)
	carrier.mu.Lock()
	carrier.stack = s
	carrier.mu.Unlock()
	awaitLogLine(t, s, "voice routes armed", 30*time.Second)
	ctrlPath := filepath.Join(s.MeeptHome, "voice", "ctrl.sock")
	return s, ctrlPath
}

// prewarmCall runs the proven spawn + attach + arm sequence in the
// voice-lifecycle order: a throwaway warm call spawns the shared child,
// hangup tears it down to idle (the child survives: idle_stop_seconds is
// long), the ctrl mirror attaches to that child, then the scenario's real
// call (ccid) arms. Attaching after the spawn is what makes the very first
// keys line observable.
func prewarmCall(t *testing.T, s *harness.Stack, carrier *fakeCarrier, ctrlPath, warmCcid, ccid string) {
	t.Helper()
	carrier.deliverCallInitiated(s, warmCcid, "incoming")
	carrier.dialMedia(s, warmCcid)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	waitAudioPair(t, s, warmCcid)
	carrier.deliverHangup(s, warmCcid)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)
	carrier.connectChild(ctrlPath, 20*time.Second)
	carrier.deliverCallInitiated(s, ccid, "incoming")
	carrier.dialMedia(s, ccid)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	waitAudioPair(t, s, ccid)
	carrier.armCall(ccid)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)
}

// attachCall arms ccid on an already-attached child (no spawn dance).
func attachCall(t *testing.T, s *harness.Stack, carrier *fakeCarrier, ccid string) {
	t.Helper()
	carrier.deliverCallInitiated(s, ccid, "incoming")
	carrier.dialMedia(s, ccid)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	waitAudioPair(t, s, ccid)
	carrier.armCall(ccid)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)
}

// clipsDir is the contract C2 store path under the stack's MEEPT_HOME.
func clipsDir(s *harness.Stack) string { return filepath.Join(s.MeeptHome, "voice_clips") }

// storedClipKeys lists the .pcm keys currently in the store dir (nil, no
// error if the dir does not exist).
func storedClipKeys(s *harness.Stack) (map[string]bool, error) {
	entries, err := os.ReadDir(clipsDir(s))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if name := e.Name(); strings.HasSuffix(name, ".pcm") {
			out[strings.TrimSuffix(name, ".pcm")] = true
		}
	}
	return out, nil
}

// clipMeta is the sidecar subset this tree adds to: class + ref are the CP1
// additions; the rest is the frozen C2 shape.
type clipMeta struct {
	Key  string `json:"key"`
	Text string `json:"text"`
	// Class is the CP1 lifecycle class. Absent (written before this tree)
	// decodes as "" and resolves to keyed.
	Class string `json:"class"`
	Ref   string `json:"ref"`
}

func readClipMeta(t *testing.T, s *harness.Stack, key string) (clipMeta, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(clipsDir(s), key+".json"))
	if err != nil {
		return clipMeta{}, false
	}
	var m clipMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("clip meta %s is not JSON: %v", key[:12], err)
	}
	return m, true
}

// clipRenderKeys decodes the {key,text} specs out of one mirrored
// clip_render wire line (the child mirrors the RAW line, so this reads the
// exact C3 shape the daemon emitted).
func clipRenderKeys(line string) map[string]bool {
	var probe struct {
		Event string `json:"event"`
		Clips []struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		} `json:"clips"`
	}
	out := map[string]bool{}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return out
	}
	for _, c := range probe.Clips {
		if c.Key != "" {
			out[c.Key] = true
		}
	}
	return out
}

// clipIDOf returns the clip_id of one mirrored say line ("" when absent).
func clipIDOf(line string) string {
	var probe struct {
		ClipID string `json:"clip_id"`
	}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return ""
	}
	return probe.ClipID
}

// removeStoreClip drops a clip entry (PCM + meta) from the scratch store, so
// a scenario can present a COLD tier-1 pickup line on a call whose shared
// child is already warm. Test-side store surgery only: the same files the
// daemon's prewarmHas and the child's store.Has read.
func removeStoreClip(t *testing.T, s *harness.Stack, key string) {
	t.Helper()
	for _, ext := range []string{".pcm", ".json"} {
		path := filepath.Join(clipsDir(s), key+ext)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove store clip %s: %v", key[:12]+ext, err)
		}
	}
}

// waitStoreKeys waits until every wanted key is a COMPLETE store entry: the
// pcm AND its meta sidecar both on disk. The pcm alone is not the readiness
// signal — clipstore.Put renames the pcm into place and writes the meta
// after it, so a pcm-only wait can observe a half-written clip whose Has()
// is still false; a say racing that window would live-synthesize instead of
// playing from the cache.
func waitStoreKeys(t *testing.T, s *harness.Stack, want map[string]bool, within time.Duration, what string) {
	t.Helper()
	deadline := time.Now().Add(within)
	var have map[string]bool
	for time.Now().Before(deadline) {
		have, _ = storedClipKeys(s)
		ok := true
		for k := range want {
			if !have[k] || !clipSettled(s, k) {
				ok = false
				break
			}
		}
		if ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	missing := make([]string, 0, len(want))
	for k := range want {
		if !have[k] || !clipSettled(s, k) {
			missing = append(missing, k[:12])
		}
	}
	t.Fatalf("%s: %d clip(s) never settled in the store within %s (missing: %s); store: %v",
		what, len(missing), within, strings.Join(missing, ", "), have)
}

// clipSettled reports whether the store holds BOTH files of key's entry.
func clipSettled(s *harness.Stack, key string) bool {
	for _, ext := range []string{".pcm", ".json"} {
		if _, err := os.Stat(filepath.Join(clipsDir(s), key+ext)); err != nil {
			return false
		}
	}
	return true
}

// voiceSockDir is the C2 per-call audio pair dir under the stack's MEEPT_HOME.
func voiceSockDir(s *harness.Stack) string {
	return filepath.Join(s.MeeptHome, "voice", "sock")
}

// waitAudioPair blocks until the daemon has created ccid's <ccid>.in/.out
// listeners. The media route logs "start frame" BEFORE the splice creates
// the pair, so that log is not a readiness signal: a suite that arms the
// child (ctrl setup + dial-audio, which dials .out) on it races the
// listener and the child drops the call's first says as "no audio out".
func waitAudioPair(t *testing.T, s *harness.Stack, ccid string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		inOK := fileExists(filepath.Join(voiceSockDir(s), ccid+".in"))
		outOK := fileExists(filepath.Join(voiceSockDir(s), ccid+".out"))
		if inOK && outOK {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("audio pair for %s never appeared under %s within 20s; daemon tail:\n%s",
		ccid, voiceSockDir(s), s.Daemon.LogTail())
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func insecureClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
			ForceAttemptHTTP2: false,
		},
	}
}

// clipKeyViaStdlib computes the FROZEN C1 clipKey with stdlib only:
//
//	clipKey = hex(sha256("v1" \x1f text \x1f vendor \x1f model \x1f voice
//	                       \x1f hex(sha256(refHash))))
//
// refHash = nil (preset voices => hash of zero bytes). Mirrored here so the
// suite never trusts the implementation to check the implementation.
func clipKeyViaStdlib(text, vendor, model, voice string) string {
	inner := sha256.Sum256(nil)
	preimage := "v1" + "\x1f" + text + "\x1f" + vendor + "\x1f" + model + "\x1f" + voice + "\x1f" + hex.EncodeToString(inner[:])
	sum := sha256.Sum256([]byte(preimage))
	return hex.EncodeToString(sum[:])
}

// openingKey is the C1 key of text under the suite's fixed identity.
func openingKey(t *testing.T, text string) string {
	t.Helper()
	vendor, model, voice := openingIdentity()
	return clipKeyViaStdlib(text, vendor, model, voice)
}

// canonicalizeKeysLine strips the two volatile fields from a mirrored keys
// line so two boots can be compared byte-for-byte: tts_base_url is the fake
// endpoint's random port, and any MEEPT_HOME-derived path is replaced. Key
// VALUES are already "[REDACTED]" by the child.
func canonicalizeKeysLine(raw, ttsBase string) string {
	out := strings.ReplaceAll(raw, `"tts_base_url":"`+ttsBase+`"`, `"tts_base_url":"<TTS>"`)
	return out
}
