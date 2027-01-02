package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type strictTestBody struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

func TestReadStrictJSON_Modes(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		body       string
		wantOK     bool
		wantStatus int
		wantErrSub string
	}{
		{
			name:       "lenient accepts unknown key",
			mode:       "off",
			body:       `{"text":"t","extra":1}`,
			wantOK:     true,
			wantStatus: http.StatusOK,
		},
		{
			name:       "warn accepts unknown key",
			mode:       "warn",
			body:       `{"text":"t","extra":1}`,
			wantOK:     true,
			wantStatus: http.StatusOK,
		},
		{
			name:       "strict rejects unknown key",
			mode:       "strict",
			body:       `{"text":"t","extra":1}`,
			wantOK:     false,
			wantStatus: http.StatusBadRequest,
			wantErrSub: "unknown fields",
		},
		{
			name:       "malformed body is 400",
			mode:       "off",
			body:       `not json`,
			wantOK:     false,
			wantStatus: http.StatusBadRequest,
			wantErrSub: "invalid request body",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MEEPT_STRICT_DECODE", tc.mode)
			s := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
			req := httptest.NewRequest(http.MethodPost, "/strict-test", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			var dst strictTestBody
			ok := s.readStrictJSON(w, req, &dst, "http.api")
			if ok != tc.wantOK {
				t.Fatalf("readStrictJSON = %v, want %v (status %d body %s)", ok, tc.wantOK, w.Code, w.Body.String())
			}
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantOK {
				if dst.Text != "t" {
					t.Fatalf("decoded Text = %q, want %q", dst.Text, "t")
				}
				return
			}
			if !strings.Contains(w.Body.String(), tc.wantErrSub) {
				t.Fatalf("body = %s, want substring %q", w.Body.String(), tc.wantErrSub)
			}
			var errBody map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			msg := errBody["error"]
			if tc.mode == "strict" && !strings.Contains(msg, "invalid body:") {
				t.Fatalf("strict error = %q, want invalid body: prefix", msg)
			}
		})
	}
}

type capturedHTTPRPC struct {
	method string
	params json.RawMessage
	calls  int
}

func newCapturingServer(cap *capturedHTTPRPC) *Server {
	return &Server{
		rpcCall: func(_ context.Context, method string, params json.RawMessage) (any, error) {
			cap.method = method
			cap.params = append(json.RawMessage(nil), params...)
			cap.calls++
			return map[string]any{"id": "ok"}, nil
		},
	}
}

func TestTypedPin_HTTPBodies_RetainClaim(t *testing.T) {
	t.Setenv("MEEPT_STRICT_DECODE", "")
	cap := &capturedHTTPRPC{}
	s := newCapturingServer(cap)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/memory/claims",
		strings.NewReader(`{"text":"t","premises":["p"],"confidence":0.7}`))
	w := httptest.NewRecorder()
	s.handleEpistemicRetainClaim(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if cap.method != "memory.retainClaim" {
		t.Fatalf("method = %q, want memory.retainClaim", cap.method)
	}
	var params map[string]any
	if err := json.Unmarshal(cap.params, &params); err != nil {
		t.Fatalf("decode forwarded params: %v", err)
	}
	if params["text"] != "t" {
		t.Fatalf("forwarded payload = %s, want key text=t", cap.params)
	}
}

func TestTypedPin_HTTPBodies_RetainDecision(t *testing.T) {
	t.Setenv("MEEPT_STRICT_DECODE", "")
	cap := &capturedHTTPRPC{}
	s := newCapturingServer(cap)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/memory/decisions",
		strings.NewReader(`{"call":"ship it","expected_outcome":"done"}`))
	w := httptest.NewRecorder()
	s.handleEpistemicRetainDecision(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if cap.method != "memory.retainDecision" {
		t.Fatalf("method = %q, want memory.retainDecision", cap.method)
	}
	var params map[string]any
	if err := json.Unmarshal(cap.params, &params); err != nil {
		t.Fatalf("decode forwarded params: %v", err)
	}
	if params["call"] != "ship it" {
		t.Fatalf("forwarded payload = %s, want key call", cap.params)
	}
	if params["expected_outcome"] != "done" {
		t.Fatalf("forwarded payload = %s, want expected_outcome=done", cap.params)
	}
}

func TestTypedPin_HTTPBodies_MarkResolved(t *testing.T) {
	t.Setenv("MEEPT_STRICT_DECODE", "")
	cap := &capturedHTTPRPC{}
	s := newCapturingServer(cap)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/memory/predictions/pred-42/resolve",
		strings.NewReader(`{"outcome":"hit"}`))
	req.SetPathValue("id", "pred-42")
	w := httptest.NewRecorder()
	s.handleEpistemicMarkResolved(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if cap.method != "memory.markResolved" {
		t.Fatalf("method = %q, want memory.markResolved", cap.method)
	}
	var params map[string]any
	if err := json.Unmarshal(cap.params, &params); err != nil {
		t.Fatalf("decode forwarded params: %v", err)
	}
	if params["prediction_id"] != "pred-42" {
		t.Fatalf("forwarded payload = %s, want prediction_id=pred-42", cap.params)
	}
	if params["outcome"] != "hit" {
		t.Fatalf("forwarded payload = %s, want outcome=hit", cap.params)
	}
}

func TestTypedPin_HTTPBodies_StrictRejectsUnknown(t *testing.T) {
	t.Setenv("MEEPT_STRICT_DECODE", "strict")
	cap := &capturedHTTPRPC{}
	s := newCapturingServer(cap)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/memory/claims",
		strings.NewReader(`{"text":"t","extra":1}`))
	w := httptest.NewRecorder()
	s.handleEpistemicRetainClaim(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unknown fields") {
		t.Fatalf("body = %s, want substring unknown fields", w.Body.String())
	}
	if cap.calls != 0 {
		t.Fatalf("rpcCall invoked %d times, want 0 on rejected body", cap.calls)
	}
}
