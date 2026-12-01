//go:build opening_pending

package daemon

// Unit-test gate T8 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP7, Test Gate rows F11). TESTS ONLY: leaf
// 07-daemon-prewarm-dispatch.md lands internal/daemon/voice_prewarm.go.
// The build tag is lifted by that leaf; this file is never edited
// afterwards.
//
// Contract pins exercised here:
//
//	CP7  type PrewarmRequest{EmployeeID, CallID, Lines, Class} and
//	     (*VoiceWiring).PrewarmAsync(ctx, req) — fire-and-forget, WARN on
//	     failure, never fails a dial or a call.
//	CP7  Fire point: only after the allowlist/effects/audit gates. A
//	     DENIED dial renders nothing; the gate already refused before any
//	     render could be requested.
//	CP7  Budget: voice.opening.budget_ms == 0 means fire and forget,
//	     never wait.
//	CP6  The frames that leave the daemon carry the reserved call id
//	     "prewarm:<employee>" and the C1 ClipKey of each line (class and
//	     employee id are NEVER key components — CP0).
//
// Seam note: VoiceWiring.TextServer is a concrete *voice.TextServer, not
// an injectable interface (the same deviation the keys-emit gate
// documents). This gate therefore runs a REAL TextServer on a short temp
// socket with a fake child attached and reads the raw lines it receives —
// no internal field is stubbed and no production path is bypassed.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// prewarmCallIDPrefix is CP6's reserved call-id prefix, restated here as a
// literal so this gate does not pin WHERE the constant lives (child,
// voiceframe, or daemon). The value is the contract.
const prewarmCallIDPrefix = "prewarm:"

// prewarmGateFrame is the decoded slice of a clip_render wire line this
// gate reads (only the CP6 fields).
type prewarmGateFrame struct {
	Event  string `json:"event"`
	CallID string `json:"call_id"`
	Clips  []struct {
		Key  string `json:"key"`
		Text string `json:"text"`
	} `json:"clips"`
}

// prewarmGateFixture is a VoiceWiring with a live TextServer and a fake
// child reading every line the daemon sends.
type prewarmGateFixture struct {
	w     *VoiceWiring
	lines chan string
}

func newPrewarmGateFixture(t *testing.T, budgetMs int) *prewarmGateFixture {
	t.Helper()
	dir := shortKeysDir(t)
	path := filepath.Join(dir, "prewarm.sock")
	srv := voice.NewTextServer(path, testLogger(t))
	ctx, cancel := context.WithCancel(context.Background())
	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Start(ctx) }()
	waitForSocket(t, path)
	t.Cleanup(func() {
		cancel()
		srv.Close()
		<-srvErr
	})

	var conn net.Conn
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		conn, err = net.Dial("unix", path)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake child dial: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	lines := make(chan string, 32)
	go func() {
		br := bufio.NewScanner(conn)
		for br.Scan() {
			lines <- br.Text()
		}
		close(lines)
	}()
	t.Cleanup(func() { _ = conn.Close() })

	w := &VoiceWiring{
		cfg: config.VoiceConfig{
			TTSProvider: "qwen3",
			TTSVoice:    "vivian",
			Opening: config.VoiceOpeningConfig{
				Enabled:  true,
				Lines:    []string{"Hi, this is Ava."},
				Class:    clipstore.ClassEphemeral,
				BudgetMs: budgetMs,
			},
		},
		logger: testLogger(t),
	}
	w.TextServer = srv
	return &prewarmGateFixture{w: w, lines: lines}
}

// drain returns every line buffered so far, waiting briefly for one more.
func (f *prewarmGateFixture) drain(t *testing.T, wait time.Duration) []prewarmGateFrame {
	t.Helper()
	var out []prewarmGateFrame
	deadline := time.After(wait)
	for {
		select {
		case line, ok := <-f.lines:
			if !ok {
				return out
			}
			var fr prewarmGateFrame
			if err := json.Unmarshal([]byte(line), &fr); err != nil {
				t.Fatalf("daemon sent an undecodable line %q: %v", line, err)
			}
			out = append(out, fr)
		case <-deadline:
			return out
		}
	}
}

// clipRenderFrames filters to the CP6 clip_render kind.
func clipRenderFrames(in []prewarmGateFrame) []prewarmGateFrame {
	var out []prewarmGateFrame
	for _, f := range in {
		if f.Event == voiceframe.EventClipRender {
			out = append(out, f)
		}
	}
	return out
}

