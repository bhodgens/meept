//go:build e2e && setup_pending

// Package setupconfigwriter covers the C2 config-writer contract and the #573
// pin: model config edits preserve comments and ${VAR} references, never
// persist expanded secrets, write atomically at mode 0600 with a .bak backup,
// and land under $MEEPT_HOME (never ~/.meept).
package setupconfigwriter

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/services"
	"github.com/tailscale/hujson"
)

const (
	seedComment = "// user comment: keep me around"
	seedSecret  = "sk-secret-xyz"
	seedModels  = seedComment + `
{
  model: "fake/old-model",
  providers: {
    fake: {
      api: "openai",
      options: {
        baseURL: "http://fake.invalid/v1",
        apiKey: "${FAKE_KEY}",
      },
      models: {
        "old-model": {
          name: "Old Model",
          context_limit: 4096,
        },
        "new-model": {
          name: "New Model",
          context_limit: 8192,
        },
      },
    },
  },
}
`
)

// seedHome writes the user models.json5 under home with the given mode.
func seedHome(t *testing.T, home string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatalf("mkdir home %s: %v", home, err)
	}
	path := filepath.Join(home, "models.json5")
	if err := os.WriteFile(path, []byte(seedModels), mode); err != nil {
		t.Fatalf("seed %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode().Perm()
}

func assertPreserved(t *testing.T, home, path, raw string) {
	t.Helper()
	if !strings.Contains(raw, seedComment) {
		t.Fatalf("%s lost the user comment after write:\n%s", path, raw)
	}
	if !strings.Contains(raw, "${FAKE_KEY}") {
		t.Fatalf("%s lost the ${FAKE_KEY} reference after write:\n%s", path, raw)
	}
	if strings.Contains(raw, seedSecret) {
		t.Fatalf("%s persisted the expanded secret %q:\n%s", path, seedSecret, raw)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Fatalf("%s mode = %o, want 0600", path, got)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("backup %s.bak missing after write: %v", path, err)
	}
	if path != filepath.Join(home, "models.json5") {
		t.Fatalf("wrote %s, want the file under MEEPT_HOME %s", path, home)
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("write %s did not land under MEEPT_HOME %s (rel=%q err=%v)", path, home, rel, err)
	}
}

// setup-config-writer-01: configwrite.Edit and ModelService.SetDefault both
// write through the comment-preserving, ${VAR}-preserving, 0600 writer under
// $MEEPT_HOME. The user comment and ${FAKE_KEY} survive, no literal secret is
// written, a .bak exists, and the file is under MEEPT_HOME.
func TestConfigWriterPreservesCommentsAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("FAKE_KEY", seedSecret)

	path := seedHome(t, home, 0o600)

	if got, want := configwrite.Path("models.json5"), filepath.Join(home, "models.json5"); got != want {
		t.Fatalf("configwrite.Path(models.json5) = %q, want %q (must honor MEEPT_HOME)", got, want)
	}

	// Step 1: a direct configwrite.Edit that changes the default model.
	err := configwrite.Edit(path, func(v *hujson.Value) error {
		return v.Patch([]byte(`[{"op":"replace","path":"/model","value":"fake/new-model"}]`))
	})
	if err != nil {
		t.Fatalf("configwrite.Edit set model: %v", err)
	}
	raw := readFile(t, path)
	if !strings.Contains(raw, "fake/new-model") {
		t.Fatalf("%s did not apply the edited default model:\n%s", path, raw)
	}
	assertPreserved(t, home, path, raw)

	// Step 2: ModelService.SetDefault must go through the same writer and land
	// under MEEPT_HOME, still preserving the comment and ${FAKE_KEY}.
	svc, err := services.NewModelService(path, home)
	if err != nil {
		t.Fatalf("NewModelService(%s, %s): %v", path, home, err)
	}
	if err := svc.SetDefault(context.Background(), "fake", "old-model"); err != nil {
		t.Fatalf("ModelService.SetDefault(fake, old-model): %v", err)
	}
	raw = readFile(t, path)
	if !strings.Contains(raw, "fake/old-model") {
		t.Fatalf("%s did not carry the SetDefault choice fake/old-model:\n%s", path, raw)
	}
	assertPreserved(t, home, path, raw)
}

