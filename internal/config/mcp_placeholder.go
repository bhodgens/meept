package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/tailscale/hujson"
)

// Issue #332 (secret persistence): LoadJSON5 runs ExpandEnvVars over the
// raw file, so a struct decoded through it carries MATERIALIZED header/env
// values. Any save path that marshals such a struct back into
// mcp_servers.json5 persists plaintext credentials where the operator wrote
// a ${VAR} placeholder — the first GUI/TUI toggle of an http entry silently
// did exactly that.
//
// Mechanism (owner-ruled "surgical" option — no fragile value
// re-externalization): the placeholder lane decodes the RAW (un-expanded)
// JSON5 while replacing every env-reference token inside string VALUES
// with a reversible sentinel string. The sentinel rides through struct
// mutation untouched; the placeholder-preserving save swaps each sentinel
// back to its literal token text. ${VAR} placeholders therefore survive
// every save round-trip unchanged, while normal LoadMCPConfig keeps its
// expand-at-boot semantics for the runtime lane.

// sentinelPrefix marks a placeholder sentinel string. The marker token text
// rides base64url-encoded inside it, so no JSON escaping or user value can
// forge or damage a sentinel (base64url never yields '~', and the
// prefix/suffix pair delimits unambiguously).
const (
	sentinelPrefix = "~MEEPT_PH:"
	sentinelSuffix = "~"
)

func placeholderSentinel(token string) string {
	return sentinelPrefix + base64.RawURLEncoding.EncodeToString([]byte(token)) + sentinelSuffix
}

// LoadMCPConfigPlaceholderPreserving is the save-lane loader: same contract
// as LoadMCPConfig (missing file -> empty config, no error) except env
// references (${VAR}, ${VAR:-default}, $VAR, and ${secret:...}) survive as
// sentinel strings instead of materializing secret values.
func LoadMCPConfigPlaceholderPreserving(path string) (*MCPServersConfig, error) {
	path = expandPath(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &MCPServersConfig{Servers: []mcp.ServerConfig{}}, nil
		}
		return nil, fmt.Errorf("failed to load MCP config: %w", err)
	}
	// Same JSON5 tolerance as LoadJSON5 (bare keys, comments, trailing
	// commas) but WITHOUT ExpandEnvVars — the point of this lane is that
	// the raw token text never gets resolved here. preprocessDurations is
	// skipped: the MCP schema has no duration fields, and a sentinel
	// string is inert under it anyway.
	stdJSON, err := hujson.Standardize([]byte(quoteBareKeys(string(data))))
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON5 config %s: %w", path, err)
	}
	stdJSON, err = sentinelifyEnvTokens(stdJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to preserve env placeholders in %s: %w", path, err)
	}
	var cfg MCPServersConfig
	if err := json.Unmarshal(stdJSON, &cfg); err != nil {
		return nil, wrapJSONUnmarshalError(err, path)
	}
	return &cfg, nil
}

// SaveMCPConfigPlaceholderPreserving marshals cfg, restores every
// placeholder sentinel in the output back to its literal env-reference
// token text, validates the result, and writes atomically like
// SaveMCPConfig. A cfg that never went through the preserving loader
// carries no sentinels and delegates to SaveMCPConfig unchanged.
func SaveMCPConfigPlaceholderPreserving(path string, cfg *MCPServersConfig) error {
	path = expandPath(path)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal MCP config: %w", err)
	}
	if !bytes.Contains(data, []byte(sentinelPrefix)) {
		// No placeholders in play: identical bytes to the plain path.
		return SaveMCPConfig(path, cfg)
	}
	data, err = restorePlaceholderSentinels(data)
	if err != nil {
		return fmt.Errorf("failed to restore MCP placeholders: %w", err)
	}
	// Non-silent failure modes: no minted sentinel may survive and the
	// result must still parse — refusing the save beats writing a
	// corrupted or sentinel-bearing file. (User-typed lookalikes that
	// are not valid sentinels pass through and do NOT trip this.)
	if hasRealSentinel(data) {
		return fmt.Errorf("failed to restore MCP placeholders: sentinel residue in output")
	}
	if !json.Valid(data) {
		return fmt.Errorf("failed to restore MCP placeholders: output is not valid JSON")
	}
	data = append(data, '\n')
	return writeMCPConfigAtomic(path, data)
}

// writeMCPConfigAtomic writes data to path via a temp file + rename
// (POSIX atomic), 0600 because the file may contain credential placeholders.
func writeMCPConfigAtomic(path string, data []byte) error {
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("failed to write MCP config temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if removeErr := os.Remove(tmpPath); removeErr != nil && !os.IsNotExist(removeErr) {
			return fmt.Errorf("failed to rename MCP config into place (cleanup also failed: %w): %w", removeErr, err)
		}
		return fmt.Errorf("failed to rename MCP config into place: %w", err)
	}
	return nil
}