// TestPrewarmAfterGates pins F11/CP7+CP6: a granted dispatch ships the
// reserved call id and the C1 key of each requested line; nothing ships
// before it is asked.
func TestPrewarmAfterGates(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	if pre := clipRenderFrames(f.drain(t, 100*time.Millisecond)); len(pre) != 0 {
		t.Fatalf("clip_render frames shipped before any dispatch: %+v (CP7: fire only at the dial site)", pre)
	}

	lines := []string{"Hi, this is Ava.", "Ava, thanks for picking up."}
	f.w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: "emp-1",
		Lines:      lines,
		Class:      clipstore.ClassEphemeral,
	})

	frames := clipRenderFrames(f.drain(t, 2*time.Second))
	if len(frames) == 0 {
		t.Fatal("PrewarmAsync shipped no clip_render (CP7)")
	}
	seen := map[string]bool{}
	for _, fr := range frames {
		if fr.CallID != prewarmCallIDPrefix+"emp-1" {
			t.Errorf("clip_render call_id = %q, want %q (CP6 reserved call id)",
				fr.CallID, prewarmCallIDPrefix+"emp-1")
		}
		for _, spec := range fr.Clips {
			seen[spec.Text] = true
		}
	}
	for _, line := range lines {
		if !seen[line] {
			t.Errorf("line %q never reached a clip_render frame (CP7)", line)
		}
		want := clipstore.ClipKey(line, "qwen3", "", "vivian", nil)
		found := false
		for _, fr := range frames {
			for _, spec := range fr.Clips {
				if spec.Text == line && spec.Key == want {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("no clip_render carried the C1 key %q for %q (CP0/CP6: class is never a key component)",
				want, line)
		}
	}

	// The gate halves CP7 shares with the planner: no employee -> no work.
	f.w.PrewarmAsync(context.Background(), PrewarmRequest{Lines: lines})
	if extra := clipRenderFrames(f.drain(t, 150*time.Millisecond)); len(extra) != 0 {
		t.Errorf("a request without EmployeeID shipped %d frames, want 0 (CP7 gate posture)", len(extra))
	}
}

// TestPrewarmDeniedDialNoRender pins F11/CP7: a dial refused by the
// outbound policy gate renders nothing — the render fires only after the
// allowlist/effects/audit gates, and those never ran.
func TestPrewarmDeniedDialNoRender(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)

	tel := &fakeWiringTelnyx{}
	dl := voice.NewDialer(voice.DialConfig{
		Enabled:         true,
		AllowedNumbers:  []string{"+15550000001"},
		PublicStreamURL: "",
		ConnectionID:    "",
		FromNumber:      "+15550000000",
	}, tel, nil, voice.NewRegistry(2), effects.NewMemoryLedger(), nil, testLogger(t))
	f.w.Dialer = dl

	_, err := dl.Dial(context.Background(), voice.DialRequest{
		EmployeeID: "emp-1",
		Target:     "+15559999999",
		RequestID:  "req-denied-1",
	})
	if !errors.Is(err, voice.ErrNumberNotAllowed) {
		t.Fatalf("denied dial error = %v, want ErrNumberNotAllowed (CP7: the allowlist gate refuses first)", err)
	}
	if frames := clipRenderFrames(f.drain(t, 250*time.Millisecond)); len(frames) != 0 {
		t.Errorf("a DENIED dial rendered %d clip_render frames: %+v (CP7: a denied dial must render nothing)",
			len(frames), frames)
	}
}

// TestPrewarmBudgetZeroNoWait pins F11/CP7: budget_ms 0 means fire and
// forget — PrewarmAsync returns without waiting on the render lane, so a
// dial is never delayed.
func TestPrewarmBudgetZeroNoWait(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	start := time.Now()
	f.w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: "emp-budget",
		Lines:      []string{"Hi, this is Ava."},
		Class:      clipstore.ClassEphemeral,
	})
	elapsed := time.Since(start)
	if elapsed > 100*time.Millisecond {
		t.Errorf("PrewarmAsync blocked for %s with budget_ms=0 (CP7: 0 = fire and forget, never wait)", elapsed)
	}

	// The work still happened (fire, then forget).
	if frames := clipRenderFrames(f.drain(t, 2*time.Second)); len(frames) == 0 {
		t.Error("budget 0 shipped no frames at all; 0 must still FIRE (CP7)")
	}
}
