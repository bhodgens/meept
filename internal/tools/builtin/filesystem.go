// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

const (
	// MaxReadSize is the maximum file size we will read (5 MB).
	MaxReadSize = 5 * 1024 * 1024
	// MaxWriteSize is the maximum file size we will write (10 MB).
	MaxWriteSize = 10 * 1024 * 1024
	// MaxListEntries is the maximum number of entries to return from list_directory.
	MaxListEntries = 500
)

// FileUnchangedStub is returned when a file has not changed since the last read.
const FileUnchangedStub = "File unchanged since last read. The content from the earlier read is still current — refer to that instead of re-reading."

// ReadFileTool reads the contents of a file.
type ReadFileTool struct {
	tools.ToolDefaults
	checker       *security.PermissionChecker
	readCache     *ReadCache
	fenceChecker  FenceChecker
	secOrch       *intsecurity.Orchestrator
	secretScanner *intsecurity.SecretScanner
}

// NewReadFileTool creates a new file read tool.
func NewReadFileTool(checker *security.PermissionChecker, readCache *ReadCache) *ReadFileTool {
	return &ReadFileTool{checker: checker, readCache: readCache}
}

// SetFenceChecker sets the fence checker for path-based sandboxing.
func (t *ReadFileTool) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		t.fenceChecker = fc
	}
}

// jailedFenceChecker is the optional per-session jail capability a
// FenceChecker may expose (internal/security.FenceChecker.CheckPathJailed,
// issue #138). It is kept OUT of the builtin FenceChecker interface (declared
// in shell.go) so the existing fence doubles stay valid; production fences
// always satisfy it, and a fence that does not simply keeps the pre-jail
// CheckPath behavior.
//
// The #137 follow-on widened the concrete CheckPathJailed signature to
// (path, op, jailRoot, extraRoots ...string) for the per-session scratch
// root. This probe carries the same variadic shape: Go interface methods
// match signatures exactly, and *FenceChecker is the only production
// implementation (the builtin fence doubles implement CheckPath only, so
// the probe fails for them exactly as before and they keep the pre-jail
// CheckPath behavior).
type jailedFenceChecker interface {
	CheckPathJailed(path string, op string, jailRoot string, extraRoots ...string) error
}

// checkPathJailed is the shared session-jail fence call for the filesystem
// tools (issue #138, second half).
//
// NOTE (issue #157): the daemon does NOT wire per-tool fence checkers (leaf
// 01 T3), so this helper is inert on daemon-built fs tools. The #138 jail
// semantics are enforced centrally on every session loop by the re-homed
// session FenceStage (internal/agent/fence_stage.go NewSessionFenceStage);
// do not treat a nil fenceChecker here as "no jail".
//
// The jail root is the SESSION's working directory taken from ctx on EVERY
// call — never a field on the tool, never a mutation of the process-wide
// fence config. That is the whole point: one FenceChecker is shared by every
// tool and every session, so a jail stored on the config would let session A
// retarget session B's checks (the race internal/agent/fence_stage.go was
// written to remove). Passing it per call means two concurrent sessions with
// different worktrees are each fenced to their own root.
//
// A nil fence, a fence without the jail capability, or a session with no
// bound working directory (empty jail) all behave exactly as before.
func checkPathJailed(ctx context.Context, fence FenceChecker, path string, op string) error {
	if fence == nil {
		return nil
	}
	jailRoot := tools.WorkingDirFromContext(ctx)
	if jailRoot == "" {
		return fence.CheckPath(path, op)
	}
	if jailed, ok := fence.(jailedFenceChecker); ok {
		return jailed.CheckPathJailed(path, op, jailRoot)
	}
	return fence.CheckPath(path, op)
}

// checkPathJailed consults the installed fence with the SESSION's jail root
// (issue #138). A nil fence, or a session with no bound working directory
// (empty jail), keeps the legacy CheckPath posture exactly.
func (t *ReadFileTool) checkPathJailed(ctx context.Context, path string, op string) error {
	return checkPathJailed(ctx, t.fenceChecker, path, op)
}

// SetSecurityOrchestrator sets the security orchestrator for output scanning.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *ReadFileTool) SetSecurityOrchestrator(orch *intsecurity.Orchestrator) {
	if orch != nil {
		t.secOrch = orch
	}
}

// SetSecretScanner sets the secret scanner for file content scanning.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *ReadFileTool) SetSecretScanner(scanner *intsecurity.SecretScanner) {
	if scanner != nil {
		t.secretScanner = scanner
	}
}

// secretPronePatterns matches filenames that commonly contain secrets.
var secretPronePatterns = regexp.MustCompile(`(?i)(\.env|\.env\..+|credentials|secrets?\.(ya?ml|json|toml)|\.pem|\.key|id_rsa|id_ed25519|\.p12|\.pfx|\.jks|\.keystore)$`)

// isSecretProneFile returns true if the file path matches known secret-prone patterns.
func isSecretProneFile(path string) bool {
	base := filepath.Base(path)
	return secretPronePatterns.MatchString(base)
}

func (t *ReadFileTool) Name() string { return "file_read" }

func (t *ReadFileTool) Category() string { return "filesystem" }

func (t *ReadFileTool) Description() string {
	return "Read the contents of a file at the given path. Returns the text content. Optionally read a specific line range."
}

