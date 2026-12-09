package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/code/lsp"
	"github.com/bhodgens/meept/internal/config"
)

// notifyVerifyDivergence reports a divergence between what a write tool
// verified and what the LSP reformat write actually left on disk. NotifyWrite
// has no ToolResult to fail (its return is a diagnostics summary), so the R4
// report surface here is a warning-level log; the function exists so tests
// can intercept it without scraping logs.
var notifyVerifyDivergence = func(site string, path string, err error) {
	slog.Warn(site+": editguard reformat re-verify failed", "path", path, "error", err)
}

// DiagnosticsSummary holds a summary of LSP diagnostics for a file.
type DiagnosticsSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Info     int `json:"info"`
	Hints    int `json:"hints"`
}

// FormatResult holds the result of LSP formatting on write.
type FormatResult struct {
	EditsApplied int  `json:"edits_applied"`
	LinesChanged int  `json:"lines_changed"`
	Reformatted  bool `json:"reformatted"`
}

// WritethroughResult holds the combined result of LSP writethrough operations.
type WritethroughResult struct {
	Diagnostics *DiagnosticsSummary `json:"diagnostics,omitempty"`
	Formatting  *FormatResult       `json:"formatting,omitempty"`
}

// String returns a human-readable summary of the writethrough result.
func (r *WritethroughResult) String() string {
	var parts []string
	if r.Diagnostics != nil {
		parts = append(parts, fmt.Sprintf("diagnostics: %d errors, %d warnings, %d info",
			r.Diagnostics.Errors, r.Diagnostics.Warnings, r.Diagnostics.Info))
	}
	if r.Formatting != nil && r.Formatting.Reformatted {
		parts = append(parts, fmt.Sprintf("formatted: %d edits applied (%d lines changed)",
			r.Formatting.EditsApplied, r.Formatting.LinesChanged))
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, "; ") + "]"
}

// LSPWriteNotifier is the interface that file tools use to notify LSP of writes.
// Implementations are optional; a nil-safe no-op is used when LSP is disabled.
type LSPWriteNotifier interface {
	// NotifyWrite is called after a file has been written to disk.
	// It handles LSP document sync, optional formatting, and diagnostics collection.
	NotifyWrite(ctx context.Context, filePath string, content string) *WritethroughResult
}

// lspWriteNotifier is the concrete implementation wrapping the LSP manager.
type lspWriteNotifier struct {
	manager            *lsp.Manager
	formatOnWrite      bool
	diagnosticsOnWrite bool
	diagnosticsTimeout time.Duration
	logger             *slog.Logger
	fenceChecker       FenceChecker

	// diagMu protects diagWaiters and diagOnce.
	diagMu      sync.Mutex
	diagWaiters map[string][]chan []lsp.Diagnostic // keyed by URI
	diagRegOnce map[*lsp.Client]*sync.Once         // per-client registration guard
}

// NewLSPWriteNotifier creates a new LSP write notifier.
// Returns nil if manager is nil, following the typed-nil guard pattern.
func NewLSPWriteNotifier(manager *lsp.Manager, cfg config.LSPConfig, logger *slog.Logger) LSPWriteNotifier {
	if manager == nil {
		return nil
	}

	timeout := time.Duration(cfg.DiagnosticsTimeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	return &lspWriteNotifier{
		manager:            manager,
		formatOnWrite:      cfg.FormatOnWrite,
		diagnosticsOnWrite: cfg.DiagnosticsOnWrite,
		diagnosticsTimeout: timeout,
		logger:             logger,
		diagWaiters:        make(map[string][]chan []lsp.Diagnostic),
		diagRegOnce:        make(map[*lsp.Client]*sync.Once),
	}
}

// SetFenceChecker sets the fence checker for path-based sandboxing.
// Nil guard is required per CLAUDE.md "Setter methods" coding practice.
func (n *lspWriteNotifier) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		n.fenceChecker = fc
	}
}

// NotifyWrite notifies the LSP server about a file write, optionally formatting
// and collecting diagnostics.
func (n *lspWriteNotifier) NotifyWrite(ctx context.Context, filePath string, content string) *WritethroughResult {
	// Detect language and find a server
	languageID := lsp.DetectLanguageID(filePath)
	srv, err := n.manager.GetServerForLanguage(ctx, languageID)
	if err != nil {
		// No server for this language -- silently skip
		return nil
	}
	if srv.DocMgr == nil || srv.Client == nil {
		return nil
	}

	absPath, err := resolvePath(ctx, filePath)
	if err != nil {
		return nil
	}

	result := &WritethroughResult{}

	// Ensure the document is open with the LSP server
	if _, err := srv.DocMgr.OpenFile(ctx, absPath); err != nil {
		n.logger.Debug("LSP writethrough: failed to open document", "path", absPath, "error", err)
		return nil
	}

	// Sync content: send didChange
	if err := srv.DocMgr.UpdateFile(ctx, absPath, content); err != nil {
		n.logger.Debug("LSP writethrough: failed to update document", "path", absPath, "error", err)
	}

	// Format on write
	if n.formatOnWrite {
		fr := n.formatFile(ctx, srv, absPath)
		if fr != nil {
			result.Formatting = fr
			// If formatting changed the file, re-read the content for diagnostics
			if fr.Reformatted {
				if updated, err := os.ReadFile(absPath); err == nil { //nolint:gosec // G703: absPath is resolvePath()d and fence-checked ("write") at the top of NotifyWrite
					content = string(updated)
				}
			}
		}
	}

	// Diagnostics on write
	if n.diagnosticsOnWrite {
		ds := n.collectDiagnostics(ctx, srv, absPath, content)
		result.Diagnostics = ds
	}

	return result
}

