// Bughunt 2026-11-30 F-swap-completion pins (W2 + W3), through the REAL
// production paths:
//
//	W2 - the swap completion feed is a REQUEST-LIFECYCLE event: every
//	     Chat / ChatWithProgress / ChatWithDeltaCallback return (success,
//	     refusal, quota, overflow, ctx cancel, fatal) fires it exactly
//	     once via the deferred seam. Pins:
//	       (a) a refusal-error request fires completion exactly once
//	           (red-proof: the success-only shape fires ZERO on this
//	           path);
//	       (b) ctx-cancel mid-stream fires exactly once (no double-fire);
//	       (c) success still fires exactly once;
//	       (d) ChatWithProgress refusal fires exactly once;
//	       (e) a quota (*QuotaResetError) request fires exactly once;
//	       (f) the feed identity (providerID/model/baseURL) matches the
//	           dispatch feed's for the same request.
//	W3 - the context-warm does not perturb the swap idle driver: the
//	     DISPATCH feed does not fire on the warm path (suppressed at the
//	     buildChatRequest feed site via chatOptions.noWarmSwapFeed), so
//	     warm-only traffic never arms a dispatch-only baseline. Pin goes
//	     through the REAL RuntimeManager idle driver: after a warm
//	     against a swap-managed model the driver's baseline for that
//	     endpoint is NOT earlier than the warm start - no unload POST
//	     ever fires for warm-only traffic. Red-proof: with the
//	     suppression reverted, the warm dispatch arms the driver and the
//	     pin fails (unload POST observed).
//
// All pins drive the exported production seams (NewClient +
// SetSwapCompletionFeed / SetSwapDispatchFeed, Chat / ChatWithProgress /
// ChatWithDeltaCallback / Warm, RuntimeManager.ObserveSwapDispatch /
// ObserveSwapCompletion / SwapDispatchTTL) against an httptest server - the
// same shape the daemon wiring (internal/daemon/components.go) installs.

package llm_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// swapFeedRecord captures one feed observation with its identity tuple.
type swapFeedRecord struct {
	providerID string
	sessionID  string
	taskID     string
	modelID    string
	baseURL    string
}

// swapFeedRecorder is a thread-safe feed callback sink.
type swapFeedRecorder struct {
	mu    sync.Mutex
	fires []swapFeedRecord
}

func (r *swapFeedRecorder) record(providerID, sessionID, taskID, modelID, baseURL string) {
	r.mu.Lock()
	r.fires = append(r.fires, swapFeedRecord{providerID, sessionID, taskID, modelID, baseURL})
	r.mu.Unlock()
}

func (r *swapFeedRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.fires)
}

func (r *swapFeedRecorder) all() []swapFeedRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]swapFeedRecord(nil), r.fires...)
}

// feedStubServer is the swap-provider double: 200 chat-completions JSON by
// default, or the configured refusal / quota / streaming body per mode.
type feedStubServer struct {
	srv *httptest.Server
	mu  sync.Mutex
	// mode: "", "refusal", "quota", "stream". Set BEFORE the request.
	mode string
}

func newFeedStubServer(t *testing.T) *feedStubServer {
	t.Helper()
	s := &feedStubServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		mode := s.mode
		s.mu.Unlock()
		switch mode {
		case "refusal":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"safeguards flagged this request","type":"invalid_request_error"}}`))
			return
		case "quota":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"quota exceeded, resets at 2026-12-02T00:00:00Z","type":"quota_error","code":"quota_exceeded"}}`))
			return
		case "stream":
			w.Header().Set("Content-Type", "text/event-stream")
			f, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n"))
			if f != nil {
				f.Flush()
			}
			// Block until the request ctx dies (the test's cancel): the
			// ctx-cancel mid-stream shape. The handler then hard-closes
			// the connection (ErrAbortHandler).
			<-r.Context().Done()
			panic(http.ErrAbortHandler)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-ok","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		}
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *feedStubServer) setMode(mode string) {
	s.mu.Lock()
	s.mode = mode
	s.mu.Unlock()
}

// newFeedClient builds a bare *Client over the stub with BOTH swap feeds
// wired, exactly as the daemon's single-client fallback does
// (internal/daemon/components.go LLMClient.SetSwapDispatchFeed /
// SetSwapCompletionFeed).
func newFeedClient(t *testing.T, s *feedStubServer, dispatch, completion *swapFeedRecorder) *llm.Client {
	t.Helper()
	cfg := &llm.ModelConfig{
		ProviderID: "local-swap",
		ModelID:    "model-a",
		BaseURL:    s.srv.URL + "/v1",
		MaxTokens:  64,
	}
	c := llm.NewClient(cfg)
	c.SetSwapDispatchFeed(func(pid, sid, tid, mid, burl string) {
		dispatch.record(pid, sid, tid, mid, burl)
	})
	c.SetSwapCompletionFeed(func(pid, sid, tid, mid, burl string) {
		completion.record(pid, sid, tid, mid, burl)
	})
	return c
}

