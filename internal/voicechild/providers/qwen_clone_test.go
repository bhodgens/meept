package providers

// qwen_clone_test.go — 00T GATE tests for F4 (master.md C4 qwen3 lane):
// the local qwen3 TTS adapter implements voicechild.VoiceEnsurer with
// probe-then-register against the engine registry.
//
// TESTS ONLY. RED by design (00T T4: "undefined: EnsureVoice impl"):
// nothing named *qwen3Ensure* / the ensurer wiring exists today; leaf 03
// implements the lane and these gates turn GREEN with ZERO edits here.
// RED is package-scoped: every missing symbol this file touches is
// qwen3Ensure*/newQwen3Ensurer-scoped (names pinned below), never a typo.
//
// C4 wire (verbatim, master.md):
//   GET  {tts_base_url}/v1/voices        -> {"voices":[{"id":...}]}
//   POST {tts_base_url}/v1/clone/register
//        multipart: id, ref_text, wav file (field names EXACT; leaf 05
//        implements the server side — idempotent)
//
// Contract assertions (gate matrix F4):
//   - listed id            => ZERO POST requests (probe precedes register)
//   - unlisted id          => exactly one POST, multipart fields
//                             id + ref_text + file part named "wav"
//   - POST 500             => ensured=false, err non-nil (the HOOK blanks
//                             the voice; the client itself never panics)
//
// Seam pinned for leaf 03 (report WHERE you landed it if you deviate):
//   func newQwen3Ensurer(cfg ProviderConfig) voicechild.VoiceEnsurer
//     — constructs the lane client over cfg.BaseURL exactly as the TTS
//       factory does (tts_openai.go newQwen3TTS:223 builds
//       &OpenAITTS{cfg: ProviderConfig{Vendor: TTSVendorQwen3, ...}};
//       the ensurer MUST dial the same base URL, keyless per D2).
//   The returned value's EnsureVoice is the C2 method, EXACTLY:
//     EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error)

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/voicechild"
)

// stubCloneWav / readStubCloneWav: the shared 00T fixture
// (internal/voicechild/testdata/clonestub.wav, committed by 00T T3 —
// tiny valid RIFF, <2KB). providers tests run with cwd = the package
// dir, hence the ../testdata hop.
func stubCloneWav(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "testdata", "clonestub.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("00T fixture missing: %v", err)
	}
	return p
}