func (t *ReadFileTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropPath: {
				Type:        schemaTypeString,
				Description: "Absolute or ~-prefixed path to the file.",
			},
			"offset": {
				Type:        schemaTypeInteger,
				Description: "Line number to start reading from (1-based, optional).",
			},
			schemaPropLimit: {
				Type:        schemaTypeInteger,
				Description: "Maximum number of lines to read (optional).",
			},
			"raw": {
				Type:        schemaTypeBoolean,
				Description: "If true, return content without hashline tags (default false). Use when you need the raw content, not for editing.",
			},
		},
		Required: []string{schemaPropPath},
	}
}

func (t *ReadFileTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	return t.executeRead(ctx, args, nil)
}

// ExecuteStreaming implements tools.StreamingTool with progress updates during file reads.
func (t *ReadFileTool) ExecuteStreaming(ctx context.Context, args map[string]any, onUpdate func(tools.ProgressUpdate)) (any, error) {
	return t.executeRead(ctx, args, onUpdate)
}

// executeRead is the shared core logic for Execute and ExecuteStreaming.
// progress may be nil; all progress calls are guarded.
func (t *ReadFileTool) executeRead(ctx context.Context, args map[string]any, progress func(tools.ProgressUpdate)) (any, error) {
	rawPath, _ := args[schemaPropPath].(string)
	if rawPath == "" {
		return nil, tools.NoPathError("read_file")
	}

	resolved, err := resolvePathSecure(ctx, rawPath)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	// Refuse reads of daemon credential material (dev_key, keys/, secrets/)
	// BEFORE the permission and fence checks — same independence rationale
	// as the write guard: both can be disabled per-session (--nofence) and
	// neither is about daemon-owned credentials (audit M5 Phase 2c).
	if err := guardSecretReadPath(resolved); err != nil {
		return nil, err
	}

	// Permission check
	if t.checker != nil && !t.checker.CheckPath(resolved) {
		return nil, fmt.Errorf("access denied: %s", resolved)
	}

	// Fence check — session jail first (issue #138).
	//
	// A RELATIVE path was already session-bound by resolvePathSecure, but an
	// ABSOLUTE path used to be accepted anywhere the rig-wide allowlist
	// admits, so a session bound to worktree A could write into the rig's
	// repo clone and file_write still answered success. The per-session jail
	// root (tools.WorkingDirFromContext, supplied per call by
	// checkPathJailed) closes that half; an unbound session has no jail and
	// keeps the rig-only posture.
	if err := t.checkPathJailed(ctx, resolved, "read"); err != nil {
		return nil, err
	}

	info, err := os.Stat(resolved)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("file not found: %s", resolved)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot stat file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory, not a file: %s", resolved)
	}
	if info.Size() > MaxReadSize {
		return nil, fmt.Errorf("file too large (%d bytes, max %d)", info.Size(), MaxReadSize)
	}

	if progress != nil {
		progress(tools.ProgressUpdate{
			Message: fmt.Sprintf("reading %s (%d bytes)...", resolved, info.Size()),
			Percent: 10,
		})
	}

	content, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}

	text := string(content)

	// Compute content hash once for both unchanged detection and evidence.
	contentHash := sha256.Sum256(content)
	contentHashHex := hex.EncodeToString(contentHash[:])

	// Return a compact stub when the file has not changed since the last
	// full read. Partial reads (offset/limit) always return content so the
	// caller can request different ranges of an unchanged file.
	if t.readCache != nil {
		offsetVal, _ := args["offset"].(float64)
		limitVal, _ := args["limit"].(float64)
		if offsetVal <= 0 && limitVal <= 0 {
			if cached := t.readCache.GetContentHash(resolved); cached != "" && cached == contentHashHex {
				return tools.ToolResult{
					Success:    true,
					Result:     FileUnchangedStub,
					TaintLabel: taint.TaintUserInput,
				}, nil
			}
		}
	}

	// Sanitize output for injection patterns if security orchestrator is available
	if t.secOrch != nil && t.secOrch.InputSanitizer() != nil {
		sanitizeResult := t.secOrch.InputSanitizer().Sanitize(text)
		if sanitizeResult.WasModified || len(sanitizeResult.ThreatsDetected) > 0 {
			slog.Debug("File content sanitized",
				"path", resolved,
				"threats", len(sanitizeResult.ThreatsDetected),
				"modified", sanitizeResult.WasModified)
		}
		text = sanitizeResult.CleanText
	}

	// Scan secret-prone files for potential secrets and prepend warning.
	if t.secretScanner != nil && isSecretProneFile(resolved) {
		if warning := t.secretScanner.ScanAndReport(text); warning != "" {
			text = warning + "\n" + text
		}
	}

	// Apply line range if requested
	offset, _ := args["offset"].(float64)
	limit, _ := args["limit"].(float64)

	// Split into lines for range selection and context expansion.
	allFileLines := strings.Split(text, "\n")

	// Determine raw mode early so context expansion only applies to hashline output.
	raw, _ := args["raw"].(bool)

	if offset > 0 || limit > 0 {
		lines := allFileLines
		start := 0
		if offset > 0 {
			start = max(
				// Convert to 0-based
				int(offset)-1, 0)
			if start >= len(lines) {
				return "", nil // Empty result if offset beyond file
			}
		}
		end := len(lines)
		if limit > 0 {
			end = min(start+int(limit), len(lines))
		}

		if raw {
			// Raw mode: exact range, no context expansion.
			text = strings.Join(lines[start:end], "\n")
		} else {
			// Hashline mode: expand range with context lines for better editing anchors.
			// Add 1 leading context line when offset > 1.
			contextStart := start
			if offset > 1 && start > 0 {
				contextStart = start - 1
			}
			// Add up to 3 trailing context lines when limit is finite.
			contextEnd := end
			if limit > 0 {
				contextEnd = min(end+3, len(lines))
			}
			text = strings.Join(lines[contextStart:contextEnd], "\n")
		}
	}

	// Generate snapshot tag for this read
	snapshotTag := ""
	if !raw {
		snapshotTag = GenerateSnapshotTag()
	}

	// Store full file snapshot in read cache for edit recovery
	if t.readCache != nil {
		snapshotLines := allFileLines
		if len(snapshotLines) > 0 && snapshotLines[len(snapshotLines)-1] == "" {
			snapshotLines = snapshotLines[:len(snapshotLines)-1]
		}
		if snapshotTag != "" {
			t.readCache.StoreWithTagAndHash(resolved, snapshotLines, snapshotTag, contentHashHex)
		} else {
			t.readCache.Store(resolved, snapshotLines)
		}
	}

	// Apply hashline formatting unless raw mode
	if !raw {
		var linesToFormat []string
		var startLineNum int
		if offset > 0 || limit > 0 {
			linesToFormat = strings.Split(text, "\n")
			// Determine the actual starting line number accounting for context expansion.
			contextStart := 0
			if offset > 0 {
				contextStart = max(int(offset)-1, 0)
				if offset > 1 && contextStart > 0 {
					contextStart-- // 1 leading context line
				}
			}
			startLineNum = contextStart + 1 // 1-based
		} else {
			linesToFormat = strings.Split(text, "\n")
			if len(linesToFormat) > 0 && linesToFormat[len(linesToFormat)-1] == "" {
				linesToFormat = linesToFormat[:len(linesToFormat)-1]
			}
			startLineNum = 1
		}
		if snapshotTag != "" {
			text = FormatSnapshotHashLines(linesToFormat, startLineNum, snapshotTag)
		} else {
			text = FormatHashLines(linesToFormat, startLineNum)
		}
	}

	// Compute evidence: file stat and hash
	evInfo, err := os.Stat(resolved)
	var evidence []models.Evidence
	if err == nil {
		evidence = append(evidence, models.NewEvidence(
			models.EvidenceFileExists,
			resolved,
			fmt.Sprintf("size=%d", evInfo.Size()),
			t.Name(),
		))
	}

	// Reuse the pre-computed content hash for evidence
	evidence = append(evidence, models.NewEvidence(
		models.EvidenceFileHash,
		resolved,
		contentHashHex,
		t.Name(),
	))

	if progress != nil {
		partialJSON, _ := json.Marshal(map[string]any{"path": resolved, "size": len(content)})
		progress(tools.ProgressUpdate{Message: "read complete", Percent: 100, PartialResult: partialJSON})
	}

	return tools.ToolResult{
		Success:    true,
		Result:     text,
		Evidence:   evidence,
		TaintLabel: taint.TaintUserInput, // file content carries user-data provenance for tracking
	}, nil
}

