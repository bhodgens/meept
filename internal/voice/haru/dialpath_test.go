package haru

// dialpath_test.go - the H3 regression pin (bughunt 2026-11-30): the
// daemon keys wire and the engine pool emit BARE ws://host:port
// addresses, but the real speech.cpp dialogue socket lives at
// /v1/dialogue. The chokepoint is Connect: a path-less SessionConfig
// addr must dial <addr>/v1/dialogue; an addr that already carries a
// path must be dialed VERBATIM (an operator-configured path is kept).
// Asserted through the REAL Connect against a loopback HTTP server
// that records the request path - not through a hand-built double.
//
// Both ws:// and http:// schemes are exercised (coder/websocket treats
// http/https as ws/wss aliases; the normalize step must accept both).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// pathRecorder is an HTTP server that upgrades websocket requests and
// records the request path each dialogue arrives on.
type pathRecorder struct {
	mu   sync.Mutex
	seen []string
}

func (p *pathRecorder) pathsSnapshot() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

func newPathRecorderServer(t *testing.T) (*httptest.Server, *pathRecorder) {
	t.Helper()
	rec := &pathRecorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.seen = append(rec.seen, r.URL.Path)
		rec.mu.Unlock()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Minimal CA-faithful exchange: reply started to the flat
		// start, then hold until the client closes.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				_ = data
				if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"started"}`)); err != nil {
					return
				}
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, rec
}

// dialAndAwait runs the REAL Connect against the recorder server and
// blocks until the started reply arrives (the session is usable) or the
// deadline expires.
func dialAndAwait(t *testing.T, s Session, cfg SessionConfig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, cfg); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	select {
	case ev := <-s.Events():
		if ev.Kind != EventReady {
			t.Fatalf("first event = %v, want EventReady", ev.Kind)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no EventReady within 5s")
	}
}

// TestH3PathlessAddrDialsDialogueRoute: a BARE ws://host:port addr (the
// daemon keys wire + engine pool shape) dials <addr>/v1/dialogue through
// the real Connect.
func TestH3PathlessAddrDialsDialogueRoute(t *testing.T) {
	srv, rec := newPathRecorderServer(t)
	// ws:// scheme, path-less: the production addr shape (voice_haru.go
	// haruAddr / haru_engine.go haruAddr both emit exactly this).
	a, ok := Lookup("speechcpp")
	if !ok {
		t.Fatalf("Lookup(\"speechcpp\") miss (adapter not registered)")
	}
	s := a.NewSession("ws://" + srv.Listener.Addr().String())
	dialAndAwait(t, s, SessionConfig{Addr: "ws://" + srv.Listener.Addr().String()})
	paths := rec.pathsSnapshot()
	if len(paths) != 1 {
		t.Fatalf("fake accepted %d dialogues, want 1", len(paths))
	}
	if paths[0] != "/v1/dialogue" {
		t.Fatalf("path-less addr dialed %q, want \"/v1/dialogue\" (H3: the CA dialogue route must be appended at the dial chokepoint)", paths[0])
	}
	_ = s.Close()
}

// TestH3HTTPSchemeAddrDialsDialogueRoute: an http:// addr (coder/
// websocket alias) is normalized the same way.
func TestH3HTTPSchemeAddrDialsDialogueRoute(t *testing.T) {
	srv, rec := newPathRecorderServer(t)
	a, ok := Lookup("speechcpp")
	if !ok {
		t.Fatalf("Lookup(\"speechcpp\") miss (adapter not registered)")
	}
	s := a.NewSession("http://" + srv.Listener.Addr().String())
	dialAndAwait(t, s, SessionConfig{Addr: "http://" + srv.Listener.Addr().String()})
	paths := rec.pathsSnapshot()
	if len(paths) != 1 || paths[0] != "/v1/dialogue" {
		t.Fatalf("http:// addr dialed %v, want [\"/v1/dialogue\"]", paths)
	}
	_ = s.Close()
}

// TestH3ExplicitPathDialedVerbatim: an addr that already carries a path
// is dialed VERBATIM - no append, no rewrite.
func TestH3ExplicitPathDialedVerbatim(t *testing.T) {
	srv, rec := newPathRecorderServer(t)
	a, ok := Lookup("speechcpp")
	if !ok {
		t.Fatalf("Lookup(\"speechcpp\") miss (adapter not registered)")
	}
	explicit := "ws://" + srv.Listener.Addr().String() + "/v1/dialogue"
	s := a.NewSession(explicit)
	dialAndAwait(t, s, SessionConfig{Addr: explicit})
	paths := rec.pathsSnapshot()
	if len(paths) != 1 {
		t.Fatalf("fake accepted %d dialogues, want 1", len(paths))
	}
	if paths[0] != "/v1/dialogue" {
		t.Fatalf("explicit-path addr dialed %q (the path must ride verbatim)", paths[0])
	}
	if got, want := normalizeDialAddr(explicit), explicit; got != want {
		t.Fatalf("normalizeDialAddr rewrote an explicit-path addr: %s -> %s (must be verbatim)", want, got)
	}
	_ = s.Close()
}

// TestH3NormalizeUnitShape pins the pure function's truth table
// directly (cheap unit complement to the behavioral pins above).
func TestH3NormalizeUnitShape(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ws://127.0.0.1:8100", "ws://127.0.0.1:8100/v1/dialogue"},
		{"http://127.0.0.1:8100", "http://127.0.0.1:8100/v1/dialogue"},
		{"ws://127.0.0.1:8100/", "ws://127.0.0.1:8100/v1/dialogue"},
		{"ws://127.0.0.1:8100/v1/dialogue", "ws://127.0.0.1:8100/v1/dialogue"},
		{"ws://127.0.0.1:8100/custom/route", "ws://127.0.0.1:8100/custom/route"},
	}
	for _, c := range cases {
		if got := normalizeDialAddr(c.in); got != c.want {
			t.Fatalf("normalizeDialAddr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
