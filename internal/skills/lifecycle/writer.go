package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/skills"
)

// shaIndexPath is the filename (relative to skillsDir) used to persist the
// content SHA-256 → skill name index used for duplicate detection.
const shaIndexPath = ".sha-index.json"

// Writer provides atomic skill file operations. It writes to a skills
// directory layout of <skillsDir>/<name>/SKILL.md.
//
// All write operations use the atomic-write pattern (write to .tmp file, then
// os.Rename) to prevent partial writes from corrupting skill files.
//
// The Writer holds a small mutex (shaMu) that protects ONLY the in-memory
// shaIndex map. Per CLAUDE.md mutex-scope rule: callers snapshot the map under
// the lock, release it, then perform any file I/O. No file operation is ever
// performed while holding shaMu.
//
// Concurrent writes to the same skill file are serialized by the filesystem
// rename(2) syscall (atomic on POSIX). Callers that need cross-operation
// atomicity (e.g. snapshot-then-write) should coordinate at a higher level.
type Writer struct {
	skillsDir string
	registry  *skills.Registry
	versioner *Versioner
	logger    *slog.Logger

	// resolver locates the discovery tier actually holding each skill
	// (internal/skills.Discovery satisfies TierResolver). Nil until the
	// default env-driven resolver is built lazily on first use — see
	// resolver(). Tests and the daemon may inject one via SetTierResolver.
	resolver     TierResolver
	resolverOnce sync.Once

	shaMu     sync.Mutex
	shaIndex  map[string]string // content_sha → skill_name
	shaLoaded bool              // tracks whether shaIndex has been loaded from disk

	// notifierMu guards changeNotifier, which the daemon assigns from its
	// wiring goroutine (SetChangeNotifier) while tool-call goroutines read
	// it on every write. The lock is held only for the assignment/return,
	// never across I/O.
	notifierMu     sync.Mutex
	changeNotifier func(skillName string)
}

// TierResolver locates the discovery tier holding a named skill. It is
// satisfied by *skills.Discovery (ResolveTierPath). Errors that wrap
// skills.ErrSkillNotFound mean the skill exists in no tier — callers treat
// that as "use the Writer's own root" (creation path) or surface it cleanly.
type TierResolver interface {
	ResolveTierPath(skillName string) (tierRoot, skillPath, source string, err error)
}

// NewWriter creates a new Writer rooted at skillsDir. The registry is used to
// keep the in-memory registry in sync with disk state when archiving or
// restoring skills. A nil registry is allowed (disk-only mode, for testing).
//
// Tier resolution is enabled by default: skill operations resolve the skill's
// actual discovery tier (project > user > claude > hermes > system) and
// operate inside it, so a skill living in the Claude tier is edited/archived
// there rather than failing against the fixed skillsDir root. skillsDir
// remains the fallback for skills that exist in no tier (new/created skills)
// and for archive/restore storage. The resolver can be re-pointed via
// SetTierResolver but not disabled.
func NewWriter(skillsDir string, logger *slog.Logger) *Writer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Writer{
		skillsDir: skillsDir,
		logger:    logger,
		shaIndex:  make(map[string]string),
	}
}

// SetTierResolver injects a custom tier resolver (e.g. a *skills.Discovery
// built from config-driven tiers). Nil guard per CLAUDE.md setter rule: a nil
// argument is ignored, leaving the current resolver (default or previous) in
// place.
func (w *Writer) SetTierResolver(r TierResolver) {
	if r != nil {
		w.resolver = r
	}
}

// defaultResolver builds the env-driven discovery used when no resolver was
// injected. Built lazily (sync.Once) so construction stays I/O-free and tests
// that adjust HOME via t.Setenv before the first operation observe the
// fixture environment.
func (w *Writer) defaultResolver() TierResolver {
	return skills.NewDiscovery()
}

// resolverOrNil returns the active resolver, building the default one on
// first use.
func (w *Writer) resolverOrNil() TierResolver {
	w.resolverOnce.Do(func() {
		if w.resolver == nil {
			w.resolver = w.defaultResolver()
		}
	})
	return w.resolver
}