// WriteFileTool writes content to a file.
type WriteFileTool struct {
	tools.ToolDefaults
	checker                *security.PermissionChecker
	lspNotifier            LSPWriteNotifier
	fenceChecker           FenceChecker
	secOrch                *intsecurity.Orchestrator
	pendingChangesRegistry *PendingChangesRegistry
}

// NewWriteFileTool creates a new file write tool.
func NewWriteFileTool(checker *security.PermissionChecker) *WriteFileTool {
	return &WriteFileTool{checker: checker}
}

// SetLSPNotifier sets the LSP write notifier for post-write notifications.
// This is called after tool registration when LSP is available.
func (t *WriteFileTool) SetLSPNotifier(notifier LSPWriteNotifier) {
	if notifier != nil {
		t.lspNotifier = notifier
	}
}

// SetFenceChecker sets the fence checker for path-based sandboxing.
func (t *WriteFileTool) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		t.fenceChecker = fc
	}
}

// checkPathJailed consults the installed fence with the SESSION's jail root
// (issue #138). A nil fence, or a session with no bound working directory
// (empty jail), keeps the legacy CheckPath posture exactly.
func (t *WriteFileTool) checkPathJailed(ctx context.Context, path string, op string) error {
	return checkPathJailed(ctx, t.fenceChecker, path, op)
}

// SetPendingChangesRegistry sets the pending changes registry for the
// preview/accept workflow. When set, writes are staged (no disk I/O) until a
// pending change is accepted via the resolve tool. Follows the typed-nil
// interface guard pattern mandated by CLAUDE.md.
func (t *WriteFileTool) SetPendingChangesRegistry(registry *PendingChangesRegistry) {
	if registry != nil {
		t.pendingChangesRegistry = registry
	}
}

// SetSecurityOrchestrator sets the security orchestrator for input sanitization.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *WriteFileTool) SetSecurityOrchestrator(orch *intsecurity.Orchestrator) {
	if orch != nil {
		t.secOrch = orch
	}
}

func (t *WriteFileTool) Name() string { return "file_write" }

func (t *WriteFileTool) Category() string { return "filesystem" }

