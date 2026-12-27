package providers_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voicechild/providers"
)

// TestLiveHaruPoolShimLauncher (env-gated HARU_LIVE_POOL=1): spawns the REAL
// launcher (haru_shim_launcher.sh -> haru_ca_shim.py -> socrates:8998) and
// proves Acquire returns a READY instance the CA adapter can dial.
func TestLiveHaruPoolShimLauncher(t *testing.T) {
	if os.Getenv("HARU_LIVE_POOL") != "1" {
		t.Skip("live pool test: set HARU_LIVE_POOL=1")
	}
	pool := providers.NewHaruEnginePool(providers.HaruEngineConfig{
		BinaryPath:   os.Getenv("HOME") + "/git/meept/scripts/haru_shim_launcher.sh",
		ModelPath:    "socrates:8998",
		VoiceRef:     os.Getenv("HOME") + "/git/meept/scripts/haru_shim_reference.wav",
		BasePort:     8120,
		MaxInstances: 1,
		Temperature:  0.6,
		MaxSeconds:   600,
	})
	defer pool.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	addr, release, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer release()
	t.Logf("READY addr: %s", addr)
}
