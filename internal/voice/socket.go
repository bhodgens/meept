// Package voice: socket layer (C1 text socket + C2 per-call audio pairs).
//
// Socket paths derive from config.MeeptPath() ("$MEEPT_HOME/voice/sock"),
// never a hardcoded ~/.meept or os.Getwd.
package voice

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// SocketDir returns the directory under which all voice unix sockets live:
// $MEEPT_HOME/voice/sock, resolved through config.MeeptPath() so an
// MEEPT_HOME override applies (never a hardcoded ~/.meept, never os.Getwd).
func SocketDir() string {
	return config.MeeptPath("voice", "sock")
}

// TextServer is the daemon side of the shared text socket (C1). It listens
// on a unix socket and serves exactly ONE child connection: the process
// model is one child hosting N call pipelines, and every frame carries
// call_id, so a single connection is sufficient and keeps routing trivial.
//
// A second connection attempt is accepted only long enough to be refused
// with a log line and closed (documented choice: refuse, not replace -
// replacing would silently steal the live call transport from a healthy
// child, e.g. one recovering from a forked duplicate).
//
// Start-token authentication (bughunt 2026-11-07 voice): the daemon pipes a
// one-time start token to the child's STDIN at spawn (childproc.go). When
// an expected token is set via SetExpectedToken, a connecting process must
// prove it by sending the token as its FIRST newline-terminated line,
// BEFORE any C1 frame: the line is consumed by the auth step and never
// parsed as a frame. A mismatch or a slow client is refused (conn closed,
// no claim, no frame processing - so no provider-key SendRaw can ever
// reach an unauthenticated dialer). With NO expected token set the server
// behaves exactly as before (first dial wins the claim): unit fixtures and
// hand-built child dialers keep working unchanged.
type TextServer struct {
	path   string
	logger *slog.Logger

	mu      sync.Mutex
	ln      net.Listener
	child   net.Conn // nil until a child connects
	handler func(Frame)
	closed  bool

	// writeMu serializes the WHOLE daemon->child text write: deadline
	// set, conn.Write, deadline clear (bughunt 2026-11-25 A4-3/A7-4).
	// Snapshotting s.child under mu and releasing it before the write
	// (the old shape) let two concurrent Senders interleave partial JSON
	// lines on the single child conn, and let a sibling writer's
	// success-clear strip an in-flight writer's deadline — the exact
	// teardown hang the 2 s bound exists to prevent. mu guards
	// connection state; writeMu guards the byte stream. The deadline
	// keeps every writeMu hold bounded by textWriteTimeout, so a wedged
	// child costs senders one timeout, never a deadlock (and the
	// talk-loop/end-frame contract holds: best-effort, bounded, error
	// surfaced).
	writeMu sync.Mutex

	// expectedToken is the one-time start token the connecting child must
	// prove on its first line (guarded by mu; nil = no enforcement).
	expectedToken []byte

	// childReady closes the first time a child is claimed (leaf 03):
	// SendRaw's keys emission waits on it so a child that has dialed but
	// not yet been claimed by acceptLoop (unix connect completes into the
	// backlog before Accept runs) still receives its frame.
	childReadyOnce sync.Once
	childReady     chan struct{}

	// authTimeout bounds the first-line (start token) read when an
	// expected token is armed. Zero means textAuthTimeoutDefault; tests
	// lower it to keep the timeout-refusal case fast.
	authTimeout time.Duration
}

// textAuthTimeoutDefault bounds how long the server waits for the connecting
// child to send its start-token line when an expected token is armed.
const textAuthTimeoutDefault = 5 * time.Second

// textWriteTimeout bounds a single daemon->child text-socket write
// (bughunt 2026-11-10 A4): the daemon's Send/SendRaw serialize on the
// write mutex (bughunt 2026-11-25 A4-3/A7-4: the serialization is now
// REAL — writeMu is held across the deadline set + conn.Write + deadline
// clear, so whole JSON lines can never interleave and a sibling writer
// can never clear an in-flight deadline), and the 2 s deadline keeps the
// mutex I/O-bounded. A wedged child conn (kernel buffer full because the
// child never reads) would otherwise block the talk loop and
// releaseCall's best-effort end-frame send FOREVER — the release contract
// sender waits textWriteTimeout, errors, and moves on. var (not const):
// the same test seam posture as supervisorCacheTTL — package tests run
// sequentially and only pin tests shrink it (restore via t.Cleanup).
var textWriteTimeout = 2 * time.Second