func (t *WriteFileTool) Description() string {
	// "Creates a new file" is front-loaded: the LFM2.5 base model's live
	// probes (2026-09-24) showed it declining to act with "the
	// functionality to create a file is not available in the provided
	// tools" — it does not believe a write-shaped tool can create. The
	// creation claim is the first clause so the model's self-model is
	// corrected before the write semantics.
	return "Creates a new file on disk, or overwrites an existing file. Write text content to a file: the file at the given path is created if it does not exist, overwritten if it does. Parent directories are created automatically. The returned evidence (path, size, hash) is proof of the write; do not re-read the file to verify."
}

func (t *WriteFileTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropPath: {
				Type:        schemaTypeString,
				Description: "Absolute or ~-prefixed path to the file.",
			},
			schemaPropContent: {
				Type:        schemaTypeString,
				Description: "The text content to write.",
			},
			"append": {
				Type:        schemaTypeBoolean,
				Description: "If true, append instead of overwrite (default false).",
			},
			"direct": {
				Type:        schemaTypeBoolean,
				Description: "If true, write to disk immediately instead of staging for review. Use for headless/benchmark runs where no accept step will follow.",
			},
		},
		Required: []string{schemaPropPath, schemaPropContent},
	}
}

func (t *WriteFileTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	return t.executeWrite(ctx, args, nil)
}

// ExecuteStreaming implements tools.StreamingTool with progress updates during file writes.
func (t *WriteFileTool) ExecuteStreaming(ctx context.Context, args map[string]any, onUpdate func(tools.ProgressUpdate)) (any, error) {
	return t.executeWrite(ctx, args, onUpdate)
}

// lspNotifyWrite is a helper that calls the LSP notifier and appends results to the summary.
func (t *WriteFileTool) lspNotifyWrite(ctx context.Context, resolved, content string) string {
	if t.lspNotifier == nil {
		return ""
	}
	result := t.lspNotifier.NotifyWrite(ctx, resolved, content)
	if result == nil {
		return ""
	}
	return result.String()
}

// coerceToolBool coerces a tool-argument value to a boolean, tolerating the
// stringified-boolean shapes small models emit ("true", "True", "TRUE",
// "1"). JSON booleans pass through; JSON numbers use the C convention
// (non-zero = true); anything else is false. Used for opt-in flags like
// file_write's "direct" where a false negative (silently staging a write
// the caller asked to land) is far worse than a false positive.
func coerceToolBool(v any) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "true", "1", "yes", "on":
			return true
		}
		return false
	case float64:
		return val != 0
	case int:
		return val != 0
	default:
		return false
	}
}