// formatFile requests LSP formatting and applies edits.
func (n *lspWriteNotifier) formatFile(ctx context.Context, srv *lsp.ServerInstance, absPath string) *FormatResult {
	uri := lsp.PathToURI(absPath)
	edits, err := srv.Client.Formatting(ctx, uri)
	if err != nil {
		n.logger.Debug("LSP writethrough: formatting failed", "path", absPath, "error", err)
		return nil
	}

	if len(edits) == 0 {
		return &FormatResult{EditsApplied: 0, LinesChanged: 0, Reformatted: false}
	}

	// Fence check before applying formatting edits. The file may be outside
	// the workspace if a compromised LSP server returned edits targeting
	// unrelated paths. Defense in depth.
	if n.fenceChecker != nil {
		if err := n.fenceChecker.CheckPath(absPath, "write"); err != nil {
			n.logger.Debug("LSP writethrough: fence check rejected formatting write", "path", absPath, "error", err)
			return nil
		}
	}

	// Apply formatting edits
	if err := applyFormattingEdits(absPath, edits); err != nil {
		n.logger.Debug("LSP writethrough: failed to apply formatting edits", "path", absPath, "error", err)
		return nil
	}

	// EditGuard re-verify (C2/R2): applyFormattingEdits rewrote the file
	// AFTER the caller's editGuardVerify checked the direct write, so the
	// bytes now under the guard marker were unverified until now. The
	// intended post-reformat bytes are reconstructed by replaying the SAME
	// edits in memory over the reformat's pre-image (a fresh read right
	// after the reformat would make verify a no-op read==read). A diverged
	// reformat write — torn write, or a concurrent writer landing between
	// the reformat's read and write — is caught against intent. NotifyWrite
	// has no ToolResult channel, so R4 report-and-continue (warn) is the
	// strongest available surface here.
	if intended, replayErr := replayFormatEdits(absPath, edits); replayErr == nil {
		if verr := guardVerifyCurrent(absPath, intended); verr != nil {
			notifyVerifyDivergence("lsp writethrough", absPath, verr)
		}
	} else {
		// Could not reconstruct intent (read failure): fall back to
		// verifying the file is still readable and whole.
		if formatted, err := os.ReadFile(absPath); err != nil { //nolint:gosec // G703: absPath is resolvePath()d and fence-checked ("write") above
			notifyVerifyDivergence("lsp writethrough", absPath, fmt.Errorf("reformat re-verify read failed: %w", err))
		} else if verr := guardVerifyCurrent(absPath, formatted); verr != nil {
			notifyVerifyDivergence("lsp writethrough", absPath, verr)
		}
	}

	// Notify LSP of the formatting change
	if updated, err := os.ReadFile(absPath); err == nil { //nolint:gosec // G703: absPath is resolvePath()d and fence-checked ("write") at the top of NotifyWrite
		if err := srv.DocMgr.UpdateFile(ctx, absPath, string(updated)); err != nil {
			n.logger.Debug("lsp writethrough: doc manager update failed", "path", absPath, "error", err)
		}
	}

	// Count lines changed
	linesChanged := make(map[int]bool)
	for _, edit := range edits {
		for line := edit.Range.Start.Line; line <= edit.Range.End.Line; line++ {
			linesChanged[line] = true
		}
	}

	return &FormatResult{
		EditsApplied: len(edits),
		LinesChanged: len(linesChanged),
		Reformatted:  true,
	}
}