// SetExpectedToken arms the start-token authentication gate: a connecting
// child must send token as its FIRST newline-terminated line before any C1
// frame to be claimed (see TextServer doc). An empty token clears the gate
// (legacy accept-first behavior; every Set* is nil/empty-guarded per repo
// rule in the sense that no partial state is ever armed). The daemon's
// spawn path (ChildProc) sets the per-spawn token before the child can
// dial; the token is compared with subtle.ConstantTimeCompare.
func (s *TextServer) SetExpectedToken(token string) {
	s.mu.Lock()
	if token == "" {
		s.expectedToken = nil
	} else {
		s.expectedToken = []byte(token)
	}
	s.mu.Unlock()
}

// NewTextServer creates a server listening on path (a unix socket path).
// The daemon owns removing the socket file at bind time, mirroring the
// internal/rpc accept-loop shape.
func NewTextServer(path string, logger *slog.Logger) *TextServer {
	if logger == nil {
		logger = slog.Default()
	}
	return &TextServer{path: path, logger: logger, childReady: make(chan struct{})}
}

// Start binds the socket and serves until ctx is cancelled or Close is
// called. On ctx cancel the listener is closed and the socket file removed.
func (s *TextServer) Start(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("voice: create socket dir: %w", err)
	}
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("voice: remove stale socket %s: %w", s.path, err)
	}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		return fmt.Errorf("voice: listen %s: %w", s.path, err)
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close() //nolint:mutexio // lock released below; shutdown path
		_ = os.Remove(s.path)
		return errors.New("voice: text server already closed")
	}
	s.ln = ln
	s.mu.Unlock()

	go s.acceptLoop(ctx, ln)

	<-ctx.Done()
	s.close()
	return nil
}

// acceptLoop accepts connections until the listener closes. The first
// connection becomes the child; subsequent ones are refused with a log
// line (one child hosts N pipelines - see TextServer doc). When a start
// token is armed, the would-be child must authenticate its first line
// BEFORE any claim or frame processing (see TextServer doc).
func (s *TextServer) acceptLoop(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.isClosed() || ctx.Err() != nil {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			s.logger.Error("voice: text socket accept failed", "error", err)
			return
		}
		// A live child short-circuits the refusal path (today's behavior:
		// immediate refuse + close, no auth read). Only a connection that
		// could still BECOME the child pays the auth step.
		if !s.hasChild() && !s.authenticate(conn) {
			_ = conn.Close() //nolint:mutexio // refusal path, no lock held
			continue
		}
		if s.claimChild(conn) {
			go s.readLoop(conn)
			continue
		}
		s.logger.Warn("voice: refusing second text-socket connection (one child hosts all pipelines)",
			"remote", conn.RemoteAddr().String())
		_ = conn.Close() //nolint:mutexio // refusal path, no lock held
	}
}

// hasChild reports whether a child is already claimed.
func (s *TextServer) hasChild() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.child != nil
}

// authLineMaxBytes caps the first-line read: the start token is 32 hex
// chars (plus newline); anything longer is not a token and is refused
// without reading further.
const authLineMaxBytes = 1024