// SetRegistry injects a skills.Registry so ArchiveSkill and RestoreSkill can
// keep the in-memory registry synchronized with disk state.
// Nil guard per CLAUDE.md setter rule.
func (w *Writer) SetRegistry(r *skills.Registry) {
	if r != nil {
		w.registry = r
	}
}

// SetVersioner injects a Versioner so WriteSkill captures a versioned snapshot
// of the existing content before overwriting. Without a Versioner, WriteSkill
// silently skips snapshotting (backwards-compatible with Phase 1 behavior).
// Nil guard per CLAUDE.md setter rule.
func (w *Writer) SetVersioner(v *Versioner) {
	if v != nil {
		w.versioner = v
	}
}

// SetChangeNotifier installs a post-write notification hook. After every
// successful skill write (WriteSkill / WriteSkillWithOrigin, which is the
// single funnel the agent tools, evolver, and CLI manual paths route
// through), the hook is called with the affected skill name so the daemon
// can mark its in-memory skill index dirty (C1 MarkDirty) and refresh on
// the next turn. A nil argument clears the hook (no-op path); when no
// notifier is set, writes are simply unannounced. The hook runs AFTER the
// file write succeeds and BEFORE the method returns; it is expected to be
// cheap and non-blocking (index-flag semantics, no I/O).
func (w *Writer) SetChangeNotifier(fn func(skillName string)) {
	w.notifierMu.Lock()
	w.changeNotifier = fn
	w.notifierMu.Unlock()
}

// notifyChange fires the post-write hook if one is set (nil-safe: the
// hook is snapshotted under the guard lock and invoked outside it).
func (w *Writer) notifyChange(name string) {
	w.notifierMu.Lock()
	fn := w.changeNotifier
	w.notifierMu.Unlock()
	if fn != nil {
		fn(name)
	}
}

// legacySkillPath returns <skillsDir>/<name>/SKILL.md — the Writer's own
// root, used for new skills and legacy layouts.
func (w *Writer) legacySkillPath(name string) string {
	return filepath.Join(w.skillsDir, name, "SKILL.md")
}

// archivePath returns the path to <skillsDir>.archived/<name>/SKILL.md.
// Archive/restore storage keeps its historical location under the Writer's
// root regardless of which tier the source skill lives in.
func (w *Writer) archivePath(name string) string {
	return filepath.Join(w.skillsDir+".archived", name, "SKILL.md")
}

// resolveSkillPath locates the named skill for a source-side operation,
// returning (path, inTier). Resolution happens ONCE per operation — call this
// at the top of the op and derive all paths from the result, never per join.
//
// When the skill exists in a discovery tier, its tier path is returned
// (inTier=true) and all reads/writes target that tier. When it exists in no
// tier — or the resolver is unavailable — the Writer's own root path is
// returned (inTier=false): that is where new skills are created and where
// legacy layouts live.
func (w *Writer) resolveSkillPath(name string) (string, bool) {
	r := w.resolverOrNil()
	if r == nil {
		return w.legacySkillPath(name), false
	}
	_, skillPath, _, err := r.ResolveTierPath(name)
	if err != nil || skillPath == "" {
		// Not in any tier (or discovery unavailable): the Writer's own root
		// is where new skills are created.
		return w.legacySkillPath(name), false
	}
	return skillPath, true
}

// SkillPath returns the tier-resolved path to the named skill's SKILL.md,
// falling back to the Writer's own root when the skill exists in no tier.
// Exported for tooling that needs to report the concrete path after a write
// (e.g. the skills_create builtin tool) without duplicating layout rules.
func (w *Writer) SkillPath(name string) string {
	return w.skillPath(name)
}

// skillPath returns the tier-resolved path to the named skill's SKILL.md,
// falling back to the Writer's own root when the skill exists in no tier.
// Package-internal consumers (including the evolver's post-write re-parse)
// share this resolution so every path in the lifecycle points at the tier
// discovery actually serves.
func (w *Writer) skillPath(name string) string {
	path, _ := w.resolveSkillPath(name)
	return path
}

