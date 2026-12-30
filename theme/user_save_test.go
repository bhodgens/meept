package theme

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// saveFullRoles builds a complete valid role map from the live FrozenRoles
// list so fixtures track role-set growth automatically.
func saveFullRoles(base byte) map[string]string {
	const digits = "0123456789ABCDEF"
	roles := make(map[string]string, len(FrozenRoles))
	for i, r := range FrozenRoles {
		v := (base + byte(i*7)) & 0xFF
		roles[r] = "#" + string([]byte{
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[v&0xF], digits[(v>>4)&0xF],
		})
	}
	return roles
}

func TestSaveUserVariant_SavesAndMerges(t *testing.T) {
	dir := t.TempDir()
	// Seed an existing valid variant plus an invalid one; the invalid one
	// must be dropped by the merge, the valid one preserved.
	seed := Tokens{
		"existing": saveFullRoles(0x10),
		"BAD NAME": saveFullRoles(0x20), // invalid name
		"partial":  {"primary": "#112233"},
	}
	data, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, userThemeFileName), data, 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	roles := saveFullRoles(0x30)
	if err := SaveUserVariant(dir, "my-theme", roles); err != nil {
		t.Fatalf("SaveUserVariant: %v", err)
	}

	got, err := LoadUser(dir)
	if err != nil {
		t.Fatalf("LoadUser: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadUser returned %d variants (%v), want 2 (existing + my-theme; invalid dropped)", len(got), got.Names())
	}
	if got["existing"]["primary"] != seed["existing"]["primary"] {
		t.Errorf("existing variant clobbered: %q, want %q", got["existing"]["primary"], seed["existing"]["primary"])
	}
	for r, want := range roles {
		if got["my-theme"][r] != want {
			t.Errorf("my-theme.%s = %q, want %q", r, got["my-theme"][r], want)
		}
	}
}

func TestSaveUserVariant_ReplacesSameName(t *testing.T) {
	dir := t.TempDir()
	first := saveFullRoles(0x01)
	second := saveFullRoles(0x02)
	if err := SaveUserVariant(dir, "dup", first); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if err := SaveUserVariant(dir, "dup", second); err != nil {
		t.Fatalf("second save: %v", err)
	}
	got, _ := LoadUser(dir)
	if len(got) != 1 {
		t.Fatalf("variants = %v, want just dup", got.Names())
	}
	for r, want := range second {
		if got["dup"][r] != want {
			t.Errorf("dup.%s = %q, want replaced %q", r, got["dup"][r], want)
		}
	}
}

func TestSaveUserVariant_RejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	good := saveFullRoles(0x44)
	badName := strings.Repeat("x", 33)
	shortRoles := map[string]string{"primary": "#112233"}
	unknownRole := saveFullRoles(0x55)
	unknownRole["nope"] = "#112233"
	delete(unknownRole, "primary")
	badHex := saveFullRoles(0x66)
	badHex["primary"] = "#12345"

	cases := []struct {
		name  string
		roles map[string]string
	}{
		{"Upper", good},
		{"-leading", good},
		{badName, good},
		{"", good},
		{"short", shortRoles},
		{"nil-roles", nil},
		{"unknown-role", unknownRole},
		{"bad-hex", badHex},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := SaveUserVariant(dir, tc.name, tc.roles)
			if !errors.Is(err, ErrInvalidUserVariant) {
				t.Fatalf("err = %v, want ErrInvalidUserVariant", err)
			}
		})
	}
	// Nothing should have been written for rejected inputs.
	if _, err := os.Stat(filepath.Join(dir, userThemeFileName)); !os.IsNotExist(err) {
		t.Errorf("file exists after rejected saves (stat err=%v)", err)
	}
}

func TestSaveUserVariant_ModeAndCreatesDir(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "nested", "home")
	if err := SaveUserVariant(dir, "fresh", saveFullRoles(0x77)); err != nil {
		t.Fatalf("SaveUserVariant: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, userThemeFileName))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %o, want 600", fi.Mode().Perm())
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %o, want 700", di.Mode().Perm())
	}
}

func TestSaveUserVariant_ToleratesMalformedExistingFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, userThemeFileName), []byte("{not valid json5"), 0o600); err != nil {
		t.Fatalf("write malformed: %v", err)
	}
	roles := saveFullRoles(0x88)
	if err := SaveUserVariant(dir, "recovered", roles); err != nil {
		t.Fatalf("SaveUserVariant over malformed file: %v", err)
	}
	got, _ := LoadUser(dir)
	if len(got) != 1 || got["recovered"]["primary"] != roles["primary"] {
		t.Errorf("LoadUser after recovery = %v, want single recovered variant", got.Names())
	}
}

func TestSaveUserVariant_StableRoleOrderAndIndent(t *testing.T) {
	dir := t.TempDir()
	roles := saveFullRoles(0x99)
	if err := SaveUserVariant(dir, "stable", roles); err != nil {
		t.Fatalf("SaveUserVariant: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, userThemeFileName))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(data)
	// 2-space indented JSON, roles in FrozenRoles order.
	if !strings.Contains(text, "\n  \"stable\": {\n    \"primary\": ") {
		t.Errorf("unexpected formatting:\n%s", text)
	}
	pos := -1
	for _, r := range FrozenRoles {
		i := strings.Index(text, `"`+r+`":`)
		if i < 0 {
			t.Fatalf("role %q missing from file:\n%s", r, text)
		}
		if i < pos {
			t.Errorf("role %q out of FrozenRoles order", r)
		}
		pos = i
	}
	// Re-saving with the same input is byte-identical (stable order).
	if err := SaveUserVariant(dir, "stable", roles); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, userThemeFileName))
	if string(again) != text {
		t.Errorf("re-save not byte-identical:\n first: %s\nsecond: %s", text, again)
	}
	// No leftover temp files in dir.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("dir entries = %d, want 1 (only theme.json5)", len(entries))
	}
}