// executeWrite is the shared core logic for Execute and ExecuteStreaming.
// progress may be nil; all progress calls are guarded.
func (t *WriteFileTool) executeWrite(ctx context.Context, args map[string]any, progress func(tools.ProgressUpdate)) (any, error) {
	rawPath, _ := args[schemaPropPath].(string)
	content, _ := args["content"].(string)
	appendMode, _ := args["append"].(bool)

	// Headless benchmark clients need durable writes: staged writes live in
	// the in-memory registry pending a resolve-tool accept that never comes
	// in non-interactive runs, so the file never lands and evaluators see
	// "no evidence". Opt out via {"direct": true} (meept-bench leaf 02
	// finding) — the caller explicitly accepts immediate disk I/O.
	// e2e run-3 (2026-09-10): the model emitted direct as the STRING "True";
	// the strict bool assertion failed, the write silently staged, and the
	// step "completed" with a file-exists claim that was never true.
	// coerceToolBool tolerates the quoted-boolean shape.
	direct := coerceToolBool(args["direct"])

	if rawPath == "" {
		return nil, tools.NoPathError("write_file")
	}

	// Defensively strip any accidental hashline prefixes from content.
	content = stripHashlinePrefixes(content)

	if len(content) > MaxWriteSize {
		return nil, fmt.Errorf("content too large (max %d bytes)", MaxWriteSize)
	}

	resolved, err := resolvePathSecure(ctx, rawPath)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	// Refuse writes/deletes of the daemon's own config and credential state
	// BEFORE the permission and fence checks, because both can be disabled
	// per-session (--nofence) and neither is about daemon-owned files. See
	// config_guard.go: on 2026-10-09 a benchmark probe wrote "probed." over a
	// 30 KB operator config through this tool and the daemon stopped booting.
	if err := guardProtectedConfigPath(resolved, false); err != nil {
		return nil, err
	}

	// Permission check
	if t.checker != nil && !t.checker.CheckPath(resolved) {
		return nil, fmt.Errorf("access denied: %s", resolved)
	}

	// Fence check — session jail first (issue #138).
	//
	// Relative paths were already session-bound (resolvePathSecure joins them
	// onto tools.WorkingDirFromContext, pinned by
	// TestFileWriteRelativePathUsesContextWorkingDir); the jail now covers the
	// ABSOLUTE half too, so a write into a foreign worktree is refused instead
	// of silently returning success.
	if err := t.checkPathJailed(ctx, resolved, "write"); err != nil {
		return nil, err
	}

	if progress != nil {
		progress(tools.ProgressUpdate{
			Message: fmt.Sprintf("writing %s (%d bytes)...", resolved, len(content)),
			Percent: 10,
		})
	}

	// Preview/accept workflow: when a pending changes registry is wired,
	// stage the write instead of touching disk (mirrors FileEditTool
	// staging) — UNLESS the caller asked for direct I/O or the execution
	// context is AUTONOMOUS. An autonomous run (job-driven step job) has
	// no later interactive turn to resolve the pending change, so staging
	// there is a silent no-op: the step completes, the file never exists,
	// and the model papers over the gap with fabricated file evidence
	// (e2e run 8, 2026-09-11).
	if t.pendingChangesRegistry != nil && !direct && !tools.AutonomousFromContext(ctx) {
		var original []byte
		if data, readErr := os.ReadFile(resolved); readErr == nil {
			original = data
		}

		// The staged end-state: overwrite replaces the pre-image; append
		// concatenates so accept produces the same bytes legacy mode would.
		modified := content
		if appendMode {
			modified = string(original) + content
		}

		sessionID := id.Generate("write-")
		if sid := tools.SessionIDFromContext(ctx); sid != "" {
			sessionID = sid
		} else if sid, ok := ctx.Value(sessionIDContextKey).(string); ok && sid != "" {
			sessionID = sid
		}

		change, err := t.pendingChangesRegistry.StageWrite(sessionID, resolved, original, []byte(modified))
		if err != nil {
			return nil, fmt.Errorf("failed to stage write: %w", err)
		}

		action := "write"
		if appendMode {
			action = "append"
		}
		return tools.ToolResult{
			Success: true,
			Result: fmt.Sprintf("Created pending change %s for %s (%s, %d bytes). Use 'resolve' tool to accept or reject.",
				change.ID, resolved, action, len(content)),
			Evidence: []models.Evidence{
				models.NewEvidence("pending_change_created", resolved, change.ID, t.Name()),
			},
		}, nil
	}

	// Create parent directories
	dir := filepath.Dir(resolved)
	//nolint:gosec // user config directory/file permissions
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create directory: %w", err)
	}

	var flag int
	if appendMode {
		flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	} else {
		flag = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}

	// EditGuard (C2 row 4): snapshot the existing file ONLY when it exists
	// and this is an overwrite (not append, not a new-file create). Append
	// and create take NO snapshot and append NO marker (R5).
	var backupPath string
	if !appendMode {
		if preData, readErr := os.ReadFile(resolved); readErr == nil {
			backupPath = editGuardSnapshot("file_write", resolved, preData)
		}
	}

	//nolint:gosec // user config directory/file permissions
	f, err := os.OpenFile(resolved, flag, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	if _, err := f.WriteString(content); err != nil {
		return nil, fmt.Errorf("failed to write file: %w", err)
	}

	// EditGuard (C2 row 4): verify the write landed the intended bytes.
	// Overwrite only — an append's on-disk result is pre-image+content, not
	// `content`, so the whole-file hash compare does not apply (and append
	// takes no snapshot/marker per C2/R5).
	if !appendMode {
		if verr := editGuardVerify("file_write", resolved, backupPath, []byte(content)); verr != nil {
			return editGuardFailResult("file_write", resolved, backupPath, verr), nil
		}
	}

	// LSP writethrough notification
	lspSuffix := t.lspNotifyWrite(ctx, resolved, content)

	// Compute evidence: file stat and hash
	info, statErr := os.Stat(resolved)
	if statErr != nil {
		slog.Warn("WriteFileTool: failed to stat file for evidence", "path", resolved, "error", statErr)
	}

	var hash string
	hashData, hashErr := os.ReadFile(resolved)
	if hashErr != nil {
		slog.Warn("WriteFileTool: failed to read file for hash", "path", resolved, "error", hashErr)
	} else {
		h := sha256.Sum256(hashData)
		hash = hex.EncodeToString(h[:])
	}

	action := "wrote"
	if appendMode {
		action = "appended to"
	}

	// Build evidence list
	evidence := []models.Evidence{}
	if statErr == nil {
		evidence = append(evidence, models.NewEvidence(
			models.EvidenceFileExists,
			resolved,
			fmt.Sprintf("size=%d", info.Size()),
			t.Name(),
		))
	}
	if hash != "" {
		evidence = append(evidence, models.NewEvidence(
			models.EvidenceFileHash,
			resolved,
			hash,
			t.Name(),
		))
	}

	if progress != nil {
		partialJSON, _ := json.Marshal(map[string]any{"path": resolved, "bytes": len(content)})
		progress(tools.ProgressUpdate{Message: "write complete", Percent: 100, PartialResult: partialJSON})
	}

	msg := fmt.Sprintf("Successfully %s %s (%d bytes)", action, resolved, len(content))
	if lspSuffix != "" {
		msg += lspSuffix
	}
	msg = editGuardMarker(msg, backupPath)

	return tools.ToolResult{
		Success:  true,
		Result:   msg,
		Evidence: evidence,
	}, nil
}

// DeleteFileTool deletes a file from the filesystem.
type DeleteFileTool struct {
	tools.ToolDefaults
	checker      *security.PermissionChecker
	fenceChecker FenceChecker
	secOrch      *intsecurity.Orchestrator
}

// NewDeleteFileTool creates a new file delete tool.
func NewDeleteFileTool(checker *security.PermissionChecker) *DeleteFileTool {
	return &DeleteFileTool{checker: checker}
}

// SetFenceChecker sets the fence checker for path-based sandboxing.
func (t *DeleteFileTool) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		t.fenceChecker = fc
	}
}

