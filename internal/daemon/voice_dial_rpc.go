package daemon

// voice_dial_rpc.go - the daemon-side adapter for the voice.dial RPC
// surface (issue #208): an externally reachable OUTBOUND phone-dial
// entry point. The seam IS the voice_call tool's dial path
// (VoiceWiring.dialSeam), so the RPC and the agent-turn tool can never
// drift in gate behavior: voice.Dialer.Dial owns allowlist + effects
// reservation + audit-before-dial + the CP7 post-gate prewarm dispatch,
// and both surfaces call it unchanged.
//
// Every seam is nil-safe per the repo rule: no voice wiring (Voice ==
// nil) or a phone-leg-degraded boot (nil Dialer inside the seam)
// degrades to a clean named refusal (rpc.ErrVoiceDialDisabled / the
// seam's phone-leg error), never a panic.

import (
	"log/slog"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
)

// voiceDialSeams adapts the wiring's dialer onto the RPC seam set. A nil
// wiring returns zero seams = the handler's disabled posture.
func voiceDialSeams(w *VoiceWiring, mgr *employee.Manager) rpc.VoiceDialSeams {
	if w == nil {
		return rpc.VoiceDialSeams{}
	}
	seams := rpc.VoiceDialSeams{Dial: w.dialSeam()}
	if mgr != nil {
		seams.EmployeeExists = dialEmployeeExists(mgr)
	}
	return seams
}

// registerVoiceDialRPC registers the voice.dial surface on the RPC
// server. Always registers (nil wiring = the named disabled refusal) so
// clients never see "method not found". Pattern: registerVoiceLocalRPC
// (a wiring helper called from daemon New before the listeners serve).
func registerVoiceDialRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	var w *VoiceWiring
	if c != nil {
		w = c.Voice
	}
	seams := voiceDialSeams(w, employeeManagerFor(c))
	handler := rpc.NewVoiceDialHandler(seams)
	handler.RegisterVoiceDialMethods(server)
	if w != nil && w.Dialer != nil {
		logger.Info("voice.dial RPC handler registered")
	} else {
		logger.Info("voice.dial RPC handler registered (phone leg unavailable: dials refuse)")
	}
}