// authenticate proves conn against the armed start token: it reads the
// connection's FIRST newline-terminated line (byte-at-a-time so no frame
// bytes are ever buffered past the auth line - readLoop starts cleanly
// after it) under the auth deadline, and compares it to the expected token
// in constant time. With no token armed it accepts immediately (legacy
// first-dial-wins behavior). On failure it logs a warning carrying NO
// token material and returns false; the caller closes the conn without
// claiming it. The auth line is consumed here and never parsed as a frame.
func (s *TextServer) authenticate(conn net.Conn) bool {
	s.mu.Lock()
	want := s.expectedToken
	timeout := s.authTimeout
	s.mu.Unlock()
	if len(want) == 0 {
		return true
	}
	if timeout <= 0 {
		timeout = textAuthTimeoutDefault
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	line, ok := readFirstLine(conn, authLineMaxBytes)
	_ = conn.SetReadDeadline(time.Time{})
	if ok && len(want) == len(line) && subtle.ConstantTimeCompare(line, want) == 1 {
		return true
	}
	// Deliberately generic: no token value, no comparison detail, no
	// distinction between timeout/oversize/mismatch in the log line.
	s.logger.Warn("voice: text-socket child refused: start token authentication failed")
	return false
}

// readFirstLine reads bytes one at a time until '\n' (which is stripped,
// along with a preceding '\r'), reporting false on EOF, read error, or a
// line exceeding maxBytes. Byte-at-a-time reads never over-read, so the
// bytes after the auth line stay in the socket for readLoop.
func readFirstLine(r io.Reader, maxBytes int) ([]byte, bool) {
	var line []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 0 || err != nil {
			return nil, false
		}
		if buf[0] == '\n' {
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			return line, true
		}
		line = append(line, buf[0])
		if len(line) > maxBytes {
			return nil, false
		}
	}
}

// claimChild takes conn as THE child if none is connected yet.
func (s *TextServer) claimChild(conn net.Conn) bool {
	s.mu.Lock()
	if s.child != nil || s.closed {
		s.mu.Unlock()
		return false
	}
	s.child = conn
	// Leaf 03: signal SendRaw that a child transport exists (close is
	// once-only via childReadyOnce). The channel close runs OUTSIDE the
	// mutex — waking goroutines must not queue behind the claimer.
	s.mu.Unlock()
	s.childReadyOnce.Do(func() { close(s.childReady) })
	return true
}

// readLoop reads newline-delimited frames from the child and dispatches
// them to the handler. Handler dispatch is synchronous inside the read
// goroutine; the handler must not block on socket writes back to this
// server (Send serializes independently). Unknown event values (dtmf and
// any other) decode fine and reach the handler untouched.
func (s *TextServer) readLoop(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		f, err := DecodeFrame(line)
		if err != nil {
			s.logger.Warn("voice: dropping undecodable text frame", "error", err)
			continue
		}
		s.mu.Lock()
		h := s.handler
		s.mu.Unlock()
		if h != nil {
			h(f)
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) && !s.isClosed() {
		s.logger.Warn("voice: text socket read error", "error", err)
	}
	s.mu.Lock()
	if s.child == conn {
		s.child = nil
	}
	s.mu.Unlock()
	_ = conn.Close() //nolint:mutexio // lock released above
}

// SetHandler registers the callback for frames arriving from the child.
// Nil fn is ignored (every Set* is nil-guarded per repo rule).
func (s *TextServer) SetHandler(fn func(Frame)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.handler = fn
	s.mu.Unlock()
}

// Send writes one frame to the connected child. Safe for concurrent use:
// the write (deadline set + conn.Write + deadline clear) is serialized
// end-to-end on writeMu (bughunt 2026-11-25 A4-3/A7-4 — the old shape
// released the snapshot mutex before the write, which interleaved partial
// JSON lines between concurrent senders and let a sibling's success-clear
// strip an in-flight writer's deadline). writeMu is held across the I/O by
// design — the same posture the child's textWrite path takes — bounded by
// textWriteTimeout so a wedged child turns the hold into a write error,
// never an unbounded block. Returns an error (never panics) when no child
// is connected or the child connection is closed.
func (s *TextServer) Send(f Frame) error {
	b, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	s.mu.Lock()
	conn := s.child
	s.mu.Unlock()
	if conn == nil {
		return errors.New("voice: no child connected on text socket")
	}
	return s.writeChild(conn, b, f.CallID, f.Event)
}