// WriteSkill writes skill content to <skillsDir>/<name>/SKILL.md atomically.
// It creates the skill directory if it does not exist. The write is atomic:
// content is first written to a .tmp file, then renamed into place.
//
// If a Versioner is set (via SetVersioner) and the skill already exists on
// disk, a versioned snapshot of the current content is captured BEFORE the
// overwrite.
//
// Duplicate detection: the SHA-256 of the new content is checked against a
// persistent index (skillsDir/.sha-index.json). If the hash matches a different
// skill that already has identical content, WriteSkill returns
// ErrDuplicateContent and does not write.
//
// WriteSkill is the bare, un-stamped write path: it delegates to
// WriteSkillWithOrigin(OriginUnknown), which leaves the content byte-stable
// (the omitempty origin key is not written for OriginUnknown) so legacy
// frontmatter round-trips unchanged.
func (w *Writer) WriteSkill(name, content string) error {
	return w.WriteSkillWithOrigin(name, content, OriginUnknown)
}

// WriteSkillWithOrigin is the origin-aware write path. It stamps `origin: <o>`
// into the SKILL.md frontmatter before the atomic write when o is not
// OriginUnknown (creating or replacing the key, preserving every other byte),
// and fires the post-write change notifier (SetChangeNotifier) with name once
// the write succeeds, so the daemon can mark its skill index dirty (C1).
//
// The full doc + semantics of WriteSkill apply (atomic write, version
// snapshot, duplicate detection, registry re-parse).
func (w *Writer) WriteSkillWithOrigin(name string, content string, o Origin) error {
	if name == "" {
		return fmt.Errorf("writer: skill name is required")
	}

	targetPath := w.skillPath(name)

	if o != OriginUnknown {
		stamped, err := stampSkillOrigin(name, content, o)
		if err != nil {
			return fmt.Errorf("writer: stamp origin %q: %w", o, err)
		}
		content = stamped
	}

	// Origin no-clobber guard (bughunt config-tools F-4): a skill whose
	// on-disk frontmatter declares `origin: user` is protected from every
	// other funnel (agent, evolver, review, unstamped). Provenance is no
	// longer write-only: refresh/evolver cannot silently wipe a user
	// edit. The refused candidate lands beside the real file as
	// SKILL.md.new (the install-sync <file>.new convention) so a human
	// can merge it, and the call returns ErrUserClobber so every caller
	// (evolver report, skill_patch/skill_create tools) surfaces the
	// refusal instead of a silent overwrite. A user-stamped write is
	// always allowed: that IS the explicit re-authorization. Unreadable
	// or absent files fall through (legacy posture: only a proven
	// user-stamped file is protected).
	if o != OriginUser {
		if existing, err := os.ReadFile(targetPath); err == nil && skillFileOrigin(existing) == OriginUser {
			// bughunt 2026-11-07 agent-fixes F-F: per-funnel sidecar names.
			// The single shared `<file>.new` meant an evolver refusal
			// silently clobbered an earlier agent candidate (and vice
			// versa) — refusals recur every cycle (see the evolver
			// user-locks guard), so lost candidates were routine. The
			// user/agent/evolver funnels each get their own slot; an
			// unstamped write keeps the shared `.new` name.
			sidecar := targetPath + ".new"
			if o != OriginUnknown {
				sidecar = targetPath + ".new-" + string(o)
			}
			if werr := os.WriteFile(sidecar, []byte(content), 0o644); werr != nil {
				w.logger.Warn("origin guard: sidecar write failed; refusing overwrite anyway",
					"name", name, "sidecar", sidecar, "error", werr)
			}
			return fmt.Errorf("%w: skill %q declares origin: user; candidate written to %s",
				ErrUserClobber, name, sidecar)
		}
	}

	// Snapshot existing content before overwriting, if a versioner is wired
	// and the skill already exists on disk.
	if w.versioner != nil {
		if _, err := os.Stat(targetPath); err == nil {
			if _, snapErr := w.versioner.Snapshot(name); snapErr != nil {
				w.logger.Warn("Version snapshot before write failed",
					"name", name, "error", snapErr)
				// Continue with write — best-effort snapshot.
			}
		}
	}

	// Duplicate detection: compute SHA of new content, check index.
	contentSHA := sha256HexBytes([]byte(content))
	if existingName, isDup := w.checkDuplicate(contentSHA, name); isDup {
		w.logger.Info("WriteSkill skipped: duplicate content",
			"name", name,
			"matches_existing", existingName,
			"content_sha", contentSHA,
		)
		return fmt.Errorf("%w: skill %q has identical content to %q",
			ErrDuplicateContent, name, existingName)
	}

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("writer: create skill dir: %w", err)
	}

	// Atomic write: write to .tmp then rename.
	tmpPath := targetPath + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("writer: write tmp file: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("writer: rename tmp to target: %w", err)
	}

	// Update SHA index after successful write.
	if err := w.recordSHA(contentSHA, name); err != nil {
		w.logger.Warn("Failed to persist skill SHA index",
			"name", name, "error", err)
	}

	// Register the freshly written skill in the in-memory registry so that
	// same-session consumers (skills_patch, registry.Get) see it without a
	// daemon restart. Mirrors RestoreSkill's re-parse-then-register discipline:
	// a parse failure logs a warning and continues (the write itself
	// succeeded). Register replaces same-name entries, so the overwrite path
	// refreshes the registry correctly.
	if w.registry != nil {
		skill, err := skills.ParseSkillFile(targetPath)
		if err != nil {
			w.logger.Warn("Failed to re-parse written skill for registry",
				"name", name,
				"path", targetPath,
				"error", err,
			)
		} else {
			// ParseSkillFile does not assign a discovery tier; when the write
			// landed under the Writer's own root (the user-tier skills
			// directory, where new skills are created), tag the parsed skill
			// with that tier. Tier-written skills keep the parser's zero
			// Priority, mirroring RestoreSkill.
			if strings.HasPrefix(targetPath, w.skillsDir+string(filepath.Separator)) {
				skill.Priority = skills.PriorityUser
			}
			w.registry.Register(skill)
		}
	}

	w.logger.Info("Skill written", "name", name, "path", targetPath, "origin", string(o))

	// The on-disk skill set changed: announce it so the daemon's index
	// (C1 MarkDirty) refreshes on the next turn. No-op when unset.
	w.notifyChange(name)
	return nil
}

