// Package tui provides the terminal user interface for meept.
package tui

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/tailscale/hujson"
)

// DefaultUITheme is the ui_theme variant used when no explicit choice is
// known: the value a fresh client config carries, the value LoadConfig
// backfills when client.json5 omits ui_theme, and the value ApplyTheme and
// the bare `/theme` picker assume when config cannot be read at all.
// One constant so those three cannot drift apart (issue #278: the picker
// named a stale literal that no longer matched the shipped default).
const DefaultUITheme = "meept"

// ClientConfig holds TUI client configuration.
type ClientConfig struct {
	Keybindings   KeybindingsConfig         `json:"keybindings"`
	Session       SessionConfig             `json:"session"`
	Vim           VimConfig                 `json:"vim"`
	Rendering     RenderingConfig           `json:"rendering"`
	Input         InputConfig               `json:"input"`
	Chat          ChatConfig                `json:"chat"`
	STT           STTConfig                 `json:"stt"`
	TTS           TTSConfig                 `json:"tts"`
	Notifications NotificationsClientConfig `json:"notifications"`
	UI            UIConfig                  `json:"ui"`
}

// UIConfig holds UI state persistence settings shared by clients. Each
// client reads/writes its own key ("tui", "flutter") so multiple clients
// can persist independent state in one client.json5.
type UIConfig struct {
	// Restore gates view restore per client. A missing key means enabled;
	// only an explicit false disables restore for that client.
	Restore map[string]bool `json:"restore"`
	// LastView stores each client's last active view name. Absent keys
	// mean the client falls back to its default view.
	LastView map[string]string `json:"last_view"`
}

// NotificationsClientConfig controls TUI-side notification behavior. This is
// independent of the daemon-wide NotificationsConfig (which gates server-side
// event emission). The TUI field governs only local toast suppression.
type NotificationsClientConfig struct {
	// DoNotDisturb suppresses all TUI toast notifications when true.
	DoNotDisturb bool `json:"do_not_disturb"` // default: false
}

// VimConfig defines vim mode settings.
type VimConfig struct {
	Enabled      bool              `json:"enabled"`       // Enable vim keybindings (default: false)
	EscapeInsert string            `json:"escape_insert"` // Escape sequence from insert mode (default: "jk")
	Leader       string            `json:"leader"`        // Leader key (default: " ")
	Normal       map[string]string `json:"normal"`        // Custom normal mode bindings
	Insert       map[string]string `json:"insert"`        // Custom insert mode bindings
	Visual       map[string]string `json:"visual"`        // Custom visual mode bindings
}

// RenderingConfig defines rendering settings.
type RenderingConfig struct {
	Markdown           bool          `json:"markdown"`            // Enable markdown rendering (default: true)
	SyntaxHighlighting bool          `json:"syntax_highlighting"` // Enable syntax highlighting (default: true)
	Theme              string        `json:"theme"`               // Syntax theme (default: "monokai")
	UITheme            string        `json:"ui_theme"`            // UI color palette variant: any name in the TUI theme registry — built-ins from theme/tokens.json5 plus user variants from ~/.meept/theme.json5, re-read on theme operations (default: "meept")
	WordWrap           bool          `json:"word_wrap"`           // Enable word wrap (default: true)
	ShowHeader         bool          `json:"show_header"`         // Show header bar with session info (default: true)
	SidebarAnimation   bool          `json:"sidebar_animation"`   // Enable animated dispatch visualization in sidebar (default: true)
	Sidebar            SidebarConfig `json:"sidebar"`             // Sidebar panel configuration
	// TimeDisplay selects how agent quota HH:MM timestamps render (M9):
	// "daemon" renders the wall-clock embedded in the event's RFC3339
	// value (the daemon's local time — the default), "local" converts to
	// the client's local zone. See quota_status.go SetQuotaTimeDisplay.
	TimeDisplay string `json:"time_display"` // "daemon" | "local" (default: "daemon")
}

