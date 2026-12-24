package builtin

import (
	"strings"
	"testing"
)

// Issue #57 close-out pin (6bf9b3ca2): file_write's description must keep
// the CREATION claim front-loaded. Live 2026-09-24 probes of the
// LFM2.5-8B showed it declining with "the functionality to create a file
// is not available in the provided tools" — it did not believe a
// write-shaped tool could create. The first clause corrects the model's
// self-model before the write semantics; any rewording that buries
// "Creates a new file" re-opens the prose-answer residual.
func TestIssue57_WriteFileDescriptionCreationFrontLoaded(t *testing.T) {
	desc := NewWriteFileTool(nil).Description()
	if !strings.HasPrefix(desc, "Creates a new file") {
		t.Fatalf("file_write description must START with the creation claim (6bf9b3ca2 self-model fix), got: %.100s", desc)
	}
	if !strings.Contains(desc, "overwrites") {
		t.Fatal("file_write description lost the overwrite semantics")
	}
}
