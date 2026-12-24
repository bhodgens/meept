package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExpandEnvVars(t *testing.T) {
	os.Setenv("TEST_VAR", "test_value")
	os.Setenv("ANOTHER_VAR", "another")
	defer os.Unsetenv("TEST_VAR")
	defer os.Unsetenv("ANOTHER_VAR")

	tests := []struct {
		input    string
		expected string
	}{
		{"${TEST_VAR}", "test_value"},
		{"$TEST_VAR", "test_value"},
		{"prefix_${TEST_VAR}_suffix", "prefix_test_value_suffix"},
		{"${TEST_VAR}/${ANOTHER_VAR}", "test_value/another"},
		{"${UNDEFINED_VAR}", ""},
		{"no_vars_here", "no_vars_here"},
	}

	for _, tt := range tests {
		result := expandEnvVars(tt.input)
		if result != tt.expected {
			t.Errorf("expandEnvVars(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

func TestExpandEnvVarsCycle(t *testing.T) {
	os.Setenv("CYCLE_A", "${CYCLE_B}")
	os.Setenv("CYCLE_B", "${CYCLE_A}")
	defer os.Unsetenv("CYCLE_A")
	defer os.Unsetenv("CYCLE_B")

	_, err := ExpandEnvVars("${CYCLE_A}")
	if err == nil {
		t.Fatal("expected EnvVarCycleError, got nil")
	}
	if !errors.Is(err, EnvVarCycleError{}) {
		t.Errorf("expected EnvVarCycleError, got %T: %v", err, err)
	}
}

// TestExpandEnvVarsDefaults pins the ${VAR:-default} shell-style default
// syntax (mirrors the internal/llm/providers.go expander): a set var wins
// over the default, an unset OR empty var falls back to the default, and a
// default containing a nested $REF expands via the multi-pass loop.
func TestExpandEnvVarsDefaults(t *testing.T) {
	os.Setenv("DEF_SET_VAR", "real")
	os.Setenv("DEF_EMPTY_VAR", "")
	os.Setenv("DEF_HOME_BASE", "/home/nested")
	defer os.Unsetenv("DEF_SET_VAR")
	defer os.Unsetenv("DEF_EMPTY_VAR")
	defer os.Unsetenv("DEF_HOME_BASE")
	os.Unsetenv("DEF_UNSET_VAR")

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"set var wins over default", "${DEF_SET_VAR:-fallback}", "real"},
		{"unset var uses default", "${DEF_UNSET_VAR:-fallback}", "fallback"},
		{"empty var uses default", "${DEF_EMPTY_VAR:-fallback}", "fallback"},
		{
			"nested ref in default expands via multi-pass loop",
			"${DEF_UNSET_VAR:-$DEF_HOME_BASE/models}",
			"/home/nested/models",
		},
		{
			"empty default for unset var",
			"${DEF_UNSET_VAR:-}",
			"",
		},
		{
			"default with braces in surrounding text",
			"prefix/${DEF_UNSET_VAR:-fb}/suffix",
			"prefix/fb/suffix",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExpandEnvVars(tt.input)
			if err != nil {
				t.Fatalf("ExpandEnvVars(%q) returned error: %v", tt.input, err)
			}
			if result != tt.expected {
				t.Errorf("ExpandEnvVars(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

// TestExpandEnvVarsLegacyBracedPassthrough pins the legacy braced-ANYTHING
// branch: placeholders like ${MODEL_PATH} and ${session_id} are not valid
// shell-name-with-default refs, must still match the pattern, go through
// LookupEnv, and substitute empty when undefined (the runtime MODEL_PATH
// substitution happens elsewhere, so load-time expansion to "" is the
// contract here).
func TestExpandEnvVarsLegacyBracedPassthrough(t *testing.T) {
	os.Unsetenv("MODEL_PATH")
	os.Unsetenv("session_id")

	tests := []struct {
		input    string
		expected string
	}{
		{"${MODEL_PATH}", ""},
		{"${session_id}", ""},
		{"hdr:${session_id}", "hdr:"},
		{"${MODEL_PATH}/model.gguf", "/model.gguf"},
	}

	for _, tt := range tests {
		result, err := ExpandEnvVars(tt.input)
		if err != nil {
			t.Fatalf("ExpandEnvVars(%q) returned error: %v", tt.input, err)
		}
		if result != tt.expected {
			t.Errorf("ExpandEnvVars(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

// TestExpandEnvVarsPlainDollarUnchanged pins that the plain $VAR form keeps
// its historical behavior alongside the new default syntax.
func TestExpandEnvVarsPlainDollarUnchanged(t *testing.T) {
	os.Setenv("PLAIN_VAR", "plain_value")
	defer os.Unsetenv("PLAIN_VAR")
	os.Unsetenv("PLAIN_UNDEFINED")

	tests := []struct {
		input    string
		expected string
	}{
		{"$PLAIN_VAR", "plain_value"},
		{"$PLAIN_VAR/tail", "plain_value/tail"},
		{"$PLAIN_UNDEFINED", ""},
	}

	for _, tt := range tests {
		result, err := ExpandEnvVars(tt.input)
		if err != nil {
			t.Fatalf("ExpandEnvVars(%q) returned error: %v", tt.input, err)
		}
		if result != tt.expected {
			t.Errorf("ExpandEnvVars(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

func TestEnvVarCycleErrorIs(t *testing.T) {
	err := EnvVarCycleError{Input: "test"}
	if !err.Is(err) {
		t.Error("EnvVarCycleError.Is should match itself")
	}
}

func TestExpandPath(t *testing.T) {
	homeDir, _ := os.UserHomeDir()

	tests := []struct {
		input    string
		expected string
	}{
		{"~/test", filepath.Join(homeDir, "test")},
		{"~", homeDir},
		{"/absolute/path", "/absolute/path"},
		{"relative/path", "relative/path"},
	}

	for _, tt := range tests {
		result := expandPath(tt.input)
		if result != tt.expected {
			t.Errorf("expandPath(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

func TestExpandConfigPathsLearning(t *testing.T) {
	// expandPath redirects ~/<DefaultHomeRel> paths to $MEEPT_HOME when
	// set; this test asserts the os.UserHomeDir() expansion, so unset the
	// override (empty string = unset for expandPath) to pin the
	// environment the assertion depends on.
	t.Setenv("MEEPT_HOME", "")
	homeDir, _ := os.UserHomeDir()
	cfg := DefaultConfig()
	cfg.Learning.DataDir = "~/.meept/learning"
	cfg.Learning.AdaptersDir = "~/.meept/adapters"

	expandConfigPaths(cfg)

	wantData := filepath.Join(homeDir, ".meept", "learning")
	wantAdapters := filepath.Join(homeDir, ".meept", "adapters")
	if cfg.Learning.DataDir != wantData {
		t.Errorf("Learning.DataDir = %q, want %q", cfg.Learning.DataDir, wantData)
	}
	if cfg.Learning.AdaptersDir != wantAdapters {
		t.Errorf("Learning.AdaptersDir = %q, want %q", cfg.Learning.AdaptersDir, wantAdapters)
	}
}

// TestExpandConfigPathsCodeDirs pins the LOW finding at config.go:315: every
// other Memory.Knowledge path (IngestDir) and the Memory/Queue paths pass
// through expandPath, but the CodeDirs slice was missed. An unexpanded
// "~/git/meept" entry reaches codeindex.IndexGoDirs, os.Stat fails, and the
// whole code-index pass dies with a warn every consolidation tick.
func TestExpandConfigPathsCodeDirs(t *testing.T) {
	homeDir, _ := os.UserHomeDir()
	cfg := DefaultConfig()
	cfg.Memory.Knowledge.CodeDirs = []string{"~/git/meept", "/abs/already/expanded", "~/other/repo"}

	expandConfigPaths(cfg)

	want := []string{
		filepath.Join(homeDir, "git", "meept"),
		"/abs/already/expanded",
		filepath.Join(homeDir, "other", "repo"),
	}
	if len(cfg.Memory.Knowledge.CodeDirs) != len(want) {
		t.Fatalf("CodeDirs len = %d, want %d", len(cfg.Memory.Knowledge.CodeDirs), len(want))
	}
	for i := range want {
		if cfg.Memory.Knowledge.CodeDirs[i] != want[i] {
			t.Errorf("CodeDirs[%d] = %q, want %q", i, cfg.Memory.Knowledge.CodeDirs[i], want[i])
		}
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.Daemon.LogLevel != "INFO" {
		t.Errorf("Default log level = %q, want INFO", cfg.Daemon.LogLevel)
	}

	if cfg.LLM.Budget.HourlyTokenLimit != 0 {
		t.Errorf("Default hourly token limit = %d, want 0 (disabled)", cfg.LLM.Budget.HourlyTokenLimit)
	}

	if cfg.Security.BlockFinancial != true {
		t.Error("Default block_financial should be true")
	}

	// Issue #137: the #138 per-session path jail arms only when
	// security.fence_enabled is on. It defaulted OFF everywhere (this
	// struct literal, the shipped config, the rig), which left the jail
	// dead in production and the wrong-root bench writes unpoliced. The
	// default is now ON; flipping it back to false must be a deliberate,
	// greppable decision, hence this pin.
	if !cfg.Security.FenceEnabled {
		t.Error("Default security.fence_enabled should be true (the #138 session path jail must engage by default — #137)")
	}

	if cfg.Memory.Episodic.Enabled != true {
		t.Error("Default episodic memory should be enabled")
	}

	if cfg.Agents.CapabilityMatchEnabled != false {
		t.Error("Default agents.capability_match_enabled should be false")
	}
}

// TestSessionAffinityDefaults pins llm.session_affinity (session-affinity
// tree leaf 02, Contract 1): all five fields defaulted in DefaultConfig,
// and a JSON5 override flips enabled off and empties the header (empty
// header after override disables the OpenAI-compat affinity header).
func TestSessionAffinityDefaults(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.LLM.SessionAffinity.Enabled != true {
		t.Error("Default llm.session_affinity.enabled should be true")
	}
	if cfg.LLM.SessionAffinity.Header != "session_id" {
		t.Errorf("Default session_affinity.header = %q, want \"session_id\"", cfg.LLM.SessionAffinity.Header)
	}
	if cfg.LLM.SessionAffinity.AnthropicHeader != "session_id" {
		t.Errorf("Default session_affinity.anthropic_header = %q, want \"session_id\"", cfg.LLM.SessionAffinity.AnthropicHeader)
	}
	if cfg.LLM.SessionAffinity.IdleRelease != 30*time.Minute {
		t.Errorf("Default session_affinity.idle_release = %v, want 30m", cfg.LLM.SessionAffinity.IdleRelease)
	}
	if cfg.LLM.SessionAffinity.TeardownTimeout != 5*time.Second {
		t.Errorf("Default session_affinity.teardown_timeout = %v, want 5s", cfg.LLM.SessionAffinity.TeardownTimeout)
	}
}

func TestSessionAffinityJSON5Override(t *testing.T) {
	f, err := os.CreateTemp("", "meept*.json5")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())

	content := `{
		"llm": {
			"session_affinity": {
				"enabled": false,
				"header": ""
			}
		}
	}`
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	f.Close()

	cfg, err := LoadJSON5Config(f.Name())
	if err != nil {
		t.Fatalf("LoadJSON5Config failed: %v", err)
	}

	if cfg.LLM.SessionAffinity.Enabled != false {
		t.Error("session_affinity.enabled = true, want false after override")
	}
	if cfg.LLM.SessionAffinity.Header != "" {
		t.Errorf("session_affinity.header = %q, want empty after override", cfg.LLM.SessionAffinity.Header)
	}
	// Unspecified fields keep the DefaultConfig() baseline (Load seeds
	// defaults before unmarshal).
	if cfg.LLM.SessionAffinity.IdleRelease != 30*time.Minute {
		t.Errorf("session_affinity.idle_release = %v, want 30m (default kept)", cfg.LLM.SessionAffinity.IdleRelease)
	}
}

func TestStripJSON5Comments(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "no comments",
			input: `{"key": "value"}`,
		},
		{
			name:  "single line comment",
			input: "{\n  // comment\n  \"key\": \"value\"\n}",
		},
		{
			name:  "multi line comment",
			input: "{\n  /* comment */\n  \"key\": \"value\"\n}",
		},
		{
			name:  "url not stripped",
			input: `{"url": "http://example.com"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := stripJSON5Comments(tt.input)
			// Verify the result is valid JSON-like (no comment markers remain)
			if strings.Contains(result, "//") && !strings.Contains(result, "http://") {
				t.Errorf("Result still contains single-line comment: %q", result)
			}
			if strings.Contains(result, "/*") || strings.Contains(result, "*/") {
				t.Errorf("Result still contains multi-line comment markers: %q", result)
			}
		})
	}
}

func TestLoadConfigNonExistent(t *testing.T) {
	cfg, err := Load("/nonexistent/path/config.toml")
	if err != nil {
		t.Fatalf("Load should not error for non-existent file: %v", err)
	}

	// Should return defaults
	if cfg.Daemon.LogLevel != "INFO" {
		t.Errorf("Default log level = %q, want INFO", cfg.Daemon.LogLevel)
	}
}

func TestLoadConfigValid(t *testing.T) {
	// Create a temp config file
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "test.toml")

	content := `
[daemon]
log_level = "DEBUG"
socket_path = "/tmp/test.sock"

[llm.budget]
hourly_token_limit = 50000

[security]
block_financial = false
`
	//nolint:gosec // test directory/file
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Daemon.LogLevel != "DEBUG" {
		t.Errorf("Log level = %q, want DEBUG", cfg.Daemon.LogLevel)
	}

	if cfg.Daemon.SocketPath != "/tmp/test.sock" {
		t.Errorf("Socket path = %q, want /tmp/test.sock", cfg.Daemon.SocketPath)
	}

	if cfg.LLM.Budget.HourlyTokenLimit != 50000 {
		t.Errorf("Hourly token limit = %d, want 50000", cfg.LLM.Budget.HourlyTokenLimit)
	}

	if cfg.Security.BlockFinancial != false {
		t.Error("BlockFinancial should be false")
	}
}

func TestLoadJSON5(t *testing.T) {
	f, err := os.CreateTemp("", "test*.json5")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())

	content := `{
		// This is a comment
		"name": "test",
		"value": 42,
		"nested": {
			/* block comment */
			"enabled": true
		}
	}`
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	f.Close()

	var result struct {
		Name   string `json:"name"`
		Value  int    `json:"value"`
		Nested struct {
			Enabled bool `json:"enabled"`
		} `json:"nested"`
	}

	if err := LoadJSON5(f.Name(), &result); err != nil {
		t.Fatalf("LoadJSON5 failed: %v", err)
	}

	if result.Name != "test" {
		t.Errorf("Name = %q, want test", result.Name)
	}
	if result.Value != 42 {
		t.Errorf("Value = %d, want 42", result.Value)
	}
	if !result.Nested.Enabled {
		t.Error("Nested.Enabled should be true")
	}
}

// Issue #195: projects.fence_enabled was a dead knob (zero readers — the
// live switch is security.fence_enabled). Removal-shape pins:
//  1. the shipped template must NOT reintroduce a projects.fence_enabled key;
//  2. a stale projects.fence_enabled in a user's installed config must load
//     without error and stay silently ignored (the tolerant JSON5/TOML
//     loaders never set DisallowUnknownFields) — operators keep working
//     configs after upgrade;
//  3. the template's real switch, security.fence_enabled, stays on.
func TestProjectsFenceKnobRemoved_Issue195(t *testing.T) {
	const templatePath = "../../config/meept.json5"
	raw, err := os.ReadFile(templatePath)
	if err != nil {
		t.Skipf("template not found from test cwd: %v", err)
	}

	// (1) + (3): parse the template and pin the live switch stays on.
	c := DefaultConfig()
	if err := LoadJSON5Bytes(raw, c); err != nil {
		t.Fatalf("template meept.json5 failed to parse: %v", err)
	}
	if !c.Security.FenceEnabled {
		t.Error("template security.fence_enabled must stay true (the live fence switch, #137)")
	}
	// The template's [projects] block must not name fence_enabled again.
	// Slice to the projects section so security.fence_enabled does not
	// false-match.
	template := string(raw)
	projIdx := strings.Index(template, "\"projects\": {")
	if projIdx < 0 {
		t.Fatal("template projects section not found")
	}
	projEnd := strings.Index(template[projIdx:], "auto_sync_on_attach")
	if projEnd < 0 {
		t.Fatal("template projects section shape changed (auto_sync_on_attach marker missing)")
	}
	if strings.Contains(template[projIdx:projIdx+projEnd], "\"fence_enabled\":") {
		t.Error("template reintroduced the dead projects.fence_enabled key (issue #195)")
	}

	// (2): a stale key in a user config loads cleanly and is ignored.
	src := `{
		"projects": {
			"enabled": true,
			"fence_enabled": false,
		},
	}`
	c2 := DefaultConfig()
	if err := LoadJSON5Bytes([]byte(src), c2); err != nil {
		t.Fatalf("stale projects.fence_enabled must load without error: %v", err)
	}
	if !c2.Security.FenceEnabled {
		t.Error("stale projects.fence_enabled=false leaked into security.fence_enabled (readers must be independent)")
	}
	if !c2.Projects.Enabled {
		t.Error("projects.enabled lost when sibling stale key present")
	}
}

// Issues #228 and #218: queues.flush_delay_ms and
// projects.allow_read_system_paths were dead knobs (zero downstream
// readers). #228: the write-behind async path flush_delay_ms tuned was
// deleted with issue #189 (A2-9); persistence runs exclusively through
// PersistSync. #218: the live allowlist is security.fence_allow_read.
// Removal-shape pins, mirroring TestProjectsFenceKnobRemoved_Issue195:
//  1. the shipped template must NOT reintroduce either dead key;
//  2. stale copies of both keys in a user's installed config must load
//     without error and stay silently ignored (the tolerant JSON5/TOML
//     loaders never set DisallowUnknownFields);
//  3. the live neighbors stay intact in the defaults.
func TestDeadConfigKnobsRemoved_Issue228_218(t *testing.T) {
	const templatePath = "../../config/meept.json5"
	raw, err := os.ReadFile(templatePath)
	if err != nil {
		t.Skipf("template not found from test cwd: %v", err)
	}
	template := string(raw)

	// (1a): the template's [agent.queues] block must not name
	// flush_delay_ms again. Slice to the queues section so a comment in
	// another section cannot false-match.
	qIdx := strings.Index(template, "\"queues\": {")
	if qIdx < 0 {
		t.Fatal("template queues section not found")
	}
	qEnd := strings.Index(template[qIdx:], "\"guards\":")
	if qEnd < 0 {
		t.Fatal("template queues section shape changed (guards marker missing)")
	}
	// Match the key-DECLARATION shape ("key":) so the tombstone comments
	// in the template ("the former \"key\" ...") cannot false-match.
	if strings.Contains(template[qIdx:qIdx+qEnd], "\"flush_delay_ms\":") {
		t.Error("template reintroduced the dead queues.flush_delay_ms key (issue #228)")
	}

	// (1b): the template's [projects] block must not name
	// allow_read_system_paths again. Slice to the projects section so
	// security.fence_allow_read does not false-match.
	projIdx := strings.Index(template, "\"projects\": {")
	if projIdx < 0 {
		t.Fatal("template projects section not found")
	}
	projEnd := strings.Index(template[projIdx:], "auto_sync_on_attach")
	if projEnd < 0 {
		t.Fatal("template projects section shape changed (auto_sync_on_attach marker missing)")
	}
	if strings.Contains(template[projIdx:projIdx+projEnd], "\"allow_read_system_paths\":") {
		t.Error("template reintroduced the dead projects.allow_read_system_paths key (issue #218)")
	}

	// (2): stale keys in a user config load cleanly and are ignored.
	src := `{
		"queues": {
			"enabled": true,
			"flush_delay_ms": 5000,
		},
		"projects": {
			"enabled": true,
			"allow_read_system_paths": ["/usr", "/etc", "/tmp"],
		},
	}`
	c2 := DefaultConfig()
	if err := LoadJSON5Bytes([]byte(src), c2); err != nil {
		t.Fatalf("stale dead-knob keys must load without error: %v", err)
	}
	if !c2.Agent.Queues.Enabled {
		t.Error("queues.enabled lost when sibling stale key present")
	}
	if !c2.Projects.Enabled {
		t.Error("projects.enabled lost when sibling stale key present")
	}

	// (3): the live neighbors stay intact in the defaults.
	c3 := DefaultConfig()
	if !c3.Agent.Queues.PersistFollowUp {
		t.Error("DefaultConfig queues.persist_followup must stay true (the live persistence switch)")
	}
	// security.fence_allow_read defaults to nil by design (empty = no
	// extra read allows; consumers treat nil as "none"); pin the fence
	// switch it belongs to instead of asserting a non-nil slice.
	if !c3.Security.FenceEnabled {
		t.Error("DefaultConfig security.fence_enabled must stay true (the live fence switch, #137)")
	}
}

func TestLoadJSON5EnvVars(t *testing.T) {
	os.Setenv("TEST_JSON5_VAR", "hello")
	defer os.Unsetenv("TEST_JSON5_VAR")

	f, err := os.CreateTemp("", "test*.json5")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())

	if _, err := f.WriteString(`{"msg": "${TEST_JSON5_VAR}"}`); err != nil {
		t.Fatal(err)
	}
	f.Close()

	var result struct {
		Msg string `json:"msg"`
	}
	if err := LoadJSON5(f.Name(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Msg != "hello" {
		t.Errorf("Msg = %q, want hello", result.Msg)
	}
}

func TestLoadJSON5Config(t *testing.T) {
	f, err := os.CreateTemp("", "meept*.json5")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())

	content := `{
		"daemon": {
			"log_level": "DEBUG",
			"socket_path": "/tmp/test-json5.sock"
		},
		"llm": {
			"budget": {
				"hourly_token_limit": 50000
			}
		}
	}`
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	f.Close()

	cfg, err := LoadJSON5Config(f.Name())
	if err != nil {
		t.Fatalf("LoadJSON5Config failed: %v", err)
	}

	if cfg.Daemon.LogLevel != "DEBUG" {
		t.Errorf("LogLevel = %q, want DEBUG", cfg.Daemon.LogLevel)
	}
	if cfg.Daemon.SocketPath != "/tmp/test-json5.sock" {
		t.Errorf("SocketPath = %q, want /tmp/test-json5.sock", cfg.Daemon.SocketPath)
	}
	if cfg.LLM.Budget.HourlyTokenLimit != 50000 {
		t.Errorf("HourlyTokenLimit = %d, want 50000", cfg.LLM.Budget.HourlyTokenLimit)
	}
}

func TestDefaultConfigTransport(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.Transport.RPC.Enabled {
		t.Error("RPC transport should be enabled by default")
	}
	if cfg.Transport.HTTP.Enabled {
		t.Error("HTTP transport should be disabled by default")
	}
	// Addr is deliberately NOT seeded in DefaultConfig: the HTTP server
	// supplies the same loopback default (127.0.0.1:8081 — NewServer in
	// internal/comm/http), and an empty Addr is what lets
	// `transport.http.port` take effect through ListenAddr.
	//
	// "" is NOT a bind address: net.Listen("tcp", "") binds all interfaces on
	// an ephemeral port, so every consumer MUST fall back to the server's
	// loopback default. The end-to-end "an enabled keyless transport is bound
	// to loopback" invariant is pinned where the binding is decided —
	// internal/daemon/http_listen_addr_test.go
	// (TestHTTPListenAddrEmptyConfigBindsLoopback) — because this config type
	// cannot express or observe a bind policy.
	if cfg.Transport.HTTP.Addr != "" {
		t.Errorf("expected HTTP addr to default to empty (server default applies), got %s", cfg.Transport.HTTP.Addr)
	}
	if got := cfg.Transport.HTTP.ListenAddr(); got != "" {
		t.Errorf("expected default ListenAddr() to be empty (no address configured; the loopback default belongs to the server, never to this value), got %s", got)
	}
	if !cfg.Transport.HTTP.RequireAuth {
		t.Error("HTTP RequireAuth should be true by default")
	}
	if cfg.Transport.HTTP.TLSCertFile == "" {
		t.Error("HTTP TLSCertFile should not be empty by default")
	}
	if cfg.Transport.HTTP.TLSKeyFile == "" {
		t.Error("HTTP TLSKeyFile should not be empty by default")
	}
}

// TestHTTPTransportListenAddr pins the precedence of the `port` convenience
// alias over the raw Addr field. Before Port existed, `transport.http.port`
// was an undeclared key and JSON5/TOML decoding dropped it silently; every
// consumer resolving through ListenAddr is what keeps it visible now.
func TestHTTPTransportListenAddr(t *testing.T) {
	tests := []struct {
		name string
		addr string
		port int
		want string
	}{
		{name: "addr set wins over port", addr: "127.0.0.1:9999", port: 18095, want: "127.0.0.1:9999"},
		{name: "host-less addr wins over port", addr: ":9000", port: 18095, want: ":9000"},
		{name: "addr only", addr: ":8081", port: 0, want: ":8081"},
		{name: "port only resolves to loopback", addr: "", port: 18095, want: "127.0.0.1:18095"},
		{name: "neither set stays empty for the server default", addr: "", port: 0, want: ""},
		{name: "negative port ignored", addr: "", port: -1, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := HTTPTransportConfig{Addr: tt.addr, Port: tt.port}
			if got := cfg.ListenAddr(); got != tt.want {
				t.Errorf("HTTPTransportConfig{Addr: %q, Port: %d}.ListenAddr() = %q, want %q",
					tt.addr, tt.port, got, tt.want)
			}
		})
	}
}

// TestLoadJSON5ConfigHTTPPortAlias loads the exact config shape that was
// silently ignored during the port-collision incident: transport.http with
// only a `port` key.
func TestLoadJSON5ConfigHTTPPortAlias(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "meept.json5")
	content := `{
	  "transport": {
	    "http": {
	      "enabled": true,
	      "port": 18095,
	    },
	  },
	}`
	//nolint:gosec // test directory/file
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadJSON5Config(configPath)
	if err != nil {
		t.Fatalf("LoadJSON5Config failed: %v", err)
	}

	if cfg.Transport.HTTP.Port != 18095 {
		t.Errorf("Port = %d, want 18095 (the key must not be silently dropped)", cfg.Transport.HTTP.Port)
	}
	if got := cfg.Transport.HTTP.ListenAddr(); got != "127.0.0.1:18095" {
		t.Errorf("ListenAddr() = %q, want 127.0.0.1:18095", got)
	}
}

// TestLoadJSON5ConfigHTTPAddrBeatsPort asserts the documented precedence
// survives a real config load: `addr` wins when both keys are present.
func TestLoadJSON5ConfigHTTPAddrBeatsPort(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "meept.json5")
	content := `{
	  "transport": {
	    "http": {
	      "enabled": true,
	      "addr": "127.0.0.1:9999",
	      "port": 18095,
	    },
	  },
	}`
	//nolint:gosec // test directory/file
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadJSON5Config(configPath)
	if err != nil {
		t.Fatalf("LoadJSON5Config failed: %v", err)
	}
	if got := cfg.Transport.HTTP.ListenAddr(); got != "127.0.0.1:9999" {
		t.Errorf("ListenAddr() = %q, want 127.0.0.1:9999 (addr must win over port)", got)
	}
}

// TestLoadDefaultHTTPPortAlias exercises the daemon's real load path
// (LoadDefault -> $MEEPT_HOME/meept.json5) with the incident's config shape:
// transport.http declaring only `port`. This is the end-to-end guard that the
// key reaches the HTTP listener address instead of being dropped.
func TestLoadDefaultHTTPPortAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvMeeptHome, home)

	content := `{
	  "transport": {
	    "http": {
	      "enabled": true,
	      "port": 18095,
	    },
	  },
	}`
	//nolint:gosec // test directory/file
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault failed: %v", err)
	}
	if cfg.Transport.HTTP.Port != 18095 {
		t.Errorf("Port = %d, want 18095", cfg.Transport.HTTP.Port)
	}
	if got := cfg.Transport.HTTP.ListenAddr(); got != "127.0.0.1:18095" {
		t.Errorf("ListenAddr() = %q, want 127.0.0.1:18095", got)
	}
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"DEBUG", "DEBUG"},
		{"INFO", "INFO"},
		{"WARN", "WARN"},
		{"WARNING", "WARN"},
		{"ERROR", "ERROR"},
		{"UNKNOWN", "INFO"}, // Default to INFO
	}

	for _, tt := range tests {
		level := ParseLogLevel(tt.input)
		if level.String() != tt.expected {
			t.Errorf("ParseLogLevel(%q) = %q, want %q", tt.input, level.String(), tt.expected)
		}
	}
}

// TestDefaultConfigOrchestrator validates the Thread D complexity-routing
// thresholds and Thread C+F forward-compat fields are populated correctly.
func TestDefaultConfigOrchestrator(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.Orchestrator.AmbiguityThreshold != 0.6 {
		t.Errorf("AmbiguityThreshold = %v, want 0.6", cfg.Orchestrator.AmbiguityThreshold)
	}
	if cfg.Orchestrator.InterviewAmbiguityThreshold != 0.6 {
		t.Errorf("InterviewAmbiguityThreshold = %v, want 0.6", cfg.Orchestrator.InterviewAmbiguityThreshold)
	}
	if cfg.Orchestrator.MaxStepsPerPhase != 8 {
		t.Errorf("MaxStepsPerPhase = %d, want 8", cfg.Orchestrator.MaxStepsPerPhase)
	}
	if cfg.Orchestrator.MaxPhases != 12 {
		t.Errorf("MaxPhases = %d, want 12", cfg.Orchestrator.MaxPhases)
	}
}

// TestOrchestratorConfigJSONRoundTrip verifies the new fields survive
// JSON marshal/unmarshal so config files with these keys load correctly.
func TestOrchestratorConfigJSONRoundTrip(t *testing.T) {
	original := OrchestratorConfig{
		MaxPlanSteps:                7,
		MaxResearchSteps:            2,
		PlannerTimeout:              90,
		TokenBudgetAlert:            4000,
		MaxHandoffSteps:             3,
		HandoffUseAmendment:         true,
		AmbiguityThreshold:          0.75,
		InterviewAmbiguityThreshold: 0.8,
		MaxStepsPerPhase:            10,
		MaxPhases:                   15,
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded OrchestratorConfig
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if decoded.AmbiguityThreshold != original.AmbiguityThreshold {
		t.Errorf("AmbiguityThreshold round-trip = %v, want %v",
			decoded.AmbiguityThreshold, original.AmbiguityThreshold)
	}
	if decoded.InterviewAmbiguityThreshold != original.InterviewAmbiguityThreshold {
		t.Errorf("InterviewAmbiguityThreshold round-trip = %v, want %v",
			decoded.InterviewAmbiguityThreshold, original.InterviewAmbiguityThreshold)
	}
	if decoded.MaxStepsPerPhase != original.MaxStepsPerPhase {
		t.Errorf("MaxStepsPerPhase round-trip = %d, want %d",
			decoded.MaxStepsPerPhase, original.MaxStepsPerPhase)
	}
	if decoded.MaxPhases != original.MaxPhases {
		t.Errorf("MaxPhases round-trip = %d, want %d",
			decoded.MaxPhases, original.MaxPhases)
	}
}

// TestOrchestratorConfigZeroValueFallback verifies the backward-compat
// behavior: an empty OrchestratorConfig (user config without the new keys)
// yields zero values, which the constructor layers guard with legacy defaults.
func TestOrchestratorConfigZeroValueFallback(t *testing.T) {
	empty := OrchestratorConfig{}

	if empty.AmbiguityThreshold != 0 {
		t.Errorf("zero-value AmbiguityThreshold = %v, want 0", empty.AmbiguityThreshold)
	}
	if empty.InterviewAmbiguityThreshold != 0 {
		t.Errorf("zero-value InterviewAmbiguityThreshold = %v, want 0", empty.InterviewAmbiguityThreshold)
	}
	if empty.MaxStepsPerPhase != 0 {
		t.Errorf("zero-value MaxStepsPerPhase = %d, want 0", empty.MaxStepsPerPhase)
	}
	if empty.MaxPhases != 0 {
		t.Errorf("zero-value MaxPhases = %d, want 0", empty.MaxPhases)
	}

	// Verify JSON with missing keys also yields zero values (real-world scenario:
	// existing user config files do not have the new keys).
	jsonStr := `{"max_plan_steps": 10}`
	var fromJSON OrchestratorConfig
	if err := json.Unmarshal([]byte(jsonStr), &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if fromJSON.AmbiguityThreshold != 0 {
		t.Errorf("missing-key AmbiguityThreshold = %v, want 0", fromJSON.AmbiguityThreshold)
	}
	if fromJSON.InterviewAmbiguityThreshold != 0 {
		t.Errorf("missing-key InterviewAmbiguityThreshold = %v, want 0", fromJSON.InterviewAmbiguityThreshold)
	}
}
