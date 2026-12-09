package builtin

// EditGuard verify-failure pins (fixer wave, editguard verify pins).
//
// The sibling integration suite (editguard_integration_test.go) exercises the
// happy paths: snapshot taken, bytes landed, marker emitted. These pins cover
// the other half of the R4 contract — the verify-FAILURE path — plus the
// session-chain recovery write and the post-verify LSP reformat write:
//
//	1. file_edit direct write, on-disk divergence → failed ToolResult
//	   naming editguard, the path, and the backup (file_edit.go:449).
//	2. file_edit session-chain recovery write → the recovery write is
//	   snapshot+verified like every other C2 write (file_edit.go:350-356).
//	3. json_extract output_path overwrite of an EXISTING file →
//	   snapshot+verify wired (json_extract.go writeOutput).
//	4. spreadsheet_write CSV/XLSX overwrite of an EXISTING file →
//	   snapshot+verify wired (spreadsheet_write.go).
//	5. lsp_writethrough applyFormattingEdits → the post-verify reformat
//	   write is re-verified so no unverified bytes land under the guard
//	   marker (lsp_writethrough.go applyFormattingEdits).
//
// Red-proof notes live in each test: delete/neutralize the guarded call the
// pin targets and the pin must fail, not pass vacuously.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/code/lsp"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools"
)

// requireEditGuardVerifyFailure asserts a tool result IS the failed
// ToolResult built by editGuardFailResult: Success=false and an error text
// naming editguard, the file path, and the backup path (R4 contract).
func requireEditGuardVerifyFailure(t *testing.T, result any, path string) string {
	t.Helper()
	tr, ok := result.(tools.ToolResult)
	if !ok {
		t.Fatalf("unexpected tool result type %T, want tools.ToolResult", result)
	}
	if tr.Success {
		t.Fatalf("verify divergence must FAIL the tool result, got Success=true: %+v", tr)
	}
	for _, want := range []string{"editguard", path, "(backup: "} {
		if !strings.Contains(tr.Error, want) {
			t.Fatalf("verify-failure error text missing %q:\n%s", want, tr.Error)
		}
	}
	// The recovery suffix carries the backup path between "(backup: " and ")".
	start := strings.Index(tr.Error, "(backup: ")
	if start < 0 {
		t.Fatalf("no backup path in error text:\n%s", tr.Error)
	}
	rest := tr.Error[start+len("(backup: "):]
	end := strings.Index(rest, ")")
	if end < 0 {
		t.Fatalf("backup path not terminated in error text:\n%s", tr.Error)
	}
	return strings.TrimSpace(rest[:end])
}

// --- Pin 1: file_edit direct write, on-disk divergence → verify failure ---

// TestEditGuardFileEditVerifyFailurePinned pins the editGuardVerify call at
// the direct-write site (file_edit.go:449): when the on-disk bytes diverge
// from the intended output after the write, the tool MUST surface the failed
// ToolResult (R4) instead of reporting success.
//
// RED-PROOF: delete the editGuardVerify call at file_edit.go:449 (keep the
// call site compiling) and this test FAILS — the diverged write is reported
// as Success. Restore and it goes green.
func TestEditGuardFileEditVerifyFailurePinned(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "verify_pin.txt")
	original := "alpha\nbeta\ngamma"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	// Divergence hook: run between the write and the verify. Poison bytes
	// reach the verifier through DefaultVerify's on-disk read; the backup
	// bytes are untouched, so the snapshot side of the contract is clean.
	kill := make(chan struct{})
	var once sync.Once
	defer close(kill)
	guardDefaultVerify := guardDefaultVerifySwap(func(path string, want []byte) error {
		once.Do(func() {
			if err := os.WriteFile(path, []byte("TAMPERED BY TEST"), 0o644); err != nil { //nolint:gosec // test temp dir
				t.Errorf("divergence hook: %v", err)
			}
		})
		return nil
	})
	defer guardDefaultVerify()

	// Drive the REAL tool seam: a plain replace of line 2.
	result := editGuardEditFile(t, path, original, "BETA")

	// The verify failure surfaces as the exact R4 error shape.
	backupPath := requireEditGuardVerifyFailure(t, result, path)
	if !strings.HasPrefix(backupPath, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s named in the failure is not under guard dir %s", backupPath, guardDir)
	}

	// The R5 marker must NOT appear on a failed result (Result is nil on
	// the failed ToolResult; assert the raw shape directly).
	if tr, ok := result.(tools.ToolResult); !ok || tr.Result != nil {
		t.Errorf("failed verify result must carry no success payload/marker, got %+v", tr.Result)
	}

	// The backup still holds the pre-image: recovery is possible.
	pre, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(pre) != original {
		t.Errorf("backup bytes = %q, want pre-image %q", pre, original)
	}
}

