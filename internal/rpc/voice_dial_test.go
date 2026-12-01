package rpc

// voice_dial_test.go - handler tests for the voice.dial RPC surface
// (issue #208). Seam-based like voice_local_test.go: every test drives a
// fake seam set, no voice-package types (the rpc -> voice edge would
// close the voice -> activity -> rpc import cycle).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestVoiceDialOK(t *testing.T) {
	var got []string
	h := NewVoiceDialHandler(VoiceDialSeams{
		Dial: func(_ context.Context, employeeID, target, requestID string) (string, error) {
			got = append(got, employeeID+"|"+target+"|"+requestID)
			return "cc-dial-1", nil
		},
		EmployeeExists: func(_ context.Context, _ string) (bool, error) { return true, nil },
	})
	raw, err := json.Marshal(map[string]any{
		"employee_id": "eve", "target": "+15551234567", "request_id": "req-1",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	res, err := h.handleDial(context.Background(), raw)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	out, ok := res.(VoiceDialResult)
	if !ok || out.CallControlID != "cc-dial-1" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(got) != 1 || got[0] != "eve|+15551234567|req-1" {
		t.Fatalf("seam args mismatch: %v", got)
	}
	// Wire shape: {call_control_id}.
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"call_control_id":"cc-dial-1"}` {
		t.Fatalf("unexpected json: %s", b)
	}
}

func TestVoiceDialOptionalRequestID(t *testing.T) {
	// request_id absent reaches the seam empty; the daemon seam (not the
	// handler) generates the idempotency key, same posture as the
	// voice_call tool.
	var sawReq string
	f := false
	h := NewVoiceDialHandler(VoiceDialSeams{
		Dial: func(_ context.Context, _, _, requestID string) (string, error) {
			sawReq = requestID
			f = true
			return "cc-x", nil
		},
	})
	_, err := h.handleDial(context.Background(),
		[]byte(`{"employee_id":"eve","target":"+15551234567"}`))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if !f || sawReq != "" {
		t.Fatalf("seam saw request_id %q (want empty pass-through)", sawReq)
	}
}

func TestVoiceDialDisabled(t *testing.T) {
	// nil seams = unwired dialer: the named disabled refusal, and the
	// refusal fires BEFORE parsing or any employee gate (zero side
	// effects).
	h := NewVoiceDialHandler(VoiceDialSeams{})
	_, err := h.handleDial(context.Background(),
		[]byte(`{"employee_id":"eve","target":"+15551234567"}`))
	if !errors.Is(err, ErrVoiceDialDisabled) {
		t.Fatalf("want ErrVoiceDialDisabled, got %v", err)
	}
	// Malformed params must not panic past the disabled gate.
	_, err = h.handleDial(context.Background(), []byte(`{`))
	if !errors.Is(err, ErrVoiceDialDisabled) {
		t.Fatalf("want ErrVoiceDialDisabled on bad params, got %v", err)
	}
}

func TestVoiceDialRefusals(t *testing.T) {
	dialed := 0
	seamErr := errors.New("voice: phone leg disabled (no telnyx_api_key); outbound dial refused")
	base := func() *VoiceDialHandler {
		return NewVoiceDialHandler(VoiceDialSeams{
			Dial: func(_ context.Context, _, _, _ string) (string, error) {
				dialed++
				return "", seamErr
			},
			EmployeeExists: func(_ context.Context, id string) (bool, error) {
				return id == "eve", nil
			},
		})
	}
	cases := []struct {
		name  string
		raw   string
		want  error
		check func(*testing.T, error)
	}{
		{"empty employee", `{"target":"+15551234567"}`, ErrVoiceDialUnknownEmployee, nil},
		{"unknown employee", `{"employee_id":"ghost","target":"+15551234567"}`, ErrVoiceDialUnknownEmployee, nil},
		{"empty target", `{"employee_id":"eve"}`, ErrVoiceDialTargetRequired, nil},
		{"bad json", `{oops}`, nil, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "invalid parameters") {
				t.Fatalf("want invalid-parameters refusal, got %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dialed = 0
			_, err := base().handleDial(context.Background(), []byte(tc.raw))
			if err == nil {
				t.Fatalf("want refusal, got nil")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
			if tc.check != nil {
				tc.check(t, err)
			}
			if dialed != 0 {
				t.Fatalf("dial seam called %d time(s) on a refusal; want 0 (zero side effects)", dialed)
			}
		})
	}
}

func TestVoiceDialSeamErrorPassesThrough(t *testing.T) {
	// A seam refusal (policy lives in voice.Dialer.Dial) surfaces wrapped,
	// never rewritten: the original cause stays in the message chain.
	cause := errors.New("voice: target number not in voice.allowed_numbers")
	h := NewVoiceDialHandler(VoiceDialSeams{
		Dial: func(_ context.Context, _, _, _ string) (string, error) {
			return "", cause
		},
	})
	_, err := h.handleDial(context.Background(),
		[]byte(`{"employee_id":"eve","target":"+15550001111"}`))
	if !errors.Is(err, cause) {
		t.Fatalf("want wrapped cause, got %v", err)
	}
	if !strings.Contains(err.Error(), "voice.dial:") {
		t.Fatalf("want method-prefixed wrap, got %v", err)
	}
}

func TestVoiceDialEmployeeLookupError(t *testing.T) {
	h := NewVoiceDialHandler(VoiceDialSeams{
		Dial: func(_ context.Context, _, _, _ string) (string, error) { return "cc", nil },
		EmployeeExists: func(_ context.Context, _ string) (bool, error) {
			return false, errors.New("store down")
		},
	})
	_, err := h.handleDial(context.Background(),
		[]byte(`{"employee_id":"eve","target":"+15551234567"}`))
	if err == nil || !strings.Contains(err.Error(), "employee lookup") {
		t.Fatalf("want employee-lookup failure, got %v", err)
	}
}

func TestVoiceDialRegister(t *testing.T) {
	// Always-registers posture: zero seams still answer with the named
	// refusal over the server, never "method not found".
	h := NewVoiceDialHandler(VoiceDialSeams{})
	s := New(&Config{}, nil, nil)
	h.RegisterVoiceDialMethods(s)
	if _, err := s.CallMethod(context.Background(), "voice.dial",
		[]byte(`{"employee_id":"eve","target":"+15551234567"}`)); err == nil {
		t.Fatalf("voice.dial: want disabled refusal over the server, got nil")
	} else if !strings.Contains(err.Error(), ErrVoiceDialDisabled.Error()) {
		t.Fatalf("voice.dial: want named refusal, got %v", err)
	}
	// Registered method with a live seam answers.
	h2 := NewVoiceDialHandler(VoiceDialSeams{
		Dial: func(_ context.Context, _, _, _ string) (string, error) { return "cc-r", nil },
	})
	s2 := New(&Config{}, nil, nil)
	h2.RegisterVoiceDialMethods(s2)
	res, err := s2.CallMethod(context.Background(), "voice.dial",
		[]byte(`{"employee_id":"eve","target":"+15551234567"}`))
	if err != nil {
		t.Fatalf("voice.dial not callable: %v", err)
	}
	if got, ok := res.(VoiceDialResult); !ok || got.CallControlID != "cc-r" {
		t.Fatalf("unexpected result payload: %#v", res)
	}
}
