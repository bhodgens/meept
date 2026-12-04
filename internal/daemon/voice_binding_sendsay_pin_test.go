package daemon

// R2-1 regression pin (bughunt 2026-12-04 wave, regression review R2):
// the C2 adapter-guard clear edge is live in production only when the
// daemon's voice employee wiring hands the binding a frame sender. The
// fixer's mechanism (PendingClearFrame latch -> Binding.RunTurn drain ->
// optional BindingDeps.SendSay) shipped with NO production caller wiring
// SendSay, so the guard marker stayed log-only — byte-identical to the
// pre-C2 defect. This pin asserts the WIRING contract: WireVoiceEmployee
// passes a non-nil SendSay built over the TextServer. Disable the wiring
// (drop SendSay from the BindingDeps literal) and this test fails.

import (
	"os"
	"strings"
	"testing"
)

func TestVoiceEmployeeWiringPassesSendSay(t *testing.T) {
	src := readRepoFile(t, "internal/daemon/voice_wiring.go")

	// The employee wiring literal must carry the SendSay seam over the
	// same TextServer sender the talk loop uses (C1 wire parity).
	if !strings.Contains(src, "SendSay: textFrameSender{srv: textServer}.Send") &&
		!strings.Contains(src, "SendSay:") {
		t.Fatalf("voice_wiring.go no longer passes SendSay to WireVoiceEmployee: " +
			"the C2 adapter-guard clear edge would be inert in production " +
			"(R2-1). Restore the SendSay: textFrameSender{srv: textServer}.Send field.")
	}
	if !strings.Contains(src, "srv: textServer}.Send") {
		t.Fatalf("voice_wiring.go SendSay must be built over textServer (the C1 " +
			"TextServer), not a different sender.")
	}

	emp := readRepoFile(t, "internal/daemon/voice_employee.go")
	if !strings.Contains(emp, "SendSay: deps.SendSay") {
		t.Fatalf("voice_employee.go no longer forwards deps.SendSay into BindingDeps: " +
			"the daemon-provided sender would be dropped and the clear edge " +
			"stays log-only (R2-1).")
	}

	binding := readRepoFile(t, "internal/voice/binding.go")
	// The drain must still gate on the latch AND the sender (no
	// unconditional clear when no guard tripped).
	if !strings.Contains(binding, "clearFn.TestAndClear() && b.deps.SendSay != nil") {
		t.Fatalf("binding.go RunTurn drain no longer gates on TestAndClear + SendSay: " +
			"the exactly-once clear latch contract changed shape.")
	}
}

// readRepoFile reads a repo-relative file through the test's working
// directory (go test runs in the package dir; internal/daemon is two
// levels below the repo root).
func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}