// checkPathJailed consults the installed fence with the SESSION's jail root
// (issue #138). A nil fence, or a session with no bound working directory
// (empty jail), keeps the legacy CheckPath posture exactly.
func (t *DeleteFileTool) checkPathJailed(ctx context.Context, path string, op string) error {
	return checkPathJailed(ctx, t.fenceChecker, path, op)
}

// SetSecurityOrchestrator sets the security orchestrator for audit logging.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *DeleteFileTool) SetSecurityOrchestrator(orch *intsecurity.Orchestrator) {
	if orch != nil {
		t.secOrch = orch
	}
}

func (t *DeleteFileTool) Name() string { return "file_delete" }

func (t *DeleteFileTool) Category() string { return "filesystem" }

func (t *DeleteFileTool) Description() string {
	return "Delete a file at the given path. This is a destructive operation and cannot be undone."
}

func (t *DeleteFileTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropPath: {
				Type:        schemaTypeString,
				Description: "Absolute or ~-prefixed path to the file to delete.",
			},
		},
		Required: []string{schemaPropPath},
	}
}

func (t *DeleteFileTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	rawPath, _ := args[schemaPropPath].(string)
	if rawPath == "" {
		return nil, tools.NoPathError("delete_file")
	}

	resolved, err := resolvePathSecure(ctx, rawPath)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	// Refuse writes/deletes of the daemon's own config and credential state
	// BEFORE the permission and fence checks, because both can be disabled
	// per-session (--nofence) and neither is about daemon-owned files. See
	// config_guard.go: on 2026-10-09 a benchmark probe wrote "probed." over a
	// 30 KB operator config through this tool and the daemon stopped booting.
	if err := guardProtectedConfigPath(resolved, false); err != nil {
		return nil, err
	}

	// Permission check
	if t.checker != nil && !t.checker.CheckPath(resolved) {
		return nil, fmt.Errorf("access denied: %s", resolved)
	}

	// Fence check — session jail first (issue #138): a delete outside the
	// bound worktree is refused even though the rig-wide allowlist admits it.
	if err := t.checkPathJailed(ctx, resolved, "write"); err != nil {
		return nil, err
	}

	info, err := os.Stat(resolved)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("file not found: %s", resolved)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot stat file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory, not a file: %s", resolved)
	}

	// EditGuard (C2 row 5): snapshot the file's bytes before unlinking —
	// the backup becomes the only remaining copy. No verify after a
	// delete.
	//
	// Race note (bughunt 2026-12-08 Finding 6): the pre-image read and
	// the delete decision come from ONE read. Previously the backup fed
	// on mustReadIfExists, which returned nil on ANY read error, so a
	// file that vanished or became unreadable between the stat above and
	// this read was deleted with a zero-byte .bak as "the only remaining
	// copy". Now a failed pre-image read ABORTS the delete: either the
	// same bytes that are backed up are the bytes whose absence the
	// Remove confirms, or the tool errors out with the file still
	// intact. The stat→read window can still observe a concurrent
	// REWRITE (the read is a consistent snapshot of whatever bytes are
	// current at read time), but it can no longer observe a VANISHED
	// file as an empty backup.
	preImage, err := readPreImageForDelete(resolved)
	if err != nil {
		return nil, err
	}
	backupPath := editGuardSnapshot("file_delete", resolved, preImage)

	if err := os.Remove(resolved); err != nil {
		return nil, fmt.Errorf("failed to delete file: %w", err)
	}

	// Store file info for evidence before deletion
	fileSize := info.Size()

	// Verify deletion
	_, verifyErr := os.Stat(resolved)
	// The evidence asserts the NEGATIVE fact (path is gone). Emitting
	// file_exists here failed every file_delete step at validation
	// ("file not found") and burned the tactical retry budget
	// (bughunt 2026-11-24 P1).
	evidence := []models.Evidence{
		models.NewEvidence(
			models.EvidenceFileDeleted,
			resolved,
			fmt.Sprintf("removed bytes=%d", fileSize),
			t.Name(),
		),
	}
	if verifyErr == nil {
		// File still exists - deletion may have failed
		slog.Warn("DeleteFileTool: file still exists after deletion", "path", resolved)
	}

	return tools.ToolResult{
		Success:  true,
		Result:   editGuardMarker(fmt.Sprintf("Successfully deleted %s (%d bytes)", resolved, fileSize), backupPath),
		Evidence: evidence,
	}, nil
}

// ListDirectoryTool lists the contents of a directory.
type ListDirectoryTool struct {
	tools.ToolDefaults
	checker      *security.PermissionChecker
	fenceChecker FenceChecker
	secOrch      *intsecurity.Orchestrator
}

// NewListDirectoryTool creates a new list directory tool.
func NewListDirectoryTool(checker *security.PermissionChecker) *ListDirectoryTool {
	return &ListDirectoryTool{checker: checker}
}

// SetFenceChecker sets the fence boundary checker for path validation.
func (t *ListDirectoryTool) SetFenceChecker(fc FenceChecker) {
	if fc != nil {
		t.fenceChecker = fc
	}
}

// checkPathJailed consults the installed fence with the SESSION's jail root
// (issue #138). A nil fence, or a session with no bound working directory
// (empty jail), keeps the legacy CheckPath posture exactly.
func (t *ListDirectoryTool) checkPathJailed(ctx context.Context, path string, op string) error {
	return checkPathJailed(ctx, t.fenceChecker, path, op)
}