func readStubCloneWav(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(stubCloneWav(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// qwen3CloneFake is the httptest engine double: serves GET /v1/voices
// with a scripted id list and records every POST /v1/clone/register.
type qwen3CloneFake struct {
	mu        sync.Mutex
	listed    []string
	postCount int
	lastPost  cloneRegisterPost
	postCode  int // scripted POST status (default 200)
	listCode  int // scripted GET status (default 200)
}

type cloneRegisterPost struct {
	fields map[string]string // non-file form values (id, ref_text)
	file   string            // filename of the "wav" part ("" = part absent)
	fileOK bool              // a form FILE part named exactly "wav" arrived
	body   []byte            // wav part bytes
}

func newQwen3CloneFake(t *testing.T) (*qwen3CloneFake, *httptest.Server) {
	t.Helper()
	f := &qwen3CloneFake{postCode: 200, listCode: 200}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/voices":
			f.mu.Lock()
			code, ids := f.listCode, append([]string(nil), f.listed...)
			f.mu.Unlock()
			if code != 200 {
				http.Error(w, "fake engine down", code)
				return
			}
			type v struct {
				ID string `json:"id"`
			}
			out := struct {
				Voices []v `json:"voices"`
			}{}
			for _, id := range ids {
				out.Voices = append(out.Voices, v{ID: id})
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(out); err != nil {
				t.Errorf("fake voices encode: %v", err)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1/clone/register":
			media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || !strings.HasPrefix(media, "multipart/") {
				t.Errorf("register request is not multipart (C4): Content-Type=%q", r.Header.Get("Content-Type"))
				http.Error(w, "not multipart", http.StatusBadRequest)
				return
			}
			p := cloneRegisterPost{fields: map[string]string{}}
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Errorf("multipart parse: %v", err)
					break
				}
				b, _ := io.ReadAll(part)
				if fn := part.FileName(); fn != "" {
					if part.FormName() == "wav" {
						p.fileOK = true
						p.file = fn
						p.body = b
					}
					continue
				}
				p.fields[part.FormName()] = string(b)
			}
			f.mu.Lock()
			f.postCount++
			f.lastPost = p
			code := f.postCode
			f.mu.Unlock()
			if code != 200 {
				http.Error(w, "fake register failure", code)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ensured":true}`))
		default:
			t.Errorf("unexpected request %s %s (C4 pins ONLY /v1/voices GET + /v1/clone/register POST)", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *qwen3CloneFake) snapshot() (int, cloneRegisterPost) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.postCount, f.lastPost
}

// qwen3Ensurer builds the gate's lane client over the fake. RED until
// leaf 03 lands newQwen3Ensurer (undefined symbol => package-level
// compile RED, the accepted 00T shape).
func qwen3Ensurer(t *testing.T, baseURL string) voicechild.VoiceEnsurer {
	t.Helper()
	return newQwen3Ensurer(ProviderConfig{Vendor: TTSVendorQwen3, BaseURL: baseURL, Voice: "caimlas"})
}

// TestQwen3EnsureVoiceAlreadyListedNoPOST: engine lists the id =>
// ensured=true and ZERO POSTs hit /v1/clone/register (master: "no-op
// when it already exists"; C4: "probe MUST precede register call").
func TestQwen3EnsureVoiceAlreadyListedNoPOST(t *testing.T) {
	f, srv := newQwen3CloneFake(t)
	f.listed = []string{"serena", "caimlas"}
	e := qwen3Ensurer(t, srv.URL)
	ok, err := e.EnsureVoice(context.Background(), "caimlas", stubCloneWav(t), "ref")
	if err != nil || !ok {
		t.Fatalf("EnsureVoice(listed) = (%v,%v), want (true,nil)", ok, err)
	}
	if posts, _ := f.snapshot(); posts != 0 {
		t.Fatalf("POST /v1/clone/register count = %d, want 0 (already-listed clone must never re-register)", posts)
	}
}

// TestQwen3EnsureVoice: engine list LACKS the id => one POST multipart
// with EXACT field names id + ref_text and a file part named wav
// carrying the wav bytes (C4 verbatim). ensured=true on 200.
func TestQwen3EnsureVoice(t *testing.T) {
	f, srv := newQwen3CloneFake(t)
	f.listed = []string{"serena"}
	e := qwen3Ensurer(t, srv.URL)

	wav := readStubCloneWav(t)
	ok, err := e.EnsureVoice(context.Background(), "caimlas", stubCloneWav(t), "The quick brown fox.")
	if err != nil || !ok {
		t.Fatalf("EnsureVoice(missing, POST 200) = (%v,%v), want (true,nil)", ok, err)
	}
	posts, last := f.snapshot()
	if posts != 1 {
		t.Fatalf("POST count = %d, want exactly 1", posts)
	}
	if last.fields["id"] != "caimlas" {
		t.Errorf("multipart field id = %q, want %q (C4 field name exact)", last.fields["id"], "caimlas")
	}
	if last.fields["ref_text"] != "The quick brown fox." {
		t.Errorf("multipart field ref_text = %q, want %q (C4 field name exact)", last.fields["ref_text"], "The quick brown fox.")
	}
	if !last.fileOK {
		t.Fatal(`multipart has no FILE part named "wav" (C4: wav file part name exact)`)
	}
	if string(last.body) != string(wav) {
		t.Errorf("wav part bytes = %d bytes, want the %d-byte source file verbatim", len(last.body), len(wav))
	}
	if !strings.HasPrefix(string(last.body), "RIFF") {
		t.Error("wav part does not start with the RIFF header — file content mangled in transit")
	}
}

// TestQwen3EnsureVoiceRegister500: POST fails => ensured=false and a
// non-nil error for the hook to WARN with (the hook never aborts the
// call; C2's contract is the (bool,error) pair itself).
func TestQwen3EnsureVoiceRegister500(t *testing.T) {
	f, srv := newQwen3CloneFake(t)
	f.listed = nil
	f.postCode = http.StatusInternalServerError
	e := qwen3Ensurer(t, srv.URL)
	ok, err := e.EnsureVoice(context.Background(), "caimlas", stubCloneWav(t), "ref")
	if err == nil {
		t.Fatal("EnsureVoice(POST 500) err = nil, want non-nil (hook WARNs + blanks the voice on error)")
	}
	if ok {
		t.Fatal("EnsureVoice(POST 500) ensured = true, want false")
	}
	if posts, _ := f.snapshot(); posts != 1 {
		t.Errorf("POST count = %d, want 1 (register attempted once)", posts)
	}
}

// TestQwen3EnsureVoiceNoKeyOnWire: the qwen3 lane is keyless (D2) —
// neither the probe nor the register carries an Authorization header,
// and no ref_text/wav bytes appear in a request URL.
func TestQwen3EnsureVoiceNoKeyOnWire(t *testing.T) {
	var sawAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			sawAuth = append(sawAuth, r.URL.Path)
		}
		if strings.Contains(r.URL.String(), "secret") || strings.Contains(r.URL.RawQuery, "ref_text") {
			t.Errorf("ref_text leaked into the URL query: %s", r.URL)
		}
		switch r.URL.Path {
		case "/v1/voices":
			_, _ = w.Write([]byte(`{"voices":[]}`))
		default:
			_, _ = w.Write([]byte(`{"ensured":true}`))
		}
	}))
	t.Cleanup(srv.Close)
	e := qwen3Ensurer(t, srv.URL)
	if ok, err := e.EnsureVoice(context.Background(), "caimlas", stubCloneWav(t), "a secret ref text"); err != nil || !ok {
		t.Fatalf("EnsureVoice = (%v,%v), want (true,nil)", ok, err)
	}
	if len(sawAuth) > 0 {
		t.Errorf("qwen3 lane is keyless (D2) but sent Authorization on %v", sawAuth)
	}
}
