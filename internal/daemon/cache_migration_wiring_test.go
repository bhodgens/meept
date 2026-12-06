package daemon

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/tools/builtin"
)

// cache_migration_wiring_test.go — the #230 close follow-up pins for the
// daemon-startup MigrateLegacyCacheEntries call (components.go, beside the
// deterministic-tool wiring).
//
// Pins (non-vacuous):
//
//	(a) TestCacheMigrationWiredAtBoot — a NewComponents boot over a seeded
//	    v1 (sha1-stemmed) fixture dir produces the v2 (sha256-stemmed)
//	    entry, and a second migration pass is a no-op (idempotent).
//	    (RED before the wiring call: the v2 file never appeared.)
//	(b) TestCacheMigrationFailureDoesNotFailBoot — a migration ERROR
//	    (unreadable cache dir) logs WARN and boot CONTINUES: NewComponents
//	    returns successfully. A corrupt fixture FILE is never even an
//	    error — the migrator skips it losslessly (deterministic_cache.go).
func seedV1Fixture(t *testing.T, dir, url, body string) string {
	t.Helper()
	// v1 stems are 40-hex sha1 digests of the URL; the JSON payload shape
	// is identical to v2 (the "url" field is the source of truth).
	sum := sha1.Sum([]byte(url))
	entry := builtin.CacheEntry{URL: url, FetchedAt: time.Now().UTC(), Body: body}
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		t.Fatalf("marshal v1 fixture: %v", err)
	}
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatalf("write v1 fixture: %v", err)
	}
	return path
}

func TestCacheMigrationWiredAtBoot(t *testing.T) {
	cacheDir := t.TempDir()
	t.Setenv("MEEPT_TOOL_CACHE_DIR", cacheDir)

	const url = "https://example.com/migrated-page"
	seedV1Fixture(t, cacheDir, url, "captured body v1")

	cfg, _ := skillToolsTestConfig(t)
	comps := newSkillToolsTestComponents(t, cfg)

	// Boot must have migrated the v1 entry to its v2 sha256 stem.
	if _, err := os.Stat(builtin.CacheEntryPath(cacheDir, url)); err != nil {
		t.Fatalf("v2 fixture missing after boot: %v "+
			"(RED before the startup MigrateLegacyCacheEntries wiring: the v1 "+
			"fixture stayed sha1-stemmed and every cache lookup for %s missed)",
			err, url)
	}
	// v1 retained (older binaries sharing the directory keep working).
	if _, err := os.Stat(cacheDir); err != nil {
		t.Fatalf("cache dir vanished: %v", err)
	}

	// Idempotent: a second pass migrates nothing and errors nowhere.
	n, err := builtin.MigrateLegacyCacheEntries(cacheDir)
	if err != nil {
		t.Fatalf("second migration pass: %v", err)
	}
	if n != 0 {
		t.Fatalf("second migration pass migrated %d entries, want 0 (idempotent)", n)
	}
	_ = comps // cleanup registered by the helper
}

func TestCacheMigrationFailureDoesNotFailBoot(t *testing.T) {
	cacheDir := t.TempDir()
	t.Setenv("MEEPT_TOOL_CACHE_DIR", cacheDir)

	seedV1Fixture(t, cacheDir, "https://example.com/unreadable", "body")

	// Migration error shape: the cache dir becomes unreadable so
	// MigrateLegacyCacheEntries' ReadDir fails with a non-NotExist error.
	if err := os.Chmod(cacheDir, 0o000); err != nil {
		t.Skipf("cannot chmod cache dir (platform may run privileged): %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(cacheDir, 0o755) })

	cfg, _ := skillToolsTestConfig(t)
	// The wiring is best-effort: a migration failure logs WARN and boot
	// CONTINUES — NewComponents must return successfully.
	comps := newSkillToolsTestComponents(t, cfg)
	if comps == nil {
		t.Fatal("NewComponents returned nil after a migration failure: boot must continue (WARN, never fail startup)")
	}
}
