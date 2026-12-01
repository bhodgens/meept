package rpc

// voice_dial.go - the voice.dial RPC surface (issue #208): an externally
// reachable OUTBOUND phone-dial entry point. Before this method the only
// dial trigger was the voice_call tool inside an agent turn (the
// unexported daemon dialForTool seam), unreachable from an external test
// or CLI process.
//
// Like voice.local.* (the house pattern this follows), the handler is
// SEAM-BASED (func fields, not voice types): internal/rpc must not import
// internal/voice - the voice package imports activity, which already
// imports rpc, so a direct edge closes the cycle. The daemon wiring
// adapts *voice.Dialer onto VoiceDialSeams (registerVoiceDialRPC); nil or
// unwired seams register nothing destructive: every call refuses with a
// named error and ZERO side effects (no audit row, no effect reservation,
// no carrier POST). The gate order itself (allowlist + effects
// reservation + audit-before-dial) lives in voice.Dialer.Dial - this
// handler adds NO policy of its own, only the param-shape gates.
//
// Shape:
//
//	voice.dial  req {employee_id, target, request_id?} -> {call_control_id}
//
// request_id is the caller's idempotency key; absent, the daemon seam
// generates one (same posture as the voice_call tool). A retry of the
// same (employee, target, request_id) never rings twice - the effects
// ledger short-circuits it with the reserved result inside Dialer.Dial.
//
// Named refusals: ErrVoiceDialDisabled (no dialer seam wired at all: no
// voice wiring / voice disabled boot), ErrVoiceDialUnknownEmployee (empty
// or unknown employee_id - checked BEFORE the dial seam so a typo never
// dials), ErrVoiceDialTargetRequired (empty target). The phone-leg-off
// refusal ("voice: phone leg disabled (no telnyx_api_key); outbound dial
// refused") and every policy refusal (allowlist, cap, busy, duplicate
// target) ride through from the seam unchanged - errors.Is on the
// voice-side sentinels still works for in-process callers.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Named refusals (issue #208). The seam's own errors (voice.ErrNumber-
// Allowed etc.) pass through wrapped; these cover the pre-seam gates.
var (
	// ErrVoiceDialDisabled: no Dial seam (nil VoiceWiring / degraded
	// boot). The method still registers so clients get the named
	// refusal, never "method not found".
	ErrVoiceDialDisabled = errors.New("voice: outbound dial is disabled")
	// ErrVoiceDialUnknownEmployee covers BOTH an empty employee_id and
	// an id with no employee row: the handler refuses before any side
	// effect either way (same rule as voice.local.open).
	ErrVoiceDialUnknownEmployee = errors.New("voice: unknown employee")
	// ErrVoiceDialTargetRequired: an empty target dials nobody.
	ErrVoiceDialTargetRequired = errors.New("voice: target number is required")
)

// VoiceDialFunc is the daemon-side dial seam: the SAME closure shape the
// voice_call tool uses (builtin.DialerFunc; the daemon adapts
// *voice.Dialer onto it via dialForTool/dialSeam, so the tool path and
// this RPC path share one gate sequence). Result is the reserved
// call_control_id.
type VoiceDialFunc func(ctx context.Context, employeeID, target, requestID string) (callControlID string, err error)

// VoiceDialExistsFunc reports whether employeeID names a real employee
// (the voice.local.open EmployeeExists seam shape).
type VoiceDialExistsFunc func(ctx context.Context, employeeID string) (bool, error)

// VoiceDialSeams carries the daemon-side operations the handler calls.
// ALL fields optional: a nil field degrades THAT call to the named
// refusal (never a panic, never "method not found"). The daemon wiring
// fills Dial from *VoiceWiring.dialSeam and EmployeeExists from the
// employee store; tests fill them with fakes.
type VoiceDialSeams struct {
	// Dial places one outbound call under the frozen C9 gate order
	// (voice.Dialer.Dial). Refusals surface verbatim (allowlist, cap,
	// busy, duplicate target, phone leg off) - never rewritten here.
	Dial VoiceDialFunc
	// EmployeeExists gates the dial BEFORE the seam so a typo'd
	// employee id never reaches audit/effects/carrier. A nil seam skips
	// the gate (no employee store wired - the seam's own gates still
	// apply downstream, matching voiceLocalSeams' posture).
	EmployeeExists VoiceDialExistsFunc
}

// VoiceDialResult is the voice.dial result.
type VoiceDialResult struct {
	CallControlID string `json:"call_control_id"`
}

// VoiceDialHandler serves voice.dial.
type VoiceDialHandler struct {
	seams VoiceDialSeams
}

// NewVoiceDialHandler constructs the handler. The zero VoiceDialSeams
// (all nil) is the disabled posture: every call refuses with
// ErrVoiceDialDisabled.
func NewVoiceDialHandler(seams VoiceDialSeams) *VoiceDialHandler {
	return &VoiceDialHandler{seams: seams}
}

// RegisterVoiceDialMethods registers the method on the server. Always
// registers (even with zero seams) so clients get the named disabled
// error instead of "method not found" - the voice.local.acp posture.
func (h *VoiceDialHandler) RegisterVoiceDialMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("voice.dial", h.handleDial)
}

// handleDial implements voice.dial. Order: seam wired -> parse -> param
// gates (employee non-empty, employee exists, target non-empty) -> dial
// seam. Zero side effects before every named refusal passes (the gate
// sequence INSIDE the seam - audit-before-dial, effects reservation - is
// voice.Dialer.Dial's frozen contract, untouched here).
func (h *VoiceDialHandler) handleDial(ctx context.Context, params json.RawMessage) (any, error) {
	if h.seams.Dial == nil {
		return nil, ErrVoiceDialDisabled
	}
	var req struct {
		EmployeeID string `json:"employee_id"`
		Target     string `json:"target"`
		RequestID  string `json:"request_id"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("voice.dial: invalid parameters: %w", err)
		}
	}
	if req.EmployeeID == "" {
		return nil, fmt.Errorf("%w: employee_id is required", ErrVoiceDialUnknownEmployee)
	}
	if h.seams.EmployeeExists != nil {
		ok, err := h.seams.EmployeeExists(ctx, req.EmployeeID)
		if err != nil {
			return nil, fmt.Errorf("voice.dial: employee lookup: %w", err)
		}
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrVoiceDialUnknownEmployee, req.EmployeeID)
		}
	}
	if req.Target == "" {
		return nil, ErrVoiceDialTargetRequired
	}
	ccid, err := h.seams.Dial(ctx, req.EmployeeID, req.Target, req.RequestID)
	if err != nil {
		// The seam owns every policy refusal; pass it through wrapped
		// so the RPC error text names the cause (errors.Is still walks
		// to the voice sentinels on in-process callers).
		return nil, fmt.Errorf("voice.dial: %w", err)
	}
	return VoiceDialResult{CallControlID: ccid}, nil
}