// InputConfig defines input textarea behavior settings.
// Note: EnterBehavior and AutoExpand were deprecated in favor of hardcoded behavior;
// Enter always sends, Shift+Enter inserts newline, and input has fixed height.
type InputConfig struct {
	// Deprecated: these fields were used in earlier versions but are now ignored.
	// They are retained only for config file backwards-compatibility.
	EnterBehavior string `json:"enter_behavior"`
	AutoExpand    bool   `json:"auto_expand"`
}

// ChatConfig defines chat viewport behavior settings.
type ChatConfig struct {
	AutoCopyOnRelease bool   `json:"auto_copy_on_release"` // Auto-copy selected text on mouse release (default: false)
	ScrollSpeed       int    `json:"scroll_speed"`         // Lines to scroll per mouse wheel event (default: 3)
	Verbosity         string `json:"verbosity"`            // Progress verbosity: "quiet", "normal", "verbose" (default: "normal")
	// LivenessTimeoutSeconds is the async-turn stalled-turn window
	// (async-turn-migration leaf 04): when a submitted turn produces no
	// terminal — and no progress — event for this long, the chat view
	// shows the honest stalled indicator. Default 120; an explicit 0
	// disables the stalled check.
	LivenessTimeoutSeconds int `json:"liveness_timeout_seconds"`
}

// SidebarConfig defines sidebar panel settings.
type SidebarConfig struct {
	ShowMetrics      bool `json:"show_metrics"`       // Show metrics sparklines panel (default: true)
	ShowActivityFeed bool `json:"show_activity_feed"` // Show activity feed panel (default: true)
	DefaultPanel     int  `json:"default_panel"`      // Default expanded panel index (0=status, default: 0)
	MetricsHistory   int  `json:"metrics_history"`    // Number of data points for sparklines (default: 30)
	ActivityFeedSize int  `json:"activity_feed_size"` // Max events in activity feed (default: 50)
}

// KeybindingsConfig defines customizable key bindings.
type KeybindingsConfig struct {
	CommandMode    string             `json:"command_mode"`    // Key to enter command mode (default: "ctrl+x")
	Quit           string             `json:"quit"`            // Key to quit (default: "ctrl+c")
	EscapeBehavior string             `json:"escape_behavior"` // "once", "twice", or "off" for clearing input (default: "once")
	CommandPalette CommandPaletteKeys `json:"command_palette"` // Keys within command palette
	Sessions       SessionsKeys       `json:"sessions"`        // Keys within the sessions tab
}

// SessionsKeys defines keys for the sessions tab (session-origin-views C4).
// "" keeps the built-in default for each field.
type SessionsKeys struct {
	// OriginFilter cycles the origin filter (default: "o").
	OriginFilter string `json:"origin_filter"`
	// GroupMode cycles the group axis project/employee/agent (default: "g").
	GroupMode string `json:"group_mode"`
	// Lane toggles sessions | collections in the sessions view (default: "c").
	Lane string `json:"lane"`
}