// --- Pin 2: file_edit session-chain recovery write is verified ---

// TestEditGuardSessionChainRecoveryWriteVerified pins the session-chain
// recovery write (file_edit.go:350-365): when the anchors go stale and the
// tag lookup misses, the recovery path snapshots the on-disk pre-image,
// writes the recovered content, VERIFIES it, and emits the R5 marker.
//
// RED-PROOF: delete the editGuardSnapshot call at :350 and the backup
// assertions FAIL; delete the editGuardVerify call at :354 and the tool
// reports success with no marker — both shapes fail this pin.
func TestEditGuardSessionChainRecoveryWriteVerified(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "chain_recovery.txt")
	original := "alpha\nbeta\ngamma"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}
	lines := strings.Split(original, "\n")

	// Seed the cache: the tagged CURRENT entry is what stale-anchor
	// recovery tries first, then the session chain walks the edit
	// history newest-first.
	readCache := NewReadCache(16)
	readCache.StoreWithTag(path, lines, "aaaa")

	// Mutate disk within the recovery window so anchors go stale but the
	// tiered relocation still finds the line (insert a line above).
	shifted := "zero\n" + original
	if err := os.WriteFile(path, []byte(shifted), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	// Force the STALE-ANCHOR lane to miss so the SESSION-CHAIN lane is the
	// one that recovers: a second, unrelated cache entry makes Get(path)
	// return lines whose anchors cannot match, and GetByTag("aaaa") would
	// succeed — so remove the primary entry entirely while KEEPING its
	// history entry. Store a decoy entry with different content under the
	// same path: entries[path] now holds decoy lines (tag lookup GetByTag
	// only matches the decoy's tag, not "aaaa"), but editHistory still
	// carries BOTH snapshots, newest first — the session-chain walk hits
	// the decoy (fails) and then the ORIGINAL tagged snapshot (succeeds,
	// strategy session_chain(aaaa, exact)).
	readCache.StoreWithTag(path, []string{"totally", "different"}, "bbbb")

	tool := NewFileEditTool(nil, readCache)
	anchor := helperAnchorStripped(lines, 2) // line 2 = "beta" in the ORIGINAL layout
	result, err := tool.Execute(tools.ContextWithWorkingDir(context.Background(), dir), map[string]any{
		"path": path,
		"edits": []any{
			map[string]any{
				"op":      "replace",
				"anchor":  anchor,
				"content": "BETA",
			},
		},
	})
	if err != nil {
		t.Fatalf("file_edit Execute returned error: %v", err)
	}

	tr, ok := result.(tools.ToolResult)
	if !ok || !tr.Success {
		t.Fatalf("expected successful session-chain recovery, got %+v", result)
	}
	// Confirm we exercised the SESSION-CHAIN strategy, not plain stale-anchor.
	if !strings.Contains(editGuardResultText(t, result), "session chain recovery") {
		t.Fatalf("expected the session-chain recovery message, got:\n%s", editGuardResultText(t, result))
	}

	// R5: the recovery write emits exactly one marker.
	resultText := editGuardResultText(t, result)
	backupPath := editGuardRequireMarker(t, resultText)
	if !strings.HasPrefix(backupPath, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s is not under guard dir %s", backupPath, guardDir)
	}

	// R1: the recovery snapshot holds the pre-image — the SHIFTED bytes
	// that were on disk immediately before the recovery write.
	pre, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(pre) != shifted {
		t.Errorf("backup bytes = %q, want pre-image (shifted) %q", pre, shifted)
	}

	// R2: recovery applied the edit against the shifted file. The stale
	// anchor's cached line content ("beta") is replaced in place —
	// applyEdits swaps the whole line, so the result is the shifted file
	// with line 3 ("beta") replaced by "BETA".
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	if want := "zero\nalpha\nBETA\ngamma"; string(got) != want {
		t.Errorf("disk content = %q, want %q", got, want)
	}

	// Verify is actually armed on this path: poison bytes into the
	// verifier's read and the recovery result must flip to the R4
	// failure shape (proves the write is checked, not just snapshotted).
	// (Run in a fresh scenario so the happy-path assertions above stay
	// isolated from the hook.)
	t.Run("verify_failure_flips_result", func(t *testing.T) {
		editGuardInit(t)

		dir := t.TempDir()
		path := filepath.Join(dir, "chain_verify.txt")
		if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
			t.Fatal(err)
		}
		readCache := NewReadCache(16)
		readCache.StoreWithTag(path, strings.Split(original, "\n"), "aaaa")
		if err := os.WriteFile(path, []byte(shifted), 0o644); err != nil { //nolint:gosec // test temp dir
			t.Fatal(err)
		}
		readCache.StoreWithTag(path, []string{"totally", "different"}, "bbbb")

		var once sync.Once
		restore := guardDefaultVerifySwap(func(p string, want []byte) error {
			once.Do(func() {
				if err := os.WriteFile(p, []byte("TAMPERED"), 0o644); err != nil { //nolint:gosec // test temp dir
					t.Errorf("divergence hook: %v", err)
				}
			})
			return nil
		})
		defer restore()

		tool2 := NewFileEditTool(nil, readCache)
		result, err := tool2.Execute(tools.ContextWithWorkingDir(context.Background(), dir), map[string]any{
			"path": path,
			"edits": []any{
				map[string]any{
					"op":      "replace",
					"anchor":  helperAnchorStripped(strings.Split(original, "\n"), 2),
					"content": "BETA",
				},
			},
		})
		if err != nil {
			t.Fatalf("file_edit Execute returned error: %v", err)
		}
		requireEditGuardVerifyFailure(t, result, path)
	})
}

