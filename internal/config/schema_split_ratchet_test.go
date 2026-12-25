package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// Ratchet test for the schema.go split (plan 20261220-godfiles, leaf #251).
//
// schema.go currently holds the entire Config surface and several thousand
// lines of defaults/validation. The split moves the bulk into schema_*.go
// sibling files and leaves schema.go as the thin type spine. These assertions
// are RED until that split lands: they pin the intended end state so the split
// cannot silently regress afterwards.
const (
	ratchetSchemaFileMaxLines = 200
	ratchetSchemaPartMaxLines = 1500
	// 76: +N8n block (plan 20261224-n8n-promotion leaf 09, C9) — same
	// bump convention as the hygiene block (ed72af501).
	ratchetConfigFieldCount = 76
)

// configPackageDir resolves internal/config from this test file's own path so
// the size checks do not depend on the test runner's working directory.
func configPackageDir(t *testing.T) string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("ratchet: runtime.Caller failed; cannot locate internal/config")
	}
	return filepath.Dir(thisFile)
}

func countLines(t *testing.T, path string) int {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ratchet: reading %s: %v", path, err)
	}
	return bytes.Count(content, []byte("\n"))
}

// TestSchemaSplitRatchet pins the post-split shape of internal/config.
func TestSchemaSplitRatchet(t *testing.T) {
	dir := configPackageDir(t)

	t.Run("schema.go is the thin spine", func(t *testing.T) {
		path := filepath.Join(dir, "schema.go")
		lines := countLines(t, path)
		if lines > ratchetSchemaFileMaxLines {
			t.Fatalf("schema.go is %d lines, limit is %d: the Config surface must live in schema_*.go sibling files (plan 20261220-godfiles, leaf #251)", lines, ratchetSchemaFileMaxLines)
		}
	})

	t.Run("schema_*.go parts stay bounded", func(t *testing.T) {
		parts, err := filepath.Glob(filepath.Join(dir, "schema_*.go"))
		if err != nil {
			t.Fatalf("ratchet: globbing schema_*.go in %s: %v", dir, err)
		}
		// No parts exist before the split; this passes vacuously on purpose.
		for _, part := range parts {
			lines := countLines(t, part)
			if lines > ratchetSchemaPartMaxLines {
				t.Errorf("%s is %d lines, limit is %d per split part (plan 20261220-godfiles, leaf #251)", filepath.Base(part), lines, ratchetSchemaPartMaxLines)
			}
		}
	})

	t.Run("DefaultConfig validates", func(t *testing.T) {
		if err := DefaultConfig().ValidateAll(); err != nil {
			t.Fatalf("DefaultConfig().ValidateAll() = %v, want nil", err)
		}
	})

	t.Run("Config field and json tag pin", func(t *testing.T) {
		typ := reflect.TypeOf(Config{})
		if got := typ.NumField(); got != ratchetConfigFieldCount {
			t.Fatalf("Config has %d fields, want %d (plan 20261220-godfiles, leaf #251)", got, ratchetConfigFieldCount)
		}

		seen := make(map[string]string, typ.NumField())
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			tag, ok := field.Tag.Lookup("json")
			if !ok {
				t.Fatalf("Config.%s has no json tag", field.Name)
			}
			name := tag
			if comma := strings.Index(tag, ","); comma >= 0 {
				name = tag[:comma]
			}
			if name == "" {
				t.Fatalf("Config.%s has an empty json tag name (tag %q)", field.Name, tag)
			}
			if prev, dup := seen[name]; dup {
				t.Fatalf("Config.%s and Config.%s share json name %q", prev, field.Name, name)
			}
			seen[name] = field.Name
		}
	})
}