// SetSecurityOrchestrator sets the security orchestrator for output scanning.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *ListDirectoryTool) SetSecurityOrchestrator(orch *intsecurity.Orchestrator) {
	if orch != nil {
		t.secOrch = orch
	}
}

func (t *ListDirectoryTool) Name() string { return "list_directory" }

func (t *ListDirectoryTool) Category() string { return "filesystem" }

func (t *ListDirectoryTool) Description() string {
	return "List files and directories at the given path. Returns names, types, and sizes. " +
		"Path is optional: omit it to list the session's working directory."
}

func (t *ListDirectoryTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropPath: {
				Type: schemaTypeString,
				Description: "Optional. Absolute or ~-prefixed path to the directory. " +
					"Omitted: lists the session working directory (errors when the session has none).",
			},
			"recursive": {
				Type:        schemaTypeBoolean,
				Description: "If true, list recursively (default false).",
			},
			"max_entries": {
				Type:        schemaTypeInteger,
				Description: "Maximum number of entries to return (default 200).",
			},
		},
		// path is deliberately NOT required: an omitted path lists the
		// session working directory, and a session with no working
		// directory at all gets the actionable tools.ErrNoWorkingDir
		// sentinel from Execute (workdir_ctx.go) — the registry schema
		// gate must not shadow that sentinel with invalid_args.
	}
}

// DirEntry represents a single entry in a directory listing.
type DirEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
}

// ListResult is the result of a directory listing.
type ListResult struct {
	Path      string     `json:"path"`
	Entries   []DirEntry `json:"entries"`
	Count     int        `json:"count"`
	Truncated bool       `json:"truncated"`
}

func (t *ListDirectoryTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	rawPath, _ := args[schemaPropPath].(string)
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		// No explicit path: default to the session working directory
		// injected by the agent loop. An empty context dir means the turn
		// has no working directory at all: fail with the actionable
		// ErrNoWorkingDir (never the daemon's process cwd — nearly never
		// the user's project).
		rawPath = tools.WorkingDirFromContext(ctx)
	}
	recursive, _ := args["recursive"].(bool)
	maxEntries := 200
	if maxVal, ok := args["max_entries"].(float64); ok && maxVal > 0 {
		maxEntries = min(int(maxVal), MaxListEntries)
	}

	if rawPath == "" {
		return nil, tools.NoWorkingDirError("list_directory")
	}

	resolved, err := resolvePathSecure(ctx, rawPath)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	// Permission check
	if t.checker != nil && !t.checker.CheckPath(resolved) {
		return nil, fmt.Errorf("access denied: %s", resolved)
	}

	// Fence check — session jail first (issue #138). Relative paths (including
	// an omitted path, which defaults to the session working directory above)
	// were already session-bound; the jail now also refuses an ABSOLUTE
	// listing outside the bound worktree.
	if err := t.checkPathJailed(ctx, resolved, "read"); err != nil {
		return nil, err
	}

	info, err := os.Stat(resolved)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("directory not found: %s", resolved)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot stat path: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a directory: %s", resolved)
	}

	var entries []DirEntry
	var truncated bool

	if recursive {
		entries, truncated = t.listRecursive(resolved, maxEntries)
	} else {
		var err error
		entries, truncated, err = t.listDirect(resolved, maxEntries)
		if err != nil {
			return ListResult{}, fmt.Errorf("failed to list directory: %w", err)
		}
	}

	result := ListResult{
		Path:      resolved,
		Entries:   entries,
		Count:     len(entries),
		Truncated: truncated,
	}

	// Build evidence: directory listing confirmation
	evidence := []models.Evidence{
		models.NewEvidence(
			models.EvidenceFileExists,
			resolved,
			fmt.Sprintf("entries=%d,recursive=%v,truncated=%v", len(entries), recursive, truncated),
			t.Name(),
		),
	}

	return tools.ToolResult{
		Success:  true,
		Result:   result,
		Evidence: evidence,
	}, nil
}

func (t *ListDirectoryTool) listDirect(dir string, maxEntries int) ([]DirEntry, bool, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, err
	}

	entries := make([]DirEntry, 0, len(dirEntries))
	truncated := false

	for _, de := range dirEntries {
		if len(entries) >= maxEntries {
			truncated = true
			break
		}

		entry := DirEntry{
			Name: de.Name(),
		}

		if de.IsDir() {
			entry.Type = "directory"
		} else {
			entry.Type = "file"
			if info, err := de.Info(); err == nil {
				size := info.Size()
				entry.Size = &size
			}
		}

		entries = append(entries, entry)
	}

	return entries, truncated, nil
}

func (t *ListDirectoryTool) listRecursive(root string, maxEntries int) ([]DirEntry, bool) {
	entries := make([]DirEntry, 0)
	truncated := false
	errorCount := 0

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			errorCount++
			slog.Debug("listRecursive: skipping entry", "path", path, "error", err)
			return nil // Skip errors (permission denied, etc.)
		}

		// Skip the root directory itself
		if path == root {
			return nil
		}

		if len(entries) >= maxEntries {
			truncated = true
			return filepath.SkipAll
		}

		relPath, _ := filepath.Rel(root, path)

		entry := DirEntry{
			Name: relPath,
		}

		if d.IsDir() {
			entry.Type = "directory"
		} else {
			entry.Type = "file"
			if info, err := d.Info(); err == nil {
				size := info.Size()
				entry.Size = &size
			}
		}

		entries = append(entries, entry)
		return nil
	})

	if err != nil {
		slog.Warn("listRecursive: walk terminated with error", "root", root, "error", err, "skipped_entries", errorCount)
		return entries, truncated
	}
	if errorCount > 0 {
		slog.Warn("listRecursive: walk completed with skipped entries", "root", root, "skipped_entries", errorCount)
	}

	return entries, truncated
}

