package clipstore

// Bughunt 2026-11-30 P1-3 pin: the sweeper may unlink a .pcm while a
// playback reader holds it open. The documented contract (Sweep doc
// comment): POSIX unlink-while-open semantics keep the playing fd's inode
// alive, so the in-flight read drains to its last byte; a FRESH open of
// the key after the sweep misses and falls through to re-render.
//
// This pin exercises the exact consequence. Reverting the semantics is
// impossible at the syscall level, but the pin still guards the two
// halves of the contract separately:
//
//   - the reader half: every byte of an opened clip is readable AFTER the
//     sweeper has removed the pair (fd keeps the inode);
//   - the fresh-open half: Has/Get of the swept key miss afterward, so the
//     caller re-renders instead of serving a truncated or missing clip.

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"
)

// TestSweepUnlinkWhileOpenReaderSurvives pins P1-3: a reader holding a
// clip open continues to read the FULL payload after a sweep deletes the
// pair, and a fresh open of the same key afterward misses (re-render
// posture, the documented fallback).
func TestSweepUnlinkWhileOpenReaderSurvives(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	// 2h-old ephemeral clip: inside the keyed account but past a 1h TTL,
	// so ONE sweep deletes it while our reader holds the fd.
	key := sweepGatePut(t, s, "campaign opening mid-playback", ClassEphemeral, 2*time.Hour)

	rc, meta, err := s.Get(key)
	if err != nil {
		t.Fatalf("get before sweep: %v", err)
	}
	want := meta.Bytes
	if want <= 0 {
		t.Fatalf("meta bytes = %d, want the stored payload size", want)
	}

	stats, err := s.Sweep(context.Background(), SweepPolicy{EphemeralTTL: time.Hour})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stats.DeletedEphemeral != 1 {
		t.Fatalf("DeletedEphemeral = %d, want 1 (the open clip IS past the TTL)", stats.DeletedEphemeral)
	}
	// The names are gone from the directory.
	if _, err := os.Stat(s.Dir() + "/" + key + ".pcm"); !os.IsNotExist(err) {
		t.Fatalf("swept pcm still on disk: err=%v (the sweep must unlink the pair)", err)
	}

	// The open reader drains the FULL payload from the unlinked inode
	// (POSIX unlink-while-open: the documented safety posture).
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read after unlink: %v", err)
	}
	if int64(len(got)) != want {
		t.Fatalf("post-unlink read = %d bytes, want %d (the playing fd must keep the inode)", len(got), want)
	}
	if !bytes.Equal(got, bytes.Repeat([]byte{0x41}, len(got))) {
		t.Fatal("post-unlink read returned wrong bytes")
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("close reader: %v", err)
	}

	// A FRESH open of the swept key misses: Has is false and Get wraps
	// os.ErrNotExist, so the say lane falls through to live re-render.
	if s.Has(key) {
		t.Fatal("Has=true after the pair was swept (fresh opens must miss and re-render)")
	}
	if _, _, err := s.Get(key); err == nil {
		t.Fatal("Get after sweep returned no error; want a miss that triggers re-render")
	}
}
