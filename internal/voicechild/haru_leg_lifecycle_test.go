//go:build e2e

package voicechild

// Haru leg lifecycle test (plan 20261129-haru-voice-leg, leaf 04 T7):
// session Close + pool lease release EXACTLY ONCE on every teardown
// path — call end and the session-error path — no lease leak. Drives
// the REAL registered speechcpp adapter against the committed fake CA
// server (haru_fake_test.go): the registry is init-time-only, so the
// test mounts its lease source (a counting HaruEngineSource) and lets
// the real session machinery run. The lease release count is the pin.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// haruCountingPool is a HaruEngineSource fake counting Acquires and
// releases (the lease-leak probe). The addr is supplied per test.
type haruCountingPool struct {
	addr     string
	acquires atomic.Int64
	releases atomic.Int64
}

func (p *haruCountingPool) Acquire(_ context.Context) (string, func(), error) {
	p.acquires.Add(1)
	return p.addr, func() { p.releases.Add(1) }, nil
}

// mountHaruLifecycleChild builds one live child with the counting pool
// mounted and a haru_addr keys line applied (the attach seam end to
// end), returning the pool for the release pins.
func mountHaruLifecycleChild(t *testing.T, ccid, addr string) (*Child, *haruCountingPool, netCloser) {
	t.Helper()
	pool := &haruCountingPool{addr: addr}
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-haru-lc")
	child.SetHaruEngineSource(pool)
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return newRecordingSTT(), nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	cleanup := func() {
		_ = childConn.Close()
		select {
		case <-runDone:
		case <-time.After(testPollDeadline):
			t.Errorf("Run did not return after socket close")
		}
	}
	t.Cleanup(cleanup)
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: fakeHaruInRate})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() { _ = in.Close(); _ = out.Close() })
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	sendRaw(t, childConn, haruKeysLine(ccid, map[string]string{"haru_addr": addr}))
	// H4: the attach is ASYNC now - the Acquire lands on the attach
	// goroutine, and the leg must be fully INSTALLED (not merely
	// acquired) before the leak pin reads the counters. Wait for the
	// installed leg, then pin zero pre-teardown releases.
	fakeHaruAwait(t, 5*time.Second, "leg attach (one Acquire)", func() bool {
		return pool.acquires.Load() == 1
	})
	if p, ok := child.getPipeline(ccid); !ok || p == nil {
		t.Fatalf("pipeline missing after attach")
	} else {
		fakeHaruAwait(t, 5*time.Second, "leg installed", func() bool {
			p.playMu.Lock()
			installed := p.haru != nil
			p.playMu.Unlock()
			return installed
		})
	}
	if n := pool.releases.Load(); n != 0 {
		t.Fatalf("pre-teardown releases = %d, want 0 (lease leaked at attach)", n)
	}
	return child, pool, cleanup
}

// TestHaruLegLifecycleNoLeaseLeak: given an attached leg; when the call
// ends (pipeline drop); then the lease releases EXACTLY once and a
// second teardown cannot double-release (the once-guard pins).
func TestHaruLegLifecycleNoLeaseLeak(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harulifecycle"
	child, pool, _ := mountHaruLifecycleChild(t, ccid, fake.addr())

	// Teardown path 1: the call end (handleEnd -> pipeline close ->
	// haruTeardown) releases the lease exactly once.
	dEnd := child // handleEnd rides the frame route; drive it directly
	dEnd.handleEnd(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventEnd})
	fakeHaruAwait(t, 5*time.Second, "teardown release", func() bool {
		return pool.releases.Load() == 1
	})
	// Double-teardown race posture: the once-guard must hold.
	if p, ok := child.getPipeline(ccid); ok && p != nil {
		p.haruTeardown()
	}
	time.Sleep(50 * time.Millisecond)
	if n := pool.releases.Load(); n != 1 {
		t.Fatalf("post-double-teardown releases = %d, want 1 (exactly-once violated)", n)
	}
}

// TestHaruLegSessionErrorReleasesLease: a session that errors (the CA
// socket dies — the fake conn closes) releases the lease exactly once;
// the leg's event consumer tears the leg down without the call ending.
func TestHaruLegSessionErrorReleasesLease(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harulcerr"
	child, pool, _ := mountHaruLifecycleChild(t, ccid, fake.addr())

	// The ERROR path is forced by killing the live conn server-side with
	// CloseNow (a raw status-less close): the TCP teardown reaches the
	// session's read pump as a read error and EventClosed fires with a
	// non-nil Err, which tears the leg down (lease released) without
	// the call ending. httptest's CloseClientConnections is a NO-OP on
	// the upgraded (hijacked) conn - it never severed anything (the H5
	// fixture defect); severForcibly on the recorded live conn is the
	// real death (bughunt 2026-11-30 H5).
	fake.connsSnapshot()[0].severForcibly()

	// The call itself stays registered (only the leg dies); the release
	// is the pin.
	fakeHaruAwait(t, 5*time.Second, "error-path release", func() bool {
		return pool.releases.Load() == 1
	})
	if _, ok := child.getPipeline(ccid); !ok {
		t.Fatalf("session error tore down the whole call; the cascade call must survive the leg loss")
	}
	if n := pool.releases.Load(); n != 1 {
		t.Fatalf("error-path releases = %d, want 1", n)
	}
}

// netCloser is the cleanup handle shape (unused beyond the harness
// symmetry; kept so the helper's signature stays honest).
type netCloser = func()