// setup-config-writer-02: the #573 pin. With FAKE_KEY=sk-secret-xyz in the
// process environment, LoadProvidersConfigDefault expands it (the pre-fix
// setup that caused the leak), but ModelService.SetDefault must not write the
// expanded value back into models.json5.
func TestSetDefaultDoesNotLeakSecret(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("FAKE_KEY", seedSecret)

	path := seedHome(t, home, 0o600)

	// The loaded config does expand ${FAKE_KEY}: this is the value the old
	// json.Marshal(cfg) write path persisted verbatim (#573).
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		t.Fatalf("LoadProvidersConfigDefault: %v", err)
	}
	provider, ok := cfg.Providers["fake"]
	if !ok {
		t.Fatalf("loaded config has no fake provider: %+v", cfg.Providers)
	}
	if provider.Options.APIKey != seedSecret {
		t.Fatalf("loaded provider apiKey = %q, want expanded %q", provider.Options.APIKey, seedSecret)
	}

	svc, err := services.NewModelService(path, home)
	if err != nil {
		t.Fatalf("NewModelService(%s, %s): %v", path, home, err)
	}
	if err := svc.SetDefault(context.Background(), "fake", "new-model"); err != nil {
		t.Fatalf("ModelService.SetDefault(fake, new-model): %v", err)
	}

	raw := readFile(t, path)
	if strings.Contains(raw, seedSecret) {
		t.Fatalf("SetDefault leaked the expanded secret into %s (#573):\n%s", path, raw)
	}
	if !strings.Contains(raw, "${FAKE_KEY}") {
		t.Fatalf("%s lost the ${FAKE_KEY} reference after SetDefault:\n%s", path, raw)
	}
	if !strings.Contains(raw, seedComment) {
		t.Fatalf("%s lost the user comment after SetDefault:\n%s", path, raw)
	}
	if !strings.Contains(raw, "fake/new-model") {
		t.Fatalf("%s did not record the new default model:\n%s", path, raw)
	}
	assertPreserved(t, home, path, raw)
}

// setup-config-writer-03: configwrite.Path creates the MEEPT_HOME directory
// at mode 0700; Edit rewrites the file at mode 0600, leaves exactly one .bak
// backup, and does not scatter temp files. A source file seeded 0644 is
// tightened to 0600 on write.
func TestWriteMode0600AndBackup(t *testing.T) {
	home := filepath.Join(t.TempDir(), "meept-home")
	t.Setenv("MEEPT_HOME", home)

	path := configwrite.Path("models.json5")
	if want := filepath.Join(home, "models.json5"); path != want {
		t.Fatalf("configwrite.Path(models.json5) = %q, want %q", path, want)
	}
	if info, err := os.Stat(home); err != nil {
		t.Fatalf("Path did not create MEEPT_HOME %s: %v", home, err)
	} else if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("MEEPT_HOME dir mode = %o, want 0700", got)
	}

	seedHome(t, home, 0o644)
	if got := modeOf(t, path); got != 0o644 {
		t.Fatalf("seed mode = %o, want 0644 before the writer runs", got)
	}

	err := configwrite.Edit(path, func(v *hujson.Value) error {
		return v.Patch([]byte(`[{"op":"replace","path":"/model","value":"fake/new-model"}]`))
	})
	if err != nil {
		t.Fatalf("configwrite.Edit: %v", err)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Fatalf("mode after Edit = %o, want 0600", got)
	}
	bak := path + ".bak"
	bakData, err := os.ReadFile(bak)
	if err != nil {
		t.Fatalf("backup %s missing after Edit: %v", bak, err)
	}
	if len(bakData) == 0 {
		t.Fatalf("backup %s is empty", bak)
	}

	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("readdir %s: %v", home, err)
	}
	for _, e := range entries {
		if e.Name() != "models.json5" && e.Name() != "models.json5.bak" {
			t.Fatalf("unexpected leftover file %q in %s after atomic write", e.Name(), home)
		}
	}

	// A second edit keeps mode 0600 and the backup.
	err = configwrite.Edit(path, func(v *hujson.Value) error {
		return v.Patch([]byte(`[{"op":"replace","path":"/model","value":"fake/old-model"}]`))
	})
	if err != nil {
		t.Fatalf("second configwrite.Edit: %v", err)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Fatalf("mode after second Edit = %o, want 0600", got)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("backup %s missing after second Edit: %v", bak, err)
	}
}