// stampSkillOrigin injects the `origin: <o>` key into the SKILL.md
// frontmatter, byte-preserving everything else. Idempotent: an existing
// top-level origin line is replaced. A missing frontmatter block gets a
// minimal one (name + origin); an empty block (--- ---) gets the key
// alone.
func stampSkillOrigin(name, content string, o Origin) (string, error) {
	newKey := "origin: " + string(o)

	if !strings.HasPrefix(content, "---\n") {
		// No frontmatter: create a minimal block. The parser is lenient
		// (frontmatter optional), so the stamped file still round-trips.
		return "---\nname: " + name + "\n" + newKey + "\n---\n\n" + content, nil
	}

	rest := strings.TrimPrefix(content, "---\n")

	var block, after string
	if strings.HasPrefix(rest, "---") {
		// Empty frontmatter block: no metadata lines to preserve.
		after = rest[len("---"):]
	} else if idx := strings.Index(rest, "\n---"); idx >= 0 {
		block = rest[:idx]
		after = rest[idx+len("\n---"):]
	} else {
		return "", fmt.Errorf("unterminated frontmatter block in skill %q", name)
	}

	// Drop any existing top-level origin line, keep every other byte.
	var lines []string
	for _, l := range strings.Split(block, "\n") {
		if l == "origin:" || strings.HasPrefix(l, "origin: ") {
			continue
		}
		lines = append(lines, l)
	}
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1] // the trailing newline's empty fragment
	}
	stampedBlock := ""
	if len(lines) > 0 {
		stampedBlock = strings.Join(lines, "\n") + "\n"
	}
	stampedBlock += newKey + "\n"

	return "---\n" + stampedBlock + "---" + after, nil
}

