package modals

import (
	"os"
	"testing"
)

// TestMain keeps this test binary hermetic against the developer's meept
// home. theme.Registry() and config.MeeptHome() resolve $MEEPT_HOME first,
// else $HOME/.meept; a developer who exports MEEPT_HOME or keeps a user
// ~/.meept/theme.json5 would otherwise change what these tests see (goldens
// listing extra theme variants, palette overrides). Every test binary gets an
// empty temp meept home; a test that needs a specific home sets it with
// t.Setenv.
func TestMain(m *testing.M) {
	// A test that re-execs this binary with a pinned meept home (the
	// fresh-process user-theme test) sets MEEPT_TEST_KEEP_ENV=1 so the
	// child keeps the env it was handed.
	home := ""
	if os.Getenv("MEEPT_TEST_KEEP_ENV") == "" {
		var err error
		home, err = os.MkdirTemp("", "meept-modals-test-home-*")
		if err != nil {
			os.Exit(2)
		}
		os.Setenv("MEEPT_HOME", home)
	}
	code := m.Run()
	if home != "" {
		os.RemoveAll(home)
	}
	os.Exit(code)
}