// hasRealSentinel reports whether data contains a sentinel the lane minted:
// "~MEEPT_PH:" followed by a non-empty base64url payload terminated by '~'.
// User-typed lookalikes that fail to decode never match.
func hasRealSentinel(data []byte) bool {
	s := string(data)
	for {
		k := strings.Index(s, sentinelPrefix)
		if k < 0 {
			return false
		}
		tail := s[k+len(sentinelPrefix):]
		if end := strings.Index(tail, sentinelSuffix); end >= 0 {
			if tok, err := base64.RawURLEncoding.DecodeString(tail[:end]); err == nil && len(tok) > 0 {
				return true
			}
		}
		s = tail
	}
}

// sentinelifyEnvTokens walks a strict-JSON document and replaces every
// env-reference token found inside string VALUES with its sentinel.
// Member names are never rewritten (config keys are not env refs). Values
// are decoded before matching and re-encoded after, so JSON escapes in the
// source cannot skew the match against what ExpandEnvVars would have seen.
func sentinelifyEnvTokens(data []byte) ([]byte, error) {
	return rewriteJSONStringValues(data, func(value string) (string, bool, error) {
		if !envVarPattern.MatchString(value) {
			return value, false, nil
		}
		return envVarPattern.ReplaceAllStringFunc(value, placeholderSentinel), true, nil
	})
}

// restorePlaceholderSentinels replaces every sentinel substring in the
// marshaled document with the token text it encodes, re-escaping the
// surrounding string as needed.
func restorePlaceholderSentinels(data []byte) ([]byte, error) {
	return rewriteJSONStringValues(data, func(value string) (string, bool, error) {
		if !strings.Contains(value, sentinelPrefix) {
			return value, false, nil
		}
		var sb strings.Builder
		rest := value
		for {
			k := strings.Index(rest, sentinelPrefix)
			if k < 0 {
				sb.WriteString(rest)
				break
			}
			sb.WriteString(rest[:k])
			tail := rest[k+len(sentinelPrefix):]
			// base64url payloads never contain '~', so the first '~' past
			// the prefix closes the sentinel (the prefix starts with the
			// suffix character, hence searching only in tail).
			end := strings.Index(tail, sentinelSuffix)
			if end >= 0 {
				payload := tail[:end]
				if tok, err := base64.RawURLEncoding.DecodeString(payload); err == nil && len(tok) > 0 {
					sb.Write(tok)
					rest = tail[end+len(sentinelSuffix):]
					continue
				}
			}
			// Not a sentinel we minted (user-typed lookalike): emit the
			// prefix verbatim one byte at a time and keep scanning so a
			// real sentinel could still start inside the lookalike tail.
			sb.WriteByte(sentinelPrefix[0])
			rest = rest[k+1:]
		}
		return sb.String(), true, nil
	})
}

// rewriteJSONStringValues tokenizes a strict-JSON document, hands every
// string VALUE (not object member names) decoded to fn, and replaces the
// literal with fn's result when it reports a change. All other bytes pass
// through verbatim.
func rewriteJSONStringValues(data []byte, fn func(value string) (string, bool, error)) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(len(data))
	i := 0
	for i < len(data) {
		c := data[i]
		if c != '"' {
			out.WriteByte(c)
			i++
			continue
		}
		// String literal [start, i): i is one past the closing quote.
		start := i
		i++
		for i < len(data) {
			if data[i] == '\\' {
				i += 2
				continue
			}
			if data[i] == '"' {
				i++
				break
			}
			i++
		}
		if i > len(data) {
			i = len(data)
		}
		if i < start+2 || data[i-1] != '"' {
			// Unterminated literal at EOF: pass through; json.Valid or
			// the unmarshal reports the real error downstream.
			out.Write(data[start:i])
			continue
		}
		var decoded string
		if err := json.Unmarshal(data[start:i], &decoded); err != nil {
			// Not a decodable JSON string (should not happen in a
			// standardized document): pass verbatim.
			out.Write(data[start:i])
			continue
		}
		// Member-name detection: a string followed (after whitespace) by
		// ':' is a key — keys are never rewritten.
		if j := skipJSONSpaceBytes(data, i); j < len(data) && data[j] == ':' {
			out.Write(data[start:i])
			continue
		}
		newVal, changed, err := fn(decoded)
		if err != nil {
			return nil, err
		}
		if !changed {
			out.Write(data[start:i])
			continue
		}
		enc, err := json.Marshal(newVal)
		if err != nil {
			return nil, err
		}
		out.Write(enc)
	}
	return out.Bytes(), nil
}

// skipJSONSpaceBytes skips ASCII JSON whitespace from i.
func skipJSONSpaceBytes(data []byte, i int) int {
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}
