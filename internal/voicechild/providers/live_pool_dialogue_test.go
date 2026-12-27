package providers_test

import (
	"context"
	"os"
	"testing"
	"time"

	haru "github.com/bhodgens/meept/internal/voice/haru"
	"github.com/bhodgens/meept/internal/voicechild/providers"
)

// TestLiveHaruPoolDialogue (HARU_LIVE_POOL=1): pool -> shim -> socrates:8998;
// CA adapter dialogue over the FULL production stack.
func TestLiveHaruPoolDialogue(t *testing.T) {
	if os.Getenv("HARU_LIVE_POOL") != "1" {
		t.Skip("live pool test: set HARU_LIVE_POOL=1")
	}
	pool := providers.NewHaruEnginePool(providers.HaruEngineConfig{
		BinaryPath:   os.Getenv("HOME") + "/git/meept/scripts/haru_shim_launcher.sh",
		ModelPath:    "socrates:8998",
		VoiceRef:     os.Getenv("HOME") + "/git/meept/scripts/haru_shim_reference.wav",
		BasePort:     8121,
		MaxInstances: 1,
		Temperature:  0.6,
		MaxSeconds:   600,
	})
	defer pool.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	addr, release, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer release()
	a, ok := haru.Lookup("speechcpp")
	if !ok {
		t.Fatal("speechcpp adapter missing")
	}
	s := a.NewSession(addr)
	cfg := haru.SessionConfig{Addr: addr, VoiceRef: os.Getenv("HOME") + "/git/meept/scripts/haru_shim_reference.wav", Language: "en"}
	if err := s.Connect(ctx, cfg); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	events := s.Events()
	if ev := <-events; ev.Kind != haru.EventReady {
		t.Fatalf("first event = %v", ev.Kind)
	}
	data, err := os.ReadFile("/tmp/probe16k.raw")
	if err != nil {
		t.Fatalf("read probe audio: %v", err)
	}
	frames := 0
	for i := 0; i+640 <= len(data); i += 640 {
		if err := s.Feed(ctx, data[i:i+640]); err != nil {
			t.Fatalf("Feed: %v", err)
		}
		frames++
		time.Sleep(15 * time.Millisecond)
	}
	t.Logf("fed %d frames", frames)
	deadline := time.After(40 * time.Second)
	audio, texts := 0, 0
	sample := ""
	for audio < 5 {
		select {
		case ev := <-events:
			switch ev.Kind {
			case haru.EventModelAudio:
				audio++
			case haru.EventSelfText:
				if ev.Text != "" {
					texts++
					sample += ev.Text
				}
			case haru.EventClosed:
				t.Fatalf("closed early: %v", ev.Err)
			}
		case <-deadline:
			t.Fatalf("timeout: audio=%d texts=%d", audio, texts)
		}
	}
	t.Logf("PROVEN: audio=%d text-events=%d haru said: %s", audio, texts, sample)
	_ = s.Close()
}
