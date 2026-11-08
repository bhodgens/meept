package skills

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bhodgens/meept/internal/pathutil"
)

// FileSource discovers skills from filesystem directories organized in tiers.
type FileSource struct {
	tiers  []DiscoveryTier
	logger *slog.Logger

	// noFrontmatter accumulates the skill paths whose file had no YAML
	// frontmatter during ONE scan, so the scan emits a single aggregated line
	// instead of one WARN per skill. See flushNoFrontmatter.
	noFrontmatter []string
}

// ensureLogger guards struct-literal construction, which bypasses
// NewFileSource's nil-logger default. Call at the top of both scan entry
// points so no logging path can dereference a nil logger mid-scan.
func (s *FileSource) ensureLogger() {
	if s.logger == nil {
		s.logger = slog.Default()
	}
}

// noteNoFrontmatter records a frontmatter-less skill for the current scan
// rather than logging it immediately.
//
// WHY AGGREGATED. On 2026-10-10 this line was 40.9% of the entire daemon log
// (~7,500 of every 18,000 sampled lines). It fires once per skill per scan,
// and FileSource.Discover is invoked ~253 times per daemon boot (1,011 scans
// across 4 boots on the measured machine), so the per-skill form produced
// tens of thousands of identical WARN lines to report what is, for a directory
// of hand-written markdown, entirely normal: a skill file without frontmatter
// is parsed successfully using its slug as the name.
//
// It stays WARN (not DEBUG) because it is a real authoring signal — the skill
// loses its declared name and description — but it is a per-SCAN fact, so it
// belongs in one summary line with the count and a bounded sample of paths.
func (s *FileSource) noteNoFrontmatter(path string) {
	s.noFrontmatter = append(s.noFrontmatter, path)
}

// flushNoFrontmatter emits at most one aggregated WARN for the scan that just
// finished, then resets the accumulator. Safe to call when nothing was
// recorded: it emits nothing.
func (s *FileSource) flushNoFrontmatter(scan string) {
	n := len(s.noFrontmatter)
	if n == 0 {
		return
	}
	const maxSample = 5
	attrs := []any{"scan", scan, "count", n}
	if n <= maxSample {
		attrs = append(attrs, "paths", s.noFrontmatter)
	} else {
		attrs = append(attrs,
			"paths", s.noFrontmatter[:maxSample],
			"paths_truncated", n-maxSample)
	}
	s.logger.Warn("Skill files have no frontmatter, using slug as name", attrs...)
	s.noFrontmatter = s.noFrontmatter[:0]
}

// NewFileSource creates a FileSource that scans the given directory tiers.
func NewFileSource(tiers []DiscoveryTier, logger *slog.Logger) *FileSource {
	if logger == nil {
		logger = slog.Default()
	}
	return &FileSource{
		tiers:  tiers,
		logger: logger,
	}
}

// Name returns the human-readable name of this source.
func (s *FileSource) Name() string {
	return "filesystem"
}

