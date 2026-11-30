package llm

// Unit pins for the daemon-injected llama-swap pid-file path (dedupe of the
// two composed copies of the literal): the setter overrides, unset falls back
// to the composed default ($MEEPT_HOME else ~/.meept, run/llama-swap.pid).

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetSwapOrphanSweepPIDFileOverride(t *testing.T) {
	t.Setenv("MEEPT_HOME", "")
	defer SetSwapOrphanSweepPIDFile("")
	SetSwapOrphanSweepPIDFile("/tmp/fake-meept-home/run/llama-swap.pid")
	if got := SwapOrphanSweepPIDFile(); got != "/tmp/fake-meept-home/run/llama-swap.pid" {
		t.Fatalf("SwapOrphanSweepPIDFile() = %q, want the injected override", got)
	}
}

func TestSwapOrphanSweepPIDFileDefaultComposed(t *testing.T) {
	t.Setenv("MEEPT_HOME", "")
	defer SetSwapOrphanSweepPIDFile("")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no user home dir: %v", err)
	}
	want := filepath.Join(home, ".meept", "run", "llama-swap.pid")
	if got := SwapOrphanSweepPIDFile(); got != want {
		t.Fatalf("SwapOrphanSweepPIDFile() = %q, want composed default %q", got, want)
	}
}

func TestSwapOrphanSweepPIDFileDefaultMeeptHome(t *testing.T) {
	t.Setenv("MEEPT_HOME", "/tmp/alt-meept-home")
	defer SetSwapOrphanSweepPIDFile("")
	want := filepath.Join("/tmp/alt-meept-home", "run", "llama-swap.pid")
	if got := SwapOrphanSweepPIDFile(); got != want {
		t.Fatalf("SwapOrphanSweepPIDFile() = %q, want $MEEPT_HOME-composed %q", got, want)
	}
}

func TestSetSwapOrphanSweepPIDFileEmptyClearsOverride(t *testing.T) {
	t.Setenv("MEEPT_HOME", "/tmp/clear-check-home")
	defer SetSwapOrphanSweepPIDFile("")
	SetSwapOrphanSweepPIDFile("/tmp/override.pid")
	SetSwapOrphanSweepPIDFile("")
	want := filepath.Join("/tmp/clear-check-home", "run", "llama-swap.pid")
	if got := SwapOrphanSweepPIDFile(); got != want {
		t.Fatalf("after clearing the override, SwapOrphanSweepPIDFile() = %q, want composed default %q", got, want)
	}
}
