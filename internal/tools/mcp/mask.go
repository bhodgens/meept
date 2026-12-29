package mcp

// Read-surface secret masking for MCP server status payloads (F4-mask /
// A1+B-M1 / delta-C C-06).
//
// An MCP server entry carries credentials in four shapes, and every read
// surface that lists servers must blank all four:
//
//   - config.headers — HTTP transport auth headers (Authorization bearer
//     tokens, X-Api-Key, ...);
//   - config.env — stdio transport secrets (GITHUB_TOKEN, SLACK_BOT_TOKEN,
//     BRAVE_API_KEY, ...);
//   - config.url — HTTP transport URLs that embed userinfo
//     (https://user:token@host/mcp) — the userinfo is a credential;
//   - config.command — stdio argv that carries a credential as a flag value
//     (`npx -y some-server --api-key sk-...`).
//
// The walker is transport-independent: the HTTP handlers and the mcp.list /
// mcp.set_enabled RPC handlers all pass their payload through
// MaskServerStatusSecrets, so one implementation covers both (C-06 was that
// only the HTTP read paths masked, and only the first two shapes). KEY names
// and the scheme/host of a URL stay visible — operators need to know WHICH
// credential a server uses and which endpoint it points at. Any shape the
// walker does not understand is returned unchanged: masking is best-effort
// and never turns a listing into a request failure.

import (
	"encoding/json"
	"net/url"
	"strings"
)

// SecretMask is the replacement served in place of a credential value.
const SecretMask = "***"

// secretCommandFlags names the stdio argv flags whose VALUE is a credential.
// Matched case-insensitively as the whole flag name or as its final
// hyphen/underscore-separated segment, so `--api-key`, `--github-token`,
// `--client_secret` and `--db-password` match while `--max-tokens`,
// `--token-file` (a path) and `--secret-dir` do not.
var secretCommandFlags = []string{
	"token",
	"api-key",
	"apikey",
	"api_key",
	"access-key",
	"auth-key",
	"secret",
	"password",
	"passwd",
}

// MaskServerStatusEntry returns a copy of entry whose Config carries the
// masked credentials (see the package comment above). The maps and the argv
// slice are COPIED, never blanked in place: ServerStatusEntry.Config aliases
// the manager's live config (Manager.AllServerStatuses /
// Manager.ServerStatus hand back the struct as stored), so an in-place mask
// would rewrite the running server's own credentials.
func MaskServerStatusEntry(entry ServerStatusEntry) ServerStatusEntry {
	entry.Config = maskServerConfig(entry.Config)
	return entry
}

// MaskServerStatusEntries masks a slice returned by Manager.AllServerStatuses.
func MaskServerStatusEntries(entries []ServerStatusEntry) []ServerStatusEntry {
	if entries == nil {
		return nil
	}
	masked := make([]ServerStatusEntry, len(entries))
	for i, entry := range entries {
		masked[i] = MaskServerStatusEntry(entry)
	}
	return masked
}

// maskServerConfig copies cfg with every credential-bearing value masked.
// Empty/nil maps and argv slices are preserved as-is so the JSON shape is
// unchanged.
func maskServerConfig(cfg ServerConfig) ServerConfig {
	cfg.Headers = maskedStringMap(cfg.Headers)
	cfg.Env = maskedStringMap(cfg.Env)
	cfg.URL = maskURLUserinfo(cfg.URL)
	if len(cfg.Command) > 0 {
		argv := make([]string, len(cfg.Command))
		copy(argv, cfg.Command)
		maskCommandFlagValues(argv)
		cfg.Command = argv
	}
	return cfg
}

// maskedStringMap returns a same-length copy with every value replaced;
// nil and empty maps are returned unchanged.
func maskedStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return in
	}
	out := make(map[string]string, len(in))
	for k := range in {
		out[k] = SecretMask
	}
	return out
}

// MaskServerStatusSecrets returns a JSON-generic copy of an MCP server-status
// payload with every credential-bearing value replaced by SecretMask. It
// accepts anything that marshals to JSON — the {"servers": [...]} list
// envelope and a bare ServerStatusEntry (the mcp.set_enabled reply) both
// work. A payload that cannot be re-encoded is returned unchanged.
func MaskServerStatusSecrets(result any) any {
	data, err := json.Marshal(result)
	if err != nil {
		return result
	}
	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return result
	}
	maskStatusTree(generic)
	return generic
}

// maskStatusTree walks a decoded JSON tree, masking every object's
// "config"->{"headers","env"} values and scrubbing the credential halves of
// "config"->"url" and "config"->"command". Recurses into nested objects and
// arrays so both the list envelope and a bare entry are covered.
func maskStatusTree(v any) {
	switch node := v.(type) {
	case map[string]any:
		if cfg, ok := node["config"].(map[string]any); ok {
			maskStringMapValues(cfg["headers"])
			maskStringMapValues(cfg["env"])
			if raw, ok := cfg["url"].(string); ok {
				cfg["url"] = maskURLUserinfo(raw)
			}
			if args, ok := cfg["command"].([]any); ok {
				maskCommandSecrets(args)
			}
		}
		for _, child := range node {
			maskStatusTree(child)
		}
	case []any:
		for _, child := range node {
			maskStatusTree(child)
		}
	}
}

// maskStringMapValues blanks every value of a decoded string map in place;
// nil/absent maps and non-map shapes pass through.
func maskStringMapValues(v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	for k := range m {
		m[k] = SecretMask
	}
}

// maskURLUserinfo replaces the userinfo of a URL with SecretMask, keeping
// scheme, host, port, path and query. URLs without userinfo (and unparsable
// ones) are returned unchanged.
func maskURLUserinfo(raw string) string {
	if raw == "" || !strings.Contains(raw, "@") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User(SecretMask)
	return u.String()
}

// maskCommandSecrets blanks the value of every credential flag in a decoded
// argv array, in both `--flag value` and `--flag=value` forms.
func maskCommandSecrets(args []any) {
	strs := make([]string, len(args))
	idx := make([]int, 0, len(args))
	for i, a := range args {
		s, ok := a.(string)
		if !ok {
			continue
		}
		strs[i] = s
		idx = append(idx, i)
	}
	masked := make([]string, len(strs))
	copy(masked, strs)
	maskCommandFlagValues(masked)
	for _, i := range idx {
		args[i] = masked[i]
	}
}

// maskCommandFlagValues blanks the value of every credential flag in a typed
// argv slice, in both `--flag value` and `--flag=value` forms. Flags whose
// name merely CONTAINS a secret word (--max-tokens) are left alone.
func maskCommandFlagValues(args []string) {
	for i := 0; i < len(args); i++ {
		name, _, hasEq := strings.Cut(args[i], "=")
		if !isSecretFlag(name) {
			continue
		}
		if hasEq {
			args[i] = name + "=" + SecretMask
			continue
		}
		if i+1 < len(args) {
			args[i+1] = SecretMask
			i++
		}
	}
}

// isSecretFlag reports whether an argv token names a credential flag.
func isSecretFlag(token string) bool {
	if !strings.HasPrefix(token, "-") {
		return false
	}
	name := strings.ToLower(strings.TrimLeft(token, "-"))
	if name == "" {
		return false
	}
	for _, needle := range secretCommandFlags {
		if name == needle || strings.HasSuffix(name, "-"+needle) || strings.HasSuffix(name, "_"+needle) {
			return true
		}
	}
	return false
}
