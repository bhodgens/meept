//go:build e2e

// Gate leaf 00T — source digest + spill recall tests (row F8; owner leaf
// 03-03; spill.go Spill + the NEW ReadSpilled are the contract surface).
//
// RED today: [agent.tool_digest] config keys are inert and the digest entry
// hook does not exist. ReadSpilled (03-03's one exported addition) is also
// undefined — the compile error IS the gate.
package contextengineering

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
)

// TestSourceDigestAtEntry (F8a): an over-threshold tool output (ToolResultMaxTokens
// = 3000 at loop.go:5669) is digested AT RESULT-ENTRY time when
// [agent.tool_digest].enabled — the conversation (and the recorded request
// bodies) carry the digest + pointer line INSIDE the TOOL_OUTPUT fence, not
// the raw bytes. RED: config keys inert, no entry hook.
func TestSourceDigestAtEntry(t *testing.T) {
	var _ = llm.NewSpillService // spill surface exists; the digest hook above it does not

	s := ceStack(t, map[string]any{
		"agent.tool_digest.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f8", s.ProjectDir)

	// Oversized tool output (~9KB, 3x the 3000-token ceiling): a read of a
	// big seeded file.
	big := strings.Repeat("digestable line with identifiers ce_f8_fn_a and ce_f8_fn_b\n", 160)
	artifact := s.ProjectDir + "/ce-f8-big.txt"
	if err := writeFileAtomic(t, artifact, big); err != nil {
		t.Fatalf("seed big file: %v", err)
	}
	s.Fake.EnqueueToolCalls(harness.ToolCall{
		Name:      "file_read",
		Arguments: `{"path":"` + artifact + `","limit":2000}`,
	})
	s.Fake.SetPostToolText("Digest probe complete.")

	s.ChatTurn(t, sessionID, "ce-f8-probe: read the big file", 120*time.Second)

	sawDigest := false
	for _, body := range executorRequests(s.Fake) {
		raw := mustJSON(body)
		if strings.Contains(raw, "re-read with the file tool") {
			sawDigest = true
			// The digest must live INSIDE the fence (fence identity rule):
			// pointer line appears between the fence markers.
			start := strings.Index(raw, "<<<TOOL_OUTPUT:")
			end := strings.Index(raw, "<<<END_TOOL_OUTPUT>>>")
			if start < 0 || end < start || !strings.Contains(raw[start:end], "re-read with the file tool") {
				t.Fatalf("F8 RED: pointer line rendered OUTSIDE the tool-output fence (digest must live inside; fence bytes byte-identical)")
			}
		}
	}
	if !sawDigest {
		t.Fatalf("F8 RED: an over-threshold tool output rendered WITHOUT a digest/pointer — the [agent.tool_digest] entry hook does not exist (config key inert)")
	}
}

// TestSpillRecallPointer (F8b): the pointer line names the spilled file;
// ReadSpilled (03-03's exported recall helper) reads the ORIGINAL bytes back
// byte-identical. RED: ReadSpilled undefined — the compile error is the gate.
func TestSpillRecallPointer(t *testing.T) {
	original := "ce-f8b spill recall probe: the original bytes, exactly."
	svc := llm.NewSpillService(t.TempDir())
	pointer, err := svc.Spill(context.Background(), "sess-ce-f8b", original)
	if err != nil {
		t.Fatalf("Spill: %v", err)
	}

	// Parse the pointer line (spill.go:24 spillPointerFormat):
	// "[Output spilled to <path> — re-read with the file tool if needed (N tokens)]"
	open := strings.Index(pointer, "spilled to ")
	if open < 0 {
		t.Fatalf("F8b: unexpected pointer line %q", pointer)
	}
	rest := pointer[open+len("spilled to "):]
	path := rest[:strings.Index(rest, " ")]

	got, err := svc.ReadSpilled(context.Background(), "sess-ce-f8b", path)
	if err != nil {
		t.Fatalf("F8b RED: ReadSpilled = error %v — the recall helper is undefined pre-03-03 (the compile error on the method IS the documented gate); pointer: %q", err, pointer)
	}
	if got != original {
		t.Fatalf("F8b: recalled bytes differ from the original:\n got:  %q\n want: %q", got, original)
	}
}