// checkDuplicate returns (existingSkillName, true) if the content SHA matches
// an entry in the SHA index belonging to a DIFFERENT skill. Same-name matches
// are not duplicates (it's a legitimate re-write of the same skill). The index
// is loaded lazily on first call.
func (w *Writer) checkDuplicate(contentSHA, skillName string) (string, bool) {
	if err := w.ensureSHALoaded(); err != nil {
		w.logger.Warn("SHA index load failed; duplicate detection skipped",
			"error", err)
		return "", false
	}

	w.shaMu.Lock()
	existing := w.shaIndex[contentSHA]
	w.shaMu.Unlock()

	if existing == "" || existing == skillName {
		return "", false
	}
	return existing, true
}

// recordSHA updates the in-memory SHA index and persists it to disk. Per
// CLAUDE.md mutex-scope rule: the map mutation happens under shaMu, the file
// write happens after release.
func (w *Writer) recordSHA(contentSHA, skillName string) error {
	if err := w.ensureSHALoaded(); err != nil {
		return err
	}

	// Snapshot the map under the lock, mutate, then release before I/O.
	w.shaMu.Lock()
	w.shaIndex[contentSHA] = skillName
	snapshot := make(map[string]string, len(w.shaIndex))
	maps.Copy(snapshot, w.shaIndex)
	w.shaMu.Unlock()

	// Persist outside the lock.
	indexDir := w.skillsDir
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return fmt.Errorf("writer: create sha index dir: %w", err)
	}
	indexBytes, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("writer: marshal sha index: %w", err)
	}
	indexPath := filepath.Join(w.skillsDir, shaIndexPath)
	tmpPath := indexPath + ".tmp"
	if err := os.WriteFile(tmpPath, indexBytes, 0o644); err != nil {
		return fmt.Errorf("writer: write sha index tmp: %w", err)
	}
	if err := os.Rename(tmpPath, indexPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("writer: rename sha index: %w", err)
	}
	return nil
}

// removeSHABySkillName removes all SHA index entries whose value matches
// skillName. Called after archiving a skill so that identical content written
// later under a different name is not falsely flagged as a duplicate of the
// archived skill. Per CLAUDE.md mutex-scope rule: the map is mutated and
// snapshotted under shaMu, then the snapshot is persisted outside the lock.
func (w *Writer) removeSHABySkillName(skillName string) error {
	if err := w.ensureSHALoaded(); err != nil {
		return err
	}

	// Mutate under lock, snapshot for persistence, then release before I/O.
	w.shaMu.Lock()
	for sha, name := range w.shaIndex {
		if name == skillName {
			delete(w.shaIndex, sha)
		}
	}
	snapshot := make(map[string]string, len(w.shaIndex))
	maps.Copy(snapshot, w.shaIndex)
	w.shaMu.Unlock()

	// Persist outside the lock.
	indexDir := w.skillsDir
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return fmt.Errorf("writer: create sha index dir: %w", err)
	}
	indexBytes, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("writer: marshal sha index: %w", err)
	}
	indexPath := filepath.Join(w.skillsDir, shaIndexPath)
	tmpPath := indexPath + ".tmp"
	if err := os.WriteFile(tmpPath, indexBytes, 0o644); err != nil {
		return fmt.Errorf("writer: write sha index tmp: %w", err)
	}
	if err := os.Rename(tmpPath, indexPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("writer: rename sha index: %w", err)
	}
	return nil
}