// writeChild performs the deadline-bounded write shared by Send and
// SendRaw (bughunt 2026-11-10 A4). The deadline is the bound that keeps a
// wedged child conn from stalling the talk loop or teardown: on timeout
// the write is logged and surfaced as a write error — the same path a dead
// conn takes, so readLoop's clearing of s.child and the caller's
// error handling both behave identically.
//
// A4-3/A7-4: the whole write runs under s.writeMu. Setting the deadline,
// issuing conn.Write, and clearing the deadline must be ATOMIC with
// respect to other writers: two unlocked writers could interleave half a
// JSON line each on the stream, and one writer's success-time clear could
// strip a deadline out from under another writer still blocked in Write
// (its Write would then hang unbounded — the teardown block A4 removed,
// reintroduced under concurrency). The 2 s deadline bounds the lock hold,
// so a wedged conn costs callers one timeout each, never a deadlock.
func (s *TextServer) writeChild(conn net.Conn, b []byte, callID, event string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(textWriteTimeout)); err != nil {
		return fmt.Errorf("voice: set child write deadline: %w", err)
	}
	if _, err := conn.Write(b); err != nil {
		// Surface the dead connection to the caller; readLoop will also
		// notice and clear s.child. A deadline expiry reads as a timeout
		// error here: log it loudly since the conn is almost certainly
		// wedged, not gone.
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			s.logger.Warn("voice: child text write deadline exceeded (wedged conn)",
				"call_id", callID, "event", event, "timeout", textWriteTimeout.String())
		}
		return fmt.Errorf("voice: write to child: %w", err)
	}
	// Clear the deadline so a later writer never inherits a stale bound.
	// Safe: writeMu is held, no sibling write is in flight to clear over.
	//nolint:mutexio // writeMu-guarded stream op, bounded by the deadline above
	if derr := conn.SetWriteDeadline(time.Time{}); derr != nil {
		s.logger.Debug("voice: clear child text write deadline failed", "error", derr)
	}
	return nil
}

// SendRaw writes one pre-encoded raw JSON line (already newline-terminated)
// to the connected child, bypassing the Frame codec. It exists for the C1
// keys frame (voice-tierA leaf 03): keys material must not live in the
// shared Frame struct, so the daemon marshals its own keysWire and ships
// the line through this seam. Same fully writeMu-serialized, deadline-
// bounded single write as Send (the whole write is under the lock, not
// just the connection snapshot); returns an error (never panics) when no
// child is connected or the child connection is closed.
func (s *TextServer) SendRaw(line []byte) error {
	s.mu.Lock()
	conn := s.child
	s.mu.Unlock()
	if conn == nil {
		// A dialed-but-unclaimed child (connect completed into the unix
		// listen backlog before acceptLoop's claimChild ran) is not a
		// dead transport: wait briefly for the claim rather than failing
		// the first send. Bounded so a genuinely absent child still
		// errors fast; emission treats the error as a degrade (warn,
		// call continues). The send itself stays exactly once - this is
		// transport-readiness, not a retry loop.
		select {
		case <-s.childReady:
			s.mu.Lock()
			conn = s.child
			s.mu.Unlock()
		case <-time.After(2 * time.Second):
			return errors.New("voice: no child connected on text socket")
		}
	}
	if conn == nil {
		return errors.New("voice: no child connected on text socket")
	}
	return s.writeChild(conn, line, "", "keys")
}

// isClosed reports whether Close has been called.
func (s *TextServer) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Close stops the listener, closes the child connection, and removes the
// socket file. Safe to call multiple times and concurrent with Start's
// shutdown path (both funnel through close once).
func (s *TextServer) Close() {
	s.close()
}

// close performs the idempotent shutdown: state is swapped out under the
// lock, then listeners/conns are closed and the socket file removed
// without the lock held.
func (s *TextServer) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	ln := s.ln
	s.ln = nil
	child := s.child
	s.child = nil
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	if child != nil {
		_ = child.Close()
	}
	_ = os.Remove(s.path)
}

// AudioPair is the daemon side of one call's raw-PCM socket pair (C2):
// <ccid>.in carries daemon->child PCM, <ccid>.out carries child->daemon
// PCM. Frames are raw bytes, no envelope; chunk sizes are codec-derived
// (ChunkBytes). The pair does not reorder or pace.
type AudioPair struct {
	ccid string
	dir  string

	mu        sync.Mutex
	in        net.Conn // accepted from <ccid>.in listener
	out       net.Conn // accepted from <ccid>.out listener
	pendingIn [][]byte // writes buffered from before the child dialed .in
	closed    bool
	closeFn   func() // closes both listeners; set by NewAudioPair

	closeOnce sync.Once
}