// CommandPaletteKeys defines keys for command palette actions.
type CommandPaletteKeys struct {
	// ViewChat opens the sessions home (ViewChat). Default "s" — the
	// 2026-12-31 owner directive (ctrl+x s = sessions). The Go field name
	// stays ViewChat so no identifier reads as the removed sessions
	// section (removed_surfaces_test).
	ViewChat string `json:"view_chat"`
	// ViewCollections opens the sessions home with the left column in
	// its collections lane (2026-12-31 owner directive: ctrl+x c =
	// collections). Default "c".
	ViewCollections string `json:"view_collections"`
	// ViewUsers opens the read-only users awareness modal (default "u").
	// Was a hardcoded palette literal before C-05.
	ViewUsers string `json:"view_users"`
	// ViewIntake runs the /intake status slash command (default "i").
	// Was a hardcoded palette literal before C-05.
	ViewIntake string `json:"view_intake"`
	// ViewFind opens the fuzzy finder over sessions and tasks (default
	// "f"). Was a hardcoded palette literal before C-05.
	ViewFind      string `json:"view_find"`
	ViewTasks     string `json:"view_tasks"`     // Switch to tasks view (default: "t")
	ViewQueue     string `json:"view_queue"`     // Switch to queue view (default: "q")
	ViewMemory    string `json:"view_memory"`    // Switch to memory view (default: "m")
	ViewPlans     string `json:"view_plans"`     // Switch to plans view (default: "l"; "p" was vacated for projects, TUI-C2)
	ViewAgents    string `json:"view_agents"`    // Switch to agents/employees view (default: "e")
	NewSession    string `json:"new_session"`    // Create new session (default: "n")
	RenameSession string `json:"rename_session"` // Rename current session (default: "r")
	Projects      string `json:"projects"`       // Open projects dialog (default: "p"; took "p" from plans, TUI-C2)
	// MemoryReview opens the claim review modal (leaf T03-L2). "" disables.
	MemoryReview string `json:"memory_review"`
	// ViewSearch switches to the global search view. Palette-only (key
	// "/"), no rail slot — the letter set the rail must not shadow.
	ViewSearch string `json:"view_search"`
	// ViewActivity switches to the activity view (leaf 03, activity-views
	// tree). "" disables the binding.
	ViewActivity string `json:"view_activity"`
	// ViewKanban switches to the kanban board view (kanban-board leaf
	// 05/03). "" disables the binding.
	ViewKanban string `json:"view_kanban"`
	// ViewOverwatch switches to the overwatch section (gui-rail-shell
	// TUI-C2). The rail renders this key as the seventh section's row;
	// default "o" — the key projects vacated in the TUI-C2 remap.
	ViewOverwatch string `json:"view_overwatch"`
}

// SessionConfig defines session behavior settings.
type SessionConfig struct {
	AutoResume  bool   `json:"auto_resume"`  // Auto-resume last session on startup (default: true)
	DefaultName string `json:"default_name"` // Default name for new sessions (default: "default")
}

// STTConfig defines speech-to-text settings for the TUI.
type STTConfig struct {
	Enabled  bool   `json:"enabled"`   // Enable speech-to-text (default: false)
	Engine   string `json:"engine"`    // Transcription engine: "whisper", "parakeet", or "native" (default: "whisper")
	Language string `json:"language"`  // Language code for transcription (default: "en")
	AutoSend bool   `json:"auto_send"` // Send transcription result immediately (default: false)
}

// TTSConfig defines text-to-speech settings for the TUI.
// Note: Only Enabled, Engine, and Voice are configurable in client.json5.
// Playback and Behavior settings come from meept.json5 main config.
type TTSConfig struct {
	Enabled  bool        `json:"enabled"` // Enable text-to-speech (default: false)
	Engine   string      `json:"engine"`  // TTS engine: "piper" or "platform" (default: "piper")
	Voice    string      `json:"voice"`   // Voice identifier (default: "danny-medium")
	Playback TTSPlayback `json:"playback,omitzero"`
	Behavior TTSBehavior `json:"behavior,omitzero"`
}

// TTSPlayback holds TTS playback settings (volume, rate).
type TTSPlayback struct {
	Volume float64 `json:"volume,omitempty"` // 0.0 to 1.0
	Rate   float64 `json:"rate,omitempty"`   // 0.5 to 2.0
}

// TTSBehavior holds TTS behavior settings (interrupt, queue).
type TTSBehavior struct {
	InterruptOnNewMsg bool `json:"interrupt_on_new_msg,omitempty"`
	QueueMessages     bool `json:"queue_messages,omitempty"`
	MaxQueueSize      int  `json:"max_queue_size,omitempty"`
}