// ensureSHALoaded lazily reads the SHA index from disk on first use. The load
// is guarded by shaMu so concurrent callers only trigger one read.
func (w *Writer) ensureSHALoaded() error {
	w.shaMu.Lock()
	if w.shaLoaded {
		w.shaMu.Unlock()
		return nil
	}
	w.shaMu.Unlock()

	// Read file outside the lock.
	indexPath := filepath.Join(w.skillsDir, shaIndexPath)
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			// First run — no index yet. Initialize empty and mark loaded.
			w.shaMu.Lock()
			if w.shaIndex == nil {
				w.shaIndex = make(map[string]string)
			}
			w.shaLoaded = true
			w.shaMu.Unlock()
			return nil
		}
		return fmt.Errorf("writer: read sha index: %w", err)
	}

	var loaded map[string]string
	if err := json.Unmarshal(data, &loaded); err != nil {
		return fmt.Errorf("writer: parse sha index: %w", err)
	}

	w.shaMu.Lock()
	if w.shaIndex == nil {
		w.shaIndex = make(map[string]string)
	}
	maps.Copy(w.shaIndex, loaded)
	w.shaLoaded = true
	w.shaMu.Unlock()
	return nil
}

// sha256HexBytes computes SHA-256 of data and returns its lowercase hex.
func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ArchiveSkill moves a skill from its resolved discovery tier
// (<tier>/<name>/) to the archive at <skillsDir>.archived/<name>/. Skills are
// located via tier resolution (project > user > claude > hermes > system, per
// discovery); a skill living in the Claude tier is archived from there, not
// from the fixed skillsDir root. The archive directory is created if needed.
// The skill is unregistered from the registry (if set).
//
// If a Versioner is wired, a snapshot of the current content is captured BEFORE
// the move (best-effort: on snapshot failure, logs a warning and continues).
// After the successful move, the skill's entries are pruned from the SHA index
// so that future writes with identical content are not falsely flagged as
// duplicates of an archived skill.
//
// When the skill exists in no discovery tier (and not in the Writer's own
// root layout), the error wraps skills.ErrSkillNotFound and names the skill.
func (w *Writer) ArchiveSkill(name string) error {
	if name == "" {
		return fmt.Errorf("writer: skill name is required")
	}

	sourcePath, inTier := w.resolveSkillPath(name)
	sourceDir := filepath.Dir(sourcePath)

	// Check that the skill exists on disk. When the resolver found it in a
	// tier this should always hold; when it fell back to the Writer's root
	// the stat is the authoritative not-found check.
	if _, err := os.Stat(sourcePath); err != nil {
		if !inTier {
			return fmt.Errorf("writer: archive %q: %w", name, skills.ErrSkillNotFound)
		}
		return fmt.Errorf("writer: skill vanished from resolved tier: %w", err)
	}

	// Snapshot existing content before archiving, if a versioner is wired.
	// Best-effort: on snapshot failure, log and continue with archive.
	if w.versioner != nil {
		if _, snapErr := w.versioner.Snapshot(name); snapErr != nil {
			w.logger.Warn("Version snapshot before archive failed",
				"name", name, "error", snapErr)
		}
	}

	archivePath := w.archivePath(name)
	archiveDir := filepath.Dir(archivePath)
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return fmt.Errorf("writer: create archive dir: %w", err)
	}

	// Move the entire skill directory (may contain more than just SKILL.md).
	destDir := filepath.Join(w.skillsDir+".archived", name)
	if err := os.Rename(sourceDir, destDir); err != nil {
		// If rename fails (cross-device), fall back to copy + remove.
		if err := copyDir(sourceDir, destDir); err != nil {
			return fmt.Errorf("writer: archive skill (copy fallback): %w", err)
		}
		_ = os.RemoveAll(sourceDir)
	}

	// Prune SHA index entries for the archived skill so that identical content
	// written later under a different name is not falsely flagged as duplicate.
	if err := w.removeSHABySkillName(name); err != nil {
		w.logger.Warn("Failed to prune SHA index for archived skill",
			"name", name, "error", err)
	}

	// Unregister from the in-memory registry.
	if w.registry != nil {
		w.registry.Unregister(name)
	}

	w.logger.Info("Skill archived", "name", name, "archive_path", destDir)
	return nil
}

