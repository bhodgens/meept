package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// refusalMarkerBody is a 503-shaped body carrying a refusal marker: the
// evidence shape the streaming lane used to classify as a bare retryable
// APIError and burn the empty-retry storm on (#229 close follow-up).
const refusalMarkerBody = `{"error":{"message":"Your request has been flagged. Our safeguards flagged this message."}}`

// streamingRefusalTestClient builds a bare Client pointed at srv (the
// streaming lane uses BaseURL directly, mirroring the existing streaming
// tests in errors_refusal_client_test.go) with the fast failure policy so
// the plain-500 retry-lane subtest does not sleep out the real backoff.
func streamingRefusalTestClient(srv *httptest.Server) *Client {
	c := NewClient(&ModelConfig{
		ProviderID: "openai-test",
		BaseURL:    srv.URL,
		ModelID:    "test-model",
		MaxTokens:  128,
	}, WithLogger(discardLogger()))
	c.SetFailurePolicyConfig(fastFailurePolicyCfg)
	return c
}

// streamChat dispatches one streaming turn (the lane under test:
// doStreamRequest via ChatWithDeltaCallback).
func streamChat(t *testing.T, c *Client) error {
	t.Helper()
	_, err := c.ChatWithDeltaCallback(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "hi"}},
		func(string) error { return nil },
	)
	return err
}

// TestClientStreaming_RefusalErrorBodySurfacesRefusalError pins the
// streaming-side DetectRefusalFromBody scan (#229 close follow-up): a
// non-200 body carrying refusal markers on the STREAMING chat path is a
// *RefusalError (errors.As), not a bare APIError — the short-retry loop
// honors NonRetryable and exits immediately instead of re-dispatching.
func TestClientStreaming_RefusalErrorBodySurfacesRefusalError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(refusalMarkerBody))
	}))
	defer srv.Close()

	err := streamChat(t, streamingRefusalTestClient(srv))
	if err == nil {
		t.Fatal("streaming chat on a refusal-marker 503 = success, want RefusalError")
	}
	var refusalErr *RefusalError
	if !errors.As(err, &refusalErr) {
		t.Fatalf("err = %T (%v), want *RefusalError", err, err)
	}
	if refusalErr.Source != "error_body" {
		t.Errorf("Source = %q, want error_body", refusalErr.Source)
	}
	if refusalErr.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("StatusCode = %d, want 503", refusalErr.StatusCode)
	}
	if refusalErr.ProviderID != "openai-test" || refusalErr.ModelID != "test-model" {
		t.Errorf("Provider/Model = %q/%q, want openai-test/test-model", refusalErr.ProviderID, refusalErr.ModelID)
	}
	// NonRetryable means the short-retry loop must have exited after the
	// FIRST dispatch — no retry storm on marker bodies.
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("server hits = %d, want 1 (NonRetryable exits the loop)", got)
	}
}

// TestClientStreaming_Plain500StillAPIError pins strictness: a marker-free
// 500 on the streaming path stays a bare retryable *APIError — the refusal
// scan is conservative and must not reclassify ordinary server errors.
func TestClientStreaming_Plain500StillAPIError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"internal server error"}}`))
	}))
	defer srv.Close()

	err := streamChat(t, streamingRefusalTestClient(srv))
	if err == nil {
		t.Fatal("streaming chat on a plain 500 = success, want APIError")
	}
	var refusalErr *RefusalError
	if errors.As(err, &refusalErr) {
		t.Fatalf("err = %v, want APIError (no refusal classification on marker-free bodies)", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %T (%v), want *APIError", err, err)
	}
	if apiErr.StatusCode != http.StatusInternalServerError {
		t.Errorf("APIError.StatusCode = %d, want 500", apiErr.StatusCode)
	}
}