// DefaultClientConfig returns the default client configuration.
func DefaultClientConfig() *ClientConfig {
	return &ClientConfig{
		Keybindings: KeybindingsConfig{
			CommandMode:    "ctrl+x",
			Quit:           "ctrl+c",
			EscapeBehavior: "once",
			CommandPalette: CommandPaletteKeys{
				// TUI-C2 section order + owner remap: plans moved from
				// "p" to "l" so projects could take "p", and overwatch
				// takes the "o" projects vacated. The 2026-12-31 owner
				// directive assigns "s" to the sessions home and "c" to
				// the collections lane; every letter in the palette is
				// distinct (TestPaletteKeysUnique).
				ViewChat:        "s",
				ViewCollections: "c",
				ViewUsers:       "u",
				ViewIntake:      "i",
				ViewFind:        "f",
				ViewTasks:       "t",
				ViewQueue:       "q",
				ViewMemory:      "m",
				ViewPlans:       "l",
				ViewAgents:      "e",
				ViewOverwatch:   "o",
				ViewSearch:      "/",
				NewSession:      "n",
				RenameSession:   "r",
				Projects:        "p",
				MemoryReview:    "v",
				ViewActivity:    "a",
				ViewKanban:      "b",
			},
			Sessions: SessionsKeys{
				// session-origin-views C4: cycles inside the sessions
				// tab. "o" now also sits on command_palette.view_overwatch
				// (TUI-C2), but the palette binding resolves on the
				// chat/palette/modal key paths before the sessions view
				// ever sees a key, so the documented defaults stand (see
				// the pin note in models/sessions.go).
				OriginFilter: "o",
				GroupMode:    "g",
				Lane:         "c",
			},
		},
		Session: SessionConfig{
			AutoResume:  true,
			DefaultName: "default",
		},
		Vim: VimConfig{
			Enabled:      false,
			EscapeInsert: "jk",
			Leader:       " ",
		},
		Rendering: RenderingConfig{
			Markdown:           true,
			SyntaxHighlighting: true,
			Theme:              "monokai",
			UITheme:            DefaultUITheme,
			WordWrap:           true,
			ShowHeader:         true,
			SidebarAnimation:   true,
			TimeDisplay:        TimeDisplayDaemon,
			Sidebar: SidebarConfig{
				ShowMetrics:      true,
				ShowActivityFeed: true,
				DefaultPanel:     0,
				MetricsHistory:   30,
				ActivityFeedSize: 50,
			},
		},
		Input: InputConfig{
			EnterBehavior: "", // Empty = original behavior (Enter sends message)
			AutoExpand:    false,
		},
		Chat: ChatConfig{
			Verbosity:              "normal",
			LivenessTimeoutSeconds: 120,
		},
		STT: STTConfig{
			Engine:   "whisper",
			Language: "en",
		},
		TTS: TTSConfig{
			Enabled: false,
			Engine:  "piper",
			Voice:   "danny-medium",
		},
	}
}

// LoadClientConfig loads client configuration from disk.
// It searches in order:
// 1. .meept/client.json5 (project-local)
// 2. ~/.meept/client.json5 (user-global)
// Falls back to defaults if no config file is found.
//
// Preserved for backward compatibility with existing call sites that
// don't need the resolved on-disk path. New callers should prefer
// LoadClientConfigPath.
func LoadClientConfig() (*ClientConfig, error) {
	cfg, _ := LoadClientConfigPath()
	return cfg, nil
}

// LoadClientConfigPath mirrors LoadClientConfig but also returns the
// resolved on-disk path of the loaded config (project-local or user-global).
// When no file exists, the returned path is the user-global target
// (~/.meept/client.json5) so persistVerbosity has somewhere to write.
func LoadClientConfigPath() (*ClientConfig, string) {
	// Try project-local first
	localPath := ".meept/client.json5"
	if cfg, err := loadConfigFile(localPath); err == nil {
		return cfg, localPath
	}

	// Try user home directory
	if homeDir, err := os.UserHomeDir(); err == nil {
		homePath := filepath.Join(homeDir, ".meept", "client.json5")
		if cfg, err := loadConfigFile(homePath); err == nil {
			return cfg, homePath
		}
		// No file found — return the home path so persists have a target.
		slog.Warn("client config: no config file found, using all defaults")
		return DefaultClientConfig(), homePath
	}

	// UserHomeDir failed — fall back to a relative path so callers still work.
	slog.Warn("client config: os.UserHomeDir failed, using all defaults")
	return DefaultClientConfig(), localPath
}