// hashlinePrefixRe matches hashline prefixes like "123:ab|" at the start of a line.
// Pattern: one or more digits, colon, two lowercase letters, pipe.
var hashlinePrefixRe = regexp.MustCompile(`(?m)^\d+:[a-z]{2}\|`)

// stripHashlinePrefixes removes any "LINE:HASH|" prefixes from content lines.
// This defensively handles the case where the model accidentally includes
// hashline tags in content meant to be written to a file.
func stripHashlinePrefixes(content string) string {
	return hashlinePrefixRe.ReplaceAllLiteralString(content, "")
}

// resolvePath expands ~ and resolves to absolute path.
// SECURITY FIX (2026-07-14): Previously, this function did not resolve symlinks,
// allowing fence bypass via symlink attacks (e.g., a symlink inside the workspace
// pointing to /etc or ~/.ssh). Callers that need full path resolution including
// symlinks should use resolvePathSecure instead.
func resolvePath(ctx context.Context, path string) (string, error) {
	if strings.HasPrefix(path, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %w", err)
		}
		path = filepath.Join(home, path[1:])
	}

	// Relative paths resolve against the session's working directory when
	// one is injected via context (agent loop per-session cwd). Falling back
	// to filepath.Abs(process cwd) made benchmark step-jobs write outside
	// their worktree: "answer.txt" landed in the daemon repo.
	if !filepath.IsAbs(path) {
		if wd := tools.WorkingDirFromContext(ctx); wd != "" {
			path = filepath.Join(wd, path)
		}
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("cannot resolve absolute path: %w", err)
	}

	return filepath.Clean(absPath), nil
}

// resolvePathSecure expands ~ and resolves to absolute path including symlinks.
// This is the secure variant that should be used for all file operations to
// prevent symlink-based fence bypass attacks.
func resolvePathSecure(ctx context.Context, path string) (string, error) {
	resolved, err := resolvePath(ctx, path)
	if err != nil {
		return "", err
	}

	// SECURITY FIX (2026-07-14): Resolve symlinks to their real paths.
	// This prevents attackers from creating symlinks inside the workspace
	// that point to sensitive files outside (e.g., /etc/passwd, ~/.ssh/id_rsa).
	// The fence checker will then validate the resolved real path.
	if strings.HasPrefix(path, "~") {
		// For ~ paths, we need to resolve the home directory symlink too
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %w", err)
		}
		// Check if home itself is a symlink
		resolvedHome, err := filepath.EvalSymlinks(home)
		if err != nil {
			return "", fmt.Errorf("cannot resolve home symlink: %w", err)
		}
		relPath := strings.TrimPrefix(path[1:], string(filepath.Separator))
		resolved = filepath.Join(resolvedHome, relPath)
	}

	// Check if the path exists before resolving symlinks
	_, err = os.Stat(resolved)
	if os.IsNotExist(err) {
		// For non-existent paths (e.g., new files being created),
		// resolve symlinks in the parent directory
		dir := filepath.Dir(resolved)
		if parentResolved, evalErr := filepath.EvalSymlinks(dir); evalErr == nil {
			resolved = filepath.Join(parentResolved, filepath.Base(resolved))
		}
		// If parent doesn't exist, return the unresolved path
		// (fence checking will handle validation)
	} else {
		// Path exists - fully resolve it
		resolved, err = filepath.EvalSymlinks(resolved)
		if err != nil {
			return "", fmt.Errorf("cannot resolve symlinks: %w", err)
		}
	}

	return resolved, nil
}

// Ensure tools implement the Tool interface
var (
	_ tools.Tool = (*ReadFileTool)(nil)
	_ tools.Tool = (*WriteFileTool)(nil)
	_ tools.Tool = (*DeleteFileTool)(nil)
	_ tools.Tool = (*ListDirectoryTool)(nil)
)

// IsReadOnly reports that file reads are always read-only.
func (t *ReadFileTool) IsReadOnly(map[string]any) bool { return true }

// IsConcurrencySafe reports that file reads are safe for concurrent execution.
func (t *ReadFileTool) IsConcurrencySafe(map[string]any) bool { return true }

// IsReadOnly reports that directory listings are always read-only.
func (t *ListDirectoryTool) IsReadOnly(map[string]any) bool { return true }

// IsConcurrencySafe reports that directory listings are safe for concurrent execution.
func (t *ListDirectoryTool) IsConcurrencySafe(map[string]any) bool { return true }

// IsReadOnly reports that file writes are never read-only.
func (t *WriteFileTool) IsReadOnly(map[string]any) bool { return false }

// IsConcurrencySafe reports that file writes to independent paths are safe
// for concurrent execution.
func (t *WriteFileTool) IsConcurrencySafe(map[string]any) bool { return true }

// Ensure streaming tools implement StreamingTool
var (
	_ tools.StreamingTool = (*ReadFileTool)(nil)
	_ tools.StreamingTool = (*WriteFileTool)(nil)
)