// NewAudioPair creates the listener socket files <dir>/<ccid>.in and
// <dir>/<ccid>.out and starts accepting one child connection on each. The
// child dials them at call start. Existing files from a previous call with
// the same id are removed first (pair files are per-call and must not
// survive teardown).
func NewAudioPair(dir, ccid string) (*AudioPair, error) {
	if dir == "" {
		return nil, errors.New("voice: audio pair dir is empty")
	}
	if ccid == "" {
		return nil, errors.New("voice: audio pair ccid is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("voice: create socket dir %s: %w", dir, err)
	}
	inPath := filepath.Join(dir, ccid+".in")
	outPath := filepath.Join(dir, ccid+".out")
	for _, p := range []string{inPath, outPath} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("voice: remove stale socket %s: %w", p, err)
		}
	}
	inLn, err := net.Listen("unix", inPath)
	if err != nil {
		return nil, fmt.Errorf("voice: listen %s: %w", inPath, err)
	}
	outLn, err := net.Listen("unix", outPath)
	if err != nil {
		_ = inLn.Close()
		_ = os.Remove(inPath)
		return nil, fmt.Errorf("voice: listen %s: %w", outPath, err)
	}

	p := &AudioPair{ccid: ccid, dir: dir}
	p.closeFn = func() {
		_ = inLn.Close()
		_ = outLn.Close()
	}

	// One accepted connection per socket; the Accept error after Close is
	// the expected shutdown path and is ignored deliberately.
	go func() {
		conn, acceptErr := inLn.Accept()
		if acceptErr != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			_ = conn.Close()
			return
		}
		p.in = conn
		pending := p.pendingIn
		p.pendingIn = nil
		p.mu.Unlock()
		// Flush pre-connect writes in order. Errors here mean the child
		// dialed and immediately died; the next Write surfaces it.
		for _, chunk := range pending {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
		}
	}()
	go func() {
		conn, acceptErr := outLn.Accept()
		if acceptErr != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			_ = conn.Close()
			return
		}
		p.out = conn
		p.mu.Unlock()
	}()
	return p, nil
}

// WriteToChild writes one raw PCM chunk to the child over the <ccid>.in
// socket. Errors (never panics) while the child has not connected yet or
// after Close.
func (p *AudioPair) WriteToChild(pcm []byte) error {
	p.mu.Lock()
	conn := p.in
	if conn == nil && !p.closed {
		// Pre-dial: buffer the chunk for flush-on-accept. The media WS
		// goes live before the child dials on real calls, and the splice
		// must not error (or lose audio) over that ordering.
		if len(p.pendingIn)+len(pcm) <= maxPendingInBytes {
			cp := make([]byte, len(pcm))
			copy(cp, pcm)
			p.pendingIn = append(p.pendingIn, cp)
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		return fmt.Errorf("voice: %s.in pre-connect buffer full", p.ccid)
	}
	p.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("voice: child not connected on %s.in", p.ccid)
	}
	if _, err := conn.Write(pcm); err != nil {
		return fmt.Errorf("voice: write %s.in: %w", p.ccid, err)
	}
	return nil
}

// maxPendingInBytes bounds the pre-connect write buffer: 128 x 640-byte
// L16@16k chunks is 2.56 s of audio, far past any realistic dial window.
const maxPendingInBytes = 128 * 640

// clientWriteTimeout bounds a single daemon->client audio write, mirroring
// textWriteTimeout on the C1 side (bughunt 2026-11-10 A4): the local
// splice's pacer goroutine calls WriteToClient for every 20 ms chunk, so a
// client that connects and then stops reading (kernel buffer full) would
// block that goroutine FOREVER and take the whole leg's audio with it. The
// deadline degrades the wedged conn to a write error instead.
const clientWriteTimeout = 2 * time.Second

