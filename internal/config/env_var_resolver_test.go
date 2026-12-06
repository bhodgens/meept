package config

import (
	"os"
	"strings"
	"testing"
)

// stubEnvResolver is a test EnvVarResolver standing in for the daemon's
// env-script resolver (*llm.envScriptResolver satisfies the interface
// structurally; the config package cannot import llm to reference it).
type stubEnvResolver struct {
	vals map[string]string
	// asked records every variable consulted, for precedence pins.
	asked []string
}

func (s *stubEnvResolver) Resolve(varName string) (string, bool) {
	s.asked = append(s.asked, varName)
	v, ok := s.vals[varName]
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

// withResolver installs r for the test and restores the nil (legacy)
// state on cleanup, so other tests keep the env-only default.
func withResolver(t *testing.T, r EnvVarResolver) {
	t.Helper()
	SetEnvVarResolver(r)
	t.Cleanup(func() { SetEnvVarResolver(nil) })
}

// TestExpandEnvVarsResolverFallback pins the daemon-boot seam: with a
// resolver installed, a variable absent from the process environment
// resolves through the fallback (the empty AGNRES_API_KEY 401 class,
// 2026-12-02 callbrief failure).
func TestExpandEnvVarsResolverFallback(t *testing.T) {
	os.Unsetenv("SCRIPT_ONLY_VAR")
	r := &stubEnvResolver{vals: map[string]string{"SCRIPT_ONLY_VAR": "from-script"}}
	withResolver(t, r)

	got := expandEnvVars("key=${SCRIPT_ONLY_VAR}")
	if got != "key=from-script" {
		t.Errorf("expandEnvVars with resolver = %q, want %q", got, "key=from-script")
	}
	if len(r.asked) != 1 || r.asked[0] != "SCRIPT_ONLY_VAR" {
		t.Errorf("resolver asked %v, want exactly [SCRIPT_ONLY_VAR]", r.asked)
	}
}

// TestExpandEnvVarsEnvWinsOverResolver pins the precedence: the process
// environment wins; the resolver is consulted only when the var is unset.
func TestExpandEnvVarsEnvWinsOverResolver(t *testing.T) {
	os.Setenv("BOTH_VAR", "from-env")
	defer os.Unsetenv("BOTH_VAR")
	r := &stubEnvResolver{vals: map[string]string{"BOTH_VAR": "from-script"}}
	withResolver(t, r)

	got := expandEnvVars("${BOTH_VAR}")
	if got != "from-env" {
		t.Errorf("expandEnvVars = %q, want env value %q", got, "from-env")
	}
	for _, asked := range r.asked {
		if asked == "BOTH_VAR" {
			t.Error("resolver consulted for a variable the process env provides")
		}
	}
}

// TestExpandEnvVarsResolverMissKeepsLegacy pins the miss path: a resolver
// that does not know the variable behaves exactly like the legacy
// unset-env flow — ${VAR:-default} falls back to the default, a bare
// ${VAR} expands empty WITH the existing undefined-var warning.
func TestExpandEnvVarsResolverMissKeepsLegacy(t *testing.T) {
	os.Unsetenv("MISS_VAR")
	r := &stubEnvResolver{vals: map[string]string{}} // knows nothing
	withResolver(t, r)

	if got := expandEnvVars("${MISS_VAR:-fallback}"); got != "fallback" {
		t.Errorf("default fallback = %q, want %q", got, "fallback")
	}
	got, err := ExpandEnvVars("${MISS_VAR}")
	if err != nil {
		t.Fatalf("unexpected cycle error: %v", err)
	}
	if got != "" {
		t.Errorf("bare unset var = %q, want empty", got)
	}
	if len(r.asked) != 2 {
		t.Errorf("resolver asked %d times, want 2 (once per expansion)", len(r.asked))
	}
}

// TestExpandEnvVarsNilResolverLegacy pins the nil seam: no resolver
// installed (the default for tests and non-daemon callers) keeps the
// pure-env behavior byte-identical — the pre-seam contract.
func TestExpandEnvVarsNilResolverLegacy(t *testing.T) {
	os.Setenv("NIL_SEAM_VAR", "env-only")
	defer os.Unsetenv("NIL_SEAM_VAR")

	if got := expandEnvVars("${NIL_SEAM_VAR}"); got != "env-only" {
		t.Errorf("nil-resolver expansion = %q, want %q", got, "env-only")
	}
	if got := expandEnvVars("${NIL_SEAM_ABSENT}"); got != "" {
		t.Errorf("nil-resolver absent var = %q, want empty", got)
	}
}

// TestSetEnvVarResolverRoundTrip pins the setter itself.
func TestSetEnvVarResolverRoundTrip(t *testing.T) {
	if envVarResolver != nil {
		t.Fatalf("pre-test resolver state = %v, want nil", envVarResolver)
	}
	r := &stubEnvResolver{vals: map[string]string{}}
	SetEnvVarResolver(r)
	if envVarResolver != EnvVarResolver(r) {
		t.Error("SetEnvVarResolver did not install the resolver")
	}
	SetEnvVarResolver(nil)
	if envVarResolver != nil {
		t.Error("SetEnvVarResolver(nil) did not clear the resolver")
	}
	_ = strings.TrimSpace("") // keep strings imported if assertions change
}
