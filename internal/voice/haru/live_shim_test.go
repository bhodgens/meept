package haru

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveShimDial dials the local Contract-CA shim (haru_ca_shim.py bridging
// socrates:8998) when HARU_LIVE_SHIM=1. Skipped in normal runs.
func TestLiveShimDial(t *testing.T) {
	if os.Getenv("HARU_LIVE_SHIM") != "1" {
		t.Skip("live shim test: set HARU_LIVE_SHIM=1")
	}
	a, ok := Lookup("speechcpp")
	if !ok {
		t.Fatal("speechcpp adapter not registered")
	}
	s := a.NewSession("ws://127.0.0.1:8100/v1/dialogue")
	ctx := context.Background()
	if err := s.Connect(ctx, SessionConfig{Addr: "ws://127.0.0.1:8100/v1/dialogue", Language: "en"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	events := s.Events()
	ev := <-events
	if ev.Kind != EventReady {
		t.Fatalf("first event = %v, want EventReady", ev.Kind)
	}
	data, err := os.ReadFile("/tmp/probe16k.raw")
	if err != nil {
		t.Fatalf("read probe raw: %v", err)
	}
	frames := 0
	for i := 0; i+640 <= len(data); i += 640 {
		if err := s.Feed(ctx, data[i:i+640]); err != nil {
			t.Fatalf("Feed: %v", err)
		}
		frames++
		time.Sleep(15 * time.Millisecond)
	}
	t.Logf("fed %d frames; listening", frames)
	deadline := time.After(30 * time.Second)
	audio, texts := 0, 0
	textSample := ""
loop:
	for {
		select {
		case ev := <-events:
			switch ev.Kind {
			case EventModelAudio:
				audio++
			case EventSelfText:
				if ev.Text != "" {
					texts++
					if len(textSample) < 200 {
						textSample += ev.Text
					}
				}
			case EventClosed:
				break loop
			}
		case <-deadline:
			break loop
		}
	}
	t.Logf("received: audio=%d text-events=%d", audio, texts)
	t.Logf("haru said: %s", textSample)
	if audio == 0 {
		t.Fatal("no model audio received from shim")
	}
	_ = s.Close()
}
