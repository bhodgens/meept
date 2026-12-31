// Package configwrite provides comment- and ${VAR}-preserving JSON5 config
// editing for the meept home (design C2, issue #573).
//
// Edit applies a caller-supplied mutation to the raw document AST, so
// comments, formatting, and ${VAR} references survive byte-for-byte outside
// the edited nodes. Writes are atomic (temp in the same directory + rename),
// mode 0600, with a <file>.bak backup of the previous content.
package configwrite

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/tailscale/hujson"
)

// QuoteBareKeys double-quotes bare JSON5 object keys so hujson accepts
// documents that use unquoted member names (JSON5 proper, but hujson is
// HuJSON and rejects them). String literals and comments pass through
// verbatim; values in non-member position are untouched.
func QuoteBareKeys(content string) string {
	var b strings.Builder
	b.Grow(len(content))
	i := 0
	for i < len(content) {
		c := content[i]
		switch {
		case c == '"':
			// String literal: copy verbatim (handles escapes).
			start := i
			i++
			for i < len(content) && content[i] != '"' {
				if content[i] == '\\' {
					i++
				}
				if i < len(content) {
					i++
				}
			}
			if i < len(content) {
				i++ // closing quote
			}
			b.WriteString(content[start:i])
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			start := i
			for i < len(content) && content[i] != '\n' {
				i++
			}
			b.WriteString(content[start:i])
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			start := i
			i += 2
			for i+1 < len(content) && (content[i] != '*' || content[i+1] != '/') {
				i++
			}
			if i+1 < len(content) {
				i += 2
			} else {
				i = len(content)
			}
			b.WriteString(content[start:i])
		case isIdentStart(c):
			start := i
			for i < len(content) && isIdentPart(content[i]) {
				i++
			}
			word := content[start:i]
			// Member-name position: prev non-space is '{' or ',' and the
			// next non-space is ':'. Everything else (true/false/null in
			// value position) passes through.
			if nextNonSpace(content, i) == ':' {
				switch prevNonSpace(content, start) {
				case '{', ',':
					b.WriteByte('"')
					b.WriteString(word)
					b.WriteByte('"')
					continue
				}
			}
			b.WriteString(word)
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '-'
}

func nextNonSpace(data string, i int) byte {
	for i < len(data) {
		switch data[i] {
		case ' ', '	', '\r', '\n':
			i++
		default:
			return data[i]
		}
	}
	return 0
}

func prevNonSpace(data string, i int) byte {
	for i > 0 {
		i--
		switch data[i] {
		case ' ', '	', '\r', '\n':
			continue
		default:
			return data[i]
		}
	}
	return 0
}

// Path resolves name inside the meept home ($MEEPT_HOME when set, else
// ~/.meept). It creates the home directory at mode 0700 when missing.
func Path(name string) string {
	home := meeptHome()
	if err := os.MkdirAll(home, 0o700); err != nil {
		slog.Warn("configwrite: failed to create meept home", "path", home, "error", err)
	}
	return filepath.Join(home, name)
}

// meeptHome mirrors config.MeeptHome's resolution locally so this package
// stays free of higher-level imports.
func meeptHome() string {
	if override := strings.TrimSpace(os.Getenv("MEEPT_HOME")); override != "" {
		if override == "~" {
			if h, err := os.UserHomeDir(); err == nil {
				return h
			}
			return override
		}
		if strings.HasPrefix(override, "~/") {
			if h, err := os.UserHomeDir(); err == nil {
				return filepath.Join(h, override[2:])
			}
		}
		return override
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".meept"
	}
	return filepath.Join(h, ".meept")
}

// Edit parses the raw JSON5 document at path, applies fn to its syntax tree,
// and writes the packed result back atomically at mode 0600. When the content
// changed, the previous raw bytes are saved to <path>.bak. Comments and
// ${VAR} text are preserved: the file is never expanded or re-marshaled from a
// loaded struct.
func Edit(path string, fn func(*hujson.Value) error) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("configwrite: read %s: %w", path, err)
	}
	v, err := hujson.Parse([]byte(QuoteBareKeys(string(raw))))
	if err != nil {
		return fmt.Errorf("configwrite: parse %s: %w", path, err)
	}
	if err := fn(&v); err != nil {
		return fmt.Errorf("configwrite: edit %s: %w", path, err)
	}
	out := v.Pack()
	if bytes.Equal(out, raw) {
		return nil
	}
	if err := writeBackup(path, raw); err != nil {
		return err
	}
	if err := atomicWrite(path, out); err != nil {
		return err
	}
	return nil
}

// writeBackup saves raw to <path>.bak at mode 0600.
func writeBackup(path string, raw []byte) error {
	bak := path + ".bak"
	if err := os.WriteFile(bak, raw, 0o600); err != nil {
		return fmt.Errorf("configwrite: write backup %s: %w", bak, err)
	}
	if err := os.Chmod(bak, 0o600); err != nil {
		return fmt.Errorf("configwrite: chmod backup %s: %w", bak, err)
	}
	return nil
}

// atomicWrite writes data to a temp file in path's directory, chmods it to
// 0600, and renames it over path. No temp file is left behind on failure.
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".configwrite-*.tmp")
	if err != nil {
		return fmt.Errorf("configwrite: create temp for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
				slog.Debug("configwrite: remove temp failed", "path", tmpPath, "error", err)
			}
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		if cerr := tmp.Close(); cerr != nil {
			slog.Debug("configwrite: close temp failed", "path", tmpPath, "error", cerr)
		}
		return fmt.Errorf("configwrite: chmod temp for %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		if cerr := tmp.Close(); cerr != nil {
			slog.Debug("configwrite: close temp failed", "path", tmpPath, "error", cerr)
		}
		return fmt.Errorf("configwrite: write temp for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("configwrite: close temp for %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("configwrite: rename temp to %s: %w", path, err)
	}
	cleanup = false
	return nil
}