// loadConfigFile loads and parses a JSON5 config file.
func loadConfigFile(path string) (*ClientConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Convert JSON5 to standard JSON using hujson
	standardJSON, err := hujson.Standardize(data)
	if err != nil {
		slog.Warn("client config: failed to parse JSON5, using defaults", "path", path, "error", err)
		return nil, err
	}

	// Start with defaults
	cfg := DefaultClientConfig()

	// Unmarshal on top of defaults to allow partial configs
	if err := json.Unmarshal(standardJSON, cfg); err != nil {
		slog.Warn("client config: failed to unmarshal, using defaults", "path", path, "error", err)
		return nil, err
	}

	// Warn about fields that may have defaulted due to missing keys
	checkClientConfigDefaults(path, cfg)

	return cfg, nil
}

// checkClientConfigDefaults logs warnings for fields that may have
// silently defaulted when the config file was missing or incomplete.
func checkClientConfigDefaults(path string, cfg *ClientConfig) {
	if cfg.Session.DefaultName == "" {
		slog.Warn("client config: using default for missing field", "field", "session.default_name", "default", "default", "path", path)
		cfg.Session.DefaultName = "default"
	}
	if cfg.Rendering.Theme == "" {
		slog.Warn("client config: using default for missing field", "field", "rendering.theme", "default", "monokai", "path", path)
		cfg.Rendering.Theme = "monokai"
	}
	if cfg.Rendering.UITheme == "" {
		slog.Warn("client config: using default for missing field", "field", "rendering.ui_theme", "default", DefaultUITheme, "path", path)
		cfg.Rendering.UITheme = DefaultUITheme
	}
	if cfg.STT.Engine == "" {
		slog.Warn("client config: using default for missing field", "field", "stt.engine", "default", "whisper", "path", path)
		cfg.STT.Engine = "whisper"
	}
	if cfg.STT.Language == "" {
		slog.Warn("client config: using default for missing field", "field", "stt.language", "default", "en", "path", path)
		cfg.STT.Language = "en"
	}
	if cfg.TTS.Engine == "" {
		slog.Warn("client config: using default for missing field", "field", "tts.engine", "default", "piper", "path", path)
		cfg.TTS.Engine = "piper"
	}
	if cfg.TTS.Voice == "" {
		slog.Warn("client config: using default for missing field", "field", "tts.voice", "default", "danny-medium", "path", path)
		cfg.TTS.Voice = "danny-medium"
	}
	if cfg.Chat.Verbosity == "" {
		slog.Warn("client config: using default for missing field", "field", "chat.verbosity", "default", "normal", "path", path)
		cfg.Chat.Verbosity = "normal"
	}
	if cfg.Chat.ScrollSpeed == 0 {
		slog.Warn("client config: using default for missing field", "field", "chat.scroll_speed", "default", 3, "path", path)
		cfg.Chat.ScrollSpeed = 3
	}
	if cfg.Chat.LivenessTimeoutSeconds < 0 {
		slog.Warn("client config: negative chat.liveness_timeout_seconds, disabling", "path", path)
		cfg.Chat.LivenessTimeoutSeconds = 0
	}
	if cfg.Keybindings.CommandMode == "" {
		slog.Warn("client config: using default for missing field", "field", "keybindings.command_mode", "default", "ctrl+x", "path", path)
		cfg.Keybindings.CommandMode = "ctrl+x"
	}
	if cfg.Keybindings.Quit == "" {
		slog.Warn("client config: using default for missing field", "field", "keybindings.quit", "default", "ctrl+c", "path", path)
		cfg.Keybindings.Quit = "ctrl+c"
	}
	if cfg.Keybindings.EscapeBehavior == "" {
		slog.Warn("client config: using default for missing field", "field", "keybindings.escape_behavior", "default", "once", "path", path)
		cfg.Keybindings.EscapeBehavior = "once"
	}
	// 2026-12-31 owner directive: ctrl+x s = sessions, ctrl+x c =
	// collections. loadClientConfig unmarshals ON TOP of DefaultClientConfig,
	// so a missing key already keeps the directive defaults; an explicit ""
	// stays "" and disables the binding (the template documents that), so
	// it must NOT be rewritten here (C-03).
}