// assertExactlyOneCompletion pins the exactly-once contract with the
// observed identity in the failure message.
func assertExactlyOneCompletion(t *testing.T, name string, completion *swapFeedRecorder) {
	t.Helper()
	if got := completion.count(); got != 1 {
		t.Fatalf("%s: completion feed fired %d time(s) (%+v); want exactly 1", name, got, completion.all())
	}
}

// TestSwapCompletionFiresOnRefusal pins W2(a): a refusal-error request
// returns early through the refusal branch and must still fire the
// completion feed exactly once - the request is DONE producing, so the
// idle baseline must move past dispatch (no unload while the refusal
// retry window is live). RED on the pre-W2 success-only shape: the refusal
// return never reached an inline site and fired ZERO.
func TestSwapCompletionFiresOnRefusal(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)
	s.setMode("refusal")

	_, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}, llm.WithTaskScope("task-ref", "sess-ref"))
	var refusal *llm.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("Chat error = %v, want a *RefusalError (the stub served the refusal shape)", err)
	}
	assertExactlyOneCompletion(t, "refusal", &completion)

	rec := completion.all()[0]
	if rec.modelID != "model-a" || rec.baseURL != s.srv.URL+"/v1" || rec.sessionID != "sess-ref" || rec.taskID != "task-ref" {
		t.Fatalf("refusal completion identity = %+v; want the request's (providerID, sess-ref, task-ref, model-a, %s)", rec, s.srv.URL+"/v1")
	}
	if dispatch.count() != 1 {
		t.Fatalf("dispatch feed fired %d time(s) on the refusal request; want 1", dispatch.count())
	}
}

// TestSwapCompletionFiresOnCtxCancelMidStream pins W2(b): a ctx-cancel
// mid-stream fires the completion feed EXACTLY once - the entry-point
// defer owns the fire, so there is no double-fire with any residual
// streaming-lane site. RED on the pre-W2 shape: the mid-stream abort hit
// the default branch and never fired.
func TestSwapCompletionFiresOnCtxCancelMidStream(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)
	s.setMode("stream")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// Cancel right after the stub streams its first delta (the stub
		// blocks on streamKill-free path until the handler panics on
		// ctx death; canceling the request ctx forces the abort).
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	_, err := c.ChatWithDeltaCallback(ctx, []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}},
		func(string) error { return nil })
	cancel()
	if err == nil {
		t.Fatal("ctx-cancel mid-stream returned nil; want an error (the stream aborted)")
	}
	assertExactlyOneCompletion(t, "ctx-cancel mid-stream", &completion)
}

// TestSwapCompletionSuccessStillExactlyOnce pins W2(c): the success path
// still fires exactly once after the inline sites were replaced by the
// defer (the red shape here is DOUBLE firing: defer + leftover inline
// site would both fire).
func TestSwapCompletionSuccessStillExactlyOnce(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)

	resp, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}, llm.WithTaskScope("task-ok", "sess-ok"))
	if err != nil || resp == nil || resp.Content != "hello" {
		t.Fatalf("Chat failed on the success shape: resp=%v err=%v", resp, err)
	}
	assertExactlyOneCompletion(t, "success", &completion)
	rec := completion.all()[0]
	if rec.modelID != "model-a" || rec.baseURL != s.srv.URL+"/v1" {
		t.Fatalf("success completion identity = %+v; want (model-a, %s)", rec, s.srv.URL+"/v1")
	}
}

// TestSwapCompletionProgressLaneRefusal pins W2(d): the ChatWithProgress
// lane's refusal return fires exactly once (the second OpenAI loop).
func TestSwapCompletionProgressLaneRefusal(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)
	s.setMode("refusal")

	_, err := c.ChatWithProgress(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}, nil, llm.WithTaskScope("task-p", "sess-p"))
	var refusal *llm.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("ChatWithProgress error = %v, want a *RefusalError", err)
	}
	assertExactlyOneCompletion(t, "progress-refusal", &completion)
}

// TestSwapCompletionFiresOnQuota pins W2(e): a *QuotaResetError early-exit
// fires exactly once.
func TestSwapCompletionFiresOnQuota(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)
	s.setMode("quota")

	_, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}})
	if err == nil {
		t.Fatal("quota-shaped stub returned nil error; want a quota-class error")
	}
	if !llm.IsQuotaResetError(err) && !strings.Contains(err.Error(), "quota") {
		t.Fatalf("quota stub produced %v; want a quota-classified error", err)
	}
	assertExactlyOneCompletion(t, "quota", &completion)
}

