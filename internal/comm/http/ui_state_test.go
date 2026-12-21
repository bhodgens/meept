package http

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Tests for the machine-owned ui-state store (issue #299 fix A):
// GET/PUT /api/v1/config/ui-state backed by ui-state.json5, sibling of
// client.json5. The file holds volatile per-client view state; the whole
// point of the split is that client.json5 (the hand-edited file) is never
// written by these paths.

// TestLoadUIState_MissingFileReturnsEmptyObject pins the first-run shape:
// no file = "{}", never a seeded default (clients fall back to their own
// default views; there is nothing to seed).
func TestLoadUIState_MissingFileReturnsEmptyObject(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}

	content, err := cs.LoadUIState()
	if err != nil {
		t.Fatalf("LoadUIState: %v", err)
	}
	if content != "{}" {
		t.Errorf("LoadUIState() = %q, want %q", content, "{}")
	}
}

// TestSaveUIState_RoundTripAndNormalize pins the write path: content is
// accepted as JSON5 (trailing comma tolerated), normalized to clean JSON,
// and written atomically to ui-state.json5 — NOT client.json5.
func TestSaveUIState_RoundTripAndNormalize(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}

	// hujson requires quoted keys (JSON5 comment/trailing-comma tolerance,
	// not full key tolerance), so the fixture uses quoted keys too.
	content := `{ "last_view": { "tui": "agents", "flutter": "/agents", } }`
	if err := cs.SaveUIState(content); err != nil {
		t.Fatalf("SaveUIState: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "ui-state.json5"))
	if err != nil {
		t.Fatalf("read ui-state.json5: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("on-disk file is not valid JSON: %v\n%s", err, raw)
	}
	lv, _ := onDisk["last_view"].(map[string]any)
	if lv == nil || lv["tui"] != "agents" || lv["flutter"] != "/agents" {
		t.Errorf("on-disk last_view = %v, want tui=agents flutter=/agents", onDisk["last_view"])
	}

	// client.json5 untouched by a state write.
	if _, err := os.Stat(filepath.Join(dir, "client.json5")); !os.IsNotExist(err) {
		t.Errorf("client.json5 must not be created by a ui-state write (issue #299): stat err = %v", err)
	}
}

// TestSaveUIState_RejectsNonObject pins the validation: a scalar/array
// root is rejected before any write (the store is an object by contract).
func TestSaveUIState_RejectsNonObject(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}

	for _, bad := range []string{`"just a string"`, `[1,2]`, `42`, `null`} {
		if err := cs.SaveUIState(bad); err == nil {
			t.Errorf("SaveUIState(%s) = nil error, want rejection (non-object root)", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ui-state.json5")); !os.IsNotExist(err) {
		t.Errorf("rejected writes must not leave a file behind: stat err = %v", err)
	}
}

// TestSaveUIState_RejectsMalformedJSON5 pins the validation: garbage is
// rejected, never written.
func TestSaveUIState_RejectsMalformedJSON5(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}

	if err := cs.SaveUIState(`not json {{{`); err == nil {
		t.Error("SaveUIState(malformed) = nil error, want rejection")
	}
}

// TestSaveUIState_OverwritesWholeFile pins the PUT contract: blind replace
// (last-writer-wins), not a merge — the caller read-modify-writes.
func TestSaveUIState_OverwritesWholeFile(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}

	if err := cs.SaveUIState(`{"last_view":{"tui":"chat","flutter":"/a"}}`); err != nil {
		t.Fatalf("first SaveUIState: %v", err)
	}
	if err := cs.SaveUIState(`{"last_view":{"flutter":"/b"}}`); err != nil {
		t.Fatalf("second SaveUIState: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "ui-state.json5"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("on-disk not valid JSON: %v", err)
	}
	lv, _ := onDisk["last_view"].(map[string]any)
	if _, exists := lv["tui"]; exists {
		t.Errorf("whole-file replace left a stale tui key behind: %v", lv)
	}
	if lv["flutter"] != "/b" {
		t.Errorf("flutter = %v, want /b", lv["flutter"])
	}
}