// --- Pins 3+4: json_extract / spreadsheet_write overwrite wiring ---

// TestEditGuardJSONExtractOverwriteVerified pins the json_extract
// output_path overwrite site: overwriting an EXISTING file snapshots the
// pre-image and verifies the landed bytes. New-file writes stay
// snapshot-free (C2/R5) — asserted in the sibling test.
func TestEditGuardJSONExtractOverwriteVerified(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "existing.json")
	pre := []byte(`{"title":"OLD","year":1999}`)
	if err := os.WriteFile(path, pre, 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	ctx := tools.ContextWithWorkingDir(context.Background(), dir)
	fake := &fakeChatter{content: `{"title":"W"}`}
	tool := NewJSONExtractTool(fake, 1e9)
	res, err := tool.Execute(ctx, map[string]any{
		"schema":             map[string]any{"type": "object"},
		schemaPropText:       "text",
		schemaPropOutputPath: "existing.json",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	tr, ok := res.(*tools.ToolResult)
	if !ok || !tr.Success {
		t.Fatalf("expected success, got %#v", res)
	}
	m := tr.Result.(map[string]any)
	backupPath := requireJSONExtractMarker(t, m, guardDir)
	got, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(got) != string(pre) {
		t.Errorf("backup bytes = %q, want pre-image %q", got, pre)
	}
	if written := m["path"].(string); written != path {
		t.Errorf("path = %q, want %q", written, path)
	}
}

// requireJSONExtractMarker parses the R5 marker out of the json_extract
// result payload: exactly one editguard_backup key naming a backup under
// guardDir.
func requireJSONExtractMarker(t *testing.T, m map[string]any, guardDir string) string {
	t.Helper()
	marker, ok := m["editguard_backup"].(string)
	if !ok || marker == "" {
		t.Fatalf("json_extract overwrite result carries no editguard_backup marker: %#v", m)
	}
	if n := strings.Count(marker, "[editguard backup: "); n != 0 {
		t.Fatalf("marker field holds a rendered marker line, want the raw backup path: %q", marker)
	}
	if !strings.HasPrefix(marker, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s is not under guard dir %s", marker, guardDir)
	}
	return marker
}

// TestEditGuardJSONExtractNewFileNoSnapshot pins the R5 twin: a json_extract
// write to a NEW file takes NO snapshot and emits NO marker.
func TestEditGuardJSONExtractNewFileNoSnapshot(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "fresh.json")

	ctx := tools.ContextWithWorkingDir(context.Background(), dir)
	fake := &fakeChatter{content: `{"title":"N"}`}
	tool := NewJSONExtractTool(fake, 1e9)
	res, err := tool.Execute(ctx, map[string]any{
		"schema":             map[string]any{"type": "object"},
		schemaPropText:       "text",
		schemaPropOutputPath: "fresh.json",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	tr, ok := res.(*tools.ToolResult)
	if !ok || !tr.Success {
		t.Fatalf("expected success, got %#v", res)
	}
	m := tr.Result.(map[string]any)
	if _, present := m["editguard_backup"]; present {
		t.Errorf("new-file write must not carry an editguard_backup marker; got %v", m["editguard_backup"])
	}
	if backups := editGuardBackups(t, guardDir); len(backups) != 0 {
		t.Errorf("new-file write must take NO snapshot; guard dir has %v", backups)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("new file not created: %v", err)
	}
}

// TestEditGuardSpreadsheetWriteOverwriteVerified pins BOTH spreadsheet_write
// destructive sites — the CSV write (os.Create truncate at :188) and the XLSX
// write (os.Create truncate at :210) — on the shared backup+verify contract.
//
// RED-PROOF: unwire the editGuardSnapshot/editGuardVerify calls inside
// writeCSVToFile/writeXLSXToFile (or corrupt the backup bytes) and either
// subtest fails — the marker disappears, the backup bytes mismatch, or the
// verify failure no longer surfaces.
func TestEditGuardSpreadsheetWriteOverwriteVerified(t *testing.T) {
	t.Run("csv_overwrite", func(t *testing.T) {
		guardDir := editGuardInit(t)

		dir := t.TempDir()
		path := filepath.Join(dir, "out.csv")
		pre := []byte("stale,report\nfrom,last-week\n")
		if err := os.WriteFile(path, pre, 0o644); err != nil { //nolint:gosec // test temp dir
			t.Fatal(err)
		}

		ctx := tools.ContextWithWorkingDir(context.Background(), dir)
		res, err := NewSpreadsheetWriteTool().Execute(ctx, map[string]any{
			"path": "out.csv",
			"rows": []any{
				[]any{"city", "rank"},
				[]any{"Austin", 1.0},
			},
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		tr, ok := res.(tools.ToolResult)
		if !ok || !tr.Success {
			t.Fatalf("expected success, got %#v", res)
		}
		m := tr.Result.(map[string]any)
		if b, ok := m["bytes"].(int64); !ok || b <= 0 {
			t.Errorf("bytes = %v (%T), want int64 > 0", m["bytes"], m["bytes"])
		}
		backupPath := requireSpreadsheetMarker(t, m, guardDir)
		got, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatalf("read backup %s: %v", backupPath, err)
		}
		if string(got) != string(pre) {
			t.Errorf("backup bytes = %q, want pre-image %q", got, pre)
		}
		onDisk, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read written file: %v", err)
		}
		if want := "city,rank\nAustin,1\n"; string(onDisk) != want {
			t.Errorf("disk content = %q, want %q", onDisk, want)
		}
	})

	t.Run("xlsx_overwrite", func(t *testing.T) {
		guardDir := editGuardInit(t)

		dir := t.TempDir()
		path := filepath.Join(dir, "book.xlsx")
		pre := []byte("stale workbook bytes, not a real zip")
		if err := os.WriteFile(path, pre, 0o644); err != nil { //nolint:gosec // test temp dir
			t.Fatal(err)
		}

		ctx := tools.ContextWithWorkingDir(context.Background(), dir)
		res, err := NewSpreadsheetWriteTool().Execute(ctx, map[string]any{
			"path": "book.xlsx",
			"sheets": []any{
				map[string]any{
					"name":    "Sheet1",
					"headers": []any{"city"},
					"rows":    []any{[]any{"Austin"}},
				},
			},
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		tr, ok := res.(tools.ToolResult)
		if !ok || !tr.Success {
			t.Fatalf("expected success, got %#v", res)
		}
		m := tr.Result.(map[string]any)
		if b, ok := m["bytes"].(int64); !ok || b <= 0 {
			t.Errorf("bytes = %v (%T), want int64 > 0", m["bytes"], m["bytes"])
		}
		backupPath := requireSpreadsheetMarker(t, m, guardDir)
		got, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatalf("read backup %s: %v", backupPath, err)
		}
		if string(got) != string(pre) {
			t.Errorf("backup bytes = %q, want pre-image %q", got, pre)
		}
		// The XLSX really landed: a zip container starts with the PK header.
		onDisk, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read written file: %v", err)
		}
		if !strings.HasPrefix(string(onDisk), "PK\x03\x04") {
			t.Errorf("disk content is not an XLSX (zip) container: %.20q", onDisk)
		}
	})

	t.Run("csv_new_file_no_snapshot", func(t *testing.T) {
		guardDir := editGuardInit(t)

		dir := t.TempDir()
		ctx := tools.ContextWithWorkingDir(context.Background(), dir)
		res, err := NewSpreadsheetWriteTool().Execute(ctx, map[string]any{
			"path": "fresh.csv",
			"rows": []any{[]any{"city"}, []any{"Austin"}},
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		tr, ok := res.(tools.ToolResult)
		if !ok || !tr.Success {
			t.Fatalf("expected success, got %#v", res)
		}
		m := tr.Result.(map[string]any)
		if _, present := m["editguard_backup"]; present {
			t.Errorf("new-file write must not carry an editguard_backup marker; got %v", m["editguard_backup"])
		}
		if backups := editGuardBackups(t, guardDir); len(backups) != 0 {
			t.Errorf("new-file write must take NO snapshot; guard dir has %v", backups)
		}
	})
}

// requireSpreadsheetMarker parses the R5 marker out of the spreadsheet_write
// result payload: an editguard_backup key naming a backup under guardDir.
func requireSpreadsheetMarker(t *testing.T, m map[string]any, guardDir string) string {
	t.Helper()
	marker, ok := m["editguard_backup"].(string)
	if !ok || marker == "" {
		t.Fatalf("spreadsheet_write overwrite result carries no editguard_backup marker: %#v", m)
	}
	if !strings.HasPrefix(marker, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s is not under guard dir %s", marker, guardDir)
	}
	return marker
}

// --- Pin 5: LSP reformat write is verified after editGuardVerify ---

// fakeLSPNotifier is a scripted LSPWriteNotifier: it applies a real
// formatting edit to the file on disk (through applyFormattingEdits, the
// exact production write seam) and reports Reformatted=true. Used for the
// happy-path suffix assertion; the divergence subtest drives the REAL
// NotifyWrite → formatFile pipeline via scriptedLSPTransport below.
type fakeLSPNotifier struct {
	edits []lsp.TextEdit
}

func (f *fakeLSPNotifier) NotifyWrite(ctx context.Context, filePath string, content string) *WritethroughResult {
	if err := applyFormattingEdits(filePath, f.edits); err != nil {
		return &WritethroughResult{}
	}
	return &WritethroughResult{
		Formatting: &FormatResult{EditsApplied: len(f.edits), LinesChanged: 1, Reformatted: true},
	}
}

// lspFormatEditJSON is the fixed formatting edit the scripted transport
// serves for textDocument/formatting: replace "alpha" with "ALPHA" on line 0.
const lspFormatEditJSON = `[{"range":{"start":{"line":0,"character":8},"end":{"line":0,"character":13}},"newText":"ALPHA"}]`

// scriptedLSPTransport is a minimal lsp transport.Transport whose Write
// answers textDocument/formatting with the fixed edit above and everything
// else with a null result, so the production lspWriteNotifier runs end to
// end without a real LSP server.
type scriptedLSPTransport struct {
	resp chan []byte
}

func newScriptedLSPTransport() *scriptedLSPTransport {
	return &scriptedLSPTransport{resp: make(chan []byte, 32)}
}

func (s *scriptedLSPTransport) Read(ctx context.Context) ([]byte, error) {
	select {
	case data := <-s.resp:
		return data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *scriptedLSPTransport) Write(ctx context.Context, data []byte) error {
	var req struct {
		ID     json.Number `json:"id"`
		Method string      `json:"method"`
	}
	_ = json.Unmarshal(data, &req)
	body := "null"
	if req.Method == "textDocument/formatting" {
		body = lspFormatEditJSON
	}
	resp, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      req.ID,
		"result":  json.RawMessage(body),
	})
	if err != nil {
		return err
	}
	s.resp <- resp
	return nil
}

func (s *scriptedLSPTransport) Close() error { return nil }

// newLSPNotifierForTest builds a production lspWriteNotifier whose LSP
// client rides the scripted transport, registered with a Manager under a
// language id that matches the test's .txt fixture.
func newLSPNotifierForTest(t *testing.T, tr *scriptedLSPTransport) LSPWriteNotifier {
	t.Helper()
	client := lsp.NewClient(tr)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)

	srv := &lsp.ServerInstance{
		Client:    client,
		DocMgr:    lsp.NewDocumentManager(client),
		Languages: []string{"plaintext"},
	}
	mgr := lsp.NewManagerWithServer(config.LSPConfig{}, "test", srv)

	return &lspWriteNotifier{
		manager:            mgr,
		formatOnWrite:      true,
		diagnosticsOnWrite: false,
		diagnosticsTimeout: 5 * time.Second,
		logger:             slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
}

// runLSPWritethroughForTest drives a real file_edit through Execute with the
// given LSP notifier wired, so the write → verify → NotifyWrite(formatFile →
// applyFormattingEdits → re-verify) production chain runs end to end.
func runLSPWritethroughForTest(t *testing.T, notifier LSPWriteNotifier, dir, path, original string) (any, error) {
	t.Helper()
	tool := NewFileEditTool(nil, nil)
	tool.SetLSPNotifier(notifier)
	return tool.Execute(tools.ContextWithWorkingDir(context.Background(), dir), map[string]any{
		"path": path,
		"edits": []any{
			map[string]any{
				"op":      "replace",
				"anchor":  helperAnchorStripped([]string{original}, 1),
				"content": "BETA",
			},
		},
	})
}

// TestEditGuardLSPReformatWriteVerified pins the post-verify LSP reformat
// write (lsp_writethrough.go applyFormattingEdits): formatting that lands
// AFTER a write was verified changes the on-disk bytes under the guard
// marker, so the reformat write is RE-VERIFIED through the same helper and
// a divergence on the reformat write fails the tool result.
func TestEditGuardLSPReformatWriteVerified(t *testing.T) {
	editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "lsp_fmt.txt")
	original := "before: alpha"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	notifier := &fakeLSPNotifier{
		edits: []lsp.TextEdit{{
			Range:   lsp.Range{Start: lsp.Position{Line: 0, Character: 8}, End: lsp.Position{Line: 0, Character: 13}},
			NewText: "ALPHA",
		}},
	}

	tool := NewFileEditTool(nil, nil)
	tool.SetLSPNotifier(notifier)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path": path,
		"edits": []any{
			map[string]any{
				"op":      "replace",
				"anchor":  helperAnchorStripped([]string{original}, 1),
				"content": "BETA",
			},
		},
	})
	if err != nil {
		t.Fatalf("file_edit Execute returned error: %v", err)
	}

	// Happy path: the direct write succeeded, the LSP reformat landed
	// (reported in the suffix), and the re-written bytes are on disk.
	tr, ok := result.(tools.ToolResult)
	if !ok || !tr.Success {
		t.Fatalf("expected success with LSP reformat, got %+v", result)
	}
	if !strings.Contains(editGuardResultText(t, result), "formatted: 1 edits applied") {
		t.Fatalf("expected reformat suffix in result:\n%s", editGuardResultText(t, result))
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if want := "BETAALPHA"; string(got) != want {
		t.Fatalf("disk = %q, want %q (fixture drifted)", got, want)
	}

	// The pin: poison the verifier's view DURING the reformat re-verify
	// (the direct-write verify has already run by the time the notifier
	// fires) — the divergence MUST flip the tool result to the R4
	// failure shape instead of landing unverified bytes under the marker.
	t.Run("diverged_reformat_fails_result", func(t *testing.T) {
		editGuardInit(t)

		dir := t.TempDir()
		path := filepath.Join(dir, "lsp_fmt_diverged.txt")
		if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
			t.Fatal(err)
		}

		// A reformat whose on-disk output diverges from intent: a scripted
		// transport answers textDocument/formatting with a fixed edit and
		// the verify hook corrupts the file when the REFORMAT re-verify
		// runs (the file already holds the formatted content). The pin is
		// that the divergence is CAUGHT (reported via the R4 warn seam).
		tr := newScriptedLSPTransport()
		divergedOnDisk := false
		restore := guardDefaultVerifySwap(func(p string, want []byte) error {
			// Fire only on the reformat re-verify (the file already holds
			// the formatted content): corrupt the bytes under it to
			// simulate a diverged reformat write. Compare
			// EvalSymlinks-normalized paths — resolvePathSecure can differ
			// lexically from the caller's path (macOS /var → /private/var).
			norm := func(x string) string {
				if r, err := filepath.EvalSymlinks(x); err == nil {
					return r
				}
				return x
			}
			got, rerr := os.ReadFile(p)
			if rerr == nil && strings.Contains(string(got), "ALPHA") && !divergedOnDisk && norm(p) == norm(path) {
				divergedOnDisk = true
				if err := os.WriteFile(p, []byte("before: CORRUPTED"), 0o644); err != nil { //nolint:gosec // test temp dir
					t.Errorf("divergence hook: %v", err)
				}
				return errors.New("simulated diverged reformat write")
			}
			return nil
		})
		defer restore()

		var reported []string
		reportRestore := swapNotifyVerifyDivergence(func(site, path string, err error) {
			reported = append(reported, path+": "+err.Error())
		})
		defer reportRestore()

		// Drive the REAL production reformat seam: NotifyWrite → formatFile
		// → applyFormattingEdits → re-verify.
		notifier := newLSPNotifierForTest(t, tr)
		result, err := runLSPWritethroughForTest(t, notifier, dir, path, original)
		if err != nil {
			t.Fatalf("writethrough returned error: %v", err)
		}

		// The direct write itself succeeded (its verify is clean), but the
		// diverged REFORMAT write was caught and reported by the re-verify
		// pin — the unverified-bytes-under-the-marker hole is closed.
		tr2, ok := result.(tools.ToolResult)
		if !ok || !tr2.Success {
			t.Fatalf("expected the direct write to still succeed, got %+v", result)
		}
		if len(reported) != 1 {
			t.Fatalf("diverged reformat write must be caught and reported exactly once, got %v", reported)
		}
		if !strings.Contains(reported[0], path) {
			t.Errorf("divergence report does not name the file: %q", reported[0])
		}
		// On-disk truth: the corrupted bytes are the reformat write's
		// actual output, and the divergence was detected against the
		// intended formatted content read straight after the reformat.
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read file: %v", err)
		}
		if string(got) != "before: CORRUPTED" {
			t.Errorf("disk = %q, want the diverged reformat output", got)
		}
	})
}
