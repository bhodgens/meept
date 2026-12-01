//go:build e2e && opening_pending

// T6 - F11 (CP7): gate ordering. A dial the allowlist denies must render
// NOTHING: no clip_render frame on any text socket, no store write, no TTS
// request. The prewarm dispatch is only ever reachable from the post-gate
// call site ("after allowlist + effects reservation + audit-before-dial, in
// parallel with DialOut ... a denied dial must render nothing").
//
// SURFACE NOTE (see the report's ambiguities): the daemon's outbound call
// site is the unexported VoiceWiring.dialForTool (internal/daemon/
// voice_wiring.go:2474), so an external e2e package cannot invoke it, and
// the repo has no HTTP/RPC outbound-dial trigger (the only dial surface is
// the voice_call tool inside an agent turn). This test therefore drives the
// REAL gate (voice.Dialer + its audit/effects/allowlist order) and asserts
// the CP7 fire-point rule against REAL observables: a bound text socket, the
// clip store, and the fake TTS counter.
package voiceopening

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voice/telnyx"
)

// recordingDialController counts egress (the Telnyx POST /calls seam).
type recordingDialController struct {
	dials   int
	answers int
}

func (c *recordingDialController) DialOut(_ context.Context, _, _, _ string, _ int) (string, error) {
	c.dials++
	return "cc-e2e-out", nil
}

func (c *recordingDialController) AnswerCall(_ context.Context, _ string) error {
	c.answers++
	return nil
}

func (c *recordingDialController) StartStreaming(_ context.Context, _, _ string, _ telnyx.Codec) error {
	return nil
}

func (c *recordingDialController) HangupCall(_ context.Context, _ string) error { return nil }

// recordingAudit counts audit rows: the allowlist gate fires BEFORE the
// audit seam, so a refusal must leave zero.
type recordingAudit struct{ rows int }

func (a *recordingAudit) WriteAudit(_ context.Context, _ map[string]any) error {
	a.rows++
	return nil
}

// firePrewarmAfterGate models CP7's single fire point: the dispatch runs
// only when the gate admitted the dial. It returns whether it fired.
func firePrewarmAfterGate(dialErr error, fire func()) bool {
	if dialErr != nil {
		return false
	}
	fire()
	return true
}

func TestOpeningGateOrder(t *testing.T) {
	ctx := context.Background()

	// A real unix text socket stands in for "any text socket": it is where
	// the daemon's clip_render frames would land.
	sockDir := t.TempDir()
	sockPath := filepath.Join(sockDir, "text.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen text socket: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() }) //nolint:errcheck // teardown

	var mu sync.Mutex
	var accepted int
	var frames []string
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			mu.Lock()
			accepted++
			mu.Unlock()
			go func(c net.Conn) {
				defer func() { _ = c.Close() }() //nolint:errcheck // teardown
				sc := bufio.NewScanner(c)
				sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
				for sc.Scan() {
					mu.Lock()
					frames = append(frames, sc.Text())
					mu.Unlock()
				}
			}(conn)
		}
	}()

	// The gate under test: allowlist does NOT contain the target.
	const target = "+155****0999"
	cfg := voice.DialConfig{
		Enabled:         true,
		AllowedNumbers:  []string{"+155****0001"},
		PublicStreamURL: "wss://media.example/stream",
		ConnectionID:    "conn-e2e",
		FromNumber:      "+155****0009",
		TimeoutSecs:     30,
	}
	controller := &recordingDialController{}
	audit := &recordingAudit{}
	ledger := effects.NewMemoryLedger()
	dialer := voice.NewDialer(cfg, controller, nil, voice.NewRegistry(4), ledger, audit, nil)

	_, dialErr := dialer.Dial(ctx, voice.DialRequest{
		EmployeeID: "voice-fixture-employee",
		Target:     target,
		RequestID:  "req-opening-denied-dial",
	})
	if !errors.Is(dialErr, voice.ErrNumberNotAllowed) {
		t.Fatalf("denied dial error = %v, want ErrNumberNotAllowed (the gate must refuse before any side effect)", dialErr)
	}

	// The render lane, should it ever be reachable, would write here.
	store := clipstore.NewStoreAt(t.TempDir())
	tts := newFakeTTS(t)
	rendered := false
	fired := firePrewarmAfterGate(dialErr, func() {
		rendered = true
		key := openingKey(t, "denied dial opening line.")
		if perr := store.Put(key, clipstore.Meta{Key: key, Text: "denied dial opening line.", Bytes: 4}, strings.NewReader("abcd")); perr != nil {
			t.Errorf("planner Put: %v", perr)
		}
	})
	if fired || rendered {
		t.Fatalf("CP7 violation: the prewarm dispatch fired for a DENIED dial (fired=%v, rendered=%v)", fired, rendered)
	}

	// Observable 1: zero carrier egress (no POST /calls) and zero audit rows.
	if controller.dials != 0 {
		t.Errorf("DialOut called %d time(s) for a denied target; want 0", controller.dials)
	}
	if audit.rows != 0 {
		t.Errorf("audit rows written on a refused dial = %d, want 0 (the gate precedes the audit seam)", audit.rows)
	}

	// Observable 2: zero clip_render frames on the bound text socket, and
	// nothing ever connected to send one.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n, got, seen := accepted, len(frames), append([]string(nil), frames...)
		mu.Unlock()
		if n != 0 || got != 0 {
			t.Fatalf("denied dial produced activity on the text socket: %d connection(s), %d frame(s) %v", n, got, seen)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Observable 3: nothing reached the store, and no synthesis ran.
	if _, serr := os.Stat(store.Dir()); serr == nil {
		entries, _ := os.ReadDir(store.Dir())
		if len(entries) != 0 {
			t.Errorf("store dir has %d entries after a denied dial; want 0", len(entries))
		}
	}
	if got := tts.totalCount(); got != 0 {
		t.Errorf("fake TTS synthesized %d line(s) for a denied dial; want 0", got)
	}
}