// Discover scans all configured tiers and returns discovered skills.
// Higher-priority tiers (lower Priority value) shadow lower ones.
func (s *FileSource) Discover(ctx context.Context) ([]*Skill, error) {
	s.ensureLogger()
	skills := make(map[string]*Skill)

	// Sort tiers by priority (lowest priority value first processed, so higher
	// priority overwrites lower). We sort descending by priority value so that
	// lower-valued (higher-priority) tiers overwrite later.
	sortedTiers := make([]DiscoveryTier, len(s.tiers))
	copy(sortedTiers, s.tiers)
	sort.Slice(sortedTiers, func(i, j int) bool {
		return sortedTiers[i].Priority > sortedTiers[j].Priority
	})

	for _, tier := range sortedTiers {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		if err := s.scanTier(ctx, tier, skills); err != nil {
			s.logger.Warn("Failed to scan tier",
				"path", tier.Path,
				"error", err,
			)
			// Continue with other tiers
		}
	}

	// Convert map to sorted slice
	result := make([]*Skill, 0, len(skills))
	for _, skill := range skills {
		result = append(result, skill)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	s.flushNoFrontmatter("discover")
	s.logger.Info("FileSource discovery complete",
		"count", len(result),
		"tiers", len(s.tiers),
	)

	return result, nil
}

// DiscoverMetadata scans all tiers and returns skill metadata entries (no bodies).
func (s *FileSource) DiscoverMetadata(ctx context.Context) ([]*SkillIndexEntry, error) {
	s.ensureLogger()
	entries := make(map[string]*SkillIndexEntry)

	sortedTiers := make([]DiscoveryTier, len(s.tiers))
	copy(sortedTiers, s.tiers)
	sort.Slice(sortedTiers, func(i, j int) bool {
		return sortedTiers[i].Priority > sortedTiers[j].Priority
	})

	for _, tier := range sortedTiers {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		if err := s.scanTierMetadataOnly(ctx, tier, entries); err != nil {
			s.logger.Warn("Failed to scan tier for metadata",
				"path", tier.Path,
				"error", err,
			)
		}
	}

	result := make([]*SkillIndexEntry, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	// The metadata-only path emits no summary line of its own, so this is the
	// only place its accumulated frontmatter warnings can surface.
	s.flushNoFrontmatter("metadata")
	return result, nil
}

// scanTier scans a single tier directory for skills.
func (s *FileSource) scanTier(ctx context.Context, tier DiscoveryTier, skills map[string]*Skill) error {
	return s.walkTier(ctx, tier, func(ctx context.Context, tier DiscoveryTier, skillFile, skillDir string, priority int) error {
		s.loadSkillFile(skillFile, priority, skills, skillDir)
		return nil
	})
}

// walkTier walks one tier directory for SKILL.md: a flat entry
// (config/skills/<name>/SKILL.md) or a nested bundle whose subdirectories
// each carry their own SKILL.md (config/skills/office/office-docx/SKILL.md).
// The nested `office` bundle layout is C11.1-mandated; without the one-level
// recursion its format skills were undiscoverable at runtime.
func (s *FileSource) walkTier(ctx context.Context, tier DiscoveryTier, visit func(ctx context.Context, tier DiscoveryTier, skillFile, skillDir string, priority int) error) error {
	path := pathutil.ExpandPath(tier.Path)

	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		s.logger.Debug("Tier directory does not exist", "path", path)
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}

	dirEntries, err := os.ReadDir(path)
	if err != nil {
		return err
	}

	for _, entry := range dirEntries {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		entryPath := filepath.Join(path, entry.Name())

		if entry.IsDir() {
			// Look for SKILL.md inside the directory.
			skillFile := filepath.Join(entryPath, "SKILL.md")
			if _, err := os.Stat(skillFile); err == nil {
				if err := visit(ctx, tier, skillFile, entryPath, tier.Priority); err != nil {
					return err
				}
				continue
			}
			// Nested bundle: recurse one level into subdirectories, each
			// of which carries its own SKILL.md under the bundle root.
			subs, err := os.ReadDir(entryPath)
			if err != nil {
				s.logger.Debug("Failed to read nested skill bundle", "dir", entryPath, "err", err)
				continue
			}
			for _, sub := range subs {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if !sub.IsDir() {
					continue
				}
				subSkillFile := filepath.Join(entryPath, sub.Name(), "SKILL.md")
				if _, err := os.Stat(subSkillFile); err == nil {
					if err := visit(ctx, tier, subSkillFile, filepath.Join(entryPath, sub.Name()), tier.Priority); err != nil {
						return err
					}
				}
			}
		} else if isSkillFile(entry.Name()) {
			// Support flat .md files (not SKILL.md, which would be at root)
			if err := visit(ctx, tier, entryPath, "", tier.Priority); err != nil {
				return err
			}
		}
	}

	return nil
}

// loadSkillFile loads a single skill file and adds it to the skills map with priority shadowing.
// skillDir is the directory containing SKILL.md for directory-layout skills
// (empty for flat-layout skills); when non-empty, linked assets are scanned.
func (s *FileSource) loadSkillFile(path string, priority int, skills map[string]*Skill, skillDir string) {
	skill, err := ParseSkillFile(path)
	if err != nil {
		if !errors.Is(err, ErrNoFrontmatter) || skill == nil {
			// A hard parse error, or a frontmatter-less file whose lenient
			// contract produced no usable skill: record and skip.
			if errors.Is(err, ErrNoFrontmatter) {
				s.noteNoFrontmatter(path)
			} else {
				s.logger.Warn("Failed to parse skill file",
					"path", path,
					"error", err,
				)
			}
			return
		}
		// Lenient contract: a usable skill arrived ALONGSIDE ErrNoFrontmatter.
		// Keep it; the slug name was filled in by ParseSkillFile. The condition
		// is still worth one aggregated line per scan.
		s.noteNoFrontmatter(path)
	}

	if skill.Name == "" {
		s.logger.Warn("Skill has no name, skipping",
			"path", path,
		)
		return
	}

	skill.Priority = priority
	if skillDir != "" {
		skill.Dir = skillDir
		skill.LinkedAssets = s.scanLinkedAssets(skillDir)
	}
	if skill.Source == "" {
		skill.Source = "meept"
	}
	// Override source for Hermes-origin skills detected by parser.
	if skill.SourceOrigin == "hermes" {
		skill.Source = "hermes"
	}

	key := normalizeName(skill.Name)
	existing, exists := skills[key]
	if exists {
		if skill.Priority <= existing.Priority {
			s.logger.Debug("Skill shadowed by higher priority",
				"name", skill.Name,
				"new_path", path,
				"old_path", existing.Path,
			)
		} else {
			// Don't overwrite with lower priority
			return
		}
	}

	skills[key] = skill
	s.logger.Debug("Loaded skill",
		"name", skill.Name,
		"path", path,
		"priority", priority,
	)
}

// scanLinkedAssets walks one level of subdirectories under skillDir and
// classifies each regular file as a linked asset. Symlinks are skipped and
// unreadable subdirectories are logged at debug and skipped — this function
// never fails discovery.
func (s *FileSource) scanLinkedAssets(skillDir string) []LinkedAsset {
	subdirs, err := os.ReadDir(skillDir)
	if err != nil {
		s.logger.Debug("Failed to read skill directory for linked assets",
			"dir", skillDir,
			"error", err,
		)
		return nil
	}

	var assets []LinkedAsset
	for _, sub := range subdirs {
		// Only regular directories; skip symlinked entries entirely.
		if !sub.IsDir() || sub.Type()&os.ModeSymlink != 0 {
			continue
		}

		files, err := os.ReadDir(filepath.Join(skillDir, sub.Name()))
		if err != nil {
			s.logger.Debug("Failed to read skill asset subdirectory",
				"dir", sub.Name(),
				"error", err,
			)
			continue
		}

		for _, f := range files {
			// Skip symlinks and nested directories (one level deep only).
			if f.IsDir() || f.Type()&os.ModeSymlink != 0 {
				continue
			}
			relPath := sub.Name() + "/" + f.Name()
			kind := classifyAsset(relPath)
			if kind == "" {
				continue
			}
			assets = append(assets, LinkedAsset{
				Name:    f.Name(),
				RelPath: relPath,
				Kind:    kind,
			})
		}
	}

	sort.Slice(assets, func(i, j int) bool {
		return assets[i].RelPath < assets[j].RelPath
	})
	return assets
}

// scanTierMetadataOnly scans a single tier directory for skill metadata.
func (s *FileSource) scanTierMetadataOnly(ctx context.Context, tier DiscoveryTier, entries map[string]*SkillIndexEntry) error {
	return s.walkTier(ctx, tier, func(ctx context.Context, tier DiscoveryTier, skillFile, skillDir string, priority int) error {
		s.loadSkillMetadata(skillFile, priority, entries)
		return nil
	})
}

// loadSkillMetadata loads skill metadata from a file and adds it to entries.
func (s *FileSource) loadSkillMetadata(path string, priority int, entries map[string]*SkillIndexEntry) {
	entry, err := ParseSkillMetadataOnly(path)
	if err != nil {
		if errors.Is(err, ErrNoFrontmatter) {
			s.noteNoFrontmatter(path)
		} else {
			s.logger.Warn("Failed to parse skill metadata",
				"path", path,
				"error", err,
			)
			return
		}
	}

	entry.Priority = priority

	key := normalizeName(entry.Name)
	existing, exists := entries[key]
	if exists {
		if entry.Priority <= existing.Priority {
			s.logger.Debug("Skill metadata shadowed by higher priority",
				"name", entry.Name,
				"new_path", path,
				"old_path", existing.Path,
			)
		} else {
			return
		}
	}

	entries[key] = entry
	s.logger.Debug("Loaded skill metadata",
		"name", entry.Name,
		"path", path,
		"priority", priority,
	)
}

// fileExcludedFiles is the list of common non-skill markdown files excluded from discovery.
// Exported so tests can verify the exclusion list if needed.
var fileExcludedFiles = []string{"readme.md", "changelog.md", "license.md", "contributing.md"}

// isSkillFile checks if a filename is a valid skill file.
func isSkillFile(name string) bool {
	lower := strings.ToLower(name)

	if !strings.HasSuffix(lower, ".md") {
		return false
	}

	return !slices.Contains(fileExcludedFiles, lower)
}