// ErrClientWriteTimeout reports that a daemon->client audio write (or the
// pre-connect accept wait) exceeded its bound. Named consistently with the
// package's other transport sentinels so callers can errors.Is it instead
// of string-matching a wrapped net error.
var ErrClientWriteTimeout = errors.New("voice: client audio write timed out")

// clientAcceptTimeoutDefault bounds how long a single WriteToClient /
// ReadFromMic waits for the client's .out/.in accept. It is far past the
// real dial window (the client dials as soon as the open RPC returns);
// tests lower it via setClientAcceptTimeout to pin the bounded-failure
// path fast. See clientAcceptTimeout.
const clientAcceptTimeoutDefault = 5 * time.Second

// clientAcceptTimeout is the accept-wait bound, a var so tests can shorten
// it. Read/written under acceptTimeoutMu - it is a plain var rather than an
// AudioPair field so no other constructor shape changes.
var (
	clientAcceptTimeout = clientAcceptTimeoutDefault
	acceptTimeoutMu     sync.RWMutex
)

// clientAcceptTimeoutValue returns the current accept-wait bound under the
// guard mutex. Tests lower the bound through setClientAcceptTimeout in
// socket_deadline_test.go; production always reads the default.
func clientAcceptTimeoutValue() time.Duration {
	acceptTimeoutMu.RLock()
	defer acceptTimeoutMu.RUnlock()
	return clientAcceptTimeout
}

// pairInPath returns the .in socket file path for the pair (CL5: the
// LocalCall exposes the pair PATHS; leaf 08's clients dial them).
func pairInPath(p *AudioPair) string {
	return filepath.Join(p.dir, p.ccid+".in")
}

// pairOutPath returns the .out socket file path for the pair.
func pairOutPath(p *AudioPair) string {
	return filepath.Join(p.dir, p.ccid+".out")
}

// ReadFromClient reads raw mic bytes from the CLIENT over the accepted
// <ccid>.in conn (local-leg leaf 07). The local leg's client dials the
// pair like the child does and writes mic bytes there; the splice's
// chunking loop reads them through this accessor. Delegates to
// ReadFromChild: same accepted-conn surface, same errors while nobody
// connected or after Close.
func (p *AudioPair) ReadFromClient(buf []byte) (int, error) {
	return p.ReadFromChild(buf)
}

