package config

import (
	"strings"
	"testing"
)

// TestSessionsAutoProjectDefaults pins the opt-in posture: DefaultConfig
// ships auto_project "off" and an empty root (the boot wiring resolves the
// daemon-home auto-projects default at runtime so MEEPT_HOME redirects
// apply — never at DefaultConfig time).
func TestSessionsAutoProjectDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Session.AutoProject != "off" {
		t.Errorf("Default sessions.auto_project = %q, want \"off\" (opt-in until proven)", cfg.Session.AutoProject)
	}
	if cfg.Session.AutoProjectRoot != "" {
		t.Errorf("Default sessions.auto_project_root = %q, want empty (boot resolves the daemon-home default)", cfg.Session.AutoProjectRoot)
	}
}

// TestValidateSessionsAutoProject_Table: the enum accepts off/on and the
// load-boundary normalizer maps "" -> "off"; anything else is a named load
// error (ValidateVoiceOmni posture).
func TestValidateSessionsAutoProject_Table(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{"off valid", "off", false},
		{"on valid", "on", false},
		{"empty valid (normalized)", "", false},
		{"typo rejected", "enabled", true},
		{"yes rejected", "yes", true},
		{"true rejected", "true", true},
		{"ON rejected (case-sensitive enum)", "ON", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := SessionConfig{AutoProject: tt.mode}
			NormalizeSessionsAutoProject(&s)
			err := ValidateSessionsAutoProject(&s)
			if tt.wantErr && err == nil {
				t.Errorf("ValidateSessionsAutoProject(%q) = nil, want error", tt.mode)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateSessionsAutoProject(%q) = %v, want nil", tt.mode, err)
			}
			if !tt.wantErr && s.AutoProject == "" {
				t.Errorf("normalizer left mode empty, want \"off\"")
			}
			if !tt.wantErr && s.AutoProject != "off" && s.AutoProject != "on" {
				t.Errorf("normalized mode = %q, want off|on", s.AutoProject)
			}
		})
	}
}

// TestNormalizeSessionsAutoProjectEmptyBecomesOff pins the explicit-""
// loadable contract: a config with `auto_project: ""` normalizes to "off".
func TestNormalizeSessionsAutoProjectEmptyBecomesOff(t *testing.T) {
	s := SessionConfig{AutoProject: "", AutoProjectRoot: "~/x"}
	NormalizeSessionsAutoProject(&s)
	if s.AutoProject != "off" {
		t.Errorf("normalize(\"\") = %q, want \"off\"", s.AutoProject)
	}
	if s.AutoProjectRoot != "~/x" {
		t.Errorf("normalize clobbered root: %q, want untouched", s.AutoProjectRoot)
	}
}

// TestValidateSessionsAutoProjectErrorMessage pins the error naming the
// offending key so the operator can fix the exact field.
func TestValidateSessionsAutoProjectErrorMessage(t *testing.T) {
	s := SessionConfig{AutoProject: "maybe"}
	err := ValidateSessionsAutoProject(&s)
	if err == nil {
		t.Fatal("want error for \"maybe\"")
	}
	if !strings.Contains(err.Error(), "sessions.auto_project") {
		t.Errorf("error %v does not name sessions.auto_project", err)
	}
}
