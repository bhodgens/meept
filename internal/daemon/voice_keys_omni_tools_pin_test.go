package daemon

// voice_keys_omni_tools_pin_test.go — H13 caller wiring (omni wave 2),
// daemon-producer half: resolveOmniLeg stamps omni_tools from the
// EMPLOYEE's constitution-filtered tool set (employeeVisibleTools over
// the omniTools registry — the SAME allowlist the text lane enforces).
// Pins:
//   - admitted leg + allowlist: forbidden tool ABSENT from omni_tools
//     (SEC: a constitution-forbidden tool can never be declared
//     vendor-side), allowed tools carry name/description/schema.
//   - deny-all (declared-empty allowlist): omni_tools nil (toolless).
//   - posture-skipped leg: omni_tools nil (selectors ride admitted
//     legs only, the assertOmniFieldsZero family).
//   - nil definition seam / unresolvable definition: omni_tools nil
//     (fail-soft toolless, never a broader declaration).
// The child-side caller pin (SetToolDecls pre-Connect) lives in
// internal/voicechild/omni_leg_gate_test.go.

import (
	"bytes"
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
)

// omniToolsEmp is a minimal employee resolver double over one fixed
// definition (the stubEmployeeResolver shape).
type omniToolsEmp struct{ emp *employee.Employee }

func (s omniToolsEmp) GetEmployee(context.Context, string) (*employee.Employee, error) {
	return s.emp, nil
}

// newOmniToolsPinWiring arms a hand-wired wiring whose omni seams carry
// the fixture registry + the H13 tool seams, calling resolveOmniLeg
// directly (the newOmniWirePinWiring shape + tools).
func newOmniToolsPinWiring(t *testing.T, vcfg config.VoiceConfig, emp *employee.Employee) *VoiceWiring {
	t.Helper()
	var buf bytes.Buffer
	w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePrivate), vcfg, &buf)
	w.omniSensitiveScanner = omniPostureScanner{}
	w.omniEmployeeDef = omniToolsEmp{emp: emp}
	parent := agent.NewPlaceholderToolRegistry()
	parent.Register(agent.NewMockToolWithParams("allowed_tool", "allowed tool desc",
		llm.FunctionParameters{Type: "object", Properties: map[string]llm.ParameterProperty{
			"q": {Type: "string", Description: "query"},
		}, Required: []string{"q"}},
		func(context.Context, map[string]any) (any, error) { return "ok", nil }))
	parent.Register(agent.NewMockTool("forbidden_tool", "forbidden tool desc",
		func(context.Context, map[string]any) (any, error) { return "no", nil }))
	w.omniTools = parent
	return w
}

func omniToolsEmpAllowed() *employee.Employee {
	return &employee.Employee{
		Constitution: employee.Constitution{
			Purpose: "answer calls",
			Constraints: employee.ConstitutionalConstraints{
				ToolsAllowed:   []string{"allowed_tool"},
				ToolsForbidden: []string{"forbidden_tool"},
			},
		},
	}
}

func omniToolsLegAdmitted(w *VoiceWiring, employeeID string, t *testing.T) keysWire {
	t.Helper()
	var kw keysWire
	w.resolveOmniLeg("cc-omni-tools", employeeID, voice.LegPhone, "what time is it", &kw)
	if kw.OmniVendor == "" {
		t.Fatal("omni leg not admitted — pin vacuous")
	}
	return kw
}

func TestOmniResolveLegToolsAllowlistFilteredPin(t *testing.T) {
	w := newOmniToolsPinWiring(t, config.VoiceConfig{}, omniToolsEmpAllowed())
	kw := omniToolsLegAdmitted(w, "emp", t)
	if len(kw.OmniTools) != 1 {
		t.Fatalf("omni_tools = %d elements (%+v), want 1 (the allowed tool only)", len(kw.OmniTools), kw.OmniTools)
	}
	decl := kw.OmniTools[0]
	if decl.Name != "allowed_tool" || decl.Description != "allowed tool desc" {
		t.Errorf("omni_tools[0] = %s/%s, want allowed_tool/allowed tool desc", decl.Name, decl.Description)
	}
	if decl.ParametersJSONSchema == nil || decl.ParametersJSONSchema["type"] != "object" {
		t.Errorf("omni_tools[0].schema = %v, want the object JSON Schema", decl.ParametersJSONSchema)
	}
	for _, d := range kw.OmniTools {
		if d.Name == "forbidden_tool" {
			t.Fatal("constitution-FORBIDDEN tool declared to the vendor (SEC violation)")
		}
	}
}