// WriteToClient writes raw bytes to the CLIENT over the accepted conn
// (local-leg leaf 07). Mirrors ReadFromMic: the client dials only after
// the open RPC returns, so this WAITS for the .out accept before writing.
// Dropping audio instead would starve the client's speaker mid-call.
//
// Both waits are BOUNDED (the accept wait by clientAcceptTimeout, the
// conn.Write by clientWriteTimeout), and the conn.Write deadline is CLEARED
// afterwards so no later writer inherits a stale bound - the same posture
// as TextServer.writeChild. An unbounded wait was the defect: a client that
// never dialed spun this at 100 Hz forever, and a client that connected
// then stopped reading blocked the local splice's pacer goroutine
// permanently.
func (p *AudioPair) WriteToClient(pcm []byte) (int, error) {
	deadline := time.Now().Add(clientAcceptTimeoutValue())
	var conn net.Conn
	for {
		p.mu.Lock()
		conn = p.out
		closed := p.closed
		p.mu.Unlock()
		if conn != nil || closed {
			break
		}
		if !time.Now().Before(deadline) {
			return 0, fmt.Errorf("voice: client did not connect on %s.out within %s: %w",
				p.ccid, clientAcceptTimeoutValue(), ErrClientWriteTimeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if conn == nil {
		return 0, fmt.Errorf("voice: client not connected on %s.out", p.ccid)
	}
	if err := conn.SetWriteDeadline(time.Now().Add(clientWriteTimeout)); err != nil {
		return 0, fmt.Errorf("voice: set client write deadline %s.out: %w", p.ccid, err)
	}
	n, err := conn.Write(pcm)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return n, fmt.Errorf("voice: write %s.out (client) exceeded %s: %w",
				p.ccid, clientWriteTimeout, ErrClientWriteTimeout)
		}
		return n, fmt.Errorf("voice: write %s.out (client): %w", p.ccid, err)
	}
	// Clear the deadline so a later writer never inherits a stale bound.
	_ = conn.SetWriteDeadline(time.Time{})
	return n, nil
}

// ReadFromChild reads raw PCM from the child over the <ccid>.out socket.
// Errors while the child has not connected yet or after Close.
func (p *AudioPair) ReadFromChild(buf []byte) (int, error) {
	p.mu.Lock()
	conn := p.out
	p.mu.Unlock()
	if conn == nil {
		return 0, fmt.Errorf("voice: child not connected on %s.out", p.ccid)
	}
	n, err := conn.Read(buf)
	if err != nil {
		return n, fmt.Errorf("voice: read %s.out: %w", p.ccid, err)
	}
	return n, nil
}

// ReadFromMic reads raw bytes the CLIENT wrote over the accepted <ccid>.in
// conn (local-leg client pair: the client dials <ccid>.c.in and writes
// its mic there; the child pair's .in accept stays the child's). The
// client dials only AFTER the open RPC returns - i.e. after the splice
// started - so this call WAITS for the accept before reading. A poll
// loop, not a condition variable: the accept is a one-shot and 10 ms
// granularity is far below audio timescales.
//
// The wait is BOUNDED by clientAcceptTimeout (the same bound WriteToClient
// uses): a client that never dials used to spin this at 100 Hz for the
// life of the call. Close still ends the wait immediately - teardown is
// never the path that has to wait out the deadline.
func (p *AudioPair) ReadFromMic(buf []byte) (int, error) {
	deadline := time.Now().Add(clientAcceptTimeoutValue())
	for {
		p.mu.Lock()
		conn := p.in
		closed := p.closed
		p.mu.Unlock()
		if conn != nil {
			n, err := conn.Read(buf)
			if err != nil {
				return n, fmt.Errorf("voice: read %s.in (client mic): %w", p.ccid, err)
			}
			return n, nil
		}
		if closed {
			return 0, fmt.Errorf("voice: client not connected on %s.in (pair closed)", p.ccid)
		}
		if !time.Now().Before(deadline) {
			return 0, fmt.Errorf("voice: client mic did not connect on %s.in within %s: %w",
				p.ccid, clientAcceptTimeoutValue(), ErrClientWriteTimeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// CloseWriteChild half-closes the daemon->child mic direction on the
// accepted <ccid>.in conn: the child's audio pump sees EOF, closes its
// PCM channel, and the STT adapter flushes the buffered utterance
// (end-of-speech for file mode, where no more mic chunks ever arrive).
// Errors while the child has not connected or after Close.
func (p *AudioPair) CloseWriteChild() error {
	p.mu.Lock()
	conn := p.in
	p.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("voice: child not connected on %s.in", p.ccid)
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("voice: %s.in is not a unix conn; no half-close", p.ccid)
	}
	if err := uc.CloseWrite(); err != nil {
		return fmt.Errorf("voice: half-close %s.in: %w", p.ccid, err)
	}
	return nil
}

// Close closes both listeners and any accepted connections and removes
// both socket files. Safe to call multiple times.
func (p *AudioPair) Close() error {
	var closeErr error
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		in := p.in
		p.in = nil
		out := p.out
		p.out = nil
		p.pendingIn = nil
		closeFn := p.closeFn
		p.mu.Unlock()

		if closeFn != nil {
			closeFn()
		}
		if in != nil {
			_ = in.Close()
		}
		if out != nil {
			_ = out.Close()
		}
		// Remove the socket files regardless of listener close errors:
		// leaking per-call files on disk is worse than a stale-listener
		// errno here, and NewAudioPair removes stale files defensively
		// anyway.
		for _, suffix := range []string{".in", ".out"} {
			if err := os.Remove(filepath.Join(p.dir, p.ccid+suffix)); err != nil && !os.IsNotExist(err) {
				closeErr = fmt.Errorf("voice: remove %s%s: %w", p.ccid, suffix, err)
			}
		}
	})
	return closeErr
}
