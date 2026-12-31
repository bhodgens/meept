//go:build e2e

package setupcli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/internal/setup/wizard"
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// TestWizardRender pins the wizard render seam without a TTY:
//   - the exposure screen lists the hosted option "connect to a cloud
//     instance at hosted.meept.dev";
//   - secret changes in the plan summary render as "***" and never echo the
//     value carried on a Secret change;
//   - the credential screen masks a typed api key.
func TestWizardRender(t *testing.T) {
	const secret = "sk-wizard-render-secret"

	exposure := wizard.RenderScreenForTest(wizard.RenderState{
		Screen:  wizard.ScreenExposure,
		Options: setup.Options{Role: setup.RoleLocal},
	})
	if !strings.Contains(exposure, "hosted.meept.dev") {
		t.Fatalf("exposure screen does not mention hosted.meept.dev:\n%s", exposure)
	}
	if !strings.Contains(exposure, "connect to a cloud instance at hosted.meept.dev") {
		t.Fatalf("exposure screen missing the hosted option text:\n%s", exposure)
	}

	plan := &setup.Plan{
		ID: "setup-plan-wizard-render",
		Steps: []setup.Step{{
			ID:     "credential:fake",
			Title:  "store fake credential",
			Kind:   setup.StepKindCredential,
			Action: setup.ActionCreate,
			Changes: []setup.Change{{
				Path:   "credentials.json:fake",
				Old:    "",
				New:    secret,
				Secret: true,
			}},
		}},
	}
	summary := wizard.RenderScreenForTest(wizard.RenderState{
		Screen: wizard.ScreenSummary,
		Options: setup.Options{
			Role:        setup.RoleLocal,
			ModelSource: setup.ModelSourceCloud,
			ProviderID:  "fake",
			ModelID:     "default",
		},
		Plan: plan,
	})
	if strings.Contains(summary, secret) {
		t.Fatalf("plan summary echoed a secret value:\n%s", summary)
	}
	if !strings.Contains(summary, "***") {
		t.Fatalf("plan summary did not render a secret change as ***:\n%s", summary)
	}

	credential := wizard.RenderScreenForTest(wizard.RenderState{
		Screen: wizard.ScreenCredential,
		Options: setup.Options{
			Role:        setup.RoleLocal,
			ModelSource: setup.ModelSourceCloud,
			ProviderID:  "fake",
			ModelID:     "default",
		},
		APIKey: secret,
	})
	if strings.Contains(credential, secret) {
		t.Fatalf("credential screen echoed the typed api key:\n%s", credential)
	}
	if !strings.Contains(credential, "*") {
		t.Fatalf("credential screen did not mask the typed api key:\n%s", credential)
	}

	endpoint := wizard.RenderScreenForTest(wizard.RenderState{
		Screen: wizard.ScreenEndpoint,
		Options: setup.Options{
			Role:        setup.RoleLocal,
			ModelSource: setup.ModelSourceManual,
			ProviderID:  "manual",
			BaseURL:     "http://127.0.0.1:8080/v1",
			ModelID:     "example-model",
		},
	})
	lowerEndpoint := strings.ToLower(endpoint)
	if !strings.Contains(lowerEndpoint, "base url") {
		t.Fatalf("manual endpoint screen does not mention base url:\n%s", endpoint)
	}
	if !strings.Contains(lowerEndpoint, "model id") {
		t.Fatalf("manual endpoint screen does not mention model id:\n%s", endpoint)
	}
	if !strings.Contains(lowerEndpoint, "openai-compatible") {
		t.Fatalf("manual endpoint screen does not mention the openai-compatible transport:\n%s", endpoint)
	}
	if !strings.Contains(lowerEndpoint, "anthropic-compatible") {
		t.Fatalf("manual endpoint screen does not mention the anthropic-compatible transport:\n%s", endpoint)
	}

	anthropicEndpoint := wizard.RenderScreenForTest(wizard.RenderState{
		Screen: wizard.ScreenEndpoint,
		Options: setup.Options{
			Role:        setup.RoleLocal,
			ModelSource: setup.ModelSourceManual,
			ProviderID:  "manual",
			API:         "anthropic",
			BaseURL:     "http://127.0.0.1:8080/v1",
			ModelID:     "example-model",
		},
	})
	plainAnthropic := ansiEscape.ReplaceAllString(anthropicEndpoint, "")
	if !strings.Contains(plainAnthropic, "> anthropic-compatible") {
		t.Fatalf("manual endpoint screen does not select anthropic-compatible when Options.API=anthropic:\n%s", anthropicEndpoint)
	}
}