func TestOmniResolveLegToolsDenyAllToollessPin(t *testing.T) {
	// A DECLARED-empty allowlist is deny-all (fail closed) — the leg
	// runs toolless, never inheriting the template set.
	emp := &employee.Employee{Constitution: employee.Constitution{
		Purpose:     "answer calls",
		Constraints: employee.ConstitutionalConstraints{ToolsAllowed: []string{}},
	}}
	w := newOmniToolsPinWiring(t, config.VoiceConfig{}, emp)
	kw := omniToolsLegAdmitted(w, "emp", t)
	if len(kw.OmniTools) != 0 {
		t.Fatalf("deny-all employee got %d declared tools; want 0 (declared-empty allowlist = fail closed)", len(kw.OmniTools))
	}
}

func TestOmniResolveLegToolsNoPolicyInheritsFilteredParentPin(t *testing.T) {
	// No tool policy at all (inherit-everything) declares the parent
	// registry's set — the same rule the text lane's clone applies.
	emp := &employee.Employee{Constitution: employee.Constitution{Purpose: "answer calls"}}
	w := newOmniToolsPinWiring(t, config.VoiceConfig{}, emp)
	kw := omniToolsLegAdmitted(w, "emp", t)
	if len(kw.OmniTools) != 2 {
		t.Fatalf("inherit-everything employee got %d tools, want the 2-tool parent set", len(kw.OmniTools))
	}
}

func TestOmniResolveLegToolsPostureSkippedZeroPin(t *testing.T) {
	// The posture-skipped line stays all-zero: omni_tools absent too.
	var buf bytes.Buffer
	w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePublicOnly), config.VoiceConfig{}, &buf)
	w.omniSensitiveScanner = omniPostureScanner{}
	w.omniEmployeeDef = omniToolsEmp{emp: omniToolsEmpAllowed()}
	parent := agent.NewPlaceholderToolRegistry()
	parent.Register(agent.NewMockTool("allowed_tool", "d", func(context.Context, map[string]any) (any, error) { return nil, nil }))
	w.omniTools = parent
	var kw keysWire
	w.resolveOmniLeg("cc-omni-tools", "emp", voice.LegPhone, "my SECRET_MARKER key", &kw)
	if kw.OmniVendor != "" || len(kw.OmniTools) != 0 {
		t.Fatalf("posture-skipped leg carried vendor=%q tools=%d; both must be zero (admitted-legs-only discipline)",
			kw.OmniVendor, len(kw.OmniTools))
	}
}

func TestOmniResolveLegToolsUnresolvableDefinitionToollessPin(t *testing.T) {
	// An unresolvable definition leaves omni_tools nil (fail-soft
	// toolless) and logs one INFO naming the miss — never a broader
	// declaration, never an error.
	var buf bytes.Buffer
	w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePrivate), config.VoiceConfig{}, &buf)
	w.omniSensitiveScanner = omniPostureScanner{}
	w.omniEmployeeDef = omniToolsEmp{emp: nil}
	parent := agent.NewPlaceholderToolRegistry()
	parent.Register(agent.NewMockTool("allowed_tool", "d", func(context.Context, map[string]any) (any, error) { return nil, nil }))
	w.omniTools = parent
	var kw keysWire
	w.resolveOmniLeg("cc-omni-tools", "emp", voice.LegPhone, "what time is it", &kw)
	if kw.OmniVendor == "" {
		t.Fatal("omni leg not admitted — pin vacuous")
	}
	if len(kw.OmniTools) != 0 {
		t.Fatalf("unresolvable definition declared %d tools; want 0 (fail-soft toolless)", len(kw.OmniTools))
	}
	if !bytes.Contains(buf.Bytes(), []byte("omni_leg_tools_unresolved_definition")) {
		t.Fatalf("no INFO omni_leg_tools_unresolved_definition logged:\n%s", buf.String())
	}
}

// Compile-time: the pin's doubles satisfy the seams (the tools import
// guard rides the FilteredToolRegistry shape employeeVisibleTools
// returns through the agent package).
var _ agent.ToolRegistry = (*agent.PlaceholderToolRegistry)(nil)
