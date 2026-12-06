package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// anthropicStreamingRefusalBodyClient builds a bare AnthropicClient pointed
// at srv with the fast failure policy (the 500 subtest exercises the
// retryable lane without sleeping out the real backoff).
func anthropicStreamingRefusalBodyClient(srv *httptest.Server) *AnthropicClient {
	c := NewAnthropicClient(&ModelConfig{
		ProviderID: "anthropic-test",
		BaseURL:    srv.URL,
		ModelID:    "claude-test",
		MaxTokens:  128,
		APIKey:     "test-key",
	}, WithAnthropicLogger(discardLogger()))
	c.SetFailurePolicyConfig(fastFailurePolicyCfg)
	return c
}

// TestAnthropicStreaming_RefusalErrorBodySurfacesRefusalError pins the
// anthropic streaming-side DetectRefusalFromBody scan (#229 close
// follow-up): a marker-bearing non-200 error body on doStreamingRequest is
// a *RefusalError, not a bare APIError — mirroring the non-streaming twin
// at doRequest (errors_refusal_client_test.go covers that lane;
// anthropic_streaming_refusal_test.go covers the F14 stop_reason lane).
func TestAnthropicStreaming_RefusalErrorBodySurfacesRefusalError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"Our safeguards flagged this message and it cannot be processed."}}`))
	}))
	defer srv.Close()

	_, err := anthropicStreamingRefusalBodyClient(srv).ChatWithProgress(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "hi"}}, nil)
	if err == nil {
		t.Fatal("anthropic streaming chat on a refusal-marker 403 = success, want RefusalError")
	}
	var refusalErr *RefusalError
	if !errors.As(err, &refusalErr) {
		t.Fatalf("err = %T (%v), want *RefusalError", err, err)
	}
	if refusalErr.Source != "error_body" {
		t.Errorf("Source = %q, want error_body", refusalErr.Source)
	}
	if refusalErr.ProviderID != "anthropic-test" || refusalErr.ModelID != "claude-test" {
		t.Errorf("Provider/Model = %q/%q, want anthropic-test/claude-test", refusalErr.ProviderID, refusalErr.ModelID)
	}
	// 403 is not a retryable anthropic status, so the short-retry loop
	// must surface after exactly one dispatch.
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("server hits = %d, want 1", got)
	}
}

// TestAnthropicStreaming_Plain500StillAPIError pins strictness on the
// anthropic streaming lane: a marker-free 500 stays a bare retryable
// *APIError.
func TestAnthropicStreaming_Plain500StillAPIError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"overloaded"}}`))
	}))
	defer srv.Close()

	_, err := anthropicStreamingRefusalBodyClient(srv).ChatWithProgress(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "hi"}}, nil)
	if err == nil {
		t.Fatal("anthropic streaming chat on a plain 500 = success, want APIError")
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
