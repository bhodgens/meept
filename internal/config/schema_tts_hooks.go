package config

import "time"

// LocalConfig holds the local voice leg sub-block (voice.local, local-leg
// plan CL4). The local leg is opt-in: Enabled must be true before any local
// session opens. Empty provider/model/voice fields fall back to the global
// voice.* values at selection time; BargeInRms 3000 comes from
// DefaultConfig.
type LocalConfig struct {
	Enabled     bool   `json:"enabled"      toml:"enabled"`
	STTProvider string `json:"stt_provider" toml:"stt_provider"`
	TTSProvider string `json:"tts_provider" toml:"tts_provider"`
	TTSModel    string `json:"tts_model"    toml:"tts_model"`
	TTSVoice    string `json:"tts_voice"    toml:"tts_voice"`
	BargeInRms  int    `json:"barge_in_rms" toml:"barge_in_rms"`
	Name        string `json:"name"         toml:"name"`
	// RecordAudio keeps the local CLI's default-on call recording
	// (C-O10/A6, plan 20261128-voice-omni-leg). DEFAULT TRUE: it
	// preserves the shipped default-on recording of commit 85bf112bb
	// byte-identically (docs/workflows/voice.md recording section).
	// An explicit false suppresses the default dir; the CLI's
	// `--record DIR` / `--no-record` flags keep precedence over this
	// config (flag > config-off > default-on) — record > default >
	// off, resolvedRecordDir.
	RecordAudio bool `json:"record_audio" toml:"record_audio"`
}

// PiperTTSConfig holds Piper TTS engine settings.
type PiperTTSConfig struct {
	BinPath    string `json:"bin_path"   toml:"bin_path"`
	ModelPath  string `json:"model_path" toml:"model_path"`
	ConfigPath string `json:"config_path" toml:"config_path"`
	Speaker    string `json:"speaker"    toml:"speaker"` // for multi-speaker models
}

// TTSPlaybackConfig holds audio playback settings.
type TTSPlaybackConfig struct {
	Volume      float64 `json:"volume"       toml:"volume"`       // 0.0 to 1.0
	Rate        float64 `json:"rate"         toml:"rate"`         // 0.5 to 2.0
	AudioDevice string  `json:"audio_device" toml:"audio_device"` // empty = system default
}

// TTSBehaviorConfig holds TTS behavior settings.
type TTSBehaviorConfig struct {
	ReadOwnMessages   bool `json:"read_own_messages"   toml:"read_own_messages"`
	InterruptOnNewMsg bool `json:"interrupt_on_new_msg" toml:"interrupt_on_new_msg"`
	QueueMessages     bool `json:"queue_messages"      toml:"queue_messages"`
	MaxQueueSize      int  `json:"max_queue_size"      toml:"max_queue_size"`
}

// HooksConfig holds configuration for all agent hooks.
type HooksConfig struct {
	FileWatcher FileWatcherHookConfig `json:"file_watcher" toml:"file_watcher"`
	// HTTP holds zero or more HTTP hook configurations. Each entry is
	// wired as a session-start/session-end hook at daemon startup.
	HTTP []HTTPHookConfig `json:"http,omitempty" toml:"http,omitempty"`
}

// FileWatcherHookConfig controls the file watcher hook that monitors the
// filesystem for file changes and invokes a callback when matching files
// are created, modified, renamed, or deleted.
type FileWatcherHookConfig struct {
	// Enabled turns the file watcher hook on or off.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Pattern is a filepath.Match-style glob applied to file names.
	// Empty string matches all files.
	Pattern    string        `json:"pattern" toml:"pattern"`
	Debounce   time.Duration `json:"debounce" toml:"debounce"`
	Ignore     []string      `json:"ignore" toml:"ignore"`
	WatchedDir string        `json:"watched_dir" toml:"watched_dir"`

	// Async, when true, runs the file-changed callback in a background
	// goroutine so the watcher never blocks on callback I/O.
	Async bool `json:"async,omitempty"`

	// AsyncRewake, when true (Async must also be true), publishes a
	// hook.async_rewake bus signal after the async callback finishes so
	// the agent loop can wake up and react to the file change. Since the
	// loop keeps its own watcher, its consumer treats the signal (whose
	// session_id is typically empty) as a broadcast to itself.
	AsyncRewake bool `json:"async_rewake,omitempty"`
}

// HTTPHookConfig mirrors agent.HTTPHookConfig for JSON-based config loading.
// On daemon startup the entries are converted to agent.HTTPHookConfig values
// and wired as session lifecycle hooks. Keeping a parallel struct avoids an
// import cycle between internal/config and internal/agent.
type HTTPHookConfig struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Timeout time.Duration     `json:"timeout"`

	// RetryCount controls per-execution retry behavior with a three-way
	// contract. It is a pointer so the JSON surface can distinguish an
	// absent key from an explicit 0:
	//
	//   omitted (nil) → default of 3 retries (matches Job MaxRetries in
	//     internal/queue/job.go and retry_recovery.go)
	//   0             → zero retries: exactly one attempt, no backoff
	//   -1            → unlimited retries (the loop only bails via
	//     context cancellation or a non-retryable error)
	//   n             → n retries (n+1 total attempts)
	//
	// Previously a plain int without a toml tag: TOML loads could not bind
	// `retry_count` at all (go-toml matches by tag; the field-name fallback
	// cannot bridge the underscore), so only JSON5 users could set it — and
	// an explicit 0 was silently remapped to 3 by the hook constructor.
	RetryCount *int `json:"retry_count,omitempty" toml:"retry_count"`

	// AllowedURLs are regex patterns the hook URL must match before any
	// request is sent (H9, bughunt 2026-09-03: the only production
	// NewHTTPHook call passed a nil allowlist, so every configured hook
	// failed "not in allowlist" before reaching the wire). When empty, the
	// daemon wiring auto-allows the hook's OWN url — the operator already
	// pinned the exact destination in config, which is the tighter of the
	// two safe defaults.
	AllowedURLs []string `json:"allowed_urls,omitempty"`

	// Async runs the HTTP request in a background goroutine.
	Async bool `json:"async,omitempty"`
	// AsyncRewake publishes a hook.async_rewake bus signal after successful
	// async completion. The agent loop subscribes to this topic and injects
	// a wake into the conversation whose ID matches the payload's
	// session_id (session hooks stamp it from the lifecycle state).
	AsyncRewake bool `json:"async_rewake,omitempty"`
}
