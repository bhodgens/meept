package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// Pins for the multiuser fail-fast contract (meept issue #242, hosted-portal
// leaf-06 finding): when multiuser.enabled is set but the users store fails
// to LOAD, daemon construction must FAIL — never silently downgrade to
// legacy single-key auth. Before this pin the failure path logged an ERROR
// ("failed to open multi-user store; HTTP auth falls back to legacy keys")
// and kept booting, so every user key 418'd with no pointer to the real
// cause (an unparseable users.json5).
//
// RED-PROOF (executed before committing): with daemon.go's failure branch
// reverted to log-and-continue (no `return nil, fmt.Errorf(...)`), BOTH
// tests fail in the expected direction:
//   - TestNewMultiUserBrokenStore_FailsFast fails: New returns nil error
//     (the daemon boots on legacy auth — the silent downgrade the pin
//     exists to kill)
//   - TestNewMultiUserValidStore_Boots passes either way (control arm:
//     proves the fail-fast fires on BROKEN stores, not on multiuser
//     itself)
func TestNewMultiUserBrokenStore_FailsFast(t *testing.T) {
	tmpDir := t.TempDir()
	// A syntactically valid file whose content fails hujson/JSON decode:
	// bare-key object (the exact shape the portal entrypoint shipped
	// before the strict-JSON fix).
	broken := filepath.Join(tmpDir, "users.json5")
	if err := writeFileForMultiuserPin(t, broken, "{ users: [ { id: \"tenant\" } ] }"); err != nil {
		t.Fatalf("write broken store: %v", err)
	}

	cfg := &Config{
		SocketPath:      filepath.Join(tmpDir, "meept.sock"),
		PIDFile:         filepath.Join(tmpDir, "meept.pid"),
		StateDir:        tmpDir,
		ShutdownTimeout: 2 * time.Second,
		ModelsConfig:    createTestModelsConfig(),
		FullConfig:      config.DefaultConfig(),
	}
	cfg.FullConfig.MultiUser = config.MultiUserConfig{
		Enabled:   true,
		UsersFile: broken,
	}
	// HTTP on (ephemeral loopback addr): the multiuser store is wired
	// during HTTP config composition, so that block must execute for the
	// fail-fast to be reachable.
	cfg.FullConfig.Transport.HTTP.Enabled = true
	cfg.FullConfig.Transport.HTTP.Addr = "127.0.0.1:0"

	_, err := New(cfg)
	if err == nil {
		t.Fatal("daemon New succeeded with multiuser enabled and a BROKEN users store — " +
			"silent downgrade to legacy auth resurrected (issue #242)")
	}
	if !strings.Contains(err.Error(), "users store failed to load") {
		t.Fatalf("error does not name the users store: %v", err)
	}
	if !strings.Contains(err.Error(), broken) {
		t.Fatalf("error does not name the offending file %s: %v", broken, err)
	}
}

// Control arm: a VALID users store with multiuser enabled must still boot.
// Guards against overcorrection (fail-fast on multiuser itself).
func TestNewMultiUserValidStore_Boots(t *testing.T) {
	tmpDir := t.TempDir()
	valid := filepath.Join(tmpDir, "users.json5")
	// Strict JSON, one user, one human-role key (sha256 hex shape).
	if err := writeFileForMultiuserPin(t, valid,
		`{"users":[{"id":"tenant","name":"tenant","keys":[{"id":"k1","hash":"`+
			strings.Repeat("ab", 32)+`","role":"human"}]}]}`); err != nil {
		t.Fatalf("write valid store: %v", err)
	}

	cfg := &Config{
		SocketPath:      filepath.Join(tmpDir, "meept.sock"),
		PIDFile:         filepath.Join(tmpDir, "meept.pid"),
		StateDir:        tmpDir,
		ShutdownTimeout: 2 * time.Second,
		ModelsConfig:    createTestModelsConfig(),
		FullConfig:      config.DefaultConfig(),
	}
	cfg.FullConfig.MultiUser = config.MultiUserConfig{
		Enabled:   true,
		UsersFile: valid,
	}
	cfg.FullConfig.Transport.HTTP.Enabled = true
	cfg.FullConfig.Transport.HTTP.Addr = "127.0.0.1:0"

	d, err := New(cfg)
	if err != nil {
		t.Fatalf("daemon New failed with a VALID users store: %v", err)
	}
	if d == nil {
		t.Fatal("New returned nil daemon with valid store")
	}
}

// writeFileForMultiuserPin writes content with restrictive perms (the real
// store is 0600); helper named to avoid colliding with any test helper in
// the package.
func writeFileForMultiuserPin(t *testing.T, path, content string) error {
	t.Helper()
	return os.WriteFile(path, []byte(content), 0o600)
}
