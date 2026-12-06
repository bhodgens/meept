package learning

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DatasetVersion records metadata about a snapshot of a domain dataset.
//
// Checksum migration (issue #230): format v1/v2 entries stored an MD5 hex
// digest under the "md5" JSON key; v3+ stores a SHA-256 hex digest under
// "sha256". Custom UnmarshalJSON accepts both so historical versions.json
// files keep loading; Checksum is authoritative for v3+, MD5Legacy is
// read-only legacy data that is never re-emitted on write.
type DatasetVersion struct {
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	Domain       string    `json:"domain"`
	ExampleCount int       `json:"example_count"`
	Checksum     string    `json:"sha256"`
	Source       string    `json:"source"` // "raw_captures" or "distillation"

	MD5Legacy string `json:"-"`
}

// UnmarshalJSON decodes both the v3+ "sha256" checksum and the legacy v1/v2
// "md5" field (kept out of the struct tag so re-marshalling never writes
// "md5" again).
func (v *DatasetVersion) UnmarshalJSON(data []byte) error {
	// Alias without the checksum fields to avoid recursion.
	type plain DatasetVersion
	var p struct {
		plain
		MD5 string `json:"md5"`
	}
	p.MD5Legacy = "" // appease the unused-field lint on copies
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*v = DatasetVersion(p.plain)
	v.Checksum = p.Checksum
	v.MD5Legacy = p.MD5
	return nil
}

// SnapshotChecksum returns the hex SHA-256 of data — the content checksum
// recorded in DatasetVersion.Checksum for snapshot identity/dedup. MD5 was
// replaced in v3 of the format (issue #230).
func SnapshotChecksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// CreateSnapshot copies {datasetsDir}/{domain}.jsonl to
// {versionsDir}/{domain}_v{N}.jsonl where N is the next version number,
// computes the SHA-256 checksum, and appends a DatasetVersion entry to
// {versionsDir}/versions.json.
//
// Historical v1/v2 entries in versions.json carry an "md5" key; unmarshal
// tolerates those (Checksum stays empty and MD5Legacy keeps the old value)
// and this function only ever writes v3+ entries with sha256.
func CreateSnapshot(domain, datasetsDir, versionsDir string) (*DatasetVersion, error) {
	if err := os.MkdirAll(versionsDir, 0o755); err != nil {
		return nil, fmt.Errorf("learning: mkdir versions %s: %w", versionsDir, err)
	}

	srcPath := filepath.Join(datasetsDir, domain+".jsonl")
	srcData, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, fmt.Errorf("learning: open source dataset %s: %w", srcPath, err)
	}

	// Count existing versions for this domain to compute the next version number.
	nextVer, err := nextVersionNumber(domain, versionsDir)
	if err != nil {
		return nil, err
	}

	dstPath := filepath.Join(versionsDir, fmt.Sprintf("%s_v%d.jsonl", domain, nextVer))
	if err := os.WriteFile(dstPath, srcData, 0o644); err != nil {
		return nil, fmt.Errorf("learning: create versioned snapshot %s: %w", dstPath, err)
	}

	// Count examples: one per newline-terminated line; a final non-empty
	// partial line without trailing newline still counts as one (JSONL
	// writers normally terminate lines, but be defensive).
	lineCount := 0
	partial := false
	for _, b := range srcData {
		if b == '\n' {
			lineCount++
			partial = false
		} else {
			partial = true
		}
	}
	exampleCount := lineCount
	if partial {
		exampleCount++
	}

	version := &DatasetVersion{
		Version:      nextVer,
		CreatedAt:    time.Now().UTC(),
		Domain:       domain,
		ExampleCount: exampleCount,
		Checksum:     SnapshotChecksum(srcData),
		Source:       "raw_captures",
	}

	// Append version metadata to versions.json (JSON array on disk).
	if err := appendVersionMetadata(versionsDir, version); err != nil {
		return version, err
	}

	return version, nil
}

