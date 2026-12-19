//go:build e2e && harden_security_pending

// TestAllowedUIDs_Rejects is the G-SEC F6 pin (finding F, leaf 08): with a
// non-empty AllowedUIDs list and enforcement on, a peer whose kernel-
// verified UID is not listed must be REJECTED at the accept stage before
// any handler dispatch. Today server.go logs the peer UID and never
// rejects. A foreign UID cannot be produced hermetically over a Unix
// socket, so the gate pins the exported enforcement seam leaf 08 ships:
// rpc.Config.EnforceAllowedUIDs + the exported peer-credential decision
// helper, then an end-to-end rejection over a real socket (self UID vs an
// allow-list naming a foreign UID). Compile-RED today: neither symbol
// exists.
package harden_security

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/rpc"
)

// startACLServer boots an rpc.Server on a short temp socket with the given
// peer-credential policy, mirroring internal/rpc/server_peercred_test.go
// but through the exported surface only.
func startACLServer(t *testing.T, allowed []int, enforce bool) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hsacl")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")

	srv := rpc.New(&rpc.Config{
		SocketPath:         sock,
		AllowedUIDs:        allowed,
		EnforceAllowedUIDs: enforce,
	}, bus.New(nil, nil), nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("rpc server start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, sCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer sCancel()
		_ = srv.Stop(stopCtx)
	})
	return sock
}

// pingRPC dials sock, writes a ping frame, and reports whether a framed
// JSON-RPC reply came back within the deadline (i.e. the connection was
// accepted and served) or the exchange was cut off (rejection).
func pingRPC(t *testing.T, sock string) bool {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "ping", "id": 1})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	w := rpc.NewFrameWriter(conn)
	if err := w.WriteFrame(payload); err != nil {
		// Write itself refused: treated as rejected.
		return false
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	_, err = rpc.NewFrameReader(conn).ReadFrame()
	return err == nil
}

func TestAllowedUIDs_Rejects(t *testing.T) {
	self := os.Getuid()
	foreign := self + 1
	if foreign == self { // pathological uid wraparound; skip the fixture
		t.Fatalf("no distinct foreign uid available from self uid %d", self)
	}

	// (a) Enforcement on, peer (us) NOT in the list -> reject. The reply
	// must never arrive: rejection happens at the accept stage, before
	// handler dispatch (leaf 08 review line).
	rejected := startACLServer(t, []int{foreign}, true)
	if pingRPC(t, rejected) {
		t.Errorf("AllowedUIDs=[%d] enforce=true: self uid %d was served, want accept-stage rejection (finding F)", foreign, self)
	}

	// (b) Enforcement on, peer listed -> served (no over-rejection).
	allowed := startACLServer(t, []int{self}, true)
	if !pingRPC(t, allowed) {
		t.Errorf("AllowedUIDs=[%d] enforce=true: listed peer was rejected, want served", self)
	}

	// (c) Empty list -> today's behavior pinned: serve regardless of the
	// enforce flag (single-user socket path unchanged).
	open := startACLServer(t, nil, true)
	if !pingRPC(t, open) {
		t.Errorf("AllowedUIDs empty enforce=true: connection rejected, want served (empty list preserves single-user behavior)")
	}

	// (d) Non-empty list, enforce off -> log-only preserved (rollback flag
	// semantics: operators revert without a rebuild).
	logOnly := startACLServer(t, []int{foreign}, false)
	if !pingRPC(t, logOnly) {
		t.Errorf("AllowedUIDs=[%d] enforce=false: connection rejected, want log-only serve (flag-off pin)", foreign)
	}
}
