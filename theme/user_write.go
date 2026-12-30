package theme

// User theme writer (palette editor HTTP surface).
//
// SaveUserVariant persists one validated user variant into <dir>/theme.json5,
// preserving the C6 merge rules: the incoming variant is checked with the same
// rules LoadUser enforces (name pattern, exact FrozenRoles set, #RRGGBB hexes),
// merged over the currently valid user variants (same name replaced, invalid
// existing entries already dropped by LoadUser), and written atomically
// (0600 temp file in dir + fsync + rename). Registry()'s sync.Once cache is
// deliberately untouched.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ErrInvalidUserVariant is wrapped by SaveUserVariant when the caller-supplied
// variant name or role map violates the C6 rules (not a filesystem failure).
// HTTP surfaces map it to 400; anything else is a 500.
var ErrInvalidUserVariant = errors.New("theme: invalid user variant")

// orderedRoles marshals a role map in FrozenRoles order so the file is stable
// byte-for-byte across saves regardless of map iteration order.
type orderedRoles map[string]string

func (o orderedRoles) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, r := range FrozenRoles {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(o[r])
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// SaveUserVariant validates [name] and [roles] under the C6 user-variant rules
// and writes them into <dir>/theme.json5, merged with the existing valid user
// variants (same name replaced, invalid existing entries dropped). The write
// is atomic: dir is created (0700) if absent, a 0600 temp file is written in
// dir with 2-space-indented JSON in stable role order, fsynced, and renamed
// over the target. The temp file is removed on any failure.
//
// Returns an error wrapping ErrInvalidUserVariant when validation fails; any
// other error is a filesystem failure.
func SaveUserVariant(dir, name string, roles map[string]string) error {
	if reason := validateUserVariant(name, roles); reason != "" {
		return fmt.Errorf("%w: %s", ErrInvalidUserVariant, reason)
	}
	if dir == "" {
		return errors.New("theme: meept home directory is empty")
	}

	// Reuse LoadUser so malformed files and invalid existing variants are
	// tolerated exactly like the read path (C6: siblings survive).
	merged, _ := LoadUser(dir)
	if merged == nil {
		merged = make(Tokens)
	}
	// Copy the role map so later caller mutations cannot affect the merge.
	cp := make(map[string]string, len(roles))
	for r, h := range roles {
		cp[r] = h
	}
	merged[name] = cp

	// Map keys are emitted sorted by encoding/json; wrap each variant's roles
	// in orderedRoles so role order is FrozenRoles order.
	doc := make(map[string]orderedRoles, len(merged))
	for v, rs := range merged {
		doc[v] = orderedRoles(rs)
	}
	names := make([]string, 0, len(doc))
	for v := range doc {
		names = append(names, v)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, v := range names {
		kb, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("theme: encode variant name: %w", err)
		}
		rb, err := json.MarshalIndent(doc[v], "  ", "  ")
		if err != nil {
			return fmt.Errorf("theme: encode variant %q: %w", v, err)
		}
		buf.WriteString("  ")
		buf.Write(kb)
		buf.WriteString(": ")
		buf.Write(rb)
		if i < len(names)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("}\n")

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("theme: create theme dir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".theme-*.tmp")
	if err != nil {
		return fmt.Errorf("theme: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		if cerr := tmp.Close(); cerr != nil && !errors.Is(cerr, os.ErrClosed) {
			fmt.Fprintf(os.Stderr, "theme: close temp file %s: %v\n", tmpName, cerr)
		}
		removeTemp(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("theme: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		cleanup()
		return fmt.Errorf("theme: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("theme: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		removeTemp(tmpName)
		return fmt.Errorf("theme: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(dir, userThemeFileName)); err != nil {
		removeTemp(tmpName)
		return fmt.Errorf("theme: rename temp file: %w", err)
	}
	return nil
}

// removeTemp deletes a leftover temp file, reporting failures that are more
// serious than "already gone" instead of silently discarding them.
func removeTemp(name string) {
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "theme: remove temp file %s: %v\n", name, err)
	}
}