// TestSwapCompletionIdentityMatchesDispatch pins W2(f): for the same
// request the completion feed carries the SAME (providerID, sessionID,
// taskID, modelID, baseURL) identity the dispatch feed carried.
func TestSwapCompletionIdentityMatchesDispatch(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)

	if _, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}, llm.WithTaskScope("task-id", "sess-id")); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	d, comp := dispatch.all(), completion.all()
	if len(d) != 1 || len(comp) != 1 {
		t.Fatalf("dispatch=%d completion=%d fires; want 1 each (%+v | %+v)", len(d), len(comp), d, comp)
	}
	if d[0] != comp[0] {
		t.Fatalf("completion identity %+v != dispatch identity %+v; the feeds must carry the same tuple", comp[0], d[0])
	}
}

// TestWarmDoesNotArmSwapIdleDriver pins W3 through the REAL idle driver:
// a warm against a registered swap endpoint must not arm a dispatch-only
// baseline - with ttl=2s the pre-W3 warm dispatch would schedule an unload
// POST ~4s in; the pin waits past that window and requires ZERO POSTs
// (the endpoint never becomes idle-eligible from warm-only traffic).
// RED on the pre-W3 shape: the warm's buildChatRequest fired the dispatch
// feed, observeSwapDispatch armed the idle state, and the unload fired.
func TestWarmDoesNotArmSwapIdleDriver(t *testing.T) {
	stub := newCompletionSwapStub(t)
	var dispatch swapFeedRecorder
	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerCompletionSwapRuntime(t, mgr, endpointKey, stub.srv.URL, 2) // ttl 2s

	cfg := &llm.ModelConfig{
		ProviderID: "swap-completion-provider",
		ModelID:    "model-a",
		BaseURL:    stub.srv.URL + "/v1",
		MaxTokens:  64,
	}
	c := llm.NewClient(cfg)
	c.SetSwapDispatchFeed(func(_, sid, tid, mid, burl string) {
		mgr.ObserveSwapDispatch(sid, tid, mid, burl)
		dispatch.record(cfg.ProviderID, sid, tid, mid, burl)
	})

	// The REAL warm lane: fire-and-forget over the production transport
	// path (the stub answers 200). The warm completes quickly.
	if err := c.Warm(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "warm me"}}, llm.WithTaskScope("task-warm", "sess-warm")); err != nil {
		t.Fatalf("Warm: %v", err)
	}
	// Give the warm goroutine its full lane lifetime: the fire-and-forget
	// request must have RUN (red shape needs the dispatch to have fired)
	// before the idle window is judged.
	time.Sleep(1500 * time.Millisecond)

	if dispatch.count() != 0 {
		t.Fatalf("warm dispatch feed fired %d time(s) (%+v); want 0 - the warm must not arm the idle driver", dispatch.count(), dispatch.all())
	}

	// Past the pre-W3 unload moment (dispatch + ttl 2s + grace 2s = ~3.5s
	// from warm start, plus ticker margin): zero unload POSTs is the pin.
	time.Sleep(3500 * time.Millisecond)
	if got := stub.unloadCount(); got != 0 {
		t.Fatalf("warm-only traffic produced %d unload POST(s) (%v | %v); want 0 - the idle driver must never schedule an unload for a never-requested model", got, stub.unloadPaths(), stub.unloadLog())
	}
}

// TestWarmDispatchFeedSuppressedClientLevel pins the suppression at the
// client feed seam directly (W3, unit-shape twin): with both feeds wired
// and a REAL warm dispatched, the dispatch recorder stays empty (a real
// Chat in the same client still fires both).
func TestWarmDispatchFeedSuppressedClientLevel(t *testing.T) {
	s := newFeedStubServer(t)
	var dispatch, completion swapFeedRecorder
	c := newFeedClient(t, s, &dispatch, &completion)

	if err := c.Warm(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "warm"}}); err != nil {
		t.Fatalf("Warm: %v", err)
	}
	// Wait out the fire-and-forget lane (its ceiling-wrapped request
	// against the stub completes in milliseconds; 500ms is generous).
	time.Sleep(500 * time.Millisecond)
	if dispatch.count() != 0 {
		t.Fatalf("warm fired the DISPATCH feed %d time(s) (%+v); want 0 (noWarmSwapFeed suppression)", dispatch.count(), dispatch.all())
	}
	if completion.count() != 0 {
		t.Fatalf("warm fired the COMPLETION feed %d time(s); want 0 (a warm never returns through a chat entry point)", completion.count())
	}

	// The real turn path stays fully observed: one dispatch + one
	// completion for a real Chat.
	if _, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if dispatch.count() != 1 || completion.count() != 1 {
		t.Fatalf("post-warm real turn: dispatch=%d completion=%d; want 1/1 - suppression must be warm-scoped only", dispatch.count(), completion.count())
	}
}