// persistVerbosity writes chat.verbosity=<level> into the client.json5
// at path. The file is read, standardized (JSON5 → JSON via hujson),
// unmarshaled, mutated at chat.verbosity, and written back atomically.
// If path does not exist, a minimal file is created.
//
// This helper is invoked on the TUI's Ctrl+V verbosity cycle so the
// value survives restarts, mirroring the Flutter PATCH /api/v1/config/
// client path. Failure is non-fatal — callers should log and continue.
func persistVerbosity(path, level string) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read client config: %w", err)
	}
	if os.IsNotExist(err) {
		existing = []byte("{}")
	}

	stdJSON, err := hujson.Standardize(existing)
	if err != nil {
		return fmt.Errorf("parse client.json5: %w", err)
	}

	var root map[string]any
	if err := json.Unmarshal(stdJSON, &root); err != nil {
		return fmt.Errorf("unmarshal client.json5: %w", err)
	}
	if root == nil {
		root = map[string]any{}
	}

	chat, _ := root["chat"].(map[string]any)
	if chat == nil {
		chat = map[string]any{}
	}
	chat["verbosity"] = level
	root["chat"] = chat

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal client config: %w", err)
	}
	out = append(out, '\n')

	// A fresh HOME may have no ~/.meept yet — create the parent dir so a
	// first Ctrl+V verbosity persist succeeds (mirrors persistUITheme's
	// guard; without it the atomic write fails on a nonexistent dir).
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}

	tmpPath := path + ".tmp"
	//nolint:gosec // user config file; restrictive perms intended
	if err := os.WriteFile(tmpPath, out, 0o600); err != nil {
		return fmt.Errorf("write temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// persistUITheme writes rendering.ui_theme=<name> into the client.json5 at
// path. Same atomic read-standardize-mutate-write pattern as
// persistVerbosity above (leaf 03, master C3): the file is read, converted
// JSON5 → JSON via hujson, unmarshaled, mutated at rendering.ui_theme, and
// written back atomically. If path does not exist, a minimal file is
// created. Failure is reported to the caller — the /theme command must not
// claim the choice was saved when it wasn't.
func persistUITheme(path, name string) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read client config: %w", err)
	}
	if os.IsNotExist(err) {
		existing = []byte("{}")
	}

	stdJSON, err := hujson.Standardize(existing)
	if err != nil {
		return fmt.Errorf("parse client.json5: %w", err)
	}

	var root map[string]any
	if err := json.Unmarshal(stdJSON, &root); err != nil {
		return fmt.Errorf("unmarshal client.json5: %w", err)
	}
	if root == nil {
		root = map[string]any{}
	}

	rendering, _ := root["rendering"].(map[string]any)
	if rendering == nil {
		rendering = map[string]any{}
	}
	rendering["ui_theme"] = name
	root["rendering"] = rendering

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal client config: %w", err)
	}
	out = append(out, '\n')

	// A fresh HOME may have no ~/.meept yet — create the parent dir so a
	// first /theme persist succeeds (the isolated gate path never loaded a
	// config file that would have created it).
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}

	tmpPath := path + ".tmp"
	//nolint:gosec // user config file; restrictive perms intended
	if err := os.WriteFile(tmpPath, out, 0o600); err != nil {
		return fmt.Errorf("write temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil {
			return fmt.Errorf("rename: %w (temp %s also not cleaned: %v)", err, tmpPath, rmErr)
		}
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}
