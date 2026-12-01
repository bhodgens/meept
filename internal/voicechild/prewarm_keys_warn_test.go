package voicechild

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrewarmKeysNoUnknownCallWarn(t *testing.T) {
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	capLog := newCaptureLogger()
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         capLog.logger(),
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
	waitFor(t, func() bool {
		return capLog.contains(`msg="voicechild: keys for unknown call" call_id=cc-genuinely-unknown`)
	})

	logged := capLog.everything()
	if strings.Contains(logged, `msg="voicechild: keys for unknown call" call_id=prewarm:`) {
		t.Errorf("prewarm keys line logged the unknown-call WARN (issue #210):\n%s", logged)
	}
	if !strings.Contains(logged, `msg="voicechild: keys for unknown call" call_id=cc-genuinely-unknown`) {
		t.Errorf("a genuinely unknown call id must still WARN (issue #210):\n%s", logged)
	}
}
