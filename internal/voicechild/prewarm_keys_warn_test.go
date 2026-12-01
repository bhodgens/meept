package voicechild

// Issue #210 pin: a prewarm connection's keys line carries the reserved
// prewarm call id and by design has NO pipeline, so it must not log the
// "keys for unknown call" WARN; a genuinely unknown call id still does.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrewarmKeysNoUnknownCallWarn(t *testing.T) {
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	var logBuf bytes.Buffer
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	conn := d.serveText()
	defer func() {
		_ = conn.Close()
		<-runDone
	}()

	for _, id := range []string{"prewarm:emp-warn", "cc-genuinely-unknown"} {
		line, err := json.Marshal(map[string]any{
			"call_id": id, "event": "keys", "stt_key": "s", "tts_key": "t",
		})
		if err != nil {
			t.Fatalf("marshal keys line: %v", err)
		}
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatalf("send keys line: %v", err)
		}
	}

	// Ordering anchor: the text loop drains frames in order, so the
	// UNKNOWN id's WARN (which always logs) proves the earlier prewarm
	// keys line was already processed. Without it the suppressed line
	// leaves no observable to wait on.
	deadline := time.After(2 * time.Second)
	for !strings.Contains(logBuf.String(), "keys for unknown call") {
		select {
		case <-deadline:
			t.Fatalf("the unknown-id keys line never WARNed: %s", logBuf.String())
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	logged := logBuf.String()
	if strings.Contains(logged, `msg="voicechild: keys for unknown call" call_id=prewarm:`) {
		t.Errorf("prewarm keys line logged the unknown-call WARN (issue #210):\n%s", logged)
	}
	if !strings.Contains(logged, `msg="voicechild: keys for unknown call" call_id=cc-genuinely-unknown`) {
		t.Errorf("a genuinely unknown call id must still WARN (issue #210):\n%s", logged)
	}
}