// RestoreSkill moves a skill from <skillsDir>.archived/<name>/ back to the
// Writer's root (<skillsDir>/<name>/).
//
// Destination note (deliberate, documented): the skill does NOT return to
// its original discovery tier. Archives do not record origin tier, and the
// Writer root is the user tier (~/.meept/skills), which OUTRANKS the claude
// and hermes tiers in discovery precedence — a restored skill is visible and
// authoritative everywhere it was before, just promoted to user ownership.
// Restoring into the user tier also guarantees the skill is discoverable even
// when its original tier directory (e.g. ~/.claude/skills) is managed by
// another tool that could overwrite it. After moving, the skill is re-parsed
// and registered in the registry (if set).
//
// If a Versioner is wired AND a skill with the same name currently exists at
// the destination path (which would be overwritten by the restore), a
// snapshot of that existing content is captured BEFORE the move (best-effort:
// on snapshot failure, logs a warning and continues).
func (w *Writer) RestoreSkill(name string) error {
	if name == "" {
		return fmt.Errorf("writer: skill name is required")
	}

	archivePath := w.archivePath(name)
	archiveDir := filepath.Dir(archivePath)

	// Check that the skill exists in the archive.
	if _, err := os.Stat(archivePath); err != nil {
		return fmt.Errorf("writer: skill not found in archive: %w", err)
	}

	sourcePath := w.skillPath(name)
	destDir := filepath.Dir(sourcePath)

	// If a skill already exists at the primary path, snapshot it before the
	// restore overwrites it (best-effort).
	if w.versioner != nil {
		if _, err := os.Stat(sourcePath); err == nil {
			if _, snapErr := w.versioner.Snapshot(name); snapErr != nil {
				w.logger.Warn("Version snapshot before restore failed",
					"name", name, "error", snapErr)
			}
		}
	}

	// Ensure the skills directory exists.
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("writer: create skills dir: %w", err)
	}

	// Move back.
	if err := os.Rename(archiveDir, destDir); err != nil {
		if err := copyDir(archiveDir, destDir); err != nil {
			return fmt.Errorf("writer: restore skill (copy fallback): %w", err)
		}
		_ = os.RemoveAll(archiveDir)
	}

	// Re-parse and register in the in-memory registry.
	if w.registry != nil {
		skill, err := skills.ParseSkillFile(sourcePath)
		if err != nil {
			w.logger.Warn("Failed to re-parse restored skill",
				"name", name,
				"path", sourcePath,
				"error", err,
			)
		} else {
			w.registry.Register(skill)
		}
	}

	w.logger.Info("Skill restored", "name", name, "path", destDir)
	return nil
}

// ReadSkill reads and returns the content of <skillsDir>/<name>/SKILL.md.
func (w *Writer) ReadSkill(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("writer: skill name is required")
	}

	content, err := os.ReadFile(w.skillPath(name))
	if err != nil {
		return "", fmt.Errorf("writer: read skill: %w", err)
	}
	return string(content), nil
}

// SkillExists reports whether the named skill is present on disk in any
// discovery tier (or the Writer's own root). It mirrors ArchiveSkill's own
// resolution + stat exactly (resolveSkillPath then os.Stat), so a caller that
// gates an archive on this check sees the same truth the apply path will.
//
// The evolver's prune pass uses this to skip archive proposals for skills
// that are ALREADY gone from disk - stale usage stats once drove Pass C to
// propose archiving deleted skills, and every such apply failed with
// ErrSkillNotFound (0/252 success record, decision brief 2026-10-22). An
// empty name or a resolution/stat error reports false.
func (w *Writer) SkillExists(name string) bool {
	if w == nil || name == "" {
		return false
	}
	sourcePath, _ := w.resolveSkillPath(name)
	_, err := os.Stat(sourcePath)
	return err == nil
}

// copyDir copies a directory tree from src to dst. Used as a fallback when
// os.Rename fails due to cross-device links.
func copyDir(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			data, err := os.ReadFile(srcPath)
			if err != nil {
				return err
			}
			if err := os.WriteFile(dstPath, data, 0o644); err != nil { //nolint:gosec // G703: entry names come from os.ReadDir of the local skill dir, not user input
				return err
			}
		}
	}
	return nil
}