// PruneOldVersions deletes older snapshots for domain when more than keep
// versioned files exist. keep <= 0 means retain everything. Files are ordered
// by version number ascending; the oldest excess files (and matching
// versions.json entries) are removed. Returns the number of files pruned.
func PruneOldVersions(domain, versionsDir string, keep int) (int, error) {
	if keep <= 0 {
		return 0, nil
	}

	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("learning: read versions dir: %w", err)
	}

	type verFile struct {
		name string
		n    int
	}
	var files []verFile
	prefix := domain + "_v"
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		numStr := rest
		if idx := strings.IndexByte(numStr, '.'); idx >= 0 {
			numStr = numStr[:idx]
		}
		n := 0
		valid := true
		for _, c := range numStr {
			if c < '0' || c > '9' {
				valid = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if !valid || n <= 0 {
			continue
		}
		files = append(files, verFile{name: name, n: n})
	}

	if len(files) <= keep {
		return 0, nil
	}

	// Sort ascending by version number (oldest first) via simple insertion.
	for i := 1; i < len(files); i++ {
		j := i
		for j > 0 && files[j].n < files[j-1].n {
			files[j], files[j-1] = files[j-1], files[j]
			j--
		}
	}

	toDelete := files[:len(files)-keep]
	pruned := 0
	deletedNums := map[int]struct{}{}
	for _, f := range toDelete {
		path := filepath.Join(versionsDir, f.name)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return pruned, fmt.Errorf("learning: remove old version %s: %w", path, err)
		}
		deletedNums[f.n] = struct{}{}
		pruned++
	}

	// Drop matching entries from versions.json.
	if err := filterVersionMetadata(versionsDir, domain, deletedNums); err != nil {
		return pruned, err
	}
	return pruned, nil
}

// filterVersionMetadata rewrites versions.json without entries whose
// (domain, version) pair is in deletedNums.
func filterVersionMetadata(versionsDir, domain string, deletedNums map[int]struct{}) error {
	versionsFile := filepath.Join(versionsDir, "versions.json")
	data, err := os.ReadFile(versionsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("learning: read versions.json: %w", err)
	}
	var versions []DatasetVersion
	if len(data) > 0 {
		if err := json.Unmarshal(data, &versions); err != nil {
			// A corrupt versions.json would silently desync version
			// metadata from the snapshot files on disk, so surface it
			// instead of ignoring it.
			return fmt.Errorf("learning: parse versions.json: %w", err)
		}
	}
	kept := versions[:0]
	for _, v := range versions {
		if v.Domain == domain {
			if _, drop := deletedNums[v.Version]; drop {
				continue
			}
		}
		kept = append(kept, v)
	}
	out, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return fmt.Errorf("learning: marshal versions: %w", err)
	}
	return os.WriteFile(versionsFile, out, 0o644)
}

func nextVersionNumber(domain, versionsDir string) (int, error) {
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		return 0, fmt.Errorf("learning: read versions dir: %w", err)
	}
	maxVer := 0
	prefix := domain + "_v"
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		// Only count files matching {domain}_v{N}.jsonl.
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		// rest looks like "3.jsonl"
		numStr := rest
		if idx := strings.IndexByte(numStr, '.'); idx >= 0 {
			numStr = numStr[:idx]
		}
		var n int
		for _, c := range numStr {
			if c < '0' || c > '9' {
				n = 0
				break
			}
			n = n*10 + int(c-'0')
		}
		if n > maxVer {
			maxVer = n
		}
	}
	return maxVer + 1, nil
}

func appendVersionMetadata(versionsDir string, v *DatasetVersion) error {
	versionsFile := filepath.Join(versionsDir, "versions.json")

	var versions []DatasetVersion
	data, err := os.ReadFile(versionsFile)
	if err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &versions); err != nil {
			// If corrupt, start fresh.
			versions = nil
		}
	}
	versions = append(versions, *v)

	out, err := json.MarshalIndent(versions, "", "  ")
	if err != nil {
		return fmt.Errorf("learning: marshal versions: %w", err)
	}
	if err := os.WriteFile(versionsFile, out, 0o644); err != nil {
		return fmt.Errorf("learning: write versions.json: %w", err)
	}
	return nil
}