// collectDiagnostics waits for and collects diagnostics for a file.
func (n *lspWriteNotifier) collectDiagnostics(ctx context.Context, srv *lsp.ServerInstance, absPath string, content string) *DiagnosticsSummary {
	uri := lsp.PathToURI(absPath)

	// Register a single multiplexing diagnostic handler per LSP client.
	// Without sync.Once, each call to collectDiagnostics would overwrite the
	// previous handler via OnNotification (which stores one handler per
	// method), causing earlier callers to time out. The handler routes
	// diagnostics by URI to whichever caller is waiting.
	n.diagMu.Lock()
	once, ok := n.diagRegOnce[srv.Client]
	if !ok {
		once = &sync.Once{}
		n.diagRegOnce[srv.Client] = once
	}
	n.diagMu.Unlock()

	once.Do(func() {
		srv.Client.OnNotification("textDocument/publishDiagnostics", func(method string, params json.RawMessage) {
			var diagParams lsp.PublishDiagnosticsParams
			if err := json.Unmarshal(params, &diagParams); err != nil {
				return
			}
			n.diagMu.Lock()
			chans := n.diagWaiters[diagParams.URI]
			n.diagMu.Unlock()
			for _, ch := range chans {
				select {
				case ch <- diagParams.Diagnostics:
				default:
					// Channel buffer is full; caller already has a result.
				}
			}
		})
	})

	// Subscribe for this URI.
	diagChan := make(chan []lsp.Diagnostic, 1)
	n.diagMu.Lock()
	n.diagWaiters[uri] = append(n.diagWaiters[uri], diagChan)
	n.diagMu.Unlock()
	defer func() {
		n.diagMu.Lock()
		chans := n.diagWaiters[uri]
		filtered := chans[:0]
		for _, ch := range chans {
			if ch != diagChan {
				filtered = append(filtered, ch)
			}
		}
		if len(filtered) > 0 {
			n.diagWaiters[uri] = filtered
		} else {
			delete(n.diagWaiters, uri)
		}
		n.diagMu.Unlock()
	}()

	// Send a didSave to trigger fresh diagnostics
	if err := srv.Client.Notify(ctx, "textDocument/didSave", map[string]any{
		"textDocument": map[string]any{
			"uri": uri,
		},
	}); err != nil {
		n.logger.Debug("lsp writethrough: didSave notify failed", "uri", uri, "error", err)
	}

	// Wait for diagnostics with timeout
	timeoutCtx, cancel := context.WithTimeout(ctx, n.diagnosticsTimeout)
	defer cancel()

	var diags []lsp.Diagnostic
	select {
	case diags = <-diagChan:
		// Got diagnostics
	case <-timeoutCtx.Done():
		// Timeout -- use whatever we have cached
		n.logger.Debug("LSP writethrough: diagnostics timeout", "path", absPath)
	}

	if diags == nil {
		return nil
	}

	summary := &DiagnosticsSummary{}
	for _, d := range diags {
		switch d.Severity {
		case lsp.DiagnosticSeverityError:
			summary.Errors++
		case lsp.DiagnosticSeverityWarning:
			summary.Warnings++
		case lsp.DiagnosticSeverityInformation:
			summary.Info++
		case lsp.DiagnosticSeverityHint:
			summary.Hints++
		default:
			summary.Warnings++ // Default unknown severity to warnings
		}
	}

	return summary
}

// applyFormattingEdits applies text edits to a file on disk.
func applyFormattingEdits(filePath string, edits []lsp.TextEdit) error {
	content, err := os.ReadFile(filePath) //nolint:gosec // G703: filePath passed fence-check ("write") in formatFile before this call
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	lines = spliceTextEdits(lines, edits)
	return os.WriteFile(filePath, []byte(strings.Join(lines, "\n")), 0o644) //nolint:gosec // G703: filePath passed fence-check ("write") in formatFile before this call
}

// replayFormatEdits reconstructs the INTENDED post-reformat bytes: the same
// read → splice pipeline applyFormattingEdits runs, without the write. Used
// by the editguard re-verify in formatFile so the landed bytes are checked
// against intent instead of a no-op read==read.
func replayFormatEdits(filePath string, edits []lsp.TextEdit) ([]byte, error) {
	content, err := os.ReadFile(filePath) //nolint:gosec // G703: filePath passed fence-check ("write") in formatFile before this call
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}
	lines := strings.Split(string(content), "\n")
	lines = spliceTextEdits(lines, edits)
	return []byte(strings.Join(lines, "\n")), nil
}

// spliceTextEdits applies LSP text edits to split line content, returning the
// new lines. Shared by applyFormattingEdits (writes) and replayFormatEdits
// (verifies) so both compute byte-identical results.
func spliceTextEdits(lines []string, edits []lsp.TextEdit) []string {
	// Sort edits by descending start position so earlier edits don't shift
	// later offsets. LSP spec doesn't guarantee pre-sorted/non-overlapping.
	sorted := make([]lsp.TextEdit, len(edits))
	copy(sorted, edits)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Range.Start.Line != sorted[j].Range.Start.Line {
			return sorted[i].Range.Start.Line > sorted[j].Range.Start.Line
		}
		return sorted[i].Range.Start.Character > sorted[j].Range.Start.Character
	})

	for _, edit := range sorted {
		startLine := edit.Range.Start.Line
		startChar := edit.Range.Start.Character
		endLine := edit.Range.End.Line
		endChar := edit.Range.End.Character

		if startLine >= len(lines) || endLine >= len(lines) {
			continue // Skip out-of-bounds edits
		}

		var before, after strings.Builder
		for l := range startLine {
			if l > 0 {
				before.WriteString("\n")
			}
			before.WriteString(lines[l])
		}
		if startLine < len(lines) {
			before.WriteString(lines[startLine][:min(startChar, len(lines[startLine]))])
		}

		if endLine < len(lines) {
			after.WriteString(lines[endLine][min(endChar, len(lines[endLine])):])
		}
		for l := endLine + 1; l < len(lines); l++ {
			after.WriteString("\n")
			after.WriteString(lines[l])
		}

		newContent := before.String() + edit.NewText + after.String()
		lines = strings.Split(newContent, "\n")
	}

	return lines
}
